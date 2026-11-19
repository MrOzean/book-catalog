package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"bookcatalog/docs"
	httpSwagger "github.com/swaggo/http-swagger/v2"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/importing"
	"bookcatalog/internal/catalog/search"
	catalogstore "bookcatalog/internal/catalog/sqlite"
	"bookcatalog/internal/config"
	"bookcatalog/internal/content"
	"bookcatalog/internal/httpserver"
	"bookcatalog/internal/jobs"
	"bookcatalog/internal/maintenance"
	"bookcatalog/internal/storage"
)

//go:generate go run github.com/swaggo/swag/cmd/swag init -g main.go -d .,../../internal --parseDependency --parseInternal -o ../../docs

// @title Book Catalog API
// @version 1.0
// @description API self-hosted сервера каталога книг и комиксов.
// @contact.name Book Catalog Maintainers
// @license.name AGPLv3
// @host localhost:8080
// @BasePath /
// @tag.name system
// @tag.description Служебные endpoint'ы healthcheck и OpenAPI.
// @tag.name libraries
// @tag.description Управление источниками библиотек.
// @tag.name imports
// @tag.description Импорт источников и import generations.
// @tag.name publications
// @tag.description Каталог публикаций, фильтры и пагинация.
// @tag.name search
// @tag.description Полнотекстовый поиск и перестроение поискового индекса.
// @tag.name jobs
// @tag.description Фоновые задачи долгих операций: статус, список, отмена.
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
	searchEngine, err := search.Open(filepath.Join(cfg.DataDir, "search", "publications.bleve"))
	if err != nil {
		return err
	}
	defer func() {
		if err := searchEngine.Close(); err != nil {
			logger.Error("close search engine", "error", err)
		}
	}()
	searchService := search.NewService(searchEngine, publicationStore, libraryStore)
	catalogService := catalog.NewService(libraryStore, publicationStore)
	contentService := content.NewService(publicationStore, libraryStore)
	importer := importing.NewService(
		libraryStore,
		publicationStore,
		importing.OSFolderScanner{},
		importing.OSINPXScanner{},
		searchService,
	)

	maintenanceInterval := cfg.MaintenanceInterval
	if !cfg.MaintenanceEnabled {
		maintenanceInterval = 0
	}
	maintenanceService := maintenance.NewService(
		databases.Catalog,
		maintenanceInterval,
		cfg.MaintenanceRunTimeout,
		logger,
	)
	maintenanceService.Start(context.Background())
	defer maintenanceService.Stop()

	// Фоновые задачи (импорт, удаление, очистка библиотек, реиндекс):
	// HTTP-эндпоинты только ставят задачи, работа идёт здесь.
	jobsManager := jobs.NewManager(logger, 100)
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		jobsManager.Stop(stopCtx)
	}()

	server := &http.Server{
		Addr: cfg.Address(),
		Handler: httpserver.New(logger, httpserver.Dependencies{
			Catalog:         catalogService,
			Importer:        importer,
			Search:          searchService,
			Content:         contentService,
			Maintenance:     maintenanceService,
			Jobs:            jobsManager,
			Readiness:       databases,
			SwaggerUI:       httpSwagger.WrapHandler,
			OpenAPIDocument: docs.SwaggerInfo.ReadDoc,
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
