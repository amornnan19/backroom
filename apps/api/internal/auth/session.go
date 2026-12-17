package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

// CookieName is the session cookie over plain http (COOKIE_SECURE=false);
// SecureCookieName is its name when the cookie is Secure.
const (
	CookieName       = "backroom_session"
	SecureCookieName = "__Host-backroom_session"
)

// Identity is who a request belongs to, put in the context by Authenticated.
type Identity struct {
	StaffID   uuid.UUID
	SessionID uuid.UUID
	CSRFToken string

	lastSeen time.Time
}

type identityKey struct{}

// FromContext returns the identity stored by Authenticated.
func FromContext(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(identityKey{}).(Identity)
	return id, ok
}

func (h *Handler) setCookie(w http.ResponseWriter, token string, expires, now time.Time) {
	maxAge := int(math.Ceil(expires.Sub(now).Seconds()))
	if maxAge <= 0 {
		maxAge = -1
	}
	h.writeCookie(w, token, maxAge)
}

func (h *Handler) clearCookie(w http.ResponseWriter) { h.writeCookie(w, "", -1) }

func (h *Handler) writeCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     h.cookieName(),
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.opts.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

type sessionState int

const (
	noSession      sessionState = iota // no cookie
	invalidSession                     // a cookie that is not a live session
	validSession
)

// loadSession looks up the session the request presents. An expired, idle or
// orphaned session is deleted here, so the caller only has to clear the
// cookie. It does not extend the session: only a request that passed the CSRF
// check does (see requireCSRF). err is a database failure.
func (h *Handler) loadSession(r *http.Request) (Identity, sessionState, error) {
	c, err := r.Cookie(h.cookieName())
	if err != nil || c.Value == "" {
		return Identity{}, noSession, nil
	}
	if !tokenShape(c.Value) {
		return Identity{}, invalidSession, nil
	}
	ctx := r.Context()
	q := dbgen.New(h.pool)
	s, err := q.GetSessionByTokenHash(ctx, hashToken(c.Value))
	if errors.Is(err, pgx.ErrNoRows) {
		return Identity{}, invalidSession, nil
	}
	if err != nil {
		return Identity{}, noSession, err
	}
	now := time.Now()
	if !now.Before(s.ExpiresAt) || !now.Before(s.LastSeenAt.Add(idleTimeout)) || !s.StaffActive {
		if err := q.DeleteSession(ctx, s.ID); err != nil {
			return Identity{}, noSession, err
		}
		return Identity{}, invalidSession, nil
	}
	return Identity{StaffID: s.StaffID, SessionID: s.ID, CSRFToken: s.CsrfToken, lastSeen: s.LastSeenAt}, validSession, nil
}

// Authenticated is the only way to build an authenticated route: it answers 401
// unless the request carries a live session (clearing a cookie that is not
// one), stores the Identity in the context, refuses an unsafe request whose
// X-CSRF-Token is not the session's, and then refreshes last_seen_at. The two
// steps are not exported on their own, so a route cannot load a session
// without the CSRF check and the touch.
func (h *Handler) Authenticated(next http.Handler) http.Handler {
	return h.requireSession(h.requireCSRF(next))
}

// requireSession answers 401 unless the request carries a live session, and
// otherwise stores the Identity in the context.
func (h *Handler) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, state, err := h.loadSession(r)
		if err != nil {
			httpx.WriteError(w, r, h.log, err)
			return
		}
		if state != validSession {
			if state == invalidSession {
				h.clearCookie(w)
			}
			httpx.Write(w, httpx.Unauthorized())
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey{}, id)))
	})
}

var errInvalidCSRF = httpx.New(http.StatusForbidden, "invalid csrf token")

// requireCSRF refuses an unsafe request whose X-CSRF-Token header is not the
// session's token, and refreshes last_seen_at for one that passes. It must run
// inside requireSession.
func (h *Handler) requireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := FromContext(r.Context())
		if !ok {
			httpx.Write(w, httpx.Unauthorized())
			return
		}
		if unsafeMethod(r.Method) && !csrfMatches(r, id) {
			httpx.Write(w, errInvalidCSRF)
			return
		}
		// Only now is the request known to come from the session's owner, so
		// only now may it keep the session alive (at most once a minute).
		if now := time.Now(); now.Sub(id.lastSeen) >= touchInterval {
			if err := dbgen.New(h.pool).TouchSession(r.Context(), dbgen.TouchSessionParams{ID: id.SessionID, LastSeenAt: now}); err != nil {
				httpx.WriteError(w, r, h.log, err)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func csrfMatches(r *http.Request, id Identity) bool {
	got := r.Header.Get("X-CSRF-Token")
	return subtle.ConstantTimeCompare([]byte(got), []byte(id.CSRFToken)) == 1
}

func unsafeMethod(m string) bool {
	switch m {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}
