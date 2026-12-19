package auth_test

import (
	"crypto/rand"
	"encoding/base64"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/auth/password"
	"github.com/amornnan19/backroom/apps/api/internal/mailer"
)

const (
	lookupPath = "/api/v1/auth/invitations/lookup"
	acceptPath = "/api/v1/auth/invitations/accept"

	invitedEmail    = "invited.person@backroom.test"
	invitedPassword = "an invited passphrase"
	cashierRoleID   = "01940200-0000-7000-8000-000000000003"
	ownerStaffID    = "01940300-0000-7000-8000-000000000001"
)

// invitation inserts a pending invitation for email (the cashier role in BKK)
// and returns its token and id.
func (e *env) invitation(email string) (token, id string) {
	e.t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		e.t.Fatal(err)
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	err := e.pool.QueryRow(e.t.Context(), `insert into invitations (email, name, branch_id, role_id, invited_by, token_hash, expires_at)
		values ($1, 'Invited Person', $2, $3, $4, $5, now() + interval '7 days') returning id::text`,
		email, bkkBranch, cashierRoleID, ownerStaffID, sha(token)).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	return token, id
}

func acceptBody(token string) map[string]any {
	return map[string]any{"token": token, "password": invitedPassword}
}

func TestLookupAnswersForALiveTokenOnly(t *testing.T) {
	e := newEnv(t)
	live, _ := e.invitation(invitedEmail)
	r := e.do("POST", lookupPath, map[string]string{"token": live})
	if r.status != 200 {
		t.Fatalf("live: %d %s", r.status, r.body)
	}
	d := r.data()
	branch, role := d["branch"].(map[string]any), d["role"].(map[string]any)
	if d["email"] != invitedEmail || d["name"] != "Invited Person" || branch["code"] != "BKK" || branch["name"] != "Bangkok" || role["name"] != "cashier" || d["expires_at"] == nil {
		t.Errorf("lookup: %v", d)
	}
	if got := r.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control %q", got)
	}

	used, usedID := e.invitation("used@backroom.test")
	e.exec(`update invitations set accepted_at = now(), accepted_staff_id = $2 where id = $1`, usedID, ownerStaffID)
	revoked, revokedID := e.invitation("revoked@backroom.test")
	e.exec(`update invitations set revoked_at = now() where id = $1`, revokedID)
	expired, expiredID := e.invitation("expired@backroom.test")
	e.exec(`update invitations set expires_at = now() - interval '1 second' where id = $1`, expiredID)

	unknown := e.do("POST", lookupPath, map[string]string{"token": strings.Repeat("C", 43)})
	if unknown.status != 404 || unknown.json()["message"] != "invitation is not valid" {
		t.Fatalf("unknown: %d %s", unknown.status, unknown.body)
	}
	for name, token := range map[string]string{"used": used, "revoked": revoked, "expired": expired, "wrong shape": "short", "empty shape": strings.Repeat("!", 43)} {
		sameAnswer(t, name, unknown, e.do("POST", lookupPath, map[string]string{"token": token}))
	}
	if r := e.do("POST", lookupPath, map[string]string{"token": ""}); r.status != 422 || len(r.fieldErrors("token")) != 1 {
		t.Errorf("no token: %d %s", r.status, r.body)
	}
	// The token is read from the body only: in the query string it is not seen.
	if r := e.do("POST", lookupPath+"?token="+live, map[string]string{"token": strings.Repeat("C", 43)}); r.status != 404 {
		t.Errorf("a token in the query string was used: %d", r.status)
	}
}

func TestAcceptCreatesTheAccountAndNothingElse(t *testing.T) {
	e := newEnv(t)
	token, id := e.invitation(invitedEmail)
	r := e.do("POST", acceptPath, map[string]any{"token": token, "password": invitedPassword, "name": "  Real Name  "})
	if r.status != 204 || len(r.body) != 0 || r.sessionCookie() != nil {
		t.Fatalf("accept: %d %s cookies %v", r.status, r.body, r.cookies)
	}
	var name, hash, locale string
	var active bool
	if err := e.pool.QueryRow(t.Context(), `select name, password_hash, is_active, locale from staff where email = $1`, invitedEmail).Scan(&name, &hash, &active, &locale); err != nil {
		t.Fatal(err)
	}
	if name != "Real Name" || !active || locale != "th" || !strings.HasPrefix(hash, "$argon2id$") || strings.Contains(hash, invitedPassword) {
		t.Errorf("staff row: %q active %v locale %s hash %.12s", name, active, locale, hash)
	}
	if n := e.count(`select count(*) from staff_branches sb join staff s on s.id = sb.staff_id where s.email = $1 and sb.branch_id = $2 and sb.role_id = $3`, invitedEmail, bkkBranch, cashierRoleID); n != 1 {
		t.Errorf("%d assignments, want 1", n)
	}
	if n := e.count(`select count(*) from invitations i join staff s on s.id = i.accepted_staff_id where i.id = $1 and i.accepted_at is not null and s.email = $2`, id, invitedEmail); n != 1 {
		t.Error("the invitation does not record who accepted it")
	}
	if n := e.count(`select count(*) from sessions s join staff st on st.id = s.staff_id where st.email = $1`, invitedEmail); n != 0 {
		t.Errorf("accepting made %d sessions: one path creates sessions", n)
	}
	if l := e.login(invitedEmail, invitedPassword); l.status != 200 {
		t.Fatalf("sign in with the new password: %d %s", l.status, l.body)
	}
	// The token is spent.
	if r := e.do("POST", acceptPath, acceptBody(token)); r.status != 404 {
		t.Errorf("second accept: %d %s", r.status, r.body)
	}
	if r := e.do("POST", lookupPath, map[string]string{"token": token}); r.status != 404 {
		t.Errorf("lookup after accept: %d", r.status)
	}

	// Without a name the invitation's is used.
	token2, _ := e.invitation("second@backroom.test")
	if r := e.do("POST", acceptPath, acceptBody(token2)); r.status != 204 {
		t.Fatalf("accept 2: %d %s", r.status, r.body)
	}
	if err := e.pool.QueryRow(t.Context(), `select name from staff where email = 'second@backroom.test'`).Scan(&name); err != nil || name != "Invited Person" {
		t.Errorf("default name %q %v", name, err)
	}
}

func TestAcceptValidation(t *testing.T) {
	e := newEnv(t)
	token, id := e.invitation(invitedEmail)
	for name, body := range map[string]map[string]any{
		"no password": {"token": token},
		"no token":    {"password": invitedPassword},
	} {
		if r := e.do("POST", acceptPath, body); r.status != 422 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	// The messages are the reset page's.
	for _, pw := range []string{"short", strings.Repeat("a", 129), invitedEmail} {
		r := e.do("POST", acceptPath, map[string]any{"token": token, "password": pw})
		want := password.Policy(pw, invitedEmail)
		got := r.fieldErrors("password")
		if r.status != 422 || len(want) == 0 || len(got) != len(want) {
			t.Fatalf("password %.12q: %d %s, want %v", pw, r.status, r.body, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("password %.12q: message %v, want %v", pw, got[i], want[i])
			}
		}
	}
	for _, name := range []string{"   ", strings.Repeat("n", 101), "a\x07b"} {
		if r := e.do("POST", acceptPath, map[string]any{"token": token, "password": invitedPassword, "name": name}); r.status != 422 || len(r.fieldErrors("name")) == 0 {
			t.Errorf("name %.12q: %d %s", name, r.status, r.body)
		}
	}
	if n := e.count(`select count(*) from invitations where id = $1 and accepted_at is null`, id); n != 1 {
		t.Error("a refused accept spent the invitation")
	}
	if n := e.count(`select count(*) from staff where email = $1`, invitedEmail); n != 0 {
		t.Error("a refused accept made an account")
	}
	if r := e.do("POST", acceptPath, acceptBody(token)); r.status != 204 {
		t.Errorf("the invitation was not still usable: %d %s", r.status, r.body)
	}
}

// Serial: it counts the hashes of the whole process.
func TestAcceptWithADeadTokenHashesNothing(t *testing.T) {
	e := newSerialEnv(t)
	live, _ := e.invitation("live@backroom.test")
	used, usedID := e.invitation("used@backroom.test")
	e.exec(`update invitations set accepted_at = now(), accepted_staff_id = $2 where id = $1`, usedID, ownerStaffID)
	revoked, revokedID := e.invitation("revoked@backroom.test")
	e.exec(`update invitations set revoked_at = now() where id = $1`, revokedID)
	expired, expiredID := e.invitation("expired@backroom.test")
	e.exec(`update invitations set expires_at = now() - interval '1 second' where id = $1`, expiredID)

	before := password.Computations()
	for name, token := range map[string]string{"unknown": strings.Repeat("C", 43), "used": used, "revoked": revoked, "expired": expired, "shape": "x"} {
		if r := e.do("POST", acceptPath, acceptBody(token)); r.status != 404 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if n := password.Computations() - before; n != 0 {
		t.Fatalf("%d Argon2 computations for tokens that cannot work, want 0", n)
	}
	// A weak password on a live token is refused before the hash too.
	if r := e.do("POST", acceptPath, map[string]any{"token": live, "password": "short"}); r.status != 422 {
		t.Errorf("weak: %d", r.status)
	}
	if n := password.Computations() - before; n != 0 {
		t.Fatalf("%d computations for a weak password, want 0", n)
	}
	// The counter does count.
	if r := e.do("POST", acceptPath, acceptBody(live)); r.status != 204 {
		t.Fatalf("live: %d %s", r.status, r.body)
	}
	if n := password.Computations() - before; n != 1 {
		t.Errorf("%d computations for a live token, want 1", n)
	}
}

// Two accepts at once: one account, one 204.
func TestConcurrentAcceptsMakeOneAccount(t *testing.T) {
	e := newEnv(t)
	for round := 1; round <= 3; round++ {
		email := "race" + string(rune('0'+round)) + "@backroom.test"
		token, _ := e.invitation(email)
		var wg sync.WaitGroup
		start := make(chan struct{})
		got := make([]int, 4)
		for i := range got {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				got[i] = e.do("POST", acceptPath, acceptBody(token)).status
			}()
		}
		close(start)
		wg.Wait()
		created := 0
		for _, s := range got {
			switch s {
			case 204:
				created++
			case 404, 409:
			default:
				t.Errorf("round %d: status %d", round, s)
			}
		}
		if created != 1 {
			t.Fatalf("round %d: statuses %v, want exactly one 204", round, got)
		}
		if n := e.count(`select count(*) from staff where email = $1`, email); n != 1 {
			t.Fatalf("round %d: %d staff rows", round, n)
		}
	}
}

// The invitation is read before the hash and locked after it. What changes in
// between (the hash may wait for a free slot) is checked again under the lock.
func TestAcceptChecksAgainAfterTheHash(t *testing.T) {
	changes := map[string]func(e *env, id, email string){
		"revoked": func(e *env, id, _ string) { e.exec(`update invitations set revoked_at = now() where id = $1`, id) },
		"expired": func(e *env, id, _ string) {
			e.exec(`update invitations set expires_at = now() - interval '1 second' where id = $1`, id)
		},
		"branch shut": func(e *env, _, _ string) { e.exec(`update branches set is_active = false where id = $1`, bkkBranch) },
		"address used": func(e *env, _, email string) {
			e.exec(`insert into staff (email, name, password_hash) values ($1, 'Someone Else', '!')`, email)
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			e := newSerialEnv(t)
			token, id := e.invitation(invitedEmail)
			defer password.SetWaitLimit(10 * time.Second)()
			free := password.HoldSlots()
			done := make(chan resp, 1)
			go func() { done <- e.do("POST", acceptPath, acceptBody(token)) }()
			time.Sleep(400 * time.Millisecond) // past the cheap read, waiting for a slot
			change(e, id, invitedEmail)
			free()
			r := <-done
			if r.status != 409 || r.json()["message"] != "invitation is no longer valid" {
				t.Fatalf("%s: %d %s", name, r.status, r.body)
			}
			if n := e.count(`select count(*) from staff where email = $1 and name = 'Invited Person'`, invitedEmail); n != 0 {
				t.Error("an account was made")
			}
			if n := e.count(`select count(*) from invitations where id = $1 and accepted_at is not null`, id); n != 0 {
				t.Error("the invitation was marked accepted")
			}
		})
	}
}

func TestAcceptWithNoHashingSlotIsBusy(t *testing.T) {
	e := newSerialEnv(t)
	token, id := e.invitation(invitedEmail)
	defer password.SetWaitLimit(100 * time.Millisecond)()
	free := password.HoldSlots()
	r := e.do("POST", acceptPath, acceptBody(token))
	free()
	if r.status != 503 || r.header.Get("Retry-After") == "" {
		t.Fatalf("busy: %d %s", r.status, r.body)
	}
	if n := e.count(`select count(*) from invitations where id = $1 and accepted_at is null`, id); n != 1 {
		t.Error("a busy answer spent the invitation")
	}
}

func TestInvitationCallsAreThrottledPerAddressAndShareTheCount(t *testing.T) {
	e := newEnv(t)
	live, _ := e.invitation(invitedEmail)
	for i := 1; i <= 20; i++ {
		junk := strings.Repeat(string(rune('A'+i%26)), 42) + "x"
		path := lookupPath
		body := map[string]any{"token": junk}
		if i%2 == 0 {
			path, body = acceptPath, acceptBody(junk)
		}
		if r := e.do("POST", path, body); r.status != 404 {
			t.Fatalf("request %d: %d %s", i, r.status, r.body)
		}
	}
	for path, body := range map[string]map[string]any{lookupPath: {"token": live}, acceptPath: acceptBody(live)} {
		r := e.do("POST", path, body)
		if r.status != 429 || r.header.Get("Retry-After") == "" {
			t.Errorf("%s over the limit: %d %s", path, r.status, r.body)
		}
	}
}

func TestInvitationCallsRefuseACrossOriginRequest(t *testing.T) {
	e := newEnv(t)
	token, id := e.invitation(invitedEmail)
	for _, path := range []string{lookupPath, acceptPath} {
		r := e.do("POST", path, acceptBody(token), header("Origin", "https://evil.example"))
		if r.status != 403 {
			t.Errorf("%s: %d", path, r.status)
		}
	}
	if n := e.count(`select count(*) from invitations where id = $1 and accepted_at is null`, id); n != 1 {
		t.Error("a cross-origin accept went through")
	}
}

func TestInvitationFlowsLogNothingSecret(t *testing.T) {
	e := newEnv(t)
	e.mail.inner = mailer.None{Logger: e.logger}
	token, _ := e.invitation(invitedEmail)
	e.do("POST", lookupPath, map[string]string{"token": token})
	e.do("POST", acceptPath, map[string]any{"token": token, "password": "short"})
	e.do("POST", acceptPath, map[string]any{"token": strings.Repeat("Z", 43), "password": invitedPassword})
	e.do("POST", acceptPath, acceptBody(token))
	e.do("POST", acceptPath, acceptBody(token))
	out := e.logs.String()
	for _, secret := range []string{token, invitedPassword, invitedEmail, "invited.person", "argon2id", "accept-invitation"} {
		if strings.Contains(out, secret) {
			t.Errorf("the log contains %q:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "path=/api/v1/auth/invitations/accept") {
		t.Errorf("the access log was not captured:\n%s", out)
	}
}

// The ticker cleanup keeps an inviter key for its hour, where an ordinary key
// is gone after the 15-minute window.
func TestCleanupKeepsAnInviterKeyForAnHour(t *testing.T) {
	e := newEnv(t)
	e.exec(`insert into login_throttle (key, failures, window_started_at) values
		('inviter:young', 19, now() - interval '30 minutes'),
		('inviter:old', 19, now() - interval '61 minutes'),
		('acct:stale@backroom.test', 2, now() - interval '30 minutes')`)
	e.h.CleanupOnce()
	for key, want := range map[string]bool{"inviter:young": true, "inviter:old": false, "acct:stale@backroom.test": false} {
		if _, ok := e.failures(key); ok != want {
			t.Errorf("%s: present %v, want %v", key, ok, want)
		}
	}
}

// An accept is bound to the token it read. A resend that commits while the
// hash waits for a slot gives the invitation a new token: the accept is
// refused (409), makes no account, and the new token still works.
func TestAcceptIsBoundToTheTokenItRead(t *testing.T) {
	e := newSerialEnv(t)
	token, id := e.invitation(invitedEmail)
	defer password.SetWaitLimit(10 * time.Second)()
	free := password.HoldSlots()
	done := make(chan resp, 1)
	go func() { done <- e.do("POST", acceptPath, acceptBody(token)) }()
	time.Sleep(400 * time.Millisecond) // past the cheap read, waiting for a slot
	fresh := strings.Repeat("N", 43)   // the shape of a token
	e.exec(`update invitations set token_hash = $2, version = version + 1 where id = $1`, id, sha(fresh))
	free()
	r := <-done
	if r.status != 409 || r.json()["message"] != "invitation is no longer valid" {
		t.Fatalf("accept with the old token: %d %s", r.status, r.body)
	}
	if n := e.count(`select count(*) from staff where email = $1`, invitedEmail); n != 0 {
		t.Error("an account was made")
	}
	if n := e.count(`select count(*) from invitations where id = $1 and accepted_at is null`, id); n != 1 {
		t.Error("the invitation was marked accepted")
	}
	if r := e.do("POST", lookupPath, map[string]any{"token": fresh}); r.status != 200 {
		t.Errorf("the new token: %d %s", r.status, r.body)
	}
	if r := e.do("POST", acceptPath, acceptBody(fresh)); r.status != 204 {
		t.Errorf("accept with the new token: %d %s", r.status, r.body)
	}
}

// An invitation whose role was deleted is not valid: a closed one cannot be
// looked up, and the open case cannot exist (the database refuses it).
func TestAnInvitationWithNoRoleIsNotValid(t *testing.T) {
	e := newEnv(t)
	token, id := e.invitation(invitedEmail)
	e.exec(`update invitations set revoked_at = now() where id = $1`, id)
	e.exec(`update invitations set role_id = null where id = $1`, id)
	if r := e.do("POST", lookupPath, map[string]any{"token": token}); r.status != 404 {
		t.Errorf("lookup: %d %s", r.status, r.body)
	}
	if r := e.do("POST", acceptPath, acceptBody(token)); r.status != 404 {
		t.Errorf("accept: %d %s", r.status, r.body)
	}
}
