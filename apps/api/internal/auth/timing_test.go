package auth_test

import (
	"os"
	"testing"
)

// timingTest gates a test that compares response times. Such a comparison is
// only meaningful when nothing else competes for the CPU, and Go runs test
// packages in parallel, so these tests are skipped in the ordinary run and
// executed alone and serially by `make test-timing` (which CI also runs).
func timingTest(t *testing.T) {
	t.Helper()
	if os.Getenv("RUN_TIMING_TESTS") != "1" {
		t.Skip("timing comparison: run with `make test-timing`")
	}
}
