package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"regexp"
	"strings"
)

const maxBodyBytes = 1 << 20

var fieldName = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// DecodeJSON reads one JSON value from the request body into dst, which must
// be a non-nil pointer. It requires Content-Type application/json (415),
// limits the body to 1 MiB (413) and rejects null, unknown fields, wrong
// types, malformed or empty bodies and trailing data (400). The 400 messages
// never echo what the client sent.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	return DecodeJSONLimit(w, r, dst, maxBodyBytes)
}

// DecodeJSONLimit is DecodeJSON with a body limit of limit bytes instead of
// 1 MiB, for the few routes that take a larger document.
func DecodeJSONLimit(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		return UnsupportedMediaType()
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		return decodeError(err)
	}
	if bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		return BadRequest("request body is required")
	}

	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return decodeError(err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return BadRequest("request body must contain a single JSON value")
	}
	return nil
}

func decodeError(err error) error {
	var (
		tooBig  *http.MaxBytesError
		syntax  *json.SyntaxError
		typeErr *json.UnmarshalTypeError
		invalid *json.InvalidUnmarshalError
	)
	switch {
	case errors.As(err, &tooBig):
		return PayloadTooLarge()
	case errors.Is(err, os.ErrDeadlineExceeded):
		return New(http.StatusRequestTimeout, "request timeout")
	case errors.As(err, &invalid):
		return Internal(err) // dst is not a pointer: a server bug
	case errors.Is(err, io.EOF):
		return BadRequest("request body is required")
	case errors.Is(err, io.ErrUnexpectedEOF), errors.As(err, &syntax):
		return BadRequest("request body is not valid JSON")
	case errors.As(err, &typeErr):
		first, _, _ := strings.Cut(typeErr.Field, ".")
		if fieldName.MatchString(first) {
			return BadRequest(fmt.Sprintf("field %q has the wrong type", first))
		}
		return BadRequest("request body has a field of the wrong type")
	}
	// The decoder reports an unknown field only as text that quotes the
	// client's key, so the message stays generic.
	return BadRequest("request body is invalid or contains an unknown field")
}
