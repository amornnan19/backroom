package auth

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/amornnan19/backroom/apps/api/internal/auth/password"
	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

// errBadLogin is the one answer to every failed login, whatever the reason.
var errBadLogin = httpx.New(http.StatusUnauthorized, "invalid email or password")

type branchJSON struct {
	ID   uuid.UUID `json:"id"`
	Code string    `json:"code"`
	Name string    `json:"name"`
	Role string    `json:"role"`
}

type meJSON struct {
	ID        uuid.UUID    `json:"id"`
	Email     string       `json:"email"`
	Name      string       `json:"name"`
	Locale    string       `json:"locale"`
	CSRFToken string       `json:"csrf_token,omitempty"`
	Branches  []branchJSON `json:"branches"`
}

func me(q *dbgen.Queries, r *http.Request, s dbgen.GetStaffRow, csrf string) (meJSON, error) {
	branches, err := q.ListStaffBranches(r.Context(), s.ID)
	if err != nil {
		return meJSON{}, err
	}
	out := meJSON{ID: s.ID, Email: s.Email, Name: s.Name, Locale: s.Locale, CSRFToken: csrf, Branches: make([]branchJSON, 0, len(branches))}
	for _, b := range branches {
		out.Branches = append(out.Branches, branchJSON{ID: b.ID, Code: b.Code, Name: b.Name, Role: b.Role})
	}
	return out, nil
}

// normalizeEmail trims and lower-cases the address a client typed.
func normalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func (h *Handler) login(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		return err
	}
	email := normalizeEmail(in.Email)
	v := httpx.NewValidator()
	v.Check(email != "", "email", "is required")
	v.Check(len(email) <= maxEmailBytes, "email", "must be at most 254 characters")
	v.Check(in.Password != "", "password", "is required")
	if err := v.Err(); err != nil {
		return err
	}

	ctx := r.Context()
	addr := ClientAddr(r, h.opts.TrustProxy)
	now := time.Now()
	if err := h.reserve(r, now, accountKey(email), addressKey(addr)); err != nil {
		return err
	}

	pw := in.Password
	if len(pw) > password.MaxBytes {
		pw = "" // never matches a real hash, and costs the same as any other failure
	}
	q := dbgen.New(h.pool)
	staff, err := q.GetStaffByEmail(ctx, email)
	found := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var ok, rehash bool
	if found {
		var verr error
		ok, rehash, verr = password.Verify(ctx, pw, staff.PasswordHash)
		if errors.Is(verr, password.ErrInvalidHash) {
			// An unusable stored hash costs the same as a wrong password.
			verr = password.VerifyDummy(ctx, pw)
		}
		if verr != nil {
			return verr
		}
	} else if err := password.VerifyDummy(ctx, pw); err != nil {
		return err
	}
	if !found || !ok || !staff.IsActive {
		h.log.Info("login failed", "request_id", httpx.RequestID(ctx), "addr", addr)
		return errBadLogin
	}

	// The hash the session creation must still find in the staff row.
	verified := staff.PasswordHash
	if rehash {
		if verified, err = h.rehash(r, staff.ID, in.Password, staff.PasswordHash); err != nil {
			return err
		}
	}

	token, hash, err := newToken()
	if err != nil {
		return httpx.Internal(err)
	}
	csrf, err := newCSRFToken()
	if err != nil {
		return httpx.Internal(err)
	}
	expires := now.Add(absoluteLifetime)
	var body meJSON
	err = h.tx(ctx, func(q *dbgen.Queries) error {
		// First, and in this order everywhere (staff row, sessions, throttle
		// rows): a password change or reset updates the staff row, so it either
		// finishes before this check (and the hash no longer matches) or waits for
		// this transaction and then deletes the session made here.
		cur, err := q.LockStaffForShare(ctx, staff.ID)
		if err != nil {
			return err
		}
		if cur.PasswordHash != verified || !cur.IsActive {
			return errBadLogin
		}
		if err := q.DeleteStaleSessionsForStaff(ctx, dbgen.DeleteStaleSessionsForStaffParams{
			StaffID: staff.ID, ExpiresAt: now, LastSeenAt: now.Add(-idleTimeout),
		}); err != nil {
			return err
		}
		if err := q.CreateSession(ctx, dbgen.CreateSessionParams{
			ID: newID(), StaffID: staff.ID, TokenHash: hash, CsrfToken: csrf, CreatedAt: now,
			ExpiresAt: expires, Ip: clientIP(r, h.opts.TrustProxy), UserAgent: userAgent(r),
		}); err != nil {
			return err
		}
		if err := h.release(q, r, email, addr); err != nil {
			return err
		}
		body, err = me(q, r, dbgen.GetStaffRow{ID: staff.ID, Email: staff.Email, Name: staff.Name, Locale: staff.Locale}, "")
		return err
	})
	if errors.Is(err, errBadLogin) {
		h.log.Info("login failed", "request_id", httpx.RequestID(ctx), "addr", addr)
	}
	if err != nil {
		return err
	}
	h.log.Info("login succeeded", "staff_id", staff.ID, "request_id", httpx.RequestID(ctx))
	h.setCookie(w, token, expires, now)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": body})
	return nil
}

func newID() uuid.UUID {
	id, err := uuid.NewV7()
	if err != nil {
		panic(err) // crypto/rand failed: nothing safe can continue
	}
	return id
}

// rehash upgrades a hash made with old parameters and returns the hash the
// staff row should now hold for this password: the new one, or the one another
// login stored first, or old when the upgrade failed or the password changed
// meanwhile (then the session creation refuses the login, as it must). A
// failed upgrade never fails the login: the old hash keeps working. An error
// is returned only when the password could not be checked against the hash
// another login stored (no hashing slot, or the request ended).
func (h *Handler) rehash(r *http.Request, id uuid.UUID, pw, old string) (string, error) {
	ctx := r.Context()
	q := dbgen.New(h.pool)
	fresh, err := password.Hash(ctx, pw)
	var n int64
	if err == nil {
		n, err = q.RehashStaffPassword(ctx, dbgen.RehashStaffPasswordParams{ID: id, NewHash: fresh, OldHash: old})
	}
	if err != nil {
		h.log.Warn("password rehash failed", "staff_id", id, "request_id", httpx.RequestID(ctx))
		return old, nil
	}
	if n == 1 {
		return fresh, nil
	}
	// Another login rehashed first, or the password changed: read what is
	// stored now and accept it only if this password matches it.
	cur, err := q.GetStaff(ctx, id)
	if err != nil {
		return "", err
	}
	if cur.PasswordHash == old {
		return old, nil
	}
	ok, _, err := password.Verify(ctx, pw, cur.PasswordHash)
	if err != nil && !errors.Is(err, password.ErrInvalidHash) {
		return "", err
	}
	if err != nil || !ok {
		return old, nil // the password was changed: the re-check refuses this login
	}
	return cur.PasswordHash, nil
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) error {
	id, state, err := h.loadSession(r)
	if err != nil {
		return err
	}
	if state == validSession {
		if !csrfMatches(r, id) {
			return errInvalidCSRF
		}
		if err := dbgen.New(h.pool).DeleteSession(r.Context(), id.SessionID); err != nil {
			return err
		}
	}
	h.clearCookie(w)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) error {
	id, _ := FromContext(r.Context())
	q := dbgen.New(h.pool)
	s, err := q.GetStaff(r.Context(), id.StaffID)
	if err != nil {
		return err
	}
	body, err := me(q, r, s, id.CSRFToken)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": body})
	return nil
}

func (h *Handler) updateMe(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name   *string `json:"name"`
		Locale *string `json:"locale"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		return err
	}
	v := httpx.NewValidator()
	arg := dbgen.UpdateStaffProfileParams{}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		n := utf8.RuneCountInString(name)
		v.Check(n >= 1, "name", "is required")
		v.Check(n <= 100, "name", "must be at most 100 characters")
		v.Check(utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl), "name", "contains invalid characters")
		arg.Name = pgtype.Text{String: name, Valid: true}
	}
	if in.Locale != nil {
		v.Check(slices.Contains([]string{"th", "en"}, *in.Locale), "locale", "must be th or en")
		arg.Locale = pgtype.Text{String: *in.Locale, Valid: true}
	}
	if err := v.Err(); err != nil {
		return err
	}
	ctx := r.Context()
	id, _ := FromContext(ctx)
	arg.ID = id.StaffID
	var body meJSON
	err := h.tx(ctx, func(q *dbgen.Queries) error {
		if err := q.UpdateStaffProfile(ctx, arg); err != nil {
			return err
		}
		s, err := q.GetStaff(ctx, id.StaffID)
		if err != nil {
			return err
		}
		body, err = me(q, r, s, "")
		return err
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": body})
	return nil
}

func (h *Handler) permissions(w http.ResponseWriter, r *http.Request) error {
	vals := r.Header.Values("X-Branch-Id")
	if len(vals) == 0 || (len(vals) == 1 && vals[0] == "") {
		return httpx.Validation(map[string][]string{"X-Branch-Id": {"is required"}})
	}
	var branchID uuid.UUID
	var err error
	if len(vals) == 1 {
		branchID, err = uuid.Parse(vals[0])
	}
	if len(vals) != 1 || err != nil || len(vals[0]) != 36 {
		return httpx.Validation(map[string][]string{"X-Branch-Id": {"must be a valid uuid"}})
	}
	id, _ := FromContext(r.Context())
	got, err := dbgen.New(h.pool).GetStaffBranchRole(r.Context(), dbgen.GetStaffBranchRoleParams{StaffID: id.StaffID, BranchID: branchID})
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.Forbidden() // not assigned, or the branch is inactive
	}
	if err != nil {
		return err
	}
	perms := slices.Clone(got.Permissions)
	if perms == nil {
		perms = []string{}
	}
	slices.Sort(perms)
	// What the member may do to global data: the union over every active
	// assignment (the header is ignored there).
	global, err := dbgen.New(h.pool).GlobalPermissions(r.Context(), id.StaffID)
	if err != nil {
		return err
	}
	if global == nil {
		global = []string{}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"branch_id": branchID, "role": got.Role, "permissions": perms, "global_permissions": global,
	}})
	return nil
}
