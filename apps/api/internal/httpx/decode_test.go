package httpx

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type item struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func decode(contentType, body string) (item, error) {
	r := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	var dst item
	err := DecodeJSON(httptest.NewRecorder(), r, &dst)
	return dst, err
}

func status(t *testing.T, err error) (int, string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("not an *Error: %v", err)
	}
	return e.Status, e.Message
}

func TestDecodeValid(t *testing.T) {
	got, err := decode("application/json; charset=utf-8", `{"name":"a","count":2}`)
	if err != nil || got.Name != "a" || got.Count != 2 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestDecodeContentType(t *testing.T) {
	for _, ct := range []string{"", "text/plain", "application/jsonx", "not a type;;"} {
		_, err := decode(ct, `{}`)
		if s, _ := status(t, err); s != 415 {
			t.Errorf("%q: %d", ct, s)
		}
	}
}

func TestDecodeTooLarge(t *testing.T) {
	body := `{"name":"` + strings.Repeat("a", maxBodyBytes+1) + `"}`
	_, err := decode("application/json", body)
	if err == nil {
		t.Fatal("oversized body accepted")
	}
	if s, _ := status(t, err); s != 413 {
		t.Fatalf("%d", s)
	}
}

func TestDecodeTrailingWhitespaceOverLimit(t *testing.T) {
	_, err := decode("application/json", `{"name":"a"}`+strings.Repeat(" ", maxBodyBytes+1))
	if err == nil {
		t.Fatal("oversized body accepted")
	}
	if s, _ := status(t, err); s != 413 {
		t.Fatalf("%d", s)
	}
}

func TestDecodeNull(t *testing.T) {
	for _, body := range []string{`null`, " null\n"} {
		_, err := decode("application/json", body)
		if s, msg := status(t, err); s != 400 || msg != "request body is required" {
			t.Errorf("%q: %d %q", body, s, msg)
		}
	}
}

func TestDecodeNonPointerIsServerError(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"name":"a"}`))
	r.Header.Set("Content-Type", "application/json")
	err := DecodeJSON(httptest.NewRecorder(), r, item{})
	if s, msg := status(t, err); s != 500 || msg != "internal server error" {
		t.Fatalf("%d %q", s, msg)
	}
}

func TestDecodeWrongTypeMessages(t *testing.T) {
	post := func(dst any, body string) string {
		r := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		err := DecodeJSON(httptest.NewRecorder(), r, dst)
		s, msg := status(t, err)
		if s != 400 {
			t.Fatalf("%d %q", s, msg)
		}
		return msg
	}
	var m struct {
		Attrs map[string]int `json:"attrs"`
	}
	msg := post(&m, `{"attrs":{"<b>x</b>":"y"}}`)
	if strings.Contains(msg, "<") || strings.Contains(msg, "x</b>") {
		t.Errorf("hostile key echoed: %q", msg)
	}
	var top map[string]int
	if msg := post(&top, `{"<b>x</b>":"y"}`); strings.Contains(msg, "<") || msg != "request body has a field of the wrong type" {
		t.Errorf("top-level hostile key: %q", msg)
	}
	var nested struct {
		Inner struct {
			N int `json:"n"`
		} `json:"inner"`
	}
	if msg := post(&nested, `{"inner":{"n":"x"}}`); msg != `field "inner" has the wrong type` {
		t.Errorf("nested: %q", msg)
	}
}

func TestDecodeBadRequests(t *testing.T) {
	cases := map[string]string{
		"malformed":     `{"name":`,
		"not json":      `hello`,
		"unknown field": `{"name":"a","secret-field-xyz":1}`,
		"wrong type":    `{"count":"hunter2"}`,
		"empty":         ``,
		"two values":    `{"name":"a"}{"name":"b"}`,
		"trailing junk": `{"name":"a"} garbage-xyz`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := decode("application/json", body)
			s, msg := status(t, err)
			if s != 400 {
				t.Fatalf("%d %q", s, msg)
			}
			for _, leaked := range []string{"hunter2", "secret-field-xyz", "garbage-xyz"} {
				if strings.Contains(msg, leaked) {
					t.Fatalf("message echoes input: %q", msg)
				}
			}
		})
	}
	_, err := decode("application/json", `{"count":"x"}`)
	if _, msg := status(t, err); !strings.Contains(msg, "count") {
		t.Errorf("wrong-type message does not name the field: %q", msg)
	}
}
