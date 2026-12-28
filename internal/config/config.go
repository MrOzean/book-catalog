package config

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"bookcatalog/internal/i18n"
	"bookcatalog/internal/reading"
	"bookcatalog/internal/users"
)

// Дефолты конфигурации, применяемые, когда соответствующие переменные
// окружения не заданы или пусты.
const (
	defaultHTTPPort                = 8080
	defaultReadHeaderTimeout       = 5 * time.Second
	defaultIdleTimeout             = 60 * time.Second
	defaultShutdownTimeout         = 10 * time.Second
	defaultMaxDBReaders            = 8
	defaultMaintenanceInterval     = time.Hour
	defaultMaintenanceRunTimeout   = 5 * time.Minute
	defaultSessionTTL              = 180 * 24 * time.Hour
	defaultAPITimeout              = 30 * time.Second
	defaultExtractTimeout          = 60 * time.Second
	defaultExtractMaxParallel      = 2
	defaultComicCacheMaxMB         = 2048
	defaultComicMaxImageMP         = 120
	defaultEnrichArchiveWorkers    = 4
	defaultBackgroundMaxCPUPercent = 25
	defaultImportChunkSize         = 5000
	defaultSlowRequestThreshold    = 5 * time.Second
)

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "config") }

// Config — полная env-конфигурация сервера. Значения читаются один раз
// в Load; дальше конфиг передаётся по конструкторам зависимостей.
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

	// APITimeout ограничивает время обработки JSON API-запросов: при занятой
	// базе (импорт) или медленном диске клиент получает 503 вместо вечного
	// ожидания. Потоковые endpoint'ы (файлы, обложки) не ограничиваются.
	// 0 отключает ограничение.
	APITimeout time.Duration
	// ExtractTimeout ограничивает одно извлечение обложки/ресурса из книги
	// или архива. ExtractMaxParallel — сколько извлечений выполняется
	// одновременно: лишние запросы ждут слот, не забивая диск.
	ExtractTimeout     time.Duration
	ExtractMaxParallel int
	// ComicCacheMaxMB — лимит дискового кэша подготовленных CBZ
	// (перепаковка CBR/CB7 для случайного доступа и офлайн-чтения в
	// браузере), МБ. BOOKCATALOG_COMIC_CACHE_MAX_MB.
	ComicCacheMaxMB int

	// ComicScanWorkers — число параллельных читателей архивов при импорте
	// комиксов/манги (BOOKCATALOG_COMIC_SCAN_WORKERS). 0 — автоматически
	// по числу ядер CPU (2..8).
	ComicScanWorkers int

	// ComicMaxImageMP — потолок площади одной страницы комикса/манги в
	// мегапикселях (BOOKCATALOG_COMIC_MAX_IMAGE_MP). Страницы крупнее лимита
	// отклоняются на импорте и при чтении: это защита от гигантских растров
	// (декодирование 100+ Мп JPEG в браузере читалки — сотни МБ памяти).
	ComicMaxImageMP int64

	// EnrichArchiveWorkers — сколько архивов фоновая задача library.enrich
	// (хэши + аннотации) распаковывает одновременно: один воркер = один
	// открытый архив со своим декомпрессором (LZMA/RAR/PPMd однопоточны,
	// поэтому параллелизм возможен только между архивами). Одновременных
	// прогонов не бывает — задачи enrich сериализованы менеджером задач
	// (Serial-группа), поэтому пул одного прогона и есть вся нагрузка.
	// Фоновый пул отделён от интерактивного ExtractMaxParallel: обложки
	// не ждут фон. Для HDD стоит снизить до 2 (конкурентные чтения дёргают
	// головку), для SSD можно поднять до 6–8.
	EnrichArchiveWorkers int

	// BackgroundMaxCPUPercent — потолок потребления CPU всем процессом для
	// тяжёлых фоновых операций, в процентах от всей мощности машины: при
	// превышении фоновые воркеры притормаживают (см. internal/cpulimit).
	// Лимит по фактическому CPU, а не по числу воркеров: на двухъядерном
	// NAS даже один тяжёлый поток — половина машины. Побочный эффект —
	// фон уступает CPU интерактивной нагрузке (отдаче контента).
	// 0 отключает ограничение.
	BackgroundMaxCPUPercent int

	// ImportChunkSize — сколько записей импорта накапливается в одной
	// транзакции staging-сессии: чанкованные коммиты освобождают writer
	// между порциями, и записи (создание библиотеки, настройки) не ждут
	// конца импорта. Слишком мелкий чанк замедляет импорт: «горячие»
	// страницы индексов переписываются в WAL на каждом коммите, поэтому
	// дефолт крупный (тысячи записей — секунды флаша раз в чанк).
	ImportChunkSize int

	// SlowRequestThreshold — порог логирования медленных API-запросов
	// (Warn с методом, путём, статусом и длительностью). 0 отключает.
	SlowRequestThreshold time.Duration

	// ReadingSessionGap — окно коалесценции записей прогресса в одну сессию
	// истории чтения: повторная запись по тому же файлу и устройству внутри
	// окна обновляет текущую сессию, за пределами — открывает новую.
	ReadingSessionGap time.Duration

	// Фоновое обслуживание SQLite: чекпоинт WAL + optimize по расписанию.
	MaintenanceEnabled    bool
	MaintenanceInterval   time.Duration
	MaintenanceRunTimeout time.Duration

	// AuthMode: "auto" (по умолчанию — открытый доступ, пока нет ни одного
	// пользователя), "open" (всегда открытый) или "required" (всегда требовать
	// авторизацию). Admin-учётка создаётся bootstrap'ом при первом старте.
	AuthMode      string
	AdminUsername string
	AdminPassword string
	// SessionTTL — срок жизни сессии с продлением при активности. Должен
	// переживать длительное offline-чтение: по умолчанию 180 дней.
	SessionTTL time.Duration

	// DefaultLanguage — язык сервера/OPDS по умолчанию (BOOKCATALOG_DEFAULT_LANGUAGE),
	// если клиент не передал язык явно, в Accept-Language или в профиле UI.
	DefaultLanguage string

	// OPDSEnabled включает маршруты /opds* (BOOKCATALOG_OPDS_ENABLED,
	// по умолчанию true); выключенный OPDS отвечает 404.
	OPDSEnabled bool
	// OPDSPasswordPolicy — политика паролей именованных OPDS-паролей
	// (BOOKCATALOG_OPDS_PASSWORD_POLICY: standard|strict|off).
	OPDSPasswordPolicy users.OPDSPasswordPolicy
	// KOSyncEnabled включает протокол KOSync v1 по /kosync* (BOOKCATALOG_KOSYNC_ENABLED,
	// по умолчанию true); выключенный KOSync отвечает 404.
	KOSyncEnabled bool
	// KOSyncPasswordPolicy — политика паролей устройств KOSync
	// (BOOKCATALOG_KOSYNC_PASSWORD_POLICY: standard|strict|off).
	KOSyncPasswordPolicy users.OPDSPasswordPolicy
	// PublicURL — внешний base URL сервера (BOOKCATALOG_PUBLIC_URL) для
	// абсолютных ссылок в OPDS-лентах за reverse proxy; пустой — из запроса.
	PublicURL string

	// OIDC — вход через внешнего провайдера (Authelia, Keycloak, Authentik,
	// PocketID). Включён, когда задан Issuer.
	OIDC OIDCConfig
}

// OIDCConfig — параметры входа через внешнего OIDC-провайдера. Секреты
// (ClientSecret) логировать нельзя — только факт их наличия.
type OIDCConfig struct {
	Issuer        string
	ClientID      string
	ClientSecret  string
	RedirectURI   string
	UIBaseURL     string
	Scopes        []string
	UsernameClaim string
	AdminClaim    string
	AdminValue    string
}

// Load читает конфигурацию из переменных окружения процесса.
func Load() (Config, error) {
	return load(os.Getenv)
}

// load собирает Config из getenv. Выделен отдельно, чтобы тесты могли
// подставлять фиктивное окружение.
func load(getenv func(string) string) (Config, error) {
	cfg := Config{
		HTTPHost:                valueOrDefault(getenv("BOOKCATALOG_HTTP_HOST"), "127.0.0.1"),
		HTTPPort:                defaultHTTPPort,
		LogLevel:                slog.LevelInfo,
		DataDir:                 valueOrDefault(getenv("BOOKCATALOG_DATA_DIR"), "data"),
		CacheDir:                valueOrDefault(getenv("BOOKCATALOG_CACHE_DIR"), "cache"),
		MaxDBReaders:            defaultMaxDBReaders,
		ReadHeaderTimeout:       defaultReadHeaderTimeout,
		IdleTimeout:             defaultIdleTimeout,
		ShutdownTimeout:         defaultShutdownTimeout,
		MaintenanceEnabled:      true,
		MaintenanceInterval:     defaultMaintenanceInterval,
		MaintenanceRunTimeout:   defaultMaintenanceRunTimeout,
		APITimeout:              defaultAPITimeout,
		ExtractTimeout:          defaultExtractTimeout,
		ExtractMaxParallel:      defaultExtractMaxParallel,
		ComicCacheMaxMB:         defaultComicCacheMaxMB,
		ComicMaxImageMP:         defaultComicMaxImageMP,
		EnrichArchiveWorkers:    defaultEnrichArchiveWorkers,
		BackgroundMaxCPUPercent: defaultBackgroundMaxCPUPercent,
		ImportChunkSize:         defaultImportChunkSize,
		SlowRequestThreshold:    defaultSlowRequestThreshold,
		ReadingSessionGap:       reading.DefaultSessionGap,
		OPDSEnabled:             true,
		OPDSPasswordPolicy:      users.OPDSPasswordPolicyStandard,
		KOSyncEnabled:           true,
		KOSyncPasswordPolicy:    users.OPDSPasswordPolicyStandard,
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

	if value := getenv("BOOKCATALOG_API_TIMEOUT"); value != "" {
		timeout, err := time.ParseDuration(value)
		if err != nil || timeout < 0 {
			return Config{}, fmt.Errorf("BOOKCATALOG_API_TIMEOUT must be a non-negative duration (0 disables the limit)")
		}
		cfg.APITimeout = timeout
	}

	if value := getenv("BOOKCATALOG_EXTRACT_TIMEOUT"); value != "" {
		timeout, err := time.ParseDuration(value)
		if err != nil || timeout < 0 {
			return Config{}, fmt.Errorf("BOOKCATALOG_EXTRACT_TIMEOUT must be a non-negative duration (0 disables the limit)")
		}
		cfg.ExtractTimeout = timeout
	}

	if value := getenv("BOOKCATALOG_EXTRACT_MAX_PARALLEL"); value != "" {
		parallel, err := strconv.Atoi(value)
		if err != nil || parallel < 1 {
			return Config{}, fmt.Errorf("BOOKCATALOG_EXTRACT_MAX_PARALLEL must be a positive number")
		}
		cfg.ExtractMaxParallel = parallel
	}

	if value := getenv("BOOKCATALOG_COMIC_CACHE_MAX_MB"); value != "" {
		size, err := strconv.Atoi(value)
		if err != nil || size < 1 {
			return Config{}, fmt.Errorf("BOOKCATALOG_COMIC_CACHE_MAX_MB must be a positive number")
		}
		cfg.ComicCacheMaxMB = size
	}

	if value := getenv("BOOKCATALOG_COMIC_SCAN_WORKERS"); value != "" {
		workers, err := strconv.Atoi(value)
		if err != nil || workers < 1 {
			return Config{}, fmt.Errorf("BOOKCATALOG_COMIC_SCAN_WORKERS must be a positive number")
		}
		cfg.ComicScanWorkers = workers
	}

	if value := getenv("BOOKCATALOG_COMIC_MAX_IMAGE_MP"); value != "" {
		megapixels, err := strconv.ParseInt(value, 10, 64)
		if err != nil || megapixels < 1 {
			return Config{}, fmt.Errorf("BOOKCATALOG_COMIC_MAX_IMAGE_MP must be a positive number of megapixels")
		}
		cfg.ComicMaxImageMP = megapixels
	}

	if value := getenv("BOOKCATALOG_ENRICH_ARCHIVE_WORKERS"); value != "" {
		workers, err := strconv.Atoi(value)
		if err != nil || workers < 1 {
			return Config{}, fmt.Errorf("BOOKCATALOG_ENRICH_ARCHIVE_WORKERS must be a positive number")
		}
		cfg.EnrichArchiveWorkers = workers
	}

	if value := getenv("BOOKCATALOG_BACKGROUND_MAX_CPU_PERCENT"); value != "" {
		percent, err := strconv.Atoi(value)
		if err != nil || percent < 0 || percent > 100 {
			return Config{}, fmt.Errorf("BOOKCATALOG_BACKGROUND_MAX_CPU_PERCENT must be a number between 0 (unlimited) and 100")
		}
		cfg.BackgroundMaxCPUPercent = percent
	}

	if value := getenv("BOOKCATALOG_IMPORT_CHUNK_SIZE"); value != "" {
		size, err := strconv.Atoi(value)
		if err != nil || size < 1 {
			return Config{}, fmt.Errorf("BOOKCATALOG_IMPORT_CHUNK_SIZE must be a positive number")
		}
		cfg.ImportChunkSize = size
	}

	if value := getenv("BOOKCATALOG_SLOW_REQUEST_THRESHOLD"); value != "" {
		threshold, err := time.ParseDuration(value)
		if err != nil || threshold < 0 {
			return Config{}, fmt.Errorf("BOOKCATALOG_SLOW_REQUEST_THRESHOLD must be a non-negative duration (0 disables slow request logging)")
		}
		cfg.SlowRequestThreshold = threshold
	}

	if value := getenv("BOOKCATALOG_READING_SESSION_GAP"); value != "" {
		gap, err := time.ParseDuration(value)
		if err != nil || gap <= 0 {
			return Config{}, fmt.Errorf("BOOKCATALOG_READING_SESSION_GAP must be a positive duration")
		}
		cfg.ReadingSessionGap = gap
	}

	if value := getenv("BOOKCATALOG_OPDS_ENABLED"); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return Config{}, fmt.Errorf("BOOKCATALOG_OPDS_ENABLED must be a boolean")
		}
		cfg.OPDSEnabled = enabled
	}
	if value := getenv("BOOKCATALOG_OPDS_PASSWORD_POLICY"); value != "" {
		policy, err := users.ParseOPDSPasswordPolicy(value)
		if err != nil {
			return Config{}, fmt.Errorf("BOOKCATALOG_OPDS_PASSWORD_POLICY must be \"standard\", \"strict\" or \"off\"")
		}
		cfg.OPDSPasswordPolicy = policy
	}
	if value := getenv("BOOKCATALOG_KOSYNC_ENABLED"); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return Config{}, fmt.Errorf("BOOKCATALOG_KOSYNC_ENABLED must be a boolean")
		}
		cfg.KOSyncEnabled = enabled
	}
	if value := getenv("BOOKCATALOG_KOSYNC_PASSWORD_POLICY"); value != "" {
		policy, err := users.ParseOPDSPasswordPolicy(value)
		if err != nil {
			return Config{}, fmt.Errorf("BOOKCATALOG_KOSYNC_PASSWORD_POLICY must be \"standard\", \"strict\" or \"off\"")
		}
		cfg.KOSyncPasswordPolicy = policy
	}
	cfg.PublicURL = strings.TrimRight(strings.TrimSpace(getenv("BOOKCATALOG_PUBLIC_URL")), "/")

	if value := getenv("BOOKCATALOG_MAINTENANCE_ENABLED"); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return Config{}, fmt.Errorf("BOOKCATALOG_MAINTENANCE_ENABLED must be a boolean")
		}
		cfg.MaintenanceEnabled = enabled
	}
	if !cfg.MaintenanceEnabled {
		// Допустимо, но WAL будет расти между перезапусками — стоит предупредить.
		logger().Warn("background SQLite maintenance disabled by config")
	}

	if value := getenv("BOOKCATALOG_MAINTENANCE_INTERVAL"); value != "" {
		interval, err := time.ParseDuration(value)
		if err != nil || interval <= 0 {
			return Config{}, fmt.Errorf("BOOKCATALOG_MAINTENANCE_INTERVAL must be a positive duration")
		}
		cfg.MaintenanceInterval = interval
	}

	rawLanguage := strings.TrimSpace(valueOrDefault(getenv("BOOKCATALOG_DEFAULT_LANGUAGE"), string(i18n.Default)))
	defaultLanguage, ok := i18n.Parse(rawLanguage)
	if !ok {
		return Config{}, fmt.Errorf("BOOKCATALOG_DEFAULT_LANGUAGE must be \"ru\" or \"en\"")
	}
	cfg.DefaultLanguage = string(defaultLanguage)

	cfg.AuthMode = valueOrDefault(getenv("BOOKCATALOG_AUTH_MODE"), "auto")
	switch cfg.AuthMode {
	case "auto", "open", "required":
	default:
		return Config{}, fmt.Errorf("BOOKCATALOG_AUTH_MODE must be \"auto\", \"open\" or \"required\"")
	}
	if cfg.AuthMode != "auto" {
		// Нестандартный, но допустимый режим: меняет доступность API без пользователей.
		logger().Warn("non-default auth mode configured", "auth_mode", cfg.AuthMode)
	}
	cfg.AdminUsername = getenv("BOOKCATALOG_ADMIN_USERNAME")
	cfg.AdminPassword = getenv("BOOKCATALOG_ADMIN_PASSWORD")
	cfg.SessionTTL = defaultSessionTTL
	if value := getenv("BOOKCATALOG_SESSION_TTL"); value != "" {
		ttl, err := time.ParseDuration(value)
		if err != nil || ttl <= 0 {
			return Config{}, fmt.Errorf("BOOKCATALOG_SESSION_TTL must be a positive duration")
		}
		cfg.SessionTTL = ttl
	}

	if err := cfg.OIDC.load(getenv); err != nil {
		return Config{}, err
	}

	// Итоговая конфигурация для отладки. Секреты (пароли админа, OIDC
	// client secret) сюда не включаются — они не логируются никогда.
	logger().Debug("config loaded",
		"http_host", cfg.HTTPHost,
		"http_port", cfg.HTTPPort,
		"log_level", cfg.LogLevel.String(),
		"data_dir", cfg.DataDir,
		"cache_dir", cfg.CacheDir,
		"max_db_readers", cfg.MaxDBReaders,
		"read_header_timeout", cfg.ReadHeaderTimeout,
		"idle_timeout", cfg.IdleTimeout,
		"shutdown_timeout", cfg.ShutdownTimeout,
		"api_timeout", cfg.APITimeout,
		"extract_timeout", cfg.ExtractTimeout,
		"extract_max_parallel", cfg.ExtractMaxParallel,
		"comic_cache_max_mb", cfg.ComicCacheMaxMB,
		"comic_scan_workers", cfg.ComicScanWorkers,
		"enrich_archive_workers", cfg.EnrichArchiveWorkers,
		"background_max_cpu_percent", cfg.BackgroundMaxCPUPercent,
		"import_chunk_size", cfg.ImportChunkSize,
		"slow_request_threshold", cfg.SlowRequestThreshold,
		"maintenance_enabled", cfg.MaintenanceEnabled,
		"maintenance_interval", cfg.MaintenanceInterval,
		"maintenance_run_timeout", cfg.MaintenanceRunTimeout,
		"auth_mode", cfg.AuthMode,
		"opds_enabled", cfg.OPDSEnabled,
		"opds_password_policy", string(cfg.OPDSPasswordPolicy),
		"kosync_enabled", cfg.KOSyncEnabled,
		"kosync_password_policy", string(cfg.KOSyncPasswordPolicy),
		"public_url_set", cfg.PublicURL != "",
		"session_ttl", cfg.SessionTTL,
		"oidc_enabled", cfg.OIDC.Issuer != "",
	)

	return cfg, nil
}

// load заполняет OIDCConfig из getenv и валидирует обязательные поля,
// когда провайдер включён (задан Issuer).
func (config *OIDCConfig) load(getenv func(string) string) error {
	config.Issuer = strings.TrimSpace(getenv("BOOKCATALOG_OIDC_ISSUER"))
	// Частая ошибка: в ISSUER указывают полный URL discovery-документа.
	// Библиотека сама дописывает /.well-known/openid-configuration, поэтому
	// суффикс срезаем — иначе discovery уходит на двойной путь и 404.
	// Срезаем без ведущего слэша: issuer (claim iss) у Authentik/Keycloak
	// заканчивается на «/», и iss сверяется строго.
	if trimmed := strings.TrimSuffix(config.Issuer, ".well-known/openid-configuration"); trimmed != config.Issuer {
		logger().Warn("OIDC issuer contained the discovery document path; stripped it — " +
			"BOOKCATALOG_OIDC_ISSUER must be the issuer URL, not the .well-known URL")
		config.Issuer = trimmed
	}
	config.ClientID = getenv("BOOKCATALOG_OIDC_CLIENT_ID")
	config.ClientSecret = getenv("BOOKCATALOG_OIDC_CLIENT_SECRET")
	config.RedirectURI = getenv("BOOKCATALOG_OIDC_REDIRECT_URI")
	config.UIBaseURL = valueOrDefault(getenv("BOOKCATALOG_OIDC_UI_BASE_URL"), "/")
	config.UsernameClaim = getenv("BOOKCATALOG_OIDC_USERNAME_CLAIM")
	config.AdminClaim = getenv("BOOKCATALOG_OIDC_ADMIN_CLAIM")
	config.AdminValue = getenv("BOOKCATALOG_OIDC_ADMIN_VALUE")
	if scopes := strings.TrimSpace(getenv("BOOKCATALOG_OIDC_SCOPES")); scopes != "" {
		config.Scopes = strings.Fields(scopes)
	}

	if config.Issuer == "" {
		// OIDC выключен: остальные параметры не обязательны.
		return nil
	}
	if config.ClientID == "" || config.ClientSecret == "" {
		return fmt.Errorf("BOOKCATALOG_OIDC_CLIENT_ID and BOOKCATALOG_OIDC_CLIENT_SECRET are required when BOOKCATALOG_OIDC_ISSUER is set")
	}
	if config.RedirectURI == "" {
		return fmt.Errorf("BOOKCATALOG_OIDC_REDIRECT_URI is required when BOOKCATALOG_OIDC_ISSUER is set")
	}
	return nil
}

// Address — адрес прослушивания HTTP-сервера "host:port".
func (c Config) Address() string {
	return net.JoinHostPort(c.HTTPHost, strconv.Itoa(c.HTTPPort))
}

// valueOrDefault возвращает fallback для пустого значения env.
func valueOrDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
