package listquery

import (
	"runtime"
	"strings"
	"testing"
)

// A bare date has no zone. Reading it as UTC would shift a Bangkok day by
// seven hours, so it is rejected rather than guessed.
func TestDateOnlyTimeIsRejected(t *testing.T) {
	for _, v := range []string{`"2026-12-17"`, `"2026-12-17T10:00:00"`, `"17/12/2026"`} {
		_, err := Parse(vals("filters", "["+f("created_at", "gte", v)+"]"), productResource)
		if failedKey(t, err) != "filters" {
			t.Errorf("value %s: want a 422 on filters, got %v", v, err)
		}
	}
	for _, v := range []string{`"2026-12-17T00:00:00+07:00"`, `"2026-12-16T17:00:00Z"`} {
		if _, err := Parse(vals("filters", "["+f("created_at", "gte", v)+"]"), productResource); err != nil {
			t.Errorf("value %s: want accepted, got %v", v, err)
		}
	}
}

// Splitting must stop at the limit: a megabyte of commas is rejected without
// first being split into a million parts.
func TestSeparatorFloodIsRejectedCheaply(t *testing.T) {
	flood := strings.Repeat(",", 1<<20)
	for _, key := range []string{"ids", "sort"} {
		v := vals(key, flood)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := Parse(v, productResource)
		runtime.ReadMemStats(&after)
		spent := after.TotalAlloc - before.TotalAlloc
		if failedKey(t, err) != key {
			t.Errorf("%s: want a 422 on %s, got %v", key, key, err)
		}
		if spent > 1<<20 {
			t.Errorf("%s: %d bytes allocated for a rejected request", key, spent)
		}
	}
}

// Refine may attach a string "key" to a group filter. It is accepted and
// ignored there, and stays an unknown key anywhere else.
func TestGroupKeyIsAcceptedAndIgnored(t *testing.T) {
	a := f("sku", "eq", `"a"`)
	b := f("name", "eq", `"b"`)
	with, err := Parse(vals("filters", `[{"operator":"or","key":"k1","value":[`+a+`,`+b+`]}]`), productResource)
	if err != nil {
		t.Fatalf("group with key: %v", err)
	}
	without, err := Parse(vals("filters", `[{"operator":"or","value":[`+a+`,`+b+`]}]`), productResource)
	if err != nil {
		t.Fatal(err)
	}
	ws, wa := with.whereClause(1)
	os, oa := without.whereClause(1)
	if ws != os || len(wa) != len(oa) {
		t.Errorf("key changed the query: %q vs %q", ws, os)
	}
	if strings.Contains(ws, "k1") {
		t.Errorf("key reached the SQL: %q", ws)
	}
	for name, js := range map[string]string{
		"key on a leaf":   `[{"field":"sku","operator":"eq","value":"a","key":"x"}]`,
		"key not string":  `[{"operator":"or","key":1,"value":[` + a + `]}]`,
		"key is null":     `[{"operator":"or","key":null,"value":[` + a + `]}]`,
		"key is object":   `[{"operator":"or","key":{"a":1},"value":[` + a + `]}]`,
		"other extra key": `[{"operator":"or","id":"x","value":[` + a + `]}]`,
	} {
		if _, err := Parse(vals("filters", js), productResource); failedKey(t, err) != "filters" {
			t.Errorf("%s: want a 422 on filters, got %v", name, err)
		}
	}
}

func TestValidateNeedsAListMode(t *testing.T) {
	r := productResource
	r.AllowPage, r.AllowCursor = false, false
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "AllowPage") {
		t.Errorf("want a validation error about list modes, got %v", err)
	}
}
