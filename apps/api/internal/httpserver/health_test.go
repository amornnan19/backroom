package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/config"
)

type fakePinger func(ctx context.Context) error

func (f fakePinger) Ping(ctx context.Context) error { return f(ctx) }

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func get(t *testing.T, h http.Handler, path string) (*http.Response, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	res := rec.Result()
	var body map[string]any
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("decode body of %s: %v", path, err)
	}
	return res, body
}

func newHandler(db Pinger, timeout time.Duration) http.Handler {
	return newServer(config.Config{}, discard(), db, timeout, nil).Handler
}

func TestHealthDatabaseUp(t *testing.T) {
	h := newHandler(fakePinger(func(context.Context) error { return nil }), time.Second)

	res, body := get(t, h, "/healthz")
	if res.StatusCode != 200 || body["status"] != "ok" || body["database"] != "up" {
		t.Fatalf("healthz: %d %v", res.StatusCode, body)
	}
	res, body = get(t, h, "/readyz")
	if res.StatusCode != 200 || body["status"] != "ready" {
		t.Fatalf("readyz: %d %v", res.StatusCode, body)
	}
}

func TestHealthDatabaseDown(t *testing.T) {
	h := newHandler(fakePinger(func(context.Context) error { return errors.New("secret detail") }), time.Second)

	res, body := get(t, h, "/healthz")
	if res.StatusCode != 200 || body["database"] != "down" {
		t.Fatalf("healthz: %d %v", res.StatusCode, body)
	}
	res, body = get(t, h, "/readyz")
	if res.StatusCode != 503 || body["statusCode"] != float64(503) || body["message"] != "database unavailable" {
		t.Fatalf("readyz: %d %v", res.StatusCode, body)
	}
}

func TestPingTimeout(t *testing.T) {
	h := newHandler(fakePinger(func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			return nil
		}
	}), 50*time.Millisecond)

	start := time.Now()
	res, body := get(t, h, "/readyz")
	if res.StatusCode != 503 {
		t.Fatalf("readyz: %d %v", res.StatusCode, body)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("ping was not cut off: took %s", d)
	}
}

func blockingPinger() Pinger {
	return fakePinger(func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
			return nil
		}
	})
}

func TestPingTimeoutOnBothEndpoints(t *testing.T) {
	if defaultPingTimeout != 2*time.Second {
		t.Fatalf("defaultPingTimeout = %s", defaultPingTimeout)
	}
	h := newHandler(blockingPinger(), 50*time.Millisecond)
	for _, path := range []string{"/healthz", "/readyz"} {
		start := time.Now()
		_, body := get(t, h, path)
		if d := time.Since(start); d > time.Second {
			t.Errorf("%s: ping was not cut off: took %s", path, d)
		}
		if body["database"] == "up" || body["status"] == "ready" {
			t.Errorf("%s: reported healthy after timeout: %v", path, body)
		}
	}
}

func TestPingErrorNotLeaked(t *testing.T) {
	h := newHandler(fakePinger(func(context.Context) error { return errors.New("secret detail") }), time.Second)
	for _, path := range []string{"/healthz", "/readyz"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if strings.Contains(rec.Body.String(), "secret") {
			t.Errorf("%s leaks the ping error: %q", path, rec.Body.String())
		}
	}
}

func TestHealthzBodyBytes(t *testing.T) {
	h := newHandler(okPinger(), time.Second)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if got := rec.Body.String(); got != `{"status":"ok","database":"up"}`+"\n" {
		t.Fatalf("body %q", got)
	}
}

func TestMethods(t *testing.T) {
	h := newHandler(okPinger(), time.Second)
	for _, path := range []string{"/healthz", "/readyz"} {
		res, body := func() (*http.Response, map[string]any) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))
			res := rec.Result()
			var b map[string]any
			_ = json.NewDecoder(res.Body).Decode(&b)
			return res, b
		}()
		if res.StatusCode != 405 || body["statusCode"] != float64(405) || body["message"] != "method not allowed" {
			t.Errorf("POST %s: %d %v", path, res.StatusCode, body)
		}
		if a := res.Header.Get("Allow"); a != "GET, HEAD" {
			t.Errorf("POST %s: Allow %q", path, a)
		}
		if ct := res.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("POST %s: content type %q", path, ct)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, path, nil))
		if rec.Code != 200 {
			t.Errorf("HEAD %s: %d", path, rec.Code)
		}
	}
}
