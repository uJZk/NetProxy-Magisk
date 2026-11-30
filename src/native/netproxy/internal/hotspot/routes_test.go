package hotspot

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCustomRoutes(t *testing.T) {
	largeBody := `{"message":"` + strings.Repeat("测试", 1024) + `"}`
	h, err := NewHandler([]Route{
		{Path: "/large", JSON: json.RawMessage(largeBody)},
		{Path: "/abc", JSON: json.RawMessage(`{ "ok": true }`)},
		{Path: "/abc/long", JSON: json.RawMessage(`{"choice":2}`)},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path, body string
		status     int
	}{
		{"/large", largeBody, 200},
		{"/X/ABC/?q=1", `{"ok":true}`, 200},
		{"/abc/long/next", `{"choice":2}`, 200},
		{"/abcx", "404 page not found\n", 404},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", tc.path, nil))
		if w.Code != tc.status || w.Body.String() != tc.body {
			t.Fatalf("%s: %d %q", tc.path, w.Code, w.Body.String())
		}
		if tc.status == 200 && (len(w.Header().Get("X-Checksum")) != 32 || w.Header().Get("Cache-Control") != "no-store") {
			t.Fatal(w.Header())
		}
	}
}

func TestRouteValidation(t *testing.T) {
	for _, route := range []Route{
		{Path: "/ping", JSON: json.RawMessage(`{}`)},
		{Path: "/test", JSON: json.RawMessage(`{`)},
	} {
		if _, err := NewHandler([]Route{route}, nil); err == nil {
			t.Fatalf("accepted invalid route: %q", route.Path)
		}
	}
}

func TestRequestDiagnosticsDoNotExposeSecrets(t *testing.T) {
	h, err := NewHandler([]Route{{Path: "/feature_configuration", JSON: json.RawMessage(`{"ok":true}`)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var entries []RequestInfo
	h.OnRequest = func(info RequestInfo) { entries = append(entries, info) }
	for _, target := range []string{
		"/mothership/vehicles/5YJ123456789ABCDE/jwt_token?token=secret123",
		"/private/secret123/feature_configuration?access_token=secret123",
		"/private/secret123?key=secret123",
	} {
		req := httptest.NewRequest("POST", target, strings.NewReader("sensitive-body"))
		req.TLS = &tls.ConnectionState{ServerName: "5YJ123456789ABCDE.example.test"}
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	if len(entries) != 3 {
		t.Fatalf("events %d", len(entries))
	}
	if entries[0].ServerName != "[已隐藏].example.test" || entries[0].Path != "/mothership/vehicles/{VIN}/jwt_token" || entries[0].Status != 404 || entries[1].Path != ".../feature_configuration" || entries[1].Route != "自定义接口 #1" || entries[1].ResponseBytes == 0 || entries[2].Route != "未匹配" {
		t.Fatalf("unexpected diagnostics: %+v", entries)
	}
	for _, entry := range entries {
		diagnostic := fmt.Sprintf("%+v", entry)
		for _, secret := range []string{"5YJ123456789ABCDE", "secret123", "sensitive-body"} {
			if strings.Contains(diagnostic, secret) {
				t.Fatalf("sensitive data in %s", diagnostic)
			}
		}
	}
}

func TestDiagnosticHostHidesVehicleIdentifier(t *testing.T) {
	got := diagnosticHost("5yj123456789abcde.example.test")
	if got != "[已隐藏].example.test" {
		t.Fatalf("unexpected hostname %q", got)
	}
	if got := diagnosticHost("api-prd.vn.cloud.tesla.cn"); got != "api-prd.vn.cloud.tesla.cn" {
		t.Fatalf("unexpected masking %q", got)
	}
}
