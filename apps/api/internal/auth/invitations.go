package auth

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/amornnan19/backroom/apps/api/internal/auth/password"
	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

// The two public invitation calls carry the token in the JSON body, never in
// the path: the access log records paths. Accepting is the only way a staff
// row is created over HTTP.

// One answer for a token that is unknown, used, revoked or expired.
var errBadInvitation = httpx.New(http.StatusNotFound, "invitation is not valid")

// The invitation was valid when it was read and is not any more (accepted by
// somebody else, revoked, expired, its branch closed, its address taken).
var errInvitationGone = httpx.Conflict("invitation is no longer valid")

// NewInvitationToken returns a new invitation token and the SHA-256 that is
// stored in its place.
func NewInvitationToken() (raw string, hash []byte, err error) { return newToken() }

// CheckPersonName returns the trimmed name and records what is wrong with it
// on field `name`: 1 to 100 characters, valid text, no control characters.
func CheckPersonName(v *httpx.Validator, raw string) string {
	name := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(name)
	v.Check(n >= 1, "name", "is required")
	v.Check(n <= 100, "name", "must be at most 100 characters")
	v.Check(utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl), "name", "contains invalid characters")
	return name
}

type invitationLookup struct {
	Email  string `json:"email"`
	Name   string `json:"name"`
	Branch struct {
		Code string `json:"code"`
		Name string `json:"name"`
	} `json:"branch"`
	Role struct {
		Name string `json:"name"`
	} `json:"role"`
	ExpiresAt time.Time `json:"expires_at"`
}

// liveInvitation is the throttle and the cheap read both public calls start
// with. A token that cannot be one made by newToken is refused without either.
func (h *Handler) liveInvitation(r *http.Request, token string, now time.Time) (dbgen.GetLiveInvitationByTokenRow, error) {
	if !tokenShape(token) {
		return dbgen.GetLiveInvitationByTokenRow{}, errBadInvitation
	}
	if err := h.reserve(r, now, invitationKey(ClientAddr(r, h.opts.TrustProxy))); err != nil {
		return dbgen.GetLiveInvitationByTokenRow{}, err
	}
	row, err := dbgen.New(h.pool).GetLiveInvitationByToken(r.Context(), dbgen.GetLiveInvitationByTokenParams{TokenHash: hashToken(token), ExpiresAt: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, errBadInvitation
	}
	return row, err
}

// lookupInvitation is POST /auth/invitations/lookup: what a live token invites
// to, so the page can say who is invited where.
func (h *Handler) lookupInvitation(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Token string `json:"token"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		return err
	}
	if in.Token == "" {
		v := httpx.NewValidator()
		v.Add("token", "is required")
		return v.Err()
	}
	row, err := h.liveInvitation(r, in.Token, time.Now())
	if err != nil {
		return err
	}
	out := invitationLookup{Email: row.Email, Name: row.Name, ExpiresAt: row.ExpiresAt.UTC()}
	out.Branch.Code, out.Branch.Name, out.Role.Name = row.BranchCode, row.BranchName, row.RoleName
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": out})
	return nil
}

// acceptInvitation is POST /auth/invitations/accept. It follows resetPassword's
// order: throttle, a cheap token read (no hash), the password policy, the
// hash outside any transaction, then one transaction that locks the
// invitation and creates the account. It does not sign anybody in.
func (h *Handler) acceptInvitation(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Token    string  `json:"token"`
		Password string  `json:"password"`
		Name     *string `json:"name"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		return err
	}
	if in.Token == "" || in.Password == "" {
		v := httpx.NewValidator()
		v.Check(in.Token != "", "token", "is required")
		v.Check(in.Password != "", "password", "is required")
		return v.Err()
	}
	ctx := r.Context()
	now := time.Now()
	inv, err := h.liveInvitation(r, in.Token, now)
	if err != nil {
		return err
	}
	name := inv.Name
	if in.Name != nil {
		v := httpx.NewValidator()
		name = CheckPersonName(v, *in.Name)
		if err := v.Err(); err != nil {
			return err
		}
	}
	if err := newPasswordErrors("password", in.Password, inv.Email); err != nil {
		return err
	}
	// Hashed before the transaction, so no transaction or pool connection is
	// held during the hash.
	hash, err := password.Hash(ctx, in.Password)
	if err != nil {
		return err
	}
	err = h.tx(ctx, func(q *dbgen.Queries) error {
		got, err := q.GetInvitationForAccept(ctx, inv.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errInvitationGone
		}
		if err != nil {
			return err
		}
		if got.AcceptedAt.Valid || got.RevokedAt.Valid || !now.Before(got.ExpiresAt) || !got.BranchActive || !got.RoleID.Valid {
			return errInvitationGone
		}
		staffID := newID()
		err = q.InsertStaff(ctx, dbgen.InsertStaffParams{ID: staffID, Email: got.Email, Name: name, PasswordHash: hash})
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return errInvitationGone // somebody with this address joined meanwhile
		}
		if err != nil {
			return err
		}
		if _, err := q.UpsertStaffBranch(ctx, dbgen.UpsertStaffBranchParams{ID: newID(), StaffID: staffID, BranchID: got.BranchID, RoleID: got.RoleID.UUID}); err != nil {
			return err
		}
		n, err := q.MarkInvitationAccepted(ctx, dbgen.MarkInvitationAcceptedParams{
			ID: got.ID, TokenHash: hashToken(in.Token), AcceptedAt: pgtype.Timestamptz{Time: now, Valid: true}, AcceptedStaffID: uuid.NullUUID{UUID: staffID, Valid: true},
		})
		if err != nil {
			return err
		}
		if n != 1 {
			return errInvitationGone
		}
		return nil
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
