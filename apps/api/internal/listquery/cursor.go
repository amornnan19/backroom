package listquery

import (
	"bytes"
	"encoding/base64"
	"encoding/json"

	"github.com/google/uuid"
)

type cursorBody struct {
	ID string `json:"id"`
}

// EncodeCursor returns the opaque cursor that resumes after id: base64url of
// {"id":"<uuid>"}.
func EncodeCursor(id uuid.UUID) string {
	b, _ := json.Marshal(cursorBody{ID: id.String()})
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeCursor accepts only what EncodeCursor produces.
func decodeCursor(s string) (uuid.UUID, bool) {
	if len(s) > maxCursorLen {
		return uuid.Nil, false
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return uuid.Nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var body cursorBody
	if dec.Decode(&body) != nil {
		return uuid.Nil, false
	}
	id, err := parseUUID(body.ID)
	if err != nil || EncodeCursor(id) != s {
		return uuid.Nil, false
	}
	return id, true
}

// Page splits the rows of a cursor query, which fetched perPage+1 of them,
// into the rows to return and the cursor of the next page ("" on the last
// page). id gives the id of a row.
func Page[T any](rows []T, perPage int, id func(T) uuid.UUID) (data []T, next string) {
	if len(rows) <= perPage {
		return rows, ""
	}
	return rows[:perPage], EncodeCursor(id(rows[perPage-1]))
}
