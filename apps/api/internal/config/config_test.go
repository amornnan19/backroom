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
		cfg.ShutdownTimeout != 15*time.Second || cfg.DatabaseURL != "postgres://u:p@h/db" ||
		!cfg.CookieSecure || cfg.TrustProxy || len(cfg.AllowedOrigins) != 0 ||
		cfg.PublicURL != "http://127.0.0.1:5173" || cfg.Mailer != "none" || cfg.UploadDir != "var/uploads" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadValues(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"APP_ENV": "production", "HTTP_ADDR": "127.0.0.1:9000", "DATABASE_URL": "x", "UPLOAD_DIR": "/srv/uploads",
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
		{"bad cookie secure", "COOKIE_SECURE", "yes"},
		{"bad trust proxy", "TRUST_PROXY", "1"},
		{"origin with a path", "ALLOWED_ORIGINS", "https://a.example.com/admin"},
		{"origin without scheme", "ALLOWED_ORIGINS", "a.example.com"},
		{"origin with another scheme", "ALLOWED_ORIGINS", "ftp://a.example.com"},
		{"one bad origin in a list", "ALLOWED_ORIGINS", "https://a.example.com,nope"},
		{"public url without scheme", "PUBLIC_URL", "admin.example.com"},
		{"public url with a query", "PUBLIC_URL", "https://admin.example.com/?x=1"},
		{"unknown mailer", "MAILER", "smtp"},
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

func TestLoadAuthSettings(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"DATABASE_URL": "x", "COOKIE_SECURE": "false", "TRUST_PROXY": "true",
		"ALLOWED_ORIGINS": " https://Admin.Example.com, http://localhost:5173/ ,", "PUBLIC_URL": "https://admin.example.com/",
		"MAILER": "log",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.CookieSecure || !cfg.TrustProxy || cfg.PublicURL != "https://admin.example.com" || cfg.Mailer != "log" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if got := strings.Join(cfg.AllowedOrigins, " "); got != "https://admin.example.com http://localhost:5173" {
		t.Fatalf("AllowedOrigins = %q", got)
	}
}

func TestLoadRefusesUnsafeProduction(t *testing.T) {
	for _, c := range []struct{ name, key, val string }{
		{"log mailer", "MAILER", "log"},
		{"insecure cookie", "COOKIE_SECURE", "false"},
	} {
		_, err := Load(env(map[string]string{"DATABASE_URL": "x", "APP_ENV": "production", "UPLOAD_DIR": "/srv/uploads", c.key: c.val}))
		if err == nil || !strings.Contains(err.Error(), c.key) {
			t.Errorf("%s in production: %v, want an error naming %s", c.name, err, c.key)
		}
		if _, err := Load(env(map[string]string{"DATABASE_URL": "x", "APP_ENV": "development", c.key: c.val})); err != nil {
			t.Errorf("%s in development: %v", c.name, err)
		}
	}
	if _, err := Load(env(map[string]string{"DATABASE_URL": "x", "APP_ENV": "production", "UPLOAD_DIR": "/srv/uploads", "MAILER": "none"})); err != nil {
		t.Errorf("production with the none mailer: %v", err)
	}
}

func TestUploadDir(t *testing.T) {
	cfg, err := Load(env(map[string]string{"DATABASE_URL": "x", "APP_ENV": "test"}))
	if err != nil || cfg.UploadDir != "var/uploads" {
		t.Errorf("test environment: %q, %v, want the var/uploads default", cfg.UploadDir, err)
	}
	cfg, err = Load(env(map[string]string{"DATABASE_URL": "x", "APP_ENV": "production", "UPLOAD_DIR": " /srv/uploads "}))
	if err != nil || cfg.UploadDir != "/srv/uploads" {
		t.Errorf("production with a directory: %q, %v", cfg.UploadDir, err)
	}
	_, err = Load(env(map[string]string{"DATABASE_URL": "x", "APP_ENV": "production"}))
	if err == nil || !strings.Contains(err.Error(), "UPLOAD_DIR is required") {
		t.Errorf("production without a directory: %v, want an error naming UPLOAD_DIR", err)
	}
}

func TestAllowedOriginsDropDefaultPorts(t *testing.T) {
	cfg, err := Load(env(map[string]string{"DATABASE_URL": "x",
		"ALLOWED_ORIGINS": "https://a.example.com:443, http://b.example.com:80, https://c.example.com:8443, http://d.example.com:443, https://e.example.com:80, http://[::1]:80"}))
	if err != nil {
		t.Fatal(err)
	}
	want := "https://a.example.com http://b.example.com https://c.example.com:8443 http://d.example.com:443 https://e.example.com:80 http://[::1]"
	if got := strings.Join(cfg.AllowedOrigins, " "); got != want {
		t.Errorf("AllowedOrigins = %q, want %q", got, want)
	}
}
