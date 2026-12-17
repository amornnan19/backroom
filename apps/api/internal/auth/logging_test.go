package auth_test

import (
	"strings"
	"testing"

	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
)

// TestNothingSecretIsLogged runs every flow and then looks for secrets in the
// captured log. The mailer is the production default, "none", which must not
// log the link either.
func TestNothingSecretIsLogged(t *testing.T) {
	e := newEnv(t)
	e.mail.inner = mailer.None{Logger: e.logger}

	const (
		stranger  = "stranger.unique@backroom.test"
		typedPass = "typed-wrong-secret-77"
		replaced  = "replacement-secret-passphrase-88"
	)
	secrets := []string{stranger, typedPass, replaced, seed.DevPassword, ownerEmail, "owner@", "argon2id", "$argon2", publicURL + "/reset-password"}

	e.login(stranger, typedPass)               // failure: unknown account
	e.login(ownerEmail, typedPass)             // failure: wrong password
	s := e.signIn(ownerEmail)                  // success
	secrets = append(secrets, s.token, s.csrf) // cookie and csrf token
	s.do("POST", "/api/v1/auth/password", map[string]string{"current_password": typedPass, "new_password": replaced})
	s.do("PATCH", "/api/v1/auth/me", map[string]string{"name": "Secretly Named Person"})
	secrets = append(secrets, "Secretly Named")
	e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": ownerEmail})
	e.do("POST", "/api/v1/auth/password/forgot", map[string]string{"email": stranger})
	link := e.mail.expectMail(t).link
	token := strings.TrimPrefix(link, publicURL+"/reset-password?token=")
	secrets = append(secrets, token)
	e.do("POST", "/api/v1/auth/password/reset", map[string]string{"token": token, "new_password": replaced})
	e.login(ownerEmail, replaced)
	e.do("POST", "/api/v1/auth/logout", nil, header("Origin", "https://evil.example"))
	e.do("GET", "/api/v1/auth/me", nil, withCookie(s.token)) // a dead session
	var hash string
	if err := e.pool.QueryRow(t.Context(), `select password_hash from staff where email = $1`, ownerEmail).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	secrets = append(secrets, hash)
	e.h.WaitIdle(t)
	e.mail.expectNoMail(t)

	out := e.logs.String()
	if !strings.Contains(out, "login succeeded") || !strings.Contains(out, "login failed") {
		t.Fatalf("the log has no login lines, so this test proves nothing:\n%s", out)
	}
	for _, secret := range secrets {
		if strings.Contains(out, secret) {
			t.Errorf("the log contains secret material starting %q", secretKind(secret))
		}
	}
	// A failure line carries the request id and the address, nothing about who.
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "login failed") && (!strings.Contains(line, "request_id=") || !strings.Contains(line, "addr=127.0.0.1")) {
			t.Errorf("login failure line: %s", line)
		}
	}
}

func secretKind(s string) string {
	if len(s) > 4 {
		return s[:2] + "..."
	}
	return s
}
