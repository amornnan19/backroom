package invitations_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/perm"
)

const (
	invPath    = "/api/v1/invitations"
	unknownInv = "01940900-0000-7000-8000-0000000000ff"
)

func filters(s string) string { return "?filters=" + url.QueryEscape(s) }

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// tokenOf returns the token in a mailed link.
func tokenOf(t *testing.T, link string) string {
	t.Helper()
	prefix := publicURL + "/accept-invitation?token="
	if !strings.HasPrefix(link, prefix) {
		t.Fatalf("link %q does not start with %q", link, prefix)
	}
	return strings.TrimPrefix(link, prefix)
}

func (e *env) lastMail() sentMail {
	e.t.Helper()
	all := e.mail.all()
	if len(all) == 0 {
		e.t.Fatal("no mail was sent")
	}
	return all[len(all)-1]
}

// invite creates an invitation as u and returns the response.
func invite(u *user, email, branch, role string) resp {
	return u.send(http.MethodPost, invPath, map[string]any{"email": email, "name": "Invitee", "branch_id": branch, "role_id": role}, nil)
}

func lookup(e *env, token string) resp {
	return (&user{e: e}).send(http.MethodPost, "/api/v1/auth/invitations/lookup", map[string]any{"token": token}, nil)
}

func TestCreateStoresTheHashAndMailsTheLink(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	res := o.send(http.MethodPost, invPath, map[string]any{"email": "  New.Person@Backroom.Test ", "name": " Nina Newcomer ", "branch_id": bkk, "role_id": cashierRole}, nil)
	wantStatus(t, "create", res, 201)
	d := res.data()
	if d["email"] != "new.person@backroom.test" || d["name"] != "Nina Newcomer" || d["status"] != "pending" || d["accepted_at"] != nil || d["revoked_at"] != nil || d["version"] != float64(1) {
		t.Errorf("created: %v", d)
	}
	br, role, by := d["branch"].(map[string]any), d["role"].(map[string]any), d["invited_by"].(map[string]any)
	if br["code"] != "BKK" || br["id"] != bkk || role["id"] != cashierRole || role["name"] != "cashier" || by["id"] != ownerStaff || by["name"] != "Olivia Owner" {
		t.Errorf("created refs: %v", d)
	}
	for _, key := range []string{"token", "token_hash", "link"} {
		if _, ok := d[key]; ok {
			t.Errorf("the response has %q", key)
		}
	}
	expires, _ := time.Parse(time.RFC3339, d["expires_at"].(string))
	if left := time.Until(expires); left < 7*24*time.Hour-time.Minute || left > 7*24*time.Hour+time.Minute {
		t.Errorf("expires in %v, want 7 days", left)
	}

	mails := e.mail.all()
	if len(mails) != 1 {
		t.Fatalf("%d mails, want 1", len(mails))
	}
	m := mails[0]
	if m.to != "new.person@backroom.test" || m.name != "Nina Newcomer" || m.branch != "Bangkok" {
		t.Errorf("mail: %+v", m)
	}
	token := tokenOf(t, m.link)
	sum := sha256.Sum256([]byte(token))
	var stored string
	if err := e.pool.QueryRow(t.Context(), `select encode(token_hash, 'hex') from invitations where id = $1`, d["id"]).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != hex.EncodeToString(sum[:]) {
		t.Error("the stored hash is not the SHA-256 of the token in the link")
	}
	if e.count(`select count(*) from invitations where encode(token_hash, 'escape') = $1`, token) != 0 {
		t.Error("the token is stored in clear")
	}
	// The staff row does not exist yet.
	if e.count(`select count(*) from staff where lower(email) = 'new.person@backroom.test'`) != 0 {
		t.Error("an invitation made a staff row")
	}
}

func TestCreateValidation(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	post := func(body map[string]any) resp { return o.send(http.MethodPost, invPath, body, nil) }
	ok := func() map[string]any {
		return map[string]any{"email": "valid@backroom.test", "name": "Valid", "branch_id": bkk, "role_id": cashierRole}
	}
	with := func(k string, v any) map[string]any { b := ok(); b[k] = v; return b }

	wantField(t, "no email", post(with("email", "  ")), "email", "is required")
	for _, bad := range []string{"plain", "a@b", "a b@c.test", "@c.test", "a@@c.test", "a@c@d.test", "a@.test", "a@c.", "a\x07@c.test", strings.Repeat("a", 250) + "@c.test"} {
		wantField(t, "email "+bad, post(with("email", bad)), "email", "must be a valid email address")
	}
	wantField(t, "no name", post(with("name", " ")), "name", "is required")
	wantField(t, "long name", post(with("name", strings.Repeat("n", 101))), "name", "must be at most 100 characters")
	wantField(t, "branch not a uuid", post(with("branch_id", "nope")), "branch_id", "must be a valid uuid")
	wantField(t, "role not a uuid", post(with("role_id", "")), "role_id", "must be a valid uuid")
	wantField(t, "unknown role", post(with("role_id", missing)), "role_id", "does not exist")
	if n := e.count(`select count(*) from invitations`); n != 0 || len(e.mail.all()) != 0 {
		t.Errorf("a refused call left %d invitations and %d mails", n, len(e.mail.all()))
	}
	wantStatus(t, "unknown field", post(map[string]any{"zzz": 1}), 400)
}

func TestCreateRefusesAnAddressThatIsTakenOrOpen(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	wantField(t, "an existing member", invite(o, "Owner@Backroom.Test", bkk, cashierRole), "email", "already exists")
	wantField(t, "an inactive member", invite(o, "former@backroom.test", bkk, cashierRole), "email", "already exists")
	first := invite(o, "twice@backroom.test", bkk, cashierRole)
	wantStatus(t, "first", first, 201)
	wantField(t, "second, same case", invite(o, "twice@backroom.test", cnx, managerRole), "email", "already invited")
	wantField(t, "second, other case", invite(o, "TWICE@backroom.test", bkk, cashierRole), "email", "already invited")
	if len(e.mail.all()) != 1 {
		t.Errorf("%d mails, want 1", len(e.mail.all()))
	}
	// An expired invitation is still open: resend or revoke it.
	e.exec(`update invitations set expires_at = now() - interval '1 minute'`)
	wantField(t, "expired but open", invite(o, "twice@backroom.test", bkk, cashierRole), "email", "already invited")
	wantStatus(t, "revoke", o.send(http.MethodDelete, invPath+"/"+first.data()["id"].(string), nil, nil), 200)
	wantStatus(t, "invite again after the revoke", invite(o, "twice@backroom.test", bkk, cashierRole), 201)
}

func TestCreateRefusesEscalationAndAnotherBranch(t *testing.T) {
	e := newEnv(t)
	mid := e.role("inviter", perm.StaffCreate, "products:list")
	caller := e.login(map[string]string{bkk: mid})
	wide := e.role("wide", "products:list", "products:create")
	narrow := e.role("narrow", "products:list")

	wantField(t, "a role that grants more", invite(caller, "a@backroom.test", bkk, wide), "role_id", "grants a permission you do not hold")
	wantStatus(t, "a narrower role", invite(caller, "b@backroom.test", bkk, narrow), 201)
	wantStatus(t, "a branch the caller is not in", invite(caller, "c@backroom.test", cnx, narrow), 403)
	wantStatus(t, "an unknown branch", invite(caller, "d@backroom.test", missing, narrow), 403)

	// staff:create only in the other branch: the route's global rule passes, the
	// branch check inside the request does not.
	other := e.login(map[string]string{cnx: e.role("cnx inviter", perm.StaffCreate), bkk: e.role("nothing")})
	wantStatus(t, "staff:create held in another branch", invite(other, "e@backroom.test", bkk, e.role("empty")), 403)
	if n := e.count(`select count(*) from invitations`); n != 1 {
		t.Errorf("%d invitations, want only the allowed one", n)
	}
}

func TestRoutesNeedTheirPermission(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	made := invite(o, "p@backroom.test", bkk, cashierRole).data()["id"].(string)
	nobody := e.login(map[string]string{bkk: e.role("nothing")})
	wantStatus(t, "list", nobody.get(invPath), 403)
	wantStatus(t, "create", invite(nobody, "q@backroom.test", bkk, cashierRole), 403)
	wantStatus(t, "resend", nobody.send(http.MethodPost, invPath+"/"+made+"/resend", nil, nil), 403)
	wantStatus(t, "revoke", nobody.send(http.MethodDelete, invPath+"/"+made, nil, nil), 403)
	lister := e.login(map[string]string{bkk: e.role("lister", perm.StaffList)})
	wantStatus(t, "list with staff:list", lister.get(invPath), 200)
	wantStatus(t, "create with staff:list only", invite(lister, "q@backroom.test", bkk, cashierRole), 403)
}

func TestListShowsTheDerivedStatus(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	idOf := func(email string) string {
		return invite(o, email, bkk, cashierRole).data()["id"].(string)
	}
	pending, expired, revoked, accepted := idOf("pending@backroom.test"), idOf("expired@backroom.test"), idOf("revoked@backroom.test"), idOf("accepted@backroom.test")
	e.exec(`update invitations set expires_at = now() - interval '1 second' where id = $1`, expired)
	wantStatus(t, "revoke", o.send(http.MethodDelete, invPath+"/"+revoked, nil, nil), 200)
	joined := e.staff(nil)
	e.exec(`update invitations set accepted_at = now(), accepted_staff_id = $2 where id = $1`, accepted, joined.id)

	res := o.get(invPath)
	wantStatus(t, "list", res, 200)
	got := map[string]string{}
	for _, row := range res.rows() {
		m := row.(map[string]any)
		got[m["id"].(string)] = m["status"].(string)
		for _, key := range []string{"token", "token_hash"} {
			if _, ok := m[key]; ok {
				t.Errorf("a row has %q", key)
			}
		}
	}
	want := map[string]string{pending: "pending", expired: "expired", revoked: "revoked", accepted: "accepted"}
	for id, status := range want {
		if got[id] != status {
			t.Errorf("%s: status %q, want %q", id, got[id], status)
		}
	}
	if first := res.rows()[0].(map[string]any); first["id"] != accepted {
		t.Errorf("newest first: got %v first", first["email"])
	}
	if res.json()["total"] != float64(4) {
		t.Errorf("total %v", res.json()["total"])
	}
	for status, id := range map[string]string{"pending": pending, "expired": expired, "revoked": revoked, "accepted": accepted} {
		f := o.get(invPath + filters(`[{"field":"status","operator":"eq","value":"`+status+`"}]`))
		wantStatus(t, "filter "+status, f, 200)
		if rows := f.rows(); len(rows) != 1 || rows[0].(map[string]any)["id"] != id {
			t.Errorf("filter status=%s: %v", status, rows)
		}
	}
	wantStatus(t, "an unknown status", o.get(invPath+filters(`[{"field":"status","operator":"eq","value":"lost"}]`)), 422)
	wantStatus(t, "sort by status is not offered", o.get(invPath+"?sort=status"), 422)
	byEmail := o.get(invPath + "?sort=email&per_page=1")
	if rows := byEmail.rows(); len(rows) != 1 || rows[0].(map[string]any)["email"] != "accepted@backroom.test" {
		t.Errorf("sort by email: %v", rows)
	}
	many := o.get(invPath + "?ids=" + pending + "," + expired)
	if wantStatus(t, "ids", many, 200); len(many.rows()) != 2 {
		t.Errorf("ids: %d rows", len(many.rows()))
	}
}

func TestResendMakesANewTokenAndKillsTheOldOne(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	id := invite(o, "again@backroom.test", bkk, cashierRole).data()["id"].(string)
	oldToken := tokenOf(t, e.lastMail().link)
	wantStatus(t, "the first token works", lookup(e, oldToken), 200)
	e.exec(`update invitations set expires_at = now() - interval '1 hour' where id = $1`, id)
	wantStatus(t, "an expired token", lookup(e, oldToken), 404)

	res := o.send(http.MethodPost, invPath+"/"+id+"/resend", nil, nil)
	wantStatus(t, "resend an expired one", res, 200)
	if res.data()["status"] != "pending" || res.data()["version"] != float64(2) {
		t.Errorf("resent: %v", res.data())
	}
	if len(e.mail.all()) != 2 {
		t.Fatalf("%d mails, want 2", len(e.mail.all()))
	}
	newToken := tokenOf(t, e.lastMail().link)
	if newToken == oldToken {
		t.Fatal("the token did not change")
	}
	wantStatus(t, "the old token", lookup(e, oldToken), 404)
	wantStatus(t, "the new token", lookup(e, newToken), 200)
	expires, _ := time.Parse(time.RFC3339, res.data()["expires_at"].(string))
	if left := time.Until(expires); left < 7*24*time.Hour-time.Minute {
		t.Errorf("the new expiry is in %v", left)
	}

	wantStatus(t, "unknown", o.send(http.MethodPost, invPath+"/"+unknownInv+"/resend", nil, nil), 404)
	wantStatus(t, "malformed", o.send(http.MethodPost, invPath+"/nope/resend", nil, nil), 404)
	// Not open any more.
	wantStatus(t, "revoke", o.send(http.MethodDelete, invPath+"/"+id, nil, nil), 200)
	if r := o.send(http.MethodPost, invPath+"/"+id+"/resend", nil, nil); r.status != 409 || r.message() != "invitation is no longer open" {
		t.Errorf("resend a revoked one: %d %s", r.status, r.body)
	}
	if len(e.mail.all()) != 2 {
		t.Errorf("a refused resend sent mail")
	}
	e.exec(`update invitations set revoked_at = null, accepted_at = now(), accepted_staff_id = $2 where id = $1`, id, ownerStaff)
	wantStatus(t, "resend an accepted one", o.send(http.MethodPost, invPath+"/"+id+"/resend", nil, nil), 409)
}

func TestRevoke(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	id := invite(o, "gone@backroom.test", bkk, cashierRole).data()["id"].(string)
	token := tokenOf(t, e.lastMail().link)
	res := o.send(http.MethodDelete, invPath+"/"+id, nil, nil)
	wantStatus(t, "revoke", res, 200)
	if res.data()["status"] != "revoked" || res.data()["revoked_at"] == nil {
		t.Errorf("revoked: %v", res.data())
	}
	wantStatus(t, "the link", lookup(e, token), 404)
	if r := o.send(http.MethodDelete, invPath+"/"+id, nil, nil); r.status != 409 || r.message() != "invitation is no longer open" {
		t.Errorf("revoke twice: %d %s", r.status, r.body)
	}
	wantStatus(t, "unknown", o.send(http.MethodDelete, invPath+"/"+unknownInv, nil, nil), 404)
	wantStatus(t, "malformed", o.send(http.MethodDelete, invPath+"/nope", nil, nil), 404)
	// An expired invitation can be revoked too.
	other := invite(o, "late@backroom.test", bkk, cashierRole).data()["id"].(string)
	e.exec(`update invitations set expires_at = now() - interval '1 day' where id = $1`, other)
	wantStatus(t, "revoke an expired one", o.send(http.MethodDelete, invPath+"/"+other, nil, nil), 200)
}

// Nobody changes an invitation whose role grants more than they hold in its
// branch, for a resend and for a revoke.
func TestNobodyChangesAnInvitationForMore(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	big := e.role("big", "products:list", "products:create")
	small := e.role("small inviter", perm.StaffCreate, "products:list")
	caller := e.login(map[string]string{bkk: small})
	bigInv := invite(o, "big@backroom.test", bkk, big).data()["id"].(string)
	smallInv := invite(o, "small@backroom.test", bkk, e.role("tiny", "products:list")).data()["id"].(string)
	mails := len(e.mail.all())

	wantField(t, "resend", caller.send(http.MethodPost, invPath+"/"+bigInv+"/resend", nil, nil), "id", "holds a permission you do not hold")
	wantField(t, "revoke", caller.send(http.MethodDelete, invPath+"/"+bigInv, nil, nil), "id", "holds a permission you do not hold")
	if len(e.mail.all()) != mails || e.count(`select count(*) from invitations where revoked_at is not null`) != 0 || e.count(`select version from invitations where id = $1`, bigInv) != 1 {
		t.Error("a refused call changed the invitation")
	}
	wantStatus(t, "resend a smaller one", caller.send(http.MethodPost, invPath+"/"+smallInv+"/resend", nil, nil), 200)
	wantStatus(t, "revoke a smaller one", caller.send(http.MethodDelete, invPath+"/"+smallInv, nil, nil), 200)
	// Another branch's invitation, with a role that grants something: the caller
	// holds nothing there.
	cnxInv := invite(o, "cnx@backroom.test", cnx, e.role("cnx role", "products:list")).data()["id"].(string)
	wantStatus(t, "revoke an invitation to a branch the caller is not in", caller.send(http.MethodDelete, invPath+"/"+cnxInv, nil, nil), 403)
	wantStatus(t, "the owner revokes the big one", o.send(http.MethodDelete, invPath+"/"+bigInv, nil, nil), 200)
}

func TestInvitationsAreThrottledPerInviter(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	var firstID string
	for i := range 19 {
		res := invite(o, "t"+string(rune('a'+i))+"@backroom.test", bkk, cashierRole)
		wantStatus(t, "create", res, 201)
		if i == 0 {
			firstID = res.data()["id"].(string)
		}
	}
	// A resend is the twentieth.
	wantStatus(t, "resend", o.send(http.MethodPost, invPath+"/"+firstID+"/resend", nil, nil), 200)
	res := invite(o, "over@backroom.test", bkk, cashierRole)
	wantStatus(t, "the twenty-first", res, 429)
	if ra := res.header.Get("Retry-After"); ra == "" || ra == "0" {
		t.Errorf("Retry-After %q", ra)
	}
	wantStatus(t, "resend over the limit", o.send(http.MethodPost, invPath+"/"+firstID+"/resend", nil, nil), 429)
	if n := e.count(`select count(*) from invitations where email = 'over@backroom.test'`); n != 0 {
		t.Error("a throttled call created an invitation")
	}
	// Another inviter has their own count.
	other := e.login(map[string]string{bkk: e.role("other inviter", perm.StaffCreate)})
	wantStatus(t, "another inviter", invite(other, "fresh@backroom.test", bkk, e.role("none")), 201)
	// The lock lasts the hour: a row that is under its limit is not cleaned up
	// by the ordinary window either (see the auth tests).
}

// Nothing the project forbids logging reaches the log: no address, token, link
// or name. The mailer here is not the log mailer, so the link is not logged by
// anybody.
func TestNothingSensitiveIsLogged(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	res := invite(o, "secret.person@backroom.test", bkk, cashierRole)
	wantStatus(t, "create", res, 201)
	id := res.data()["id"].(string)
	first := tokenOf(t, e.lastMail().link)
	wantStatus(t, "resend", o.send(http.MethodPost, invPath+"/"+id+"/resend", nil, nil), 200)
	second := tokenOf(t, e.lastMail().link)
	lookup(e, second)
	o.get(invPath)
	invite(o, "secret.person@backroom.test", bkk, cashierRole) // refused: already invited
	wantStatus(t, "revoke", o.send(http.MethodDelete, invPath+"/"+id, nil, nil), 200)

	// A mailer that fails: the invitation stays and the failure is logged bare.
	e.mail.mu.Lock()
	e.mail.err = http.ErrAbortHandler
	e.mail.mu.Unlock()
	failed := invite(o, "failing.person@backroom.test", bkk, cashierRole)
	wantStatus(t, "create with a failing mailer", failed, 201)
	if e.count(`select count(*) from invitations where email = 'failing.person@backroom.test'`) != 1 {
		t.Error("a mail failure removed the invitation")
	}
	failedToken := tokenOf(t, e.lastMail().link)

	out := e.logs.String()
	for _, secret := range []string{"secret.person", "failing.person", first, second, failedToken, "accept-invitation", "Invitee", "backroom-dev-password"} {
		if strings.Contains(out, secret) {
			t.Errorf("the log contains %q:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "invitation mail failed") {
		t.Errorf("the mail failure was not logged:\n%s", out)
	}
}

// Create, look up, accept, sign in: the whole path of one invitation.
func TestAnInvitedPersonCanAcceptAndSignIn(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	role := e.role("clerk", "products:list", "stock:list")
	wantStatus(t, "create", invite(o, "joiner@backroom.test", cnx, role), 201)
	token := tokenOf(t, e.lastMail().link)
	pub := &user{e: e}

	look := lookup(e, token)
	wantStatus(t, "lookup", look, 200)
	if look.data()["email"] != "joiner@backroom.test" || look.data()["name"] != "Invitee" {
		t.Errorf("lookup: %v", look.data())
	}
	acc := pub.send(http.MethodPost, "/api/v1/auth/invitations/accept", map[string]any{"token": token, "password": "a long enough passphrase", "name": "Joiner Real"}, nil)
	wantStatus(t, "accept", acc, 204)

	joined := &user{e: e, email: "joiner@backroom.test"}
	res := joined.send(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": joined.email, "password": "a long enough passphrase"}, nil)
	wantStatus(t, "sign in", res, 200)
	for _, c := range res.cookies {
		if c.Name == "backroom_session" {
			joined.cookie = c.Value
		}
	}
	me := joined.get("/api/v1/auth/me")
	wantStatus(t, "me", me, 200)
	if me.data()["name"] != "Joiner Real" {
		t.Errorf("me: %v", me.data())
	}
	perms := joined.send(http.MethodGet, "/api/v1/auth/permissions", nil, joined.in(cnx)).data()["permissions"]
	var got []string
	for _, p := range perms.([]any) {
		got = append(got, p.(string))
	}
	slices.Sort(got)
	if strings.Join(got, ",") != "products:list,stock:list" {
		t.Errorf("permissions %v", got)
	}
	// The invitation is spent.
	wantStatus(t, "lookup again", lookup(e, token), 404)
	if r := invite(o, "joiner@backroom.test", cnx, role); r.status != 422 {
		t.Errorf("inviting a member: %d", r.status)
	}
	list := o.get(invPath)
	if list.rows()[0].(map[string]any)["status"] != "accepted" {
		t.Errorf("the list shows %v", list.rows()[0])
	}
}

// Resend and revoke need staff:create in the invitation's branch, as create
// does, whatever the caller holds elsewhere.
func TestResendAndRevokeNeedStaffCreateInTheInvitationsBranch(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	narrow := e.role("narrow", "products:list")
	creator := e.role("creator", perm.StaffCreate, "products:list")
	// staff:create in CNX only; in BKK the caller can do less than the role.
	caller := e.login(map[string]string{cnx: creator, bkk: narrow})
	id := invite(o, "bkk@backroom.test", bkk, narrow).data()["id"].(string)
	mails := len(e.mail.all())

	wantStatus(t, "resend", caller.send(http.MethodPost, invPath+"/"+id+"/resend", nil, nil), 403)
	wantStatus(t, "revoke", caller.send(http.MethodDelete, invPath+"/"+id, nil, nil), 403)
	if len(e.mail.all()) != mails || e.count(`select count(*) from invitations where revoked_at is not null or version > 1`) != 0 {
		t.Error("a refused call changed the invitation")
	}
	// The same caller manages an invitation in the branch where they hold it.
	here := invite(o, "cnx@backroom.test", cnx, narrow).data()["id"].(string)
	wantStatus(t, "resend in CNX", caller.send(http.MethodPost, invPath+"/"+here+"/resend", nil, nil), 200)
	wantStatus(t, "revoke in CNX", caller.send(http.MethodDelete, invPath+"/"+here, nil, nil), 200)
}

// A closed invitation whose role was deleted is listed with role null and is
// still closed (409), not missing (404).
func TestAClosedInvitationOutlivesItsRole(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	role := e.role("short lived", "products:list")
	id := invite(o, "history@backroom.test", bkk, role).data()["id"].(string)
	wantStatus(t, "revoke", o.send(http.MethodDelete, invPath+"/"+id, nil, nil), 200)
	e.exec(`delete from roles where id = $1`, role)

	list := o.get(invPath)
	wantStatus(t, "list", list, 200)
	var found map[string]any
	for _, r := range list.rows() {
		if r.(map[string]any)["id"] == id {
			found = r.(map[string]any)
		}
	}
	if found == nil || found["role"] != nil || found["status"] != "revoked" {
		t.Errorf("the closed invitation: %v", found)
	}
	wantStatus(t, "resend", o.send(http.MethodPost, invPath+"/"+id+"/resend", nil, nil), 409)
	wantStatus(t, "revoke again", o.send(http.MethodDelete, invPath+"/"+id, nil, nil), 409)
}
