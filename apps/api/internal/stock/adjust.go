package stock

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

const adjustmentsPath = "/api/v1/stock-adjustments"

const (
	maxAdjustment = 1_000_000
	maxNoteChars  = 500
)

type adjustBody struct {
	VariantID string `json:"variant_id"`
	Delta     *int64 `json:"delta"`
	Note      string `json:"note"`
}

// adjustment is the `data` of a stock adjustment: the movement it wrote and
// the level as it is now.
type adjustment struct {
	Movement stockMovement `json:"movement"`
	Level    stockLevel    `json:"level"`
}

// adjust answers `POST /stock-adjustments`: one `adjustment` movement in the
// active branch, through Apply. The branch is the header's, never the body's.
func (h *Handler) adjust(w http.ResponseWriter, r *http.Request) error {
	sc, err := scope(r)
	if err != nil {
		return err
	}
	var body adjustBody
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator()
	variant, perr := uuid.Parse(body.VariantID)
	switch {
	case body.VariantID == "":
		v.Add("variant_id", "is required")
	case perr != nil || len(body.VariantID) != 36:
		v.Add("variant_id", "must be a UUID")
	}
	var delta int32
	switch {
	case body.Delta == nil:
		v.Add("delta", "is required")
	case *body.Delta == 0:
		v.Add("delta", "must not be zero")
	case *body.Delta > maxAdjustment || *body.Delta < -maxAdjustment:
		v.Add("delta", "is too large")
	default:
		delta = int32(*body.Delta)
	}
	note := strings.TrimSpace(body.Note)
	switch {
	case note == "":
		v.Add("note", "is required")
	case strings.ContainsRune(note, 0):
		v.Add("note", "contains an invalid character")
	case utf8.RuneCountInString(note) > maxNoteChars:
		v.Add("note", "must be at most 500 characters")
	}
	if err := v.Err(); err != nil {
		return err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return httpx.Internal(err)
	}

	var out adjustment
	err = pgx.BeginFunc(r.Context(), h.pool, func(tx pgx.Tx) error {
		levels, err := Apply(r.Context(), tx, sc, []Entry{{ID: id, VariantID: variant, Delta: delta, Reason: "adjustment", Note: note}})
		if err != nil {
			return err
		}
		q := dbgen.New(tx)
		movement, err := q.GetStockMovement(r.Context(), dbgen.GetStockMovementParams{ID: id, BranchID: sc.BranchID()})
		if err != nil {
			return httpx.Internal(err)
		}
		level, err := q.GetStockLevel(r.Context(), dbgen.GetStockLevelParams{ID: levels[0].ID, BranchID: sc.BranchID()})
		if err != nil {
			return httpx.Internal(err)
		}
		out = adjustment{Movement: representMovement(movement), Level: represent(level)}
		return nil
	})
	var short *Insufficient
	if errors.As(err, &short) {
		msg := "would go below reserved stock"
		if short.Negative() {
			msg = "would make stock negative"
		}
		return httpx.Validation(map[string][]string{"delta": {msg}})
	}
	var large *TooLarge
	if errors.As(err, &large) {
		return httpx.Validation(map[string][]string{"delta": {"would make stock too large"}})
	}
	if err != nil {
		return httpx.MapConstraint(err, httpx.ConstraintFields{
			"stock_levels_variant_id_fkey": {Field: "variant_id", Message: "does not exist"},
		})
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"data": out})
	return nil
}
