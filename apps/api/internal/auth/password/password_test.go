package password

import (
	"context"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"
)

var ctx = context.Background()

// cheap parameters keep the tests fast; production code uses current.
var cheap = params{memory: 64, time: 1, threads: 1, saltLen: 16, keyLen: 32}

func TestRoundTrip(t *testing.T) {
	h, err := Hash(ctx, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("unexpected hash format: %.32s", h)
	}
	ok, rehash, err := Verify(ctx, "correct horse battery", h)
	if err != nil || !ok || rehash {
		t.Fatalf("Verify = %v %v %v, want true false nil", ok, rehash, err)
	}
	ok, _, err = Verify(ctx, "correct horse batterz", h)
	if err != nil || ok {
		t.Fatalf("wrong password: %v %v", ok, err)
	}
	h2, _ := Hash(ctx, "correct horse battery")
	if h == h2 {
		t.Error("two hashes of one password are equal: the salt is not random")
	}
}

func TestTamperedHash(t *testing.T) {
	h, _ := hashWith("secret-password", cheap)
	cases := map[string]string{
		"empty":         "",
		"bang":          "!",
		"wrong scheme":  strings.Replace(h, "argon2id", "argon2i", 1),
		"wrong version": strings.Replace(h, "v=19", "v=16", 1),
		"missing part":  h[:strings.LastIndex(h, "$")],
		"extra part":    h + "$x",
		"bad base64":    h[:len(h)-2] + "!!",
		"padded base64": h + "=",
		"bad params":    strings.Replace(h, "m=64,t=1,p=1", "m=64,t=1", 1),
		"param order":   strings.Replace(h, "m=64,t=1,p=1", "t=1,m=64,p=1", 1),
		"non numeric":   strings.Replace(h, "m=64", "m=abc", 1),
		"signed":        strings.Replace(h, "m=64", "m=+64", 1),
	}
	for name, enc := range cases {
		ok, _, err := Verify(ctx, "secret-password", enc)
		if ok || err == nil {
			t.Errorf("%s: Verify = %v, %v; want false and ErrInvalidHash", name, ok, err)
		}
	}
	// A changed digest parses but does not match.
	flipped := h[:len(h)-3] + "AAA"
	if flipped != h {
		if ok, _, err := Verify(ctx, "secret-password", flipped); ok || err != nil {
			t.Errorf("flipped digest: %v %v", ok, err)
		}
	}
}

func TestOutOfRangeParametersAreNotComputed(t *testing.T) {
	salt := b64.EncodeToString(make([]byte, 16))
	key := b64.EncodeToString(make([]byte, 32))
	cases := map[string]string{
		"memory above 1 GiB": "m=1048577,t=1,p=1",
		"huge memory":        "m=4294967295,t=1,p=1",
		"time above 10":      "m=64,t=11,p=1",
		"zero time":          "m=64,t=0,p=1",
		"threads above 16":   "m=1024,t=1,p=17",
		"zero threads":       "m=64,t=1,p=0",
		"memory below 8p":    "m=7,t=1,p=1",
	}
	for name, ps := range cases {
		enc := "$argon2id$v=19$" + ps + "$" + salt + "$" + key
		if _, _, _, err := parse(enc); err == nil {
			t.Errorf("%s: parse accepted %s", name, ps)
		}
		if ok, _, err := Verify(ctx, "whatever-pass", enc); ok || err == nil {
			t.Errorf("%s: Verify = %v, %v", name, ok, err)
		}
	}
	for name, enc := range map[string]string{
		"short salt": "$argon2id$v=19$m=64,t=1,p=1$" + b64.EncodeToString(make([]byte, 7)) + "$" + key,
		"long salt":  "$argon2id$v=19$m=64,t=1,p=1$" + b64.EncodeToString(make([]byte, 65)) + "$" + key,
		"short key":  "$argon2id$v=19$m=64,t=1,p=1$" + salt + "$" + b64.EncodeToString(make([]byte, 7)),
		"long key":   "$argon2id$v=19$m=64,t=1,p=1$" + salt + "$" + b64.EncodeToString(make([]byte, 65)),
	} {
		if _, _, _, err := parse(enc); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// The limits themselves are accepted by the parser (never computed here).
	if _, _, _, err := parse("$argon2id$v=19$m=1048576,t=10,p=16$" + salt + "$" + key); err != nil {
		t.Errorf("limits refused: %v", err)
	}
}

func TestNeedsRehash(t *testing.T) {
	h, _ := hashWith("secret-password", cheap)
	ok, rehash, err := Verify(ctx, "secret-password", h)
	if err != nil || !ok || !rehash {
		t.Fatalf("weaker hash: %v %v %v, want true true nil", ok, rehash, err)
	}
	// Same parameters but another key length also counts as different.
	other := cheap
	other.keyLen = 16
	h, _ = hashWith("secret-password", other)
	if _, rehash, _ := Verify(ctx, "secret-password", h); !rehash {
		t.Error("different key length did not request a rehash")
	}
}

func TestVerifyIgnoresOversizedInput(t *testing.T) {
	h, _ := hashWith(strings.Repeat("a", MaxBytes), cheap)
	if ok, _, _ := Verify(ctx, strings.Repeat("a", MaxBytes), h); !ok {
		t.Error("a password of exactly MaxBytes should verify")
	}
	if ok, _, err := Verify(ctx, strings.Repeat("a", MaxBytes+1), h); ok || err != nil {
		t.Errorf("oversized input: %v %v", ok, err)
	}
}

func TestVerifyDummy(t *testing.T) {
	VerifyDummy(ctx, "anything") // must not panic, must work twice
	VerifyDummy(ctx, strings.Repeat("x", MaxBytes+1))
	if _, _, err := Verify(ctx, "x", dummyHash); err != nil {
		t.Fatalf("the dummy hash does not parse: %v", err)
	}
	if got := argon2.Version; got != 19 {
		t.Fatalf("argon2 version %d", got)
	}
}

func TestPolicy(t *testing.T) {
	long := strings.Repeat("a", 128)
	cases := []struct {
		name, pw, email string
		want            []string
	}{
		{"ok", "0123456789", "a@b.test", nil},
		{"nine runes", "012345678", "a@b.test", []string{"must be at least 10 characters"}},
		{"empty", "", "a@b.test", []string{"must be at least 10 characters"}},
		{"128 runes", long, "a@b.test", nil},
		{"129 runes", long + "a", "a@b.test", []string{"must be at most 128 characters"}},
		{"ten Thai runes (30 bytes)", "กขคงจฉชซฌญ", "a@b.test", nil},
		{"128 four-byte runes (512 bytes)", strings.Repeat("\U0001F600", 128), "a@b.test", nil},
		{"equals email", "owner@backroom.test", "owner@backroom.test", []string{"must not be your email address"}},
		{"equals email, other case", "OWNER@backroom.TEST", "owner@backroom.test", []string{"must not be your email address"}},
		{"short and equal to email", "a@b.t", "a@b.t", []string{"must be at least 10 characters", "must not be your email address"}},
	}
	for _, c := range cases {
		got := Policy(c.pw, c.email)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: Policy = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSemaphoreFullCancelledContextDoesNotHash(t *testing.T) {
	h, _ := hashWith("secret-password", cheap)
	// Fill every slot, as if that many hashes were running.
	for i := 0; i < cap(sem); i++ {
		sem <- struct{}{}
	}
	defer func() {
		for i := 0; i < cap(sem); i++ {
			<-sem
		}
	}()
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if ok, _, err := Verify(cctx, "secret-password", h); ok || err != context.Canceled {
		t.Errorf("Verify with a full semaphore and a cancelled context: %v %v", ok, err)
	}
	if _, err := Hash(cctx, "secret-password"); err != context.Canceled {
		t.Errorf("Hash: %v", err)
	}
	if err := VerifyDummy(cctx, "x"); err != context.Canceled {
		t.Errorf("VerifyDummy: %v", err)
	}
	// A waiter gets its turn when a slot frees up.
	done := make(chan error, 1)
	go func() { _, _, err := Verify(context.Background(), "secret-password", h); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("Verify did not wait for a slot: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	<-sem
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("waiter: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the waiter never ran")
	}
	sem <- struct{}{} // restore for the deferred drain
}

func TestInvalidHashIsRefusedEvenWithAFullSemaphore(t *testing.T) {
	for i := 0; i < cap(sem); i++ {
		sem <- struct{}{}
	}
	defer func() {
		for i := 0; i < cap(sem); i++ {
			<-sem
		}
	}()
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Verify(cctx, "x", "!"); err != ErrInvalidHash {
		t.Errorf("err = %v, want ErrInvalidHash (nothing is computed for it)", err)
	}
}

func TestFullSemaphoreIsBusyAfterTheWaitLimit(t *testing.T) {
	h, _ := hashWith("secret-password", cheap)
	defer SetWaitLimit(50 * time.Millisecond)()
	defer HoldSlots()()
	before := Computations()
	start := time.Now()
	if _, _, err := Verify(ctx, "secret-password", h); err != ErrBusy {
		t.Errorf("Verify: %v, want ErrBusy", err)
	}
	if _, err := Hash(ctx, "secret-password"); err != ErrBusy {
		t.Errorf("Hash: %v, want ErrBusy", err)
	}
	if d := time.Since(start); d < 100*time.Millisecond || d > 2*time.Second {
		t.Errorf("two refusals took %v, want about 100ms", d)
	}
	if Computations() != before {
		t.Error("a refused request was computed")
	}
	// A cancelled context still reports its own error, not ErrBusy.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Hash(cctx, "secret-password"); err != context.Canceled {
		t.Errorf("cancelled: %v", err)
	}
}
