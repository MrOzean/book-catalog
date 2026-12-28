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
	if cfg.APITimeout != 30*time.Second {
		t.Errorf("APITimeout = %v, want %v", cfg.APITimeout, 30*time.Second)
	}
	if cfg.ExtractTimeout != 60*time.Second {
		t.Errorf("ExtractTimeout = %v, want %v", cfg.ExtractTimeout, 60*time.Second)
	}
	if cfg.ExtractMaxParallel != 2 {
		t.Errorf("ExtractMaxParallel = %d, want %d", cfg.ExtractMaxParallel, 2)
	}
	if cfg.EnrichArchiveWorkers != 4 {
		t.Errorf("EnrichArchiveWorkers = %d, want %d", cfg.EnrichArchiveWorkers, 4)
	}
	if cfg.ComicMaxImageMP != 120 {
		t.Errorf("ComicMaxImageMP = %d, want %d", cfg.ComicMaxImageMP, 100)
	}
	if cfg.BackgroundMaxCPUPercent != 25 {
		t.Errorf("BackgroundMaxCPUPercent = %d, want %d", cfg.BackgroundMaxCPUPercent, 25)
	}
	if cfg.ImportChunkSize != 5000 {
		t.Errorf("ImportChunkSize = %d, want %d", cfg.ImportChunkSize, 5000)
	}
	if cfg.SlowRequestThreshold != 5*time.Second {
		t.Errorf("SlowRequestThreshold = %v, want %v", cfg.SlowRequestThreshold, 5*time.Second)
	}
	if !cfg.OPDSEnabled {
		t.Error("OPDSEnabled = false, want true by default")
	}
	if cfg.OPDSPasswordPolicy != "standard" {
		t.Errorf("OPDSPasswordPolicy = %q, want standard", cfg.OPDSPasswordPolicy)
	}
	if !cfg.KOSyncEnabled {
		t.Error("KOSyncEnabled = false, want true by default")
	}
	if cfg.KOSyncPasswordPolicy != "standard" {
		t.Errorf("KOSyncPasswordPolicy = %q, want standard", cfg.KOSyncPasswordPolicy)
	}
}

func TestLoadKOSyncConfig(t *testing.T) {
	t.Parallel()

	cfg, err := load(func(name string) string {
		switch name {
		case "BOOKCATALOG_KOSYNC_ENABLED":
			return "false"
		case "BOOKCATALOG_KOSYNC_PASSWORD_POLICY":
			return "off"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatalf("load() error = %v", err)
	}
	if cfg.KOSyncEnabled || cfg.KOSyncPasswordPolicy != "off" {
		t.Errorf("KOSync config = enabled %v policy %q, want false/off", cfg.KOSyncEnabled, cfg.KOSyncPasswordPolicy)
	}
	for _, env := range [2][2]string{
		{"BOOKCATALOG_KOSYNC_ENABLED", "maybe"},
		{"BOOKCATALOG_KOSYNC_PASSWORD_POLICY", "invalid"},
	} {
		if _, err := load(func(name string) string {
			if name == env[0] {
				return env[1]
			}
			return ""
		}); err == nil {
			t.Errorf("load() with invalid %s error = nil, want error", env[0])
		}
	}
}

func TestLoadOPDSConfig(t *testing.T) {
	t.Parallel()

	cfg, err := load(func(name string) string {
		switch name {
		case "BOOKCATALOG_OPDS_ENABLED":
			return "false"
		case "BOOKCATALOG_OPDS_PASSWORD_POLICY":
			return "strict"
		case "BOOKCATALOG_PUBLIC_URL":
			return "https://books.example.com/"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatalf("load() error = %v", err)
	}
	if cfg.OPDSEnabled {
		t.Error("OPDSEnabled = true, want false")
	}
	if cfg.OPDSPasswordPolicy != "strict" {
		t.Errorf("OPDSPasswordPolicy = %q, want strict", cfg.OPDSPasswordPolicy)
	}
	if cfg.PublicURL != "https://books.example.com" {
		t.Errorf("PublicURL = %q", cfg.PublicURL)
	}

	if _, err := load(func(name string) string {
		if name == "BOOKCATALOG_OPDS_PASSWORD_POLICY" {
			return "invalid"
		}
		return ""
	}); err == nil {
		t.Error("load() with invalid OPDS policy error = nil, want error")
	}
}

func TestLoadCustomValues(t *testing.T) {
	t.Parallel()

	values := map[string]string{
		"BOOKCATALOG_HTTP_HOST":                  "0.0.0.0",
		"BOOKCATALOG_HTTP_PORT":                  "9090",
		"BOOKCATALOG_LOG_LEVEL":                  "debug",
		"BOOKCATALOG_DATA_DIR":                   `D:\book-catalog\data`,
		"BOOKCATALOG_CACHE_DIR":                  `D:\book-catalog\cache`,
		"BOOKCATALOG_DB_READERS":                 "12",
		"BOOKCATALOG_SHUTDOWN_TIMEOUT":           "3s",
		"BOOKCATALOG_MAINTENANCE_ENABLED":        "false",
		"BOOKCATALOG_MAINTENANCE_INTERVAL":       "30m",
		"BOOKCATALOG_API_TIMEOUT":                "45s",
		"BOOKCATALOG_EXTRACT_TIMEOUT":            "0",
		"BOOKCATALOG_EXTRACT_MAX_PARALLEL":       "4",
		"BOOKCATALOG_ENRICH_ARCHIVE_WORKERS":     "6",
		"BOOKCATALOG_COMIC_MAX_IMAGE_MP":         "110",
		"BOOKCATALOG_BACKGROUND_MAX_CPU_PERCENT": "0",
		"BOOKCATALOG_IMPORT_CHUNK_SIZE":          "1000",
		"BOOKCATALOG_SLOW_REQUEST_THRESHOLD":     "0",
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
	if cfg.APITimeout != 45*time.Second {
		t.Errorf("APITimeout = %v, want %v", cfg.APITimeout, 45*time.Second)
	}
	if cfg.ExtractTimeout != 0 {
		t.Errorf("ExtractTimeout = %v, want 0 (limit disabled)", cfg.ExtractTimeout)
	}
	if cfg.ExtractMaxParallel != 4 {
		t.Errorf("ExtractMaxParallel = %d, want %d", cfg.ExtractMaxParallel, 4)
	}
	if cfg.EnrichArchiveWorkers != 6 {
		t.Errorf("EnrichArchiveWorkers = %d, want %d", cfg.EnrichArchiveWorkers, 6)
	}
	if cfg.ComicMaxImageMP != 110 {
		t.Errorf("ComicMaxImageMP = %d, want %d", cfg.ComicMaxImageMP, 110)
	}
	if cfg.BackgroundMaxCPUPercent != 0 {
		t.Errorf("BackgroundMaxCPUPercent = %d, want 0 (limit disabled)", cfg.BackgroundMaxCPUPercent)
	}
	if cfg.ImportChunkSize != 1000 {
		t.Errorf("ImportChunkSize = %d, want %d", cfg.ImportChunkSize, 1000)
	}
	if cfg.SlowRequestThreshold != 0 {
		t.Errorf("SlowRequestThreshold = %v, want 0 (logging disabled)", cfg.SlowRequestThreshold)
	}
}

func TestLoadOIDCStripsDiscoveryDocumentSuffix(t *testing.T) {
	t.Parallel()

	// Частая ошибка: в ISSUER указан полный URL discovery-документа —
	// суффикс срезается, иначе discovery уходит на двойной путь и 404.
	values := map[string]string{
		"BOOKCATALOG_OIDC_ISSUER":        "https://sso.example.com/application/o/book-catalog/.well-known/openid-configuration",
		"BOOKCATALOG_OIDC_CLIENT_ID":     "book-catalog",
		"BOOKCATALOG_OIDC_CLIENT_SECRET": "secret",
		"BOOKCATALOG_OIDC_REDIRECT_URI":  "https://books.example.com/api/v1/auth/oidc/callback",
	}
	cfg, err := load(func(key string) string { return values[key] })
	if err != nil {
		t.Fatalf("load() error = %v", err)
	}
	want := "https://sso.example.com/application/o/book-catalog/"
	if cfg.OIDC.Issuer != want {
		t.Errorf("OIDC.Issuer = %q, want %q", cfg.OIDC.Issuer, want)
	}
}

func TestLoadDefaultLanguage(t *testing.T) {
	t.Parallel()

	cfg, err := load(func(name string) string {
		if name == "BOOKCATALOG_DEFAULT_LANGUAGE" {
			return "EN-us"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("load() error = %v", err)
	}
	if cfg.DefaultLanguage != "en" {
		t.Errorf("DefaultLanguage = %q, want en", cfg.DefaultLanguage)
	}

	if _, err := load(func(name string) string {
		if name == "BOOKCATALOG_DEFAULT_LANGUAGE" {
			return "de"
		}
		return ""
	}); err == nil {
		t.Error("load() with unsupported default language error = nil, want error")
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

func TestLoadRejectsInvalidAPITimeout(t *testing.T) {
	t.Parallel()

	_, err := load(func(key string) string {
		if key == "BOOKCATALOG_API_TIMEOUT" {
			return "-5s"
		}
		return ""
	})
	if err == nil {
		t.Fatal("load() error = nil, want an invalid API timeout error")
	}
}

func TestLoadRejectsInvalidImportChunkSize(t *testing.T) {
	t.Parallel()

	_, err := load(func(key string) string {
		if key == "BOOKCATALOG_IMPORT_CHUNK_SIZE" {
			return "0"
		}
		return ""
	})
	if err == nil {
		t.Fatal("load() error = nil, want an invalid import chunk size error")
	}
}

func TestLoadRejectsInvalidSlowRequestThreshold(t *testing.T) {
	t.Parallel()

	_, err := load(func(key string) string {
		if key == "BOOKCATALOG_SLOW_REQUEST_THRESHOLD" {
			return "-1s"
		}
		return ""
	})
	if err == nil {
		t.Fatal("load() error = nil, want an invalid slow request threshold error")
	}
}

func TestLoadRejectsInvalidExtractMaxParallel(t *testing.T) {
	t.Parallel()

	_, err := load(func(key string) string {
		if key == "BOOKCATALOG_EXTRACT_MAX_PARALLEL" {
			return "0"
		}
		return ""
	})
	if err == nil {
		t.Fatal("load() error = nil, want an invalid extract parallelism error")
	}
}

func TestLoadRejectsInvalidEnrichArchiveWorkers(t *testing.T) {
	t.Parallel()

	_, err := load(func(key string) string {
		if key == "BOOKCATALOG_ENRICH_ARCHIVE_WORKERS" {
			return "0"
		}
		return ""
	})
	if err == nil {
		t.Fatal("load() error = nil, want an invalid enrich archive workers error")
	}
}

func TestLoadRejectsInvalidComicMaxImageMP(t *testing.T) {
	t.Parallel()

	for _, value := range []string{"0", "-5", "abc"} {
		_, err := load(func(key string) string {
			if key == "BOOKCATALOG_COMIC_MAX_IMAGE_MP" {
				return value
			}
			return ""
		})
		if err == nil {
			t.Fatalf("load() error = nil, want an invalid comic max image MP error for %q", value)
		}
	}
}

func TestLoadRejectsInvalidBackgroundMaxCPUPercent(t *testing.T) {
	t.Parallel()

	for _, value := range []string{"-1", "101", "abc"} {
		_, err := load(func(key string) string {
			if key == "BOOKCATALOG_BACKGROUND_MAX_CPU_PERCENT" {
				return value
			}
			return ""
		})
		if err == nil {
			t.Fatalf("load() со значением %q: error = nil, want ошибку валидации", value)
		}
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
