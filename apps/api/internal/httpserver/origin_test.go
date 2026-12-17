package httpserver

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/config"
)

func TestOriginAllowed(t *testing.T) {
	allowed := []string{"https://admin.example.com", "http://localhost:5173"}
	type c struct {
		name       string
		method     string
		host       string
		origin     []string // header values; nil = header absent
		tls        bool
		fwdProto   string
		trustProxy bool
		allowed    bool
	}
	cases := []c{
		{name: "same origin http", method: "POST", host: "api.example.com", origin: []string{"http://api.example.com"}, allowed: true},
		{name: "same origin, other case", method: "POST", host: "API.example.com", origin: []string{"http://Api.Example.com"}, allowed: true},
		{name: "same origin with port", method: "POST", host: "127.0.0.1:8080", origin: []string{"http://127.0.0.1:8080"}, allowed: true},
		{name: "same host, other port", method: "POST", host: "127.0.0.1:8080", origin: []string{"http://127.0.0.1:9090"}, allowed: false},
		{name: "same origin over TLS", method: "POST", host: "api.example.com", origin: []string{"https://api.example.com"}, tls: true, allowed: true},
		{name: "foreign origin", method: "POST", host: "api.example.com", origin: []string{"https://evil.example"}, allowed: false},
		{name: "foreign origin, PATCH", method: "PATCH", host: "api.example.com", origin: []string{"https://evil.example"}, allowed: false},
		{name: "foreign origin, PUT", method: "PUT", host: "api.example.com", origin: []string{"https://evil.example"}, allowed: false},
		{name: "foreign origin, DELETE", method: "DELETE", host: "api.example.com", origin: []string{"https://evil.example"}, allowed: false},
		{name: "suffix of the host", method: "POST", host: "api.example.com", origin: []string{"http://api.example.com.evil.example"}, allowed: false},
		{name: "listed origin", method: "POST", host: "api.example.com", origin: []string{"https://admin.example.com"}, allowed: true},
		{name: "listed origin, other case", method: "POST", host: "api.example.com", origin: []string{"HTTPS://Admin.Example.com"}, allowed: true},
		{name: "listed host, other scheme", method: "POST", host: "api.example.com", origin: []string{"http://admin.example.com"}, allowed: false},
		{name: "missing origin", method: "POST", host: "api.example.com", allowed: true},
		{name: "null origin", method: "POST", host: "api.example.com", origin: []string{"null"}, allowed: false},
		{name: "empty origin", method: "POST", host: "api.example.com", origin: []string{""}, allowed: false},
		{name: "two origin headers", method: "POST", host: "api.example.com", origin: []string{"http://api.example.com", "http://api.example.com"}, allowed: false},
		{name: "scheme mismatch: https origin on a plain connection", method: "POST", host: "api.example.com", origin: []string{"https://api.example.com"}, allowed: false},
		{name: "scheme mismatch: http origin on TLS", method: "POST", host: "api.example.com", origin: []string{"http://api.example.com"}, tls: true, allowed: false},
		{name: "proxy header ignored without TRUST_PROXY", method: "POST", host: "api.example.com", origin: []string{"https://api.example.com"}, fwdProto: "https", allowed: false},
		{name: "proxy header honoured with TRUST_PROXY", method: "POST", host: "api.example.com", origin: []string{"https://api.example.com"}, fwdProto: "https", trustProxy: true, allowed: true},
		{name: "proxy header uses the last value", method: "POST", host: "api.example.com", origin: []string{"http://api.example.com"}, fwdProto: "https, http", trustProxy: true, allowed: true},
		{name: "proxy header with junk falls back to http", method: "POST", host: "api.example.com", origin: []string{"http://api.example.com"}, fwdProto: "gopher", trustProxy: true, allowed: true},
		{name: "foreign origin with TRUST_PROXY", method: "POST", host: "api.example.com", origin: []string{"https://evil.example"}, fwdProto: "https", trustProxy: true, allowed: false},
	}
	for _, tc := range cases {
		r := httptest.NewRequest(tc.method, "/x", nil)
		r.Host = tc.host
		for _, v := range tc.origin {
			r.Header.Add("Origin", v)
		}
		if tc.fwdProto != "" {
			r.Header.Set("X-Forwarded-Proto", tc.fwdProto)
		}
		if tc.tls {
			r.TLS = &tls.ConnectionState{}
		}
		cfg := config.Config{TrustProxy: tc.trustProxy, AllowedOrigins: allowed}
		if got := originAllowed(r, cfg); got != tc.allowed {
			t.Errorf("%s: originAllowed = %v, want %v", tc.name, got, tc.allowed)
		}
	}
}

func TestOriginCheckThroughServer(t *testing.T) {
	var reached bool
	routes := func(mux *http.ServeMux) {
		mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) { reached = true })
	}
	h := newServer(config.Config{}, discard(), okPinger(), time.Second, routes).Handler

	do := func(method, origin string) *httptest.ResponseRecorder {
		reached = false
		r := httptest.NewRequest(method, "/echo", nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}

	rec := do("POST", "https://evil.example")
	if rec.Code != 403 || reached || !strings.Contains(rec.Body.String(), `"cross-origin request refused"`) {
		t.Errorf("foreign POST: %d reached=%v %s", rec.Code, reached, rec.Body)
	}
	if rec := do("POST", ""); rec.Code != 200 || !reached {
		t.Errorf("POST without Origin: %d reached=%v", rec.Code, reached)
	}
	if rec := do("POST", "http://example.com"); rec.Code != 200 {
		t.Errorf("same-origin POST: %d", rec.Code)
	}
	// Safe methods are never checked: a foreign page may read (the cookie is
	// SameSite=Lax and nothing here sets CORS headers, so it cannot see it).
	for _, m := range []string{"GET", "HEAD", "OPTIONS"} {
		if rec := do(m, "https://evil.example"); rec.Code != 200 {
			t.Errorf("foreign %s: %d, want 200", m, rec.Code)
		}
	}
	// The health endpoints stay reachable with or without an Origin.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 200 {
		t.Errorf("healthz: %d", rec.Code)
	}
}
