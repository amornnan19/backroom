// Package perm is the catalogue of permissions: every `resource:action` a role
// can hold. A role may contain only these strings, and a route names the ones
// it needs from here.
package perm

import "slices"

// Standard actions, in the order a matrix lists them.
const (
	List   = "list"
	Show   = "show"
	Create = "create"
	Edit   = "edit"
	Delete = "delete"
)

// Resource is one row of the catalogue.
type Resource struct {
	Name    string
	Actions []string
}

var crud = []string{List, Show, Create, Edit, Delete}

// catalogue lists the resources in display order. It names resources the API
// does not serve yet (orders, purchase orders, ...) so that roles made now
// stay valid when they arrive.
var catalogue = []Resource{
	{"dashboard", []string{Show}},
	{"products", []string{List, Show, Create, Edit, Delete, "view_cost"}},
	{"categories", crud},
	{"suppliers", crud},
	{"uploads", []string{Create}},
	{"stock", []string{List, Show, "adjust"}},
	{"purchase-orders", []string{List, Show, Create, Edit}},
	{"orders", []string{List, Show, Create, Edit, "refund"}},
	{"customers", []string{List, Show}},
	{"audit-logs", []string{List}},
	{"branches", crud},
	{"staff", crud},
	{"roles", crud},
}

// Permissions the lockout rule is about: a member who holds both can still
// change roles and staff.
const (
	RolesEdit = "roles:edit"
	StaffEdit = "staff:edit"
)

// Permissions the invitation routes name.
const (
	StaffList   = "staff:list"
	StaffCreate = "staff:create"
)

// Catalogue returns the resources in display order. The result is a copy.
func Catalogue() []Resource {
	out := make([]Resource, len(catalogue))
	for i, r := range catalogue {
		out[i] = Resource{Name: r.Name, Actions: slices.Clone(r.Actions)}
	}
	return out
}

// All returns every permission, in catalogue order.
func All() []string {
	var out []string
	for _, r := range catalogue {
		for _, a := range r.Actions {
			out = append(out, r.Name+":"+a)
		}
	}
	return out
}

var known = func() map[string]bool {
	m := map[string]bool{}
	for _, p := range All() {
		m[p] = true
	}
	return m
}()

// Valid reports whether p is in the catalogue.
func Valid(p string) bool { return known[p] }
