package products

// The bulk routes (spec 5.1): POST, PATCH and DELETE /products/bulk. Each
// request is one transaction and is all-or-nothing: any refusal rolls
// everything back and names every offending entry by its position
// (`items.<i>.<field>` or `ids.<i>`). At most 500 entries, and a body of at
// most 4 MiB.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

const (
	maxBulk = 500
	// bulkBodyBytes is the body limit of the bulk routes: the decoder's 1 MiB
	// is too small for 500 products with variants.
	bulkBodyBytes = 4 << 20

	// Hundredths of a percent: price_percent runs from -99 to 1000 with at
	// most two decimals.
	minPercent = -9900
	maxPercent = 100000

	// bulkReadTimeout is how long the body of a bulk request may take to arrive.
	bulkReadTimeout = time.Minute

	sqlstateRestrict = "23001"
)

// percentPattern is a plain decimal number with at most two decimals.
var percentPattern = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]{1,2})?$`)

// checkCount refuses an empty or too long list before any SQL runs.
func checkCount(field string, n int) error {
	switch {
	case n < 1:
		return httpx.Validation(map[string][]string{field: {"is required"}})
	case n > maxBulk:
		return httpx.Validation(map[string][]string{field: {"must have at most 500 items"}})
	}
	return nil
}

// readBulk decodes the body of a bulk route. The whole body must arrive within
// bulkReadTimeout (the server-wide limit is shorter than a 4 MiB body may need);
// one that does not is a 408.
func (h *Handler) readBulk(w http.ResponseWriter, r *http.Request, dst any) error {
	if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(h.readTimeout)); err != nil {
		return httpx.Internal(err)
	}
	return httpx.DecodeJSONLimit(w, r, dst, bulkBodyBytes)
}

func indexKey(field string, i int) string { return field + "." + strconv.Itoa(i) }

// fieldsOf returns the field errors of a Validator.Err result.
func fieldsOf(err error) map[string][]string {
	var e *httpx.Error
	if errors.As(err, &e) {
		return e.Fields
	}
	return nil
}

// addUnder records fields on v with prefix put in front of every key.
func addUnder(v *httpx.Validator, prefix string, fields map[string][]string) {
	for k, msgs := range fields {
		for _, m := range msgs {
			v.Add(prefix+"."+k, m)
		}
	}
}

// readMany reads the products and their variants in two statements and
// returns them in the order of ids.
func readMany(ctx context.Context, q *dbgen.Queries, ids []uuid.UUID, showCost bool) ([]detail, error) {
	rows, err := q.GetProductsByIDs(ctx, ids)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	variantRows, err := q.ListVariantsByProductIDs(ctx, ids)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	variants := map[uuid.UUID][]variant{}
	for _, v := range variantRows {
		variants[v.ProductID] = append(variants[v.ProductID], variant{ID: v.ID, SKU: v.Sku, Name: v.Name, PriceDelta: v.PriceDelta, Version: v.Version})
	}
	byID := make(map[uuid.UUID]dbgen.GetProductsByIDsRow, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	out := make([]detail, len(ids))
	for i, id := range ids {
		row, ok := byID[id]
		if !ok {
			return nil, httpx.Internal(errors.New("bulk: product vanished inside its transaction"))
		}
		vs := variants[id]
		if vs == nil {
			vs = []variant{}
		}
		out[i] = detail{
			product: representRow(listRow{
				ID: row.ID, SKU: row.Sku, Name: row.Name, Status: row.Status, Price: row.Price, CostPrice: row.CostPrice,
				CategoryID: row.CategoryID, CategoryName: row.CategoryName, VariantCount: int32(len(vs)),
				Version: row.Version, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, ImageID: row.ImageUploadID,
			}, showCost),
			Variants: vs,
		}
	}
	return out, nil
}

// inSavepoint runs fn in a savepoint of tx: a failure is rolled back to it,
// so the transaction stays usable and the caller can go on to the next entry.
func inSavepoint(ctx context.Context, tx pgx.Tx, fn func(q *dbgen.Queries) error) error {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return httpx.Internal(err)
	}
	if err := fn(dbgen.New(sp)); err != nil {
		if rerr := sp.Rollback(ctx); rerr != nil {
			return httpx.Internal(errors.Join(err, rerr))
		}
		return err
	}
	if err := sp.Commit(ctx); err != nil {
		return httpx.Internal(err)
	}
	return nil
}

// parseIDs parses `ids` into uuids. An entry that is not a canonical uuid is
// `is not valid` and one seen before is `is repeated`; both are recorded on
// ids.<i>.
func parseIDs(v *httpx.Validator, raw []string) []uuid.UUID {
	out := make([]uuid.UUID, len(raw))
	seen := map[uuid.UUID]bool{}
	for i, s := range raw {
		id, err := uuid.Parse(s)
		switch {
		case err != nil || len(s) != 36:
			v.Add(indexKey("ids", i), "is not valid")
		case seen[id]:
			v.Add(indexKey("ids", i), "is repeated")
		default:
			seen[id] = true
			out[i] = id
		}
	}
	return out
}

type bulkCreateBody struct {
	Items []createBody `json:"items"`
}

// bulkCreate creates every item exactly as POST /products would. The items
// are all validated before the first insert; each is then inserted inside a
// savepoint so that every entry the database refuses (a taken SKU, a missing
// category or image) is found and reported, not only the first.
func (h *Handler) bulkCreate(w http.ResponseWriter, r *http.Request) error {
	showCost := canSeeCost(r.Context())
	var body bulkCreateBody
	if err := h.readBulk(w, r, &body); err != nil {
		return err
	}
	if err := checkCount("items", len(body.Items)); err != nil {
		return err
	}
	v := httpx.NewValidator()
	items := make([]cleanProduct, len(body.Items))
	productSKUs := map[string]bool{}
	variantSKUs := map[string]int{} // SKU to the item that holds it
	for i, in := range body.Items {
		iv := httpx.NewValidator()
		items[i] = cleanCreate(iv, in, showCost)
		addUnder(v, indexKey("items", i), fieldsOf(iv.Err()))
		if sku := items[i].sku; sku != "" {
			if productSKUs[sku] {
				v.Add(indexKey("items", i)+".sku", "already exists")
			}
			productSKUs[sku] = true
		}
		for j, cv := range items[i].variants {
			if cv.sku == "" {
				continue
			}
			// A repeat inside one item is already refused by checkVariants.
			if first, ok := variantSKUs[cv.sku]; ok && first != i {
				v.Add(indexKey("items", i)+"."+variantKey(j, "sku"), "already exists")
			} else if !ok {
				variantSKUs[cv.sku] = i
			}
		}
	}
	if err := v.Err(); err != nil {
		return err
	}
	ids := make([]uuid.UUID, len(items))
	for i := range ids {
		id, err := uuid.NewV7()
		if err != nil {
			return httpx.Internal(err)
		}
		ids[i] = id
	}

	ctx := r.Context()
	var out []detail
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		refused := map[string][]string{}
		for i, c := range items {
			err := inSavepoint(ctx, tx, func(q *dbgen.Queries) error { return insertProduct(ctx, q, ids[i], c) })
			if err == nil {
				continue
			}
			fields, ok := bulkInsertRefusal(ctx, dbgen.New(tx), i, c, err)
			if !ok {
				return err
			}
			for k, msgs := range fields {
				refused[k] = append(refused[k], msgs...)
			}
		}
		if len(refused) > 0 {
			return httpx.Validation(refused)
		}
		var err error
		out, err = readMany(ctx, dbgen.New(tx), ids, showCost)
		return err
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string][]detail{"data": out})
	return nil
}

// insertProduct writes one product and its variants.
func insertProduct(ctx context.Context, q *dbgen.Queries, id uuid.UUID, c cleanProduct) error {
	if _, err := q.InsertProduct(ctx, dbgen.InsertProductParams{
		ID: id, Sku: c.sku, Name: c.name, CategoryID: c.categoryID, Status: c.status, Price: c.price, CostPrice: c.cost, ImageUploadID: c.image,
	}); err != nil {
		return err
	}
	for _, cv := range c.variants {
		vid, err := uuid.NewV7()
		if err != nil {
			return httpx.Internal(err)
		}
		if err := q.InsertProductVariant(ctx, dbgen.InsertProductVariantParams{
			ID: vid, ProductID: id, Sku: cv.sku, Name: cv.name, PriceDelta: cv.delta,
		}); err != nil {
			return err
		}
	}
	return nil
}

// bulkInsertRefusal turns a constraint violation of item i into field errors
// keyed `items.<i>.<field>`. ok is false when err is not one the request can
// cause. q runs in the transaction, whose failed savepoint is already undone.
func bulkInsertRefusal(ctx context.Context, q *dbgen.Queries, i int, c cleanProduct, err error) (map[string][]string, bool) {
	prefix := indexKey("items", i)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == variantSKUKey {
		skus := make([]string, len(c.variants))
		for j, cv := range c.variants {
			skus[j] = cv.sku
		}
		held, qerr := q.VariantsBySku(ctx, skus)
		if qerr != nil {
			return nil, false
		}
		fields := map[string][]string{}
		for j, cv := range c.variants {
			if slices.ContainsFunc(held, func(row dbgen.VariantsBySkuRow) bool { return row.Sku == cv.sku }) {
				fields[prefix+"."+variantKey(j, "sku")] = []string{"already exists"}
			}
		}
		if len(fields) == 0 { // the holder went away; name the list
			fields[prefix+".variants"] = []string{"already exists"}
		}
		return fields, true
	}
	fields := fieldsOf(httpx.MapConstraint(err, constraints))
	if fields == nil {
		return nil, false
	}
	out := make(map[string][]string, len(fields))
	for k, msgs := range fields {
		out[prefix+"."+k] = msgs
	}
	return out, true
}

type bulkVariables struct {
	Status       optional[string]          `json:"status"`
	Price        optional[int64]           `json:"price"`
	PricePercent optional[json.RawMessage] `json:"price_percent"`
}

type bulkUpdateBody struct {
	IDs       []string      `json:"ids"`
	Variables bulkVariables `json:"variables"`
}

// parsePercent returns hundredths of a percent. ok is false when it was refused
// (recorded on v).
func parsePercent(v *httpx.Validator, raw json.RawMessage) (int64, bool) {
	const field = "variables.price_percent"
	s := string(raw)
	if !percentPattern.MatchString(s) {
		v.Add(field, "must be a number with at most two decimals")
		return 0, false
	}
	whole, frac, _ := strings.Cut(s, ".")
	// Five digits cover the whole range; more is out of it, and cannot overflow.
	if len(strings.TrimPrefix(whole, "-")) > 5 {
		v.Add(field, "must be between -99 and 1000")
		return 0, false
	}
	n, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		v.Add(field, "must be a number with at most two decimals")
		return 0, false
	}
	f, _ := strconv.ParseInt((frac + "00")[:2], 10, 64)
	hundredths := n * 100
	if strings.HasPrefix(whole, "-") {
		hundredths -= f
	} else {
		hundredths += f
	}
	if hundredths < minPercent || hundredths > maxPercent {
		v.Add(field, "must be between -99 and 1000")
		return 0, false
	}
	return hundredths, true
}

// bulkUpdate changes status, price or price by a percentage of every listed
// product. No version is sent; every listed product's version moves on, a
// product whose values do not change included.
func (h *Handler) bulkUpdate(w http.ResponseWriter, r *http.Request) error {
	showCost := canSeeCost(r.Context())
	var body bulkUpdateBody
	if err := h.readBulk(w, r, &body); err != nil {
		return err
	}
	if err := checkCount("ids", len(body.IDs)); err != nil {
		return err
	}
	v := httpx.NewValidator()
	ids := parseIDs(v, body.IDs)
	vars := body.Variables
	params := dbgen.CheckBulkPriceParams{MaxPrice: maxMoney, Ids: ids}
	var status pgtype.Text
	if !vars.Status.set && !vars.Price.set && !vars.PricePercent.set {
		v.Add("variables", "is required")
	}
	if vars.Status.set {
		if vars.Status.null || !slices.Contains(statuses, vars.Status.value) {
			v.Add("variables.status", "must be draft, active or archived")
		} else {
			status = pgtype.Text{String: vars.Status.value, Valid: true}
		}
	}
	if vars.Price.set {
		if vars.Price.null {
			v.Add("variables.price", "is required")
		} else {
			params.Price = pgtype.Int8{Int64: checkMoney(v, "variables.price", vars.Price.value), Valid: true}
		}
	}
	if vars.PricePercent.set {
		switch {
		case vars.PricePercent.null:
			v.Add("variables.price_percent", "is required")
		case vars.Price.set:
			v.Add("variables.price_percent", "cannot be combined with price")
		default:
			if pct, ok := parsePercent(v, vars.PricePercent.value); ok {
				params.PricePercent = pgtype.Int8{Int64: pct, Valid: true}
			}
		}
	}
	if err := v.Err(); err != nil {
		return err
	}

	ctx := r.Context()
	var out []detail
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		// Locked in ascending id order, whatever the order of the request.
		locked, err := q.LockProductsForBulkUpdate(ctx, ids)
		if err != nil {
			return err
		}
		exists := make(map[uuid.UUID]bool, len(locked))
		for _, id := range locked {
			exists[id] = true
		}
		// Read only now, with the locks held: a variant changed by a
		// transaction this one waited for is seen.
		rows, err := q.CheckBulkPrice(ctx, params)
		if err != nil {
			return err
		}
		found := make(map[uuid.UUID]dbgen.CheckBulkPriceRow, len(rows))
		for _, row := range rows {
			found[row.ID] = row
		}
		refused := httpx.NewValidator()
		for i, id := range ids {
			row, ok := found[id]
			switch {
			case !exists[id] || !ok:
				refused.Add(indexKey("ids", i), "does not exist")
			case row.TooLarge:
				refused.Add(indexKey("ids", i), "price is too large")
			case row.VariantNegative:
				refused.Add(indexKey("ids", i), msgNegativePrice)
			}
		}
		if err := refused.Err(); err != nil {
			return err
		}
		if err := q.BulkUpdateProducts(ctx, dbgen.BulkUpdateProductsParams{
			Status: status, Price: params.Price, PricePercent: params.PricePercent, Ids: ids,
		}); err != nil {
			return err
		}
		out, err = readMany(ctx, q, ids, showCost)
		return err
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string][]detail{"data": out})
	return nil
}

type bulkDeleteBody struct {
	IDs []string `json:"ids"`
}

// bulkDelete deletes draft products that have no stock or order history. Which
// have history is found by deleting each inside a savepoint and catching the
// restrict violation of the variants' keys; the refusals of every entry are
// collected, then the whole transaction is rolled back if there is any.
func (h *Handler) bulkDelete(w http.ResponseWriter, r *http.Request) error {
	showCost := canSeeCost(r.Context())
	var body bulkDeleteBody
	if err := h.readBulk(w, r, &body); err != nil {
		return err
	}
	if err := checkCount("ids", len(body.IDs)); err != nil {
		return err
	}
	v := httpx.NewValidator()
	ids := parseIDs(v, body.IDs)
	if err := v.Err(); err != nil {
		return err
	}
	position := make(map[uuid.UUID]int, len(ids))
	for i, id := range ids {
		position[id] = i
	}

	ctx := r.Context()
	var out []detail
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		rows, err := q.LockProductStatuses(ctx, ids) // ascending id
		if err != nil {
			return err
		}
		refused := httpx.NewValidator()
		status := make(map[uuid.UUID]string, len(rows))
		var drafts []uuid.UUID
		for _, row := range rows {
			status[row.ID] = row.Status
			if row.Status == "draft" {
				drafts = append(drafts, row.ID)
			}
		}
		for i, id := range ids {
			switch s, ok := status[id]; {
			case !ok:
				refused.Add(indexKey("ids", i), "does not exist")
			case s != "draft":
				refused.Add(indexKey("ids", i), "is not a draft")
			}
		}
		// The response shows the products as they were before the delete.
		before, err := readMany(ctx, q, drafts, showCost)
		if err != nil {
			return err
		}
		byID := make(map[uuid.UUID]detail, len(drafts))
		for i, id := range drafts {
			byID[id] = before[i]
		}
		for _, id := range drafts {
			err := inSavepoint(ctx, tx, func(q *dbgen.Queries) error { return q.DeleteProduct(ctx, id) })
			var pg *pgconn.PgError
			switch {
			case err == nil:
			case errors.As(err, &pg) && pg.Code == sqlstateRestrict:
				refused.Add(indexKey("ids", position[id]), "has stock or order history")
			default:
				return err
			}
		}
		if err := refused.Err(); err != nil {
			return err
		}
		out = make([]detail, len(ids))
		for i, id := range ids {
			out[i] = byID[id]
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string][]detail{"data": out})
	return nil
}
