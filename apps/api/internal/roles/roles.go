// Package roles serves /api/v1/roles, the permission catalogue and the
// assignment of a role to a staff member in a branch.
//
// Roles are global. Three rules hold for every write here:
//
//   - No escalation: a request cannot give a role (or a staff member, through
//     a role) a permission the caller does not hold. Removing one is always
//     allowed.
//   - Nobody locked out: a write that would leave no active staff member with
//     both roles:edit and staff:edit is refused.
//   - One lock: every such write takes the same advisory lock first, so the
//     lockout check sees the writes of every earlier one.
package roles

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/listquery"
	"github.com/amornnan19/backroom/apps/api/internal/perm"
)

const (
	basePath      = "/api/v1/roles"
	cataloguePath = "/api/v1/permissions"
	staffPath     = "/api/v1/staff/{staffId}/branches/{branchId}"

	maxNameChars = 60
)

// lockKey is the key of the advisory lock (pg_advisory_xact_lock) that every
// write to a role or an assignment takes first. Advisory keys are shared by
// the whole database, so no other code may use this one. It is the ASCII of
// "rolelock".
const lockKey int64 = 0x726f6c656c6f636b

const (
	// MsgTargetHolds is the refusal of a change to somebody who holds a
	// permission the caller does not hold (see Holds).
	MsgTargetHolds = "holds a permission you do not hold"

	msgUnknown        = "contains an unknown permission"
	msgNotHeld        = "contains a permission you do not hold"
	msgLockout        = "would leave nobody able to manage roles and staff"
	msgRoleNotHeld    = "grants a permission you do not hold"
	msgOwnRole        = "you cannot change your own role"
	msgInUse          = "role is assigned to staff"
	msgOpenInvitation = "role has an open invitation"
)

var roleConstraints = httpx.ConstraintFields{
	"roles_name_key":       {Field: "name", Message: "already exists"},
	"roles_name_lower_key": {Field: "name", Message: "already exists"},
}

// resource is the allowlist of the list endpoint.
var resource = listquery.Resource{
	Fields: map[string]listquery.Field{
		"name":       {Column: "r.name", Type: listquery.Text, Sortable: true},
		"updated_at": {Column: "r.updated_at", Type: listquery.Time, Sortable: true},
	},
	DefaultSort: []listquery.Sort{{Field: "name"}},
	IDColumn:    "r.id",
	AllowPage:   true,
}

// The columns of dbgen.GetRoleRow, in its field order, for scanning a list row.
const listColumns = "r.id, r.created_at, r.updated_at, r.version, r.name, r.permissions, " +
	"(select count(distinct sb.staff_id) from staff_branches sb where sb.role_id = r.id)::integer"

// Handler serves the roles routes.
type Handler struct {
	pool *pgxpool.Pool
	log  *slog.Logger
}

// New returns a Handler. pool and log must not be nil.
func New(pool *pgxpool.Pool, log *slog.Logger) *Handler {
	return &Handler{pool: pool, log: log}
}

// Register adds the routes to r, which must come from httpx.Router.WithGuard.
func (h *Handler) Register(r *httpx.Router) {
	route := func(method, path string, access httpx.Access, fn httpx.HandlerFunc) {
		r.Handle(method, path, access, httpx.Handle(h.log, fn))
	}
	route(http.MethodGet, cataloguePath, httpx.Require("roles:list"), h.catalogue)
	route(http.MethodGet, basePath, httpx.Require("roles:list"), h.list)
	route(http.MethodPost, basePath, httpx.Require("roles:create"), h.create)
	route(http.MethodGet, basePath+"/{id}", httpx.Require("roles:show"), h.get)
	route(http.MethodPatch, basePath+"/{id}", httpx.Require("roles:edit"), h.update)
	route(http.MethodDelete, basePath+"/{id}", httpx.Require("roles:delete"), h.delete)
	route(http.MethodPut, staffPath, httpx.InPathBranch(perm.StaffEdit), h.assign)
	route(http.MethodDelete, staffPath, httpx.InPathBranch(perm.StaffEdit), h.unassign)
}

// role is the representation in the `data` of every response.
type role struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Permissions []string  `json:"permissions"`
	StaffCount  int32     `json:"staff_count"`
	Version     int32     `json:"version"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func represent(r dbgen.GetRoleRow) role {
	perms := r.Permissions
	if perms == nil {
		perms = []string{}
	}
	return role{
		ID: r.ID, Name: r.Name, Permissions: perms, StaffCount: r.StaffCount,
		Version: r.Version, CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
}

// pathID parses a uuid path segment. It is a 404, not a 422: a malformed id
// names a record that cannot exist.
func pathID(r *http.Request, name string) (uuid.UUID, error) {
	raw := r.PathValue(name)
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 {
		return uuid.Nil, httpx.NotFound()
	}
	return id, nil
}

func newID() (uuid.UUID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, httpx.Internal(err)
	}
	return id, nil
}

// catalogue answers `GET /permissions`.
func (h *Handler) catalogue(w http.ResponseWriter, r *http.Request) error {
	type resourceJSON struct {
		Resource string   `json:"resource"`
		Actions  []string `json:"actions"`
	}
	all := perm.Catalogue()
	out := make([]resourceJSON, len(all))
	for i, res := range all {
		out[i] = resourceJSON{Resource: res.Name, Actions: res.Actions}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": out})
	return nil
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) error {
	q, err := listquery.Parse(r.URL.Query(), resource)
	if err != nil {
		return err
	}
	ctx := r.Context()
	sql, args, err := q.Select(listColumns, "roles r", listquery.Cond{})
	if err != nil {
		return err
	}
	rows, err := h.pool.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dbgen.GetRoleRow])
	if err != nil {
		return err
	}
	data := make([]role, len(found))
	for i, f := range found {
		data[i] = represent(f)
	}
	if q.Mode == listquery.ModeMany {
		httpx.WriteMany(w, data)
		return nil
	}
	countSQL, countArgs, err := q.Count("roles r", listquery.Cond{})
	if err != nil {
		return err
	}
	var total int
	if err := h.pool.QueryRow(ctx, countSQL, countArgs...).Scan(&total); err != nil {
		return err
	}
	httpx.WriteList(w, data, total)
	return nil
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	row, err := dbgen.New(h.pool).GetRole(r.Context(), id)
	if err != nil {
		return err // pgx.ErrNoRows is the 404
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": represent(row)})
	return nil
}

// checkName returns the trimmed name and records what is wrong with it.
func checkName(v *httpx.Validator, raw string) string {
	name := strings.TrimSpace(raw)
	v.Required("name", name)
	v.Check(utf8.RuneCountInString(name) <= maxNameChars, "name", "must be at most 60 characters")
	v.Check(strings.IndexFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) < 0, "name", "contains an invalid character")
	return name
}

// checkPermissions returns the permissions sorted and without duplicates, and
// records every string that is not in the catalogue.
func checkPermissions(v *httpx.Validator, in []string) []string {
	out := make([]string, 0, len(in))
	for _, p := range in {
		if !perm.Valid(p) {
			v.Add("permissions", msgUnknown)
			return out
		}
		out = append(out, p)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// heldBy returns the permissions of the caller over global data, read in the
// transaction of q.
func heldBy(r *http.Request, q *dbgen.Queries) ([]string, error) {
	who, ok := auth.FromContext(r.Context())
	if !ok {
		return nil, httpx.Internal(errors.New("roles: no identity in the context"))
	}
	return q.GlobalPermissions(r.Context(), who.StaffID)
}

// notHeld reports whether any of added is missing from held.
func notHeld(added, held []string) bool {
	return slices.ContainsFunc(added, func(p string) bool { return !slices.Contains(held, p) })
}

func fieldError(field, message string) error {
	return httpx.Validation(map[string][]string{field: {message}})
}

// keepsManagers is the lockout rule: it is an error unless somebody can still
// manage roles and staff. It runs after the write, in its transaction, under
// the advisory lock.
func keepsManagers(r *http.Request, q *dbgen.Queries, field string) error {
	return KeepsManagers(r.Context(), q, field)
}

func (h *Handler) tx(r *http.Request, fn func(q *dbgen.Queries) error) error {
	return InLockedTx(r.Context(), h.pool, fn)
}

// InLockedTx runs fn in one transaction that holds the roles advisory lock, as
// every write that changes who can manage roles and staff must (a role, an
// assignment, a deactivation).
func InLockedTx(ctx context.Context, pool *pgxpool.Pool, fn func(q *dbgen.Queries) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if err := q.LockRoleChanges(ctx, lockKey); err != nil {
			return err
		}
		return fn(q)
	})
}

// Holds is the rule that nobody changes someone who holds more than they do:
// it reports whether every permission in target is also in caller. The caller
// compares the permissions in the scope of the change.
func Holds(caller, target []string) bool { return !notHeld(target, caller) }

// KeepsManagers is the lockout rule for a write made outside this package: it
// is an error on field unless somebody can still manage roles and staff. Run
// it after the write, in a transaction from InLockedTx.
func KeepsManagers(ctx context.Context, q *dbgen.Queries, field string) error {
	n, err := q.CountRoleManagers(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return fieldError(field, msgLockout)
	}
	return nil
}

type createBody struct {
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) error {
	var body createBody
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator()
	name := checkName(v, body.Name)
	perms := checkPermissions(v, body.Permissions)
	if err := v.Err(); err != nil {
		return err
	}
	id, err := newID()
	if err != nil {
		return err
	}
	var out dbgen.GetRoleRow
	err = h.tx(r, func(q *dbgen.Queries) error {
		held, err := heldBy(r, q)
		if err != nil {
			return err
		}
		if notHeld(perms, held) {
			return fieldError("permissions", msgNotHeld)
		}
		row, err := q.InsertRole(r.Context(), dbgen.InsertRoleParams{ID: id, Name: name, Permissions: perms})
		if err != nil {
			return httpx.MapConstraint(err, roleConstraints)
		}
		out = dbgen.GetRoleRow{ID: row.ID, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, Version: row.Version, Name: row.Name, Permissions: row.Permissions}
		return nil
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"data": represent(out)})
	return nil
}

type updateBody struct {
	Version     *int32    `json:"version"`
	Name        *string   `json:"name"`
	Permissions *[]string `json:"permissions"`
}

// update is a partial update with optimistic locking: an absent field is left
// alone and `version` must be the one the client read. The escalation and
// lockout checks run after the write, so a refusal rolls it back.
func (h *Handler) update(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body updateBody
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator()
	if body.Version == nil {
		v.Add("version", "is required")
	}
	params := dbgen.UpdateRoleParams{ID: id}
	if body.Name != nil {
		if name := checkName(v, *body.Name); name != "" {
			params.Name = pgtype.Text{String: name, Valid: true}
		}
	}
	if body.Permissions != nil {
		params.Permissions = checkPermissions(v, *body.Permissions)
	}
	if err := v.Err(); err != nil {
		return err
	}
	params.Version = *body.Version

	var out dbgen.GetRoleRow
	err = h.tx(r, func(q *dbgen.Queries) error {
		held, err := heldBy(r, q)
		if err != nil {
			return err
		}
		row, err := q.UpdateRole(r.Context(), params)
		if errors.Is(err, pgx.ErrNoRows) {
			// A stale version or an unknown id. Only now look.
			exists, err := q.RoleExists(r.Context(), id)
			if err != nil {
				return httpx.Internal(err)
			}
			return httpx.UpdateOutcome(0, exists)
		}
		if err != nil {
			return httpx.MapConstraint(err, roleConstraints)
		}
		// What this request changes is what it adds and what it removes: nobody
		// removes a permission they do not hold either, or they could strip a
		// colleague's role and then demote them.
		added := slices.DeleteFunc(slices.Clone(row.Permissions), func(p string) bool { return slices.Contains(row.OldPermissions, p) })
		removed := slices.DeleteFunc(slices.Clone(row.OldPermissions), func(p string) bool { return slices.Contains(row.Permissions, p) })
		if notHeld(added, held) || notHeld(removed, held) {
			return fieldError("permissions", msgNotHeld)
		}
		if err := keepsManagers(r, q, "permissions"); err != nil {
			return err
		}
		out, err = q.GetRole(r.Context(), id)
		return err
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": represent(out)})
	return nil
}

// delete removes a role that nobody holds. A role in use is refused by the
// foreign key (`on delete restrict`, SQLSTATE 23001). No version is needed.
// It takes the roles lock like every write, so an assignment of this role
// that is running finishes first, but it needs no lockout check: a role that
// nobody holds is not holding anyone's permissions.
func (h *Handler) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var out dbgen.GetRoleRow
	err = h.tx(r, func(q *dbgen.Queries) error {
		held, err := heldBy(r, q)
		if err != nil {
			return err
		}
		row, err := q.DeleteRole(r.Context(), id)
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23001" {
			return httpx.Conflict(msgInUse)
		}
		if errors.As(err, &pg) && pg.Code == "23514" && pg.ConstraintName == "invitations_open_has_role" {
			return httpx.Conflict(msgOpenInvitation)
		}
		if err != nil {
			return err
		}
		// Deleting removes every permission of the role.
		if notHeld(row.Permissions, held) {
			return fieldError("permissions", msgNotHeld)
		}
		out = dbgen.GetRoleRow{ID: row.ID, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, Version: row.Version, Name: row.Name, Permissions: row.Permissions}
		return nil
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": represent(out)})
	return nil
}
