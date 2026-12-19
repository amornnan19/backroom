package stock_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/stock"
	"github.com/amornnan19/backroom/apps/api/internal/tenant"
)

const (
	ownerID   = "01940300-0000-7000-8000-000000000001"
	cashierID = "01940300-0000-7000-8000-000000000003"
)

// recorder is a pgx query tracer that keeps the SQL and arguments of every
// statement, in the order they were sent.
type recorder struct {
	mu    sync.Mutex
	stmts []statement
}

type statement struct {
	sql  string
	args []any
}

func (r *recorder) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stmts = append(r.stmts, statement{d.SQL, d.Args})
	return ctx
}

func (r *recorder) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (r *recorder) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stmts = nil
}

func (r *recorder) all() []statement {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.stmts)
}

// assertLedger is rule 1 of the spec: for every branch and variant the level
// equals the sum of its movements.
func assertLedger(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rows, err := pool.Query(context.Background(), `
		select coalesce(l.branch_id, m.branch_id)::text, coalesce(l.variant_id, m.variant_id)::text,
		       coalesce(l.on_hand, 0), coalesce(m.total, 0)
		from stock_levels l
		full join (select branch_id, variant_id, sum(delta) as total from stock_movements group by 1, 2) m
		  on m.branch_id = l.branch_id and m.variant_id = l.variant_id
		where coalesce(l.on_hand, 0) <> coalesce(m.total, 0)`)
	if err != nil {
		t.Errorf("assertLedger: %v", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var branch, variant string
		var onHand, total int64
		if err := rows.Scan(&branch, &variant, &onHand, &total); err != nil {
			t.Errorf("assertLedger: %v", err)
			return
		}
		t.Errorf("the level of variant %s in branch %s is %d but its movements sum to %d", variant, branch, onHand, total)
	}
}

type session struct{ token, csrf string }

// login signs in as email and returns the session and its CSRF token.
func (e *env) login(email string) session {
	e.t.Helper()
	res, err := http.Post(e.srv.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"email":"`+email+`","password":"backroom-dev-password"}`))
	if err != nil {
		e.t.Fatal(err)
	}
	res.Body.Close()
	var s session
	for _, c := range res.Cookies() {
		if c.Name == auth.CookieName {
			s.token = c.Value
		}
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/auth/me", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: s.token})
	me, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer me.Body.Close()
	var body struct {
		Data struct {
			CSRF string `json:"csrf_token"`
		}
	}
	_ = json.NewDecoder(me.Body).Decode(&body)
	s.csrf = body.Data.CSRF
	if s.token == "" || s.csrf == "" {
		e.t.Fatalf("sign in as %s: %d", email, res.StatusCode)
	}
	return s
}

// send makes a request as s in branch, with a JSON body when body is not nil.
// It is safe to call from a goroutine: it never touches t.
func (e *env) send(method, path, branch string, s session, body any) (int, []byte, error) {
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, payload)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: s.token})
	req.Header.Set("X-Branch-Id", branch)
	if method != "GET" {
		req.Header.Set("X-CSRF-Token", s.csrf)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	return res.StatusCode, b, err
}

func (e *env) call(method, path, branch string, s session, body any) (int, []byte) {
	e.t.Helper()
	status, b, err := e.send(method, path, branch, s, body)
	if err != nil {
		e.t.Fatal(err)
	}
	return status, b
}

func (e *env) owner() session { return e.login("owner@backroom.test") }

// freeVariants returns n variants that have no level in branch.
func (e *env) freeVariants(branch string, n int) []string {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(), `select id::text from product_variants
		where id not in (select variant_id from stock_levels where branch_id = $1) order by id limit $2`, branch, n)
	if err != nil {
		e.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) != n {
		e.t.Fatalf("variants without a level: %v %v", ids, err)
	}
	return ids
}

func (e *env) levelOf(branch, variant string) (onHand, reserved, version int, found bool) {
	e.t.Helper()
	err := e.pool.QueryRow(context.Background(), `select on_hand, reserved, version from stock_levels where branch_id = $1 and variant_id = $2`, branch, variant).Scan(&onHand, &reserved, &version)
	if err == pgx.ErrNoRows {
		return 0, 0, 0, false
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return onHand, reserved, version, true
}

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

type entryBody struct {
	VariantID string `json:"variant_id"`
	Delta     int    `json:"delta"`
}

func applyBody(entries ...entryBody) map[string]any { return map[string]any{"entries": entries} }

// The statements of one call: the lock on the levels comes before the first
// insert into stock_movements, orders by variant_id, and its array of ids is
// ascending, whatever order the caller gave.
func lockOrder(t *testing.T, stmts []statement) {
	t.Helper()
	lock, insert := -1, -1
	for i, s := range stmts {
		low := strings.ToLower(s.sql)
		switch {
		case strings.Contains(low, "from stock_levels") && strings.Contains(low, "for update"):
			if lock == -1 {
				lock = i
			}
		case strings.Contains(low, "insert into stock_movements"):
			if insert == -1 {
				insert = i
			}
		}
	}
	if lock == -1 || insert == -1 {
		t.Fatalf("the call sent no lock statement (%d) or no movement insert (%d) among %d statements", lock, insert, len(stmts))
	}
	if lock > insert {
		t.Errorf("the movements were inserted (statement %d) before the levels were locked (statement %d)", insert, lock)
	}
	if got := strings.ToLower(stmts[lock].sql); !strings.Contains(got, "order by variant_id") {
		t.Errorf("the lock statement does not order by variant_id: %s", stmts[lock].sql)
	}
	var ids []uuid.UUID
	for _, a := range stmts[lock].args {
		if list, ok := a.([]uuid.UUID); ok {
			ids = list
		}
	}
	if len(ids) < 2 {
		t.Fatalf("the lock statement has no list of at least two variant ids in %v", stmts[lock].args)
	}
	if !slices.IsSortedFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) }) {
		t.Errorf("the lock statement takes the variants in the order %v, want ascending", ids)
	}
}

func TestApplyLocksLevelsInAscendingVariantOrder(t *testing.T) {
	e := newEnv(t)
	s := e.owner()
	v := e.freeVariants(bkk, 3)
	// Given in descending order, with one variant twice.
	body := applyBody(entryBody{v[2], 4}, entryBody{v[0], 4}, entryBody{v[1], 4}, entryBody{v[2], 1})
	e.sql.reset()
	if status, b := e.call("POST", applyPath, bkk, s, body); status != 200 {
		t.Fatalf("apply: %d %s", status, b)
	}
	lockOrder(t, e.sql.all())
	if on, _, _, _ := e.levelOf(bkk, v[2]); on != 5 {
		t.Errorf("a variant given twice has on_hand %d, want 5", on)
	}
}

func TestAdjustmentLocksTheLevelBeforeWritingTheMovement(t *testing.T) {
	e := newEnv(t)
	s := e.owner()
	v := e.freeVariants(bkk, 1)[0]
	e.sql.reset()
	if status, b := e.call("POST", "/api/v1/stock-adjustments", bkk, s, map[string]any{"variant_id": v, "delta": 3, "note": "first"}); status != 201 {
		t.Fatalf("adjust: %d %s", status, b)
	}
	// One variant: the order within the lock cannot be seen, only that it
	// comes first and is ordered.
	lock, insert := -1, -1
	for i, st := range e.sql.all() {
		low := strings.ToLower(st.sql)
		if strings.Contains(low, "from stock_levels") && strings.Contains(low, "for update") && lock == -1 {
			lock = i
			if !strings.Contains(low, "order by variant_id") {
				t.Errorf("the lock statement does not order by variant_id: %s", st.sql)
			}
		}
		if strings.Contains(low, "insert into stock_movements") && insert == -1 {
			insert = i
		}
	}
	if lock == -1 || insert == -1 || lock > insert {
		t.Errorf("lock at statement %d, movement insert at %d: the lock must come first", lock, insert)
	}
}

func TestApplyRefusesWhatIsAProgrammingError(t *testing.T) {
	scope := tenant.Scope{} // the zero Scope
	entry := []stock.Entry{{VariantID: uuid.New(), Delta: 1, Reason: "adjustment"}}
	if _, err := stock.Apply(context.Background(), nil, scope, entry); err == nil {
		t.Error("Apply accepted the zero Scope")
	}
	e := newEnv(t)
	s := e.owner()
	v := e.freeVariants(bkk, 1)[0]
	for name, body := range map[string]any{
		"empty list": applyBody(),
		"zero delta": applyBody(entryBody{v, 0}),
		"501 lines": func() any {
			lines := make([]entryBody, 501)
			for i := range lines {
				lines[i] = entryBody{uuid.NewString(), 1}
			}
			return applyBody(lines...)
		}(),
	} {
		if status, b := e.call("POST", applyPath, bkk, s, body); status != 500 {
			t.Errorf("%s: %d %s, want 500", name, status, b)
		}
	}
	if n := e.count(`select count(*) from stock_movements where variant_id = $1`, v); n != 0 {
		t.Errorf("a refused call wrote %d movements", n)
	}
}

// Two writers touching the same three variants in opposite orders must never
// wait for each other in a circle.
func TestApplyDoesNotDeadlock(t *testing.T) {
	e := newEnv(t)
	s := e.owner()
	v := e.freeVariants(bkk, 3)
	const rounds = 100
	forward := applyBody(entryBody{v[0], 1}, entryBody{v[1], 1}, entryBody{v[2], 1})
	backward := applyBody(entryBody{v[2], 1}, entryBody{v[1], 1}, entryBody{v[0], 1})
	var wg sync.WaitGroup
	failures := make(chan string, 2*rounds)
	for _, body := range []any{forward, backward} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range rounds {
				status, b, err := e.send("POST", applyPath, bkk, s, body)
				if err != nil || status != 200 {
					failures <- fmt.Sprintf("%d %s %v", status, b, err)
				}
			}
		}()
	}
	wg.Wait()
	close(failures)
	for f := range failures {
		t.Errorf("a call failed: %s", f)
	}
	for _, id := range v {
		if on, _, _, _ := e.levelOf(bkk, id); on != 2*rounds {
			t.Errorf("variant %s has on_hand %d, want %d", id, on, 2*rounds)
		}
	}
}

// Twenty callers each take one from ten: ten succeed, ten are refused with the
// typed error, nothing goes below zero.
func TestApplyNeverGoesNegative(t *testing.T) {
	e := newEnv(t)
	s := e.owner()
	v := e.freeVariants(bkk, 1)[0]
	if status, b := e.call("POST", applyPath, bkk, s, applyBody(entryBody{v, 10})); status != 200 {
		t.Fatalf("stock up: %d %s", status, b)
	}
	var wg sync.WaitGroup
	statuses := make(chan int, 20)
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, _, err := e.send("POST", applyPath, bkk, s, applyBody(entryBody{v, -1}))
			if err != nil {
				status = -1
			}
			statuses <- status
		}()
	}
	wg.Wait()
	close(statuses)
	counts := map[int]int{}
	for st := range statuses {
		counts[st]++
	}
	// 409 is the handler's answer to *stock.Insufficient; a refusal that came
	// from the CHECK instead would be a 422.
	if counts[200] != 10 || counts[409] != 10 {
		t.Errorf("statuses = %v, want ten 200 and ten 409", counts)
	}
	if on, _, _, _ := e.levelOf(bkk, v); on != 0 {
		t.Errorf("on_hand = %d, want 0", on)
	}
	if n := e.count(`select count(*) from stock_movements where variant_id = $1`, v); n != 11 {
		t.Errorf("%d movements, want 11", n)
	}
}

// The check is on the sum, and the movements go in positive first: a negative
// line that comes before the positive one that covers it is not refused.
func TestApplyAppliesPositiveDeltasFirst(t *testing.T) {
	e := newEnv(t)
	s := e.owner()
	v := e.freeVariants(bkk, 2)

	// An empty level, [-5, +10]: the -5 alone would be refused.
	if status, b := e.call("POST", applyPath, bkk, s, applyBody(entryBody{v[0], -5}, entryBody{v[0], 10})); status != 200 {
		t.Fatalf("[-5, +10] on an empty level: %d %s", status, b)
	}
	if on, _, _, _ := e.levelOf(bkk, v[0]); on != 5 {
		t.Errorf("on_hand = %d, want 5", on)
	}
	if n := e.count(`select count(*) from stock_movements where variant_id = $1`, v[0]); n != 2 {
		t.Errorf("%d movements, want 2", n)
	}
	// The ids stay in entry order, whatever order the rows went in.
	rows, err := e.pool.Query(context.Background(), `select delta from stock_movements where variant_id = $1 order by id`, v[0])
	if err != nil {
		t.Fatal(err)
	}
	deltas, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil || !slices.Equal(deltas, []int{-5, 10}) {
		t.Errorf("deltas by id = %v %v, want [-5 10]", deltas, err)
	}

	// 10 on hand and 8 reserved: [-5, +5] never goes below the reserved stock.
	if status, b := e.call("POST", applyPath, bkk, s, applyBody(entryBody{v[1], 10})); status != 200 {
		t.Fatalf("stock up: %d %s", status, b)
	}
	if _, err := e.pool.Exec(context.Background(), `update stock_levels set reserved = 8 where branch_id = $1 and variant_id = $2`, bkk, v[1]); err != nil {
		t.Fatal(err)
	}
	if status, b := e.call("POST", applyPath, bkk, s, applyBody(entryBody{v[1], -5}, entryBody{v[1], 5})); status != 200 {
		t.Errorf("[-5, +5] with 8 reserved: %d %s", status, b)
	}
	if on, res, _, _ := e.levelOf(bkk, v[1]); on != 10 || res != 8 {
		t.Errorf("on_hand %d reserved %d, want 10 and 8", on, res)
	}
	assertLedger(t, e.pool)
}

// A sum that does not cover itself is still refused, and nothing is written,
// not even the level.
func TestApplyRefusesASumBelowZero(t *testing.T) {
	e := newEnv(t)
	s := e.owner()
	v := e.freeVariants(bkk, 1)[0]
	if status, b := e.call("POST", applyPath, bkk, s, applyBody(entryBody{v, -5}, entryBody{v, 3})); status != 409 {
		t.Errorf("[-5, +3] on an empty level: %d %s, want 409", status, b)
	}
	if _, _, _, found := e.levelOf(bkk, v); found {
		t.Error("a refused call left a level")
	}
	if n := e.count(`select count(*) from stock_movements where variant_id = $1`, v); n != 0 {
		t.Errorf("a refused call wrote %d movements", n)
	}
}

// on_hand is an int32: a call that would pass it is refused with *TooLarge,
// at the end or on the way, and nothing is written. The level is brought near
// the maximum with direct movements, not thousands of calls.
func TestApplyRefusesMoreThanAnInt32(t *testing.T) {
	e := newEnv(t)
	s := e.owner()
	v := e.freeVariants(bkk, 1)[0]
	if _, err := e.pool.Exec(context.Background(), `insert into stock_movements (branch_id, variant_id, delta, reason, note) values ($1, $2, $3, 'adjustment', 'test')`, bkk, v, math.MaxInt32-5); err != nil {
		t.Fatal(err)
	}
	moves := e.count(`select count(*) from stock_movements where variant_id = $1`, v)
	for name, body := range map[string]any{
		"the end":      applyBody(entryBody{v, 6}),
		"on the way":   applyBody(entryBody{v, 6}, entryBody{v, -6}),
		"in two parts": applyBody(entryBody{v, 3}, entryBody{v, 3}),
	} {
		if status, b := e.call("POST", applyPath, bkk, s, body); status != 422 {
			t.Errorf("%s: %d %s, want 422", name, status, b)
		}
	}
	if on, _, _, _ := e.levelOf(bkk, v); on != math.MaxInt32-5 {
		t.Errorf("on_hand = %d after the refusals, want %d", on, math.MaxInt32-5)
	}
	if n := e.count(`select count(*) from stock_movements where variant_id = $1`, v); n != moves {
		t.Errorf("a refused call wrote %d movements", n-moves)
	}
	// Exactly the maximum is fine.
	if status, b := e.call("POST", applyPath, bkk, s, applyBody(entryBody{v, 5})); status != 200 {
		t.Errorf("up to the maximum: %d %s", status, b)
	}
	if on, _, _, _ := e.levelOf(bkk, v); on != math.MaxInt32 {
		t.Errorf("on_hand = %d, want %d", on, math.MaxInt32)
	}
}
