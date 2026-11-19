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
	if cfg.DataDir != "data" {
		t.Errorf("DataDir = %q, want %q", cfg.DataDir, "data")
	}
	if cfg.CacheDir != "cache" {
		t.Errorf("CacheDir = %q, want %q", cfg.CacheDir, "cache")
	}
	if cfg.MaxDBReaders != 8 {
		t.Errorf("MaxDBReaders = %d, want %d", cfg.MaxDBReaders, 8)
	}
	if cfg.ShutdownTimeout != 10*time.Second {
		t.Errorf("ShutdownTimeout = %v, want %v", cfg.ShutdownTimeout, 10*time.Second)
	}
	if !cfg.MaintenanceEnabled {
		t.Error("MaintenanceEnabled = false, want true by default")
	}
	if cfg.MaintenanceInterval != time.Hour {
		t.Errorf("MaintenanceInterval = %v, want %v", cfg.MaintenanceInterval, time.Hour)
	}
	if cfg.MaintenanceRunTimeout != 5*time.Minute {
		t.Errorf("MaintenanceRunTimeout = %v, want %v", cfg.MaintenanceRunTimeout, 5*time.Minute)
	}
}

func TestLoadCustomValues(t *testing.T) {
	t.Parallel()

	values := map[string]string{
		"BOOKCATALOG_HTTP_HOST":            "0.0.0.0",
		"BOOKCATALOG_HTTP_PORT":            "9090",
		"BOOKCATALOG_LOG_LEVEL":            "debug",
		"BOOKCATALOG_DATA_DIR":             `D:\book-catalog\data`,
		"BOOKCATALOG_CACHE_DIR":            `D:\book-catalog\cache`,
		"BOOKCATALOG_DB_READERS":           "12",
		"BOOKCATALOG_SHUTDOWN_TIMEOUT":     "3s",
		"BOOKCATALOG_MAINTENANCE_ENABLED":  "false",
		"BOOKCATALOG_MAINTENANCE_INTERVAL": "30m",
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
	if cfg.DataDir != values["BOOKCATALOG_DATA_DIR"] {
		t.Errorf("DataDir = %q", cfg.DataDir)
	}
	if cfg.CacheDir != values["BOOKCATALOG_CACHE_DIR"] {
		t.Errorf("CacheDir = %q", cfg.CacheDir)
	}
	if cfg.MaxDBReaders != 12 {
		t.Errorf("MaxDBReaders = %d, want %d", cfg.MaxDBReaders, 12)
	}
	if cfg.ShutdownTimeout != 3*time.Second {
		t.Errorf("ShutdownTimeout = %v, want %v", cfg.ShutdownTimeout, 3*time.Second)
	}
	if cfg.MaintenanceEnabled {
		t.Error("MaintenanceEnabled = true, want false")
	}
	if cfg.MaintenanceInterval != 30*time.Minute {
		t.Errorf("MaintenanceInterval = %v, want %v", cfg.MaintenanceInterval, 30*time.Minute)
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

func TestLoadRejectsInvalidMaxDBReaders(t *testing.T) {
	t.Parallel()

	_, err := load(func(key string) string {
		if key == "BOOKCATALOG_DB_READERS" {
			return "0"
		}
		return ""
	})
	if err == nil {
		t.Fatal("load() error = nil, want an invalid readers error")
	}
}

func TestLoadRejectsInvalidMaintenanceInterval(t *testing.T) {
	t.Parallel()

	_, err := load(func(key string) string {
		if key == "BOOKCATALOG_MAINTENANCE_INTERVAL" {
			return "not-a-duration"
		}
		return ""
	})
	if err == nil {
		t.Fatal("load() error = nil, want an invalid maintenance interval error")
	}
}

func TestLoadRejectsInvalidMaintenanceEnabled(t *testing.T) {
	t.Parallel()

	_, err := load(func(key string) string {
		if key == "BOOKCATALOG_MAINTENANCE_ENABLED" {
			return "maybe"
		}
		return ""
	})
	if err == nil {
		t.Fatal("load() error = nil, want an invalid maintenance enabled error")
	}
}
