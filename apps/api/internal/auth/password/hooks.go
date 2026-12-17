package password

import "time"

// The functions below exist for tests of the packages that use this one
// (internal/auth's tests cannot reach the unexported state). Production code
// must not call them.

// Computations returns how many Argon2 computations have started.
func Computations() int64 { return computations.Load() }

// SetWaitLimit changes how long a request waits for a computation slot and
// returns a function that restores the previous limit.
func SetWaitLimit(d time.Duration) (restore func()) {
	old := waitLimit.Swap(int64(d))
	return func() { waitLimit.Store(old) }
}

// HoldSlots occupies every computation slot, as if that many hashes were
// running, and returns a function that frees them.
func HoldSlots() (release func()) {
	for range cap(sem) {
		sem <- struct{}{}
	}
	return func() {
		for range cap(sem) {
			<-sem
		}
	}
}
