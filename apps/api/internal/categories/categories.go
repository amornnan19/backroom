// Package categories serves /api/v1/categories: the product category tree.
// Categories are global (no branch). Every structural change (create, move,
// delete) runs in one transaction that first takes an advisory lock, so the
// tree rules below hold however many requests arrive at once.
package categories

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/listquery"
)

const basePath = "/api/v1/categories"

const (
	maxNameChars = 100
	// maxDepth is how many levels a tree may have; a root is depth 1.
	maxDepth = 4
	// defaultMaxCategories is a guard on the tree endpoint, not a feature: the
	// whole tree is one response.
	defaultMaxCategories = 5000
)

// treeLockKey is the key of the advisory lock (pg_advisory_xact_lock) that
// every create, move and delete of a category takes first. Advisory keys are
// shared by the whole database, so no other code may use this one. It is the
// ASCII of "categori".
const treeLockKey int64 = 0x63617465676f7269

const (
	msgDepth = "would nest categories more than 4 levels deep"
	msgCycle = "cannot be the category itself or one of its descendants"
)

// resource is the allowlist of the list endpoint.
var resource = listquery.Resource{
	Fields: map[string]listquery.Field{
		"name":       {Column: "c.name", Type: listquery.Text, Sortable: true},
		"parent.id":  {Column: "c.parent_id", Type: listquery.UUID},
		"position":   {Column: "c.position", Type: listquery.Int, Sortable: true},
		"created_at": {Column: "c.created_at", Type: listquery.Time, Sortable: true},
		"updated_at": {Column: "c.updated_at", Type: listquery.Time, Sortable: true},
	},
	DefaultSort: []listquery.Sort{{Field: "name"}},
	IDColumn:    "c.id",
	AllowPage:   true,
}

// The columns of dbgen.Category, in its field order, for scanning a list row.
const listColumns = "c.id, c.created_at, c.updated_at, c.version, c.name, c.parent_id, c.position"

// constraints maps the database constraints a request can break to a field.
var constraints = httpx.ConstraintFields{
	"categories_parent_id_fkey": {Field: "parent_id", Message: "does not exist"},
}

// Handler serves the categories routes.
type Handler struct {
	pool *pgxpool.Pool
	log  *slog.Logger
	// maxCategories is the guard of the tree endpoint. A field, not a package
	// variable: tests run in parallel, and one that lowers the limit must not
	// change it for the others.
	maxCategories int
}

// New returns a Handler. pool and log must not be nil.
func New(pool *pgxpool.Pool, log *slog.Logger) *Handler {
	return &Handler{pool: pool, log: log, maxCategories: defaultMaxCategories}
}

// Register adds the routes to r, which must come from httpx.Router.WithGuard:
// each route names the permission it needs.
func (h *Handler) Register(r *httpx.Router) {
	route := func(method, path string, access httpx.Access, fn httpx.HandlerFunc) {
		r.Handle(method, path, access, httpx.Handle(h.log, fn))
	}
	route(http.MethodGet, basePath, httpx.Require("categories:list"), h.list)
	route(http.MethodPost, basePath, httpx.Require("categories:create"), h.create)
	route(http.MethodGet, basePath+"/tree", httpx.Require("categories:list"), h.tree)
	route(http.MethodGet, basePath+"/{id}", httpx.Require("categories:show"), h.get)
	route(http.MethodPatch, basePath+"/{id}", httpx.Require("categories:edit"), h.rename)
	route(http.MethodPost, basePath+"/{id}/move", httpx.Require("categories:edit"), h.move)
	route(http.MethodDelete, basePath+"/{id}", httpx.Require("categories:delete"), h.delete)
}

// category is the representation in the `data` of every response but the tree.
type category struct {
	ID        uuid.UUID  `json:"id"`
	Name      string     `json:"name"`
	ParentID  *uuid.UUID `json:"parent_id"`
	Position  int32      `json:"position"`
	Version   int32      `json:"version"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

func parentPtr(id uuid.NullUUID) *uuid.UUID {
	if !id.Valid {
		return nil
	}
	return &id.UUID
}

func represent(c dbgen.Category) category {
	return category{
		ID:        c.ID,
		Name:      c.Name,
		ParentID:  parentPtr(c.ParentID),
		Position:  c.Position,
		Version:   c.Version,
		CreatedAt: c.CreatedAt.UTC(),
		UpdatedAt: c.UpdatedAt.UTC(),
	}
}

// node is one category of the tree response.
type node struct {
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	ParentID     *uuid.UUID `json:"parent_id"`
	Position     int32      `json:"position"`
	Version      int32      `json:"version"`
	ProductCount int32      `json:"product_count"`
	Children     []*node    `json:"children"`
}

// pathID parses the {id} of the path. It is a 404, not a 422: a malformed id
// names a record that cannot exist. Only the canonical 36-character form is
// accepted, and it is parsed before any SQL runs.
func pathID(r *http.Request) (uuid.UUID, error) {
	raw := r.PathValue("id")
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 {
		return uuid.Nil, httpx.NotFound()
	}
	return id, nil
}

// list answers `GET /categories`: a flat page with a total, or `?ids=`.
func (h *Handler) list(w http.ResponseWriter, r *http.Request) error {
	q, err := listquery.Parse(r.URL.Query(), resource)
	if err != nil {
		return err
	}
	ctx := r.Context()
	// Categories are global: no base condition.
	sql, args, err := q.Select(listColumns, "categories c", listquery.Cond{})
	if err != nil {
		return err
	}
	rows, err := h.pool.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dbgen.Category])
	if err != nil {
		return err
	}
	data := make([]category, len(found))
	for i, c := range found {
		data[i] = represent(c)
	}
	if q.Mode == listquery.ModeMany {
		httpx.WriteMany(w, data)
		return nil
	}
	countSQL, countArgs, err := q.Count("categories c", listquery.Cond{})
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

// tree answers `GET /categories/tree`: every category, nested. Siblings come
// in display order (position, then name), the query orders them and the nodes
// are appended to their parent in that order.
func (h *Handler) tree(w http.ResponseWriter, r *http.Request) error {
	rows, err := dbgen.New(h.pool).CategoryTreeRows(r.Context())
	if err != nil {
		return err
	}
	if len(rows) > h.maxCategories {
		return httpx.Internal(errors.New("category tree too large"))
	}
	byID := make(map[uuid.UUID]*node, len(rows))
	for _, row := range rows {
		byID[row.ID] = &node{
			ID: row.ID, Name: row.Name, ParentID: parentPtr(row.ParentID),
			Position: row.Position, Version: row.Version, ProductCount: row.ProductCount,
			Children: []*node{},
		}
	}
	roots := []*node{}
	for _, row := range rows {
		n := byID[row.ID]
		if !row.ParentID.Valid {
			roots = append(roots, n)
		} else if parent, ok := byID[row.ParentID.UUID]; ok {
			parent.Children = append(parent.Children, n)
		} else {
			return httpx.Internal(errors.New("category without its parent"))
		}
	}
	httpx.WriteMany(w, roots)
	return nil
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	row, err := dbgen.New(h.pool).GetCategory(r.Context(), id)
	if err != nil {
		return err // pgx.ErrNoRows is the 404
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": represent(row)})
	return nil
}

// parentRef reads a `parent_id` of a request body: a canonical uuid, or null
// for the top level. A string that is not a uuid is recorded on v.
func parentRef(v *httpx.Validator, raw *string) uuid.NullUUID {
	if raw == nil {
		return uuid.NullUUID{}
	}
	id, err := uuid.Parse(*raw)
	if err != nil || len(*raw) != 36 {
		v.Add("parent_id", "must be a valid id")
		return uuid.NullUUID{}
	}
	return uuid.NullUUID{UUID: id, Valid: true}
}

type createBody struct {
	Name     string  `json:"name"`
	ParentID *string `json:"parent_id"`
}

// create adds a category as the last child of its parent (or the last root).
func (h *Handler) create(w http.ResponseWriter, r *http.Request) error {
	var body createBody
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator()
	name := checkName(v, body.Name)
	parent := parentRef(v, body.ParentID)
	if err := v.Err(); err != nil {
		return err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return httpx.Internal(err)
	}
	var row dbgen.Category
	err = pgx.BeginFunc(r.Context(), h.pool, func(tx pgx.Tx) error {
		ctx := r.Context()
		q := dbgen.New(tx)
		if err := q.LockCategoryTree(ctx, treeLockKey); err != nil {
			return err
		}
		if parent.Valid {
			chain, err := q.CategoryChain(ctx, parent.UUID)
			if err != nil {
				return err
			}
			if len(chain) == 0 {
				return httpx.Validation(map[string][]string{"parent_id": {"does not exist"}})
			}
			if len(chain) >= maxDepth {
				return httpx.Validation(map[string][]string{"parent_id": {msgDepth}})
			}
		}
		position, err := q.NextCategoryPosition(ctx, parent)
		if err != nil {
			return err
		}
		row, err = q.InsertCategory(ctx, dbgen.InsertCategoryParams{
			ID: id, Name: name, ParentID: parent, Position: position,
		})
		return err
	})
	if err != nil {
		return httpx.MapConstraint(err, constraints)
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"data": represent(row)})
	return nil
}

type renameBody struct {
	Name    string `json:"name"`
	Version *int32 `json:"version"`
}

// rename changes the name only, with optimistic locking: `version` must be the
// one the client read. A parent or a position in the body is an unknown field
// (400); moving has its own endpoint.
func (h *Handler) rename(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var body renameBody
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator()
	if body.Version == nil {
		v.Add("version", "is required")
	}
	name := checkName(v, body.Name)
	if err := v.Err(); err != nil {
		return err
	}

	var row dbgen.Category
	err = pgx.BeginFunc(r.Context(), h.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		var err error
		row, err = q.RenameCategory(r.Context(), dbgen.RenameCategoryParams{
			ID: id, Name: name, Version: *body.Version,
		})
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// No row: a stale version or an unknown id. Only now look.
		exists, err := q.CategoryExists(r.Context(), id)
		if err != nil {
			return httpx.Internal(err)
		}
		return httpx.UpdateOutcome(0, exists)
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": represent(row)})
	return nil
}

// nullableString tells an absent JSON field from `null` from a value, which a
// plain *string cannot: a move must name its parent, and null is the top level.
type nullableString struct {
	set   bool
	value *string
}

func (o *nullableString) UnmarshalJSON(b []byte) error {
	o.set = true
	if string(b) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	o.value = &s
	return nil
}

type moveBody struct {
	ParentID nullableString `json:"parent_id"`
	Position *int64         `json:"position"`
	Version  *int32         `json:"version"`
}

// move puts a category under another parent (or at the top level) at a given
// index among its new siblings, which also reorders within the same parent.
// The tree rules are checked under the advisory lock, against the tree as it
// is when the lock is held:
//   - depth: no category may end up deeper than maxDepth;
//   - cycle: not under itself or one of its descendants.
//
// Both sibling lists, the one it leaves and the one it joins, are renumbered
// from 0. Only the moved row gets a new version and updated_at.
func (h *Handler) move(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var body moveBody
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator()
	if body.Version == nil {
		v.Add("version", "is required")
	}
	if !body.ParentID.set {
		v.Add("parent_id", "is required")
	}
	parent := parentRef(v, body.ParentID.value)
	switch {
	case body.Position == nil:
		v.Add("position", "is required")
	case *body.Position < 0:
		v.Add("position", "must be 0 or more")
	}
	if err := v.Err(); err != nil {
		return err
	}

	var row dbgen.Category
	err = pgx.BeginFunc(r.Context(), h.pool, func(tx pgx.Tx) error {
		ctx := r.Context()
		q := dbgen.New(tx)
		if err := q.LockCategoryTree(ctx, treeLockKey); err != nil {
			return err
		}
		// The row stays locked until the end: nothing else changes it
		// between the checks and the update.
		current, err := q.GetCategoryForUpdate(ctx, id)
		if err != nil {
			return err // pgx.ErrNoRows is the 404
		}
		if parent.Valid {
			chain, err := q.CategoryChain(ctx, parent.UUID)
			if err != nil {
				return err
			}
			if len(chain) == 0 {
				return httpx.Validation(map[string][]string{"parent_id": {"does not exist"}})
			}
			if slices.ContainsFunc(chain, func(c dbgen.CategoryChainRow) bool { return c.ID == id }) {
				return httpx.Validation(map[string][]string{"parent_id": {msgCycle}})
			}
			height, err := q.CategorySubtreeHeight(ctx, id)
			if err != nil {
				return err
			}
			if len(chain)+int(height) > maxDepth {
				return httpx.Validation(map[string][]string{"parent_id": {msgDepth}})
			}
		}

		// The new sibling list, without the moved category, then with it at
		// its place (past the end is the end).
		siblings, err := q.CategorySiblingIDs(ctx, parent)
		if err != nil {
			return err
		}
		siblings = slices.DeleteFunc(siblings, func(s uuid.UUID) bool { return s == id })
		at := int(min(*body.Position, int64(len(siblings))))
		siblings = slices.Insert(siblings, at, id)

		row, err = q.MoveCategory(ctx, dbgen.MoveCategoryParams{
			ID: id, ParentID: parent, Position: int32(at), Version: *body.Version,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			// A stale version. The row was read above, so it exists.
			exists, err := q.CategoryExists(ctx, id)
			if err != nil {
				return httpx.Internal(err)
			}
			return httpx.UpdateOutcome(0, exists)
		}
		if err != nil {
			return err
		}
		if err := q.SetCategoryPositions(ctx, siblings); err != nil {
			return err
		}
		if current.ParentID != parent {
			return renumber(ctx, q, current.ParentID)
		}
		return nil
	})
	if err != nil {
		return httpx.MapConstraint(err, constraints)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": represent(row)})
	return nil
}

// renumber makes the positions of the children of parent contiguous from 0,
// keeping their order.
func renumber(ctx context.Context, q *dbgen.Queries, parent uuid.NullUUID) error {
	ids, err := q.CategorySiblingIDs(ctx, parent)
	if err != nil {
		return err
	}
	return q.SetCategoryPositions(ctx, ids)
}

// delete removes a leaf with no products and closes the gap it leaves among
// its siblings. The foreign keys from children and from products are `on
// delete restrict`: a category in use fails with SQLSTATE 23001, which httpx
// answers as 409 `record is in use`. No version is needed (spec 5.1).
func (h *Handler) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var row dbgen.Category
	err = pgx.BeginFunc(r.Context(), h.pool, func(tx pgx.Tx) error {
		ctx := r.Context()
		q := dbgen.New(tx)
		if err := q.LockCategoryTree(ctx, treeLockKey); err != nil {
			return err
		}
		var err error
		row, err = q.DeleteCategory(ctx, id)
		if err != nil {
			return err // pgx.ErrNoRows is the 404
		}
		return renumber(ctx, q, row.ParentID)
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": represent(row)})
	return nil
}

// checkName returns the trimmed name and records what is wrong with it. An
// empty result means the name was refused.
func checkName(v *httpx.Validator, raw string) string {
	name := strings.TrimSpace(raw)
	if hasControl(name) {
		v.Add("name", "contains an invalid character")
		return ""
	}
	v.Required("name", name)
	v.Check(utf8.RuneCountInString(name) <= maxNameChars, "name", "must be at most 100 characters")
	return name
}

// hasControl is true when s holds a control character (U+0000 to U+001F or
// U+007F). PostgreSQL cannot store NUL in text (SQLSTATE 22021), and none of
// the others belongs in a name, so they are refused with a 422 before any SQL
// runs.
func hasControl(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0
}
