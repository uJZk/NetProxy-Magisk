package hotspot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// isVoicePath 匹配包含 VIN 的语音令牌路径。
func isVoicePath(path string) bool {
	const prefix = "/mothership/vehicles/"
	const suffix = "/jwt_token"
	return strings.HasPrefix(path, prefix) && strings.HasSuffix(path, suffix) && len(path) > len(prefix)+len(suffix) && !strings.Contains(strings.TrimSuffix(strings.TrimPrefix(path, prefix), suffix), "/")
}

type connectionKey struct{}

type voiceListener struct {
	net.Listener
	ctx     context.Context
	host    string
	resolve func(context.Context, string) ([]netip.Addr, error)
	dial    func(context.Context, string, string) (net.Conn, error)
	mu      sync.Mutex
	until   time.Time
	window  uint64
	next    uint64
	active  map[net.Conn]struct{}
	wg      sync.WaitGroup
	onEvent func(event, result, message string)
}

func (l *voiceListener) record(event, result, message string) {
	if l.onEvent != nil {
		l.onEvent(event, result, message)
	}
}

func (l *voiceListener) trigger(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || !validDomain(strings.ToLower(r.TLS.ServerName)) || net.ParseIP(r.TLS.ServerName) != nil {
		l.record("voice.sni", "failed", "语音请求没有有效 SNI，无法解析真实服务器")
		http.Error(w, "missing TLS server name", http.StatusBadGateway)
		return
	}
	host := strings.ToLower(r.TLS.ServerName)
	l.mu.Lock()
	l.host = host
	l.until = time.Now().Add(3 * time.Second)
	l.window++
	window := l.window
	l.mu.Unlock()
	l.record("voice.trigger", "success", fmt.Sprintf("窗口=%d SNI=%s 协议=%s 时长=3秒；已触发语音令牌透传", window, diagnosticHost(host), r.Proto))
	if conn, ok := r.Context().Value(connectionKey{}).(net.Conn); ok {
		_ = conn.Close()
	}
	panic(http.ErrAbortHandler)
}

func (l *voiceListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		l.mu.Lock()
		pass := time.Now().Before(l.until)
		host, window := l.host, l.window
		if pass && len(l.active) < 2 {
			l.next++
			id := l.next
			l.active[conn] = struct{}{}
			l.wg.Add(1)
			l.mu.Unlock()
			go l.relay(conn, host, window, id)
			continue
		}
		l.mu.Unlock()
		if pass {
			l.record("voice.relay", "busy", fmt.Sprintf("窗口=%d 语音透传连接已达上限=2", window))
			_ = conn.Close()
			continue
		}
		return conn, nil
	}
}

func (l *voiceListener) relay(client net.Conn, host string, window, id uint64) {
	defer l.wg.Done()
	defer func() { l.mu.Lock(); delete(l.active, client); l.mu.Unlock(); _ = client.Close() }()
	ctx, cancel := context.WithTimeout(l.ctx, 5*time.Second)
	defer cancel()
	started := time.Now()
	l.record("voice.relay", "success", fmt.Sprintf("窗口=%d 连接=%d SNI=%s 开始解析", window, id, diagnosticHost(host)))
	addresses, err := l.resolve(ctx, host)
	if err != nil {
		l.record("voice.dns", "failed", fmt.Sprintf("窗口=%d 连接=%d SNI=%s DoH=223.5.5.5 耗时=%dms 错误=%v", window, id, diagnosticHost(host), time.Since(started).Milliseconds(), err))
		return
	}
	values := make([]string, 0, min(len(addresses), 8))
	for i, address := range addresses {
		if i == 8 {
			break
		}
		values = append(values, address.String())
	}
	l.record("voice.dns", "success", fmt.Sprintf("窗口=%d 连接=%d SNI=%s DoH=223.5.5.5 地址数=%d 地址=%s 耗时=%dms", window, id, diagnosticHost(host), len(addresses), strings.Join(values, ","), time.Since(started).Milliseconds()))
	var upstream net.Conn
	for _, address := range addresses {
		if ctx.Err() != nil {
			break
		}
		dialCtx, cancelDial := context.WithTimeout(ctx, 1500*time.Millisecond)
		attempt := time.Now()
		upstream, err = l.dial(dialCtx, "tcp4", net.JoinHostPort(address.String(), "443"))
		cancelDial()
		if err == nil {
			l.record("voice.connect", "success", fmt.Sprintf("窗口=%d 连接=%d 地址=%s:443 耗时=%dms TCP 已连接", window, id, address, time.Since(attempt).Milliseconds()))
			break
		}
		l.record("voice.connect", "failed", fmt.Sprintf("窗口=%d 连接=%d 地址=%s:443 耗时=%dms 错误=%v", window, id, address, time.Since(attempt).Milliseconds(), err))
	}
	if upstream == nil {
		l.record("voice.connect", "failed", fmt.Sprintf("窗口=%d 连接=%d 所有解析地址均无法连接", window, id))
		return
	}
	defer upstream.Close()
	// 限制连接寿命，避免空闲连接阻塞关闭。
	deadline := time.Now().Add(20 * time.Second)
	_ = client.SetDeadline(deadline)
	_ = upstream.SetDeadline(deadline)
	stop := context.AfterFunc(l.ctx, func() { _ = client.Close(); _ = upstream.Close() })
	defer stop()
	type copyResult struct {
		bytes int64
		err   error
	}
	done := make(chan copyResult, 1)
	go func() { n, err := io.Copy(upstream, client); done <- copyResult{n, err} }()
	down, downErr := io.Copy(client, upstream)
	_ = client.Close()
	_ = upstream.Close()
	up := <-done
	result := "closed"
	message := fmt.Sprintf("窗口=%d 连接=%d 已结束 上行TCP=%d字节 下行TCP=%d字节 总耗时=%dms；流量不代表业务成功", window, id, up.bytes, down, time.Since(started).Milliseconds())
	for _, item := range []struct {
		name string
		err  error
	}{{"上行", up.err}, {"下行", downErr}} {
		if item.err != nil && !errors.Is(item.err, net.ErrClosed) {
			result = "failed"
			message += fmt.Sprintf(" %s错误=%v", item.name, item.err)
		}
	}
	l.record("voice.relay", result, message)
}

func probeHandler(w http.ResponseWriter, r *http.Request) {
	serveProbe(w, r, nil)
}

func serveProbe(w http.ResponseWriter, r *http.Request, onEvent func(string, string, string)) {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	w.Header().Set("Connection", "close")
	r.Close = true
	if strings.EqualFold(host, "connman.vn.cloud.tesla.cn") && r.URL.Path == "/online/status.html" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		if onEvent != nil {
			onEvent("car.probe", "success", fmt.Sprintf("对端=%s 方法=%s 协议=%s ConnMan 检测已应答 HTTP=200", diagnosticPeer(r.RemoteAddr), diagnosticMethod(r.Method), r.Proto))
		}
		// ConnMan 按原样匹配 HTTP/1 响应头的大小写。
		w.Header()["X-ConnMan-Status"] = []string{"online"}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, "<html>\n<head>\n</head>\n<body>\n</body>\n</html>\n\n")
		}
		return
	}
	if r.Method == http.MethodHead && r.URL.Path == "/" {
		if onEvent != nil {
			onEvent("car.head", "success", fmt.Sprintf("对端=%s 方法=HEAD 协议=%s 检测已应答 HTTP=403", diagnosticPeer(r.RemoteAddr), r.Proto))
		}
		w.Header().Set("Cache-Control", "private, no-cache, no-store, proxy-revalidate, no-transform")
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if onEvent != nil {
		onEvent("car.probe", "miss", fmt.Sprintf("对端=%s 方法=%s 协议=%s 不匹配车机检测，HTTP=404", diagnosticPeer(r.RemoteAddr), diagnosticMethod(r.Method), r.Proto))
	}
	http.NotFound(w, r)
}

// serveCarReady 在所有启用的端口完成绑定后报告就绪。
func serveCarReady(ctx context.Context, address string, settings Settings, handler *Handler, resolve func(context.Context, string) ([]netip.Addr, error), dial func(context.Context, string, string) (net.Conn, error), listen func(string, string) (net.Listener, error), listenTLS func() (net.Listener, error), serveTLS func(net.Listener) error, ready func()) error {
	ctx, cancel := context.WithCancel(ctx)
	listener, err := listenTLS()
	if err != nil {
		cancel()
		return err
	}
	defer listener.Close()
	defer cancel()
	var probe net.Listener
	if settings.CarProbe {
		host, _, splitErr := net.SplitHostPort(address)
		if splitErr != nil {
			return splitErr
		}
		probe, err = listen("tcp", net.JoinHostPort(host, "80"))
		if err != nil {
			return errors.Join(errors.New("车机联网检测 HTTP 监听失败"), err)
		}
		defer probe.Close()
	}
	var relay *voiceListener
	if settings.VoiceRestore {
		relay = &voiceListener{Listener: listener, ctx: ctx, resolve: resolve, dial: dial, active: make(map[net.Conn]struct{}), onEvent: handler.OnCarEvent}
		handler.OnVoice = relay.trigger
		listener = relay
		defer relay.wg.Wait()
		defer cancel()
	}
	if ready != nil {
		ready()
	}
	if probe == nil {
		return serveTLS(listener)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serveProbe(w, r, handler.OnCarEvent) }), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second}
	probeDone := make(chan error, 1)
	go func() { probeDone <- server.Serve(probe) }()
	tlsDone := make(chan error, 1)
	go func() { tlsDone <- serveTLS(listener) }()
	select {
	case err = <-probeDone:
		_ = listener.Close()
		<-tlsDone
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case err = <-tlsDone:
		_ = server.Close()
		<-probeDone
		return err
	case <-ctx.Done():
		_ = server.Close()
		err = <-tlsDone
		<-probeDone
		return err
	}
}
