// Package suppliers serves /api/v1/suppliers: the first resource, written out
// plainly so later resources can copy it. Suppliers are global (no branch).
package suppliers

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/listquery"
)

const basePath = "/api/v1/suppliers"

const (
	maxNameChars  = 200
	maxPhoneChars = 50
	maxEmailChars = 254
)

// resource is the allowlist of the list endpoint. Every field is filterable
// and sortable only as declared here.
var resource = listquery.Resource{
	Fields: map[string]listquery.Field{
		"name":       {Column: "s.name", Type: listquery.Text, Sortable: true},
		"phone":      {Column: "s.phone", Type: listquery.Text},
		"email":      {Column: "s.email", Type: listquery.Text, Sortable: true},
		"created_at": {Column: "s.created_at", Type: listquery.Time, Sortable: true},
		"updated_at": {Column: "s.updated_at", Type: listquery.Time, Sortable: true},
	},
	DefaultSort: []listquery.Sort{{Field: "name"}},
	IDColumn:    "s.id",
	AllowPage:   true,
}

// The columns of dbgen.Supplier, in its field order, for scanning a list row.
const listColumns = "s.id, s.created_at, s.updated_at, s.version, s.name, s.phone, s.email"

// Handler serves the suppliers routes.
type Handler struct {
	pool *pgxpool.Pool
	log  *slog.Logger
}

// New returns a Handler. pool and log must not be nil.
func New(pool *pgxpool.Pool, log *slog.Logger) *Handler {
	return &Handler{pool: pool, log: log}
}

// Register adds the routes to r, which must come from httpx.Router.WithGuard:
// each route names the permission it needs.
func (h *Handler) Register(r *httpx.Router) {
	route := func(method, path string, access httpx.Access, fn httpx.HandlerFunc) {
		r.Handle(method, path, access, httpx.Handle(h.log, fn))
	}
	route(http.MethodGet, basePath, httpx.Require("suppliers:list"), h.list)
	route(http.MethodPost, basePath, httpx.Require("suppliers:create"), h.create)
	route(http.MethodGet, basePath+"/{id}", httpx.Require("suppliers:show"), h.get)
	route(http.MethodPatch, basePath+"/{id}", httpx.Require("suppliers:edit"), h.update)
	route(http.MethodDelete, basePath+"/{id}", httpx.Require("suppliers:delete"), h.delete)
}

// supplier is the representation in the `data` of every response.
type supplier struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Phone     *string   `json:"phone"`
	Email     *string   `json:"email"`
	Version   int32     `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func represent(s dbgen.Supplier) supplier {
	return supplier{
		ID:        s.ID,
		Name:      s.Name,
		Phone:     textPtr(s.Phone),
		Email:     textPtr(s.Email),
		Version:   s.Version,
		CreatedAt: s.CreatedAt.UTC(),
		UpdatedAt: s.UpdatedAt.UTC(),
	}
}

func textPtr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func text(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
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

// list answers `GET /suppliers`: a page with a total, or `?ids=` (many mode).
func (h *Handler) list(w http.ResponseWriter, r *http.Request) error {
	q, err := listquery.Parse(r.URL.Query(), resource)
	if err != nil {
		return err
	}
	ctx := r.Context()
	// Suppliers are global: no base condition.
	sql, args, err := q.Select(listColumns, "suppliers s", listquery.Cond{})
	if err != nil {
		return err
	}
	rows, err := h.pool.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dbgen.Supplier])
	if err != nil {
		return err
	}
	data := make([]supplier, len(found))
	for i, s := range found {
		data[i] = represent(s)
	}
	if q.Mode == listquery.ModeMany {
		httpx.WriteMany(w, data)
		return nil
	}
	countSQL, countArgs, err := q.Count("suppliers s", listquery.Cond{})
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
	row, err := dbgen.New(h.pool).GetSupplier(r.Context(), id)
	if err != nil {
		return err // pgx.ErrNoRows is the 404
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": represent(row)})
	return nil
}

type createBody struct {
	Name  string  `json:"name"`
	Phone *string `json:"phone"`
	Email *string `json:"email"`
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) error {
	var body createBody
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator()
	name := checkName(v, body.Name)
	phone := checkPhone(v, body.Phone)
	email := checkEmail(v, body.Email)
	if err := v.Err(); err != nil {
		return err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return httpx.Internal(err)
	}
	row, err := dbgen.New(h.pool).InsertSupplier(r.Context(), dbgen.InsertSupplierParams{
		ID: id, Name: name, Phone: text(phone), Email: text(email),
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"data": represent(row)})
	return nil
}

// optionalString tells an absent JSON field from `null` from a value, which a
// plain *string cannot.
type optionalString struct {
	set   bool
	value *string
}

func (o *optionalString) UnmarshalJSON(b []byte) error {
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

type updateBody struct {
	Version *int32         `json:"version"`
	Name    optionalString `json:"name"`
	Phone   optionalString `json:"phone"`
	Email   optionalString `json:"email"`
}

// update is a partial update with optimistic locking: an absent field is left
// alone, `null` clears phone or email, and `version` must be the one the
// client read.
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
	params := dbgen.UpdateSupplierParams{ID: id, SetPhone: body.Phone.set, SetEmail: body.Email.set}
	if body.Name.set {
		if body.Name.value == nil {
			v.Add("name", "is required") // name cannot be cleared
		} else if name := checkName(v, *body.Name.value); name != "" {
			params.Name = pgtype.Text{String: name, Valid: true}
		}
	}
	if body.Phone.set {
		params.Phone = text(checkPhone(v, body.Phone.value))
	}
	if body.Email.set {
		params.Email = text(checkEmail(v, body.Email.value))
	}
	if err := v.Err(); err != nil {
		return err
	}
	params.Version = *body.Version

	var row dbgen.Supplier
	err = pgx.BeginFunc(r.Context(), h.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		var err error
		row, err = q.UpdateSupplier(r.Context(), params)
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// No row: a stale version or an unknown id. Only now look.
		exists, err := q.SupplierExists(r.Context(), id)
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

// delete removes the row and returns it. The foreign key from purchase orders
// is `on delete restrict`: a supplier in use fails with SQLSTATE 23001, which
// httpx answers as 409 `record is in use`. No version is needed (spec 5.1).
func (h *Handler) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	row, err := dbgen.New(h.pool).DeleteSupplier(r.Context(), id)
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
		v.Add("name", msgInvalidChar)
		return ""
	}
	v.Required("name", name)
	v.Check(utf8.RuneCountInString(name) <= maxNameChars, "name", "must be at most 200 characters")
	return name
}

const msgInvalidChar = "contains an invalid character"

// hasControl is true when s holds a control character (U+0000 to U+001F or
// U+007F). PostgreSQL cannot store NUL in text (SQLSTATE 22021), and none of
// the others belongs in a name, phone or email, so they are refused with a
// 422 before any SQL runs.
func hasControl(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0
}

// checkPhone returns the phone to store: nil for absent, null or blank.
func checkPhone(v *httpx.Validator, raw *string) *string {
	if raw == nil {
		return nil
	}
	phone := strings.TrimSpace(*raw)
	if phone == "" {
		return nil
	}
	if hasControl(phone) {
		v.Add("phone", msgInvalidChar)
		return &phone
	}
	v.Check(utf8.RuneCountInString(phone) <= maxPhoneChars, "phone", "must be at most 50 characters")
	v.Check(strings.IndexFunc(phone, notPhoneRune) < 0 && strings.IndexFunc(phone, isDigit) >= 0, "phone", "must be a phone number")
	return &phone
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

// notPhoneRune is true for anything but digits, spaces and + - ( ). A phone
// also needs at least one digit (checked by the caller).
func notPhoneRune(r rune) bool {
	switch r {
	case ' ', '+', '-', '(', ')':
		return false
	}
	return !isDigit(r)
}

// checkEmail returns the email to store, lower-cased: nil for absent, null or
// blank. The only rule is the shape: one @ with text on both sides and no
// white space; the address is not verified.
func checkEmail(v *httpx.Validator, raw *string) *string {
	if raw == nil {
		return nil
	}
	email := strings.ToLower(strings.TrimSpace(*raw))
	if email == "" {
		return nil
	}
	if hasControl(email) {
		v.Add("email", msgInvalidChar)
		return &email
	}
	local, domain, found := strings.Cut(email, "@")
	ok := found && local != "" && domain != "" &&
		!strings.Contains(domain, "@") &&
		strings.IndexFunc(email, unicode.IsSpace) < 0 &&
		utf8.RuneCountInString(email) <= maxEmailChars
	v.Check(ok, "email", "must be a valid email address")
	return &email
}
