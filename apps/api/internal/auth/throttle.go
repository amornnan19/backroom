package auth

import (
	"context"
	"net/http"
	"net/netip"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

const (
	throttleWindow = 15 * time.Minute
	throttleLock   = 15 * time.Minute

	accountLimit = 5  // failures per account key
	addressLimit = 20 // failures per address key

	forgotAccountLimit = 3  // reset requests per submitted email
	resetLimit         = 20 // reset requests per address
)

// rule is one counter an attempt is charged to.
type rule struct {
	key   string
	limit int
}

func accountKey(email string) rule { return rule{"acct:" + email, accountLimit} }
func addressKey(addr string) rule  { return rule{"ip:" + throttleAddr(addr), addressLimit} }
func forgotKey(addr string) rule   { return rule{"forgot:" + throttleAddr(addr), addressLimit} }

// resetKey limits every password reset request per address, whatever the token.
func resetKey(addr string) rule { return rule{"reset:" + throttleAddr(addr), resetLimit} }

// forgotAccountKey limits reset requests per submitted email, whether or not
// the account exists, so it cannot be used to find out which emails exist.
func forgotAccountKey(email string) rule { return rule{"forgot-acct:" + email, forgotAccountLimit} }

// throttleAddr is the address a throttle key is made from: IPv4 per address,
// IPv6 per /64, because one subscriber usually holds a whole /64 and could
// otherwise spread guesses over 2^64 addresses.
func throttleAddr(addr string) string {
	a, err := netip.ParseAddr(addr)
	if err != nil || a.Is4() || a.Is4In6() {
		return addr
	}
	p, err := a.Prefix(64)
	if err != nil {
		return addr
	}
	return p.String()
}

// reserve checks the rules and charges one attempt to each, in one
// transaction, before the caller verifies anything. If any key is locked it
// returns 429 with Retry-After and changes nothing. A key that reaches its
// limit is locked for throttleLock.
//
// Charging before the password is checked (and refunding on success, see
// release) means parallel guesses cannot all pass the check before any of
// them is counted, and no database connection is held while the password is
// hashed. Rows are locked in key order so two attempts cannot deadlock.
func (h *Handler) reserve(r *http.Request, now time.Time, rules ...rule) error {
	rules = slices.Clone(rules)
	slices.SortFunc(rules, func(a, b rule) int {
		switch {
		case a.key < b.key:
			return -1
		case a.key > b.key:
			return 1
		}
		return 0
	})
	return h.tx(r.Context(), func(q *dbgen.Queries) error {
		rows := make([]dbgen.LoginThrottle, len(rules))
		var wait time.Duration
		for i, ru := range rules {
			if err := q.EnsureThrottleRow(r.Context(), dbgen.EnsureThrottleRowParams{Key: ru.key, WindowStartedAt: now}); err != nil {
				return err
			}
			row, err := q.LockThrottleRow(r.Context(), ru.key)
			if err != nil {
				return err
			}
			rows[i] = row
			if row.LockedUntil.Valid && row.LockedUntil.Time.After(now) {
				wait = max(wait, row.LockedUntil.Time.Sub(now))
			}
		}
		if wait > 0 {
			return httpx.TooManyRequests(wait)
		}
		for i, ru := range rules {
			row := rows[i]
			failures, started := int(row.Failures), row.WindowStartedAt
			if !now.Before(started.Add(throttleWindow)) || row.LockedUntil.Valid {
				// The window is over, or the lock has run out (it was ruled out above).
				failures, started = 0, now
			}
			failures++
			var locked pgtype.Timestamptz
			if failures >= ru.limit {
				locked = pgtype.Timestamptz{Time: now.Add(throttleLock), Valid: true}
			}
			if err := q.SaveThrottleRow(r.Context(), dbgen.SaveThrottleRowParams{
				Key: ru.key, Failures: int32(failures), WindowStartedAt: started, LockedUntil: locked,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

// release records a success: the account key is deleted; the address key only
// gives back the attempt reserve charged (and the lock that attempt itself
// caused, if it is now below the limit), so a success never clears failures
// from the same address. Pass an empty addr for an account-only attempt.
func (h *Handler) release(q *dbgen.Queries, r *http.Request, email, addr string) error {
	ctx := r.Context()
	if email != "" {
		if err := q.DeleteThrottleKey(ctx, accountKey(email).key); err != nil {
			return err
		}
	}
	if addr != "" {
		ru := addressKey(addr)
		if err := q.RefundThrottleKey(ctx, dbgen.RefundThrottleKeyParams{Key: ru.key, MaxFailures: int32(ru.limit)}); err != nil {
			return err
		}
	}
	return nil
}

// cleanupLoop deletes stale throttle rows every interval until Close (or the
// handler context) stops it. It is off the request path, so no login pays for
// it.
func (h *Handler) cleanupLoop(interval time.Duration) {
	defer h.workers.Done()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-h.tickStop:
			return
		case <-h.ctx.Done():
			return
		case <-t.C:
			h.cleanup(time.Now())
		}
	}
}

// cleanup deletes throttle rows whose window and lock are both over, at most
// cleanupBatch per call; rows another attempt holds are skipped (skip locked).
// It is best-effort: an error is logged and the next run tries again.
func (h *Handler) cleanup(now time.Time) {
	ctx, cancel := context.WithTimeout(h.ctx, 30*time.Second)
	defer cancel()
	err := dbgen.New(h.pool).DeleteStaleThrottleRows(ctx, dbgen.DeleteStaleThrottleRowsParams{
		WindowStartedAt: now.Add(-throttleWindow),
		LockedUntil:     pgtype.Timestamptz{Time: now, Valid: true},
	})
	if err != nil && h.ctx.Err() == nil {
		h.log.Warn("throttle cleanup failed")
	}
}
