package httpx

import (
	"net/http/httptest"
	"strings"
	"testing"
)

type row struct {
	ID string `json:"id"`
}

func TestWriteList(t *testing.T) {
	var none []row
	cases := []struct {
		name string
		data any
		want string
	}{
		{"rows", []row{{"a"}, {"b"}}, `{"data":[{"id":"a"},{"id":"b"}],"total":7}`},
		{"empty slice", []row{}, `{"data":[],"total":7}`},
		{"nil slice", none, `{"data":[],"total":7}`},
		{"nil", nil, `{"data":[],"total":7}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			WriteList(rec, c.data, 7)
			if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("status %d, content type %q", rec.Code, rec.Header().Get("Content-Type"))
			}
			if got := strings.TrimSpace(rec.Body.String()); got != c.want {
				t.Fatalf("body %s, want %s", got, c.want)
			}
		})
	}
}

func TestWriteCursorList(t *testing.T) {
	var none []row
	cases := []struct {
		name string
		data any
		next string
		want string
	}{
		{"next", []row{{"a"}}, "abc", `{"data":[{"id":"a"}],"next_cursor":"abc"}`},
		{"last page", []row{{"a"}}, "", `{"data":[{"id":"a"}],"next_cursor":null}`},
		{"nil slice", none, "", `{"data":[],"next_cursor":null}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			WriteCursorList(rec, c.data, c.next)
			if got := strings.TrimSpace(rec.Body.String()); got != c.want {
				t.Fatalf("body %s, want %s", got, c.want)
			}
		})
	}
}

func TestWriteMany(t *testing.T) {
	var none []row
	for data, want := range map[string]struct {
		data any
		want string
	}{
		"rows":      {[]row{{"a"}}, `{"data":[{"id":"a"}]}`},
		"nil slice": {none, `{"data":[]}`},
	} {
		rec := httptest.NewRecorder()
		WriteMany(rec, want.data)
		if got := strings.TrimSpace(rec.Body.String()); got != want.want {
			t.Fatalf("%s: body %s, want %s", data, got, want.want)
		}
	}
}
