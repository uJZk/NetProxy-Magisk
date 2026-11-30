package hotspot

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func TestVoiceDoHResolvesWithoutAddressFiltering(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/dns-query" || r.Header.Get("Content-Type") != "application/dns-message" || r.Header.Get("Accept") != "application/dns-message" {
			t.Errorf("unexpected request: %s %s %v", r.Method, r.URL.Path, r.Header)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var q dnsmessage.Message
		if err := q.Unpack(raw); err != nil {
			t.Error(err)
			return
		}
		if len(q.Questions) != 1 || q.Questions[0].Name.String() != "example.test." || q.Questions[0].Type != dnsmessage.TypeA {
			t.Errorf("bad question: %+v", q.Questions)
			return
		}
		response := dnsmessage.Message{Header: dnsmessage.Header{ID: q.Header.ID, Response: true}, Questions: q.Questions, Answers: []dnsmessage.Resource{
			{Header: dnsmessage.ResourceHeader{Name: q.Questions[0].Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}, Body: &dnsmessage.AResource{A: [4]byte{192, 2, 0, 1}}},
			{Header: dnsmessage.ResourceHeader{Name: q.Questions[0].Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}, Body: &dnsmessage.AResource{A: [4]byte{198, 18, 1, 2}}},
		}}
		data, err := response.Pack()
		if err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(data)
	}))
	defer server.Close()
	got, err := queryVoiceDoH(t.Context(), server.Client(), server.URL+"/dns-query", "example.test")
	want := []netip.Addr{netip.MustParseAddr("192.2.0.1"), netip.MustParseAddr("198.18.1.2")}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, err %v", got, err)
	}
}

func TestVoiceDoHRejectsInvalidResponses(t *testing.T) {
	for _, test := range []struct {
		name        string
		status      int
		contentType string
		body        string
	}{
		{"status", 503, "application/dns-message", ""},
		{"content-type", 200, "application/json", "{}"},
		{"malformed", 200, "application/dns-message", "bad"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", test.contentType)
				w.WriteHeader(test.status)
				_, _ = io.WriteString(w, test.body)
			}))
			defer server.Close()
			if _, err := queryVoiceDoH(t.Context(), server.Client(), server.URL, "example.test"); err == nil {
				t.Fatal("accepted invalid response")
			}
		})
	}
}

func TestVoiceDoHRequiresTrustedTLS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { t.Error("untrusted request reached server") }))
	defer server.Close()
	if _, err := queryVoiceDoH(t.Context(), &http.Client{}, server.URL, "example.test"); err == nil {
		t.Fatal("untrusted TLS certificate was accepted")
	}
}

func TestVoiceDoHChecksDNSResponse(t *testing.T) {
	for _, mode := range []string{"nxdomain", "wrong-question", "not-response", "no-address"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				wire, _ := io.ReadAll(r.Body)
				var query dnsmessage.Message
				if err := query.Unpack(wire); err != nil {
					t.Error(err)
					return
				}
				response := dnsmessage.Message{Header: dnsmessage.Header{Response: true}, Questions: query.Questions}
				switch mode {
				case "nxdomain":
					response.Header.RCode = dnsmessage.RCodeNameError
				case "wrong-question":
					response.Questions[0].Name = dnsmessage.MustNewName("other.test.")
				case "not-response":
					response.Header.Response = false
				}
				data, err := response.Pack()
				if err != nil {
					t.Error(err)
					return
				}
				w.Header().Set("Content-Type", "application/dns-message")
				_, _ = w.Write(data)
			}))
			defer server.Close()
			if _, err := queryVoiceDoH(t.Context(), server.Client(), server.URL, "example.test"); err == nil {
				t.Fatal("invalid DNS response accepted")
			}
		})
	}
}
