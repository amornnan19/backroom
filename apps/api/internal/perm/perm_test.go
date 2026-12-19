package perm_test

import (
	"regexp"
	"slices"
	"testing"

	"github.com/amornnan19/backroom/apps/api/internal/perm"
)

func TestCatalogueIsWellFormed(t *testing.T) {
	shape := regexp.MustCompile(`^[a-z][a-z-]*:[a-z_]+$`)
	all := perm.All()
	seen := map[string]bool{}
	for _, p := range all {
		if !shape.MatchString(p) {
			t.Errorf("%q does not match %s", p, shape)
		}
		if seen[p] {
			t.Errorf("%q is listed twice", p)
		}
		seen[p] = true
		if !perm.Valid(p) {
			t.Errorf("%q is in the catalogue but not valid", p)
		}
	}
	for _, p := range []string{"", "products", "products:fly", "Products:list", perm.RolesEdit + " "} {
		if perm.Valid(p) {
			t.Errorf("%q is valid", p)
		}
	}
	for _, p := range []string{perm.RolesEdit, perm.StaffEdit, "products:view_cost", "stock:adjust", "orders:refund"} {
		if !slices.Contains(all, p) {
			t.Errorf("%q is missing", p)
		}
	}
}

func TestCatalogueReturnsACopy(t *testing.T) {
	c := perm.Catalogue()
	c[0].Actions[0] = "changed"
	if perm.Catalogue()[0].Actions[0] == "changed" {
		t.Error("the catalogue can be changed through its copy")
	}
}
