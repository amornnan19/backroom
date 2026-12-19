package auth_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestPermissions(t *testing.T) {
	e := newEnv(t)
	owner := e.signIn(ownerEmail)
	get := func(s *session, branch string) resp {
		return s.do("GET", "/api/v1/auth/permissions", nil, header("X-Branch-Id", branch))
	}

	r := get(owner, bkkBranch)
	if r.status != 200 {
		t.Fatalf("owner in BKK: %d %s", r.status, r.body)
	}
	d := r.data()
	if d["branch_id"] != bkkBranch || d["role"] != "owner" {
		t.Errorf("data = %v", d)
	}
	var got []string
	for _, p := range d["permissions"].([]any) {
		got = append(got, p.(string))
	}
	var want []string
	if err := e.pool.QueryRow(t.Context(), `select permissions from roles where name = 'owner'`).Scan(&want); err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	if len(got) == 0 || !slices.Equal(got, want) {
		t.Errorf("permissions = %v, want the owner's sorted list %v", got, want)
	}
	if !slices.IsSorted(got) {
		t.Error("permissions are not sorted")
	}

	// The same member has a different role elsewhere only if assigned so; the
	// cashier has the cashier role in BKK and no access to CNX.
	cashier := e.signIn(cashierEmail)
	if r := get(cashier, bkkBranch); r.status != 200 || r.data()["role"] != "cashier" {
		t.Errorf("cashier in BKK: %d %s", r.status, r.body)
	}
	if r := get(cashier, cnxBranch); r.status != 403 {
		t.Errorf("cashier in an unassigned branch: %d %s", r.status, r.body)
	}
	if r := get(cashier, uuid.NewString()); r.status != 403 {
		t.Errorf("unknown branch: %d", r.status)
	}

	// An inactive branch is refused even for a member who is assigned to it.
	e.exec(`update branches set is_active = false where code = 'CNX'`)
	if r := get(owner, cnxBranch); r.status != 403 {
		t.Errorf("inactive branch: %d %s", r.status, r.body)
	}
	if r := get(owner, bkkBranch); r.status != 200 {
		t.Errorf("active branch after another was closed: %d", r.status)
	}

	for name, value := range map[string]string{"malformed": "not-a-uuid", "braces": "{" + bkkBranch + "}", "no dashes": strings.ReplaceAll(bkkBranch, "-", "")} {
		r := get(owner, value)
		if r.status != 422 || len(r.fieldErrors("X-Branch-Id")) == 0 {
			t.Errorf("%s header: %d %s", name, r.status, r.body)
		}
	}
	r = owner.do("GET", "/api/v1/auth/permissions", nil)
	if r.status != 422 || len(r.fieldErrors("X-Branch-Id")) == 0 {
		t.Errorf("missing header: %d %s", r.status, r.body)
	}
	// A header sent twice is refused whichever value comes first, even when
	// both are branches the caller may use.
	for name, values := range map[string][2]string{"owned then owned": {bkkBranch, cnxBranch}, "owned then other": {cnxBranch, bkkBranch}, "same twice": {bkkBranch, bkkBranch}} {
		r := owner.do("GET", "/api/v1/auth/permissions", nil, func(req *http.Request) {
			req.Header.Add("X-Branch-Id", values[0])
			req.Header.Add("X-Branch-Id", values[1])
		})
		if r.status != 422 || len(r.fieldErrors("X-Branch-Id")) == 0 {
			t.Errorf("repeated header (%s): %d %s", name, r.status, r.body)
		}
	}
	if r := e.do("GET", "/api/v1/auth/permissions", nil, header("X-Branch-Id", bkkBranch)); r.status != 401 {
		t.Errorf("without a session: %d", r.status)
	}
}

func TestMeListsOnlyActiveBranches(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)
	e.exec(`update branches set is_active = false where code = 'BKK'`)
	r := e.do("GET", "/api/v1/auth/me", nil, withCookie(s.token))
	branches, _ := r.data()["branches"].([]any)
	if len(branches) != 1 || branches[0].(map[string]any)["code"] != "CNX" {
		t.Errorf("branches = %v", r.data()["branches"])
	}
	// A member with no branch gets an empty list, not null.
	e.exec(`delete from staff_branches where staff_id = $1`, e.staffID(ownerEmail))
	r = e.do("GET", "/api/v1/auth/me", nil, withCookie(s.token))
	if string(r.body) == "" || !strings.Contains(string(r.body), `"branches":[]`) {
		t.Errorf("body = %s", r.body)
	}
}

func TestUpdateProfile(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)
	var version int
	e.pool.QueryRow(t.Context(), `select version from staff where email = $1`, ownerEmail).Scan(&version)

	r := s.do("PATCH", "/api/v1/auth/me", map[string]string{"name": "  Olivia Owner Jr.  ", "locale": "en"})
	if r.status != 200 || r.data()["name"] != "Olivia Owner Jr." || r.data()["locale"] != "en" {
		t.Fatalf("patch: %d %s", r.status, r.body)
	}
	if _, has := r.data()["csrf_token"]; has {
		t.Error("PATCH returned the csrf token")
	}
	var v2 int
	e.pool.QueryRow(t.Context(), `select version from staff where email = $1`, ownerEmail).Scan(&v2)
	if v2 != version+1 {
		t.Errorf("version %d -> %d", version, v2)
	}
	// Each field alone.
	if r := s.do("PATCH", "/api/v1/auth/me", map[string]string{"locale": "th"}); r.status != 200 || r.data()["name"] != "Olivia Owner Jr." || r.data()["locale"] != "th" {
		t.Errorf("locale only: %d %s", r.status, r.body)
	}
	if r := s.do("PATCH", "/api/v1/auth/me", map[string]string{"name": "Olivia"}); r.status != 200 || r.data()["locale"] != "th" {
		t.Errorf("name only: %d %s", r.status, r.body)
	}
	// Only the caller's own row changes.
	if n := e.count(`select count(*) from staff where name = 'Olivia'`); n != 1 {
		t.Errorf("%d staff rows named Olivia", n)
	}

	for name, c := range map[string]struct {
		body  any
		field string
	}{
		"empty name":     {map[string]string{"name": ""}, "name"},
		"blank name":     {map[string]string{"name": "   "}, "name"},
		"101 runes":      {map[string]string{"name": strings.Repeat("ก", 101)}, "name"},
		"control chars":  {map[string]string{"name": "Bad\nName"}, "name"},
		"unknown locale": {map[string]string{"locale": "fr"}, "locale"},
		"empty locale":   {map[string]string{"locale": ""}, "locale"},
		"locale in caps": {map[string]string{"locale": "TH"}, "locale"},
	} {
		r := s.do("PATCH", "/api/v1/auth/me", c.body)
		if r.status != 422 || len(r.fieldErrors(c.field)) == 0 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if r := s.do("PATCH", "/api/v1/auth/me", map[string]string{"name": strings.Repeat("ก", 100)}); r.status != 200 {
		t.Errorf("100 runes: %d", r.status)
	}
	for name, body := range map[string]string{
		"avatar":        `{"avatar":"x.png"}`,
		"email":         `{"email":"a@b.test"}`,
		"password_hash": `{"password_hash":"x"}`,
		"null body":     `null`,
		"wrong type":    `{"name":5}`,
	} {
		if r := s.do("PATCH", "/api/v1/auth/me", body); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if n := e.count(`select count(*) from staff where email = $1`, ownerEmail); n != 1 {
		t.Error("the email changed")
	}
}
