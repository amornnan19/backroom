package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/config"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

func okPinger() Pinger { return fakePinger(func(context.Context) error { return nil }) }

// testRoutes adds handlers that exist only for tests.
func testRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/boom", func(w http.ResponseWriter, r *http.Request) { panic("boom") })
	mux.HandleFunc("/partial", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))
		_ = http.NewResponseController(w).Flush()
		panic("boom after write")
	})
	mux.HandleFunc("/id", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(httpx.RequestID(r.Context())))
	})
}

func testServer(t *testing.T, log *slog.Logger) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(newServer(config.Config{}, log, okPinger(), time.Second, testRoutes).Handler)
	t.Cleanup(ts.Close)
	return ts
}

func TestPanicRecoveredThroughServer(t *testing.T) {
	ts := testServer(t, discard())

	res, err := http.Get(ts.URL + "/boom")
	if err != nil {
		t.Fatalf("GET /boom: %v", err)
	}
	var body map[string]any
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 500 || body["statusCode"] != float64(500) || body["message"] != "internal server error" {
		t.Fatalf("panic response: %d %v", res.StatusCode, body)
	}

	res, err = http.Get(ts.URL + "/healthz")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("next request: %v %v", res, err)
	}
	res.Body.Close()
}

func TestPanicAfterPartialWriteAbortsConnection(t *testing.T) {
	ts := testServer(t, discard())

	res, err := http.Get(ts.URL + "/partial")
	if err != nil {
		return // connection cut before the response was read: aborted
	}
	defer res.Body.Close()
	b, readErr := io.ReadAll(res.Body)
	if strings.Contains(string(b), `"statusCode":500`) {
		t.Fatalf("error body appended to a started response: %q", b)
	}
	if readErr == nil {
		t.Fatalf("response ended cleanly instead of being aborted: %q", b)
	}
}

func TestRequestID(t *testing.T) {
	h := newHandler(okPinger(), time.Second)
	do := func(id string) string {
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		if id != "" {
			req.Header["X-Request-Id"] = []string{id}
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Header().Get("X-Request-Id")
	}

	if got := do(""); len(got) != 32 {
		t.Errorf("generated id %q", got)
	}
	if got := do("abc-DEF_123"); got != "abc-DEF_123" {
		t.Errorf("valid id not echoed: %q", got)
	}
	if id64 := strings.Repeat("a", 64); do(id64) != id64 {
		t.Error("64-character id was not accepted")
	}
	for name, bad := range map[string]string{
		"65 characters": strings.Repeat("a", 65),
		"newline":       "abc\ndef",
		"space":         "abc def",
	} {
		got := do(bad)
		if got == bad || len(got) != 32 {
			t.Errorf("%s: invalid id not replaced: %q", name, got)
		}
	}
}

func TestRequestIDInContextMatchesHeader(t *testing.T) {
	ts := testServer(t, discard())
	res, err := http.Get(ts.URL + "/id")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if hdr := res.Header.Get("X-Request-Id"); hdr == "" || string(b) != hdr {
		t.Fatalf("context id %q, header %q", b, hdr)
	}
}

func TestUnknownPathIs404InErrorShape(t *testing.T) {
	h := newHandler(okPinger(), time.Second)
	res, body := get(t, h, "/nope")
	if res.StatusCode != 404 || body["statusCode"] != float64(404) || body["message"] != "not found" {
		t.Fatalf("404: %d %v", res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content type %q", ct)
	}
}

func TestAccessLogOnPanicHasStatus500AndNoQuery(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	h := newServer(config.Config{}, log, okPinger(), time.Second, testRoutes).Handler

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/boom?token=hunter2", nil))

	var access []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if m["msg"] == "request" {
			access = append(access, m)
		}
	}
	if len(access) != 1 {
		t.Fatalf("want one access line, got %d: %s", len(access), buf.String())
	}
	if access[0]["status"] != float64(500) || access[0]["path"] != "/boom" {
		t.Fatalf("access line: %v", access[0])
	}
	if strings.Contains(buf.String(), "hunter2") || strings.Contains(buf.String(), "token") {
		t.Fatalf("query string leaked into logs: %s", buf.String())
	}
}

func TestStatusWriterKeepsFirstStatus(t *testing.T) {
	rec := httptest.NewRecorder()
	sw := &statusWriter{ResponseWriter: rec}
	sw.WriteHeader(http.StatusTeapot)
	sw.WriteHeader(http.StatusInternalServerError)
	if sw.status != http.StatusTeapot {
		t.Fatalf("status %d", sw.status)
	}
	sw2 := &statusWriter{ResponseWriter: httptest.NewRecorder()}
	_, _ = sw2.Write([]byte("x"))
	if !sw2.wroteHeader || sw2.status != http.StatusOK {
		t.Fatalf("implicit 200 not recorded: %+v", sw2)
	}
	if sw2.Unwrap() == nil {
		t.Fatal("Unwrap returned nil")
	}
}
