package httpserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/config"
)

// A handler that flushes its headers before writing anything, as a streaming
// handler does, has started the response. A panic after that must cut the
// connection, not append an error body to a 200.
func TestPanicAfterFlushAbortsConnection(t *testing.T) {
	routes := func(mux *http.ServeMux) {
		mux.HandleFunc("/flushfirst", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Errorf("flush: %v", err)
			}
			panic("boom after flush")
		})
	}
	ts := httptest.NewServer(newServer(config.Config{}, discard(), okPinger(), time.Second, routes).Handler)
	defer ts.Close()

	res, err := http.Get(ts.URL + "/flushfirst")
	if err != nil {
		return // connection cut before the response was read: aborted
	}
	defer res.Body.Close()
	b, readErr := io.ReadAll(res.Body)
	if strings.Contains(string(b), "statusCode") {
		t.Fatalf("error body appended to a started response: %q", b)
	}
	if readErr == nil {
		t.Fatalf("response ended cleanly instead of being aborted: %q", b)
	}
}

// Flushing through the wrapper must still reach the client, and must be
// available both through http.ResponseController and the http.Flusher interface.
func TestFlushReachesClientThroughWrapper(t *testing.T) {
	release := make(chan struct{})
	routes := func(mux *http.ServeMux) {
		mux.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := w.(http.Flusher); !ok {
				t.Errorf("wrapped writer does not implement http.Flusher")
			}
			_, _ = io.WriteString(w, "first\n")
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Errorf("flush: %v", err)
			}
			<-release
		})
	}
	ts := httptest.NewServer(newServer(config.Config{}, discard(), okPinger(), time.Second, routes).Handler)
	defer ts.Close()
	defer close(release)

	res, err := http.Get(ts.URL + "/stream")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer res.Body.Close()

	got := make(chan string, 1)
	go func() {
		buf := make([]byte, 6)
		_, _ = io.ReadFull(res.Body, buf)
		got <- string(buf)
	}()
	select {
	case s := <-got:
		if s != "first\n" {
			t.Fatalf("got %q, want the flushed chunk", s)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("flushed chunk did not reach the client while the handler was still running")
	}
}
