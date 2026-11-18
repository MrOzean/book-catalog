package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/importing"
	catalogstore "bookcatalog/internal/catalog/sqlite"
	"bookcatalog/internal/config"
	"bookcatalog/internal/httpserver"
	"bookcatalog/internal/storage"
)

func main() {
	if err := run(); err != nil {
		slog.Error("application stopped with an error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: cfg.LogLevel,
	}))
	slog.SetDefault(logger)

	if err := os.MkdirAll(cfg.CacheDir, 0o755); err != nil {
		return fmt.Errorf("create cache directory: %w", err)
	}

	databases, err := storage.Open(cfg.DataDir, cfg.MaxDBReaders)
	if err != nil {
		return err
	}
	defer func() {
		if err := databases.Close(); err != nil {
			logger.Error("close databases", "error", err)
		}
	}()

	if err := databases.Migrate(context.Background()); err != nil {
		return fmt.Errorf("migrate databases: %w", err)
	}
	logger.Info("databases opened", "dataDir", cfg.DataDir)

	libraryStore := catalogstore.NewLibraryStore(databases.Catalog)
	publicationStore := catalogstore.NewPublicationStore(databases.Catalog)
	catalogService := catalog.NewService(libraryStore)
	importer := importing.NewService(
		libraryStore,
		publicationStore,
		importing.OSFolderScanner{},
	)

	server := &http.Server{
		Addr: cfg.Address(),
		Handler: httpserver.New(logger, httpserver.Dependencies{
			Catalog:   catalogService,
			Importer:  importer,
			Readiness: databases,
		}).Handler(),
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		IdleTimeout:       cfg.IdleTimeout,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("HTTP server started", "address", "http://"+server.Addr)
		serverErr <- server.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")

		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()

		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
			return fmt.Errorf("graceful shutdown: %w", err)
		}

		if err := <-serverErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("HTTP server: %w", err)
		}

		logger.Info("HTTP server stopped")
		return nil
	case err := <-serverErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("HTTP server: %w", err)
	}
}
