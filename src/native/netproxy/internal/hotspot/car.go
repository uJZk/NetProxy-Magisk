package hotspot

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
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
	ctx      context.Context
	upstream string
	mu       sync.Mutex
	until    time.Time
	active   map[net.Conn]struct{}
	wg       sync.WaitGroup
}

func (l *voiceListener) trigger(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	l.until = time.Now().Add(3 * time.Second)
	l.mu.Unlock()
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
		if pass && len(l.active) < 2 {
			l.active[conn] = struct{}{}
			l.wg.Add(1)
			l.mu.Unlock()
			go l.relay(conn)
			continue
		}
		l.mu.Unlock()
		if pass {
			_ = conn.Close()
			continue
		}
		return conn, nil
	}
}

func (l *voiceListener) relay(client net.Conn) {
	defer l.wg.Done()
	defer func() { l.mu.Lock(); delete(l.active, client); l.mu.Unlock(); _ = client.Close() }()
	ctx, cancel := context.WithTimeout(l.ctx, 5*time.Second)
	defer cancel()
	upstream, err := (&net.Dialer{}).DialContext(ctx, "tcp4", l.upstream)
	if err != nil {
		return
	}
	defer upstream.Close()
	// 限制连接寿命，避免空闲连接阻塞关闭。
	deadline := time.Now().Add(20 * time.Second)
	_ = client.SetDeadline(deadline)
	_ = upstream.SetDeadline(deadline)
	stop := context.AfterFunc(l.ctx, func() { _ = client.Close(); _ = upstream.Close() })
	defer stop()
	done := make(chan struct{}, 1)
	go func() { _, _ = io.Copy(upstream, client); done <- struct{}{} }()
	_, _ = io.Copy(client, upstream)
	_ = client.Close()
	_ = upstream.Close()
	<-done
}

func probeHandler(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	w.Header().Set("Connection", "close")
	r.Close = true
	if strings.EqualFold(host, "connman.vn.cloud.tesla.cn") && r.URL.Path == "/online/status.html" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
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
		w.Header().Set("Cache-Control", "private, no-cache, no-store, proxy-revalidate, no-transform")
		w.WriteHeader(http.StatusForbidden)
		return
	}
	http.NotFound(w, r)
}

// serveCarReady 在所有启用的端口完成绑定后报告就绪。
func serveCarReady(ctx context.Context, address string, settings Settings, handler *Handler, listenTLS func() (net.Listener, error), serveTLS func(net.Listener) error, ready func()) error {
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
		probe, err = net.Listen("tcp", net.JoinHostPort(host, "80"))
		if err != nil {
			return errors.Join(errors.New("车机联网检测 HTTP 监听失败"), err)
		}
		defer probe.Close()
	}
	var relay *voiceListener
	if settings.VoiceRestore {
		relay = &voiceListener{Listener: listener, ctx: ctx, upstream: net.JoinHostPort(settings.VoiceUpstream, "443"), active: make(map[net.Conn]struct{})}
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
	server := &http.Server{Handler: http.HandlerFunc(probeHandler), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second}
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
