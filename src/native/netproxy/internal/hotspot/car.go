package hotspot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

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
func serveCarReady(ctx context.Context, address string, handler *Handler, listen func(string, string) (net.Listener, error), listenTLS func() (net.Listener, error), serveTLS func(net.Listener) error, ready func()) error {
	ctx, cancel := context.WithCancel(ctx)
	listener, err := listenTLS()
	if err != nil {
		cancel()
		return err
	}
	defer listener.Close()
	defer cancel()
	host, _, splitErr := net.SplitHostPort(address)
	if splitErr != nil {
		return splitErr
	}
	probe, err := listen("tcp", net.JoinHostPort(host, "80"))
	if err != nil {
		return errors.Join(errors.New("车机联网检测 HTTP 监听失败"), err)
	}
	defer probe.Close()
	if ready != nil {
		ready()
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
