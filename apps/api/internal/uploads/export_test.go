package uploads

import (
	"context"

	"github.com/google/uuid"
)

// SetStaffID replaces how the handler learns who uploads.
func (h *Handler) SetStaffID(f func(context.Context) (uuid.UUID, bool)) { h.staffID = f }
