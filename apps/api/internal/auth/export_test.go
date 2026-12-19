package auth

import (
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
)

// BlockWorkers makes the reset workers wait for release before each job. It
// returns release, which is idempotent.
func (h *Handler) BlockWorkers() (release func()) {
	ch := make(chan struct{})
	h.gate.Store(&ch)
	var once sync.Once
	return func() { once.Do(func() { close(ch) }) }
}

// WaitIdle waits until no reset job is queued or running.
func (h *Handler) WaitIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for h.pending.Load() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("reset jobs did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Pending is the number of queued or running reset jobs.
func (h *Handler) Pending() int64 { return h.pending.Load() }

// SetCleanupInterval changes how often handlers built afterwards delete stale
// throttle rows, and returns a function that restores it. Call it only from a
// test that does not run in parallel.
func SetCleanupInterval(d time.Duration) (restore func()) {
	old := cleanupInterval
	cleanupInterval = d
	return func() { cleanupInterval = old }
}

// CleanupOnce runs one throttle cleanup now.
func (h *Handler) CleanupOnce() { h.cleanup(time.Now()) }

// ReserveOnce charges one attempt to a key with a limit it cannot reach.
func (h *Handler) ReserveOnce(key string) error {
	r := httptest.NewRequestWithContext(h.ctx, "POST", "/", nil)
	return h.reserve(r, time.Now(), rule{key: key, limit: 1 << 30})
}

// ReleaseOnce deletes the throttle key an account key "acct:"+email names,
// the way a successful login does.
func (h *Handler) ReleaseOnce(email string) error {
	r := httptest.NewRequestWithContext(h.ctx, "POST", "/", nil)
	return h.tx(h.ctx, func(q *dbgen.Queries) error { return h.release(q, r, email, "") })
}
