package hotspot

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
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
	listener := &voiceListener{Listener: server, ctx: ctx, active: make(map[net.Conn]struct{}),
		resolve: func(_ context.Context, host string) ([]netip.Addr, error) {
			if host != "example.test" {
				t.Errorf("SNI %q", host)
			}
			return []netip.Addr{netip.MustParseAddr("192.2.0.1")}, nil
		},
		dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			if address != "192.2.0.1:443" {
				t.Errorf("unexpected relay destination %q", address)
			}
			return (&net.Dialer{}).DialContext(ctx, network, upstream.Addr().String())
		},
	}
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
	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: "example.test"}, ForceAttemptHTTP2: true}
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

func TestConfiguredCarServices(t *testing.T) {
	real := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "upstream") }))
	defer real.Close()
	cert, key, err := NewSelfSignedCertificate("example.test", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	pair, err := ParseCertificate("example.test", cert, key)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewHandler(nil, nil)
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
		done <- serveConfiguredReady(ctx, "127.0.0.1:0", pair, handler, Settings{CarProbe: true, VoiceRestore: true}, func() { close(ready) },
			func(_ context.Context, host string) ([]netip.Addr, error) {
				if host != "example.test" {
					t.Errorf("SNI %q", host)
				}
				return []netip.Addr{netip.MustParseAddr("203.0.113.5")}, nil
			},
			func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, real.Listener.Addr().String())
			},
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
	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: "example.test"}, ForceAttemptHTTP2: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	_, err = client.Post("https://"+tlsAddress+"/mothership/vehicles/test-vin/jwt_token", "text/plain", strings.NewReader("request"))
	if err == nil {
		t.Fatal("token trigger did not close connection")
	}
	resp, err := client.Get("https://" + tlsAddress + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(body) != "upstream" {
		t.Fatalf("relay response %q: %v", body, err)
	}
	want := map[string]bool{"car.probe:success": false, "voice.trigger:success": false, "voice.dns:success": false, "voice.connect:success": false}
	deadline := time.After(2 * time.Second)
	for remaining := len(want); remaining > 0; {
		select {
		case event := <-events:
			if seen, ok := want[event]; ok && !seen {
				want[event] = true
				remaining--
			}
		case <-deadline:
			t.Fatalf("missing diagnostic events: %v", want)
		}
	}
}

func TestVoiceReportsUpstreamFailure(t *testing.T) {
	unused, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := unused.Addr().String()
	unused.Close()
	client, peer := net.Pipe()
	defer peer.Close()
	events := make(chan string, 8)
	listener := &voiceListener{ctx: t.Context(), active: map[net.Conn]struct{}{client: {}},
		resolve: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("203.0.113.5")}, nil
		},
		dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		}, onEvent: func(event, result, message string) { events <- event + ":" + result + " " + message }}
	listener.wg.Add(1)
	listener.relay(client, "example.test", 1, 1)
	found := false
	for len(events) > 0 {
		entry := <-events
		if strings.HasPrefix(entry, "voice.connect:failed") && strings.Contains(entry, "地址=203.0.113.5:443") && strings.Contains(entry, "错误=") && strings.Contains(entry, "窗口=1 连接=1") {
			found = true
		}
	}
	if !found {
		t.Fatal("connection failure details were not reported")
	}
}

func TestVoiceTriggerRequiresSNI(t *testing.T) {
	events := make(chan string, 1)
	listener := &voiceListener{onEvent: func(event, result, _ string) { events <- event + ":" + result }}
	req := httptest.NewRequest("POST", "https://example.test/mothership/vehicles/vin/jwt_token", nil)
	req.TLS = &tls.ConnectionState{}
	w := httptest.NewRecorder()
	listener.trigger(w, req)
	if w.Code != 502 || !listener.until.IsZero() || <-events != "voice.sni:failed" {
		t.Fatalf("missing SNI not rejected: %d", w.Code)
	}
}

func TestVoiceSettingsAcceptLegacyAndEmptyAddress(t *testing.T) {
	for _, legacy := range []string{"", "192.2.0.1", "not-an-address", "203.0.113.5"} {
		settings := DefaultSettings()
		settings.VoiceRestore, settings.VoiceUpstream = true, legacy
		if err := settings.Validate(); err != nil {
			t.Fatalf("legacy address %q blocked automatic mode: %v", legacy, err)
		}
	}
}

func TestVoiceDNSFailureIncludesActionableDetails(t *testing.T) {
	client, peer := net.Pipe()
	defer peer.Close()
	var entries []string
	l := &voiceListener{ctx: t.Context(), active: map[net.Conn]struct{}{client: {}},
		resolve: func(context.Context, string) ([]netip.Addr, error) {
			return nil, errors.New("x509: certificate signed by unknown authority")
		},
		onEvent: func(event, result, message string) { entries = append(entries, event+":"+result+" "+message) },
	}
	l.wg.Add(1)
	l.relay(client, "example.test", 7, 3)
	if len(entries) != 2 || !strings.Contains(entries[1], "voice.dns:failed") || !strings.Contains(entries[1], "SNI=example.test") || !strings.Contains(entries[1], "DoH=223.5.5.5") || !strings.Contains(entries[1], "x509: certificate signed by unknown authority") || !strings.Contains(entries[1], "窗口=7 连接=3") {
		t.Fatalf("missing DNS diagnostics: %v", entries)
	}
}
