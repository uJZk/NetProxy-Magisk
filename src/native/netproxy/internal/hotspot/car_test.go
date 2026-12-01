package hotspot

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCarProbeResponses(t *testing.T) {
	for _, test := range []struct {
		method, url string
		code        int
		online      string
	}{
		{"GET", "http://connman.vn.cloud.tesla.cn/online/status.html", 200, "online"},
		{"HEAD", "http://192.2.0.1/", 403, ""},
		{"GET", "http://example.test/", 404, ""},
	} {
		req := httptest.NewRequest(test.method, test.url, nil)
		w := httptest.NewRecorder()
		probeHandler(w, req)
		if w.Code != test.code || strings.Join(w.Header()["X-ConnMan-Status"], "") != test.online || w.Header().Get("Connection") != "close" {
			t.Fatalf("%s: %d %v", test.url, w.Code, w.Header())
		}
	}
}

func TestProbeWireHeaderAndClose(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(probeHandler)}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	defer func() { _ = server.Close(); <-done }()
	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = io.WriteString(conn, "GET /online/status.html HTTP/1.1\r\nHost: connman.vn.cloud.tesla.cn\r\nConnection: close\r\n\r\n")
	response, err := io.ReadAll(conn)
	if err != nil || !strings.Contains(string(response), "\r\nX-ConnMan-Status: online\r\n") {
		t.Fatalf("response %q: %v", response, err)
	}
}

// 联网检测的 HTTP 监听与自定义 HTTPS 接口同时工作，停止时均能退出。
func TestConfiguredCarServices(t *testing.T) {
	cert, key, err := NewSelfSignedCertificate("example.test", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	pair, err := ParseCertificate("example.test", cert, key)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewHandler([]Route{{Path: "/custom", JSON: json.RawMessage(`{"ok":true}`)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan string, 10)
	handler.OnCarEvent = func(event, result, _ string) { events <- event + ":" + result }
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready, done := make(chan struct{}), make(chan error, 1)
	var tlsAddress, probeAddress string
	go func() {
		done <- serveConfiguredReady(ctx, "127.0.0.1:0", pair, handler, func() { close(ready) },
			func(network, address string) (net.Listener, error) {
				listener, err := net.Listen(network, "127.0.0.1:0")
				if err == nil {
					switch address {
					case "127.0.0.1:0":
						tlsAddress = listener.Addr().String()
					case "127.0.0.1:80":
						probeAddress = listener.Addr().String()
					default:
						t.Errorf("unexpected listen address %s", address)
					}
				}
				return listener, err
			})
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(3 * time.Second):
		t.Fatal("listeners not ready")
	}
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(7 * time.Second):
			t.Error("listeners did not stop")
		}
	})
	conn, err := net.Dial("tcp4", probeAddress)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = io.WriteString(conn, "GET /online/status.html HTTP/1.1\r\nHost: connman.vn.cloud.tesla.cn\r\nConnection: close\r\n\r\n")
	response, err := io.ReadAll(conn)
	_ = conn.Close()
	if err != nil || !strings.Contains(string(response), "X-ConnMan-Status: online") {
		t.Fatalf("probe response %q: %v", response, err)
	}
	select {
	case event := <-events:
		if event != "car.probe:success" {
			t.Fatalf("unexpected diagnostic event: %s", event)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing car probe diagnostic")
	}

	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: "example.test"}, ForceAttemptHTTP2: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	for _, tc := range []struct {
		path, body string
		status     int
	}{
		{"/mothership/vehicles/test-vin/jwt_token", "404 page not found\n", http.StatusNotFound},
		{"/mothership/vehicles/test-vin/jwt_token/custom", `{"ok":true}`, http.StatusOK},
	} {
		resp, err := client.Get("https://" + tlsAddress + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != tc.status || string(body) != tc.body {
			t.Fatalf("%s: HTTP %d body %q: %v", tc.path, resp.StatusCode, body, err)
		}
	}
}
