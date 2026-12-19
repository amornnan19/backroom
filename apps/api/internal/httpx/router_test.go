package httpx_test

import (
	"net/http"
	"testing"

	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

func mustPanic(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s did not panic", name)
		}
	}()
	fn()
}

func TestARouteMustDeclareHowItIsProtected(t *testing.T) {
	h := http.NotFoundHandler()
	r := httpx.NewRouter(http.NewServeMux())
	mustPanic(t, "the zero Access", func() { r.Handle("GET", "/a", httpx.Access{}, h) })
	mustPanic(t, "Require on a Router without a Guard", func() { r.Handle("GET", "/b", httpx.Require("x:list"), h) })
	mustPanic(t, "InPathBranch on a Router without a Guard", func() { r.Handle("GET", "/c", httpx.InPathBranch("x:edit"), h) })
	mustPanic(t, "Public without a reason", func() { httpx.Public(" ") })
	mustPanic(t, "AnyStaff without a reason", func() { httpx.AnyStaff("") })
	mustPanic(t, "Require without a permission", func() { httpx.Require() })
	mustPanic(t, "HandleTenant with Public", func() { r.HandleTenant("GET", "/d", httpx.Public("why"), h) })
	r.Handle("GET", "/ok", httpx.Public("a probe"), h)
}

func TestAccessDocIsTheXPermissionValue(t *testing.T) {
	if got := httpx.Require("a:b").Doc(); got != "a:b" {
		t.Errorf("one permission = %v", got)
	}
	if got, ok := httpx.Require("a:b", "c:d").Doc().([]string); !ok || len(got) != 2 {
		t.Errorf("two permissions = %v", got)
	}
	if httpx.Public("x").Doc() != "public" || httpx.AnyStaff("x").Doc() != "any-staff" || httpx.InPathBranch("s:e").Doc() != "s:e" {
		t.Error("wrong Doc for public, any-staff or in-path")
	}
}
