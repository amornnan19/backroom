package auth_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/auth/password"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
)

const resetPath = "/api/v1/auth/password/reset"

func resetBody(token string) map[string]string {
	return map[string]string{"token": token, "new_password": newPassword}
}

// Item 7. Serial: it counts the hashes of the whole process.
func TestResetWithADeadTokenHashesNothing(t *testing.T) {
	e := newSerialEnv(t)
	live := resetToken(t, e, ownerEmail)
	expired := resetToken(t, e, cashierEmail)
	e.exec(`update password_resets set expires_at = now() - interval '1 second' where staff_id = $1`, e.staffID(cashierEmail))
	late := resetToken(t, e, managerEmail)
	e.exec(`update staff set is_active = false where email = $1`, managerEmail)

	before := password.Computations()
	for name, token := range map[string]string{
		"unknown":  strings.Repeat("C", 43),
		"expired":  expired,
		"inactive": late,
	} {
		if r := e.do("POST", resetPath, resetBody(token)); r.status != 422 || len(r.fieldErrors("token")) != 1 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if n := password.Computations() - before; n != 0 {
		t.Fatalf("%d Argon2 computations for tokens that cannot work, want 0", n)
	}

	// The counter does count: a live token costs one hash.
	if r := e.do("POST", resetPath, resetBody(live)); r.status != 204 {
		t.Fatalf("live token: %d %s", r.status, r.body)
	}
	if n := password.Computations() - before; n != 1 {
		t.Errorf("%d computations for a live token, want 1", n)
	}
	// A used token is dead again.
	before = password.Computations()
	if r := e.do("POST", resetPath, resetBody(live)); r.status != 422 {
		t.Errorf("reuse: %d", r.status)
	}
	if n := password.Computations() - before; n != 0 {
		t.Errorf("%d computations for a used token, want 0", n)
	}
}

// Item 8. Serial for the same counter.
func TestResetIsThrottledByAddressBeforeAnyLookup(t *testing.T) {
	e := newSerialEnv(t)
	live := resetToken(t, e, ownerEmail)
	for i := 1; i <= 20; i++ {
		junk := strings.Repeat(string(rune('A'+i%26)), 42) + "x"
		if r := e.do("POST", resetPath, resetBody(junk)); r.status != 422 {
			t.Fatalf("request %d: %d %s", i, r.status, r.body)
		}
	}
	before := password.Computations()
	r := e.do("POST", resetPath, resetBody(live))
	if r.status != 429 || r.json()["message"] != "too many attempts" {
		t.Fatalf("21st request with a live token: %d %s", r.status, r.body)
	}
	if secs, err := strconv.Atoi(r.header.Get("Retry-After")); err != nil || secs < 890 || secs > 900 {
		t.Errorf("Retry-After = %q, want about 900", r.header.Get("Retry-After"))
	}
	if n := password.Computations() - before; n != 0 {
		t.Errorf("a throttled request was hashed (%d)", n)
	}
	if n := e.count(`select count(*) from password_resets where used_at is not null`); n != 0 {
		t.Error("a throttled request used the token")
	}
	if n, _ := e.failures("reset:127.0.0.1"); n != 20 {
		t.Errorf("reset key failures = %d, want 20 (a refused request is not counted again)", n)
	}
}

// Item 9. Serial: it occupies every hashing slot of the process.
func TestSaturatedHashingAnswersBusyTheSameForEveryEmail(t *testing.T) {
	e := newSerialEnv(t)
	defer password.SetWaitLimit(300 * time.Millisecond)()
	var once sync.Once
	free := password.HoldSlots()
	release := func() { once.Do(free) }
	defer release()

	client := &http.Client{Timeout: 5 * time.Second} // the test's own deadline
	attempt := func(email string) (resp, time.Duration) {
		t.Helper()
		req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/auth/login",
			strings.NewReader(`{"email":"`+email+`","password":"`+seed.DevPassword+`"}`))
		req.Header.Set("Content-Type", "application/json")
		start := time.Now()
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("login for %s did not answer within its deadline: %v", email, err)
		}
		defer res.Body.Close()
		var b strings.Builder
		buf := make([]byte, 512)
		for {
			n, err := res.Body.Read(buf)
			b.Write(buf[:n])
			if err != nil {
				break
			}
		}
		return resp{status: res.StatusCode, header: res.Header, body: []byte(b.String()), cookies: res.Cookies()}, time.Since(start)
	}

	known, dk := attempt(ownerEmail)
	unknown, du := attempt("nobody@backroom.test")
	for name, c := range map[string]struct {
		r resp
		d time.Duration
	}{"known": {known, dk}, "unknown": {unknown, du}} {
		if c.r.status != 503 || c.r.header.Get("Retry-After") != "5" || c.r.json()["message"] != "server busy" {
			t.Errorf("%s email: %d Retry-After %q %s", name, c.r.status, c.r.header.Get("Retry-After"), c.r.body)
		}
		if c.d < 250*time.Millisecond || c.d > 3*time.Second {
			t.Errorf("%s email answered after %v, want about the wait limit (300ms)", name, c.d)
		}
		if c.r.cookieValue() != "" {
			t.Errorf("%s email: a session cookie was set", name)
		}
	}
	sameAnswer(t, "known vs unknown email", known, unknown)
	if n := e.count(`select count(*) from sessions`); n != 0 {
		t.Errorf("%d sessions after refused logins", n)
	}

	// The refusal is momentary: with the slots free again the same login works.
	release()
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 200 {
		t.Errorf("login after the slots were freed: %d %s", r.status, r.body)
	}
}

// Item 10: concurrent logins on a hash with old parameters all succeed, though
// only one of them can store the upgraded hash.
func TestConcurrentLoginsDuringARehashAllSucceed(t *testing.T) {
	e := newEnv(t)
	for round := 1; round <= 5; round++ {
		e.exec(`update staff set password_hash = $2 where email = $1`, ownerEmail, weakHash(t, seed.DevPassword))
		statuses := make([]int, 4)
		var wg sync.WaitGroup
		for i := range statuses {
			wg.Add(1)
			go func() {
				defer wg.Done()
				statuses[i] = e.login(ownerEmail, seed.DevPassword).status
			}()
		}
		wg.Wait()
		for i, s := range statuses {
			if s != 200 {
				t.Fatalf("round %d: login %d answered %d, want 200", round, i, s)
			}
		}
		var stored string
		if err := e.pool.QueryRow(t.Context(), `select password_hash from staff where email = $1`, ownerEmail).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(stored, "$argon2id$v=19$m=19456,t=2,p=1$") {
			t.Fatalf("round %d: the hash was not upgraded", round)
		}
	}
}

// A password changed while a login is rehashing still refuses that login.
func TestRehashDoesNotRescueALoginWhosePasswordChanged(t *testing.T) {
	e := newEnv(t)
	e.exec(`update staff set password_hash = $2 where email = $1`, ownerEmail, weakHash(t, seed.DevPassword))
	stop := make(chan struct{})
	wait, successes := hammer(e, 3, ownerEmail, seed.DevPassword, stop)
	waitFor(t, "logins to be in flight", func() bool { return successes.Load() >= 1 })
	token := resetToken(t, e, ownerEmail)
	if r := e.do("POST", resetPath, resetBody(token)); r.status != 204 {
		t.Fatalf("reset: %d %s", r.status, r.body)
	}
	close(stop)
	wait()
	if n := e.count(`select count(*) from sessions where staff_id = $1`, e.staffID(ownerEmail)); n != 0 {
		t.Errorf("%d sessions made with the old password survived the reset", n)
	}
}

// Item 11: no session appears after a member is deactivated, whatever login was
// already past its first checks.
func TestDeactivationDuringLoginsLeavesNoSession(t *testing.T) {
	e := newEnv(t)
	stop := make(chan struct{})
	wait, successes := hammer(e, 3, ownerEmail, seed.DevPassword, stop)
	waitFor(t, "logins to be in flight", func() bool { return successes.Load() >= 3 })

	e.exec(`update staff set is_active = false where email = $1`, ownerEmail)
	// Sessions made before the update committed are legitimate; remove them, so
	// whatever exists at the end was created after it.
	e.exec(`delete from sessions where staff_id = $1`, e.staffID(ownerEmail))
	close(stop)
	wait()

	if n := e.count(`select count(*) from sessions where staff_id = $1`, e.staffID(ownerEmail)); n != 0 {
		t.Errorf("%d sessions created after the member was deactivated", n)
	}
}

// Item 12: Authenticated is the one way in. RequireSession and RequireCSRF no
// longer exist (a compile-time fact: this file does not use them).
func TestAuthenticatedChecksCSRFAndTouchesLastSeen(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)
	mux := http.NewServeMux()
	mux.Handle("/probe", e.h.Authenticated(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.FromContext(r.Context()); !ok {
			w.WriteHeader(500)
			return
		}
		w.WriteHeader(204)
	})))
	probe := httptest.NewServer(mux)
	defer probe.Close()
	call := func(method string, withToken bool, cookie string) int {
		t.Helper()
		req, _ := http.NewRequest(method, probe.URL+"/probe", nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: cookie})
		}
		if withToken {
			req.Header.Set("X-CSRF-Token", s.csrf)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	stale := func() bool {
		return e.count(`select count(*) from sessions where last_seen_at < now() - interval '4 minutes'`) == 1
	}
	age := func() { e.exec(`update sessions set last_seen_at = now() - interval '5 minutes'`) }

	if got := call("GET", false, ""); got != 401 {
		t.Errorf("no cookie: %d", got)
	}
	age()
	if got := call("GET", false, s.token); got != 204 || stale() {
		t.Errorf("safe request: %d, last_seen_at still stale: %v", got, stale())
	}
	age()
	if got := call("POST", false, s.token); got != 403 || !stale() {
		t.Errorf("unsafe request without the token: %d, still stale: %v (want 403 and untouched)", got, stale())
	}
	if got := call("POST", true, s.token); got != 204 || stale() {
		t.Errorf("unsafe request with the token: %d, still stale: %v", got, stale())
	}
}

// Item 13: Close, once its own context has ended, stops a worker that is
// blocked inside a job.
func TestCloseCancelsAWorkerBlockedInAJob(t *testing.T) {
	e := newEnv(t)
	e.mail.hold.Store(true)
	if r := e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": ownerEmail}); r.status != 204 {
		t.Fatalf("forgot: %d", r.status)
	}
	e.mail.expectMail(t) // the worker is now inside the mailer, waiting for its context
	if e.h.Pending() != 1 {
		t.Fatalf("%d jobs pending, want 1", e.h.Pending())
	}

	short, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := e.h.Close(short); err == nil {
		t.Fatal("Close returned nil while a job was blocked")
	}
	// The job's budget is 15 seconds; WaitIdle fails after 10, so only the
	// cancellation by Close can end it in time.
	e.h.WaitIdle(t)
	done := make(chan error, 1)
	go func() { done <- e.h.Close(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("second Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a worker goroutine is still running after Close's context ended")
	}
}
