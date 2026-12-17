package httpx

import "strings"

// Validator collects field errors. The zero value is not usable; call
// NewValidator.
type Validator struct{ fields map[string][]string }

func NewValidator() *Validator { return &Validator{fields: map[string][]string{}} }

// Add records a message for field. Messages on one field keep their order.
func (v *Validator) Add(field, message string) {
	v.fields[field] = append(v.fields[field], message)
}

// Check records the message when ok is false.
func (v *Validator) Check(ok bool, field, message string) {
	if !ok {
		v.Add(field, message)
	}
}

// Required records "is required" when value is empty after trimming spaces.
func (v *Validator) Required(field, value string) {
	v.Check(strings.TrimSpace(value) != "", field, "is required")
}

// Err returns nil, or a 422 Validation error with the collected fields.
func (v *Validator) Err() error {
	if len(v.fields) == 0 {
		return nil
	}
	// A copy, so a later Add cannot change an error already returned.
	fields := make(map[string][]string, len(v.fields))
	for k, msgs := range v.fields {
		fields[k] = append([]string(nil), msgs...)
	}
	return Validation(fields)
}
