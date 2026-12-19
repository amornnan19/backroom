// Package products serves /api/v1/products: products with their variants,
// written and read as one document. Products are global (no branch).
//
// A product is created and updated together with its variants in one
// transaction. In an update, `variants` is the complete new set: an item with
// an `id` updates that variant, an item without one is inserted and a variant
// that is absent is deleted.
package products

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/access"
	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/listquery"
	"github.com/amornnan19/backroom/apps/api/internal/uploads"
)

const basePath = "/api/v1/products"

const (
	maxNameChars = 200
	maxSKUChars  = 64
	// maxMoney is the largest amount of satang a price, a cost price or a
	// price difference may hold: 999,999,999.99 baht.
	maxMoney    = 99_999_999_999
	maxVariants = 50
)

var statuses = []string{"draft", "active", "archived"}

// skuPattern is checked before the SKU is upper-cased, so a character that
// only becomes ASCII by case mapping (a dotless i, a long s) is refused.
var skuPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)

// resource is the allowlist of the list endpoint. Every field here is
// filterable and sortable only as declared.
//
// This is the resource of a caller with products:view_cost. A caller without
// it gets resourceNoCost: cost_price is not a field there, so filtering or
// sorting on it is the 422 an unknown field gets.
var resource = listquery.Resource{
	Fields: map[string]listquery.Field{
		"sku":           {Column: "p.sku", Type: listquery.Text, Sortable: true},
		"name":          {Column: "p.name", Type: listquery.Text, Sortable: true},
		"status":        {Column: "p.status", Type: listquery.Enum, Enum: statuses, Sortable: true},
		"price":         {Column: "p.price", Type: listquery.Money, Sortable: true},
		"cost_price":    {Column: "p.cost_price", Type: listquery.Money, Sortable: true},
		"category.id":   {Column: "p.category_id", Type: listquery.UUID},
		"category.name": {Column: "c.name", Type: listquery.Text, Sortable: true},
		"created_at":    {Column: "p.created_at", Type: listquery.Time, Sortable: true},
		"updated_at":    {Column: "p.updated_at", Type: listquery.Time, Sortable: true},
	},
	DefaultSort: []listquery.Sort{{Field: "name"}},
	IDColumn:    "p.id",
	AllowPage:   true,
}

var resourceNoCost = withoutCost(resource)

// withoutCost is r with the cost_price field removed.
func withoutCost(r listquery.Resource) listquery.Resource {
	fields := make(map[string]listquery.Field, len(r.Fields))
	for name, f := range r.Fields {
		if name != costField {
			fields[name] = f
		}
	}
	r.Fields = fields
	return r
}

// costField is the field that needs permViewCost.
const (
	costField    = "cost_price"
	permViewCost = "products:view_cost"
)

// canSeeCost reports whether the caller of the request holds
// products:view_cost (any active branch, read once by the guard). A request
// that did not pass the global guard holds nothing.
func canSeeCost(ctx context.Context) bool {
	held, ok := access.FromContext(ctx)
	return ok && held.Has(permViewCost)
}

// refuseCost records the 422 for a body that names cost_price when the caller
// may not.
func refuseCost(v *httpx.Validator, field string) { v.Add(field, "is not allowed") }

const listFrom = "products p join categories c on c.id = p.category_id"

// The columns of listRow, in its field order. variant_count is one correlated
// subquery in the same statement, so a page costs two queries however many
// rows it holds.
const listColumns = "p.id, p.sku, p.name, p.status, p.price, p.cost_price, p.category_id, c.name, " +
	"(select count(*) from product_variants v where v.product_id = p.id)::integer, " +
	"p.version, p.created_at, p.updated_at, p.image_upload_id"

type listRow struct {
	ID           uuid.UUID
	SKU          string
	Name         string
	Status       string
	Price        int64
	CostPrice    int64
	CategoryID   uuid.UUID
	CategoryName string
	VariantCount int32
	Version      int32
	CreatedAt    time.Time
	UpdatedAt    time.Time
	ImageID      uuid.NullUUID
}

// constraints maps the database constraints a request can break to a field.
// The variant SKU key is resolved to the offending item by mapWriteError;
// the entry here is its fallback.
var constraints = httpx.ConstraintFields{
	"products_sku_key":          {Field: "sku", Message: "already exists"},
	"products_category_id_fkey": {Field: "category_id", Message: "does not exist"},
	"product_variants_sku_key":  {Field: "variants", Message: "already exists"},
	// The upload is checked by the foreign key alone, never by a lookup first.
	"products_image_upload_id_fkey": {Field: "image_upload_id", Message: "does not exist"},
}

const variantSKUKey = "product_variants_sku_key"

// Handler serves the products routes.
type Handler struct {
	pool        *pgxpool.Pool
	log         *slog.Logger
	readTimeout time.Duration // bulkReadTimeout unless SetReadTimeout changed it
}

// New returns a Handler. pool and log must not be nil.
func New(pool *pgxpool.Pool, log *slog.Logger) *Handler {
	return &Handler{pool: pool, log: log, readTimeout: bulkReadTimeout}
}

// SetReadTimeout replaces how long the body of a bulk request may take to
// arrive. It is for tests.
func (h *Handler) SetReadTimeout(d time.Duration) { h.readTimeout = d }

// Register adds the routes to r, which must come from httpx.Router.WithGuard:
// each route names the permission it needs.
func (h *Handler) Register(r *httpx.Router) {
	route := func(method, path string, access httpx.Access, fn httpx.HandlerFunc) {
		r.Handle(method, path, access, httpx.Handle(h.log, fn))
	}
	// cost_price is a field-level rule: see canSeeCost.
	route(http.MethodGet, basePath, httpx.Require("products:list"), h.list)
	route(http.MethodPost, basePath, httpx.Require("products:create"), h.create)
	// The literal path wins over {id}, so `bulk` is never read as an id.
	route(http.MethodPost, basePath+"/bulk", httpx.Require("products:create"), h.bulkCreate)
	route(http.MethodPatch, basePath+"/bulk", httpx.Require("products:edit"), h.bulkUpdate)
	route(http.MethodDelete, basePath+"/bulk", httpx.Require("products:delete"), h.bulkDelete)
	route(http.MethodGet, basePath+"/{id}", httpx.Require("products:show"), h.get)
	route(http.MethodPatch, basePath+"/{id}", httpx.Require("products:edit"), h.update)
	route(http.MethodDelete, basePath+"/{id}", httpx.Require("products:delete"), h.delete)
}

type categoryRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// imageRef is the image of a product: the upload's id and where to read it.
type imageRef struct {
	ID  uuid.UUID `json:"id"`
	URL string    `json:"url"`
}

// product is the representation of a list row; detail adds the variants.
type product struct {
	ID           uuid.UUID   `json:"id"`
	SKU          string      `json:"sku"`
	Name         string      `json:"name"`
	Status       string      `json:"status"`
	Price        int64       `json:"price"`
	CostPrice    *int64      `json:"cost_price,omitempty"` // nil without products:view_cost: the key is absent
	Category     categoryRef `json:"category"`
	Image        *imageRef   `json:"image"`
	VariantCount int32       `json:"variant_count"`
	Version      int32       `json:"version"`
	CreatedAt    time.Time   `json:"created_at"`
	UpdatedAt    time.Time   `json:"updated_at"`
}

type variant struct {
	ID         uuid.UUID `json:"id"`
	SKU        string    `json:"sku"`
	Name       string    `json:"name"`
	PriceDelta int64     `json:"price_delta"`
	Version    int32     `json:"version"`
}

type detail struct {
	product
	Variants []variant `json:"variants"`
}

// representRow shapes a row; the cost price is left out unless showCost.
func representRow(r listRow, showCost bool) product {
	var image *imageRef
	if r.ImageID.Valid {
		image = &imageRef{ID: r.ImageID.UUID, URL: uploads.ContentURL(r.ImageID.UUID)}
	}
	p := product{
		Image: image,
		ID:    r.ID, SKU: r.SKU, Name: r.Name, Status: r.Status, Price: r.Price,
		Category:     categoryRef{ID: r.CategoryID, Name: r.CategoryName},
		VariantCount: r.VariantCount, Version: r.Version,
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
	if showCost {
		p.CostPrice = &r.CostPrice
	}
	return p
}

// readDetail reads the product and its variants. A missing product is
// pgx.ErrNoRows, which is the caller's to interpret.
func readDetail(ctx context.Context, q *dbgen.Queries, id uuid.UUID, showCost bool) (detail, error) {
	row, err := q.GetProduct(ctx, id)
	if err != nil {
		return detail{}, err
	}
	rows, err := q.ListProductVariants(ctx, id)
	if err != nil {
		return detail{}, httpx.Internal(err)
	}
	variants := make([]variant, len(rows))
	for i, v := range rows {
		variants[i] = variant{ID: v.ID, SKU: v.Sku, Name: v.Name, PriceDelta: v.PriceDelta, Version: v.Version}
	}
	return detail{
		product: representRow(listRow{
			ID: row.ID, SKU: row.Sku, Name: row.Name, Status: row.Status, Price: row.Price, CostPrice: row.CostPrice,
			CategoryID: row.CategoryID, CategoryName: row.CategoryName, VariantCount: int32(len(variants)),
			Version: row.Version, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, ImageID: row.ImageUploadID,
		}, showCost),
		Variants: variants,
	}, nil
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

// list answers `GET /products`: a page with a total, or `?ids=` (many mode).
func (h *Handler) list(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	showCost := canSeeCost(ctx)
	res := resourceNoCost
	if showCost {
		res = resource
	}
	q, err := listquery.Parse(r.URL.Query(), res)
	if err != nil {
		return err
	}
	// Products are global: no base condition.
	sql, args, err := q.Select(listColumns, listFrom, listquery.Cond{})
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
	data := make([]product, len(found))
	for i, row := range found {
		data[i] = representRow(row, showCost)
	}
	if q.Mode == listquery.ModeMany {
		httpx.WriteMany(w, data)
		return nil
	}
	countSQL, countArgs, err := q.Count(listFrom, listquery.Cond{})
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
	d, err := readDetail(r.Context(), dbgen.New(h.pool), id, canSeeCost(r.Context()))
	if err != nil {
		return err // pgx.ErrNoRows is the 404
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": d})
	return nil
}

// variantInput is one item of `variants`.
type variantInput struct {
	ID         *string `json:"id"`
	SKU        string  `json:"sku"`
	Name       string  `json:"name"`
	PriceDelta *int64  `json:"price_delta"`
}

// cleanVariant is a variant after validation.
type cleanVariant struct {
	id    uuid.UUID
	hasID bool
	sku   string
	name  string
	delta int64
}

type createBody struct {
	SKU        string  `json:"sku"`
	Name       string  `json:"name"`
	CategoryID string  `json:"category_id"`
	Status     *string `json:"status"`
	Price      *int64  `json:"price"`
	// CostPrice null and absent both mean 0; without products:view_cost the
	// key may not be present at all.
	CostPrice optional[int64] `json:"cost_price"`
	// ImageUploadID is optional; null and absent both mean no image.
	ImageUploadID *string        `json:"image_upload_id"`
	Variants      []variantInput `json:"variants"`
}

// cleanProduct is a create body after validation.
type cleanProduct struct {
	sku, name  string
	categoryID uuid.UUID
	status     string
	price      int64
	cost       int64
	image      uuid.NullUUID
	variants   []cleanVariant
}

// cleanCreate validates a create body, recording what is wrong on v under the
// field names of the single route.
func cleanCreate(v *httpx.Validator, body createBody, canCost bool) cleanProduct {
	var c cleanProduct
	c.sku = checkSKU(v, "sku", body.SKU)
	c.name = checkName(v, "name", body.Name)
	c.categoryID, _ = checkCategory(v, body.CategoryID)
	c.status = "draft"
	if body.Status != nil {
		c.status = checkStatus(v, *body.Status)
	}
	if body.Price == nil {
		v.Add("price", "is required")
	} else {
		c.price = checkMoney(v, "price", *body.Price)
	}
	switch {
	case !body.CostPrice.set:
	case !canCost:
		refuseCost(v, costField)
	case !body.CostPrice.null:
		c.cost = checkMoney(v, costField, body.CostPrice.value)
	}
	if body.ImageUploadID != nil {
		c.image = checkImage(v, *body.ImageUploadID)
	}
	c.variants = checkVariants(v, body.Variants, false)
	if body.Price != nil && !outOfRange(c.price) {
		checkDeltas(v, c.price, c.variants)
	}
	return c
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) error {
	var body createBody
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator()
	ctx := r.Context()
	showCost := canSeeCost(ctx)
	c := cleanCreate(v, body, showCost)
	if err := v.Err(); err != nil {
		return err
	}
	variants := c.variants
	id, err := uuid.NewV7()
	if err != nil {
		return httpx.Internal(err)
	}
	var out detail
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if _, err := q.InsertProduct(ctx, dbgen.InsertProductParams{
			ID: id, Sku: c.sku, Name: c.name, CategoryID: c.categoryID, Status: c.status, Price: c.price, CostPrice: c.cost, ImageUploadID: c.image,
		}); err != nil {
			return err
		}
		for i := range variants {
			vid, err := uuid.NewV7()
			if err != nil {
				return httpx.Internal(err)
			}
			variants[i].id = vid
			if err := q.InsertProductVariant(ctx, dbgen.InsertProductVariantParams{
				ID: vid, ProductID: id, Sku: variants[i].sku, Name: variants[i].name, PriceDelta: variants[i].delta,
			}); err != nil {
				return err
			}
		}
		var err error
		out, err = readDetail(ctx, q, id, showCost)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.Internal(err)
		}
		return err
	})
	if err != nil {
		return h.mapWriteError(ctx, err, variants)
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"data": out})
	return nil
}

// optional tells an absent JSON field from `null` from a value.
type optional[T any] struct {
	set   bool
	null  bool
	value T
}

func (o *optional[T]) UnmarshalJSON(b []byte) error {
	o.set = true
	if string(b) == "null" {
		o.null = true
		return nil
	}
	// The outer decoder refuses unknown fields; so must this one, or an
	// unknown key inside a variant would be dropped without a word.
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(&o.value)
}

type updateBody struct {
	Version    *int32           `json:"version"`
	SKU        optional[string] `json:"sku"`
	Name       optional[string] `json:"name"`
	CategoryID optional[string] `json:"category_id"`
	Status     optional[string] `json:"status"`
	Price      optional[int64]  `json:"price"`
	CostPrice  optional[int64]  `json:"cost_price"`
	// ImageUploadID is the one field that may be null: it removes the image.
	ImageUploadID optional[string]         `json:"image_upload_id"`
	Variants      optional[[]variantInput] `json:"variants"`
}

// update is a partial update with optimistic locking: an absent field is left
// alone, and `version` must be the one the client read. The versioned UPDATE
// of the product decides first; the variant rows are written only after it
// succeeded, and everything is one transaction.
func (h *Handler) update(w http.ResponseWriter, r *http.Request) error {
	showCost := canSeeCost(r.Context())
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
	params := dbgen.UpdateProductParams{ID: id}
	if body.SKU.set {
		if body.SKU.null {
			v.Add("sku", "is required")
		} else if sku := checkSKU(v, "sku", body.SKU.value); sku != "" {
			params.Sku = pgtype.Text{String: sku, Valid: true}
		}
	}
	if body.Name.set {
		if body.Name.null {
			v.Add("name", "is required")
		} else if name := checkName(v, "name", body.Name.value); name != "" {
			params.Name = pgtype.Text{String: name, Valid: true}
		}
	}
	if body.CategoryID.set {
		raw := body.CategoryID.value
		if body.CategoryID.null {
			raw = ""
		}
		if cid, ok := checkCategory(v, raw); ok {
			params.CategoryID = uuid.NullUUID{UUID: cid, Valid: true}
		}
	}
	if body.Status.set {
		raw := body.Status.value
		if body.Status.null {
			raw = ""
		}
		if status := checkStatus(v, raw); status != "" {
			params.Status = pgtype.Text{String: status, Valid: true}
		}
	}
	if body.Price.set {
		if body.Price.null {
			v.Add("price", "is required")
		} else {
			params.Price = pgtype.Int8{Int64: checkMoney(v, "price", body.Price.value), Valid: true}
		}
	}
	if body.CostPrice.set {
		switch {
		case !showCost:
			refuseCost(v, costField)
		case body.CostPrice.null:
			v.Add(costField, "is required")
		default:
			params.CostPrice = pgtype.Int8{Int64: checkMoney(v, costField, body.CostPrice.value), Valid: true}
		}
	}
	if body.ImageUploadID.set {
		params.SetImageUploadID = true
		if !body.ImageUploadID.null {
			params.ImageUploadID = checkImage(v, body.ImageUploadID.value)
		}
	}
	var variants []cleanVariant
	if body.Variants.set {
		variants = checkVariants(v, body.Variants.value, true)
	}
	if err := v.Err(); err != nil {
		return err
	}
	params.Version = *body.Version

	ctx := r.Context()
	var out detail
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		row, err := q.UpdateProduct(ctx, params)
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			// No row: a stale version or an unknown id. Only now look.
			exists, err := q.ProductExists(ctx, id)
			if err != nil {
				return httpx.Internal(err)
			}
			return httpx.UpdateOutcome(0, exists)
		}
		// The product update succeeded and holds the product row. What is
		// checked against the price in effect is checked now, and refused
		// before any variant row is written.
		if body.Variants.set {
			if err := h.writeVariants(ctx, q, id, row.Price, variants); err != nil {
				return err
			}
		} else if body.Price.set {
			negative, err := q.ProductHasNegativeVariantPrice(ctx, dbgen.ProductHasNegativeVariantPriceParams{ProductID: id, Price: row.Price})
			if err != nil {
				return httpx.Internal(err)
			}
			if negative {
				return httpx.Validation(map[string][]string{"price": {msgNegativePrice}})
			}
		}
		out, err = readDetail(ctx, q, id, showCost)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.Internal(err)
		}
		return err
	})
	if err != nil {
		return h.mapWriteError(ctx, err, variants)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": out})
	return nil
}

// writeVariants makes the product's variants equal to want. The existing rows
// are locked first in ascending id order (the project's lock order); a
// variant that is absent is deleted, one with an id is updated, one without
// is inserted, in that order, so a SKU freed by a delete can be reused in the
// same request. The kept variants whose SKU changes are parked on a
// placeholder first, so they can swap SKUs.
func (h *Handler) writeVariants(ctx context.Context, q *dbgen.Queries, productID uuid.UUID, price int64, want []cleanVariant) error {
	existing, err := q.LockProductVariants(ctx, productID)
	if err != nil {
		return httpx.Internal(err)
	}
	v := httpx.NewValidator()
	kept := map[uuid.UUID]bool{}
	for i, item := range want {
		if item.hasID {
			if !slices.Contains(existing, item.id) {
				v.Add(variantKey(i, "id"), "does not belong to this product")
				continue
			}
			kept[item.id] = true
		}
	}
	checkDeltas(v, price, want)
	if err := v.Err(); err != nil {
		return err
	}

	var gone []uuid.UUID
	for _, vid := range existing { // ascending
		if !kept[vid] {
			gone = append(gone, vid)
		}
	}
	if len(gone) > 0 {
		// A variant that stock or an order refers to is refused by its
		// restrict keys (SQLSTATE 23001, answered 409 `record is in use`).
		if err := q.DeleteProductVariants(ctx, dbgen.DeleteProductVariantsParams{ProductID: productID, Ids: gone}); err != nil {
			return err
		}
	}
	updates := make([]cleanVariant, 0, len(want))
	for _, item := range want {
		if item.hasID {
			updates = append(updates, item)
		}
	}
	slices.SortFunc(updates, func(a, b cleanVariant) int { return bytes.Compare(a.id[:], b.id[:]) })
	if len(updates) > 0 {
		// A SKU may move to another variant of this set (a swap, a chain), so
		// the rows that change SKU leave their old value first.
		ids := make([]uuid.UUID, len(updates))
		skus := make([]string, len(updates))
		for i, item := range updates {
			ids[i], skus[i] = item.id, item.sku
		}
		if err := q.ParkProductVariantSkus(ctx, dbgen.ParkProductVariantSkusParams{ProductID: productID, Ids: ids, Skus: skus}); err != nil {
			return err
		}
	}
	for _, item := range updates {
		if _, err := q.UpdateProductVariant(ctx, dbgen.UpdateProductVariantParams{
			ID: item.id, ProductID: productID, Sku: item.sku, Name: item.name, PriceDelta: item.delta,
		}); err != nil {
			return err
		}
	}
	for _, item := range want {
		if item.hasID {
			continue
		}
		vid, err := uuid.NewV7()
		if err != nil {
			return httpx.Internal(err)
		}
		if err := q.InsertProductVariant(ctx, dbgen.InsertProductVariantParams{
			ID: vid, ProductID: productID, Sku: item.sku, Name: item.name, PriceDelta: item.delta,
		}); err != nil {
			return err
		}
	}
	return nil
}

// delete removes a draft product and its variants and returns it. Any other
// status is a 409; a draft whose variants stock or an order refers to is a 409
// `record is in use` (their restrict keys refuse the cascade). No version is
// needed (spec 5.1).
func (h *Handler) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	showCost := canSeeCost(ctx)
	var out detail
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		status, err := q.LockProductStatus(ctx, id)
		if err != nil {
			return err // pgx.ErrNoRows is the 404
		}
		if status != "draft" {
			return httpx.Conflict("only draft products can be deleted")
		}
		out, err = readDetail(ctx, q, id, showCost)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.Internal(err)
		}
		if err != nil {
			return err
		}
		return q.DeleteProduct(ctx, id)
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": out})
	return nil
}

// mapWriteError turns the constraint violations a write can hit into 422s on
// their fields. A duplicate variant SKU is put on the submitted item that
// collides; the failed statement has aborted the transaction, so the lookup
// runs on the pool afterwards. When no item can be named it is `variants`.
func (h *Handler) mapWriteError(ctx context.Context, err error, variants []cleanVariant) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == variantSKUKey {
		if field := h.collidingVariant(ctx, variants); field != "" {
			return httpx.Validation(map[string][]string{field: {"already exists"}})
		}
	}
	return httpx.MapConstraint(err, constraints)
}

// collidingVariant is the key of the first submitted variant whose SKU is held
// by another variant row, or "" when none can be found. A row that the request
// itself renames is not a holder: its SKU is on its way to another value.
func (h *Handler) collidingVariant(ctx context.Context, variants []cleanVariant) string {
	skus := make([]string, len(variants))
	renamed := map[uuid.UUID]bool{}
	for i, item := range variants {
		skus[i] = item.sku
		if item.hasID {
			renamed[item.id] = true
		}
	}
	held, err := dbgen.New(h.pool).VariantsBySku(ctx, skus)
	if err != nil {
		return ""
	}
	for i, item := range variants {
		for _, row := range held {
			if row.Sku == item.sku && !renamed[row.ID] && (!item.hasID || row.ID != item.id) {
				return variantKey(i, "sku")
			}
		}
	}
	return ""
}

func variantKey(i int, field string) string {
	return "variants." + strconv.Itoa(i) + "." + field
}

const (
	msgInvalidChar   = "contains an invalid character"
	msgNegativePrice = "would make a variant price negative"
	msgNegativeDelta = "would make the variant price negative"
)

// checkSKU returns the SKU to store: trimmed and upper-cased. An empty result
// means it was refused.
func checkSKU(v *httpx.Validator, field, raw string) string {
	sku := strings.TrimSpace(raw)
	if sku == "" {
		v.Add(field, "is required")
		return ""
	}
	ok := true
	if utf8.RuneCountInString(sku) > maxSKUChars {
		v.Add(field, "must be at most 64 characters")
		ok = false
	}
	if !skuPattern.MatchString(sku) {
		v.Add(field, "may contain only letters, digits and hyphens")
		ok = false
	}
	if !ok {
		return ""
	}
	return strings.ToUpper(sku)
}

// checkName returns the trimmed name and records what is wrong with it. An
// empty result means the name was refused.
func checkName(v *httpx.Validator, field, raw string) string {
	name := strings.TrimSpace(raw)
	if hasControl(name) {
		v.Add(field, msgInvalidChar)
		return ""
	}
	if name == "" {
		v.Add(field, "is required")
		return ""
	}
	if utf8.RuneCountInString(name) > maxNameChars {
		v.Add(field, "must be at most 200 characters")
		return ""
	}
	return name
}

// hasControl is true when s holds a control character (U+0000 to U+001F or
// U+007F). PostgreSQL cannot store NUL in text (SQLSTATE 22021), and none of
// the others belongs in a name.
func hasControl(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0
}

// checkCategory returns the category id; ok is false when it was refused.
func checkCategory(v *httpx.Validator, raw string) (uuid.UUID, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		v.Add("category_id", "is required")
		return uuid.Nil, false
	}
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 {
		v.Add("category_id", "must be a valid id")
		return uuid.Nil, false
	}
	return id, true
}

// checkStatus returns the status, or "" when it was refused.
func checkStatus(v *httpx.Validator, raw string) string {
	if !slices.Contains(statuses, raw) {
		v.Add("status", "must be draft, active or archived")
		return ""
	}
	return raw
}

// checkImage returns the upload id of an image; it is not valid when the
// result is not Valid. That the upload exists is the foreign key's to say.
func checkImage(v *httpx.Validator, raw string) uuid.NullUUID {
	raw = strings.TrimSpace(raw)
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 {
		v.Add("image_upload_id", "is not valid")
		return uuid.NullUUID{}
	}
	return uuid.NullUUID{UUID: id, Valid: true}
}

func outOfRange(n int64) bool { return n < 0 || n > maxMoney }

// checkMoney records what is wrong with an amount of satang and returns it.
func checkMoney(v *httpx.Validator, field string, n int64) int64 {
	switch {
	case n < 0:
		v.Add(field, "must be 0 or more")
	case n > maxMoney:
		v.Add(field, "is too large")
	}
	return n
}

// checkVariants validates the items of `variants` (1 to 50) and returns them
// cleaned. An item may carry an id only when allowID is set (an update).
func checkVariants(v *httpx.Validator, in []variantInput, allowID bool) []cleanVariant {
	switch {
	case len(in) < 1:
		v.Add("variants", "must have at least one variant")
		return nil
	case len(in) > maxVariants:
		v.Add("variants", "must have at most 50 variants")
		return nil
	}
	out := make([]cleanVariant, len(in))
	skus := map[string]bool{}
	ids := map[uuid.UUID]bool{}
	for i, item := range in {
		c := &out[i]
		if item.ID != nil {
			key := variantKey(i, "id")
			switch id, err := uuid.Parse(*item.ID); {
			case !allowID:
				v.Add(key, "cannot be set when creating a product")
			case err != nil || len(*item.ID) != 36:
				v.Add(key, "must be a valid id")
			case ids[id]:
				v.Add(key, "is repeated")
			default:
				ids[id] = true
				c.id, c.hasID = id, true
			}
		}
		c.sku = checkSKU(v, variantKey(i, "sku"), item.SKU)
		if c.sku != "" {
			if skus[c.sku] {
				v.Add(variantKey(i, "sku"), "is repeated")
			}
			skus[c.sku] = true
		}
		c.name = checkName(v, variantKey(i, "name"), item.Name)
		if item.PriceDelta != nil {
			c.delta = *item.PriceDelta
			if c.delta > maxMoney || c.delta < -maxMoney {
				v.Add(variantKey(i, "price_delta"), "is too large")
			}
		}
	}
	return out
}

// checkDeltas refuses a variant whose price (price plus its difference) would
// be negative at the price in effect.
func checkDeltas(v *httpx.Validator, price int64, variants []cleanVariant) {
	for i, item := range variants {
		if item.delta <= maxMoney && item.delta >= -maxMoney && price+item.delta < 0 {
			v.Add(variantKey(i, "price_delta"), msgNegativeDelta)
		}
	}
}
