// Package staff serves /api/v1/staff (list, show, rename, deactivate and
// reactivate) and /api/v1/branches. There is no create and no delete: a staff
// row is made only by accepting an invitation (auth) and is never removed.
//
// Staff are global, so a route needs its permission in any active assignment
// of the caller. Two rules guard a write here, besides the lockout rule of
// package roles:
//
//   - Nobody deactivates themselves.
//   - Nobody changes someone who holds more than they do: to deactivate or
//     reactivate a member, the caller must hold every permission the member
//     holds in any active branch.
package staff

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/listquery"
	"github.com/amornnan19/backroom/apps/api/internal/perm"
	"github.com/amornnan19/backroom/apps/api/internal/roles"
)

const (
	basePath         = "/api/v1/staff"
	branchesBasePath = "/api/v1/branches"

	msgSelf = "you cannot deactivate yourself"
)

// resource is the allowlist of the list endpoint. Nothing about a password or
// a session is in it.
var resource = listquery.Resource{
	Fields: map[string]listquery.Field{
		"name":       {Column: "s.name", Type: listquery.Text, Sortable: true},
		"email":      {Column: "s.email", Type: listquery.Text, Sortable: true},
		"is_active":  {Column: "s.is_active", Type: listquery.Bool, Sortable: true},
		"created_at": {Column: "s.created_at", Type: listquery.Time, Sortable: true},
		"updated_at": {Column: "s.updated_at", Type: listquery.Time, Sortable: true},
	},
	DefaultSort: []listquery.Sort{{Field: "name"}},
	IDColumn:    "s.id",
	AllowPage:   true,
}

// The columns of listRow, in its field order.
const listColumns = "s.id, s.name, s.email, s.is_active, s.locale, s.version, s.created_at, s.updated_at"

type listRow struct {
	ID        uuid.UUID
	Name      string
	Email     string
	IsActive  bool
	Locale    string
	Version   int32
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Handler serves the staff routes.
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
	route(http.MethodGet, basePath, httpx.Require("staff:list"), h.list)
	route(http.MethodGet, basePath+"/{id}", httpx.Require("staff:show"), h.get)
	route(http.MethodPatch, basePath+"/{id}", httpx.Require("staff:edit"), h.update)
	route(http.MethodGet, branchesBasePath, httpx.Require("branches:list"), h.branches)
}

type branchJSON struct {
	ID       uuid.UUID `json:"id"`
	Code     string    `json:"code"`
	Name     string    `json:"name"`
	IsActive bool      `json:"is_active"`
}

type assignmentJSON struct {
	Branch branchJSON `json:"branch"`
	Role   struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	} `json:"role"`
	Version int32 `json:"version"`
	// Editable says whether the caller may change this assignment; Reason, when
	// it is false, is why: not_in_branch (the caller cannot manage staff in the
	// branch), holds_more (the member holds a permission the caller does not
	// hold there) or self. The server enforces the rules either way.
	Editable bool    `json:"editable"`
	Reason   *string `json:"reason"`
}

// member is the representation in the `data` of every response.
type member struct {
	ID        uuid.UUID        `json:"id"`
	Name      string           `json:"name"`
	Email     string           `json:"email"`
	IsActive  bool             `json:"is_active"`
	Locale    string           `json:"locale"`
	Branches  []assignmentJSON `json:"branches"`
	Version   int32            `json:"version"`
	CreatedAt time.Time        `json:"created_at"`
	UpdatedAt time.Time        `json:"updated_at"`
}

// pathID parses the {id} of the path. It is a 404, not a 422: a malformed id
// names a record that cannot exist.
func pathID(r *http.Request) (uuid.UUID, error) {
	raw := r.PathValue("id")
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 {
		return uuid.Nil, httpx.NotFound()
	}
	return id, nil
}

// The values of assignmentJSON.Reason.
const (
	reasonNotInBranch = "not_in_branch"
	reasonHoldsMore   = "holds_more"
	reasonSelf        = "self"
)

// editable says whether the caller may change the assignment of target in one
// branch: they hold staff:edit there, hold everything the target's role grants
// there, and it is not their own. mine is nil when they are not in the branch.
func editable(caller, target uuid.UUID, mine, theirs []string) (bool, *string) {
	reason := ""
	switch {
	case target == caller:
		reason = reasonSelf
	case !slices.Contains(mine, perm.StaffEdit):
		reason = reasonNotInBranch
	case !roles.Holds(mine, theirs):
		reason = reasonHoldsMore
	default:
		return true, nil
	}
	return false, &reason
}

// represent builds the members of rows with their assignments, which it reads
// for all of them in one statement, and one more for what the caller holds in
// each branch.
func represent(ctx context.Context, q *dbgen.Queries, caller uuid.UUID, rows []listRow) ([]member, error) {
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	found, err := q.ListStaffAssignments(ctx, ids)
	if err != nil {
		return nil, err
	}
	held, err := q.ListCallerBranchPermissions(ctx, caller)
	if err != nil {
		return nil, err
	}
	mine := make(map[uuid.UUID][]string, len(held))
	for _, h := range held {
		mine[h.BranchID] = h.Permissions
	}
	byStaff := make(map[uuid.UUID][]assignmentJSON, len(rows))
	for _, a := range found {
		var out assignmentJSON
		out.Editable, out.Reason = editable(caller, a.StaffID, mine[a.BranchID], a.RolePermissions)
		out.Branch = branchJSON{ID: a.BranchID, Code: a.BranchCode, Name: a.BranchName, IsActive: a.BranchIsActive}
		out.Role.ID, out.Role.Name, out.Version = a.RoleID, a.RoleName, a.Version
		byStaff[a.StaffID] = append(byStaff[a.StaffID], out)
	}
	data := make([]member, len(rows))
	for i, r := range rows {
		branches := byStaff[r.ID]
		if branches == nil {
			branches = []assignmentJSON{}
		}
		data[i] = member{
			ID: r.ID, Name: r.Name, Email: r.Email, IsActive: r.IsActive, Locale: r.Locale, Branches: branches,
			Version: r.Version, CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
		}
	}
	return data, nil
}

// list answers `GET /staff`: a page with a total, or `?ids=` (many mode).
func (h *Handler) list(w http.ResponseWriter, r *http.Request) error {
	q, err := listquery.Parse(r.URL.Query(), resource)
	if err != nil {
		return err
	}
	ctx := r.Context()
	// Staff are global: no base condition.
	sql, args, err := q.Select(listColumns, "staff s", listquery.Cond{})
	if err != nil {
		return err
	}
	rows, err := h.pool.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[listRow])
	if err != nil {
		return err
	}
	caller, _ := auth.FromContext(ctx)
	data, err := represent(ctx, dbgen.New(h.pool), caller.StaffID, found)
	if err != nil {
		return err
	}
	if q.Mode == listquery.ModeMany {
		httpx.WriteMany(w, data)
		return nil
	}
	countSQL, countArgs, err := q.Count("staff s", listquery.Cond{})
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
	id, err := pathID(r)
	if err != nil {
		return err
	}
	out, err := load(r, dbgen.New(h.pool), id)
	if err != nil {
		return err // pgx.ErrNoRows is the 404
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": out})
	return nil
}

// load reads one member with their assignments.
func load(r *http.Request, q *dbgen.Queries, id uuid.UUID) (member, error) {
	row, err := q.GetStaffView(r.Context(), id)
	if err != nil {
		return member{}, err
	}
	caller, _ := auth.FromContext(r.Context())
	out, err := represent(r.Context(), q, caller.StaffID, []listRow{{
		ID: row.ID, Name: row.Name, Email: row.Email, IsActive: row.IsActive, Locale: row.Locale,
		Version: row.Version, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}})
	if err != nil {
		return member{}, err
	}
	return out[0], nil
}

type updateBody struct {
	Version  *int32  `json:"version"`
	Name     *string `json:"name"`
	IsActive *bool   `json:"is_active"`
}

// update is a partial update with optimistic locking: an absent field is left
// alone and `version` must be the one the client read. It runs under the roles
// advisory lock, because deactivating changes who can manage; the checks that
// need the written values run after the write, so a refusal rolls it back.
func (h *Handler) update(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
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
	params := dbgen.UpdateStaffParams{ID: id}
	if body.Name != nil {
		if name := auth.CheckPersonName(v, *body.Name); name != "" {
			params.Name = pgtype.Text{String: name, Valid: true}
		}
	}
	if body.IsActive != nil {
		params.IsActive = pgtype.Bool{Bool: *body.IsActive, Valid: true}
	}
	if err := v.Err(); err != nil {
		return err
	}
	params.Version = *body.Version
	caller, _ := auth.FromContext(r.Context())
	if body.IsActive != nil && !*body.IsActive && id == caller.StaffID {
		return httpx.Validation(map[string][]string{"is_active": {msgSelf}})
	}

	ctx := r.Context()
	var out member
	err = roles.InLockedTx(ctx, h.pool, func(q *dbgen.Queries) error {
		row, err := q.UpdateStaff(ctx, params)
		if errors.Is(err, pgx.ErrNoRows) {
			// A stale version or an unknown id. Only now look.
			exists, err := q.StaffExists(ctx, id)
			if err != nil {
				return httpx.Internal(err)
			}
			return httpx.UpdateOutcome(0, exists)
		}
		if err != nil {
			return err
		}
		if body.IsActive != nil {
			if row.OldIsActive != row.IsActive {
				if err := holdsWhatTheyHold(r, q, caller.StaffID, id); err != nil {
					return err
				}
			}
			if !row.IsActive {
				if err := q.DeleteStaffSessions(ctx, id); err != nil {
					return err
				}
				if err := q.MarkStaffResetsUsed(ctx, dbgen.MarkStaffResetsUsedParams{StaffID: id, UsedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
					return err
				}
				// The invitations they sent stop working with them.
				if err := q.RevokeOpenInvitationsBy(ctx, dbgen.RevokeOpenInvitationsByParams{InvitedBy: id, RevokedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
					return err
				}
				if err := roles.KeepsManagers(ctx, q, "is_active"); err != nil {
					return err
				}
			}
		}
		out, err = load(r, q, id)
		return err
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": out})
	return nil
}

// holdsWhatTheyHold is the rule that nobody changes someone who holds more
// than they do, for a change of is_active: the permissions of the target over
// every active assignment must all be held by the caller's.
func holdsWhatTheyHold(r *http.Request, q *dbgen.Queries, caller, target uuid.UUID) error {
	mine, err := q.GlobalPermissions(r.Context(), caller)
	if err != nil {
		return err
	}
	theirs, err := q.GlobalPermissions(r.Context(), target)
	if err != nil {
		return err
	}
	if !roles.Holds(mine, theirs) {
		return httpx.Validation(map[string][]string{"is_active": {roles.MsgTargetHolds}})
	}
	return nil
}

// branches answers `GET /branches`: every branch, by code.
func (h *Handler) branches(w http.ResponseWriter, r *http.Request) error {
	rows, err := dbgen.New(h.pool).ListAllBranches(r.Context())
	if err != nil {
		return err
	}
	data := make([]branchJSON, len(rows))
	for i, b := range rows {
		data[i] = branchJSON{ID: b.ID, Code: b.Code, Name: b.Name, IsActive: b.IsActive}
	}
	httpx.WriteMany(w, data)
	return nil
}
