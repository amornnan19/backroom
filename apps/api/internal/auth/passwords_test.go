package auth_test

import (
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/auth/password"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
)

const newPassword = "a brand new passphrase"

func TestChangePassword(t *testing.T) {
	e := newEnv(t)
	cur := e.signIn(ownerEmail)
	other := e.signIn(ownerEmail)
	third := e.signIn(cashierEmail)
	body := map[string]string{"current_password": seed.DevPassword, "new_password": newPassword}

	r := cur.do("POST", "/api/v1/auth/password", map[string]string{"current_password": wrongPassword, "new_password": newPassword})
	if r.status != 422 || len(r.fieldErrors("current_password")) != 1 || r.fieldErrors("current_password")[0] != "is incorrect" {
		t.Fatalf("wrong current password: %d %s", r.status, r.body)
	}
	if n, _ := e.failures("acct:" + ownerEmail); n != 1 {
		t.Errorf("a wrong current password counted %d failures, want 1", n)
	}
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 200 {
		t.Fatalf("the password changed on a failed request: %d", r.status)
	}

	if r := cur.do("POST", "/api/v1/auth/password", body); r.status != 204 {
		t.Fatalf("change: %d %s", r.status, r.body)
	}
	if r := e.do("GET", "/api/v1/auth/me", nil, withCookie(cur.token)); r.status != 200 {
		t.Errorf("the current session was ended: %d", r.status)
	}
	if r := e.do("GET", "/api/v1/auth/me", nil, withCookie(other.token)); r.status != 401 {
		t.Errorf("another session of the same member survived: %d", r.status)
	}
	if r := e.do("GET", "/api/v1/auth/me", nil, withCookie(third.token)); r.status != 200 {
		t.Errorf("another member's session was ended: %d", r.status)
	}
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 401 {
		t.Errorf("the old password still works: %d", r.status)
	}
	if r := e.login(ownerEmail, newPassword); r.status != 200 {
		t.Errorf("the new password does not work: %d", r.status)
	}
	if _, ok := e.failures("acct:" + ownerEmail); ok {
		t.Error("the account failures survived a proven password")
	}
}

func TestChangePasswordValidation(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)
	cases := []struct {
		name  string
		body  map[string]string
		field string
		msg   string
	}{
		{"short", map[string]string{"current_password": seed.DevPassword, "new_password": "short"}, "new_password", "must be at least 10 characters"},
		{"empty", map[string]string{"current_password": seed.DevPassword, "new_password": ""}, "new_password", "is required"},
		{"long", map[string]string{"current_password": seed.DevPassword, "new_password": strings.Repeat("a", 129)}, "new_password", "must be at most 128 characters"},
		{"the email", map[string]string{"current_password": seed.DevPassword, "new_password": strings.ToUpper(ownerEmail)}, "new_password", "must not be your email address"},
		{"no current", map[string]string{"new_password": newPassword}, "current_password", "is required"},
	}
	for _, c := range cases {
		r := s.do("POST", "/api/v1/auth/password", c.body)
		got := r.fieldErrors(c.field)
		if r.status != 422 || len(got) == 0 || got[0] != c.msg {
			t.Errorf("%s: %d %s", c.name, r.status, r.body)
		}
	}
	// Policy failures are not guesses at the current password.
	if _, ok := e.failures("acct:" + ownerEmail); ok {
		t.Error("input validation was counted against the account")
	}
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 200 {
		t.Errorf("the password changed despite a refused request: %d", r.status)
	}
}

func TestChangePasswordIsThrottled(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)
	body := map[string]string{"current_password": wrongPassword, "new_password": newPassword}
	for i := 0; i < 5; i++ {
		if r := s.do("POST", "/api/v1/auth/password", body); r.status != 422 {
			t.Fatalf("attempt %d: %d", i+1, r.status)
		}
	}
	good := map[string]string{"current_password": seed.DevPassword, "new_password": newPassword}
	if r := s.do("POST", "/api/v1/auth/password", good); r.status != 429 || r.header.Get("Retry-After") == "" {
		t.Errorf("6th attempt: %d", r.status)
	}
	// The lock is the same as the login one.
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 429 {
		t.Errorf("login while the account is locked: %d", r.status)
	}
}

func TestChangePasswordRemovesOutstandingResetLinks(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)
	e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": ownerEmail})
	e.mail.expectMail(t)
	if n := e.count(`select count(*) from password_resets where used_at is null`); n != 1 {
		t.Fatalf("%d open reset rows", n)
	}
	if r := s.do("POST", "/api/v1/auth/password", map[string]string{"current_password": seed.DevPassword, "new_password": newPassword}); r.status != 204 {
		t.Fatalf("change: %d", r.status)
	}
	if n := e.count(`select count(*) from password_resets where used_at is null`); n != 0 {
		t.Errorf("%d reset links survived a password change", n)
	}
}

func TestForgotPasswordAnswersTheSameForEveryone(t *testing.T) {
	e := newEnv(t)
	known := e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": ownerEmail})
	if known.status != 204 || len(known.body) != 0 {
		t.Fatalf("existing account: %d %q", known.status, known.body)
	}
	mail := e.mail.expectMail(t)

	sameAnswer(t, "unknown email", known, e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": "nobody@backroom.test"}))
	sameAnswer(t, "inactive account", known, e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": formerEmail}))
	sameAnswer(t, "other case and spaces", known, e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": "  OWNER@backroom.test "}))
	e.mail.expectMail(t) // the upper-case request is the same account
	e.h.WaitIdle(t)
	e.mail.expectNoMail(t)

	// One open row, for the active account only.
	if n := e.count(`select count(*) from password_resets`); n != 1 {
		t.Errorf("%d reset rows, want 1", n)
	}
	if n := e.count(`select count(*) from password_resets where staff_id = $1 and used_at is null`, e.staffID(ownerEmail)); n != 1 {
		t.Errorf("owner has %d open reset rows, want 1", n)
	}

	// The mailer got a link whose token is the one stored, as a hash only.
	if mail.to != ownerEmail {
		t.Errorf("mail recipient %q", mail.to)
	}
	if !strings.HasPrefix(mail.link, publicURL+"/reset-password?token=") {
		t.Fatalf("link does not point at the SPA: %q", mail.link)
	}
}

func TestForgotPasswordStoresTheHashOfTheMailedToken(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": ownerEmail})
	mail := e.mail.expectMail(t)
	token := strings.TrimPrefix(mail.link, publicURL+"/reset-password?token=")
	want := sha256.Sum256([]byte(token))
	var got []byte
	var expires time.Time
	if err := e.pool.QueryRow(t.Context(), `select token_hash, expires_at from password_resets`).Scan(&got, &expires); err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want[:]) {
		t.Error("the stored hash is not the SHA-256 of the mailed token")
	}
	if d := time.Until(expires); d < 59*time.Minute || d > time.Hour {
		t.Errorf("the link expires in %v, want an hour", d)
	}
	for _, table := range queryStrings(t, e, `select x::text from password_resets x`) {
		if strings.Contains(table, token) {
			t.Error("the raw reset token is stored")
		}
	}
}

func TestForgotPasswordReplacesThePreviousLink(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": ownerEmail})
	first := strings.TrimPrefix(e.mail.expectMail(t).link, publicURL+"/reset-password?token=")
	e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": ownerEmail})
	second := strings.TrimPrefix(e.mail.expectMail(t).link, publicURL+"/reset-password?token=")
	if first == second {
		t.Fatal("two requests produced the same token")
	}
	if n := e.count(`select count(*) from password_resets where used_at is null`); n != 1 {
		t.Errorf("%d open rows, want 1", n)
	}
	if r := e.do("POST", "/api/v1/auth/password/reset", map[string]string{"token": first, "new_password": newPassword}); r.status != 422 {
		t.Errorf("the replaced link still works: %d", r.status)
	}
	if r := e.do("POST", "/api/v1/auth/password/reset", map[string]string{"token": second, "new_password": newPassword}); r.status != 204 {
		t.Errorf("the newest link: %d", r.status)
	}
}

func TestForgotPasswordMailFailureDoesNotChangeTheAnswer(t *testing.T) {
	e := newEnv(t)
	e.mail.err = errMail
	r := e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": ownerEmail})
	if r.status != 204 {
		t.Errorf("status %d", r.status)
	}
	e.mail.expectMail(t)
}

func TestForgotPasswordIsThrottledByAddress(t *testing.T) {
	e := newEnv(t)
	for i := 1; i <= 20; i++ {
		if r := e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": "nobody@backroom.test"}); r.status != 204 {
			t.Fatalf("request %d: %d", i, r.status)
		}
	}
	r := e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": "nobody@backroom.test"})
	if r.status != 429 || r.header.Get("Retry-After") == "" {
		t.Errorf("21st request: %d", r.status)
	}
	// Forgot requests do not eat the login failure budget.
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 200 {
		t.Errorf("login after forgot requests: %d", r.status)
	}
	e.h.WaitIdle(t)
	if r := e.do("POST", "/api/v1/auth/password/forgot", map[string]string{}); r.status != 422 {
		t.Errorf("missing email: %d", r.status)
	}
}

// resetToken asks for a link and returns its token.
func resetToken(t *testing.T, e *env, email string) string {
	t.Helper()
	if r := e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": email}); r.status != 204 {
		t.Fatalf("forgot: %d", r.status)
	}
	return strings.TrimPrefix(e.mail.expectMail(t).link, publicURL+"/reset-password?token=")
}

func TestResetPassword(t *testing.T) {
	e := newEnv(t)
	a := e.signIn(ownerEmail)
	b := e.signIn(ownerEmail)
	c := e.signIn(cashierEmail)
	for i := 0; i < 3; i++ {
		e.login(ownerEmail, wrongPassword)
	}
	token := resetToken(t, e, ownerEmail)

	r := e.do("POST", "/api/v1/auth/password/reset", map[string]string{"token": token, "new_password": newPassword})
	if r.status != 204 {
		t.Fatalf("reset: %d %s", r.status, r.body)
	}
	if n := e.count(`select count(*) from password_resets where used_at is not null`); n != 1 {
		t.Error("the token was not marked used")
	}
	for _, s := range []*session{a, b} {
		if r := e.do("GET", "/api/v1/auth/me", nil, withCookie(s.token)); r.status != 401 {
			t.Errorf("a session survived the reset: %d", r.status)
		}
	}
	if r := e.do("GET", "/api/v1/auth/me", nil, withCookie(c.token)); r.status != 200 {
		t.Errorf("another member's session was ended: %d", r.status)
	}
	if _, ok := e.failures("acct:" + ownerEmail); ok {
		t.Error("the account throttle key survived a reset")
	}
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 401 {
		t.Errorf("old password after reset: %d", r.status)
	}
	if r := e.login(ownerEmail, newPassword); r.status != 200 {
		t.Errorf("new password after reset: %d", r.status)
	}
}

func TestResetTokenFailuresAreIdentical(t *testing.T) {
	e := newEnv(t)
	good := map[string]string{"new_password": newPassword}
	with := func(token string) map[string]string {
		return map[string]string{"token": token, "new_password": good["new_password"]}
	}

	used := resetToken(t, e, ownerEmail)
	if r := e.do("POST", "/api/v1/auth/password/reset", with(used)); r.status != 204 {
		t.Fatalf("first use: %d", r.status)
	}
	reuse := e.do("POST", "/api/v1/auth/password/reset", with(used))
	if reuse.status != 422 || len(reuse.fieldErrors("token")) != 1 || reuse.fieldErrors("token")[0] != "is invalid or has expired" {
		t.Fatalf("reuse: %d %s", reuse.status, reuse.body)
	}

	expired := resetToken(t, e, cashierEmail)
	e.exec(`update password_resets set expires_at = now() - interval '1 second' where used_at is null`)
	sameAnswer(t, "expired", reuse, e.do("POST", "/api/v1/auth/password/reset", with(expired)))

	sameAnswer(t, "unknown", reuse, e.do("POST", "/api/v1/auth/password/reset", with(strings.Repeat("C", 43))))
	sameAnswer(t, "malformed", reuse, e.do("POST", "/api/v1/auth/password/reset", with("not-a-token")))

	// A token of an account that has since been deactivated.
	late := resetToken(t, e, managerEmail)
	e.exec(`update staff set is_active = false where email = $1`, managerEmail)
	sameAnswer(t, "inactive account", reuse, e.do("POST", "/api/v1/auth/password/reset", with(late)))
	if r := e.login(managerEmail, newPassword); r.status != 401 {
		t.Errorf("a refused reset changed the password: %d", r.status)
	}
}

func TestResetWithAWeakPasswordKeepsTheTokenUsable(t *testing.T) {
	e := newEnv(t)
	token := resetToken(t, e, ownerEmail)
	for name, pw := range map[string]string{
		"short":     "tiny",
		"the email": ownerEmail,
		"long":      strings.Repeat("a", 129),
	} {
		r := e.do("POST", "/api/v1/auth/password/reset", map[string]string{"token": token, "new_password": pw})
		if r.status != 422 || len(r.fieldErrors("new_password")) == 0 || len(r.fieldErrors("token")) != 0 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if n := e.count(`select count(*) from password_resets where used_at is not null`); n != 0 {
		t.Error("a refused reset used up the token")
	}
	if r := e.do("POST", "/api/v1/auth/password/reset", map[string]string{"token": token, "new_password": newPassword}); r.status != 204 {
		t.Errorf("the token after weak attempts: %d", r.status)
	}
	if r := e.do("POST", "/api/v1/auth/password/reset", map[string]string{"token": token}); r.status != 422 {
		t.Errorf("missing password: %d", r.status)
	}
}

func TestRehashAfterLogin(t *testing.T) {
	e := newEnv(t)
	weak := weakHash(t, seed.DevPassword)
	e.exec(`update staff set password_hash = $2 where email = $1`, ownerEmail, weak)

	// A wrong password never rewrites the hash.
	if r := e.login(ownerEmail, wrongPassword); r.status != 401 {
		t.Fatal(r.status)
	}
	var stored string
	if err := e.pool.QueryRow(t.Context(), `select password_hash from staff where email = $1`, ownerEmail).Scan(&stored); err != nil || stored != weak {
		t.Fatal("a failed login changed the hash")
	}

	if r := e.login(ownerEmail, seed.DevPassword); r.status != 200 {
		t.Fatalf("login with a weak stored hash: %d", r.status)
	}
	if err := e.pool.QueryRow(t.Context(), `select password_hash from staff where email = $1`, ownerEmail).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == weak || !strings.HasPrefix(stored, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("the hash was not upgraded: %.30s", stored)
	}
	if ok, rehash, err := password.Verify(t.Context(), seed.DevPassword, stored); !ok || rehash || err != nil {
		t.Errorf("upgraded hash: ok=%v rehash=%v err=%v", ok, rehash, err)
	}
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 200 {
		t.Errorf("login after the upgrade: %d", r.status)
	}
}
