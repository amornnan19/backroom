// Package config loads the process configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"
)

// Config is the validated process configuration.
type Config struct {
	Env             string
	HTTPAddr        string
	DatabaseURL     string
	LogLevel        slog.Level
	ShutdownTimeout time.Duration

	// CookieSecure sets the Secure attribute on the session cookie.
	CookieSecure bool
	// TrustProxy makes the API read the client address and scheme from
	// X-Forwarded-For and X-Forwarded-Proto. Set it only behind a proxy that
	// overwrites those headers.
	TrustProxy bool
	// AllowedOrigins are extra origins (scheme://host[:port], lower case)
	// accepted by the origin check besides the request's own.
	AllowedOrigins []string
	// PublicURL is the address of the admin SPA, used in links sent by mail.
	PublicURL string
	// Mailer is "none" or "log".
	Mailer string
	// UploadDir is the directory the uploaded images are stored in.
	UploadDir string
}

// Load reads and validates the configuration. Every invalid or missing value
// is collected into one error that names the variable, never its value.
func Load(getenv func(string) string) (Config, error) {
	var cfg Config
	var errs []error

	cfg.Env = getenv("APP_ENV")
	if cfg.Env == "" {
		cfg.Env = "development"
	}
	switch cfg.Env {
	case "development", "test", "production":
	default:
		errs = append(errs, errors.New("APP_ENV must be one of development, test, production"))
	}

	cfg.HTTPAddr = getenv("HTTP_ADDR")
	if cfg.HTTPAddr == "" {
		cfg.HTTPAddr = ":8080"
	}

	cfg.DatabaseURL = getenv("DATABASE_URL")
	if cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}

	level := getenv("LOG_LEVEL")
	if level == "" {
		level = "info"
	}
	switch level {
	case "debug":
		cfg.LogLevel = slog.LevelDebug
	case "info":
		cfg.LogLevel = slog.LevelInfo
	case "warn":
		cfg.LogLevel = slog.LevelWarn
	case "error":
		cfg.LogLevel = slog.LevelError
	default:
		errs = append(errs, errors.New("LOG_LEVEL must be one of debug, info, warn, error"))
	}

	cfg.ShutdownTimeout = 15 * time.Second
	if v := getenv("SHUTDOWN_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		switch {
		case err != nil:
			errs = append(errs, errors.New("SHUTDOWN_TIMEOUT must be a duration such as 15s"))
		case d <= 0:
			errs = append(errs, errors.New("SHUTDOWN_TIMEOUT must be greater than zero"))
		default:
			cfg.ShutdownTimeout = d
		}
	}

	var err error
	if cfg.CookieSecure, err = parseBool(getenv("COOKIE_SECURE"), true); err != nil {
		errs = append(errs, errors.New("COOKIE_SECURE must be true or false"))
	}
	if cfg.TrustProxy, err = parseBool(getenv("TRUST_PROXY"), false); err != nil {
		errs = append(errs, errors.New("TRUST_PROXY must be true or false"))
	}
	if cfg.Env == "production" && !cfg.CookieSecure {
		errs = append(errs, errors.New("COOKIE_SECURE=false is not allowed when APP_ENV is production"))
	}

	for _, o := range strings.Split(getenv("ALLOWED_ORIGINS"), ",") {
		if strings.TrimSpace(o) == "" {
			continue
		}
		norm, ok := normalizeOrigin(strings.TrimSpace(o))
		if !ok {
			errs = append(errs, errors.New("ALLOWED_ORIGINS must be a comma-separated list of origins such as https://admin.example.com"))
			break
		}
		cfg.AllowedOrigins = append(cfg.AllowedOrigins, norm)
	}

	cfg.PublicURL = "http://localhost:5173"
	if v := getenv("PUBLIC_URL"); v != "" {
		if norm, ok := normalizePublicURL(v); ok {
			cfg.PublicURL = norm
		} else {
			errs = append(errs, errors.New("PUBLIC_URL must be an http or https address such as https://admin.example.com"))
		}
	}

	cfg.Mailer = getenv("MAILER")
	switch cfg.Mailer {
	case "":
		cfg.Mailer = "none"
	case "none", "log":
	default:
		errs = append(errs, errors.New("MAILER must be one of none, log"))
	}
	if cfg.Mailer == "log" && cfg.Env == "production" {
		errs = append(errs, errors.New("MAILER=log is not allowed when APP_ENV is production: it writes reset links to the log"))
	}

	cfg.UploadDir = strings.TrimSpace(getenv("UPLOAD_DIR"))
	if cfg.UploadDir == "" {
		if cfg.Env == "production" {
			errs = append(errs, errors.New("UPLOAD_DIR is required when APP_ENV is production"))
		} else {
			cfg.UploadDir = "var/uploads"
		}
	}

	if err := errors.Join(errs...); err != nil {
		return Config{}, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}

// parseBool accepts exactly "true" or "false"; empty means def.
func parseBool(v string, def bool) (bool, error) {
	switch v {
	case "":
		return def, nil
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return def, errors.New("not a boolean")
}

// normalizeOrigin returns scheme://host[:port] in lower case, and false when s
// is anything else (a path, query, user info, another scheme).
func normalizeOrigin(s string) (string, bool) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", false
	}
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	// The browser never writes a default port in Origin, so neither do we.
	if (scheme == "https" && strings.HasSuffix(host, ":443")) || (scheme == "http" && strings.HasSuffix(host, ":80")) {
		host = host[:strings.LastIndex(host, ":")]
	}
	return scheme + "://" + host, true
}

// normalizePublicURL accepts an http or https address, with an optional path,
// and returns it without a trailing slash.
func normalizePublicURL(s string) (string, bool) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", false
	}
	return strings.TrimRight(u.String(), "/"), true
}
