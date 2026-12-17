package httpx

import (
	"errors"
	"net/http/httptest"
	"testing"
)

func TestValidatorNoErrors(t *testing.T) {
	v := NewValidator()
	v.Required("name", "x")
	v.Check(true, "price", "bad")
	if err := v.Err(); err != nil {
		t.Fatalf("%v", err)
	}
}

func TestValidatorRequired(t *testing.T) {
	v := NewValidator()
	v.Required("a", "")
	v.Required("b", "   \t ")
	var e *Error
	if err := v.Err(); !errors.As(err, &e) || e.Status != 422 {
		t.Fatalf("%v", err)
	}
	if e.Fields["a"][0] != "is required" || e.Fields["b"][0] != "is required" {
		t.Fatalf("%v", e.Fields)
	}
}

func TestValidatorKeepsMessageOrderAndBodyShape(t *testing.T) {
	v := NewValidator()
	v.Add("sku", "first")
	v.Check(false, "sku", "second")
	v.Add("price", "Must be 0 or more")
	rec := httptest.NewRecorder()
	Write(rec, v.Err().(*Error))
	want := `{"statusCode":422,"message":"Validation failed","errors":{"price":["Must be 0 or more"],"sku":["first","second"]}}` + "\n"
	if rec.Body.String() != want {
		t.Fatalf("%q", rec.Body.String())
	}
}

func TestValidatorErrIsACopy(t *testing.T) {
	v := NewValidator()
	v.Add("a", "one")
	first := v.Err().(*Error)
	v.Add("a", "two")
	v.Add("b", "three")
	if len(first.Fields) != 1 || len(first.Fields["a"]) != 1 {
		t.Fatalf("earlier error changed: %v", first.Fields)
	}
}
