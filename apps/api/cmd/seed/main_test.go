package main

import (
	"context"
	"io"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

const localURL = "postgres://u:secretpw@127.0.0.1:54320/db"

func TestCheck(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		wantErr string // substring; empty means success
	}{
		{"local", map[string]string{"DATABASE_URL": localURL}, ""},
		{"localhost", map[string]string{"DATABASE_URL": "postgres://u:secretpw@localhost/db"}, ""},
		{"production", map[string]string{"APP_ENV": "production", "DATABASE_URL": localURL}, "production"},
		{"production even when forced", map[string]string{"APP_ENV": "production", "DATABASE_URL": localURL, "SEED_FORCE": "1"}, "production"},
		{"missing url", map[string]string{}, "DATABASE_URL"},
		{"remote host", map[string]string{"DATABASE_URL": "postgres://u:secretpw@db.example.com/db"}, "not 127.0.0.1 or localhost"},
		{"remote host forced", map[string]string{"DATABASE_URL": "postgres://u:secretpw@db.example.com/db", "SEED_FORCE": "1"}, ""},
		{"lookalike host", map[string]string{"DATABASE_URL": "postgres://u:secretpw@localhost.example.com/db"}, "not 127.0.0.1 or localhost"},
		{"unreadable url", map[string]string{"DATABASE_URL": "host=db.example.com password=secretpw"}, "cannot read the host"},
	}
	for _, c := range cases {
		got, err := check(env(c.env))
		if c.wantErr == "" {
			if err != nil || got != c.env["DATABASE_URL"] {
				t.Errorf("%s: got (%q, %v), want the URL and no error", c.name, got, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: no error, want one containing %q", c.name, c.wantErr)
			continue
		}
		if !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s: error %q does not contain %q", c.name, err, c.wantErr)
		}
		if strings.Contains(err.Error(), "secretpw") || strings.Contains(err.Error(), "postgres://") {
			t.Errorf("%s: error leaks the URL: %q", c.name, err)
		}
	}
}

// run must stop at the guards, before it touches any database.
func TestRunRefusesBeforeConnecting(t *testing.T) {
	err := run(context.Background(), env(map[string]string{"APP_ENV": "production", "DATABASE_URL": localURL}), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "production") {
		t.Errorf("run in production: %v, want a refusal", err)
	}
}
