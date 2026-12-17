// Package config loads the process configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Config is the validated process configuration.
type Config struct {
	Env             string
	HTTPAddr        string
	DatabaseURL     string
	LogLevel        slog.Level
	ShutdownTimeout time.Duration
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

	if err := errors.Join(errs...); err != nil {
		return Config{}, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}
