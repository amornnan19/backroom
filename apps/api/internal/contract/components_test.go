package contract

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
)

// No route uses the shared list parameters yet, so this test hangs them on a
// stand-in operation and checks that they accept and refuse what
// internal/listquery accepts and refuses.
func TestListParametersMirrorListquery(t *testing.T) {
	doc := loadDoc(t)
	op := openapi3.NewOperation()
	for _, name := range []string{"Page", "PerPage", "Sort", "Filters", "Cursor", "Ids", "BranchId"} {
		op.Parameters = append(op.Parameters, &openapi3.ParameterRef{
			Ref: "#/components/parameters/" + name, Value: doc.Components.Parameters[name].Value,
		})
	}
	op.Responses = openapi3.NewResponsesWithCapacity(1)
	op.Responses.Set("200", &openapi3.ResponseRef{Value: openapi3.NewResponse().WithDescription("ok")})
	doc.Paths.Set("/standin", &openapi3.PathItem{Get: op})
	x := newExerciser(t, doc, "")

	uuids := func(n int) string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = "01940300-0000-7000-8000-0000000000" + string(rune('0'+i/10%10)) + string(rune('0'+i%10))
		}
		return strings.Join(ids, ",")
	}
	filter := func(s string) string { return "filters=" + url.QueryEscape(s) }
	branch := "01940300-0000-7000-8000-000000000001"

	valid := map[string]string{
		"defaults":      "",
		"page":          "page=3&per_page=100&sort=-created_at,name",
		"cursor":        "cursor=&per_page=1",
		"ids":           "ids=" + uuids(100),
		"spec 5.3":      filter(`[{"field":"status","operator":"in","value":["draft","active"]},{"operator":"or","value":[{"field":"name","operator":"contains","value":"shirt"},{"field":"sku","operator":"startswith","value":"TS-"}]}]`),
		"null operator": filter(`[{"field":"deleted_at","operator":"null"}]`),
	}
	invalid := map[string]string{
		"per_page 0":              "per_page=0",
		"per_page 101":            "per_page=101",
		"page 0":                  "page=0",
		"ids 101":                 "ids=" + uuids(101),
		"ids not uuid":            "ids=1,2",
		"ids empty":               "ids=",
		"cursor too long":         "cursor=" + strings.Repeat("a", 129),
		"unsupported operator":    filter(`[{"field":"a","operator":"ina","value":[1]}]`),
		"unknown key":             filter(`[{"field":"a","operator":"eq","value":1,"key":"k"}]`),
		"empty group":             filter(`[{"operator":"or","value":[]}]`),
		"not an array":            filter(`{"field":"a","operator":"eq"}`),
		"group with a bad member": filter(`[{"operator":"and","value":[{"field":"a","operator":"zz"}]}]`),
	}
	check := func(query string) error {
		req, _ := http.NewRequest("GET", "/standin?"+query, nil)
		req.Header.Set("X-Branch-Id", branch)
		route, params, err := x.router.FindRoute(req)
		if err != nil {
			t.Fatalf("find route: %v", err)
		}
		return openapi3filter.ValidateRequest(context.Background(), &openapi3filter.RequestValidationInput{
			Request: req, PathParams: params, Route: route, Options: noAuth,
		})
	}
	for name, q := range valid {
		if err := check(q); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, q := range invalid {
		if err := check(q); err == nil {
			t.Errorf("%s: the document accepts a query that listquery refuses", name)
		}
	}
}

// The envelope and error schemas are not used by a route yet either.
func TestSharedSchemas(t *testing.T) {
	doc := loadDoc(t)
	schema := func(name string) *openapi3.Schema { return doc.Components.Schemas[name].Value }
	cases := []struct {
		schema string
		value  any
		valid  bool
	}{
		{"ListEnvelope", map[string]any{"data": []any{map[string]any{"id": "x"}}, "total": 1}, true},
		{"ListEnvelope", map[string]any{"data": []any{}}, false},
		{"ListEnvelope", map[string]any{"data": []any{}, "total": 0, "page": 1}, false},
		{"CursorListEnvelope", map[string]any{"data": []any{}, "next_cursor": nil}, true},
		{"CursorListEnvelope", map[string]any{"data": []any{}, "next_cursor": "abc"}, true},
		{"CursorListEnvelope", map[string]any{"data": []any{}}, false},
		{"ManyEnvelope", map[string]any{"data": []any{map[string]any{}}}, true},
		{"ItemEnvelope", map[string]any{"data": map[string]any{"id": "x"}}, true},
		{"ItemEnvelope", map[string]any{"data": []any{}}, false},
		{"Error", map[string]any{"statusCode": 422, "message": "Validation failed", "errors": map[string]any{"sku": []any{"SKU already exists"}}}, true},
		{"Error", map[string]any{"statusCode": 404, "message": "not found"}, true},
		{"Error", map[string]any{"statusCode": "404", "message": "not found"}, false},
		{"Error", map[string]any{"statusCode": 422, "message": "x", "errors": map[string]any{"sku": "taken"}}, false},
		{"CrudFilter", map[string]any{"field": "a", "operator": "eq", "value": 1}, true},
		{"CrudFilter", map[string]any{"operator": "or", "value": []any{map[string]any{"field": "a", "operator": "eq", "value": 1}}}, true},
		{"CrudFilter", map[string]any{"field": "a", "operator": "or", "value": 1}, false},
	}
	for _, c := range cases {
		err := schema(c.schema).VisitJSON(c.value)
		if (err == nil) != c.valid {
			t.Errorf("%s %v: valid = %v, want %v (%v)", c.schema, c.value, err == nil, c.valid, err)
		}
	}
}
