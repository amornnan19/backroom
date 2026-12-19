package httpx

import (
	"context"
	"sync"
)

// Annotations are extra attributes for the access log line of a request. The
// access log puts them in the request context; a middleware deeper in the
// chain adds what only it knows (the branch of a tenant route) with Annotate.
type Annotations struct {
	mu    sync.Mutex
	attrs []any
}

type annotationsKey struct{}

// WithAnnotations returns a context carrying a new Annotations, and it.
func WithAnnotations(ctx context.Context) (context.Context, *Annotations) {
	a := &Annotations{}
	return context.WithValue(ctx, annotationsKey{}, a), a
}

// Annotate adds key and value to the access log line of the request. It does
// nothing when the context has no Annotations.
func Annotate(ctx context.Context, key string, value any) {
	a, ok := ctx.Value(annotationsKey{}).(*Annotations)
	if !ok {
		return
	}
	a.mu.Lock()
	a.attrs = append(a.attrs, key, value)
	a.mu.Unlock()
}

// Attrs returns the key and value pairs added so far, for slog.
func (a *Annotations) Attrs() []any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]any(nil), a.attrs...)
}
