package stock

import (
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/listquery"
)

const movementsPath = "/api/v1/stock-movements"

// reasons are the values of stock_movements.reason.
var reasons = []string{"purchase", "sale", "return", "adjustment", "transfer"}

// movementResource is the allowlist of the movements list: cursor mode only,
// newest id first. There is no sort: the ledger is read in the order it was
// written.
var movementResource = listquery.Resource{
	Fields: map[string]listquery.Field{
		"variant.id":   {Column: "m.variant_id", Type: listquery.UUID, Ops: []listquery.Operator{listquery.OpEq}},
		"variant.sku":  {Column: "v.sku", Type: listquery.Text, Ops: []listquery.Operator{listquery.OpContains}},
		"product.name": {Column: "p.name", Type: listquery.Text, Ops: []listquery.Operator{listquery.OpContains}},
		"reason":       {Column: "m.reason", Type: listquery.Enum, Enum: reasons, Ops: []listquery.Operator{listquery.OpIn}},
		"created_at":   {Column: "m.created_at", Type: listquery.Time, Ops: []listquery.Operator{listquery.OpBetween}},
		"delta":        {Column: "m.delta", Type: listquery.Int, Ops: []listquery.Operator{listquery.OpGt, listquery.OpLt}},
	},
	IDColumn:     "m.id",
	BranchColumn: "m.branch_id",
	AllowCursor:  true,
}

// The columns of dbgen.GetStockMovementRow, in its field order, for scanning a
// list row.
const (
	movementColumns = "m.id, m.created_at, v.id, v.sku, v.name, p.id, p.sku, p.name, m.delta, m.reason, m.order_id, m.purchase_order_id, s.id, s.name, m.note"
	movementFrom    = "stock_movements m join product_variants v on v.id = m.variant_id join products p on p.id = v.product_id left join staff s on s.id = m.staff_id"
)

type staffRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// stockMovement is the representation of a ledger row.
type stockMovement struct {
	ID              uuid.UUID  `json:"id"`
	CreatedAt       time.Time  `json:"created_at"`
	Variant         ref        `json:"variant"`
	Product         ref        `json:"product"`
	Delta           int32      `json:"delta"`
	Reason          string     `json:"reason"`
	OrderID         *uuid.UUID `json:"order_id"`
	PurchaseOrderID *uuid.UUID `json:"purchase_order_id"`
	Staff           *staffRef  `json:"staff"`
	Note            *string    `json:"note"`
}

func nullUUID(n uuid.NullUUID) *uuid.UUID {
	if !n.Valid {
		return nil
	}
	return &n.UUID
}

func representMovement(r dbgen.GetStockMovementRow) stockMovement {
	m := stockMovement{
		ID:              r.ID,
		CreatedAt:       r.CreatedAt.UTC(),
		Variant:         ref{ID: r.VariantID, SKU: r.VariantSku, Name: r.VariantName},
		Product:         ref{ID: r.ProductID, SKU: r.ProductSku, Name: r.ProductName},
		Delta:           r.Delta,
		Reason:          r.Reason,
		OrderID:         nullUUID(r.OrderID),
		PurchaseOrderID: nullUUID(r.PurchaseOrderID),
	}
	if r.StaffID.Valid {
		m.Staff = &staffRef{ID: r.StaffID.UUID, Name: r.StaffName.String}
	}
	if r.Note.Valid {
		m.Note = &r.Note.String
	}
	return m
}

// listMovements answers `GET /stock-movements` for the active branch: a cursor
// page, newest first, or `?ids=` (many mode). Page mode is refused.
func (h *Handler) listMovements(w http.ResponseWriter, r *http.Request) error {
	sc, err := scope(r)
	if err != nil {
		return err
	}
	q, err := listquery.Parse(r.URL.Query(), movementResource)
	if err != nil {
		return err
	}
	sql, args, err := q.SelectScoped(sc, movementColumns, movementFrom, listquery.Cond{})
	if err != nil {
		return err
	}
	rows, err := h.pool.Query(r.Context(), sql, args...)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dbgen.GetStockMovementRow])
	if err != nil {
		return err
	}
	var next string
	if q.Mode == listquery.ModeCursor && len(found) > q.PerPage {
		// One row more than a page was asked for: its presence means a next
		// page starts after the last row kept.
		found = found[:q.PerPage]
		next = listquery.EncodeCursor(found[len(found)-1].ID)
	}
	data := make([]stockMovement, len(found))
	for i, row := range found {
		data[i] = representMovement(row)
	}
	if q.Mode == listquery.ModeMany {
		httpx.WriteMany(w, data)
		return nil
	}
	httpx.WriteCursorList(w, data, next)
	return nil
}

// getMovement answers `GET /stock-movements/{id}`. A movement of another
// branch is a 404.
func (h *Handler) getMovement(w http.ResponseWriter, r *http.Request) error {
	sc, err := scope(r)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	row, err := dbgen.New(h.pool).GetStockMovement(r.Context(), dbgen.GetStockMovementParams{ID: id, BranchID: sc.BranchID()})
	if err != nil {
		return err // pgx.ErrNoRows is the 404
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": representMovement(row)})
	return nil
}
