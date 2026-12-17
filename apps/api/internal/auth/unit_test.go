package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCookieAttributes(t *testing.T) {
	now := time.Now()
	for _, secure := range []bool{true, false} {
		h := &Handler{opts: Options{CookieSecure: secure}}
		rec := httptest.NewRecorder()
		h.setCookie(rec, "tok", now.Add(7*24*time.Hour), now)
		set := rec.Header().Get("Set-Cookie")
		for _, want := range []string{CookieName + "=tok", "Path=/", "Max-Age=604800", "HttpOnly", "SameSite=Lax"} {
			if !strings.Contains(set, want) {
				t.Errorf("secure=%v: %q lacks %q", secure, set, want)
			}
		}
		if strings.Contains(set, "Domain") {
			t.Errorf("secure=%v: %q has a Domain attribute", secure, set)
		}
		if got := strings.Contains(set, "Secure"); got != secure {
			t.Errorf("secure=%v: Secure attribute present = %v in %q", secure, got, set)
		}

		rec = httptest.NewRecorder()
		h.clearCookie(rec)
		set = rec.Header().Get("Set-Cookie")
		for _, want := range []string{CookieName + "=;", "Max-Age=0", "HttpOnly", "SameSite=Lax", "Path=/"} {
			if !strings.Contains(set, want) {
				t.Errorf("secure=%v: clearing cookie %q lacks %q", secure, set, want)
			}
		}
		if got := strings.Contains(set, "Secure"); got != secure {
			t.Errorf("secure=%v: clearing cookie Secure = %v", secure, got)
		}
	}
	// An already expired session is cleared, never set with a negative age.
	h := &Handler{}
	rec := httptest.NewRecorder()
	h.setCookie(rec, "tok", now.Add(-time.Hour), now)
	if set := rec.Header().Get("Set-Cookie"); !strings.Contains(set, "Max-Age=0") {
		t.Errorf("expired cookie: %q", set)
	}
}

func TestClientAddr(t *testing.T) {
	cases := []struct {
		name       string
		remote     string
		xff        []string
		trustProxy bool
		want       string
	}{
		{"remote host", "203.0.113.7:51000", nil, false, "203.0.113.7"},
		{"forwarded header ignored without TRUST_PROXY", "203.0.113.7:51000", []string{"198.51.100.9"}, false, "203.0.113.7"},
		{"last entry with TRUST_PROXY", "10.0.0.2:80", []string{"1.1.1.1, 198.51.100.9"}, true, "198.51.100.9"},
		{"spoofed first entry", "10.0.0.2:80", []string{"6.6.6.6, 198.51.100.9"}, true, "198.51.100.9"},
		{"last header line", "10.0.0.2:80", []string{"6.6.6.6", "198.51.100.9"}, true, "198.51.100.9"},
		{"absent header", "10.0.0.2:80", nil, true, "10.0.0.2"},
		{"junk header falls back", "10.0.0.2:80", []string{"not-an-ip"}, true, "10.0.0.2"},
		{"empty header falls back", "10.0.0.2:80", []string{""}, true, "10.0.0.2"},
		{"ipv6 remote", "[2001:db8::1]:443", nil, false, "2001:db8::1"},
		{"ipv6 forwarded", "10.0.0.2:80", []string{"2001:DB8::2"}, true, "2001:db8::2"},
		{"mapped ipv4", "[::ffff:192.0.2.1]:80", nil, false, "192.0.2.1"},
		{"zone is dropped", "[fe80::1%eth0]:80", nil, false, "fe80::1"},
		{"no port", "192.0.2.5", nil, false, "192.0.2.5"},
		{"unparseable", "garbage", nil, false, "unknown"},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = c.remote
		for _, v := range c.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := ClientAddr(r, c.trustProxy); got != c.want {
			t.Errorf("%s: ClientAddr = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTokens(t *testing.T) {
	raw, hash, err := newToken()
	if err != nil || !tokenShape(raw) || len(hash) != 32 {
		t.Fatalf("newToken: %q %d %v", raw, len(hash), err)
	}
	raw2, _, _ := newToken()
	if raw == raw2 {
		t.Error("two tokens are equal")
	}
	for _, bad := range []string{"", "short", strings.Repeat("a", 42), strings.Repeat("a", 44), strings.Repeat("+", 43), strings.Repeat("a", 42) + "="} {
		if tokenShape(bad) {
			t.Errorf("tokenShape(%q) = true", bad)
		}
	}
}
