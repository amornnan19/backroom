// Package invitations serves /api/v1/invitations: inviting a person by email,
// listing, resending and revoking. The two public calls that use the emailed
// token (lookup and accept) are in package auth.
//
// An invitation is not a staff row. The token is made here, shown to nobody
// but the recipient (in the mail), and only its SHA-256 is stored. Invitations
// are global like staff, so a route needs its permission in any active
// assignment of the caller. Two rules guard a write:
//
//   - No escalation: the role of a new invitation grants nothing the inviter
//     does not hold in the branch.
//   - Nobody changes someone who holds more than they do: to resend or revoke
//     an invitation, the caller must hold, in its branch, everything its role
//     grants.
package invitations

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/listquery"
	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/perm"
	"github.com/amornnan19/backroom/apps/api/internal/roles"
)

const (
	basePath = "/api/v1/invitations"

	lifetime      = 7 * 24 * time.Hour
	maxEmailChars = 254

	msgRoleNotHeld = "grants a permission you do not hold"
	msgNotOpen     = "invitation is no longer open"
)

var constraints = httpx.ConstraintFields{
	"invitations_open_email_key": {Field: "email", Message: "already invited"},
}

// statusColumn is the derived status, in SQL, so it can be filtered.
const statusColumn = "(case when i.accepted_at is not null then 'accepted' " +
	"when i.revoked_at is not null then 'revoked' " +
	"when i.expires_at <= now() then 'expired' else 'pending' end)"

// resource is the allowlist of the list endpoint.
var resource = listquery.Resource{
	Fields: map[string]listquery.Field{
		"email":      {Column: "i.email", Type: listquery.Text, Sortable: true},
		"status":     {Column: statusColumn, Type: listquery.Enum, Enum: []string{"pending", "expired", "accepted", "revoked"}},
		"created_at": {Column: "i.created_at", Type: listquery.Time, Sortable: true},
		"expires_at": {Column: "i.expires_at", Type: listquery.Time, Sortable: true},
	},
	DefaultSort: []listquery.Sort{{Field: "created_at", Desc: true}},
	IDColumn:    "i.id",
	AllowPage:   true,
}

// The columns of dbgen.GetInvitationViewRow, in its field order.
const listColumns = "i.id, i.email, i.name, i.version, i.created_at, i.expires_at, i.accepted_at, i.revoked_at, " +
	statusColumn + "::text, b.id, b.code, b.name, r.id, r.name, s.id, s.name"

const listFrom = "invitations i join branches b on b.id = i.branch_id left join roles r on r.id = i.role_id join staff s on s.id = i.invited_by"

// Handler serves the invitations routes.
type Handler struct {
	pool      *pgxpool.Pool
	log       *slog.Logger
	authn     *auth.Handler
	mail      mailer.Mailer
	publicURL string
}

// New returns a Handler. publicURL is the SPA address used in the links,
// without a trailing slash. Nothing may be nil.
func New(pool *pgxpool.Pool, log *slog.Logger, authn *auth.Handler, mail mailer.Mailer, publicURL string) *Handler {
	return &Handler{pool: pool, log: log, authn: authn, mail: mail, publicURL: publicURL}
}

// Register adds the routes to r, which must come from httpx.Router.WithGuard.
func (h *Handler) Register(r *httpx.Router) {
	route := func(method, path string, access httpx.Access, fn httpx.HandlerFunc) {
		r.Handle(method, path, access, httpx.Handle(h.log, fn))
	}
	route(http.MethodGet, basePath, httpx.Require(perm.StaffList), h.list)
	route(http.MethodPost, basePath, httpx.Require(perm.StaffCreate), h.create)
	route(http.MethodPost, basePath+"/{id}/resend", httpx.Require(perm.StaffCreate), h.resend)
	route(http.MethodDelete, basePath+"/{id}", httpx.Require(perm.StaffCreate), h.revoke)
}

type invitationRole struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type invitation struct {
	ID     uuid.UUID `json:"id"`
	Email  string    `json:"email"`
	Name   string    `json:"name"`
	Branch struct {
		ID   uuid.UUID `json:"id"`
		Code string    `json:"code"`
		Name string    `json:"name"`
	} `json:"branch"`
	// Role is null for a closed invitation whose role has been deleted.
	Role      *invitationRole `json:"role"`
	Status    string          `json:"status"`
	InvitedBy struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	} `json:"invited_by"`
	ExpiresAt  time.Time  `json:"expires_at"`
	AcceptedAt *time.Time `json:"accepted_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
	Version    int32      `json:"version"`
	CreatedAt  time.Time  `json:"created_at"`
}

func timePtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	u := t.Time.UTC()
	return &u
}

func represent(v dbgen.GetInvitationViewRow) invitation {
	out := invitation{
		ID: v.ID, Email: v.Email, Name: v.Name, Status: v.Status, ExpiresAt: v.ExpiresAt.UTC(),
		AcceptedAt: timePtr(v.AcceptedAt), RevokedAt: timePtr(v.RevokedAt), Version: v.Version, CreatedAt: v.CreatedAt.UTC(),
	}
	out.Branch.ID, out.Branch.Code, out.Branch.Name = v.BranchID, v.BranchCode, v.BranchName
	if v.RoleID.Valid {
		out.Role = &invitationRole{ID: v.RoleID.UUID, Name: v.RoleName.String}
	}
	out.InvitedBy.ID, out.InvitedBy.Name = v.InviterID, v.InviterName
	return out
}

// pathID parses the {id} of the path. It is a 404, not a 422: a malformed id
// names a record that cannot exist.
func pathID(r *http.Request) (uuid.UUID, error) {
	raw := r.PathValue("id")
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 {
		return uuid.Nil, httpx.NotFound()
	}
	return id, nil
}

func fieldError(field, message string) error {
	return httpx.Validation(map[string][]string{field: {message}})
}

// list answers `GET /invitations`: a page with a total, or `?ids=` (many mode).
func (h *Handler) list(w http.ResponseWriter, r *http.Request) error {
	q, err := listquery.Parse(r.URL.Query(), resource)
	if err != nil {
		return err
	}
	ctx := r.Context()
	sql, args, err := q.Select(listColumns, listFrom, listquery.Cond{})
	if err != nil {
		return err
	}
	rows, err := h.pool.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dbgen.GetInvitationViewRow])
	if err != nil {
		return err
	}
	data := make([]invitation, len(found))
	for i, f := range found {
		data[i] = represent(f)
	}
	if q.Mode == listquery.ModeMany {
		httpx.WriteMany(w, data)
		return nil
	}
	countSQL, countArgs, err := q.Count(listFrom, listquery.Cond{})
	if err != nil {
		return err
	}
	var total int
	if err := h.pool.QueryRow(ctx, countSQL, countArgs...).Scan(&total); err != nil {
		return err
	}
	httpx.WriteList(w, data, total)
	return nil
}

type createBody struct {
	Email    string `json:"email"`
	Name     string `json:"name"`
	BranchID string `json:"branch_id"`
	RoleID   string `json:"role_id"`
}

// checkEmail returns the address to store, trimmed and lower-cased, and
// records what is wrong with it. The only rules are the shape and the length:
// one @ with text on both sides, a dot in the domain, no white space or control
// character, at most 254 characters. The address is not looked up.
func checkEmail(v *httpx.Validator, raw string) string {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" {
		v.Add("email", "is required")
		return ""
	}
	local, domain, found := strings.Cut(email, "@")
	ok := found && local != "" && !strings.Contains(domain, "@") &&
		strings.Contains(domain, ".") && !strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".") &&
		strings.IndexFunc(email, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0 &&
		utf8.ValidString(email) && utf8.RuneCountInString(email) <= maxEmailChars
	v.Check(ok, "email", "must be a valid email address")
	return email
}

func parseID(v *httpx.Validator, field, raw string) uuid.UUID {
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 {
		v.Add(field, "must be a valid uuid")
		return uuid.Nil
	}
	return id
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) error {
	var body createBody
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator()
	email := checkEmail(v, body.Email)
	name := auth.CheckPersonName(v, body.Name)
	branch := parseID(v, "branch_id", body.BranchID)
	role := parseID(v, "role_id", body.RoleID)
	if err := v.Err(); err != nil {
		return err
	}
	caller, _ := auth.FromContext(r.Context())
	if err := h.authn.ThrottleInviter(r, caller.StaffID); err != nil {
		return err
	}
	token, hash, err := auth.NewInvitationToken()
	if err != nil {
		return httpx.Internal(err)
	}
	id, err := uuid.NewV7()
	if err != nil {
		return httpx.Internal(err)
	}

	ctx := r.Context()
	var out dbgen.GetInvitationViewRow
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		mine, err := q.GetBranchAccess(ctx, dbgen.GetBranchAccessParams{StaffID: caller.StaffID, BranchID: branch})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !slices.Contains(mine.Permissions, perm.StaffCreate)) {
			return httpx.Forbidden()
		}
		if err != nil {
			return err
		}
		granted, err := q.GetRole(ctx, role)
		if errors.Is(err, pgx.ErrNoRows) {
			return fieldError("role_id", "does not exist")
		}
		if err != nil {
			return err
		}
		if !roles.Holds(mine.Permissions, granted.Permissions) {
			return fieldError("role_id", msgRoleNotHeld)
		}
		taken, err := q.StaffEmailExists(ctx, email)
		if err != nil {
			return err
		}
		if taken {
			return fieldError("email", "already exists")
		}
		err = q.InsertInvitation(ctx, dbgen.InsertInvitationParams{
			ID: id, Email: email, Name: name, BranchID: branch, RoleID: uuid.NullUUID{UUID: role, Valid: true}, InvitedBy: caller.StaffID,
			TokenHash: hash, ExpiresAt: time.Now().Add(lifetime),
		})
		if err != nil {
			return httpx.MapConstraint(err, constraints)
		}
		out, err = q.GetInvitationView(ctx, id)
		return err
	})
	if err != nil {
		return err
	}
	h.send(ctx, out, token)
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"data": represent(out)})
	return nil
}

// send mails the link, after the transaction has committed. A failure is
// logged without the address and the invitation stays: it can be resent.
func (h *Handler) send(ctx context.Context, inv dbgen.GetInvitationViewRow, token string) {
	link := h.publicURL + "/accept-invitation?token=" + token
	if err := h.mail.SendInvitation(ctx, inv.Email, inv.Name, inv.BranchName, link); err != nil {
		h.log.Warn("invitation mail failed", "request_id", httpx.RequestID(ctx))
	}
}

// lockOpen locks the invitation of the path and checks it can still be acted
// on: pending or expired, the caller holds staff:create in its branch (as
// create requires), and the caller holds there everything its role grants.
func lockOpen(r *http.Request, q *dbgen.Queries, id uuid.UUID, caller auth.Identity) (dbgen.LockInvitationRow, error) {
	ctx := r.Context()
	row, err := q.LockInvitation(ctx, id)
	if err != nil {
		return row, err // pgx.ErrNoRows is the 404
	}
	if row.AcceptedAt.Valid || row.RevokedAt.Valid {
		return row, httpx.Conflict(msgNotOpen)
	}
	mine, err := q.GetBranchAccess(ctx, dbgen.GetBranchAccessParams{StaffID: caller.StaffID, BranchID: row.BranchID})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !slices.Contains(mine.Permissions, perm.StaffCreate)) {
		return row, httpx.Forbidden()
	}
	if err != nil {
		return row, err
	}
	if !roles.Holds(mine.Permissions, row.Permissions) {
		return row, fieldError("id", roles.MsgTargetHolds)
	}
	return row, nil
}

// resend gives the invitation a new token and a new expiry, and mails it. The
// old link stops working.
func (h *Handler) resend(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	caller, _ := auth.FromContext(r.Context())
	if err := h.authn.ThrottleInviter(r, caller.StaffID); err != nil {
		return err
	}
	token, hash, err := auth.NewInvitationToken()
	if err != nil {
		return httpx.Internal(err)
	}
	ctx := r.Context()
	var out dbgen.GetInvitationViewRow
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if _, err := lockOpen(r, q, id, caller); err != nil {
			return err
		}
		if err := q.ReissueInvitation(ctx, dbgen.ReissueInvitationParams{ID: id, TokenHash: hash, ExpiresAt: time.Now().Add(lifetime)}); err != nil {
			return err
		}
		out, err = q.GetInvitationView(ctx, id)
		return err
	})
	if err != nil {
		return err
	}
	h.send(ctx, out, token)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": represent(out)})
	return nil
}

// revoke ends an invitation that is pending or expired. The link stops
// working.
func (h *Handler) revoke(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	caller, _ := auth.FromContext(r.Context())
	ctx := r.Context()
	var out dbgen.GetInvitationViewRow
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if _, err := lockOpen(r, q, id, caller); err != nil {
			return err
		}
		if err := q.RevokeInvitation(ctx, dbgen.RevokeInvitationParams{ID: id, RevokedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			return err
		}
		out, err = q.GetInvitationView(ctx, id)
		return err
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": represent(out)})
	return nil
}
