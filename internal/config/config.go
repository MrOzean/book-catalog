package config

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"time"
)

const (
	defaultHTTPPort              = 8080
	defaultReadHeaderTimeout     = 5 * time.Second
	defaultIdleTimeout           = 60 * time.Second
	defaultShutdownTimeout       = 10 * time.Second
	defaultMaxDBReaders          = 8
	defaultMaintenanceInterval   = time.Hour
	defaultMaintenanceRunTimeout = 5 * time.Minute
)

type Config struct {
	HTTPHost          string
	HTTPPort          int
	LogLevel          slog.Level
	DataDir           string
	CacheDir          string
	MaxDBReaders      int
	ReadHeaderTimeout time.Duration
	IdleTimeout       time.Duration
	ShutdownTimeout   time.Duration

	// Фоновое обслуживание SQLite: чекпоинт WAL + optimize по расписанию.
	MaintenanceEnabled    bool
	MaintenanceInterval   time.Duration
	MaintenanceRunTimeout time.Duration
}

func Load() (Config, error) {
	return load(os.Getenv)
}

func load(getenv func(string) string) (Config, error) {
	cfg := Config{
		HTTPHost:              valueOrDefault(getenv("BOOKCATALOG_HTTP_HOST"), "127.0.0.1"),
		HTTPPort:              defaultHTTPPort,
		LogLevel:              slog.LevelInfo,
		DataDir:               valueOrDefault(getenv("BOOKCATALOG_DATA_DIR"), "data"),
		CacheDir:              valueOrDefault(getenv("BOOKCATALOG_CACHE_DIR"), "cache"),
		MaxDBReaders:          defaultMaxDBReaders,
		ReadHeaderTimeout:     defaultReadHeaderTimeout,
		IdleTimeout:           defaultIdleTimeout,
		ShutdownTimeout:       defaultShutdownTimeout,
		MaintenanceEnabled:    true,
		MaintenanceInterval:   defaultMaintenanceInterval,
		MaintenanceRunTimeout: defaultMaintenanceRunTimeout,
	}

	if value := getenv("BOOKCATALOG_HTTP_PORT"); value != "" {
		port, err := strconv.Atoi(value)
		if err != nil || port < 1 || port > 65535 {
			return Config{}, fmt.Errorf("BOOKCATALOG_HTTP_PORT must be a number between 1 and 65535")
		}
		cfg.HTTPPort = port
	}

	if value := getenv("BOOKCATALOG_DB_READERS"); value != "" {
		readers, err := strconv.Atoi(value)
		if err != nil || readers < 1 {
			return Config{}, fmt.Errorf("BOOKCATALOG_DB_READERS must be a positive number")
		}
		cfg.MaxDBReaders = readers
	}

	if value := getenv("BOOKCATALOG_LOG_LEVEL"); value != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(value)); err != nil {
			return Config{}, fmt.Errorf("parse BOOKCATALOG_LOG_LEVEL: %w", err)
		}
	}

	if value := getenv("BOOKCATALOG_SHUTDOWN_TIMEOUT"); value != "" {
		timeout, err := time.ParseDuration(value)
		if err != nil || timeout <= 0 {
			return Config{}, fmt.Errorf("BOOKCATALOG_SHUTDOWN_TIMEOUT must be a positive duration")
		}
		cfg.ShutdownTimeout = timeout
	}

	if value := getenv("BOOKCATALOG_MAINTENANCE_ENABLED"); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return Config{}, fmt.Errorf("BOOKCATALOG_MAINTENANCE_ENABLED must be a boolean")
		}
		cfg.MaintenanceEnabled = enabled
	}

	if value := getenv("BOOKCATALOG_MAINTENANCE_INTERVAL"); value != "" {
		interval, err := time.ParseDuration(value)
		if err != nil || interval <= 0 {
			return Config{}, fmt.Errorf("BOOKCATALOG_MAINTENANCE_INTERVAL must be a positive duration")
		}
		cfg.MaintenanceInterval = interval
	}

	return cfg, nil
}

func (c Config) Address() string {
	return net.JoinHostPort(c.HTTPHost, strconv.Itoa(c.HTTPPort))
}

func valueOrDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
