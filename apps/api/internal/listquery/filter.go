package listquery

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
)

const (
	opAnd Operator = "and"
	opOr  Operator = "or"
)

// cond is a parsed filter: a leaf (group == "") or an and/or group. A leaf's
// column comes from the Resource and its args are already converted.
type cond struct {
	group Operator
	kids  []cond

	col  string
	op   Operator
	args []any
}

// like describes the LIKE-family operators.
type like struct {
	kind  byte // 'c' contains, 's' starts with, 'e' ends with
	exact bool // case-sensitive: like instead of ilike
	neg   bool
}

var likeOps = map[Operator]like{
	OpContains:     {'c', false, false},
	OpNcontains:    {'c', false, true},
	OpContainss:    {'c', true, false},
	OpNcontainss:   {'c', true, true},
	OpStartswith:   {'s', false, false},
	OpNstartswith:  {'s', false, true},
	OpStartswiths:  {'s', true, false},
	OpNstartswiths: {'s', true, true},
	OpEndswith:     {'e', false, false},
	OpNendswith:    {'e', false, true},
	OpEndswiths:    {'e', true, false},
	OpNendswiths:   {'e', true, true},
}

// filterParser holds the state of one parse.
type filterParser struct {
	r      Resource
	leaves int
}

func filterErr(path, msg string) error {
	if path != "" {
		msg = "condition " + path + ": " + msg
	}
	return fail("filters", msg)
}

// parseFilters decodes the filters parameter.
func parseFilters(raw string, r Resource) ([]cond, error) {
	if len(raw) > maxFiltersBytes {
		return nil, filterErr("", "filters is too long")
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var items []json.RawMessage
	if err := dec.Decode(&items); err != nil || !strings.HasPrefix(strings.TrimSpace(raw), "[") {
		return nil, filterErr("", "filters must be a JSON array")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, filterErr("", "filters must be a JSON array")
	}
	p := &filterParser{r: r}
	return p.list(items, "", 0)
}

// list parses the members of an array; depth is the number of groups around
// it.
func (p *filterParser) list(items []json.RawMessage, path string, depth int) ([]cond, error) {
	out := make([]cond, 0, len(items))
	for i, raw := range items {
		at := strconv.Itoa(i + 1)
		if path != "" {
			at = path + "." + at
		}
		c, err := p.one(raw, at, depth)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// one parses a leaf or a group.
func (p *filterParser) one(raw json.RawMessage, path string, depth int) (cond, error) {
	var obj map[string]json.RawMessage
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) || json.Unmarshal(raw, &obj) != nil {
		return cond{}, filterErr(path, "must be an object")
	}
	for k := range obj {
		if k != "field" && k != "operator" && k != "value" && k != "key" {
			return cond{}, filterErr(path, "unknown key")
		}
	}
	var op Operator
	if err := json.Unmarshal(obj["operator"], &op); err != nil {
		return cond{}, filterErr(path, "operator must be a string")
	}
	// Refine may attach a "key" to a group. It is accepted there as a string and
	// ignored; anywhere else it is an unknown key.
	if raw, ok := obj["key"]; ok {
		var s string
		if (op != opAnd && op != opOr) || json.Unmarshal(raw, &s) != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return cond{}, filterErr(path, "unknown key")
		}
	}
	if op == opAnd || op == opOr {
		return p.group(op, obj, path, depth)
	}
	return p.leaf(op, obj, path)
}

func (p *filterParser) group(op Operator, obj map[string]json.RawMessage, path string, depth int) (cond, error) {
	if _, ok := obj["field"]; ok {
		return cond{}, filterErr(path, "a group has no field")
	}
	if depth+1 > maxGroupDepth {
		return cond{}, filterErr(path, "groups are nested too deeply")
	}
	var items []json.RawMessage
	val := bytes.TrimSpace(obj["value"])
	if !bytes.HasPrefix(val, []byte("[")) || json.Unmarshal(val, &items) != nil {
		return cond{}, filterErr(path, "a group value must be an array")
	}
	if len(items) == 0 {
		return cond{}, filterErr(path, "a group must not be empty")
	}
	kids, err := p.list(items, path, depth+1)
	if err != nil {
		return cond{}, err
	}
	return cond{group: op, kids: kids}, nil
}

func (p *filterParser) leaf(op Operator, obj map[string]json.RawMessage, path string) (cond, error) {
	p.leaves++
	if p.leaves > maxConditions {
		return cond{}, filterErr(path, "too many conditions")
	}
	var name string
	if err := json.Unmarshal(obj["field"], &name); err != nil {
		return cond{}, filterErr(path, "field must be a string")
	}
	f, ok := p.r.Fields[name]
	if !ok {
		return cond{}, filterErr(path, "unknown field")
	}
	if !known(op) {
		return cond{}, filterErr(path, "unknown operator")
	}
	if !f.allows(op) {
		return cond{}, filterErr(path, "operator "+string(op)+" is not allowed for field "+name)
	}
	c := cond{col: f.Column, op: op}
	if op == OpNull || op == OpNnull {
		return c, nil
	}
	val, ok := obj["value"]
	if !ok {
		return cond{}, filterErr(path, "value is required")
	}
	dec := json.NewDecoder(bytes.NewReader(val))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return cond{}, filterErr(path, "value is not valid JSON")
	}
	args, err := leafArgs(f, op, v)
	if err != nil {
		return cond{}, filterErr(path, "field "+name+": "+err.Error())
	}
	c.args = args
	return c, nil
}

// leafArgs converts the value of a leaf into the arguments its template binds.
func leafArgs(f Field, op Operator, v any) ([]any, error) {
	switch op {
	case OpIn, OpNin:
		l, err := list(f, v)
		return []any{l}, err
	case OpBetween, OpNbetween:
		lo, hi, err := pair(f, v)
		return []any{lo, hi}, err
	}
	s, err := scalar(f, v)
	if err != nil {
		return nil, err
	}
	if l, ok := likeOps[op]; ok {
		esc := likeEscaper.Replace(s.(string))
		switch l.kind {
		case 'c':
			esc = "%" + esc + "%"
		case 's':
			esc += "%"
		case 'e':
			esc = "%" + esc
		}
		return []any{esc}, nil
	}
	return []any{s}, nil
}

// render appends the SQL of c to b, numbering placeholders from *n and adding
// the bound values to *args.
func (c cond) render(b *strings.Builder, n *int, args *[]any) {
	if c.group != "" {
		b.WriteByte('(')
		for i, k := range c.kids {
			if i > 0 {
				b.WriteString(" " + string(c.group) + " ")
			}
			k.render(b, n, args)
		}
		b.WriteByte(')')
		return
	}
	ph := func(v any) string {
		s := "$" + strconv.Itoa(*n)
		*n++
		*args = append(*args, v)
		return s
	}
	col := c.col
	if l, ok := likeOps[c.op]; ok {
		word := "ilike"
		if l.exact {
			word = "like"
		}
		if l.neg {
			b.WriteString("(" + col + " is null or " + col + " not " + word + " " + ph(c.args[0]) + ` escape '\')`)
		} else {
			b.WriteString(col + " " + word + " " + ph(c.args[0]) + ` escape '\'`)
		}
		return
	}
	switch c.op {
	case OpEq, OpEqs:
		b.WriteString(col + " = " + ph(c.args[0]))
	case OpNe, OpNes:
		b.WriteString(col + " is distinct from " + ph(c.args[0]))
	case OpLt:
		b.WriteString(col + " < " + ph(c.args[0]))
	case OpGt:
		b.WriteString(col + " > " + ph(c.args[0]))
	case OpLte:
		b.WriteString(col + " <= " + ph(c.args[0]))
	case OpGte:
		b.WriteString(col + " >= " + ph(c.args[0]))
	case OpIn:
		b.WriteString(col + " = any(" + ph(c.args[0]) + ")")
	case OpNin:
		b.WriteString("(" + col + " is null or " + col + " <> all(" + ph(c.args[0]) + "))")
	case OpBetween:
		lo := ph(c.args[0])
		b.WriteString(col + " between " + lo + " and " + ph(c.args[1]))
	case OpNbetween:
		lo := ph(c.args[0])
		b.WriteString("(" + col + " is null or " + col + " not between " + lo + " and " + ph(c.args[1]) + ")")
	case OpNull:
		b.WriteString(col + " is null")
	case OpNnull:
		b.WriteString(col + " is not null")
	default:
		// Unreachable: parsing only produces the operators above.
		panic("listquery: no template for operator " + string(c.op))
	}
}
