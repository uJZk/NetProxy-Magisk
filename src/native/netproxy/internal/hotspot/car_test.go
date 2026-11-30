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

func TestVoiceTriggerRelayAndRoutePrecedence(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	go func() {
		c, e := upstream.Accept()
		if e == nil {
			defer c.Close()
			_, _ = io.Copy(c, c)
		}
	}()
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener := &voiceListener{Listener: server, ctx: ctx, upstream: upstream.Addr().String(), active: make(map[net.Conn]struct{})}
	handler, err := NewHandler([]Route{{Path: "/custom", JSON: json.RawMessage(`{"ok":true}`)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler.OnVoice = listener.trigger
	cert, key, err := NewSelfSignedCertificate("example.test", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	pair, err := ParseCertificate("example.test", cert, key)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- serveListener(ctx, listener, pair, handler) }()
	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, ForceAttemptHTTP2: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	response, err := client.Get("https://" + server.Addr().String() + "/mothership/vehicles/vin/jwt_token/custom")
	if err != nil || response.StatusCode != 200 {
		t.Fatalf("custom route: %v %v", response, err)
	}
	response.Body.Close()
	_, err = client.Post("https://"+server.Addr().String()+"/mothership/vehicles/vin/jwt_token", "text/plain", strings.NewReader("test"))
	if err == nil {
		t.Fatal("trigger must close the TLS connection")
	}
	conn, err := net.DialTimeout("tcp", server.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err = io.WriteString(conn, "hello"); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, 5)
	if _, err = io.ReadFull(conn, reply); err != nil || string(reply) != "hello" {
		t.Fatalf("relay: %q %v", reply, err)
	}
	conn.Close()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	listener.wg.Wait()
	for _, path := range []string{"/mothership/vehicles//jwt_token", "/mothership/vehicles/a/b/jwt_token", "/other"} {
		if isVoicePath(strings.ToLower(path)) {
			t.Fatalf("unexpected match %s", path)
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

func TestVoiceUpstreamValidation(t *testing.T) {
	s := DefaultSettings()
	s.VoiceRestore = true
	for _, ip := range []string{"", "192.2.0.1", "127.0.0.1", "::1", "0.0.0.0"} {
		s.VoiceUpstream = ip
		if s.Validate() == nil {
			t.Fatalf("accepted upstream %q", ip)
		}
	}
	s.VoiceUpstream = "203.0.113.5"
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
}
