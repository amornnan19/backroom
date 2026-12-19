// Package access is the permission check of the routes: the httpx.Guard that
// the router builds its middleware with. A check reads the permissions on
// every request and caches nothing, so a changed role or assignment takes
// effect on the next request.
package access

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/tenant"
)

// Held is the global permissions of the caller of a request that passed
// Guard.Global: the union over every assignment to an active branch, read once
// by the guard. The zero Held grants nothing.
type Held struct{ perms []string }

// Has reports whether the caller holds permission.
func (h Held) Has(permission string) bool { return slices.Contains(h.perms, permission) }

type heldKey struct{}

// FromContext returns the permissions Guard.Global stored. ok is false on a
// route that was not guarded by Global.
func FromContext(ctx context.Context) (Held, bool) {
	h, ok := ctx.Value(heldKey{}).(Held)
	return h, ok
}

// WithHeld returns ctx carrying perms as the caller's global permissions. The
// guard uses it; tests use it to call a handler without one.
func WithHeld(ctx context.Context, perms []string) context.Context {
	return context.WithValue(ctx, heldKey{}, Held{perms: slices.Clone(perms)})
}

// Guard implements httpx.Guard.
type Guard struct {
	pool    *pgxpool.Pool
	log     *slog.Logger
	authn   *auth.Handler
	tenants *tenant.Handler
}

var _ httpx.Guard = (*Guard)(nil)

// New returns a Guard. Every argument must not be nil.
func New(pool *pgxpool.Pool, log *slog.Logger, authn *auth.Handler, tenants *tenant.Handler) *Guard {
	return &Guard{pool: pool, log: log, authn: authn, tenants: tenants}
}

// Global answers 403 `forbidden` unless any assignment of the staff member to
// an active branch grants one of perms. The X-Branch-Id header is ignored:
// global data is the same in every branch. The permissions it read are stored
// in the context (FromContext), so a handler can apply a field-level rule
// without a second query.
func (g *Guard) Global(perms []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return g.authn.Authenticated(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			who, ok := auth.FromContext(r.Context())
			if !ok {
				httpx.WriteError(w, r, g.log, httpx.Internal(errors.New("access: Global ran outside Authenticated")))
				return
			}
			held, err := dbgen.New(g.pool).GlobalPermissions(r.Context(), who.StaffID)
			if err != nil {
				httpx.WriteError(w, r, g.log, err)
				return
			}
			if !slices.ContainsFunc(perms, func(p string) bool { return slices.Contains(held, p) }) {
				httpx.WriteError(w, r, g.log, httpx.Forbidden())
				return
			}
			next.ServeHTTP(w, r.WithContext(WithHeld(r.Context(), held)))
		}))
	}
}

// Tenant is session, CSRF, the branch check, then the permission of the role
// in that branch.
func (g *Guard) Tenant(perms []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return g.authn.Authenticated(g.tenants.Scoped(tenant.Require(g.log, perms)(next)))
	}
}

// InPathBranch answers 403 `forbidden` unless the staff member holds perm in
// the branch of the {branchId} path segment. A branch that is malformed,
// unknown, inactive or not assigned gets the same answer.
func (g *Guard) InPathBranch(perm string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return g.authn.Authenticated(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			who, ok := auth.FromContext(r.Context())
			if !ok {
				httpx.WriteError(w, r, g.log, httpx.Internal(errors.New("access: InPathBranch ran outside Authenticated")))
				return
			}
			raw := r.PathValue("branchId")
			branch, err := uuid.Parse(raw)
			if err != nil || len(raw) != 36 {
				httpx.WriteError(w, r, g.log, httpx.Forbidden())
				return
			}
			got, err := dbgen.New(g.pool).GetBranchAccess(r.Context(), dbgen.GetBranchAccessParams{StaffID: who.StaffID, BranchID: branch})
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && !slices.Contains(got.Permissions, perm)) {
				httpx.WriteError(w, r, g.log, httpx.Forbidden())
				return
			}
			if err != nil {
				httpx.WriteError(w, r, g.log, err)
				return
			}
			next.ServeHTTP(w, r)
		}))
	}
}
