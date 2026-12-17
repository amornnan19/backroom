package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/amornnan19/backroom/apps/api/internal/auth/password"
	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

// newPasswordErrors returns the policy messages for a new password as a 422
// on field, or nil.
func newPasswordErrors(field, pw, email string) error {
	v := httpx.NewValidator()
	if pw == "" {
		v.Add(field, "is required")
	} else {
		for _, m := range password.Policy(pw, email) {
			v.Add(field, m)
		}
	}
	return v.Err()
}

// changePassword is POST /auth/password for a signed-in staff member.
func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	id, _ := FromContext(ctx)
	staff, err := dbgen.New(h.pool).GetStaff(ctx, id.StaffID)
	if err != nil {
		return err
	}
	v := httpx.NewValidator()
	v.Check(in.CurrentPassword != "", "current_password", "is required")
	if err := v.Err(); err != nil {
		return err
	}
	if err := newPasswordErrors("new_password", in.NewPassword, staff.Email); err != nil {
		return err
	}

	// A wrong current password counts against the account, like a failed login.
	now := time.Now()
	email := normalizeEmail(staff.Email)
	if err := h.reserve(r, now, accountKey(email)); err != nil {
		return err
	}
	pw := in.CurrentPassword
	if len(pw) > password.MaxBytes {
		pw = ""
	}
	ok, _, verr := password.Verify(ctx, pw, staff.PasswordHash)
	if verr != nil && !errors.Is(verr, password.ErrInvalidHash) {
		return verr
	}
	if verr != nil || !ok {
		return httpx.Validation(map[string][]string{"current_password": {"is incorrect"}})
	}
	fresh, err := password.Hash(ctx, in.NewPassword)
	if err != nil {
		return err
	}
	err = h.tx(ctx, func(q *dbgen.Queries) error {
		if err := q.SetStaffPasswordHash(ctx, dbgen.SetStaffPasswordHashParams{ID: staff.ID, PasswordHash: fresh}); err != nil {
			return err
		}
		if err := q.DeleteOtherSessions(ctx, dbgen.DeleteOtherSessionsParams{StaffID: staff.ID, ID: id.SessionID}); err != nil {
			return err
		}
		// A reset link sent before the change must not work after it.
		if err := q.DeleteOpenPasswordResets(ctx, dbgen.DeleteOpenPasswordResetsParams{StaffID: staff.ID, ExpiresAt: now}); err != nil {
			return err
		}
		return h.release(q, r, email, "")
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// forgotPassword is POST /auth/password/forgot. It validates, applies the
// throttles and queues the request; the account lookup, the reset row and the
// mail happen in a worker, so the answer (204) and the time taken do not
// depend on whether the account exists. Only the address throttle (429) can
// change the answer.
func (h *Handler) forgotPassword(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email string `json:"email"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		return err
	}
	email := normalizeEmail(in.Email)
	v := httpx.NewValidator()
	v.Check(email != "", "email", "is required")
	v.Check(len(email) <= maxEmailBytes, "email", "must be at most 254 characters")
	if err := v.Err(); err != nil {
		return err
	}

	now := time.Now()
	if err := h.reserve(r, now, forgotKey(ClientAddr(r, h.opts.TrustProxy))); err != nil {
		return err
	}
	// Per submitted email, existing or not: past the limit the answer is the
	// same 204 and nothing is queued.
	if err := h.reserve(r, now, forgotAccountKey(email)); err != nil {
		var he *httpx.Error
		if errors.As(err, &he) && he.Status == http.StatusTooManyRequests {
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		return err
	}
	h.enqueue(forgotJob{email: email, reqID: httpx.RequestID(r.Context())})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type forgotJob struct{ email, reqID string }

// enqueue hands a job to the workers. A full queue (or a handler that is
// closing) drops it with a warning, and the caller still answers 204.
func (h *Handler) enqueue(j forgotJob) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed {
		return
	}
	h.pending.Add(1) // before the send: a worker may finish the job at once
	select {
	case h.jobs <- j:
	default:
		h.pending.Add(-1)
		h.log.Warn("password reset queue full", "request_id", j.reqID)
	}
}

func (h *Handler) worker() {
	defer h.workers.Done()
	for j := range h.jobs {
		if g := h.gate.Load(); g != nil {
			<-*g
		}
		h.runForgot(j)
		h.pending.Add(-1)
	}
}

// runForgot carries out one queued request. It never panics out: a panic is
// logged without request data and the worker goes on.
func (h *Handler) runForgot(j forgotJob) {
	defer func() {
		if rec := recover(); rec != nil {
			// Only the type: a panic value can hold anything the mailer had in hand.
			h.log.Error("password reset job panicked", "type", fmt.Sprintf("%T", rec), "request_id", j.reqID)
		}
	}()
	ctx, cancel := context.WithTimeout(h.ctx, forgotJobTime)
	defer cancel()
	ctx = httpx.WithRequestID(ctx, j.reqID)

	staff, err := dbgen.New(h.pool).GetStaffByEmail(ctx, j.email)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !staff.IsActive) {
		return
	}
	if err != nil {
		h.log.Error("password reset lookup failed", "request_id", j.reqID)
		return
	}
	token, hash, err := newToken()
	if err != nil {
		h.log.Error("password reset token failed", "request_id", j.reqID)
		return
	}
	now := time.Now()
	err = h.tx(ctx, func(q *dbgen.Queries) error {
		if err := q.DeleteOpenPasswordResets(ctx, dbgen.DeleteOpenPasswordResetsParams{StaffID: staff.ID, ExpiresAt: now}); err != nil {
			return err
		}
		return q.CreatePasswordReset(ctx, dbgen.CreatePasswordResetParams{
			ID: newID(), StaffID: staff.ID, TokenHash: hash, CreatedAt: now, ExpiresAt: now.Add(resetLifetime),
		})
	})
	if err != nil {
		h.log.Error("password reset row failed", "request_id", j.reqID)
		return
	}
	link := h.opts.PublicURL + "/reset-password?token=" + token
	if err := h.mail.SendPasswordReset(ctx, staff.Email, link); err != nil {
		h.log.Warn("password reset mail failed", "request_id", j.reqID)
	}
}

var errBadResetToken = httpx.Validation(map[string][]string{"token": {"is invalid or has expired"}})

// resetPassword is POST /auth/password/reset.
func (h *Handler) resetPassword(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Token       string `json:"token"`
		NewPassword string `json:"new_password"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		return err
	}
	if in.Token == "" || in.NewPassword == "" {
		v := httpx.NewValidator()
		v.Check(in.Token != "", "token", "is required")
		v.Check(in.NewPassword != "", "new_password", "is required")
		return v.Err()
	}
	// Length rules first (no account needed); the email rule follows the lookup.
	if err := newPasswordErrors("new_password", in.NewPassword, ""); err != nil {
		return err
	}
	if !tokenShape(in.Token) {
		return errBadResetToken
	}

	ctx := r.Context()
	now := time.Now()
	// Every request that gets this far counts, whatever its token: an anonymous
	// client must not be able to keep the hashing slots busy.
	if err := h.reserve(r, now, resetKey(ClientAddr(r, h.opts.TrustProxy))); err != nil {
		return err
	}
	// A plain read decides whether the token is worth a hash. The transaction
	// below checks everything again under a lock and stays the source of truth.
	email, err := dbgen.New(h.pool).GetLivePasswordResetEmail(ctx, dbgen.GetLivePasswordResetEmailParams{TokenHash: hashToken(in.Token), ExpiresAt: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return errBadResetToken
	}
	if err != nil {
		return err
	}
	if err := newPasswordErrors("new_password", in.NewPassword, email); err != nil {
		return err
	}
	// Hashed before the transaction, so no transaction or pool connection is
	// held during the hash.
	fresh, err := password.Hash(ctx, in.NewPassword)
	if err != nil {
		return err
	}
	err = h.tx(ctx, func(q *dbgen.Queries) error {
		pr, err := q.GetPasswordResetForUpdate(ctx, hashToken(in.Token))
		if errors.Is(err, pgx.ErrNoRows) {
			return errBadResetToken
		}
		if err != nil {
			return err
		}
		if pr.UsedAt.Valid || !now.Before(pr.ExpiresAt) || !pr.StaffActive {
			return errBadResetToken
		}
		if err := newPasswordErrors("new_password", in.NewPassword, pr.Email); err != nil {
			return err
		}
		if err := q.SetStaffPasswordHash(ctx, dbgen.SetStaffPasswordHashParams{ID: pr.StaffID, PasswordHash: fresh}); err != nil {
			return err
		}
		n, err := q.MarkPasswordResetUsed(ctx, dbgen.MarkPasswordResetUsedParams{ID: pr.ID, UsedAt: pgtype.Timestamptz{Time: now, Valid: true}})
		if err != nil {
			return err
		}
		if n != 1 {
			return errBadResetToken
		}
		if err := q.DeleteStaffSessions(ctx, pr.StaffID); err != nil {
			return err
		}
		return h.release(q, r, normalizeEmail(pr.Email), "")
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
