package httpserver

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/config"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// accessLines waits for the access line of path and returns it.
func accessLine(t *testing.T, b *lockedBuffer, path string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var found []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
			var m map[string]any
			if json.Unmarshal([]byte(line), &m) == nil && m["msg"] == "request" && m["path"] == path {
				found = append(found, m)
			}
		}
		if len(found) == 1 {
			return found[0]
		}
		if len(found) > 1 || time.Now().After(deadline) {
			t.Fatalf("%s: want one access line, got %d: %s", path, len(found), b.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAccessLogMarksAbortedRequests(t *testing.T) {
	logs := &lockedBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	routes := func(mux *http.ServeMux) {
		testRoutes(mux)
		mux.HandleFunc("/flushfirst", func(w http.ResponseWriter, r *http.Request) {
			_ = http.NewResponseController(w).Flush()
			panic("boom after flush")
		})
		mux.HandleFunc("/abort", func(w http.ResponseWriter, r *http.Request) { panic(http.ErrAbortHandler) })
	}
	ts := httptest.NewServer(newServer(config.Config{}, log, okPinger(), time.Second, routes).Handler)
	defer ts.Close()

	for _, path := range []string{"/partial", "/flushfirst", "/abort", "/healthz", "/boom"} {
		res, err := http.Get(ts.URL + path)
		if err == nil {
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
		}
	}

	for _, path := range []string{"/partial", "/flushfirst", "/abort"} {
		line := accessLine(t, logs, path)
		if line["aborted"] != true {
			t.Errorf("%s: want aborted=true: %v", path, line)
		}
	}
	for path, status := range map[string]float64{"/healthz": 200, "/boom": 500} {
		line := accessLine(t, logs, path)
		if _, ok := line["aborted"]; ok {
			t.Errorf("%s: unexpected aborted attribute: %v", path, line)
		}
		if line["status"] != status {
			t.Errorf("%s: status %v, want %v", path, line["status"], status)
		}
	}
	if line := accessLine(t, logs, "/partial"); line["status"] != float64(200) {
		t.Errorf("aborted status changed: %v", line)
	}
}
