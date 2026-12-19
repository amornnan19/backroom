package stock

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/tenant"
)

// maxEntries is the most movements one Apply writes. A caller with more has a
// bug, not a big document: an order has at most a few dozen lines.
const maxEntries = 500

// Entry is one movement Apply writes.
type Entry struct {
	// ID is the movement's id; the zero value gets a new UUIDv7. A caller that
	// needs to read the movement back sets it.
	ID              uuid.UUID
	VariantID       uuid.UUID
	Delta           int32 // never 0
	Reason          string
	OrderID         uuid.NullUUID // set for a sale or a return
	PurchaseOrderID uuid.NullUUID // set for a purchase
	Note            string        // "" is stored as NULL
}

// Level is a stock level as Apply left it.
type Level struct {
	ID        uuid.UUID
	VariantID uuid.UUID
	OnHand    int32
	Reserved  int32
	Version   int32
	UpdatedAt time.Time
}

// Insufficient is the error of an Apply that would leave a variant with less
// stock than nothing, or than is reserved. Nothing was written.
type Insufficient struct {
	VariantID uuid.UUID
	OnHand    int32 // before the call
	Reserved  int32
	Delta     int64 // the sum of the entries for the variant
}

func (e *Insufficient) Error() string {
	return fmt.Sprintf("stock: variant %s has %d on hand and %d reserved, cannot apply %d", e.VariantID, e.OnHand, e.Reserved, e.Delta)
}

// Negative reports whether the call would take on_hand below zero; when it is
// false the call would take it below reserved.
func (e *Insufficient) Negative() bool { return int64(e.OnHand)+e.Delta < 0 }

// TooLarge is the error of an Apply that would take a variant's on_hand above
// what the column holds (math.MaxInt32), at the end or while the movements are
// being applied. Nothing was written.
type TooLarge struct {
	VariantID uuid.UUID
}

func (e *TooLarge) Error() string {
	return fmt.Sprintf("stock: variant %s would have more than %d on hand", e.VariantID, math.MaxInt32)
}

// Statements of Apply. Each is limited to the one branch of $1.
const (
	// A missing level is created at 0, so there is a row to lock.
	sqlCreateLevels = `insert into stock_levels (branch_id, variant_id)
select $1, unnest($2::uuid[]) on conflict do nothing`

	// The lock: ascending variant_id, the project-wide order.
	sqlLockLevels = `select id, variant_id, on_hand, reserved, version, updated_at
from stock_levels where branch_id = $1 and variant_id = any($2::uuid[])
order by variant_id for update`

	sqlInsertMovements = `insert into stock_movements (id, branch_id, variant_id, delta, reason, order_id, purchase_order_id, staff_id, note)
select e.id, $1, e.variant_id, e.delta, e.reason, e.order_id, e.purchase_order_id, $2, e.note
from unnest($3::uuid[], $4::uuid[], $5::int[], $6::text[], $7::uuid[], $8::uuid[], $9::text[])
     with ordinality as e(id, variant_id, delta, reason, order_id, purchase_order_id, note, ord)
order by e.delta < 0, e.ord`

	sqlReadLevels = `select id, variant_id, on_hand, reserved, version, updated_at
from stock_levels where branch_id = $1 and variant_id = any($2::uuid[]) order by variant_id`
)

// Apply writes entries to the ledger of the scope's branch, inside tx, and
// returns the levels of the variants it touched in ascending variant_id order.
// It is the only code that inserts into stock_movements; the level of each
// variant is moved by a database trigger, so a level always equals the sum of
// its movements.
//
// Lock order, project-wide: a caller that needs a document number locks the
// document_counters row before calling Apply, which then locks the stock
// levels in ascending variant_id. Nothing is locked after Apply.
//
// A call that would leave a variant below zero, or below its reserved stock,
// returns *Insufficient and writes nothing; one that would take a variant's
// on_hand above math.MaxInt32 returns *TooLarge and writes nothing. The check
// is on the sum of the entries of each variant, so the movements are inserted
// with the positive deltas first (then the negative ones, each in entry
// order): no level in between is lower than min(start, end) of the call, and
// [-5, +10] on an empty level succeeds. The ids are still UUIDv7 in entry
// order, and the order of the returned levels does not change. An empty list, a zero delta, more
// than 500 entries and the zero Scope are programming errors (500): the
// handler checks what a user sent before it gets here.
func Apply(ctx context.Context, tx pgx.Tx, scope tenant.Scope, entries []Entry) ([]Level, error) {
	if !scope.Valid() || scope.StaffID() == uuid.Nil {
		return nil, httpx.Internal(errors.New("stock: Apply without a tenant scope"))
	}
	if len(entries) == 0 || len(entries) > maxEntries {
		return nil, httpx.Internal(fmt.Errorf("stock: Apply with %d entries", len(entries)))
	}
	branch := scope.BranchID()
	sums, ups := map[uuid.UUID]int64{}, map[uuid.UUID]int64{}
	for _, e := range entries {
		if e.Delta == 0 {
			return nil, httpx.Internal(errors.New("stock: Apply with a zero delta"))
		}
		sums[e.VariantID] += int64(e.Delta)
		if e.Delta > 0 {
			ups[e.VariantID] += int64(e.Delta)
		}
	}
	variants := make([]uuid.UUID, 0, len(sums))
	for id := range sums {
		variants = append(variants, id)
	}
	slices.SortFunc(variants, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })

	if _, err := tx.Exec(ctx, sqlCreateLevels, branch, variants); err != nil {
		return nil, err
	}
	locked, err := readLevels(ctx, tx, sqlLockLevels, branch, variants)
	if err != nil {
		return nil, err
	}
	for _, l := range locked {
		sum := sums[l.VariantID]
		if int64(l.OnHand)+sum < int64(l.Reserved) || int64(l.OnHand)+sum < 0 {
			return nil, &Insufficient{VariantID: l.VariantID, OnHand: l.OnHand, Reserved: l.Reserved, Delta: sum}
		}
		// The positive deltas go in first, so the peak is on_hand plus all of them.
		if int64(l.OnHand)+ups[l.VariantID] > math.MaxInt32 {
			return nil, &TooLarge{VariantID: l.VariantID}
		}
	}

	n := len(entries)
	ids, variantIDs, deltas, reasons := make([]uuid.UUID, n), make([]uuid.UUID, n), make([]int32, n), make([]string, n)
	orders, pos, notes := make([]pgtype.UUID, n), make([]pgtype.UUID, n), make([]pgtype.Text, n)
	for i, e := range entries {
		id := e.ID
		if id == uuid.Nil {
			var err error
			if id, err = uuid.NewV7(); err != nil {
				return nil, httpx.Internal(err)
			}
		}
		ids[i], variantIDs[i], deltas[i], reasons[i] = id, e.VariantID, e.Delta, e.Reason
		orders[i] = pgtype.UUID{Bytes: e.OrderID.UUID, Valid: e.OrderID.Valid}
		pos[i] = pgtype.UUID{Bytes: e.PurchaseOrderID.UUID, Valid: e.PurchaseOrderID.Valid}
		notes[i] = pgtype.Text{String: e.Note, Valid: e.Note != ""}
	}
	if _, err := tx.Exec(ctx, sqlInsertMovements, branch, scope.StaffID(), ids, variantIDs, deltas, reasons, orders, pos, notes); err != nil {
		return nil, err
	}
	return readLevels(ctx, tx, sqlReadLevels, branch, variants)
}

func readLevels(ctx context.Context, tx pgx.Tx, sql string, branch uuid.UUID, variants []uuid.UUID) ([]Level, error) {
	rows, err := tx.Query(ctx, sql, branch, variants)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Level])
}
