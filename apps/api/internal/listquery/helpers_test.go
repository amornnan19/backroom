package listquery

import (
	"encoding/base64"

	"errors"
	"github.com/google/uuid"
	"net/url"
	"strings"
	"testing"

	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

// productFields is the test resource: products joined to their category, the
// shape a real list endpoint has.
var productResource = Resource{
	Fields: map[string]Field{
		"sku":             {Column: "p.sku", Type: Text, Sortable: true},
		"name":            {Column: "p.name", Type: Text, Sortable: true},
		"status":          {Column: "p.status", Type: Enum, Enum: []string{"draft", "active", "archived"}, Sortable: true},
		"price":           {Column: "p.price", Type: Money, Sortable: true},
		"version":         {Column: "p.version", Type: Int, Ops: []Operator{OpEq, OpGte}},
		"created_at":      {Column: "p.created_at", Type: Time, Sortable: true},
		"category.id":     {Column: "p.category_id", Type: UUID},
		"category.name":   {Column: "c.name", Type: Text, Sortable: true},
		"image_upload_id": {Column: "p.image_upload_id", Type: UUID},
		"image.path":      {Column: "u.path", Type: Text},
		"image.size":      {Column: "u.size", Type: Money},
		"has_image":       {Column: "(p.image_upload_id is not null)", Type: Bool},
	},
	DefaultSort: []Sort{{Field: "name"}},
	IDColumn:    "p.id",
	AllowPage:   true,
	AllowCursor: true,
}

const (
	uuidA   = "01940600-0000-7000-8000-000000000001"
	uuidB   = "01940600-0000-7000-8000-000000000002"
	uuidHex = "0194060a-0000-7000-8000-00000000000a"
)

func vals(kv ...string) url.Values {
	v := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		v.Add(kv[i], kv[i+1])
	}
	return v
}

// field returns the key of a 422's single error, or "" for no error. It fails
// the test for any other kind of error.
func failedKey(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		return ""
	}
	var he *httpx.Error
	if !errors.As(err, &he) || he.Status != 422 || len(he.Fields) != 1 {
		t.Fatalf("error %v is not a single-field 422", err)
	}
	for k := range he.Fields {
		return k
	}
	return ""
}

func failedMessage(err error) string {
	var he *httpx.Error
	if errors.As(err, &he) {
		for _, m := range he.Fields {
			return strings.Join(m, "; ")
		}
	}
	return ""
}

func mustParse(t *testing.T, v url.Values) Query {
	t.Helper()
	q, err := Parse(v, productResource)
	if err != nil {
		t.Fatalf("Parse(%v): %v", v, err)
	}
	return q
}

func filters(s string) url.Values { return vals("filters", s) }

type _uuid = uuid.UUID

func mustUUID(s string) uuid.UUID { return uuid.MustParse(s) }

func b64(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
