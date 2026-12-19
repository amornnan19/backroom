package auth_test

import (
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/seed"
)

const wrongPassword = "definitely-not-it"

func TestAccountLocksAfterFiveFailures(t *testing.T) {
	e := newEnv(t)
	for i := 1; i <= 5; i++ {
		if r := e.login(ownerEmail, wrongPassword); r.status != 401 {
			t.Fatalf("failure %d: %d", i, r.status)
		}
	}
	r := e.login(ownerEmail, wrongPassword)
	if r.status != 429 || r.json()["message"] != "too many attempts" {
		t.Fatalf("6th failure: %d %s", r.status, r.body)
	}
	secs, err := strconv.Atoi(r.header.Get("Retry-After"))
	if err != nil || secs < 890 || secs > 900 {
		t.Errorf("Retry-After = %q, want about 900", r.header.Get("Retry-After"))
	}

	// The right password during the lock is still refused, and creates no session.
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 429 || r.cookieValue() != "" {
		t.Errorf("correct password during the lock: %d", r.status)
	}
	if n := e.count(`select count(*) from sessions`); n != 0 {
		t.Errorf("%d sessions created during the lock", n)
	}
	// Refused attempts are not counted again.
	if n, _ := e.failures("acct:" + ownerEmail); n != 5 {
		t.Errorf("failures = %d after refused attempts, want 5", n)
	}
	// Another account is not affected.
	if r := e.login(cashierEmail, seed.DevPassword); r.status != 200 {
		t.Errorf("another account: %d", r.status)
	}

	// When the lock and the window have passed, login works and the key is gone.
	e.exec(`update login_throttle set locked_until = now() - interval '1 second', window_started_at = now() - interval '16 minutes' where key = $1`, "acct:"+ownerEmail)
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 200 {
		t.Fatalf("login after the lock: %d %s", r.status, r.body)
	}
	if _, ok := e.failures("acct:" + ownerEmail); ok {
		t.Error("the account key survived a successful login")
	}
}

func TestUnknownEmailsAreThrottledToo(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 5; i++ {
		e.login("ghost@backroom.test", wrongPassword)
	}
	// The same 429 as for a real account: the throttle does not reveal existence.
	if r := e.login("ghost@backroom.test", wrongPassword); r.status != 429 {
		t.Errorf("6th attempt on an unknown account: %d", r.status)
	}
}

func TestFailuresOutsideTheWindowDoNotAccumulate(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 4; i++ {
		e.login(ownerEmail, wrongPassword)
	}
	e.exec(`update login_throttle set window_started_at = now() - interval '16 minutes' where key = $1`, "acct:"+ownerEmail)
	if r := e.login(ownerEmail, wrongPassword); r.status != 401 {
		t.Fatalf("attempt in a new window: %d", r.status)
	}
	if n, _ := e.failures("acct:" + ownerEmail); n != 1 {
		t.Errorf("failures = %d, want the count to restart at 1", n)
	}
}

func TestAddressLocksAfterTwentyFailures(t *testing.T) {
	e := newEnv(t)
	for i := 1; i <= 20; i++ {
		if r := e.login(fmt.Sprintf("user%d@backroom.test", i), wrongPassword); r.status != 401 {
			t.Fatalf("failure %d: %d", i, r.status)
		}
	}
	r := e.login("user21@backroom.test", wrongPassword)
	if r.status != 429 || r.header.Get("Retry-After") == "" {
		t.Fatalf("21st failure: %d Retry-After %q", r.status, r.header.Get("Retry-After"))
	}
	// A valid account from the locked address is refused too.
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 429 {
		t.Errorf("valid login from a locked address: %d", r.status)
	}
}

func TestSuccessDoesNotClearTheAddressKey(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 3; i++ {
		e.login(fmt.Sprintf("user%d@backroom.test", i), wrongPassword)
	}
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 200 {
		t.Fatalf("login: %d", r.status)
	}
	n, ok := e.failures("ip:127.0.0.1")
	if !ok || n != 3 {
		t.Errorf("address failures = %d (row %v), want the 3 earlier failures kept and the success not counted", n, ok)
	}
}

func TestParallelGuessesCannotBypassTheLimit(t *testing.T) {
	e := newEnv(t)
	const attempts = 16
	statuses := make([]int, attempts)
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i] = e.login(ownerEmail, wrongPassword).status
		}()
	}
	wg.Wait()
	var failed, locked int
	for _, s := range statuses {
		switch s {
		case 401:
			failed++
		case 429:
			locked++
		default:
			t.Errorf("unexpected status %d", s)
		}
	}
	if failed != 5 || locked != attempts-5 {
		t.Errorf("%d attempts reached the password check and %d were locked out, want 5 and %d", failed, locked, attempts-5)
	}
}

// median of a non-empty list of durations.
func median(d []time.Duration) time.Duration {
	d = slices.Clone(d)
	slices.Sort(d)
	return d[len(d)/2]
}

// TestUnknownEmailCostsAsMuchAsAWrongPassword checks the dummy-hash work: an
// unknown account must not answer much faster than a known one with a wrong
// password. Samples are interleaved and compared by median; the dummy hash is
// prepared when the handler is built. Hashing takes tens of milliseconds, a
// skipped hash takes about one. It is serial: timings need a quiet machine.
func TestUnknownEmailCostsAsMuchAsAWrongPassword(t *testing.T) {
	timingTest(t)
	e := newSerialEnv(t)
	owners := []string{ownerEmail, cashierEmail, managerEmail, "manager.bkk@backroom.test", "cashier.cnx@backroom.test"}
	var known, unknown []time.Duration
	for i := range 10 {
		for _, c := range []struct {
			email string
			dst   *[]time.Duration
		}{
			{owners[i%len(owners)], &known},
			{fmt.Sprintf("ghost%d@backroom.test", i), &unknown},
		} {
			start := time.Now()
			if r := e.login(c.email, wrongPassword); r.status != 401 {
				t.Fatalf("%s: %d", c.email, r.status)
			}
			*c.dst = append(*c.dst, time.Since(start))
		}
		// Keep the account keys from locking: each owner is used twice at most.
	}
	k, u := median(known[1:]), median(unknown[1:])
	if u < k/2 {
		t.Errorf("an unknown email took %v (median), a wrong password %v: the dummy hash work is missing", u, k)
	}
}

// reserve creates the row and locks it in one statement, so a release (which
// deletes the row) or the cleanup running at the same moment cannot make it
// find no row.
func TestReserveSurvivesTheRowBeingDeletedUnderIt(t *testing.T) {
	e := newEnv(t)
	const email = "hammer@backroom.test"
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 150 {
				var err error
				if g%2 == 0 {
					err = e.h.ReserveOnce("acct:" + email)
				} else {
					err = e.h.ReleaseOnce(email)
				}
				if err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("reserve or release failed: %v", err)
	}
}
