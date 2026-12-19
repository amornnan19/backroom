package httpx

import (
	"net/http"
	"slices"
	"strings"
	"sync"
)

// Route is one method and path the server answers. Tenant is true for a route
// registered with HandleTenant: it answers only for a branch the signed-in
// staff member belongs to.
type Route struct {
	Method, Path string
	Tenant       bool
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
	tenant func(http.Handler) http.Handler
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
	return &Router{mux: r.mux, state: r.state, header: h, tenant: r.tenant}
}

// WithTenant returns a Router that shares this one's mux and state and
// registers HandleTenant routes behind wrap, which must authenticate the
// request and check its branch (tenant.Handler.Chain builds it). It is set
// once, where the Router is wired, so no route can be registered as tenant
// scoped without the branch check.
func (r *Router) WithTenant(wrap func(http.Handler) http.Handler) *Router {
	return &Router{mux: r.mux, state: r.state, header: r.header, tenant: wrap}
}

// Handle serves method and path with h. Any other method on the path is
// answered with 405 and an Allow header. Registering the same method and path
// twice panics, as the mux does.
func (r *Router) Handle(method, path string, h http.Handler) {
	r.register(method, path, h, false)
}

// HandleTenant is Handle for a tenant-scoped route: h runs behind the wrapper
// given to WithTenant, and the route is recorded with Tenant set. It panics on
// a Router without one.
func (r *Router) HandleTenant(method, path string, h http.Handler) {
	if r.tenant == nil {
		panic("httpx: HandleTenant on a Router without WithTenant")
	}
	r.register(method, path, r.tenant(h), true)
}

func (r *Router) register(method, path string, h http.Handler, tenant bool) {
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
	s.routes = append(s.routes, Route{Method: method, Path: path, Tenant: tenant})
}

// Routes returns every method and path registered so far, in registration
// order.
func (r *Router) Routes() []Route {
	r.state.mu.Lock()
	defer r.state.mu.Unlock()
	return slices.Clone(r.state.routes)
}
