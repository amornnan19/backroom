package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(map[string]string{"DATABASE_URL": "postgres://u:p@h/db"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Env != "development" || cfg.HTTPAddr != ":8080" || cfg.LogLevel != slog.LevelInfo ||
		cfg.ShutdownTimeout != 15*time.Second || cfg.DatabaseURL != "postgres://u:p@h/db" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadValues(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"APP_ENV": "production", "HTTP_ADDR": "127.0.0.1:9000", "DATABASE_URL": "x",
		"LOG_LEVEL": "debug", "SHUTDOWN_TIMEOUT": "3s",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Env != "production" || cfg.HTTPAddr != "127.0.0.1:9000" || cfg.LogLevel != slog.LevelDebug ||
		cfg.ShutdownTimeout != 3*time.Second {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestLoadInvalid(t *testing.T) {
	base := map[string]string{"DATABASE_URL": "x"}
	cases := []struct{ name, key, val string }{
		{"missing database url", "DATABASE_URL", ""},
		{"bad env", "APP_ENV", "staging"},
		{"bad log level", "LOG_LEVEL", "loud"},
		{"bad timeout", "SHUTDOWN_TIMEOUT", "soon"},
		{"zero timeout", "SHUTDOWN_TIMEOUT", "0s"},
		{"negative timeout", "SHUTDOWN_TIMEOUT", "-1s"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := map[string]string{}
			for k, v := range base {
				m[k] = v
			}
			m[c.key] = c.val
			_, err := Load(env(m))
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), c.key) {
				t.Fatalf("error %q does not name %s", err, c.key)
			}
		})
	}
}

func TestLoadReportsAllErrors(t *testing.T) {
	_, err := Load(env(map[string]string{"APP_ENV": "nope", "LOG_LEVEL": "nope"}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, name := range []string{"APP_ENV", "LOG_LEVEL", "DATABASE_URL"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
}

func TestLoadErrorNeverContainsDatabaseURL(t *testing.T) {
	const secret = "postgres://user:s3cretpass@host/db"
	_, err := Load(env(map[string]string{"DATABASE_URL": secret, "APP_ENV": "nope", "LOG_LEVEL": "nope", "SHUTDOWN_TIMEOUT": "x"}))
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "s3cretpass") || strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaks the database url: %q", err)
	}
}
