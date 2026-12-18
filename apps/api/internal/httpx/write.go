package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type requestIDKey struct{}

// WithRequestID stores the request id in ctx.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestID returns the request id stored by WithRequestID, or "".
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// WriteJSON writes a success body.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type errorBody struct {
	StatusCode int                 `json:"statusCode"`
	Message    string              `json:"message"`
	Errors     map[string][]string `json:"errors,omitempty"`
}

// Write sends e as the response without logging or mapping anything. A status
// outside 400-599 is sent as the fixed 500.
func Write(w http.ResponseWriter, e *Error) {
	if !validStatus(e.Status) {
		e = Internal(nil)
	}
	if e.retryAfter > 0 {
		secs := int64((e.retryAfter + time.Second - 1) / time.Second)
		w.Header().Set("Retry-After", strconv.FormatInt(secs, 10))
	}
	WriteJSON(w, e.Status, errorBody{StatusCode: e.Status, Message: e.Message, Errors: e.Fields})
}

// FieldMessage names the form field and message for a database constraint.
type FieldMessage struct{ Field, Message string }

// ConstraintFields maps a constraint name to the field it belongs to, for
// example "products_sku_key": {"sku", "SKU already exists"}.
type ConstraintFields map[string]FieldMessage

// MapConstraint translates a constraint violation the handler knows about
// (unique 23505, foreign key 23503, check 23514) into a 422 on the form field
// named in c. Any other error, including nil, is returned unchanged.
func MapConstraint(err error, c ConstraintFields) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch pg.Code {
	case "23505", "23503", "23514":
		if fm, ok := c[pg.ConstraintName]; ok {
			return Validation(map[string][]string{fm.Field: {fm.Message}})
		}
	}
	return err
}

// sqlstateQueryCanceled is what PostgreSQL reports when statement_timeout
// ends a statement. The pool sets that timeout (see database.Open), so a slow
// list filter answers 503 `server busy` instead of holding a connection.
const (
	sqlstateQueryCanceled  = "57014"
	queryTimeoutRetryAfter = 5 * time.Second
)

func logOrDefault(log *slog.Logger) *slog.Logger {
	if log == nil {
		return slog.Default()
	}
	return log
}

func validStatus(s int) bool { return s >= 400 && s <= 599 }

// StatusClientClosedRequest is what the access log shows for a request the
// client abandoned.
const StatusClientClosedRequest = 499

// WriteError is the single exit for errors: it maps err to an *Error, writes
// it and logs 5xx with the real cause. 4xx are not logged here, the access log
// already has the status. A nil err writes nothing.
func WriteError(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	if err == nil {
		return
	}
	log = logOrDefault(log)
	id := RequestID(r.Context())
	if cancelled(r, err) {
		log.Debug("request cancelled", "request_id", id)
		Write(w, New(StatusClientClosedRequest, "client closed request"))
		return
	}
	e := toError(err)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23502" {
		log.Warn("not-null violation: API validation missed a required field",
			"column", pg.ColumnName, "request_id", id)
	}
	if errors.As(err, &pg) && pg.Code == sqlstateQueryCanceled {
		// The statement timeout (or a cancel): expected under load, so a
		// warning, not the error log of a failure.
		log.Warn("query cancelled by the database", "request_id", id)
	} else if !validStatus(e.Status) {
		log.Error("invalid error status", "status", e.Status, "request_id", id)
	} else if e.Status >= 500 {
		cause := e.cause
		if cause == nil {
			cause = err
		}
		log.Error("request failed", "status", e.Status, "error", cause, "request_id", id)
	}
	Write(w, e)
}

// cancelled reports whether err is the client going away.
func cancelled(r *http.Request, err error) bool {
	return errors.Is(err, context.Canceled) && r.Context().Err() != nil
}

func toError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		// A handler may wrap a failed secondary lookup in Internal; a timeout
		// inside it is still "server busy", not a failure of ours.
		var pg *pgconn.PgError
		if e.Status == 500 && errors.As(e.cause, &pg) && pg.Code == sqlstateQueryCanceled {
			return ServiceUnavailable(queryTimeoutRetryAfter)
		}
		return e
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return NotFound()
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		if e := fromPg(pg); e != nil {
			return e
		}
	}
	return Internal(err)
}

// fromPg holds the defaults for errors the handler did not map. Column names
// are API field names by convention.
func fromPg(pg *pgconn.PgError) *Error {
	switch pg.Code {
	case "23505":
		return Conflict("already exists")
	case "23001":
		return Conflict("record is in use")
	case "23503", "23514":
		return Validation(nil)
	case "23502":
		if pg.ColumnName != "" {
			return Validation(map[string][]string{pg.ColumnName: {"is required"}})
		}
		return Validation(nil)
	case "40001", "40P01":
		return Conflict("please retry")
	case sqlstateQueryCanceled:
		return ServiceUnavailable(queryTimeoutRetryAfter)
	}
	return nil
}
