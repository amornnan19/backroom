// Package listquery turns the list parameters of a request (page, per_page,
// sort, cursor, ids and Refine's CrudFilters in filters) into parameterised
// SQL.
//
// SQL text is assembled only from the strings of a Resource, which are
// constants written by us, and from the fixed operator templates in this
// package. A client never names a column or an operator in SQL: it selects
// them from the Resource by exact lookup, and every client value is a bound
// parameter. Nothing here formats a client string into SQL.
package listquery

import (
	"errors"
	"fmt"
	"slices"
)

// Type is the value type of a field. It decides which operators apply and how
// a value is converted before it reaches SQL.
type Type int

const (
	Text Type = iota + 1
	UUID
	Int   // 32-bit integer column
	Money // 64-bit integer column (satang)
	Bool
	Time // timestamptz or date column
	Enum // text column with a fixed set of values
)

// Operator is a Refine CrudFilters operator.
type Operator string

const (
	OpEq           Operator = "eq"
	OpNe           Operator = "ne"
	OpEqs          Operator = "eqs"
	OpNes          Operator = "nes"
	OpLt           Operator = "lt"
	OpGt           Operator = "gt"
	OpLte          Operator = "lte"
	OpGte          Operator = "gte"
	OpIn           Operator = "in"
	OpNin          Operator = "nin"
	OpContains     Operator = "contains"
	OpNcontains    Operator = "ncontains"
	OpContainss    Operator = "containss"
	OpNcontainss   Operator = "ncontainss"
	OpStartswith   Operator = "startswith"
	OpNstartswith  Operator = "nstartswith"
	OpStartswiths  Operator = "startswiths"
	OpNstartswiths Operator = "nstartswiths"
	OpEndswith     Operator = "endswith"
	OpNendswith    Operator = "nendswith"
	OpEndswiths    Operator = "endswiths"
	OpNendswiths   Operator = "nendswiths"
	OpBetween      Operator = "between"
	OpNbetween     Operator = "nbetween"
	OpNull         Operator = "null"
	OpNnull        Operator = "nnull"
)

// typeOps lists the operators accepted for each type.
var typeOps = map[Type][]Operator{
	Text: {OpEq, OpNe, OpEqs, OpNes, OpIn, OpNin,
		OpContains, OpNcontains, OpContainss, OpNcontainss,
		OpStartswith, OpNstartswith, OpStartswiths, OpNstartswiths,
		OpEndswith, OpNendswith, OpEndswiths, OpNendswiths, OpNull, OpNnull},
	Int:   numericOps,
	Money: numericOps,
	Time:  numericOps,
	UUID:  {OpEq, OpNe, OpIn, OpNin, OpNull, OpNnull},
	Bool:  {OpEq, OpNe, OpNull, OpNnull},
	Enum:  {OpEq, OpNe, OpIn, OpNin, OpNull, OpNnull},
}

var numericOps = []Operator{OpEq, OpNe, OpLt, OpGt, OpLte, OpGte, OpIn, OpNin,
	OpBetween, OpNbetween, OpNull, OpNnull}

// known reports whether op is an operator this package knows at all.
func known(op Operator) bool {
	for _, ops := range typeOps {
		if slices.Contains(ops, op) {
			return true
		}
	}
	return false
}

// Field describes one filterable and sortable API field.
type Field struct {
	Column   string     // SQL expression, e.g. "p.category_id"; trusted, never from a client
	Type     Type       //
	Ops      []Operator // nil = every operator valid for Type
	Sortable bool
	Enum     []string // the allowed values of an Enum field
}

// allows reports whether the field accepts op.
func (f Field) allows(op Operator) bool {
	if !slices.Contains(typeOps[f.Type], op) {
		return false
	}
	return f.Ops == nil || slices.Contains(f.Ops, op)
}

// Sort is one sort key: an API field name and a direction.
type Sort struct {
	Field string
	Desc  bool
}

// Resource is the allowlist of one list endpoint. Define it once as a package
// variable and run Validate on it in a test.
type Resource struct {
	Fields      map[string]Field // key = API field name, e.g. "category.id"
	DefaultSort []Sort           // may be empty
	IDColumn    string           // e.g. "p.id"; the tie-breaker and cursor column
	AllowPage   bool
	AllowCursor bool

	// BranchColumn, e.g. "sl.branch_id", marks a tenant-scoped resource. Its
	// lists are built only with SelectScoped and CountScoped, which limit the
	// rows to one branch; Select and Count refuse it. A resource without one is
	// global and is built only with Select and Count.
	BranchColumn string
}

// Validate checks a definition. It is meant for a start-up check or a test.
func (r Resource) Validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if r.IDColumn == "" {
		bad("IDColumn is empty")
	}
	if !r.AllowPage && !r.AllowCursor {
		bad("neither AllowPage nor AllowCursor is set")
	}
	for name, f := range r.Fields {
		if name == "" {
			bad("a field has an empty name")
		}
		if f.Column == "" {
			bad("field %q: Column is empty", name)
		}
		if _, ok := typeOps[f.Type]; !ok {
			bad("field %q: unknown Type %d", name, f.Type)
			continue
		}
		for _, op := range f.Ops {
			if !slices.Contains(typeOps[f.Type], op) {
				bad("field %q: operator %q is not valid for its type", name, op)
			}
		}
		if f.Type == Enum && len(f.Enum) == 0 {
			bad("field %q: Enum field without values", name)
		}
		if f.Type != Enum && len(f.Enum) > 0 {
			bad("field %q: Enum values on a field that is not an Enum", name)
		}
	}
	if len(r.DefaultSort) > maxSortKeys {
		bad("DefaultSort has more than %d keys", maxSortKeys)
	}
	seen := map[string]bool{}
	for _, s := range r.DefaultSort {
		f, ok := r.Fields[s.Field]
		switch {
		case !ok:
			bad("DefaultSort: unknown field %q", s.Field)
		case !f.Sortable:
			bad("DefaultSort: field %q is not Sortable", s.Field)
		case seen[s.Field]:
			bad("DefaultSort: field %q twice", s.Field)
		}
		seen[s.Field] = true
	}
	return errors.Join(errs...)
}
