package contract

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/auth/password"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

const (
	authBase   = "/api/v1/auth"
	evilOrigin = "http://evil.test"
	newPass    = "a brand new passphrase"
)

// notExercised lists documented auth responses no test here can trigger, each
// with the reason. Everything else the document promises is triggered.
var notExercised = map[string]string{}

type sentMail struct{ to, link string }

type captureMailer struct{ sent chan sentMail }

func (m captureMailer) SendPasswordReset(_ context.Context, to, link string) error {
	m.sent <- sentMail{to, link}
	return nil
}

func (m captureMailer) SendInvitation(_ context.Context, to, _, _, link string) error {
	m.sent <- sentMail{to, link}
	return nil
}

// resetToken waits for the mail the worker sends and returns the token in its
// link.
func (m captureMailer) resetToken(t *testing.T) string {
	t.Helper()
	select {
	case s := <-m.sent:
		u, err := url.Parse(s.link)
		if err != nil || u.Query().Get("token") == "" {
			t.Fatal("the reset mail has no token")
		}
		return u.Query().Get("token")
	case <-time.After(10 * time.Second):
		t.Fatal("no reset mail")
		return ""
	}
}

// withSlotsHeld runs fn while every password-hashing slot is taken, so a
// request that needs one is answered 503 after a short wait.
func withSlotsHeld(fn func()) {
	defer password.SetWaitLimit(100 * time.Millisecond)()
	free := password.HoldSlots()
	defer free()
	fn()
}

func TestHealthEndpointsMatchDocument(t *testing.T) {
	doc := loadDoc(t)
	srv := newServer(t, unreachablePool(t), captureMailer{sent: make(chan sentMail, 1)})
	x := newExerciser(t, doc, srv.URL)
	exerciseHealth(t, x, true)
}

// exerciseHealth drives /healthz and /readyz. dbDown says the server's
// database does not answer.
func exerciseHealth(t *testing.T, x *exerciser, dbDown bool) {
	t.Helper()
	wantDB := "up"
	readyz := http.StatusOK
	if dbDown {
		wantDB, readyz = "down", http.StatusServiceUnavailable
	}
	for p, want := range map[string]int{"/healthz": 200, "/readyz": readyz} {
		get := x.do(call{method: "GET", path: p, want: want})
		if p == "/healthz" && get.json()["database"] != wantDB {
			t.Errorf("/healthz database = %v, want %s", get.json()["database"], wantDB)
		}
		x.do(call{method: "PUT", path: p, body: "{}", want: 405})
		// HEAD is not listed as an operation (see TestRoutesAgreeWithDocument):
		// it answers like GET, without a body.
		head := x.do(call{method: "HEAD", path: p, want: get.status, invalid: true})
		if len(head.body) != 0 {
			t.Errorf("HEAD %s has a body", p)
		}
		if head.header.Get("Content-Type") != get.header.Get("Content-Type") {
			t.Errorf("HEAD %s Content-Type = %q, GET has %q", p, head.header.Get("Content-Type"), get.header.Get("Content-Type"))
		}
	}
	x.do(call{method: "GET", path: "/nope", want: 404})
	x.do(call{method: "POST", path: authBase + "/nope", body: "{}", want: 404})
}

func TestAuthResponsesMatchDocument(t *testing.T) {
	doc := loadDoc(t)
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	mail := captureMailer{sent: make(chan sentMail, 8)}
	srv := newServer(t, pool, mail)
	x := newExerciser(t, doc, srv.URL)

	// The same checks against a server whose database is down, for the 503 of
	// /readyz.
	down := newServer(t, unreachablePool(t), mail)
	exerciseHealth(t, x.at(down.URL), true)
	exerciseHealth(t, x, false)

	signIn := func(email, pw string) (token, csrf string) {
		t.Helper()
		res := x.do(call{method: "POST", path: authBase + "/login", body: map[string]any{"email": email, "password": pw}, want: 200})
		for _, c := range res.cookies {
			if c.Name == "backroom_session" {
				token = c.Value
			}
		}
		if token == "" {
			t.Fatal("login set no session cookie")
		}
		me := x.do(call{method: "GET", path: authBase + "/me", session: token, want: 200})
		csrf, _ = me.data()["csrf_token"].(string)
		if csrf == "" {
			t.Fatal("GET /me returned no csrf_token")
		}
		return token, csrf
	}
	authed := func(token, csrf string) map[string]string { return map[string]string{"X-CSRF-Token": csrf} }

	// Wrong methods: the path answers 405 and lists what it does accept.
	for _, p := range []string{"/login", "/logout", "/me", "/permissions", "/password", "/password/forgot", "/password/reset", "/invitations/lookup", "/invitations/accept"} {
		x.do(call{method: "PUT", path: authBase + p, body: "{}", want: 405})
	}

	// Errors every endpoint with a JSON body shares. valid is a request that
	// is correct for the endpoint, used where the request itself must be valid.
	probeBody := func(path string, valid any, token, csrf string) {
		t.Helper()
		h := map[string]string{}
		if csrf != "" {
			h["X-CSRF-Token"] = csrf
		}
		m := "POST"
		if path == authBase+"/me" {
			m = "PATCH"
		}
		x.do(call{method: m, path: path, body: map[string]any{"zzz_unknown_field": 1}, session: token, header: h, want: 400, invalid: true})
		x.do(call{method: m, path: path, body: `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, session: token, header: h, want: 413, invalid: true})
		x.do(call{method: m, path: path, body: "{}", contentType: "text/plain", session: token, header: h, want: 415, invalid: true})
		origin := map[string]string{"Origin": evilOrigin}
		for k, v := range h {
			origin[k] = v
		}
		x.do(call{method: m, path: path, body: valid, session: token, header: origin, want: 403})
	}

	// login
	owner, ownerCSRF := signIn("owner@backroom.test", seed.DevPassword)
	probeBody(authBase+"/login", map[string]any{"email": "owner@backroom.test", "password": "x"}, "", "")
	x.do(call{method: "POST", path: authBase + "/login", body: map[string]any{"email": "nobody@backroom.test", "password": "x"}, want: 401})
	x.do(call{method: "POST", path: authBase + "/login", body: map[string]any{"email": "", "password": "x"}, want: 422})
	for range 5 {
		x.do(call{method: "POST", path: authBase + "/login", body: map[string]any{"email": "locked@backroom.test", "password": "x"}, want: 401})
	}
	locked := x.do(call{method: "POST", path: authBase + "/login", body: map[string]any{"email": "locked@backroom.test", "password": "x"}, want: 429})
	if locked.header.Get("Retry-After") == "" {
		t.Error("429 without Retry-After")
	}
	withSlotsHeld(func() {
		busy := x.do(call{method: "POST", path: authBase + "/login", body: map[string]any{"email": "manager.cnx@backroom.test", "password": seed.DevPassword}, want: 503})
		if busy.header.Get("Retry-After") == "" {
			t.Error("503 without Retry-After")
		}
	})

	// me
	x.do(call{method: "GET", path: authBase + "/me", want: 401})
	stale := x.do(call{method: "GET", path: authBase + "/me", session: strings.Repeat("A", 43), want: 401})
	if len(stale.cookies) == 0 {
		t.Error("a cookie that is not a live session was not cleared")
	}
	x.do(call{method: "PATCH", path: authBase + "/me", body: map[string]any{"name": "Olivia"}, want: 401})
	x.do(call{method: "PATCH", path: authBase + "/me", body: map[string]any{"name": "Olivia"}, session: owner, header: map[string]string{"X-CSRF-Token": "wrong"}, want: 403})
	probeBody(authBase+"/me", map[string]any{"name": "Olivia"}, owner, ownerCSRF)
	x.do(call{method: "PATCH", path: authBase + "/me", body: map[string]any{"locale": "xx"}, session: owner, header: authed(owner, ownerCSRF), want: 422, invalid: true})
	updated := x.do(call{method: "PATCH", path: authBase + "/me", body: map[string]any{"name": "Olivia Owner", "locale": "en"}, session: owner, header: authed(owner, ownerCSRF), want: 200})
	if _, has := updated.data()["csrf_token"]; has {
		t.Error("PATCH /me returned csrf_token")
	}

	// permissions
	me := x.do(call{method: "GET", path: authBase + "/me", session: owner, want: 200})
	branches, _ := me.data()["branches"].([]any)
	if len(branches) == 0 {
		t.Fatal("the owner has no branch")
	}
	branch, _ := branches[0].(map[string]any)["id"].(string)
	x.do(call{method: "GET", path: authBase + "/permissions", header: map[string]string{"X-Branch-Id": branch}, want: 401})
	x.do(call{method: "GET", path: authBase + "/permissions", session: owner, header: map[string]string{"X-Branch-Id": branch}, want: 200})
	x.do(call{method: "GET", path: authBase + "/permissions", session: owner, header: map[string]string{"X-Branch-Id": "01940000-0000-7000-8000-00000000dead"}, want: 403})
	x.do(call{method: "GET", path: authBase + "/permissions", session: owner, header: map[string]string{"X-Branch-Id": "not-a-uuid"}, want: 422, invalid: true})
	x.do(call{method: "GET", path: authBase + "/permissions", session: owner, want: 422, invalid: true})

	// password (its own member: a change signs the others out)
	cashier, cashierCSRF := signIn("cashier.bkk@backroom.test", seed.DevPassword)
	pw := func(current, next string) map[string]any {
		return map[string]any{"current_password": current, "new_password": next}
	}
	x.do(call{method: "POST", path: authBase + "/password", body: pw(seed.DevPassword, newPass), want: 401})
	x.do(call{method: "POST", path: authBase + "/password", body: pw(seed.DevPassword, newPass), session: cashier, header: map[string]string{"X-CSRF-Token": "wrong"}, want: 403})
	probeBody(authBase+"/password", pw(seed.DevPassword, newPass), cashier, cashierCSRF)
	x.do(call{method: "POST", path: authBase + "/password", body: pw(seed.DevPassword, "short"), session: cashier, header: authed(cashier, cashierCSRF), want: 422})
	x.do(call{method: "POST", path: authBase + "/password", body: pw("not the password", newPass), session: cashier, header: authed(cashier, cashierCSRF), want: 422})
	withSlotsHeld(func() {
		x.do(call{method: "POST", path: authBase + "/password", body: pw(seed.DevPassword, newPass), session: cashier, header: authed(cashier, cashierCSRF), want: 503})
	})
	x.do(call{method: "POST", path: authBase + "/password", body: pw(seed.DevPassword, newPass), session: cashier, header: authed(cashier, cashierCSRF), want: 204})
	for range 5 {
		x.do(call{method: "POST", path: authBase + "/password", body: pw("not the password", newPass+"2"), session: cashier, header: authed(cashier, cashierCSRF), want: 422})
	}
	x.do(call{method: "POST", path: authBase + "/password", body: pw("not the password", newPass+"2"), session: cashier, header: authed(cashier, cashierCSRF), want: 429})

	// logout
	other, otherCSRF := signIn("cashier.cnx@backroom.test", seed.DevPassword)
	x.do(call{method: "POST", path: authBase + "/logout", session: other, header: map[string]string{"X-CSRF-Token": "wrong"}, want: 403})
	x.do(call{method: "POST", path: authBase + "/logout", session: other, header: map[string]string{"Origin": evilOrigin, "X-CSRF-Token": otherCSRF}, want: 403})
	out := x.do(call{method: "POST", path: authBase + "/logout", session: other, header: authed(other, otherCSRF), want: 204})
	if len(out.cookies) == 0 {
		t.Error("logout did not clear the cookie")
	}
	x.do(call{method: "POST", path: authBase + "/logout", want: 204})
	x.do(call{method: "GET", path: authBase + "/me", session: other, want: 401})

	// forgot and reset
	probeBody(authBase+"/password/forgot", map[string]any{"email": "manager.bkk@backroom.test"}, "", "")
	x.do(call{method: "POST", path: authBase + "/password/forgot", body: map[string]any{"email": ""}, want: 422})
	x.do(call{method: "POST", path: authBase + "/password/forgot", body: map[string]any{"email": "manager.bkk@backroom.test"}, want: 204})
	token := mail.resetToken(t)
	probeBody(authBase+"/password/reset", map[string]any{"token": token, "new_password": newPass}, "", "")
	x.do(call{method: "POST", path: authBase + "/password/reset", body: map[string]any{"token": "", "new_password": newPass}, want: 422})
	x.do(call{method: "POST", path: authBase + "/password/reset", body: map[string]any{"token": strings.Repeat("A", 43), "new_password": newPass}, want: 422})
	withSlotsHeld(func() {
		x.do(call{method: "POST", path: authBase + "/password/reset", body: map[string]any{"token": token, "new_password": newPass}, want: 503})
	})
	x.do(call{method: "POST", path: authBase + "/password/reset", body: map[string]any{"token": token, "new_password": newPass}, want: 204})
	for i := 0; ; i++ {
		if i > 30 {
			t.Fatal("reset was never throttled")
		}
		res := x.do(call{method: "POST", path: authBase + "/password/reset", body: map[string]any{"token": strings.Repeat("B", 43), "new_password": newPass}, want: 0}.orStatus(422, 429))
		if res.status == 429 {
			break
		}
	}
	for i := 0; ; i++ {
		if i > 30 {
			t.Fatal("forgot was never throttled")
		}
		email := "unknown" + itoa(i) + "@backroom.test"
		res := x.do(call{method: "POST", path: authBase + "/password/forgot", body: map[string]any{"email": email}, want: 0}.orStatus(204, 429))
		if res.status == 429 {
			break
		}
	}

	// invitations: the two public calls that carry the token in the body
	invite := func(email string) string {
		t.Helper()
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			t.Fatal(err)
		}
		tok := base64.RawURLEncoding.EncodeToString(raw)
		sum := sha256.Sum256([]byte(tok))
		if _, err := pool.Exec(context.Background(), `insert into invitations (email, name, branch_id, role_id, invited_by, token_hash, expires_at)
			values ($1, 'Invited Person', $2, $3, $4, $5, now() + interval '7 days')`, email, bkkBranch, cashierRoleID, ownerStaffID, sum[:]); err != nil {
			t.Fatal(err)
		}
		return tok
	}
	first := invite("invitee1@backroom.test")
	lookupPath, acceptPath := authBase+"/invitations/lookup", authBase+"/invitations/accept"
	probeBody(lookupPath, map[string]any{"token": first}, "", "")
	probeBody(acceptPath, map[string]any{"token": first, "password": newPass}, "", "")
	x.do(call{method: "POST", path: lookupPath, body: map[string]any{"token": ""}, want: 422})
	x.do(call{method: "POST", path: lookupPath, body: map[string]any{"token": strings.Repeat("A", 43)}, want: 404})
	if found := x.do(call{method: "POST", path: lookupPath, body: map[string]any{"token": first}, want: 200}); found.data()["email"] != "invitee1@backroom.test" {
		t.Errorf("lookup: %s", found.body)
	}
	x.do(call{method: "POST", path: acceptPath, body: map[string]any{"token": first}, want: 422, invalid: true})
	x.do(call{method: "POST", path: acceptPath, body: map[string]any{"token": first, "password": "short"}, want: 422})
	x.do(call{method: "POST", path: acceptPath, body: map[string]any{"token": strings.Repeat("A", 43), "password": newPass}, want: 404})
	withSlotsHeld(func() {
		x.do(call{method: "POST", path: acceptPath, body: map[string]any{"token": first, "password": newPass}, want: 503})
	})
	if res := x.do(call{method: "POST", path: acceptPath, body: map[string]any{"token": first, "password": newPass}, want: 204}); res.header.Get("Set-Cookie") != "" {
		t.Error("accepting an invitation set a cookie")
	}
	x.do(call{method: "POST", path: acceptPath, body: map[string]any{"token": first, "password": newPass}, want: 404})
	// A token that was valid when read and is not when the account is made: the
	// branch is closed in between (here: before, since the cheap read does not
	// look at the branch).
	closed := invite("invitee2@backroom.test")
	if _, err := pool.Exec(context.Background(), `update branches set is_active = false where id = $1`, bkkBranch); err != nil {
		t.Fatal(err)
	}
	x.do(call{method: "POST", path: acceptPath, body: map[string]any{"token": closed, "password": newPass}, want: 409})
	if _, err := pool.Exec(context.Background(), `update branches set is_active = true where id = $1`, bkkBranch); err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		if i > 30 {
			t.Fatal("the invitation calls were never throttled")
		}
		res := x.do(call{method: "POST", path: lookupPath, body: map[string]any{"token": strings.Repeat("D", 42) + string(rune('a'+i%26))}, want: 0}.orStatus(404, 429))
		if res.status == 429 {
			if res.header.Get("Retry-After") == "" {
				t.Error("429 without Retry-After")
			}
			break
		}
	}
	x.do(call{method: "POST", path: acceptPath, body: map[string]any{"token": first, "password": newPass}, want: 429})

	x.requireExercised([]string{"/healthz", "/readyz", "/api/v1/auth/"}, notExercised)
}
