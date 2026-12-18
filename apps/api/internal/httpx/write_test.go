package httpx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func newLog(level slog.Level) (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: level})), &buf
}

func request() *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	return r.WithContext(WithRequestID(r.Context(), "req-123"))
}

func doWrite(err error) (*httptest.ResponseRecorder, string) {
	log, buf := newLog(slog.LevelDebug)
	rec := httptest.NewRecorder()
	WriteError(rec, request(), log, err)
	return rec, buf.String()
}

func TestBodyShape(t *testing.T) {
	rec := httptest.NewRecorder()
	Write(rec, NotFound())
	if got := rec.Body.String(); got != `{"statusCode":404,"message":"not found"}`+"\n" {
		t.Errorf("no fields: %q", got)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type %q", ct)
	}

	rec = httptest.NewRecorder()
	Write(rec, Validation(map[string][]string{"sku": {"SKU already exists"}, "price": {"Must be 0 or more"}}))
	want := `{"statusCode":422,"message":"Validation failed","errors":{"price":["Must be 0 or more"],"sku":["SKU already exists"]}}` + "\n"
	if got := rec.Body.String(); got != want || rec.Code != 422 {
		t.Errorf("with fields: %d %q", rec.Code, got)
	}

	rec = httptest.NewRecorder()
	Write(rec, Validation(map[string][]string{}))
	if strings.Contains(rec.Body.String(), "errors") {
		t.Errorf("empty fields must omit errors: %q", rec.Body.String())
	}
}

func TestConstructors(t *testing.T) {
	cases := []struct {
		e      *Error
		status int
		msg    string
	}{
		{BadRequest("bad"), 400, "bad"},
		{Unauthorized(), 401, "authentication required"},
		{Forbidden(), 403, "forbidden"},
		{NotFound(), 404, "not found"},
		{MethodNotAllowed(), 405, "method not allowed"},
		{Conflict("clash"), 409, "clash"},
		{Validation(nil), 422, "Validation failed"},
		{PayloadTooLarge(), 413, "request body too large"},
		{UnsupportedMediaType(), 415, "content type must be application/json"},
		{Internal(errors.New("x")), 500, "internal server error"},
	}
	for _, c := range cases {
		if c.e.Status != c.status || c.e.Message != c.msg {
			t.Errorf("%d %q: got %d %q", c.status, c.msg, c.e.Status, c.e.Message)
		}
	}
}

func TestUnknownErrorIs500AndCauseOnlyInLog(t *testing.T) {
	rec, logs := doWrite(errors.New("connection to db-secret-host failed"))
	if rec.Code != 500 || rec.Body.String() != `{"statusCode":500,"message":"internal server error"}`+"\n" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "db-secret-host") {
		t.Fatal("cause leaked into body")
	}
	if !strings.Contains(logs, "db-secret-host") || !strings.Contains(logs, "req-123") || !strings.Contains(logs, `"level":"ERROR"`) {
		t.Fatalf("log: %s", logs)
	}
}

func TestErrNoRowsIs404(t *testing.T) {
	rec, _ := doWrite(fmt.Errorf("get product: %w", pgx.ErrNoRows))
	if rec.Code != 404 {
		t.Fatalf("%d", rec.Code)
	}
}

var skuMap = ConstraintFields{"products_sku_key": {"sku", "SKU already exists"}}

func TestPgErrorMapping(t *testing.T) {
	pg := func(code, constraint string) error {
		return fmt.Errorf("insert: %w", &pgconn.PgError{Code: code, ConstraintName: constraint})
	}
	cases := []struct {
		name   string
		err    error
		status int
		body   string
	}{
		{"23505 unmapped", pg("23505", "other_key"), 409, `{"statusCode":409,"message":"already exists"}`},
		{"23001", pg("23001", ""), 409, `{"statusCode":409,"message":"record is in use"}`},
		{"23503 unmapped", pg("23503", "x_fkey"), 422, `{"statusCode":422,"message":"Validation failed"}`},
		{"23514 unmapped", pg("23514", "nope"), 422, `{"statusCode":422,"message":"Validation failed"}`},
		{"23502 no column", pg("23502", ""), 422, `{"statusCode":422,"message":"Validation failed"}`},
		{"40001", pg("40001", ""), 409, `{"statusCode":409,"message":"please retry"}`},
		{"40P01", pg("40P01", ""), 409, `{"statusCode":409,"message":"please retry"}`},
		{"other code", pg("XX000", ""), 500, `{"statusCode":500,"message":"internal server error"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec, _ := doWrite(c.err)
			if rec.Code != c.status || rec.Body.String() != c.body+"\n" {
				t.Fatalf("%d %q", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestNotNullWithColumnIsFieldErrorAndWarns(t *testing.T) {
	err := fmt.Errorf("insert: %w", &pgconn.PgError{Code: "23502", ColumnName: "name"})
	rec, logs := doWrite(err)
	want := `{"statusCode":422,"message":"Validation failed","errors":{"name":["is required"]}}` + "\n"
	if rec.Code != 422 || rec.Body.String() != want {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	if n := strings.Count(strings.TrimSpace(logs), "\n") + 1; n != 1 || !strings.Contains(logs, `"level":"WARN"`) || !strings.Contains(logs, "req-123") {
		t.Fatalf("log: %s", logs)
	}
	_, logs = doWrite(&pgconn.PgError{Code: "23502"})
	if !strings.Contains(logs, `"level":"WARN"`) {
		t.Fatalf("no warn without a column: %s", logs)
	}
}

func TestStatementTimeoutIsServerBusyAndWarns(t *testing.T) {
	err := fmt.Errorf("select suppliers: %w", &pgconn.PgError{
		Code: "57014", Message: "canceling statement due to statement timeout", Detail: "secret detail",
	})
	rec, logs := doWrite(err)
	if want := `{"statusCode":503,"message":"server busy"}` + "\n"; rec.Code != 503 || rec.Body.String() != want {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "5" {
		t.Errorf("Retry-After = %q, want 5", got)
	}
	if n := strings.Count(strings.TrimSpace(logs), "\n") + 1; n != 1 || !strings.Contains(logs, `"level":"WARN"`) || !strings.Contains(logs, "req-123") {
		t.Errorf("want one warn line with the request id: %s", logs)
	}
	if strings.Contains(logs, `"level":"ERROR"`) {
		t.Errorf("a statement timeout is not an error-level event: %s", logs)
	}
}

// A handler wraps a failed secondary lookup in Internal; a timeout inside it
// is still a 503, not a 500.
func TestStatementTimeoutInsideInternalIsServerBusy(t *testing.T) {
	err := fmt.Errorf("update: %w", Internal(fmt.Errorf("exists: %w", &pgconn.PgError{Code: "57014"})))
	rec, logs := doWrite(err)
	if want := `{"statusCode":503,"message":"server busy"}` + "\n"; rec.Code != 503 || rec.Body.String() != want {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "5" {
		t.Errorf("Retry-After = %q, want 5", got)
	}
	if strings.Contains(logs, `"level":"ERROR"`) {
		t.Errorf("a statement timeout is not an error-level event: %s", logs)
	}
	// Any other cause inside Internal stays a 500.
	rec, _ = doWrite(Internal(&pgconn.PgError{Code: "22021"}))
	if rec.Code != 500 {
		t.Errorf("another cause: %d", rec.Code)
	}
}

func TestMapConstraint(t *testing.T) {
	c := ConstraintFields{"products_sku_key": {"sku", "SKU already exists"}}
	want := `{"statusCode":422,"message":"Validation failed","errors":{"sku":["SKU already exists"]}}` + "\n"
	for _, code := range []string{"23505", "23503", "23514"} {
		pgErr := &pgconn.PgError{Code: code, ConstraintName: "products_sku_key"}
		for name, err := range map[string]error{"direct": pgErr, "wrapped": fmt.Errorf("insert: %w", pgErr)} {
			got := MapConstraint(err, c)
			var e *Error
			if !errors.As(got, &e) || e.Status != 422 {
				t.Errorf("%s %s: %v", code, name, got)
				continue
			}
			rec := httptest.NewRecorder()
			Write(rec, e)
			if rec.Body.String() != want {
				t.Errorf("%s %s: %q", code, name, rec.Body.String())
			}
		}
	}

	unmapped := &pgconn.PgError{Code: "23505", ConstraintName: "other"}
	if got := MapConstraint(unmapped, c); got != error(unmapped) {
		t.Errorf("unmapped constraint changed: %v", got)
	}
	wrongCode := &pgconn.PgError{Code: "23502", ConstraintName: "products_sku_key"}
	if got := MapConstraint(wrongCode, c); got != error(wrongCode) {
		t.Errorf("other SQLSTATE changed: %v", got)
	}
	plain := errors.New("plain")
	if got := MapConstraint(plain, c); got != plain {
		t.Errorf("non-pg error changed: %v", got)
	}
	if got := MapConstraint(nil, c); got != nil {
		t.Errorf("nil became %v", got)
	}
}

func TestCancelledRequestIs499(t *testing.T) {
	log, buf := newLog(slog.LevelDebug)
	ctx, cancel := context.WithCancel(WithRequestID(context.Background(), "r1"))
	cancel()
	r := httptest.NewRequest(http.MethodGet, "/x", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	WriteError(rec, r, log, fmt.Errorf("query: %w", context.Canceled))
	if rec.Code != 499 || rec.Body.String() != `{"statusCode":499,"message":"client closed request"}`+"\n" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	if strings.Contains(buf.String(), `"level":"ERROR"`) || !strings.Contains(buf.String(), `"level":"DEBUG"`) {
		t.Fatalf("log: %s", buf.String())
	}
}

func TestHandleAfterStartedResponseAndCancel(t *testing.T) {
	log, buf := newLog(slog.LevelDebug)
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest(http.MethodGet, "/x", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	Handle(log, func(w http.ResponseWriter, r *http.Request) error {
		_, _ = w.Write([]byte("event: ping\n\n"))
		cancel()
		return context.Canceled
	}).ServeHTTP(rec, r)
	if rec.Body.String() != "event: ping\n\n" {
		t.Fatalf("appended: %q", rec.Body.String())
	}
	if strings.Contains(buf.String(), `"level":"ERROR"`) {
		t.Fatalf("error-level log: %s", buf.String())
	}
}

func TestInvalidStatusIsFixed500(t *testing.T) {
	for _, status := range []int{0, 700, 200} {
		rec := httptest.NewRecorder()
		Write(rec, New(status, "weird"))
		if rec.Code != 500 || rec.Body.String() != `{"statusCode":500,"message":"internal server error"}`+"\n" {
			t.Errorf("status %d: %d %q", status, rec.Code, rec.Body.String())
		}
	}
	rec, logs := doWrite(New(700, "weird"))
	if rec.Code != 500 || !strings.Contains(logs, "invalid error status") {
		t.Errorf("WriteError: %d %s", rec.Code, logs)
	}
}

func TestWriteErrorNilAndNilLogger(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteError(rec, request(), nil, nil)
	if rec.Body.Len() != 0 {
		t.Fatalf("nil error wrote %q", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	WriteError(rec, request(), nil, NotFound()) // nil logger must not panic
	if rec.Code != 404 {
		t.Fatalf("%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	Handle(nil, func(w http.ResponseWriter, r *http.Request) error { return NotFound() }).ServeHTTP(rec, request())
	if rec.Code != 404 {
		t.Fatalf("%d", rec.Code)
	}
}

func TestHandleFlushAndDeadlineThenErrorAppendsNothing(t *testing.T) {
	log, buf := newLog(slog.LevelDebug)
	type result struct{ flush, deadline error }
	res := make(chan result, 1)
	ts := httptest.NewServer(Handle(log, func(w http.ResponseWriter, r *http.Request) error {
		rc := http.NewResponseController(w)
		res <- result{rc.Flush(), rc.SetWriteDeadline(time.Now().Add(time.Minute))}
		return errors.New("late failure")
	}))
	defer ts.Close()

	resp, err := http.Get(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	got := <-res
	if got.flush != nil || got.deadline != nil {
		t.Fatalf("flush %v, deadline %v", got.flush, got.deadline)
	}
	if resp.StatusCode != 200 || len(body) != 0 {
		t.Fatalf("error appended after flush: %d %q", resp.StatusCode, body)
	}
	if !strings.Contains(buf.String(), `"level":"ERROR"`) {
		t.Fatalf("log: %s", buf.String())
	}
}

func TestOnly5xxIsLogged(t *testing.T) {
	_, logs := doWrite(Validation(map[string][]string{"a": {"b"}}))
	if logs != "" {
		t.Fatalf("422 logged: %s", logs)
	}
	_, logs = doWrite(NotFound())
	if logs != "" {
		t.Fatalf("404 logged: %s", logs)
	}
	_, logs = doWrite(errors.New("boom"))
	if n := strings.Count(strings.TrimSpace(logs), "\n") + 1; n != 1 || !strings.Contains(logs, "req-123") || !strings.Contains(logs, `"level":"ERROR"`) {
		t.Fatalf("500 log (%d lines): %s", n, logs)
	}
}

func TestHandle(t *testing.T) {
	log, buf := newLog(slog.LevelDebug)
	rec := httptest.NewRecorder()
	Handle(log, func(w http.ResponseWriter, r *http.Request) error { return NotFound() }).ServeHTTP(rec, request())
	if rec.Code != 404 || strings.Count(rec.Body.String(), "statusCode") != 1 {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	buf.Reset()
	Handle(log, func(w http.ResponseWriter, r *http.Request) error {
		WriteJSON(w, 200, map[string]string{"ok": "yes"})
		return errors.New("late failure")
	}).ServeHTTP(rec, request())
	if rec.Code != 200 || rec.Body.String() != `{"ok":"yes"}`+"\n" {
		t.Fatalf("response changed after partial write: %d %q", rec.Code, rec.Body.String())
	}
	if n := strings.Count(strings.TrimSpace(buf.String()), "\n") + 1; n != 1 || !strings.Contains(buf.String(), "late failure") || !strings.Contains(buf.String(), `"level":"ERROR"`) {
		t.Fatalf("log: %s", buf.String())
	}

	rec = httptest.NewRecorder()
	Handle(log, func(w http.ResponseWriter, r *http.Request) error { return nil }).ServeHTTP(rec, request())
	if rec.Body.Len() != 0 {
		t.Fatalf("nil error wrote %q", rec.Body.String())
	}
}

func TestUpdateOutcome(t *testing.T) {
	if err := UpdateOutcome(1, true); err != nil {
		t.Errorf("rows=1: %v", err)
	}
	var e *Error
	if err := UpdateOutcome(0, true); !errors.As(err, &e) || e.Status != 409 {
		t.Errorf("stale: %v", err)
	}
	if err := UpdateOutcome(0, false); !errors.As(err, &e) || e.Status != 404 {
		t.Errorf("missing: %v", err)
	}
	for _, rows := range []int64{2, -1} {
		if err := UpdateOutcome(rows, true); !errors.As(err, &e) || e.Status != 500 || e.Message != "internal server error" {
			t.Errorf("rows=%d: %v", rows, err)
		}
	}
}

func TestTooManyRequestsRetryAfter(t *testing.T) {
	cases := []struct {
		after time.Duration
		want  string
	}{
		{time.Second, "1"},
		{1500 * time.Millisecond, "2"},
		{15 * time.Minute, "900"},
		{time.Millisecond, "1"},
		{0, ""},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		Write(rec, TooManyRequests(c.after))
		if rec.Code != 429 || rec.Header().Get("Retry-After") != c.want {
			t.Errorf("after %v: %d, Retry-After %q, want 429 %q", c.after, rec.Code, rec.Header().Get("Retry-After"), c.want)
		}
		if got := rec.Body.String(); got != `{"statusCode":429,"message":"too many attempts"}`+"\n" {
			t.Errorf("body %q", got)
		}
	}
	// An ordinary error carries no Retry-After.
	rec := httptest.NewRecorder()
	Write(rec, NotFound())
	if v := rec.Header().Get("Retry-After"); v != "" {
		t.Errorf("404 has Retry-After %q", v)
	}
}

func TestServiceUnavailableRetryAfter(t *testing.T) {
	rec := httptest.NewRecorder()
	Write(rec, ServiceUnavailable(5*time.Second))
	if rec.Code != 503 || rec.Header().Get("Retry-After") != "5" {
		t.Errorf("%d, Retry-After %q, want 503 \"5\"", rec.Code, rec.Header().Get("Retry-After"))
	}
	if got := rec.Body.String(); got != `{"statusCode":503,"message":"server busy"}`+"\n" {
		t.Errorf("body %q", got)
	}
}
