// Package tenant is branch tenancy: the middleware that checks the
// X-Branch-Id header of a request against the staff member's assignments, and
// the Scope it hands to handlers.
//
// A tenant-scoped query is built from a Scope (see listquery's SelectScoped
// and the (id, branch_id) lookups in queries/), so a handler cannot run one
// without a branch that was checked for this request.
package tenant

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
)

// Tables are the tenant-scoped tables: every statement on one of them must be
// limited to a branch (see TestQueriesAreScoped).
var Tables = []string{
	"stock_levels", "stock_movements", "purchase_orders", "purchase_order_items",
	"orders", "order_items", "document_counters",
}

// Resources are the URL resources that are branch-scoped: the first path
// segment after /api/v1/ of every route that must be registered with
// HandleTenant. The isolation suite in internal/contract fails for a route
// under one of them that is not tenant-registered, and for a tenant route
// whose resource is not listed, so a branch resource cannot be served as a
// global one. Add a name here with the first route of a new branch resource.
var Resources = []string{
	"stock-levels", "stock-movements", "stock-adjustments", "purchase-orders", "orders",
}

// Scope is the branch a request was checked for, with the staff member and
// the role they hold in it. Only Handler.Scoped builds a non-zero Scope. The
// zero Scope fails closed: its BranchID is uuid.Nil, which matches no row.
type Scope struct {
	branchID, staffID, roleID uuid.UUID
	permissions               []string
}

// BranchID is the branch the request acts in; uuid.Nil for the zero Scope.
func (s Scope) BranchID() uuid.UUID { return s.branchID }

// StaffID is the staff member the request was made by; uuid.Nil for the zero
// Scope.
func (s Scope) StaffID() uuid.UUID { return s.staffID }

// RoleID is the role the staff member holds in the branch.
func (s Scope) RoleID() uuid.UUID { return s.roleID }

// Has reports whether the role the staff member holds in the branch grants
// permission. The zero Scope grants nothing.
func (s Scope) Has(permission string) bool { return slices.Contains(s.permissions, permission) }

// Valid reports whether the Scope came from the middleware.
func (s Scope) Valid() bool { return s.branchID != uuid.Nil }

type scopeKey struct{}

// FromContext returns the Scope stored by Scoped.
func FromContext(ctx context.Context) (Scope, bool) {
	s, ok := ctx.Value(scopeKey{}).(Scope)
	return s, ok
}

// Handler provides the branch middleware.
type Handler struct {
	pool *pgxpool.Pool
	log  *slog.Logger
}

// New returns a Handler. pool and log must not be nil.
func New(pool *pgxpool.Pool, log *slog.Logger) *Handler {
	return &Handler{pool: pool, log: log}
}

const header = "X-Branch-Id"

var (
	errMissing  = httpx.BadRequest("X-Branch-Id header is required")
	errMalform  = httpx.BadRequest("X-Branch-Id header is not valid")
	errNoAccess = httpx.New(http.StatusForbidden, "no access to this branch")
)

// branchHeader reads the one X-Branch-Id header, a uuid in its 36-character
// form. It touches no database.
func branchHeader(r *http.Request) (uuid.UUID, error) {
	vals := r.Header.Values(header)
	switch {
	case len(vals) == 0 || (len(vals) == 1 && vals[0] == ""):
		return uuid.Nil, errMissing
	case len(vals) > 1 || len(vals[0]) != 36:
		return uuid.Nil, errMalform
	}
	id, err := uuid.Parse(vals[0])
	if err != nil {
		return uuid.Nil, errMalform
	}
	return id, nil
}

// Scoped checks the branch of every request against the staff member's
// assignments, with one query and no cache, and stores the Scope, with the
// permissions of the role, in the context. A branch that does not exist, is inactive or is not assigned all
// get the same 403, so a client cannot tell which branches exist. It must run
// inside auth.Handler.Authenticated (Chain does that); without an identity it
// answers 500 and never passes the request through.
func (h *Handler) Scoped(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		who, ok := auth.FromContext(ctx)
		if !ok {
			httpx.WriteError(w, r, h.log, httpx.Internal(errors.New("tenant: Scoped ran outside Authenticated")))
			return
		}
		branch, err := branchHeader(r)
		if err != nil {
			httpx.WriteError(w, r, h.log, err)
			return
		}
		access, err := dbgen.New(h.pool).GetBranchAccess(ctx, dbgen.GetBranchAccessParams{StaffID: who.StaffID, BranchID: branch})
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, r, h.log, errNoAccess)
			return
		}
		if err != nil {
			httpx.WriteError(w, r, h.log, err)
			return
		}
		httpx.Annotate(ctx, "branch_id", branch)
		ctx = context.WithValue(ctx, scopeKey{}, Scope{branchID: branch, staffID: who.StaffID, roleID: access.RoleID, permissions: access.Permissions})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// Require refuses a request whose Scope does not grant any one of perms: 403
// `forbidden`, the same for every permission. It runs inside Scoped; without a
// Scope it refuses too.
func Require(log *slog.Logger, perms []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			scope, _ := FromContext(r.Context())
			if !slices.ContainsFunc(perms, scope.Has) {
				httpx.WriteError(w, r, log, httpx.Forbidden())
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
