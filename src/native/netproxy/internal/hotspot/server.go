package hotspot

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// Serve hosts the site on a caller-selected hotspot address. It never falls
// back to a wildcard listener when the address or port is unavailable.
func Serve(ctx context.Context, address string, certificate tls.Certificate, handler http.Handler) error {
	return ServeReady(ctx, address, certificate, handler, nil)
}

// ServeReady calls ready only after the requested address has been bound.
func ServeReady(ctx context.Context, address string, certificate tls.Certificate, handler http.Handler, ready func()) error {
	if handler == nil || len(certificate.Certificate) == 0 || certificate.PrivateKey == nil {
		return errors.New("HTTPS 站点缺少处理器或证书")
	}
	endpoint, err := netip.ParseAddrPort(address)
	if err != nil || !endpoint.Addr().Is4() || endpoint.Addr().IsUnspecified() {
		return errors.New("HTTPS 站点必须绑定明确的热点 IPv4 地址")
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("HTTPS 站点监听失败: %w", err)
	}
	if ready != nil {
		ready()
	}
	return serveListener(ctx, listener, certificate, handler)
}

type tlsLogWriter struct {
	onFailure func(string)
	fallback  io.Writer
}

func (w tlsLogWriter) Write(data []byte) (int, error) {
	const prefix = "http: TLS handshake error from "
	line := strings.TrimSpace(string(data))
	if strings.HasPrefix(line, prefix) {
		remote, reason, _ := strings.Cut(strings.TrimPrefix(line, prefix), ": ")
		label := "其他握手错误"
		switch {
		case strings.Contains(reason, "unknown certificate authority"), strings.Contains(reason, "unknown ca"):
			label = "客户端不信任证书"
		case strings.Contains(reason, "bad certificate"), strings.Contains(reason, "certificate unknown"):
			label = "客户端拒绝证书"
		case strings.Contains(reason, "HTTP request to an HTTPS server"), strings.Contains(reason, "first record does not look like a TLS handshake"):
			label = "HTTPS 端口收到非 TLS 请求"
		case strings.Contains(reason, "unsupported versions"), strings.Contains(reason, "protocol version"):
			label = "TLS 版本不兼容"
		case strings.Contains(reason, "cipher suite"):
			label = "TLS 加密套件不兼容"
		case strings.Contains(reason, "application protocol"):
			label = "TLS 应用协议不兼容"
		case strings.Contains(reason, "timeout"):
			label = "TLS 握手超时"
		case strings.Contains(reason, "EOF"), strings.Contains(reason, "closed network connection"):
			label = "TLS 握手期间连接关闭"
		}
		w.onFailure("对端=" + diagnosticPeer(remote) + " 原因=" + label)
		return len(data), nil
	}
	return w.fallback.Write(data)
}

func serveListener(ctx context.Context, listener net.Listener, certificate tls.Certificate, handler http.Handler) error {
	server := &http.Server{
		Handler: handler,
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, connectionKey{}, conn)
		},
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 << 10,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}},
	}
	if site, ok := handler.(*Handler); ok && site.OnTLSFailure != nil {
		server.ErrorLog = log.New(tlsLogWriter{onFailure: site.OnTLSFailure, fallback: log.Default().Writer()}, "", 0)
	}
	done := make(chan error, 1)
	go func() { done <- server.ServeTLS(listener, "", "") }()
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
		}
		err := <-done
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// ServeConfiguredReady 将车机探测和语音透传纳入 HTTPS 站点生命周期。
func ServeConfiguredReady(ctx context.Context, address string, certificate tls.Certificate, handler *Handler, settings Settings, ready func()) error {
	if !settings.CarProbe && !settings.VoiceRestore {
		return ServeReady(ctx, address, certificate, handler, ready)
	}
	endpoint, err := netip.ParseAddrPort(address)
	if err != nil || !endpoint.Addr().Is4() || endpoint.Addr().IsUnspecified() {
		return errors.New("HTTPS 站点必须绑定明确的热点 IPv4 地址")
	}
	if handler == nil || len(certificate.Certificate) == 0 || certificate.PrivateKey == nil {
		return errors.New("HTTPS 站点缺少处理器或证书")
	}
	return serveConfiguredReady(ctx, address, certificate, handler, settings, ready, resolveVoiceHost, (&net.Dialer{}).DialContext, net.Listen)
}

func serveConfiguredReady(ctx context.Context, address string, certificate tls.Certificate, handler *Handler, settings Settings, ready func(), resolve func(context.Context, string) ([]netip.Addr, error), dial func(context.Context, string, string) (net.Conn, error), listen func(string, string) (net.Listener, error)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	return serveCarReady(ctx, address, settings, handler, resolve, dial, listen, func() (net.Listener, error) {
		return listen("tcp", address)
	}, func(listener net.Listener) error {
		return serveListener(ctx, listener, certificate, handler)
	}, ready)
}
