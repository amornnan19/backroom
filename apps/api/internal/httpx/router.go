package httpx

import (
	"net/http"
	"slices"
	"strings"
	"sync"
)

// Route is one method and path the server answers. Tenant is true for a route
// registered with HandleTenant: it answers only for a branch the signed-in
// staff member belongs to. Access is what the route declared it needs.
type Route struct {
	Method, Path string
	Tenant       bool
	Access       Access
}

type accessKind int

const (
	accessNone accessKind = iota // the zero Access: a route must not be registered with it
	accessPermission
	accessPublic
	accessAnyStaff
	accessInPathBranch
)

// Access is what a route declares about who may call it. Every registration
// names one, so a route cannot be added without saying how it is protected.
type Access struct {
	kind  accessKind
	perms []string // any one of these (accessPermission), or the one (accessInPathBranch)
	why   string   // Public and AnyStaff say why no permission is needed
}

// Require is a route that needs any one of perms. On a Handle route the
// permission is held when any of the staff member's assignments to an active
// branch grants it (global data); on a HandleTenant route it is the role in
// the branch of the X-Branch-Id header.
func Require(perms ...string) Access {
	if len(perms) == 0 {
		panic("httpx: Require without a permission")
	}
	return Access{kind: accessPermission, perms: slices.Clone(perms)}
}

// Public is a route that needs no session; why says why.
func Public(why string) Access { return mustSay(Access{kind: accessPublic, why: why}) }

// AnyStaff is a route every signed-in staff member may use; why says why. The
// handler itself is responsible for loading the session.
func AnyStaff(why string) Access { return mustSay(Access{kind: accessAnyStaff, why: why}) }

// InPathBranch is a route that needs perm in the branch named by the
// {branchId} segment of its path, not in the X-Branch-Id header.
func InPathBranch(perm string) Access {
	return Access{kind: accessInPathBranch, perms: []string{perm}}
}

func mustSay(a Access) Access {
	if strings.TrimSpace(a.why) == "" {
		panic("httpx: Public and AnyStaff must say why")
	}
	return a
}

// Permissions returns the permissions of a Require or InPathBranch access.
func (a Access) Permissions() []string { return slices.Clone(a.perms) }

// RequiresPermission reports whether the access is Require or InPathBranch:
// the routes the permission middleware guards.
func (a Access) RequiresPermission() bool {
	return a.kind == accessPermission || a.kind == accessInPathBranch
}

// Doc is the value of the `x-permission` extension in openapi.yaml: a string
// for one permission, a list for "any of", `public` or `any-staff`.
func (a Access) Doc() any {
	switch a.kind {
	case accessPublic:
		return "public"
	case accessAnyStaff:
		return "any-staff"
	}
	if len(a.perms) == 1 {
		return a.perms[0]
	}
	return slices.Clone(a.perms)
}

// Guard builds the middleware of the routes that need a permission. Each
// wrapper runs the session and CSRF checks first, then (Tenant) the branch
// check, then the permission check, and only then the handler. It is set once,
// where the Router is wired, so the check is not in any handler.
type Guard interface {
	// Global guards a route on global data: any of perms, in any active
	// assignment of the staff member.
	Global(perms []string) func(http.Handler) http.Handler
	// Tenant guards a route of the branch in the X-Branch-Id header.
	Tenant(perms []string) func(http.Handler) http.Handler
	// InPathBranch guards a route by perm in the {branchId} of its path.
	InPathBranch(perm string) func(http.Handler) http.Handler
}

// Router registers handlers on a mux and records what it registered, so the
// code can state which routes it serves (the contract test compares that with
// openapi.yaml).
//
// The method is dispatched here, not in the mux pattern: the catch-all "/"
// route would turn a wrong method into a 404 instead of the JSON 405. A path
// is registered on the mux once, with every method added to it later.
type Router struct {
	mux    *http.ServeMux
	state  *routerState
	header http.Header // set on every response of the paths this Router created
	guard  Guard
}

type routerState struct {
	mu     sync.Mutex
	paths  map[string]map[string]http.Handler
	routes []Route
}

// NewRouter returns a Router that registers on mux.
func NewRouter(mux *http.ServeMux) *Router {
	return &Router{mux: mux, state: &routerState{paths: map[string]map[string]http.Handler{}}}
}

// Mux returns the mux the router registers on.
func (r *Router) Mux() *http.ServeMux { return r.mux }

// WithHeader returns a Router that shares this one's mux and records and sets
// key: value on every response (a 405 included) for the paths it registers.
func (r *Router) WithHeader(key, value string) *Router {
	h := r.header.Clone()
	if h == nil {
		h = http.Header{}
	}
	h.Set(key, value)
	return &Router{mux: r.mux, state: r.state, header: h, guard: r.guard}
}

// WithGuard returns a Router that shares this one's mux and state and builds
// the permission middleware of its routes with g.
func (r *Router) WithGuard(g Guard) *Router {
	return &Router{mux: r.mux, state: r.state, header: r.header, guard: g}
}

// Handle serves method and path with h, protected as access says. Any other
// method on the path is answered with 405 and an Allow header. Registering the
// same method and path twice panics, as the mux does, and so does a Require or
// InPathBranch route on a Router without a Guard, or a route with no Access.
func (r *Router) Handle(method, path string, access Access, h http.Handler) {
	switch access.kind {
	case accessPermission:
		h = r.mustGuard().Global(access.perms)(h)
	case accessInPathBranch:
		h = r.mustGuard().InPathBranch(access.perms[0])(h)
	case accessPublic, accessAnyStaff:
	default:
		panic("httpx: route registered without an access declaration: " + method + " " + path)
	}
	r.register(method, path, h, false, access)
}

// HandleTenant is Handle for a tenant-scoped route: h runs behind the branch
// check of the Guard, and the route is recorded with Tenant set. It needs
// Require, and panics on a Router without a Guard.
func (r *Router) HandleTenant(method, path string, access Access, h http.Handler) {
	if access.kind != accessPermission {
		panic("httpx: HandleTenant needs Require: " + method + " " + path)
	}
	r.register(method, path, r.mustGuard().Tenant(access.perms)(h), true, access)
}

func (r *Router) mustGuard() Guard {
	if r.guard == nil {
		panic("httpx: a route that needs a permission on a Router without WithGuard")
	}
	return r.guard
}

func (r *Router) register(method, path string, h http.Handler, tenant bool, access Access) {
	s := r.state
	s.mu.Lock()
	defer s.mu.Unlock()
	methods, ok := s.paths[path]
	if !ok {
		methods = map[string]http.Handler{}
		s.paths[path] = methods
		header := r.header
		r.mux.Handle(path, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			for k, v := range header {
				w.Header()[k] = v
			}
			next, ok := methods[req.Method]
			if !ok {
				allow := make([]string, 0, len(methods))
				for m := range methods {
					allow = append(allow, m)
				}
				slices.Sort(allow)
				w.Header().Set("Allow", strings.Join(allow, ", "))
				Write(w, MethodNotAllowed())
				return
			}
			next.ServeHTTP(w, req)
		}))
	}
	if _, dup := methods[method]; dup {
		panic("httpx: route registered twice: " + method + " " + path)
	}
	methods[method] = h
	s.routes = append(s.routes, Route{Method: method, Path: path, Tenant: tenant, Access: access})
}

// Routes returns every method and path registered so far, in registration
// order.
func (r *Router) Routes() []Route {
	r.state.mu.Lock()
	defer r.state.mu.Unlock()
	return slices.Clone(r.state.routes)
}
