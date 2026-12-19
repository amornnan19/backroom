// Package stock serves the stock of a branch: /api/v1/stock-levels (read-only),
// /api/v1/stock-movements (the ledger, read-only) and POST
// /api/v1/stock-adjustments. Apply is the one writer of the ledger.
package stock

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/listquery"
	"github.com/amornnan19/backroom/apps/api/internal/tenant"
)

const basePath = "/api/v1/stock-levels"

// resource is the allowlist of the list endpoint. BranchColumn makes every
// list a tenant-scoped one.
var resource = listquery.Resource{
	Fields: map[string]listquery.Field{
		"variant.id":   {Column: "v.id", Type: listquery.UUID, Ops: []listquery.Operator{listquery.OpEq}},
		"variant.sku":  {Column: "v.sku", Type: listquery.Text, Sortable: true},
		"variant.name": {Column: "v.name", Type: listquery.Text, Sortable: true},
		"product.name": {Column: "p.name", Type: listquery.Text, Sortable: true},
		"on_hand":      {Column: "sl.on_hand", Type: listquery.Int, Sortable: true},
		"reserved":     {Column: "sl.reserved", Type: listquery.Int, Sortable: true},
		"updated_at":   {Column: "sl.updated_at", Type: listquery.Time, Sortable: true},
	},
	DefaultSort:  []listquery.Sort{{Field: "variant.sku"}},
	IDColumn:     "sl.id",
	BranchColumn: "sl.branch_id",
	AllowPage:    true,
	AllowCursor:  true,
}

// The columns of dbgen.GetStockLevelRow, in its field order, for scanning a
// list row.
const (
	listColumns = "sl.id, v.id, v.sku, v.name, p.id, p.sku, p.name, sl.on_hand, sl.reserved, sl.version, sl.created_at, sl.updated_at"
	listFrom    = "stock_levels sl join product_variants v on v.id = sl.variant_id join products p on p.id = v.product_id"
)

// Handler serves the stock level routes.
type Handler struct {
	pool *pgxpool.Pool
	log  *slog.Logger
}

// New returns a Handler. pool and log must not be nil.
func New(pool *pgxpool.Pool, log *slog.Logger) *Handler {
	return &Handler{pool: pool, log: log}
}

// Register adds the routes to r as tenant-scoped routes (r must come from
// httpx.Router.WithGuard).
func (h *Handler) Register(r *httpx.Router) {
	r.HandleTenant(http.MethodGet, basePath, httpx.Require("stock:list"), httpx.Handle(h.log, h.list))
	r.HandleTenant(http.MethodGet, basePath+"/{id}", httpx.Require("stock:show"), httpx.Handle(h.log, h.get))
	r.HandleTenant(http.MethodGet, movementsPath, httpx.Require("stock:list"), httpx.Handle(h.log, h.listMovements))
	r.HandleTenant(http.MethodGet, movementsPath+"/{id}", httpx.Require("stock:show"), httpx.Handle(h.log, h.getMovement))
	r.HandleTenant(http.MethodPost, adjustmentsPath, httpx.Require("stock:adjust"), httpx.Handle(h.log, h.adjust))
}

type ref struct {
	ID   uuid.UUID `json:"id"`
	SKU  string    `json:"sku"`
	Name string    `json:"name"`
}

// stockLevel is the representation in the `data` of every response.
type stockLevel struct {
	ID        uuid.UUID `json:"id"`
	Variant   ref       `json:"variant"`
	Product   ref       `json:"product"`
	OnHand    int32     `json:"on_hand"`
	Reserved  int32     `json:"reserved"`
	Available int32     `json:"available"`
	Version   int32     `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func represent(r dbgen.GetStockLevelRow) stockLevel {
	return stockLevel{
		ID:        r.ID,
		Variant:   ref{ID: r.VariantID, SKU: r.VariantSku, Name: r.VariantName},
		Product:   ref{ID: r.ProductID, SKU: r.ProductSku, Name: r.ProductName},
		OnHand:    r.OnHand,
		Reserved:  r.Reserved,
		Available: r.OnHand - r.Reserved,
		Version:   r.Version,
		CreatedAt: r.CreatedAt.UTC(),
		UpdatedAt: r.UpdatedAt.UTC(),
	}
}

// scope is the branch the middleware checked. A route registered with
// HandleTenant always has one; its absence is a wiring bug.
func scope(r *http.Request) (tenant.Scope, error) {
	s, ok := tenant.FromContext(r.Context())
	if !ok || !s.Valid() {
		return tenant.Scope{}, httpx.Internal(errors.New("stock: no tenant scope in the request"))
	}
	return s, nil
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

// list answers `GET /stock-levels` for the active branch: a page with a
// total, a cursor page, or `?ids=` (many mode).
func (h *Handler) list(w http.ResponseWriter, r *http.Request) error {
	sc, err := scope(r)
	if err != nil {
		return err
	}
	q, err := listquery.Parse(r.URL.Query(), resource)
	if err != nil {
		return err
	}
	ctx := r.Context()
	sql, args, err := q.SelectScoped(sc, listColumns, listFrom, listquery.Cond{})
	if err != nil {
		return err
	}
	rows, err := h.pool.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dbgen.GetStockLevelRow])
	if err != nil {
		return err
	}
	var next string
	if q.Mode == listquery.ModeCursor && len(found) > q.PerPage {
		// The query asked for one row more than a page: its presence means a
		// next page starts after the last row kept.
		found = found[:q.PerPage]
		next = listquery.EncodeCursor(found[len(found)-1].ID)
	}
	data := make([]stockLevel, len(found))
	for i, row := range found {
		data[i] = represent(row)
	}
	switch q.Mode {
	case listquery.ModeMany:
		httpx.WriteMany(w, data)
		return nil
	case listquery.ModeCursor:
		httpx.WriteCursorList(w, data, next)
		return nil
	}
	countSQL, countArgs, err := q.CountScoped(sc, listFrom, listquery.Cond{})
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

// get answers `GET /stock-levels/{id}`. A level of another branch is a 404.
func (h *Handler) get(w http.ResponseWriter, r *http.Request) error {
	sc, err := scope(r)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	row, err := dbgen.New(h.pool).GetStockLevel(r.Context(), dbgen.GetStockLevelParams{ID: id, BranchID: sc.BranchID()})
	if err != nil {
		return err // pgx.ErrNoRows is the 404
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": represent(row)})
	return nil
}
