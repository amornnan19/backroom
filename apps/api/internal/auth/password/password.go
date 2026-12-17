// Package password hashes and checks staff passwords with Argon2id and
// applies the password policy.
package password

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Production parameters. The hash stored in the database records the
// parameters it was made with, so these can change later: Verify reports
// NeedsRehash for a hash made with other values.
const (
	memoryKiB = 19456
	timeCost  = 2
	threads   = 1
	saltLen   = 16
	keyLen    = 32
)

// Limits on the parameters read from a stored hash. A hash outside them is
// refused without being computed, so a corrupted or planted row cannot make
// the server allocate gigabytes.
const (
	maxMemoryKiB = 1 << 20 // 1 GiB
	maxTime      = 10
	maxThreads   = 16
	minLen       = 8
	maxLen       = 64
)

// Password policy.
const (
	MinRunes = 10
	MaxRunes = 128
	// MaxBytes bounds the input before it is hashed or compared.
	MaxBytes = 512
)

// ErrBusy means no computation slot became free within the wait limit.
var ErrBusy = errors.New("password: all computation slots are busy")

// ErrInvalidHash means the stored string is not a hash this package can verify.
var ErrInvalidHash = errors.New("password: invalid hash")

type params struct {
	memory  uint32
	time    uint32
	threads uint8
	saltLen int
	keyLen  int
}

var current = params{memory: memoryKiB, time: timeCost, threads: threads, saltLen: saltLen, keyLen: keyLen}

// sem bounds how many Argon2 computations run at once (each allocates 19 MiB
// and a full core), so a burst of logins cannot exhaust memory or starve the
// rest of the API. A request waits for a slot with its own context, and for at
// most the wait limit: past it the answer is ErrBusy, so a flood cannot build
// an unbounded queue of waiting requests.
var sem = make(chan struct{}, 2*runtime.GOMAXPROCS(0))

const defaultWaitLimit = 3 * time.Second

// waitLimit is how long acquire waits for a slot (nanoseconds); tests shorten it.
var waitLimit atomic.Int64

// computations counts the Argon2 computations that have started.
var computations atomic.Int64

func init() { waitLimit.Store(int64(defaultWaitLimit)) }

// acquire takes a computation slot. bounded false waits for ctx only.
func acquire(ctx context.Context, bounded bool) error {
	select {
	case sem <- struct{}{}:
		return nil
	default:
	}
	var expired <-chan time.Time // nil (never ready) when unbounded
	if bounded {
		t := time.NewTimer(time.Duration(waitLimit.Load()))
		defer t.Stop()
		expired = t.C
	}
	select {
	case sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-expired:
		return ErrBusy
	}
}

func release() { <-sem }

var b64 = base64.RawStdEncoding.Strict()

// Hash returns the PHC string of pw made with the production parameters. It
// waits for a computation slot until ctx is done, or ErrBusy after the wait
// limit.
func Hash(ctx context.Context, pw string) (string, error) {
	return hash(ctx, pw, true)
}

func hash(ctx context.Context, pw string, bounded bool) (string, error) {
	if err := acquire(ctx, bounded); err != nil {
		return "", err
	}
	defer release()
	computations.Add(1)
	return hashWith(pw, current)
}

func hashWith(pw string, p params) (string, error) {
	salt := make([]byte, p.saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("password: read salt: %w", err)
	}
	key := argon2.IDKey([]byte(pw), salt, p.time, p.memory, p.threads, uint32(p.keyLen))
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.memory, p.time, p.threads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// parse reads a PHC string. It never computes anything.
func parse(encoded string) (p params, salt, key []byte, err error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v="+strconv.Itoa(argon2.Version) {
		return p, nil, nil, ErrInvalidHash
	}
	fields := strings.Split(parts[3], ",")
	if len(fields) != 3 {
		return p, nil, nil, ErrInvalidHash
	}
	var vals [3]uint64
	for i, name := range []string{"m=", "t=", "p="} {
		v, ok := strings.CutPrefix(fields[i], name)
		if !ok {
			return p, nil, nil, ErrInvalidHash
		}
		n, perr := strconv.ParseUint(v, 10, 32)
		if perr != nil {
			return p, nil, nil, ErrInvalidHash
		}
		vals[i] = n
	}
	if vals[2] < 1 || vals[2] > maxThreads || vals[1] < 1 || vals[1] > maxTime ||
		vals[0] < 8*vals[2] || vals[0] > maxMemoryKiB {
		return p, nil, nil, ErrInvalidHash
	}
	salt, serr := b64.DecodeString(parts[4])
	key, kerr := b64.DecodeString(parts[5])
	if serr != nil || kerr != nil || len(salt) < minLen || len(salt) > maxLen || len(key) < minLen || len(key) > maxLen {
		return p, nil, nil, ErrInvalidHash
	}
	p = params{memory: uint32(vals[0]), time: uint32(vals[1]), threads: uint8(vals[2]), saltLen: len(salt), keyLen: len(key)}
	return p, salt, key, nil
}

// Verify reports whether pw matches encoded, comparing in constant time. A
// stored string that does not parse, or whose parameters are out of range,
// returns ErrInvalidHash and never matches, without computing anything.
// needsRehash is true for a match made with parameters other than the current
// ones. If ctx ends while waiting for a computation slot, its error is
// returned, and past the wait limit ErrBusy is; nothing is hashed then.
func Verify(ctx context.Context, pw, encoded string) (ok, needsRehash bool, err error) {
	if len(pw) > MaxBytes {
		return false, false, nil
	}
	p, salt, key, err := parse(encoded)
	if err != nil {
		return false, false, err
	}
	if err := acquire(ctx, true); err != nil {
		return false, false, err
	}
	defer release()
	computations.Add(1)
	got := argon2.IDKey([]byte(pw), salt, p.time, p.memory, p.threads, uint32(len(key)))
	if subtle.ConstantTimeCompare(got, key) != 1 {
		return false, false, nil
	}
	return true, p != current, nil
}

var (
	dummyOnce sync.Once
	dummyHash string
)

// PrepareDummy computes the fixed hash VerifyDummy uses. Call it when the
// server is built, so the first unknown-email login is not the slow one.
func PrepareDummy() {
	dummyOnce.Do(func() {
		h, err := hash(context.Background(), "dummy password for timing only", false)
		if err != nil {
			panic(err) // crypto/rand failed: nothing safe can continue
		}
		dummyHash = h
	})
}

// VerifyDummy does the work of a failed Verify against a fixed hash and
// reports only whether ctx ended while waiting. A login for an unknown account
// calls it so that the time taken does not tell whether the account exists.
func VerifyDummy(ctx context.Context, pw string) error {
	PrepareDummy()
	_, _, err := Verify(ctx, pw, dummyHash)
	return err
}

// Policy returns the field messages for a new password, in order, or nil when
// it is acceptable. email is the account's address.
func Policy(pw, email string) []string {
	var msgs []string
	n := utf8.RuneCountInString(pw)
	if n < MinRunes {
		msgs = append(msgs, fmt.Sprintf("must be at least %d characters", MinRunes))
	}
	if n > MaxRunes || len(pw) > MaxBytes {
		msgs = append(msgs, fmt.Sprintf("must be at most %d characters", MaxRunes))
	}
	if email != "" && strings.EqualFold(pw, email) {
		msgs = append(msgs, "must not be your email address")
	}
	return msgs
}
