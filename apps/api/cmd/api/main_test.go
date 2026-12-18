package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// uploadDir is the directory every test server stores uploads in; the default
// one is relative to the working directory, which is the package's.
var uploadDir string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "backroom-uploads-*")
	if err != nil {
		panic(err)
	}
	uploadDir = dir
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func testEnv(addr string, extra map[string]string) func(string) string {
	m := map[string]string{
		"DATABASE_URL": "postgres://u:p@127.0.0.1:1/x",
		"HTTP_ADDR":    addr,
		"UPLOAD_DIR":   uploadDir,
	}
	for k, v := range extra {
		m[k] = v
	}
	return func(k string) string { return m[k] }
}

type running struct {
	addr   string
	cancel context.CancelFunc
	done   chan error
	stderr *bytes.Buffer
}

// start runs the server and waits until its listener is bound.
func start(t *testing.T, addr string, extra map[string]string, wrap func(http.Handler) http.Handler) *running {
	return startHooks(t, addr, extra, hooks{wrap: wrap})
}

func startHooks(t *testing.T, addr string, extra map[string]string, h hooks) *running {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r := &running{cancel: cancel, done: make(chan error, 1), stderr: &bytes.Buffer{}}
	ready := make(chan string, 1)
	go func() {
		h.ready = func(a string) { ready <- a }
		r.done <- runWith(ctx, testEnv(addr, extra), r.stderr, h)
	}()
	select {
	case r.addr = <-ready:
	case err := <-r.done:
		t.Fatalf("run exited before listening: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("server did not start")
	}
	return r
}

func TestRunMissingDatabaseURL(t *testing.T) {
	err := run(context.Background(), func(string) string { return "" }, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("expected DATABASE_URL error, got %v", err)
	}
}

func TestRunServesAndStopsWhenContextCancelled(t *testing.T) {
	r := start(t, "127.0.0.1:0", nil, nil)

	res, err := http.Get("http://" + r.addr + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(b), `"database":"down"`) {
		t.Fatalf("healthz: %d %s", res.StatusCode, b)
	}

	r.cancel()
	select {
	case err := <-r.done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after cancel")
	}
}

func TestRunRefusesAnUnusableUploadDirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	// A directory below a regular file cannot be created.
	err := run(context.Background(), testEnv("127.0.0.1:0", map[string]string{"UPLOAD_DIR": filepath.Join(file, "uploads")}), &stderr)
	if err == nil || !strings.Contains(err.Error(), "upload directory") {
		t.Fatalf("run = %v, want an error about the upload directory", err)
	}
}

func TestRunBindFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var stderr bytes.Buffer
	err = run(context.Background(), testEnv(ln.Addr().String(), nil), &stderr)
	if err == nil || !strings.Contains(err.Error(), "listen") {
		t.Fatalf("expected a listen error, got %v", err)
	}
	if strings.Contains(stderr.String(), "listening") {
		t.Fatalf("logged listening although bind failed: %s", stderr.String())
	}
	if !strings.Contains(stderr.String(), "fatal") {
		t.Fatalf("error was not reported through the logger: %s", stderr.String())
	}
}

func TestShutdownTimeoutForcesClose(t *testing.T) {
	entered := make(chan struct{})
	var once atomic.Bool
	handlerCtxDone := make(chan struct{})
	block := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/block" {
				next.ServeHTTP(w, r)
				return
			}
			if once.CompareAndSwap(false, true) {
				close(entered)
			}
			<-r.Context().Done()
			close(handlerCtxDone)
		})
	}
	r := start(t, "127.0.0.1:0", map[string]string{"SHUTDOWN_TIMEOUT": "100ms"}, block)

	go func() {
		res, err := http.Get("http://" + r.addr + "/block")
		if err == nil {
			res.Body.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("request never reached the handler")
	}

	start := time.Now()
	r.cancel()
	select {
	case err := <-r.done:
		if err == nil {
			t.Fatal("run returned nil although shutdown timed out")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not return in time after shutdown timeout")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("run took %s", d)
	}
	select {
	case <-handlerCtxDone:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight handler context was not cancelled")
	}
}

func TestPoolCloseTimeoutFailsRun(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	r := startHooks(t, "127.0.0.1:0", nil, hooks{
		closePool:        func() { <-block },
		poolCloseTimeout: 100 * time.Millisecond,
	})

	r.cancel()
	select {
	case err := <-r.done:
		if err == nil {
			t.Fatal("run returned nil although the pool did not close")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not return: pool close is not bounded")
	}
	if !strings.Contains(r.stderr.String(), "database pool close timed out") {
		t.Fatalf("missing warning in log: %s", r.stderr.String())
	}
}

func TestPoolClosedOnceAfterServerStops(t *testing.T) {
	var calls atomic.Int32
	var acceptedAtClose atomic.Bool
	var addr atomic.Value
	r := startHooks(t, "127.0.0.1:0", nil, hooks{
		closePool: func() {
			calls.Add(1)
			if c, err := net.DialTimeout("tcp", addr.Load().(string), 200*time.Millisecond); err == nil {
				c.Close()
				acceptedAtClose.Store(true)
			}
		},
	})
	addr.Store(r.addr)

	r.cancel()
	select {
	case err := <-r.done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return")
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("closer called %d times", n)
	}
	if acceptedAtClose.Load() {
		t.Fatal("pool was closed while the server still accepted connections")
	}
}
