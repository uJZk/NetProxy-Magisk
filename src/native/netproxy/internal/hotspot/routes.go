// Package hotspot provides the optional hotspot-facing HTTPS site.
package hotspot

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// Route maps a path segment sequence to a fixed JSON response.
type Route struct {
	Path string          `json:"path"`
	JSON json.RawMessage `json:"json"`
}

type compiledRoute struct {
	path     string
	body     []byte
	checksum string
}

// RequestInfo 仅记录脱敏后的请求元数据，不包含请求体、查询参数和车架号。
type RequestInfo struct {
	Method, Protocol, Path, Route, Peer, ServerName string
	Status, ResponseBytes                           int
	Duration                                        time.Duration
}

// Handler is immutable after construction and is safe for concurrent requests.
type Handler struct {
	routes       []compiledRoute
	status       func() any
	OnMatch      func(string)
	OnVoice      func(http.ResponseWriter, *http.Request)
	OnCarEvent   func(event, result, message string)
	OnRequest    func(RequestInfo)
	OnTLSFailure func(string)
}

func normalizePath(path string) string {
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '/' })
	return "/" + strings.Join(parts, "/")
}

// NewHandler validates all routes before making a handler available.
func NewHandler(routes []Route, status func() any) (*Handler, error) {
	if len(routes) > 8 {
		return nil, errors.New("最多允许 8 条 HTTPS 自定义接口")
	}
	h := &Handler{status: status}
	seen := make(map[string]bool)
	for _, route := range routes {
		path := normalizePath(route.Path)
		key := strings.ToLower(path)
		if !strings.HasPrefix(route.Path, "/") || len(path) < 2 || len(path) > 64 || strings.ContainsAny(path, " \t\r\n?#*%") {
			return nil, fmt.Errorf("无效的 HTTPS 接口路径 %q", route.Path)
		}
		switch key {
		case "/ping", "/status", "/headers", "/echo":
			return nil, fmt.Errorf("HTTPS 内置路径 %q 不可覆盖", path)
		}
		if seen[key] {
			return nil, fmt.Errorf("重复的 HTTPS 接口路径 %q", path)
		}
		seen[key] = true
		var compact bytes.Buffer
		if err := json.Compact(&compact, route.JSON); err != nil {
			return nil, fmt.Errorf("HTTPS 接口 %q 的 JSON 无效", path)
		}
		body := compact.Bytes()
		sum := md5.Sum(body) // Compatibility with the original site's response header.
		h.routes = append(h.routes, compiledRoute{key, body, hex.EncodeToString(sum[:])})
	}
	return h, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.ToLower(normalizePath(r.URL.Path))
	started := time.Now()
	info := RequestInfo{Method: diagnosticMethod(r.Method), Protocol: r.Proto, Path: diagnosticPath(path), Route: "内置", Peer: diagnosticPeer(r.RemoteAddr), Status: http.StatusOK, ResponseBytes: -1}
	if r.TLS != nil && validDomain(strings.ToLower(r.TLS.ServerName)) {
		info.ServerName = diagnosticHost(strings.ToLower(r.TLS.ServerName))
	}
	defer func() {
		if h.OnRequest != nil {
			info.Duration = time.Since(started)
			h.OnRequest(info)
		}
	}()
	switch path {
	case "/":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "HTTPS site: /ping /status /headers /echo\n")
	case "/ping":
		writeJSON(w, map[string]any{"protocol": r.Proto, "client": r.RemoteAddr})
	case "/status":
		if h.status == nil {
			writeJSON(w, map[string]any{})
			return
		}
		writeJSON(w, h.status())
	case "/headers":
		writeJSON(w, r.Header)
	case "/echo":
		body, err := io.ReadAll(io.LimitReader(r.Body, (1<<20)+1))
		if err != nil {
			info.Status = http.StatusBadRequest
			http.Error(w, "cannot read request", http.StatusBadRequest)
			return
		}
		if len(body) > 1<<20 {
			info.Status = http.StatusRequestEntityTooLarge
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
			return
		}
		contentType := r.Header.Get("Content-Type")
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("X-Echo-Length", fmt.Sprint(len(body)))
		info.ResponseBytes, _ = w.Write(body)
	default:
		var best *compiledRoute
		bestIndex := -1
		for i := range h.routes {
			route := &h.routes[i]
			if (best == nil || len(route.path) > len(best.path)) && containsSegments(path, route.path) {
				best, bestIndex = route, i
			}
		}
		if best == nil && h.OnVoice != nil && isVoicePath(path) {
			info.Route, info.Status = "语音令牌", 0
			h.OnVoice(w, r)
			info.Status = http.StatusBadGateway
			return
		}
		if best == nil {
			info.Route, info.Status = "未匹配", http.StatusNotFound
			http.NotFound(w, r)
			return
		}
		info.Route = fmt.Sprintf("自定义接口 #%d", bestIndex+1)
		w.Header().Set("Content-Type", "application/json")
		if h.OnMatch != nil {
			h.OnMatch(best.path)
		}
		w.Header().Set("X-Checksum", best.checksum)
		w.Header().Set("Cache-Control", "no-store")
		info.ResponseBytes, _ = w.Write(best.body)
	}
}

// diagnosticHost 隐藏可能作为域名标签出现的车架号。
func diagnosticHost(host string) string {
	labels := strings.Split(host, ".")
	for i, label := range labels {
		if len(label) != 17 {
			continue
		}
		alphanumeric := true
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
				alphanumeric = false
				break
			}
		}
		if alphanumeric {
			labels[i] = "[已隐藏]"
		}
	}
	return strings.Join(labels, ".")
}

func diagnosticMethod(method string) string {
	switch method {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
		return method
	default:
		return "OTHER"
	}
}

func diagnosticPeer(remote string) string {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		return "-"
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return "-"
	}
	return ip.String()
}

// diagnosticPath 只识别固定端点，其他路径不记录，避免记录 VIN 和用户数据。
func diagnosticPath(path string) string {
	switch path {
	case "/", "/ping", "/status", "/headers", "/echo":
		return path
	}
	if isVoicePath(path) {
		return "/mothership/vehicles/{VIN}/jwt_token"
	}
	if containsSegments(path, "/feature_configuration") {
		return ".../feature_configuration"
	}
	return "其他路径"
}

func containsSegments(path, pattern string) bool {
	for start := 0; start < len(path); start++ {
		if path[start] != '/' || !strings.HasPrefix(path[start:], pattern) {
			continue
		}
		end := start + len(pattern)
		if end == len(path) || path[end] == '/' {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
