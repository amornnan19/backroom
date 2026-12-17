package auth_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
)

func TestLoginSetsCookieAndReturnsMe(t *testing.T) {
	e := newEnv(t)
	r := e.login(" "+strings.ToUpper(ownerEmail)+" ", seed.DevPassword)
	if r.status != 200 {
		t.Fatalf("login: %d %s", r.status, r.body)
	}
	c := r.sessionCookie()
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" || c.Secure {
		t.Fatalf("cookie = %+v", c)
	}
	if c.MaxAge < 7*24*3600-5 || c.MaxAge > 7*24*3600 {
		t.Errorf("Max-Age = %d, want about 7 days", c.MaxAge)
	}
	d := r.data()
	if d["email"] != ownerEmail || d["name"] != "Olivia Owner" || d["locale"] != "th" {
		t.Errorf("me = %v", d)
	}
	if _, has := d["csrf_token"]; has {
		t.Error("login returned the csrf token; only GET /me does")
	}
	branches, _ := d["branches"].([]any)
	if len(branches) != 2 {
		t.Fatalf("branches = %v", d["branches"])
	}
	first := branches[0].(map[string]any)
	if first["code"] != "BKK" || first["role"] != "owner" || first["id"] != bkkBranch || first["name"] == "" {
		t.Errorf("first branch = %v", first)
	}
	if branches[1].(map[string]any)["code"] != "CNX" {
		t.Errorf("branches not ordered by code: %v", branches)
	}
	if r.header.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", r.header.Get("Cache-Control"))
	}
}

func TestLoginStoresOnlyTheHashOfTheToken(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)

	var stored []byte
	var csrf string
	if err := e.pool.QueryRow(t.Context(), `select token_hash, csrf_token from sessions`).Scan(&stored, &csrf); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, sha(s.token)) {
		t.Error("token_hash is not the SHA-256 of the cookie token")
	}
	if csrf == s.token {
		t.Error("the csrf token equals the session token")
	}
	// The raw token appears in no table, in any column.
	tables := queryStrings(t, e, `select table_name::text from information_schema.tables where table_schema = 'public' and table_type = 'BASE TABLE'`)
	for _, table := range tables {
		for _, row := range queryStrings(t, e, `select x::text from `+table+` x`) {
			if strings.Contains(row, s.token) {
				t.Errorf("the raw session token is stored in %s", table)
			}
		}
	}
}

func queryStrings(t *testing.T, e *env, sql string) []string {
	t.Helper()
	rows, err := e.pool.Query(t.Context(), sql)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestLoginFailuresAreIdentical(t *testing.T) {
	e := newEnv(t)
	// A stored hash that cannot be verified, and an inactive account.
	e.exec(`update staff set password_hash = '!' where email = $1`, managerEmail)

	unknown := e.login("nobody@backroom.test", "some-password-here")
	if unknown.status != 401 {
		t.Fatalf("unknown email: %d %s", unknown.status, unknown.body)
	}
	if got := unknown.json()["message"]; got != "invalid email or password" {
		t.Errorf("message = %v", got)
	}
	sameAnswer(t, "wrong password", unknown, e.login(ownerEmail, "wrong-password-here"))
	sameAnswer(t, "inactive staff with the right password", unknown, e.login(formerEmail, seed.DevPassword))
	sameAnswer(t, "unparseable stored hash", unknown, e.login(managerEmail, seed.DevPassword))
	sameAnswer(t, "oversized password", unknown, e.login(ownerEmail, strings.Repeat("a", 600)))
	if unknown.sessionCookie() != nil {
		t.Error("a failed login set a cookie")
	}
	if n := e.count(`select count(*) from sessions`); n != 0 {
		t.Errorf("%d sessions after failed logins", n)
	}
}

func TestLoginValidation(t *testing.T) {
	e := newEnv(t)
	for name, body := range map[string]any{
		"missing email":    map[string]string{"password": "x"},
		"missing password": map[string]string{"email": ownerEmail},
		"blank email":      map[string]string{"email": "   ", "password": "x"},
		"long email":       map[string]string{"email": strings.Repeat("a", 250) + "@b.test", "password": "x"},
	} {
		if r := e.do("POST", "/api/v1/auth/login", body); r.status != 422 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if r := e.do("POST", "/api/v1/auth/login", `{"email":"a","password":"b","extra":1}`); r.status != 400 {
		t.Errorf("unknown field: %d", r.status)
	}
	if n := e.count(`select count(*) from login_throttle`); n != 0 {
		t.Errorf("rejected input was charged to the throttle: %d rows", n)
	}
}

func TestSessionLifecycle(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)

	if r := e.do("GET", "/api/v1/auth/me", nil, withCookie(s.token)); r.status != 200 || r.data()["csrf_token"] != s.csrf {
		t.Fatalf("me: %d %s", r.status, r.body)
	}
	if r := e.do("GET", "/api/v1/auth/me", nil); r.status != 401 || r.json()["message"] != "authentication required" || r.sessionCookie() != nil {
		t.Errorf("me without a cookie: %d %s (cookie %v)", r.status, r.body, r.sessionCookie())
	}
	for name, token := range map[string]string{
		"random token":    strings.Repeat("A", 43),
		"malformed token": "not a token",
	} {
		r := e.do("GET", "/api/v1/auth/me", nil, withCookie(token))
		if r.status != 401 {
			t.Errorf("%s: %d", name, r.status)
		}
		if c := r.sessionCookie(); c == nil || c.MaxAge >= 0 || c.Value != "" {
			t.Errorf("%s: the stale cookie was not cleared: %+v", name, c)
		}
	}

	// Logout ends the session.
	if r := s.do("POST", "/api/v1/auth/logout", nil); r.status != 204 || r.sessionCookie() == nil || r.sessionCookie().MaxAge >= 0 {
		t.Errorf("logout: %d cookie %+v", r.status, r.sessionCookie())
	}
	if r := e.do("GET", "/api/v1/auth/me", nil, withCookie(s.token)); r.status != 401 {
		t.Errorf("me after logout: %d", r.status)
	}
	if n := e.count(`select count(*) from sessions`); n != 0 {
		t.Errorf("%d sessions after logout", n)
	}
}

func TestSessionExpiry(t *testing.T) {
	cases := []struct {
		name string
		move string // an update of the session row
	}{
		{"absolute expiry", `update sessions set expires_at = now() - interval '1 second'`},
		{"idle expiry", `update sessions set last_seen_at = now() - interval '12 hours 1 minute'`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			s := e.signIn(ownerEmail)
			e.exec(c.move)
			r := e.do("GET", "/api/v1/auth/me", nil, withCookie(s.token))
			if r.status != 401 {
				t.Fatalf("status %d, want 401", r.status)
			}
			if cookie := r.sessionCookie(); cookie == nil || cookie.MaxAge >= 0 {
				t.Errorf("the cookie was not cleared: %+v", cookie)
			}
			if n := e.count(`select count(*) from sessions`); n != 0 {
				t.Errorf("the expired session row was not deleted (%d left)", n)
			}
		})
	}
}

func TestSessionWithinLimitsStaysValid(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)
	// Just inside the idle limit: valid, and seen again.
	e.exec(`update sessions set last_seen_at = now() - interval '11 hours 59 minutes'`)
	if r := e.do("GET", "/api/v1/auth/me", nil, withCookie(s.token)); r.status != 200 {
		t.Fatalf("status %d", r.status)
	}
	if n := e.count(`select count(*) from sessions where last_seen_at > now() - interval '1 minute'`); n != 1 {
		t.Error("last_seen_at was not refreshed")
	}
}

func TestLastSeenIsWrittenAtMostOncePerMinute(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)
	e.exec(`update sessions set last_seen_at = now() - interval '30 seconds'`)
	var before time.Time
	if err := e.pool.QueryRow(t.Context(), `select last_seen_at from sessions`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if r := e.do("GET", "/api/v1/auth/me", nil, withCookie(s.token)); r.status != 200 {
		t.Fatalf("status %d", r.status)
	}
	var after time.Time
	if err := e.pool.QueryRow(t.Context(), `select last_seen_at from sessions`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if !after.Equal(before) {
		t.Errorf("last_seen_at moved from %v to %v inside the one-minute interval", before, after)
	}
}

func TestSessionOfInactiveStaffIsRefused(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(cashierEmail)
	e.exec(`update staff set is_active = false where email = $1`, cashierEmail)
	if r := e.do("GET", "/api/v1/auth/me", nil, withCookie(s.token)); r.status != 401 {
		t.Errorf("status %d, want 401", r.status)
	}
	if n := e.count(`select count(*) from sessions`); n != 0 {
		t.Errorf("%d sessions left for a deactivated account", n)
	}
}

func TestLoginRotatesTheToken(t *testing.T) {
	e := newEnv(t)
	a := e.signIn(ownerEmail)
	// Logging in while presenting an old cookie never reuses it.
	r := e.login(ownerEmail, seed.DevPassword, withCookie(a.token))
	if r.status != 200 || r.cookieValue() == "" || r.cookieValue() == a.token {
		t.Fatalf("second login: %d, token reused=%v", r.status, r.cookieValue() == a.token)
	}
	b := e.login(ownerEmail, seed.DevPassword)
	if b.cookieValue() == r.cookieValue() || b.cookieValue() == a.token {
		t.Error("two logins produced the same token")
	}
	if n := e.count(`select count(distinct token_hash) from sessions`); n != 3 {
		t.Errorf("%d distinct sessions, want 3", n)
	}
}

func TestLoginDeletesStaleSessionsOfThatStaffOnly(t *testing.T) {
	e := newEnv(t)
	e.signIn(ownerEmail)
	e.signIn(cashierEmail)
	e.exec(`update sessions set expires_at = now() - interval '1 hour'`)
	e.signIn(ownerEmail)
	if n := e.count(`select count(*) from sessions where staff_id = $1`, e.staffID(ownerEmail)); n != 1 {
		t.Errorf("owner has %d sessions, want only the new one", n)
	}
	if n := e.count(`select count(*) from sessions where staff_id = $1`, e.staffID(cashierEmail)); n != 1 {
		t.Errorf("another staff member's session was deleted (%d left)", n)
	}
}

func TestCSRF(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)
	other := e.signIn(cashierEmail)
	patch := map[string]string{"name": "Olivia O."}

	for name, opts := range map[string][]reqOpt{
		"no header":              nil,
		"empty header":           {header("X-CSRF-Token", "")},
		"wrong header":           {header("X-CSRF-Token", "nope")},
		"another session's":      {header("X-CSRF-Token", other.csrf)},
		"the session token":      {header("X-CSRF-Token", s.token)},
		"a prefix of the token":  {header("X-CSRF-Token", s.csrf[:10])},
		"the token and a suffix": {header("X-CSRF-Token", s.csrf+"x")},
	} {
		r := e.do("PATCH", "/api/v1/auth/me", patch, append([]reqOpt{withCookie(s.token)}, opts...)...)
		if r.status != 403 || r.json()["message"] != "invalid csrf token" {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if n := e.count(`select count(*) from staff where name = 'Olivia O.'`); n != 0 {
		t.Error("a request refused for CSRF still changed the profile")
	}
	if r := s.do("PATCH", "/api/v1/auth/me", patch); r.status != 200 {
		t.Errorf("with the right token: %d %s", r.status, r.body)
	}
	// Safe methods need none.
	if r := e.do("GET", "/api/v1/auth/me", nil, withCookie(s.token)); r.status != 200 {
		t.Errorf("GET without the header: %d", r.status)
	}
	// Every authenticated unsafe route is protected.
	for _, path := range []string{"/api/v1/auth/password"} {
		if r := e.do("POST", path, map[string]string{}, withCookie(s.token)); r.status != 403 {
			t.Errorf("POST %s without the header: %d", path, r.status)
		}
	}
}

func TestLogoutNeedsCSRFOnlyWithASession(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)
	if r := e.do("POST", "/api/v1/auth/logout", nil, withCookie(s.token)); r.status != 403 {
		t.Errorf("logout of a live session without the header: %d", r.status)
	}
	if n := e.count(`select count(*) from sessions`); n != 1 {
		t.Errorf("the session was deleted by a request refused for CSRF (%d left)", n)
	}
	for name, opts := range map[string][]reqOpt{
		"no cookie":      nil,
		"unknown cookie": {withCookie(strings.Repeat("B", 43))},
		"garbage cookie": {withCookie("x")},
	} {
		r := e.do("POST", "/api/v1/auth/logout", nil, opts...)
		if r.status != 204 || r.sessionCookie() == nil || r.sessionCookie().MaxAge >= 0 {
			t.Errorf("logout with %s: %d cookie %+v", name, r.status, r.sessionCookie())
		}
	}
}

func TestForeignOriginIsRefusedBeforeAnyCredentialCheck(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/api/v1/auth/login", "/api/v1/auth/password/forgot", "/api/v1/auth/password/reset", "/api/v1/auth/logout"} {
		r := e.do("POST", path, map[string]string{"email": ownerEmail, "password": seed.DevPassword},
			header("Origin", "https://evil.example"))
		if r.status != 403 || r.json()["message"] != "cross-origin request refused" {
			t.Errorf("POST %s with a foreign origin: %d %s", path, r.status, r.body)
		}
	}
	if n := e.count(`select count(*) from sessions`) + e.count(`select count(*) from login_throttle`) + e.count(`select count(*) from password_resets`); n != 0 {
		t.Errorf("a refused request touched the database (%d rows)", n)
	}
	// The request's own origin, and a request without Origin, are fine.
	if r := e.login(ownerEmail, seed.DevPassword, header("Origin", e.srv.URL)); r.status != 200 {
		t.Errorf("same-origin login: %d %s", r.status, r.body)
	}
	if r := e.login(ownerEmail, seed.DevPassword); r.status != 200 {
		t.Errorf("login without Origin: %d", r.status)
	}
	if r := e.login(ownerEmail, seed.DevPassword, header("Origin", "null")); r.status != 403 {
		t.Errorf("login with Origin null: %d", r.status)
	}
}

func TestAllowedOriginsAreAccepted(t *testing.T) {
	e := newEnv(t, func(c *configT, _ *auth.Options) { c.AllowedOrigins = []string{"https://spa.example.test"} })
	if r := e.login(ownerEmail, seed.DevPassword, header("Origin", "https://spa.example.test")); r.status != 200 {
		t.Errorf("listed origin: %d", r.status)
	}
	if r := e.login(ownerEmail, seed.DevPassword, header("Origin", "https://other.example.test")); r.status != 403 {
		t.Errorf("unlisted origin: %d", r.status)
	}
}

func TestRoutesAndMethods(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct{ method, path, allow string }{
		{"GET", "/api/v1/auth/login", "POST"},
		{"PUT", "/api/v1/auth/logout", "POST"},
		{"DELETE", "/api/v1/auth/me", "GET, PATCH"},
		{"POST", "/api/v1/auth/me", "GET, PATCH"},
		{"POST", "/api/v1/auth/permissions", "GET"},
		{"GET", "/api/v1/auth/password", "POST"},
		{"GET", "/api/v1/auth/password/forgot", "POST"},
		{"PATCH", "/api/v1/auth/password/reset", "POST"},
	} {
		r := e.do(c.method, c.path, nil)
		if r.status != 405 || r.header.Get("Allow") != c.allow || r.json()["message"] != "method not allowed" {
			t.Errorf("%s %s: %d Allow %q %s", c.method, c.path, r.status, r.header.Get("Allow"), r.body)
		}
	}
	if r := e.do("GET", "/api/v1/auth/nothing", nil); r.status != 404 {
		t.Errorf("unknown auth path: %d", r.status)
	}
	// The health endpoints do not need a session.
	for _, path := range []string{"/healthz", "/readyz"} {
		if r := e.do("GET", path, nil); r.status != 200 {
			t.Errorf("%s without a session: %d %s", path, r.status, r.body)
		}
	}
}

func TestMeIsNotCacheable(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)
	if r := e.do("GET", "/api/v1/auth/me", nil, withCookie(s.token)); r.header.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", r.header.Get("Cache-Control"))
	}
}

func TestSessionRecordsAddressAndAgent(t *testing.T) {
	e := newEnv(t)
	e.login(ownerEmail, seed.DevPassword, header("User-Agent", "Test\xffAgent/1.0"))
	var ip, ua string
	if err := e.pool.QueryRow(t.Context(), `select host(ip), user_agent from sessions`).Scan(&ip, &ua); err != nil {
		t.Fatal(err)
	}
	if ip != "127.0.0.1" || ua != "TestAgent/1.0" {
		t.Errorf("ip %q user_agent %q", ip, ua)
	}
	// Invalid UTF-8 is dropped, so the insert never fails on a hostile User-Agent.
}
