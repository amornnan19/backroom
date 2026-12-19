package roles

import (
	"errors"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/perm"
)

// assignmentTarget parses the path of an assignment and refuses the caller's
// own: nobody changes or removes their own role. The branch was already
// checked by the guard (httpx.InPathBranch).
func assignmentTarget(r *http.Request) (staff, branch uuid.UUID, caller auth.Identity, err error) {
	if staff, err = pathID(r, "staffId"); err != nil {
		return
	}
	if branch, err = pathID(r, "branchId"); err != nil {
		return
	}
	caller, _ = auth.FromContext(r.Context())
	if staff == caller.StaffID {
		err = fieldError("role_id", msgOwnRole)
	}
	return
}

// callerInBranch returns the permissions the caller holds in the branch, read
// in the transaction. No assignment (it was removed since the guard ran) is a
// 403.
func callerInBranch(r *http.Request, q *dbgen.Queries, caller auth.Identity, branch uuid.UUID) ([]string, error) {
	got, err := q.GetBranchAccess(r.Context(), dbgen.GetBranchAccessParams{StaffID: caller.StaffID, BranchID: branch})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !slices.Contains(got.Permissions, perm.StaffEdit)) {
		return nil, httpx.Forbidden()
	}
	return got.Permissions, err
}

// holdsTargetsRole is the rule that nobody changes someone who holds more than
// they do, for an assignment: what the target's current role in the branch
// grants must be held by the caller's role there. A target with no assignment
// in the branch holds nothing.
func holdsTargetsRole(r *http.Request, q *dbgen.Queries, mine []string, staff, branch uuid.UUID) error {
	theirs, err := q.GetAssignmentPermissions(r.Context(), dbgen.GetAssignmentPermissionsParams{StaffID: staff, BranchID: branch})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !Holds(mine, theirs) {
		return fieldError("role_id", MsgTargetHolds)
	}
	return nil
}

// assign answers `PUT /staff/{staffId}/branches/{branchId}`: it gives the
// staff member the role in the branch, replacing the one they had there.
func (h *Handler) assign(w http.ResponseWriter, r *http.Request) error {
	staff, branch, caller, err := assignmentTarget(r)
	if err != nil {
		return err
	}
	var body struct {
		RoleID *string `json:"role_id"`
	}
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		return err
	}
	if body.RoleID == nil {
		return fieldError("role_id", "is required")
	}
	roleID, err := uuid.Parse(*body.RoleID)
	if err != nil || len(*body.RoleID) != 36 {
		return fieldError("role_id", "must be a valid uuid")
	}
	id, err := newID()
	if err != nil {
		return err
	}

	type assignment struct {
		StaffID  uuid.UUID `json:"staff_id"`
		BranchID uuid.UUID `json:"branch_id"`
		Role     struct {
			ID   uuid.UUID `json:"id"`
			Name string    `json:"name"`
		} `json:"role"`
		Version int32 `json:"version"`
	}
	var out assignment
	err = h.tx(r, func(q *dbgen.Queries) error {
		mine, err := callerInBranch(r, q, caller, branch)
		if err != nil {
			return err
		}
		exists, err := q.StaffExists(r.Context(), staff)
		if err != nil {
			return err
		}
		if !exists {
			return httpx.NotFound()
		}
		if err := holdsTargetsRole(r, q, mine, staff, branch); err != nil {
			return err
		}
		target, err := q.GetRole(r.Context(), roleID)
		if errors.Is(err, pgx.ErrNoRows) {
			return fieldError("role_id", "does not exist")
		}
		if err != nil {
			return err
		}
		if notHeld(target.Permissions, mine) {
			return fieldError("role_id", msgRoleNotHeld)
		}
		row, err := q.UpsertStaffBranch(r.Context(), dbgen.UpsertStaffBranchParams{ID: id, StaffID: staff, BranchID: branch, RoleID: roleID})
		if err != nil {
			return err
		}
		if err := keepsManagers(r, q, "role_id"); err != nil {
			return err
		}
		out = assignment{StaffID: row.StaffID, BranchID: row.BranchID, Version: row.Version}
		out.Role.ID, out.Role.Name = target.ID, target.Name
		return nil
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": out})
	return nil
}

// unassign answers `DELETE /staff/{staffId}/branches/{branchId}`.
func (h *Handler) unassign(w http.ResponseWriter, r *http.Request) error {
	staff, branch, caller, err := assignmentTarget(r)
	if err != nil {
		return err
	}
	err = h.tx(r, func(q *dbgen.Queries) error {
		mine, err := callerInBranch(r, q, caller, branch)
		if err != nil {
			return err
		}
		if err := holdsTargetsRole(r, q, mine, staff, branch); err != nil {
			return err
		}
		n, err := q.DeleteStaffBranch(r.Context(), dbgen.DeleteStaffBranchParams{StaffID: staff, BranchID: branch})
		if err != nil {
			return err
		}
		if n == 0 {
			return httpx.NotFound()
		}
		return keepsManagers(r, q, "role_id")
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"staff_id": staff, "branch_id": branch}})
	return nil
}
