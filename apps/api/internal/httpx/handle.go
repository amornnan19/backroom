package httpx

import (
	"log/slog"
	"net/http"
)

// HandlerFunc is a handler that reports failure by returning an error.
type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

// Handle adapts fn to http.Handler, sending a returned error through
// WriteError. If fn already started the response, the error is only logged:
// appending an error body would corrupt what the client has received.
func Handle(log *slog.Logger, fn HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tw := &trackingWriter{ResponseWriter: w}
		err := fn(tw, r)
		if err == nil {
			return
		}
		if cancelled(r, err) && tw.wrote {
			// Normal for a stream: the client disconnected.
			logOrDefault(log).Debug("request cancelled", "request_id", RequestID(r.Context()))
			return
		}
		if tw.wrote {
			logOrDefault(log).Error("handler failed after writing a response", "error", err, "request_id", RequestID(r.Context()))
			return
		}
		WriteError(tw, r, log, err)
	})
}

type trackingWriter struct {
	http.ResponseWriter
	wrote bool
}

func (t *trackingWriter) WriteHeader(code int) {
	t.wrote = true
	t.ResponseWriter.WriteHeader(code)
}

func (t *trackingWriter) Write(b []byte) (int, error) {
	t.wrote = true
	return t.ResponseWriter.Write(b)
}

func (t *trackingWriter) Unwrap() http.ResponseWriter { return t.ResponseWriter }

// FlushError marks the response as started: a flush sends the headers.
func (t *trackingWriter) FlushError() error {
	t.wrote = true
	return http.NewResponseController(t.ResponseWriter).Flush()
}

func (t *trackingWriter) Flush() { _ = t.FlushError() }
