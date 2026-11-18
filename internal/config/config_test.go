package config

import (
	"log/slog"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Parallel()

	cfg, err := load(func(string) string { return "" })
	if err != nil {
		t.Fatalf("load() error = %v", err)
	}

	if cfg.Address() != "127.0.0.1:8080" {
		t.Errorf("Address() = %q, want %q", cfg.Address(), "127.0.0.1:8080")
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, want %v", cfg.LogLevel, slog.LevelInfo)
	}
	if cfg.ShutdownTimeout != 10*time.Second {
		t.Errorf("ShutdownTimeout = %v, want %v", cfg.ShutdownTimeout, 10*time.Second)
	}
}

func TestLoadCustomValues(t *testing.T) {
	t.Parallel()

	values := map[string]string{
		"BOOKCATALOG_HTTP_HOST":        "0.0.0.0",
		"BOOKCATALOG_HTTP_PORT":        "9090",
		"BOOKCATALOG_LOG_LEVEL":        "debug",
		"BOOKCATALOG_SHUTDOWN_TIMEOUT": "3s",
	}
	cfg, err := load(func(key string) string { return values[key] })
	if err != nil {
		t.Fatalf("load() error = %v", err)
	}

	if cfg.Address() != "0.0.0.0:9090" {
		t.Errorf("Address() = %q, want %q", cfg.Address(), "0.0.0.0:9090")
	}
	if cfg.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %v, want %v", cfg.LogLevel, slog.LevelDebug)
	}
	if cfg.ShutdownTimeout != 3*time.Second {
		t.Errorf("ShutdownTimeout = %v, want %v", cfg.ShutdownTimeout, 3*time.Second)
	}
}

func TestLoadRejectsInvalidPort(t *testing.T) {
	t.Parallel()

	_, err := load(func(key string) string {
		if key == "BOOKCATALOG_HTTP_PORT" {
			return "invalid"
		}
		return ""
	})
	if err == nil {
		t.Fatal("load() error = nil, want an invalid port error")
	}
}
