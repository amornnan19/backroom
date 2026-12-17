// Package httpx holds the HTTP helpers shared by every handler: the error
// shape, request decoding, field validation and the handler adapter. It does
// not depend on any resource.
package httpx

import (
	"fmt"
	"time"
)

// Error is an error with an HTTP status. On the wire it is
// {"statusCode","message"} plus "errors" when there are field errors, the
// shape Refine's HttpError understands.
type Error struct {
	Status  int
	Message string
	Fields  map[string][]string
	cause   error

	// retryAfter, when positive, is sent as the Retry-After header.
	retryAfter time.Duration
}

func (e *Error) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%d %s: %v", e.Status, e.Message, e.cause)
	}
	return fmt.Sprintf("%d %s", e.Status, e.Message)
}

func (e *Error) Unwrap() error { return e.cause }

// New returns an Error with an arbitrary status, for the few statuses that
// have no constructor.
func New(status int, message string) *Error { return &Error{Status: status, Message: message} }

func BadRequest(msg string) *Error { return New(400, msg) }
func Unauthorized() *Error         { return New(401, "authentication required") }
func Forbidden() *Error            { return New(403, "forbidden") }
func NotFound() *Error             { return New(404, "not found") }
func MethodNotAllowed() *Error     { return New(405, "method not allowed") }
func Conflict(msg string) *Error   { return New(409, msg) }
func PayloadTooLarge() *Error      { return New(413, "request body too large") }
func UnsupportedMediaType() *Error { return New(415, "content type must be application/json") }

// TooManyRequests is a 429 that tells the client when to try again. Write
// sends retryAfter as the Retry-After header in whole seconds, rounded up.
func TooManyRequests(retryAfter time.Duration) *Error {
	return &Error{Status: 429, Message: "too many attempts", retryAfter: retryAfter}
}

// ServiceUnavailable is a 503 `server busy` that tells the client when to try
// again; Write sends retryAfter as the Retry-After header like TooManyRequests.
func ServiceUnavailable(retryAfter time.Duration) *Error {
	return &Error{Status: 503, Message: "server busy", retryAfter: retryAfter}
}

// Validation is a 422 carrying field errors.
func Validation(fields map[string][]string) *Error {
	return &Error{Status: 422, Message: "Validation failed", Fields: fields}
}

// Internal is a 500 with a fixed message. The cause is logged, never sent.
func Internal(cause error) *Error {
	return &Error{Status: 500, Message: "internal server error", cause: cause}
}

// UpdateOutcome interprets the row count of a versioned UPDATE (optimistic
// locking): one row updated is success; no row updated is a conflict when the
// record still exists (its version moved on) and a 404 when it does not.
func UpdateOutcome(rows int64, exists bool) error {
	switch {
	case rows == 1:
		return nil
	case rows > 1 || rows < 0:
		return Internal(fmt.Errorf("versioned update affected %d rows", rows))
	case exists:
		return Conflict("record was changed by someone else")
	default:
		return NotFound()
	}
}
