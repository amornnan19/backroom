package auth_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
)

func trustProxy(c *configT, o *auth.Options) { c.TrustProxy = true; o.TrustProxy = true }

// hammer logs in (3 goroutines at most: every in-flight attempt is charged to
// the account throttle before it is verified, and 5 would lock the account).
// It logs in as email with password from n goroutines until stop is
// closed, and counts the logins that succeeded.
func hammer(e *env, n int, email, pw string, stop <-chan struct{}) (wait func(), successes *atomic.Int64) {
	var wg sync.WaitGroup
	successes = new(atomic.Int64)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if r := e.login(email, pw); r.status == 200 {
					successes.Add(1)
				}
			}
		}()
	}
	return wg.Wait, successes
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Item 1: a login that verified the old password must not leave a session
// behind when a reset or a change commits while it is in flight.
func TestLoginRacingAResetLeavesNoSession(t *testing.T) {
	e := newEnv(t)
	token := resetToken(t, e, ownerEmail)

	stop := make(chan struct{})
	wait, successes := hammer(e, 3, ownerEmail, seed.DevPassword, stop)
	waitFor(t, "logins to be in flight", func() bool { return successes.Load() >= 3 })

	if r := e.do("POST", "/api/v1/auth/password/reset", map[string]string{"token": token, "new_password": newPassword}); r.status != 204 {
		t.Fatalf("reset: %d %s", r.status, r.body)
	}
	close(stop)
	wait()

	if n := e.count(`select count(*) from sessions where staff_id = $1`, e.staffID(ownerEmail)); n != 0 {
		t.Errorf("%d sessions made with the old password survived the reset", n)
	}
}

func TestLoginRacingAPasswordChangeLeavesOnlyTheCallersSession(t *testing.T) {
	e := newEnv(t)
	cur := e.signIn(ownerEmail)

	stop := make(chan struct{})
	wait, successes := hammer(e, 3, ownerEmail, seed.DevPassword, stop)
	waitFor(t, "logins to be in flight", func() bool { return successes.Load() >= 3 })

	if r := cur.do("POST", "/api/v1/auth/password", map[string]string{"current_password": seed.DevPassword, "new_password": newPassword}); r.status != 204 {
		t.Fatalf("change: %d %s", r.status, r.body)
	}
	close(stop)
	wait()

	if n := e.count(`select count(*) from sessions where staff_id = $1`, e.staffID(ownerEmail)); n != 1 {
		t.Errorf("%d sessions for the member after the change, want only the caller's", n)
	}
	if r := e.do("GET", "/api/v1/auth/me", nil, withCookie(cur.token)); r.status != 200 {
		t.Errorf("the caller's session: %d", r.status)
	}
}

// Item 2: the reply to forgot comes before any work that depends on the account.
func TestForgotRepliesBeforeTheAccountIsLookedAt(t *testing.T) {
	e := newEnv(t)
	release := e.h.BlockWorkers()
	defer release()

	if r := e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": ownerEmail}); r.status != 204 {
		t.Fatalf("status %d", r.status)
	}
	if n := e.count(`select count(*) from password_resets`); n != 0 {
		t.Fatalf("a reset row existed when the 204 arrived (%d): the work is not in the background", n)
	}
	e.mail.expectNoMail(t)
	release()
	e.mail.expectMail(t)
	e.h.WaitIdle(t)
	if n := e.count(`select count(*) from password_resets`); n != 1 {
		t.Errorf("%d reset rows after the worker ran, want 1", n)
	}
}

func TestForgotTimingDoesNotRevealTheAccount(t *testing.T) {
	timingTest(t)
	e := newSerialEnv(t, trustProxy)
	const n = 17
	for i := range n {
		e.exec(`insert into staff (email, name, password_hash) values ($1, 'K', '!')`, fmt.Sprintf("known%d@backroom.test", i))
	}
	var known, unknown []time.Duration
	for i := range n {
		for _, c := range []struct {
			email string
			dst   *[]time.Duration
		}{
			{fmt.Sprintf("known%d@backroom.test", i), &known},
			{fmt.Sprintf("unknown%d@backroom.test", i), &unknown},
		} {
			start := time.Now()
			// A distinct address per request keeps the address limit out of the way.
			addr := fmt.Sprintf("198.51.100.%d", len(known)+len(unknown)+1)
			if r := e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": c.email}, header("X-Forwarded-For", addr)); r.status != 204 {
				t.Fatalf("%s: %d", c.email, r.status)
			}
			*c.dst = append(*c.dst, time.Since(start))
		}
		// Neither the address limit (20) nor the mail channel may be hit.
		e.h.WaitIdle(t)
		<-e.mail.sent
	}
	k, u := median(known[1:]), median(unknown[1:])
	ratio := float64(k) / float64(u)
	t.Logf("median reply time: known %v, unknown %v, ratio %.2f", k, u, ratio)
	if ratio > 1.3 || ratio < 1/1.3 {
		t.Errorf("median reply time: known account %v, unknown %v (ratio %.2f, want within 1.3)", k, u, ratio)
	}
}

// Item 3: a success must not leave its own address locked.
func TestNineteenFailuresThenASuccessLeaveTheAddressUnlocked(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 19; i++ {
		if r := e.login(fmt.Sprintf("user%d@backroom.test", i), wrongPassword); r.status != 401 {
			t.Fatalf("failure %d: %d", i+1, r.status)
		}
	}
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 200 {
		t.Fatalf("the 20th attempt (a success): %d %s", r.status, r.body)
	}
	if n := e.count(`select count(*) from login_throttle where key = 'ip:127.0.0.1' and locked_until is not null`); n != 0 {
		t.Error("the address is locked after a successful login")
	}
	if r := e.login(cashierEmail, seed.DevPassword); r.status != 200 {
		t.Errorf("the next valid login: %d", r.status)
	}
	if n, _ := e.failures("ip:127.0.0.1"); n != 19 {
		t.Errorf("address failures = %d, want the 19 earlier failures", n)
	}
}

// withCleanupEvery makes handlers built afterwards clean the throttle table
// every d. Such a test must not run in parallel (it changes a package variable).
func withCleanupEvery(d time.Duration) (restore func()) { return auth.SetCleanupInterval(d) }

// The cleanup is a ticker in the handler, not part of a login.
func TestTickerCleanupKeepsALockedRowWhoseWindowIsOld(t *testing.T) {
	defer withCleanupEvery(50 * time.Millisecond)()
	e := newSerialEnv(t)
	e.exec(`insert into login_throttle (key, failures, window_started_at, locked_until)
		values ('acct:locked@backroom.test', 5, now() - interval '20 minutes', now() + interval '5 minutes'),
		       ('acct:stale@backroom.test', 2, now() - interval '20 minutes', null),
		       ('acct:lockover@backroom.test', 5, now() - interval '40 minutes', now() - interval '10 minutes'),
		       ('acct:fresh@backroom.test', 1, now(), null)`)
	waitFor(t, "the ticker to delete the stale rows", func() bool {
		_, a := e.failures("acct:stale@backroom.test")
		_, b := e.failures("acct:lockover@backroom.test")
		return !a && !b
	})
	for _, k := range []string{"acct:locked@backroom.test", "acct:fresh@backroom.test"} {
		if _, ok := e.failures(k); !ok {
			t.Errorf("%s: a row that is still needed was deleted", k)
		}
	}
	// The locked account is still locked.
	if r := e.login("locked@backroom.test", wrongPassword); r.status != 429 {
		t.Errorf("the locked account: %d", r.status)
	}
}

func TestLoginDoesNotCleanTheThrottleTable(t *testing.T) {
	e := newEnv(t) // the default interval is minutes: no run during the test
	e.exec(`insert into login_throttle (key, failures, window_started_at) values ('acct:stale@backroom.test', 1, now() - interval '1 hour')`)
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 200 {
		t.Fatalf("login: %d", r.status)
	}
	if _, ok := e.failures("acct:stale@backroom.test"); !ok {
		t.Error("a login deleted a stale throttle row: cleanup is back on the request path")
	}
}

func TestCleanupDeletesAtMostFiveHundredRowsPerRun(t *testing.T) {
	e := newEnv(t)
	e.exec(`insert into login_throttle (key, failures, window_started_at)
		select 'acct:old' || g, 1, now() - interval '1 hour' from generate_series(1, 600) g`)
	e.h.CleanupOnce()
	if n := e.count(`select count(*) from login_throttle where key like 'acct:old%'`); n != 100 {
		t.Errorf("%d stale rows left, want 100 (500 deleted per run)", n)
	}
	e.h.CleanupOnce()
	if n := e.count(`select count(*) from login_throttle where key like 'acct:old%'`); n != 0 {
		t.Errorf("%d stale rows left after a second run, want 0", n)
	}
}

func TestCleanupFailureIsLoggedAndTheTickerGoesOn(t *testing.T) {
	defer withCleanupEvery(50 * time.Millisecond)()
	e := newSerialEnv(t)
	// A trigger that makes the delete of one stale row fail (and only that one).
	e.exec(`create function no_delete() returns trigger language plpgsql as $$ begin raise exception 'no'; end $$`)
	e.exec(`create trigger no_delete before delete on login_throttle for each row when (old.key = 'acct:old') execute function no_delete()`)
	e.exec(`insert into login_throttle (key, failures, window_started_at) values ('acct:old', 1, now() - interval '1 hour')`)
	waitFor(t, "the failure to be logged", func() bool { return strings.Contains(e.logs.String(), "throttle cleanup failed") })
	// The ticker is still alive: once the trigger is gone the row is deleted.
	e.exec(`drop trigger no_delete on login_throttle`)
	waitFor(t, "the next run to delete the row", func() bool { _, ok := e.failures("acct:old"); return !ok })
}

// Item 4a.
func TestIPv6ThrottleKeysFollowTheSlash64(t *testing.T) {
	e := newEnv(t, trustProxy)
	from := func(addr, email string) resp {
		return e.login(email, wrongPassword, header("X-Forwarded-For", addr))
	}
	same := []string{"2001:db8:1:2::1", "2001:db8:1:2:ffff:eeee:dddd:9"}
	for i := 0; i < 20; i++ {
		if r := from(same[i%2], fmt.Sprintf("user%d@backroom.test", i)); r.status != 401 {
			t.Fatalf("failure %d: %d", i+1, r.status)
		}
	}
	if r := from("2001:db8:1:2:1:2:3:4", "user99@backroom.test"); r.status != 429 {
		t.Errorf("a third address in the same /64: %d, want 429", r.status)
	}
	if r := from("2001:db8:1:3::1", "user98@backroom.test"); r.status != 401 {
		t.Errorf("an address in another /64: %d, want 401", r.status)
	}
	// IPv4 stays per address.
	for i := 0; i < 20; i++ {
		from("203.0.113.7", fmt.Sprintf("v4user%d@backroom.test", i))
	}
	if r := from("203.0.113.7", "v4user99@backroom.test"); r.status != 429 {
		t.Errorf("the same IPv4 address: %d, want 429", r.status)
	}
	if r := from("203.0.113.8", "v4user98@backroom.test"); r.status != 401 {
		t.Errorf("the neighbouring IPv4 address: %d, want 401", r.status)
	}
}

// Item 9.
func TestForgotPerAccountLimit(t *testing.T) {
	e := newEnv(t)
	for _, email := range []string{ownerEmail, "nobody@backroom.test"} {
		var first resp
		var rowID string
		for i := 1; i <= 4; i++ {
			r := e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": email})
			if i == 1 {
				first = r
			}
			sameAnswer(t, fmt.Sprintf("%s request %d", email, i), first, r)
			if email == ownerEmail && i <= 3 {
				e.mail.expectMail(t)
			}
			e.h.WaitIdle(t)
			if email == ownerEmail && i == 3 {
				if err := e.pool.QueryRow(t.Context(), `select id::text from password_resets`).Scan(&rowID); err != nil {
					t.Fatal(err)
				}
			}
		}
		e.mail.expectNoMail(t) // the 4th request queued nothing
		if email == ownerEmail {
			var now string
			if err := e.pool.QueryRow(t.Context(), `select id::text from password_resets`).Scan(&now); err != nil || now != rowID {
				t.Errorf("the 4th request created a new reset row (%v)", err)
			}
		}
	}
	if n := e.count(`select count(*) from password_resets`); n != 1 {
		t.Errorf("%d reset rows, want 1", n)
	}
	// A different spelling of the same email shares the limit.
	r := e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": " OWNER@Backroom.test"})
	e.h.WaitIdle(t)
	e.mail.expectNoMail(t)
	if r.status != 204 {
		t.Errorf("status %d", r.status)
	}
}

// Item 2 and 22: the bounded queue and its workers.
func TestForgotQueueFullStillAnswers204(t *testing.T) {
	e := newEnv(t, trustProxy)
	release := e.h.BlockWorkers()
	defer release()
	send := func(i int) resp {
		return e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": fmt.Sprintf("q%d@backroom.test", i)},
			header("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i%250+1)))
	}
	// Two jobs are held by the workers, 64 wait in the queue.
	for i := 0; i < 66; i++ {
		if r := send(i); r.status != 204 {
			t.Fatalf("request %d: %d", i, r.status)
		}
	}
	if strings.Contains(e.logs.String(), "password reset queue full") {
		t.Fatal("the queue reported full too early")
	}
	r := send(66)
	if r.status != 204 || len(r.body) != 0 {
		t.Errorf("request on a full queue: %d %q", r.status, r.body)
	}
	out := e.logs.String()
	if strings.Count(out, "password reset queue full") != 1 {
		t.Errorf("want exactly one queue-full warning:\n%s", out)
	}
	if strings.Contains(out, "q66@") || strings.Contains(out, "backroom.test") {
		t.Error("the warning leaks the email")
	}
	release()
	e.h.WaitIdle(t)
}

func TestForgotWorkerSurvivesAPanickingMailer(t *testing.T) {
	e := newEnv(t)
	e.mail.panicNext.Store(true)
	e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": ownerEmail})
	e.mail.expectMail(t)
	e.h.WaitIdle(t)
	out := e.logs.String()
	if !strings.Contains(out, "password reset job panicked") {
		t.Fatalf("the panic was not logged:\n%s", out)
	}
	if strings.Contains(out, "backroom.test") || strings.Contains(out, "reset-password") || strings.Contains(out, "mailer exploded") {
		t.Error("the panic log holds request data")
	}
	// The next job still runs, and the server still answers.
	e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": cashierEmail})
	if m := e.mail.expectMail(t); m.to != cashierEmail {
		t.Errorf("next mail went to %q", m.to)
	}
	if r := e.do("GET", "/healthz", nil); r.status != 200 {
		t.Errorf("healthz: %d", r.status)
	}
}

func TestCloseWaitsForQueuedJobs(t *testing.T) {
	e := newEnv(t)
	release := e.h.BlockWorkers()
	defer release()
	for _, email := range []string{ownerEmail, cashierEmail, managerEmail} {
		e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": email})
	}
	if e.h.Pending() != 3 {
		t.Fatalf("%d jobs pending, want 3", e.h.Pending())
	}

	// A Close that gives up cancels the jobs (see TestCloseCancelsAWorkerBlockedInAJob);
	// one that does not wait for them to run.
	done := make(chan error, 1)
	go func() { done <- e.h.Close(context.Background()) }()
	select {
	case err := <-done:
		t.Fatalf("Close returned (%v) before the queued jobs ran", err)
	case <-time.After(150 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Close: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not return after the jobs were released")
	}
	for range 3 {
		e.mail.expectMail(t)
	}
	if n := e.count(`select count(*) from password_resets`); n != 3 {
		t.Errorf("%d reset rows, want 3", n)
	}
	// After Close a request is still answered and nothing is queued.
	if r := e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": "late@backroom.test"}); r.status != 204 {
		t.Errorf("after Close: %d", r.status)
	}
}

// Item 8.
func TestCookieNameFollowsCookieSecure(t *testing.T) {
	e := newEnv(t, func(c *configT, o *auth.Options) { o.CookieSecure = true })
	r := e.login(ownerEmail, seed.DevPassword)
	c := r.sessionCookie()
	if r.status != 200 || c == nil || c.Name != auth.SecureCookieName || !c.Secure || c.Path != "/" || c.Domain != "" || !c.HttpOnly {
		t.Fatalf("secure login: %d cookie %+v", r.status, c)
	}
	if len(r.cookies) != 1 {
		t.Errorf("%d cookies set, want 1", len(r.cookies))
	}
	me := func(name string) int {
		return e.do("GET", "/api/v1/auth/me", nil, withNamedCookie(name, c.Value)).status
	}
	if got := me(auth.SecureCookieName); got != 200 {
		t.Errorf("the configured name: %d", got)
	}
	if got := me(auth.CookieName); got != 401 {
		t.Errorf("the plain name with a secure configuration: %d, want it ignored", got)
	}
	// Logout clears the same name with the same attributes.
	out := e.do("POST", "/api/v1/auth/logout", nil, withNamedCookie(auth.SecureCookieName, c.Value), header("X-CSRF-Token", e.csrfOf(t, auth.SecureCookieName, c.Value)))
	cc := out.sessionCookie()
	if out.status != 204 || cc == nil || cc.Name != auth.SecureCookieName || cc.MaxAge >= 0 || !cc.Secure || cc.Path != "/" {
		t.Errorf("logout: %d cookie %+v", out.status, cc)
	}
}

func (e *env) csrfOf(t *testing.T, name, token string) string {
	t.Helper()
	r := e.do("GET", "/api/v1/auth/me", nil, withNamedCookie(name, token))
	csrf, _ := r.data()["csrf_token"].(string)
	return csrf
}

func TestSecureNamedCookieIsIgnoredWithoutCookieSecure(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)
	if r := e.do("GET", "/api/v1/auth/me", nil, withNamedCookie(auth.SecureCookieName, s.token)); r.status != 401 {
		t.Errorf("the __Host- name with COOKIE_SECURE=false: %d, want it ignored", r.status)
	}
}

// Item 11.
func TestRequestRejectedForCSRFDoesNotExtendTheSession(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)
	e.exec(`update sessions set last_seen_at = now() - interval '5 minutes'`)
	var before time.Time
	if err := e.pool.QueryRow(t.Context(), `select last_seen_at from sessions`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	for _, opts := range [][]reqOpt{nil, {header("X-CSRF-Token", "wrong")}} {
		r := e.do("PATCH", "/api/v1/auth/me", map[string]string{"name": "X"}, append([]reqOpt{withCookie(s.token)}, opts...)...)
		if r.status != 403 {
			t.Fatalf("status %d", r.status)
		}
	}
	var after time.Time
	if err := e.pool.QueryRow(t.Context(), `select last_seen_at from sessions`).Scan(&after); err != nil || !after.Equal(before) {
		t.Fatalf("a request rejected for CSRF moved last_seen_at from %v to %v (%v)", before, after, err)
	}
	if r := s.do("PATCH", "/api/v1/auth/me", map[string]string{"name": "X"}); r.status != 200 {
		t.Fatalf("with the right token: %d", r.status)
	}
	if err := e.pool.QueryRow(t.Context(), `select last_seen_at from sessions`).Scan(&after); err != nil || !after.After(before) {
		t.Errorf("a request that passed CSRF did not refresh last_seen_at (%v -> %v)", before, after)
	}
}
