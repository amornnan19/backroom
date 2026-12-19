package contract

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

const (
	branchesBase    = "/api/v1/branches"
	invitationsBase = "/api/v1/invitations"

	managerStaffID = "01940300-0000-7000-8000-000000000002"
	noInvitation   = "01940900-0000-7000-8000-0000000000ff"
)

// notExercisedStaff lists documented responses no test here can trigger, each
// with the reason. There are none.
var notExercisedStaff = map[string]string{}

// inviter signs in a staff member who holds only staff:create and staff:list
// in both branches, so an invitation whose role grants anything else is one
// they must not touch.
func inviter(t *testing.T, pool *pgxpool.Pool, x *exerciser) (string, string) {
	t.Helper()
	roleID, staffID := uuid.New(), uuid.New()
	email := "inviter-" + staffID.String() + "@backroom.test"
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`insert into roles (id, name, permissions) values ($1, $2, '{staff:create,staff:list}')`, []any{roleID, "inviter " + roleID.String()}},
		{`insert into staff (id, email, name, password_hash) select $1, $2, 'Inviter', password_hash from staff where email = 'owner@backroom.test'`, []any{staffID, email}},
		{`insert into staff_branches (id, staff_id, branch_id, role_id) select gen_random_uuid(), $1, id, $2 from branches`, []any{staffID, roleID}},
	} {
		if _, err := pool.Exec(context.Background(), q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	return signIn(t, x, email)
}

func TestStaffAndInvitationsResponsesMatchDocument(t *testing.T) {
	doc := loadDoc(t)
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	srv := newServer(t, pool, captureMailer{sent: make(chan sentMail, 64)})
	x := newExerciser(t, doc, srv.URL)
	owner, csrf := signIn(t, x, "owner@backroom.test")
	hdr := map[string]string{"X-CSRF-Token": csrf}
	bad := map[string]string{"X-CSRF-Token": "wrong"}

	// staff: list
	x.do(call{method: "GET", path: staffBase, want: 401})
	page := x.do(call{method: "GET", path: staffBase + "?page=1&per_page=2&sort=-updated_at&filters=" + url.QueryEscape(`[{"field":"is_active","operator":"eq","value":true}]`), session: owner, want: 200})
	if _, ok := page.json()["total"]; !ok {
		t.Error("a page-mode list has no total")
	}
	x.do(call{method: "GET", path: staffBase + "?ids=" + ownerStaffID + "," + managerStaffID, session: owner, want: 200})
	x.do(call{method: "GET", path: staffBase + "?sort=password_hash", session: owner, want: 422, invalid: true})
	x.do(call{method: "PUT", path: staffBase, body: "{}", session: owner, header: hdr, want: 405})
	// staff: get
	member := staffBase + "/" + managerStaffID
	x.do(call{method: "GET", path: member, want: 401})
	got := x.do(call{method: "GET", path: member, session: owner, want: 200})
	if _, ok := got.data()["password_hash"]; ok {
		t.Error("a staff response carries the password hash")
	}
	x.do(call{method: "GET", path: staffBase + "/" + noStaff, session: owner, want: 404})
	x.do(call{method: "POST", path: member, body: "{}", session: owner, header: hdr, want: 405})
	// staff: update
	patch := map[string]any{"version": 1, "name": "Mali Renamed"}
	x.do(call{method: "PATCH", path: member, body: patch, want: 401})
	x.do(call{method: "PATCH", path: member, body: patch, session: owner, header: bad, want: 403})
	x.do(call{method: "PATCH", path: member, body: patch, session: owner, header: hdr, want: 200})
	x.do(call{method: "PATCH", path: member, body: patch, session: owner, header: hdr, want: 409})
	x.do(call{method: "PATCH", path: staffBase + "/" + noStaff, body: patch, session: owner, header: hdr, want: 404})
	x.do(call{method: "PATCH", path: member, body: map[string]any{"zzz_unknown_field": 1}, session: owner, header: hdr, want: 400, invalid: true})
	x.do(call{method: "PATCH", path: member, body: `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, session: owner, header: hdr, want: 413, invalid: true})
	x.do(call{method: "PATCH", path: member, body: "{}", contentType: "text/plain", session: owner, header: hdr, want: 415, invalid: true})
	x.do(call{method: "PATCH", path: staffBase + "/" + ownerStaffID, body: map[string]any{"version": 1, "is_active": false}, session: owner, header: hdr, want: 422})
	x.do(call{method: "PATCH", path: member, body: map[string]any{"version": 2, "is_active": false}, session: owner, header: hdr, want: 200})
	x.do(call{method: "PATCH", path: member, body: map[string]any{"version": 3, "is_active": true}, session: owner, header: hdr, want: 200})

	// branches
	x.do(call{method: "GET", path: branchesBase, want: 401})
	if res := x.do(call{method: "GET", path: branchesBase, session: owner, want: 200}); len(res.json()["data"].([]any)) != 2 {
		t.Errorf("branches: %s", res.body)
	}
	x.do(call{method: "POST", path: branchesBase, body: "{}", session: owner, header: hdr, want: 405})

	// invitations: create
	body := func(email string) map[string]any {
		return map[string]any{"email": email, "name": "Invitee", "branch_id": bkkBranch, "role_id": cashierRoleID}
	}
	x.do(call{method: "POST", path: invitationsBase, body: body("a@backroom.test"), want: 401})
	x.do(call{method: "POST", path: invitationsBase, body: body("a@backroom.test"), session: owner, header: bad, want: 403})
	created := x.do(call{method: "POST", path: invitationsBase, body: body("a@backroom.test"), session: owner, header: hdr, want: 201})
	id, _ := created.data()["id"].(string)
	if _, ok := created.data()["token"]; ok {
		t.Error("the created invitation carries a token")
	}
	x.do(call{method: "POST", path: invitationsBase, body: body("a@backroom.test"), session: owner, header: hdr, want: 422})
	x.do(call{method: "POST", path: invitationsBase, body: map[string]any{"zzz_unknown_field": 1}, session: owner, header: hdr, want: 400, invalid: true})
	x.do(call{method: "POST", path: invitationsBase, body: `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, session: owner, header: hdr, want: 413, invalid: true})
	x.do(call{method: "POST", path: invitationsBase, body: "{}", contentType: "text/plain", session: owner, header: hdr, want: 415, invalid: true})
	other := map[string]any{"email": "b@backroom.test", "name": "Invitee", "branch_id": noBranch, "role_id": cashierRoleID}
	x.do(call{method: "POST", path: invitationsBase, body: other, session: owner, header: hdr, want: 403})
	// invitations: list
	x.do(call{method: "GET", path: invitationsBase, want: 401})
	x.do(call{method: "GET", path: invitationsBase + "?filters=" + url.QueryEscape(`[{"field":"status","operator":"eq","value":"pending"}]`), session: owner, want: 200})
	x.do(call{method: "GET", path: invitationsBase + "?ids=" + id, session: owner, want: 200})
	x.do(call{method: "GET", path: invitationsBase + "?sort=status", session: owner, want: 422, invalid: true})
	x.do(call{method: "PUT", path: invitationsBase, body: "{}", session: owner, header: hdr, want: 405})
	// resend
	x.do(call{method: "POST", path: invitationsBase + "/" + id + "/resend", want: 401})
	x.do(call{method: "POST", path: invitationsBase + "/" + id + "/resend", session: owner, header: bad, want: 403})
	x.do(call{method: "POST", path: invitationsBase + "/" + id + "/resend", session: owner, header: hdr, want: 200})
	x.do(call{method: "POST", path: invitationsBase + "/" + noInvitation + "/resend", session: owner, header: hdr, want: 404})
	x.do(call{method: "GET", path: invitationsBase + "/" + id + "/resend", session: owner, want: 405})
	// A caller who holds less than the invitation's role grants.
	small, smallCSRF := inviter(t, pool, x)
	smallHdr := map[string]string{"X-CSRF-Token": smallCSRF}
	x.do(call{method: "POST", path: invitationsBase + "/" + id + "/resend", session: small, header: smallHdr, want: 422})
	x.do(call{method: "DELETE", path: invitationsBase + "/" + id, session: small, header: smallHdr, want: 422})
	// revoke
	x.do(call{method: "DELETE", path: invitationsBase + "/" + id, want: 401})
	x.do(call{method: "DELETE", path: invitationsBase + "/" + id, session: owner, header: bad, want: 403})
	x.do(call{method: "DELETE", path: invitationsBase + "/" + id, session: owner, header: hdr, want: 200})
	x.do(call{method: "DELETE", path: invitationsBase + "/" + id, session: owner, header: hdr, want: 409})
	x.do(call{method: "POST", path: invitationsBase + "/" + id + "/resend", session: owner, header: hdr, want: 409})
	x.do(call{method: "DELETE", path: invitationsBase + "/" + noInvitation, session: owner, header: hdr, want: 404})
	x.do(call{method: "GET", path: invitationsBase + "/" + id, session: owner, want: 405})
	// Past 20 an hour: 429 with Retry-After, for a create and for a resend.
	for i := 0; ; i++ {
		if i > 30 {
			t.Fatal("invitations were never throttled")
		}
		res := x.do(call{method: "POST", path: invitationsBase, body: body("t" + itoa(i) + "@backroom.test"), session: owner, header: hdr, want: 0}.orStatus(201, 429))
		if res.status == 429 {
			if res.header.Get("Retry-After") == "" {
				t.Error("429 without Retry-After")
			}
			break
		}
	}
	x.do(call{method: "POST", path: invitationsBase + "/" + id + "/resend", session: owner, header: hdr, want: 429})

	forbidWithoutPermissions(t, x, srv, pool, staffBase)
	forbidWithoutPermissions(t, x, srv, pool, branchesBase)
	forbidWithoutPermissions(t, x, srv, pool, invitationsBase)
	x.requireExercised([]string{staffBase + "/{id}", branchesBase, invitationsBase}, notExercisedStaff)
	// The list is the path `/api/v1/staff` itself, which the prefix of the
	// assignment routes shares: check its responses by name.
	for _, o := range operations(doc) {
		if o.Path != staffBase {
			continue
		}
		for status := range o.Op.Responses.Map() {
			if !x.seen[o.key()+" "+status] {
				t.Errorf("documented response never exercised: %s %s", o.key(), status)
			}
		}
	}
}

// The only Public routes are the documented ones, and no route other than
// accepting an invitation inserts into staff: every unsafe route is driven as
// the owner with a valid body and the staff count must not move.
func TestOnlyAcceptingAnInvitationCreatesStaff(t *testing.T) {
	doc := loadDoc(t)
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	srv := newServer(t, pool, captureMailer{sent: make(chan sentMail, 64)})
	x := newExerciser(t, doc, srv.URL)

	public := map[string]bool{
		"POST /api/v1/auth/login":              true,
		"POST /api/v1/auth/logout":             true,
		"POST /api/v1/auth/password/forgot":    true,
		"POST /api/v1/auth/password/reset":     true,
		"POST /api/v1/auth/invitations/lookup": true,
		"POST /api/v1/auth/invitations/accept": true,
		"GET /healthz":                         true,
		"GET /readyz":                          true,
		"HEAD /healthz":                        true,
		"HEAD /readyz":                         true,
	}
	for _, r := range srv.routes {
		if r.Access.Doc() == "public" && !public[r.Method+" "+r.Path] {
			t.Errorf("%s %s is public and not on the list of documented public routes", r.Method, r.Path)
		}
	}

	count := func() int {
		var n int
		if err := pool.QueryRow(context.Background(), `select count(*) from staff`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// A valid body per route, by the document's own operation.
	bodies := map[string]any{
		"POST /api/v1/suppliers":                          map[string]any{"name": "Acme"},
		"POST /api/v1/categories":                         map[string]any{"name": "Hats"},
		"POST /api/v1/roles":                              map[string]any{"name": "Test role", "permissions": []string{"stock:list"}},
		"POST /api/v1/invitations":                        map[string]any{"email": "once@backroom.test", "name": "Once", "branch_id": bkkBranch, "role_id": cashierRoleID},
		"PATCH /api/v1/staff/{id}":                        map[string]any{"version": 1, "name": "Renamed"},
		"PUT /api/v1/staff/{staffId}/branches/{branchId}": map[string]any{"role_id": cashierRoleID},
	}
	session, csrf := signIn(t, x, "owner@backroom.test")
	before := count()
	driven := 0
	for _, r := range srv.routes {
		if r.Method == http.MethodHead || !unsafeMethod(r.Method) || r.Access.Doc() == "public" {
			continue
		}
		path := r.Path
		path = strings.ReplaceAll(path, "{id}", uuid.NewString())
		path = strings.ReplaceAll(path, "{staffId}", managerStaffID)
		path = strings.ReplaceAll(path, "{branchId}", bkkBranch)
		header := map[string]string{"X-CSRF-Token": csrf}
		if r.Tenant {
			header["X-Branch-Id"] = bkkBranch
		}
		if r.Path == "/api/v1/staff/{id}" {
			path = staffBase + "/" + managerStaffID
		}
		// The status does not matter here, only that nothing made a staff row:
		// a route with no prepared body is sent an empty object.
		var body any = bodies[r.Method+" "+r.Path]
		if body == nil {
			body = map[string]any{}
		}
		x.do(call{method: r.Method, path: path, body: body, session: session, header: header, want: 0, invalid: true}.orStatus(200, 201, 204, 400, 404, 409, 415, 422, 429, 503))
		driven++
		if got := count(); got != before {
			t.Fatalf("%s %s changed the staff count from %d to %d", r.Method, r.Path, before, got)
		}
	}
	if driven < 20 {
		t.Errorf("only %d routes were driven", driven)
	}
}
