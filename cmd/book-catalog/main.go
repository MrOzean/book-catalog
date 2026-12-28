package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"bookcatalog/docs"
	"github.com/google/uuid"
	httpSwagger "github.com/swaggo/http-swagger/v2"

	"bookcatalog/internal/backup"
	"bookcatalog/internal/bookimages"
	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/comics"
	"bookcatalog/internal/catalog/importing"
	"bookcatalog/internal/catalog/search"
	catalogstore "bookcatalog/internal/catalog/sqlite"
	comicsservice "bookcatalog/internal/comics"
	"bookcatalog/internal/config"
	"bookcatalog/internal/content"
	"bookcatalog/internal/covers"
	"bookcatalog/internal/cpulimit"
	"bookcatalog/internal/enrich"
	"bookcatalog/internal/genres"
	"bookcatalog/internal/httpserver"
	"bookcatalog/internal/iolimit"
	"bookcatalog/internal/jobs"
	"bookcatalog/internal/kosync"
	"bookcatalog/internal/maintenance"
	"bookcatalog/internal/oidc"
	"bookcatalog/internal/opds"
	"bookcatalog/internal/reading"
	readingsqlite "bookcatalog/internal/reading/sqlite"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/syncer"
	"bookcatalog/internal/users"
	userssqlite "bookcatalog/internal/users/sqlite"
	"bookcatalog/internal/webui"
)

//go:generate go run github.com/swaggo/swag/cmd/swag init -g main.go -d .,../../internal --parseDependency --parseInternal -o ../../docs

// readersReadiness адаптирует storage.Databases под пробу готовности:
// проверяются только reader-пулы — занятый длительным импортом writer
// не должен ронять readiness, чтение при этом работает.
type readersReadiness struct {
	databases *storage.Databases
}

// PingContext проверяет reader-пулы обеих баз.
func (probe readersReadiness) PingContext(ctx context.Context) error {
	return probe.databases.PingReadersContext(ctx)
}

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
// @tag.name genres
// @tag.description Справочник жанров, алиасы сопоставления и сырые значения.
// @tag.name jobs
// @tag.description Фоновые задачи долгих операций: статус, список, отмена.
// @tag.name reading
// @tag.description Личные данные чтения: прогресс по ReaderLocator, статусы, «Продолжить чтение», история сессий.
// @tag.name sync
// @tag.description Cursor-based синхронизация личных данных между устройствами (журнал изменений, pull/push).

// main — точка входа: при наличии аргумента выполняет служебную команду
// (healthcheck, reset-admin, backup, restore), иначе запускает HTTP-сервер.
func main() {
	if len(os.Args) > 1 {
		if err := runCommand(os.Args[1], os.Args[2:]); err != nil {
			slog.Error("command failed", "command", os.Args[1], "error", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("application stopped with an error", "error", err)
		os.Exit(1)
	}
}

// openUsersService открывает базы и мигрирует их для служебных команд,
// которым нужен только users.sqlite (без поискового движка и HTTP).
func openUsersService(cfg config.Config, logger *slog.Logger) (*storage.Databases, *users.Service, error) {
	databases, err := storage.Open(cfg.DataDir, cfg.MaxDBReaders)
	if err != nil {
		return nil, nil, err
	}
	if err := databases.Migrate(context.Background()); err != nil {
		_ = databases.Close()
		return nil, nil, fmt.Errorf("migrate databases: %w", err)
	}
	userService := users.NewService(userssqlite.NewStore(databases.Users), logger, cfg.SessionTTL)
	return databases, userService, nil
}

// runCommand выполняет служебные команды бинарника:
//
//	book-catalog reset-admin [-login admin] -password <new>
//
// Сбрасывает пароль локального админа (создаёт его при отсутствии) и
// завершает его сессии — способ восстановить доступ без правки users.sqlite.
func runCommand(command string, arguments []string) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))

	logger.Info("service command started", "command", command)
	switch command {
	case "healthcheck":
		return runHealthcheck(arguments, cfg)
	case "reset-admin":
		flags := flag.NewFlagSet("reset-admin", flag.ExitOnError)
		login := flags.String("login", "admin", "логин администратора")
		password := flags.String("password", "", "новый пароль (минимум 8 символов)")
		if err := flags.Parse(arguments); err != nil {
			return err
		}
		if *password == "" {
			return errors.New("flag -password is required")
		}

		databases, userService, err := openUsersService(cfg, logger)
		if err != nil {
			return err
		}
		defer func() { _ = databases.Close() }()

		user, err := userService.ResetAdmin(context.Background(), *login, *password)
		if err != nil {
			return err
		}
		fmt.Printf("admin ready: login=%s role=%s\n", user.Login, user.Role)
		logger.Info("reset-admin complete", "login", user.Login)
		return nil
	case "backup":
		flags := flag.NewFlagSet("backup", flag.ExitOnError)
		outDir := flags.String("out", "", "каталог для копии (catalog.sqlite, users.sqlite, backup.json)")
		if err := flags.Parse(arguments); err != nil {
			return err
		}
		if *outDir == "" {
			return errors.New("flag -out is required")
		}
		databases, err := storage.Open(cfg.DataDir, cfg.MaxDBReaders)
		if err != nil {
			return err
		}
		defer func() { _ = databases.Close() }()
		manifest, err := backup.Backup(context.Background(), databases, *outDir)
		if err != nil {
			return err
		}
		fmt.Printf("backup complete: dir=%s files=%v created=%s\n",
			*outDir, manifest.Files, manifest.CreatedAt.Format(time.RFC3339))
		logger.Info("backup complete", "dir", *outDir, "files", len(manifest.Files))
		return nil
	case "restore":
		flags := flag.NewFlagSet("restore", flag.ExitOnError)
		fromDir := flags.String("from", "", "каталог с копией (сервер должен быть остановлен)")
		if err := flags.Parse(arguments); err != nil {
			return err
		}
		if *fromDir == "" {
			return errors.New("flag -from is required")
		}
		renamed, err := backup.Restore(context.Background(), cfg.DataDir, *fromDir)
		if err != nil {
			return err
		}
		fmt.Printf("restore complete: dataDir=%s preserved=%d\n", cfg.DataDir, len(renamed))
		logger.Info("restore complete", "data_dir", cfg.DataDir, "preserved", len(renamed))
		return nil
	default:
		return fmt.Errorf("unknown command %q (available: healthcheck, reset-admin, backup, restore)", command)
	}
}

// run — обычный запуск сервера: конфигурация, базы, поисковый индекс,
// пользователи, OIDC, обслуживание SQLite, фоновые задачи, HTTP-сервер
// и graceful shutdown по сигналу.
func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: cfg.LogLevel,
	}))
	slog.SetDefault(logger)
	logger.Info("config loaded", "log_level", cfg.LogLevel.String(), "data_dir", cfg.DataDir, "cache_dir", cfg.CacheDir)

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

	// Стартовый TRUNCATE-чекпоинт должен завершиться до любых фоновых
	// воркеров: в отличие от последующих PASSIVE-прогонов он ждёт читателей
	// и блокирует новые SQLite-записи. Дальше сервис только планово/после
	// импорта переносит WAL без остановки записей.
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
	if maintenanceInterval > 0 {
		logger.Info("maintenance started", "interval", maintenanceInterval)
	}

	libraryStore := catalogstore.NewLibraryStore(databases.Catalog)
	publicationStore := catalogstore.NewPublicationStore(databases.Catalog)
	publicationStore.SetImportChunkSize(cfg.ImportChunkSize)

	// Справочник жанров: genres.sqlite засевается встроенным каталогом,
	// резолвер подключается к хранилищу публикаций. Одноразовый бэкфилл
	// переносит жанры из легаси-JSON publications.genres в связи.
	if err := genres.Seed(context.Background(), databases.Genres); err != nil {
		return fmt.Errorf("seed genres: %w", err)
	}
	genresService, err := genres.NewService(databases.Genres, databases.Catalog)
	if err != nil {
		return fmt.Errorf("init genres service: %w", err)
	}
	publicationStore.SetGenreResolver(genresService)
	backfilledGenres, err := genresService.BackfillCatalog(context.Background(), nil)
	if err != nil {
		return fmt.Errorf("backfill genres: %w", err)
	}
	if backfilledGenres > 0 {
		logger.Info("legacy publication genres backfilled", "count", backfilledGenres)
	}

	searchEngine, err := search.Open(filepath.Join(cfg.DataDir, "search", "publications.bleve"))
	if err != nil {
		return err
	}
	defer func() {
		if err := searchEngine.Close(); err != nil {
			logger.Error("close search engine", "error", err)
		}
	}()
	logger.Info("search index opened", "path", filepath.Join(cfg.DataDir, "search", "publications.bleve"))
	searchService := search.NewService(searchEngine, publicationStore, libraryStore)
	comicSeriesIndex, comicSeriesIndexCreated, err := search.OpenComicSeriesIndex(
		filepath.Join(cfg.DataDir, "search", "comics.bleve"),
		publicationStore,
	)
	if err != nil {
		return err
	}
	comicSearchService := search.NewComicSearchService(comicSeriesIndex, libraryStore, publicationStore)
	defer func() {
		if err := comicSearchService.Close(); err != nil {
			logger.Error("close comic series search service", "error", err)
		}
	}()
	// Первичное наполнение или миграция схемы индекса серий идёт в фоне
	// внутри сервиса, не блокируя запуск HTTP-сервера и импорт.
	comicSearchService.StartInitialSync(comicSeriesIndexCreated)
	genresService.SetIndexUpdater(searchService.PublicationsChanged)
	// Старый индекс без точных полей ранжирования требует полного пересоздания
	// (как и backfill жанров): запускаем один фоновый reindex.
	searchNeedsReindex := searchEngine.NeedsReindex()
	if searchNeedsReindex {
		logger.Info("search index schema is outdated; starting background full reindex")
	}
	if backfilledGenres > 0 || searchNeedsReindex {
		go func() {
			if _, err := searchService.Reindex(context.Background(), search.ReindexRequest{}); err != nil {
				logger.Error("background full search reindex failed", "error", err)
			}
		}()
	}
	// Фоновый прогрев снимков словарей и кэша значений фильтров, чтобы первый
	// запрос подсказок UI не платил за перебор словаря Bleve.
	searchService.WarmFilterCache(uuid.Nil)

	catalogService := catalog.NewService(libraryStore, publicationStore)
	contentService := content.NewService(publicationStore, libraryStore)
	defer func() {
		if err := contentService.Close(); err != nil {
			logger.Error("close content service", "error", err)
		}
	}()
	// Общий лимитер распаковок: обложки и ресурсы книг вместе не создают
	// больше ExtractMaxParallel одновременных чтений архивов, чтобы на
	// медленном диске (или во время импорта) запросы ждали очередь слота,
	// а не конкурировали за диск.
	extractLimiter := iolimit.New(cfg.ExtractMaxParallel)
	// Лимиты комикс-архивов едины для импорта и отдачи: потолок площади
	// страницы конфигурируется в мегапикселях (BOOKCATALOG_COMIC_MAX_IMAGE_MP).
	comicLimits := comics.DefaultLimits()
	comicLimits.MaxImagePixels = cfg.ComicMaxImageMP * 1_000_000
	contentService.SetComicLimits(comicLimits)
	contentService.SetComicPreparer(content.NewComicPreparer(
		filepath.Join(cfg.CacheDir, "comics"),
		int64(cfg.ComicCacheMaxMB)<<20,
		comicLimits,
		extractLimiter,
	))
	coverService := covers.NewService(
		publicationStore,
		contentService,
		filepath.Join(cfg.CacheDir, "covers"),
		logger,
		extractLimiter,
		cfg.ExtractTimeout,
	)
	bookImagesService := bookimages.NewService(
		publicationStore,
		contentService,
		filepath.Join(cfg.CacheDir, "resources"),
		logger,
		extractLimiter,
		cfg.ExtractTimeout,
	)
	importer := importing.NewService(
		libraryStore,
		publicationStore,
		importing.OSFolderScanner{},
		comics.Scanner{States: publicationStore, Workers: cfg.ComicScanWorkers, Limits: comicLimits},
		importing.OSINPXScanner{},
		librarySearchSyncer{libraries: libraryStore, publications: searchService, comics: comicSearchService},
	)
	// Фоновая приборка staging-поколений, оставшихся от прерванных импортов
	// (падение процесса): чанкованный импорт коммитит порциями, поэтому
	// после аварии в базе могут остаться частично записанные поколения.
	recoveryCtx, stopRecovery := context.WithCancel(context.Background())
	defer stopRecovery()
	go importer.RunRecoveryLoop(recoveryCtx, importing.RecoveryInterval)

	// Пользователи и сессии. Open mode: пока ни одного пользователя не
	// создано, API работает без авторизации; bootstrap-admin через env.
	userStore := userssqlite.NewStore(databases.Users)
	userService := users.NewService(userStore, logger, cfg.SessionTTL)
	userService.SetOPDSPasswordPolicy(cfg.OPDSPasswordPolicy)
	userService.SetKOSyncPasswordPolicy(cfg.KOSyncPasswordPolicy)
	if err := userService.LoadHasUsers(context.Background()); err != nil {
		return fmt.Errorf("check users: %w", err)
	}
	if err := userService.BootstrapAdmin(context.Background(), cfg.AdminUsername, cfg.AdminPassword); err != nil {
		return err
	}

	// Личные данные чтения (M2): прогресс по ReaderLocator, статусы, история
	// сессий, аннотации (закладки/выделения/заметки), проекция «прочитано».
	// Изменение read_marks точечно обновляет поисковые документы (readUsers) —
	// best-effort, лечится reindex'ом. Хранилище одно (users.sqlite):
	// readingsqlite.Store реализует и Store, и AnnotationStore.
	readingStore := readingsqlite.NewStore(databases.Users)
	readingStateService := reading.NewService(
		readingStore,
		readingStore,
		search.MultiReadChangeNotifier{searchService, comicSearchService},
		cfg.ReadingSessionGap,
	)
	// Проекция «прочитано» обслуживает персональные фильтры hideRead и
	// readingStatus: read-set для SQLite-browse и декорация документов
	// выпусков и серий комиксов при индексации.
	searchService.SetReadSetProvider(readingStateService)
	comicSearchService.SetReadSetProvider(readingStateService)

	// Cursor-based синхронизация личных данных (M3): журнал sync_journal
	// пишется в транзакциях readingsqlite/userssqlite, push идёт через те же
	// доменные сервисы (автостатус, read_marks, LWW и baseVersion).
	syncService := syncer.NewService(
		syncer.NewStore(databases.Users),
		readingStateService,
		userService,
		importer,
		importer,
	)
	// Резолвер комиксных серий для push seriesStatus и серийных элементов полок.
	syncService.SetSeriesResolver(publicationStore)
	// SSE-уведомления после коммита транзакций (REST, sync push и любые
	// другие пути записи): клиент по событию выполняет обычный pull.
	readingStore.SetChangeNotifier(syncService.Notify)
	userStore.SetChangeNotifier(syncService.Notify)

	// KOSync (M5 KOReader): сервер KOSync v1 внутри основного процесса без
	// внешнего koreader-sync-server и Redis. Нативные позиции KOSync хранятся
	// в users.sqlite; мост с веб-прогрессом — по partialMD5 (дайджесты
	// досчитывает library.enrich в общем потоке чтения).
	kosyncBridge := kosync.NewBridge(publicationStore, readingStateService, logger)
	readingStateService.SetProgressListener(kosyncBridge.HandleWebProgress)

	// Фоновое обогащение файлов библиотеки одним проходом: контентные хэши
	// (второй слой идентичности личных данных: перепривязка после
	// переименования файла) + аннотации из метаданных книг (записи INPX
	// приходят без них + старые каталоги импортировались до их появления).
	// Пул воркеров собственный (BOOKCATALOG_ENRICH_ARCHIVE_WORKERS) и
	// отделён от интерактивного лимитера обложек: выдача картинок не ждёт
	// фоновую распаковку.
	enrichService := enrich.NewService(
		publicationStore,
		libraryStore,
		cfg.EnrichArchiveWorkers,
		cpulimit.New(cfg.BackgroundMaxCPUPercent),
	)
	enrichService.SetContentOpener(contentService)

	var oidcClient *oidc.Client
	if cfg.OIDC.Issuer != "" {
		oidcClient = oidc.NewClient(oidc.Config{
			Issuer:        cfg.OIDC.Issuer,
			ClientID:      cfg.OIDC.ClientID,
			ClientSecret:  cfg.OIDC.ClientSecret,
			RedirectURI:   cfg.OIDC.RedirectURI,
			Scopes:        cfg.OIDC.Scopes,
			UsernameClaim: cfg.OIDC.UsernameClaim,
			AdminClaim:    cfg.OIDC.AdminClaim,
			AdminValue:    cfg.OIDC.AdminValue,
		})
		logger.Info("OIDC login enabled", "issuer", cfg.OIDC.Issuer)
	} else {
		logger.Info("OIDC login disabled")
	}

	// После импорта WAL чекпоинтится сразу, не дожидаясь расписания:
	// авточекпоинт на коммитах отключён (замедлял чанкованный импорт).
	importer.SetCheckpointTrigger(maintenanceService.TriggerAsync)

	// Фоновые задачи (импорт, удаление, очистка библиотек, реиндекс):
	// HTTP-эндпоинты только ставят задачи, работа идёт здесь.
	jobsManager := jobs.NewManager(logger, 100)
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		jobsManager.Stop(stopCtx)
	}()

	opdsService := opds.NewService(
		libraryStore,
		publicationStore,
		searchService,
		genresService,
		opds.Options{
			BaseURL:         cfg.PublicURL,
			DefaultLanguage: cfg.DefaultLanguage,
		},
	)
	opdsService.SetReading(readingStateService)
	opdsService.SetComicSeries(publicationStore)
	opdsService.SetComicSeriesSearch(comicSearchService)

	webUI, err := webui.Handler()
	if err != nil {
		return fmt.Errorf("load embedded web UI: %w", err)
	}

	comicService := comicsservice.NewService(publicationStore, contentService, readingStateService)
	comicService.SetSeriesSearch(comicSearchService)
	comicService.SetIssueSearch(searchService)

	server := &http.Server{
		Addr: cfg.Address(),
		Handler: httpserver.New(logger, httpserver.Dependencies{
			Catalog:              catalogService,
			Importer:             importer,
			Search:               unifiedSearchService{Service: searchService, comics: comicSearchService},
			Content:              contentService,
			Origin:               contentService,
			Covers:               coverService,
			BookImages:           bookImagesService,
			Comics:               comicService,
			ComicPages:           contentService,
			Maintenance:          maintenanceService,
			ReadingState:         readingStateService,
			Sync:                 syncService,
			Enricher:             enrichService,
			Genres:               genresService,
			OPDS:                 opdsService,
			OPDSEnabled:          cfg.OPDSEnabled,
			OPDSPasswordPolicy:   cfg.OPDSPasswordPolicy,
			KOSync:               kosyncBridge,
			KOSyncEnabled:        cfg.KOSyncEnabled,
			KOSyncPasswordPolicy: cfg.KOSyncPasswordPolicy,
			PublicURL:            cfg.PublicURL,
			Jobs:                 jobsManager,
			Readiness:            readersReadiness{databases: databases},
			SwaggerUI:            httpSwagger.WrapHandler,
			OpenAPIDocument:      docs.SwaggerInfo.ReadDoc,
			UI:                   webUI,
			Users:                userService,
			OIDC:                 oidcClient,
			AuthMode:             cfg.AuthMode,
			UIBaseURL:            cfg.OIDC.UIBaseURL,
			APITimeout:           cfg.APITimeout,
			SlowRequestThreshold: cfg.SlowRequestThreshold,
		}).Handler(),
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		IdleTimeout:       cfg.IdleTimeout,
	}

	// Graceful shutdown: ловим SIGINT/SIGTERM, перестаём принимать новые
	// соединения (server.Shutdown), ждём завершения активных запросов в
	// пределах ShutdownTimeout, затем по deferred-вызовам останавливаются
	// задачи, обслуживание и закрываются базы с поисковым индексом.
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

// librarySearchSyncer синхронизирует после импорта и книжный индекс Bleve,
// и — для библиотек kind=comics — отдельный индекс комиксных серий.
type librarySearchSyncer struct {
	libraries    catalog.LibraryRepository
	publications importing.SearchSync
	comics       importing.SearchSync
}

func (s librarySearchSyncer) SyncLibrary(ctx context.Context, libraryID uuid.UUID) error {
	if err := s.publications.SyncLibrary(ctx, libraryID); err != nil {
		return err
	}
	library, err := s.libraries.Get(ctx, libraryID)
	if err != nil {
		return err
	}
	if library.Kind != catalog.LibraryKindComics {
		return nil
	}
	return s.comics.SyncLibrary(ctx, libraryID)
}

// unifiedSearchService объединяет админскую реиндексацию книжного индекса и
// индекса серий комиксов в одной фоновой задаче search.reindex.
type unifiedSearchService struct {
	*search.Service
	comics *search.ComicSearchService
}

func (service unifiedSearchService) Reindex(ctx context.Context, request search.ReindexRequest) (search.ReindexResult, error) {
	result, err := service.Service.Reindex(ctx, request)
	if err != nil {
		return result, err
	}
	if _, err := service.comics.Reindex(ctx, request); err != nil {
		return result, fmt.Errorf("reindex comic series: %w", err)
	}
	return result, nil
}
