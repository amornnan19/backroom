package listquery

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// errValue is a conversion failure. Its message never contains the value.
var errValue = errors.New("invalid value")

func badValue(msg string) error { return errors.New(msg) }

// scalar converts one client value to the Go value that is bound as a
// parameter. It is strict: anything that is not exactly the expected shape is
// an error, and nothing is coerced.
func scalar(f Field, v any) (any, error) {
	switch f.Type {
	case Text:
		s, ok := v.(string)
		if !ok {
			return nil, badValue("value must be a string")
		}
		if utf8.RuneCountInString(s) > maxStringLen {
			return nil, badValue("value is too long")
		}
		if strings.IndexByte(s, 0) >= 0 {
			return nil, badValue("value must not contain a NUL character")
		}
		return s, nil
	case Enum:
		s, ok := v.(string)
		if !ok || !slices.Contains(f.Enum, s) {
			return nil, badValue("value is not one of the allowed values")
		}
		return s, nil
	case UUID:
		s, ok := v.(string)
		if !ok {
			return nil, badValue("value must be a uuid")
		}
		id, err := parseUUID(s)
		if err != nil {
			return nil, badValue("value must be a uuid")
		}
		return id.String(), nil
	case Int:
		n, err := integer(v, 32)
		if err != nil {
			return nil, err
		}
		return int32(n), nil
	case Money:
		return integer(v, 64)
	case Bool:
		switch x := v.(type) {
		case bool:
			return x, nil
		case string:
			switch x {
			case "true":
				return true, nil
			case "false":
				return false, nil
			}
		}
		return nil, badValue("value must be true or false")
	case Time:
		s, ok := v.(string)
		if !ok {
			return nil, badValue("value must be an RFC 3339 time with a zone")
		}
		// A bare date is rejected on purpose: it has no zone, and reading it as UTC
		// would shift a Bangkok day by seven hours.
		t, err := time.Parse(time.RFC3339, s)
		if err != nil || t.Year() < 1 {
			return nil, badValue("value must be an RFC 3339 time with a zone")
		}
		return t, nil
	}
	return nil, errValue
}

// parseUUID accepts only the canonical 36-character form.
func parseUUID(s string) (uuid.UUID, error) {
	if len(s) != 36 {
		return uuid.Nil, errValue
	}
	return uuid.Parse(s)
}

// integer accepts a JSON integer or a string of digits with an optional
// leading "-", within the given bit size.
func integer(v any, bits int) (int64, error) {
	var s string
	switch x := v.(type) {
	case json.Number:
		s = x.String()
	case string:
		s = x
	default:
		return 0, badValue("value must be an integer")
	}
	digits := strings.TrimPrefix(s, "-")
	if digits == "" || strings.IndexFunc(digits, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return 0, badValue("value must be an integer")
	}
	n, err := strconv.ParseInt(s, 10, bits)
	if err != nil {
		return 0, badValue("value is out of range")
	}
	return n, nil
}

// list converts the items of an in/nin value into a typed slice.
func list(f Field, v any) (any, error) {
	items, ok := v.([]any)
	if !ok {
		return nil, badValue("value must be an array")
	}
	if len(items) < 1 || len(items) > maxListItems {
		return nil, badValue("value must have 1 to 100 items")
	}
	vals := make([]any, len(items))
	for i, it := range items {
		c, err := scalar(f, it)
		if err != nil {
			return nil, err
		}
		vals[i] = c
	}
	switch f.Type {
	case Int:
		return typed[int32](vals), nil
	case Money:
		return typed[int64](vals), nil
	case Bool:
		return typed[bool](vals), nil
	case Time:
		return typed[time.Time](vals), nil
	default: // Text, UUID, Enum
		return typed[string](vals), nil
	}
}

func typed[T any](vals []any) []T {
	out := make([]T, len(vals))
	for i, v := range vals {
		out[i] = v.(T)
	}
	return out
}

// pair converts the two items of a between/nbetween value and checks the
// order.
func pair(f Field, v any) (lo, hi any, err error) {
	items, ok := v.([]any)
	if !ok || len(items) != 2 {
		return nil, nil, badValue("value must be an array of 2 items")
	}
	if lo, err = scalar(f, items[0]); err != nil {
		return nil, nil, err
	}
	if hi, err = scalar(f, items[1]); err != nil {
		return nil, nil, err
	}
	var inOrder bool
	switch a := lo.(type) {
	case int32:
		inOrder = a <= hi.(int32)
	case int64:
		inOrder = a <= hi.(int64)
	case time.Time:
		inOrder = !a.After(hi.(time.Time))
	default:
		return nil, nil, errValue
	}
	if !inOrder {
		return nil, nil, badValue("the lower bound must not exceed the upper bound")
	}
	return lo, hi, nil
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
