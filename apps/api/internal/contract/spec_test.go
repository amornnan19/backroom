// Package contract holds the tests that keep openapi.yaml and the code in
// agreement. It has no non-test code: the document is the product, the tests
// are the guard.
package contract

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/access"
	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/categories"
	"github.com/amornnan19/backroom/apps/api/internal/config"
	"github.com/amornnan19/backroom/apps/api/internal/httpserver"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/invitations"
	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/products"
	"github.com/amornnan19/backroom/apps/api/internal/roles"
	"github.com/amornnan19/backroom/apps/api/internal/staff"
	"github.com/amornnan19/backroom/apps/api/internal/stock"
	"github.com/amornnan19/backroom/apps/api/internal/suppliers"
	"github.com/amornnan19/backroom/apps/api/internal/tenant"
	"github.com/amornnan19/backroom/apps/api/internal/uploads"
)

func init() {
	// kin-openapi accepts format: uuid but does not check it unless told to.
	openapi3.DefineStringFormatValidator("uuid", openapi3.NewRegexpFormatValidator(openapi3.FormatOfStringForUUIDOfRFC9562))
}

// loadDoc loads and validates ../../openapi.yaml, the way a consumer would.
func loadDoc(t *testing.T) *openapi3.T {
	t.Helper()
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile(filepath.Join("..", "..", "openapi.yaml"))
	if err != nil {
		t.Fatalf("load openapi.yaml: %v", err)
	}
	if err := doc.Validate(context.Background()); err != nil {
		t.Fatalf("openapi.yaml is not a valid OpenAPI document: %v", err)
	}
	return doc
}

// operation is one (method, path) of the document.
type operation struct {
	Method, Path string
	Op           *openapi3.Operation
}

func (o operation) key() string { return o.Method + " " + o.Path }

func operations(doc *openapi3.T) []operation {
	var out []operation
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			out = append(out, operation{Method: method, Path: path, Op: op})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key() < out[j].key() })
	return out
}

// pooled returns a pool that connects to nothing: the handlers are built but no
// test on it reaches the database.
func unreachablePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), "postgres://127.0.0.1:1/none?connect_timeout=1")
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// server is the real router: httpserver.Build with the auth, suppliers, categories, products, uploads and
// stock level routes, as cmd/api builds it.
type server struct {
	*httptest.Server
	routes []httpx.Route
}

func newServer(t *testing.T, pool *pgxpool.Pool, mail mailer.Mailer) *server {
	t.Helper()
	return newServerWith(t, pool, mail, 0)
}

// newServerWith is newServer with the uploads read deadline shortened to
// uploadTimeout when that is above zero.
func newServerWith(t *testing.T, pool *pgxpool.Pool, mail mailer.Mailer, readTimeout time.Duration) *server {
	t.Helper()
	log := quietLog()
	h := auth.New(pool, log, mail, auth.Options{PublicURL: "http://localhost:5173"})
	t.Cleanup(func() { _ = h.Close(context.Background()) })
	sup := suppliers.New(pool, log)
	cat := categories.New(pool, log)
	prod := products.New(pool, log)
	stk := stock.New(pool, log)
	tn := tenant.New(pool, log)
	rol := roles.New(pool, log)
	stf := staff.New(pool, log)
	inv := invitations.New(pool, log, h, mail, "http://localhost:5173")
	up, err := uploads.New(pool, log, filepath.Join(t.TempDir(), "uploads"))
	if err != nil {
		t.Fatalf("uploads: %v", err)
	}
	if readTimeout > 0 {
		up.SetReadTimeout(readTimeout)
		prod.SetReadTimeout(readTimeout)
	}
	srv, routes := httpserver.Build(config.Config{}, log, pool, func(r *httpx.Router) {
		h.Register(r)
		r = r.WithGuard(access.New(pool, log, h, tn))
		sup.Register(r)
		cat.Register(r)
		prod.Register(r)
		up.Register(r)
		stk.Register(r)
		rol.Register(r)
		stf.Register(r)
		inv.Register(r)
	})
	ts := httptest.NewServer(srv.Handler)
	t.Cleanup(ts.Close)
	return &server{Server: ts, routes: routes}
}

func TestDocumentIsValid(t *testing.T) {
	doc := loadDoc(t)
	if !strings.HasPrefix(doc.OpenAPI, "3.0.") {
		t.Errorf("openapi = %q, want 3.0.x", doc.OpenAPI)
	}
	if len(doc.Servers) != 1 || doc.Servers[0].URL != "/" {
		t.Errorf("servers = %v, want [{url: /}]: paths are the served paths", doc.Servers)
	}
	for _, name := range []string{"Error", "CrudFilter", "LogicalFilter", "ConditionalFilter", "Me", "MeBranch", "Permissions",
		"ListEnvelope", "CursorListEnvelope", "ManyEnvelope", "ItemEnvelope"} {
		if doc.Components.Schemas[name] == nil {
			t.Errorf("components.schemas.%s is missing", name)
		}
	}
	for _, name := range []string{"Page", "PerPage", "Sort", "Filters", "Cursor", "Ids", "CsrfToken", "BranchId"} {
		if doc.Components.Parameters[name] == nil {
			t.Errorf("components.parameters.%s is missing", name)
		}
	}
	for _, name := range []string{"BadRequest", "Unauthorized", "Forbidden", "NotFound", "MethodNotAllowed", "Conflict",
		"Validation", "TooManyRequests", "ServiceUnavailable"} {
		if doc.Components.Responses[name] == nil {
			t.Errorf("components.responses.%s is missing", name)
		}
	}
	if doc.Components.SecuritySchemes["sessionCookie"] == nil {
		t.Error("components.securitySchemes.sessionCookie is missing")
	}
	if r := doc.Components.Responses["ClientClosedRequest"]; r != nil {
		t.Error("499 must not be documented: a client never sees it")
	}
}

// The one rule for HEAD: the document lists no HEAD operation (a HEAD answers
// like GET without a body, said in info.description), so the routes the server
// registered for HEAD are left out of the comparison.
func TestRoutesAgreeWithDocument(t *testing.T) {
	doc := loadDoc(t)
	srv := newServer(t, unreachablePool(t), mailer.None{Logger: quietLog()})

	inCode := map[string]bool{}
	for _, r := range srv.routes {
		if r.Method == http.MethodHead {
			continue
		}
		inCode[r.Method+" "+r.Path] = true
	}
	inDoc := map[string]bool{}
	for _, o := range operations(doc) {
		if o.Method == http.MethodHead {
			t.Errorf("%s: the document must not list HEAD operations", o.key())
		}
		inDoc[o.key()] = true
	}
	for k := range inCode {
		if !inDoc[k] {
			t.Errorf("served but not documented: %s", k)
		}
	}
	for k := range inDoc {
		if !inCode[k] {
			t.Errorf("documented but not served: %s", k)
		}
	}
	if len(inCode) == 0 {
		t.Fatal("the server registered no routes")
	}
}

var camelCase = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*$`)

func unsafeMethod(m string) bool {
	return slices.Contains([]string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}, m)
}

// requiresSession is true when every way of calling the operation needs the
// session cookie (logout accepts a call without one).
func requiresSession(doc *openapi3.T, op *openapi3.Operation) bool {
	sec := doc.Security
	if op.Security != nil {
		sec = *op.Security
	}
	if len(sec) == 0 {
		return false
	}
	for _, req := range sec {
		if _, ok := req["sessionCookie"]; !ok {
			return false
		}
	}
	return true
}

func TestEveryOperationIsComplete(t *testing.T) {
	doc := loadDoc(t)
	tags := map[string]bool{}
	for _, tag := range doc.Tags {
		tags[tag.Name] = true
	}
	ids := map[string]string{}
	for _, o := range operations(doc) {
		op := o.Op
		if !camelCase.MatchString(op.OperationID) {
			t.Errorf("%s: operationId %q is not camelCase", o.key(), op.OperationID)
		} else if prev, dup := ids[op.OperationID]; dup {
			t.Errorf("%s: operationId %q is also used by %s", o.key(), op.OperationID, prev)
		}
		ids[op.OperationID] = o.key()
		if strings.TrimSpace(op.Summary) == "" {
			t.Errorf("%s: no summary", o.key())
		}
		if len(op.Tags) == 0 {
			t.Errorf("%s: no tag", o.key())
		}
		for _, tag := range op.Tags {
			if !tags[tag] {
				t.Errorf("%s: tag %q is not declared", o.key(), tag)
			}
		}

		// The statuses every operation of its kind can return.
		want := []string{"405"}
		if unsafeMethod(o.Method) {
			want = append(want, "403") // cross-origin, and the CSRF token where authenticated
		}
		if requiresSession(doc, op) {
			want = append(want, "401")
		}
		if op.RequestBody != nil {
			want = append(want, "422")
			// A JSON body can be malformed, too large or of the wrong type; the
			// multipart upload reports all of those as a 422 on `file`.
			if op.RequestBody.Value.Content.Get("application/json") != nil {
				want = append(want, "400", "413", "415")
			}
		}
		for _, status := range want {
			if op.Responses.Value(status) == nil {
				t.Errorf("%s: no %s response", o.key(), status)
			}
		}
		if op.Responses.Value("default") != nil {
			t.Errorf("%s: a default response hides which statuses are real", o.key())
		}
		ok := false
		for status, ref := range op.Responses.Map() {
			if strings.HasPrefix(status, "2") {
				ok = true
				continue
			}
			content := ref.Value.Content.Get("application/json")
			if content == nil || content.Schema == nil || content.Schema.Ref != "#/components/schemas/Error" {
				t.Errorf("%s: %s must be the Error schema as application/json", o.key(), status)
			}
			if (status == "429") && ref.Value.Headers["Retry-After"] == nil {
				t.Errorf("%s: 429 has no Retry-After header", o.key())
			}
			if status == "405" && ref.Value.Headers["Allow"] == nil {
				t.Errorf("%s: 405 has no Allow header", o.key())
			}
			checkClosed(t, o.key()+" "+status, content.Schema, map[*openapi3.Schema]bool{})
		}
		if !ok {
			t.Errorf("%s: no 2xx response", o.key())
		}
		for status, ref := range op.Responses.Map() {
			if !strings.HasPrefix(status, "2") {
				continue
			}
			if c := ref.Value.Content.Get("application/json"); c != nil {
				checkClosed(t, o.key()+" "+status, c.Schema, map[*openapi3.Schema]bool{})
			}
		}
	}
}

// checkClosed requires additionalProperties: false on every object schema that
// names properties, so an undocumented field in a response fails the contract
// test instead of passing as extra data.
func checkClosed(t *testing.T, where string, ref *openapi3.SchemaRef, seen map[*openapi3.Schema]bool) {
	t.Helper()
	if ref == nil || ref.Value == nil || seen[ref.Value] {
		return
	}
	s := ref.Value
	seen[s] = true
	if len(s.Properties) > 0 && (s.AdditionalProperties.Has == nil || *s.AdditionalProperties.Has) {
		t.Errorf("%s: an object schema with properties lacks additionalProperties: false", where)
	}
	for _, p := range s.Properties {
		checkClosed(t, where, p, seen)
	}
	checkClosed(t, where, s.Items, seen)
	checkClosed(t, where, s.AdditionalProperties.Schema, seen)
	for _, list := range []openapi3.SchemaRefs{s.AllOf, s.OneOf, s.AnyOf} {
		for _, sub := range list {
			checkClosed(t, where, sub, seen)
		}
	}
}
