# AGENTS.md — Файлы книг, загрузки, PWA и офлайн

book-source-resolver, OPFS/BookFileStore, DownloadManager, StoragePolicyService, CacheGc, PWA-кэш, readingCache и NetworkStatus.

## Устройство

```text
  books/                     — book-source-resolver: единые правила sourceFormat →
                               localFormat/convert/downloadUrl/OPFS-формата (TXT/MD →
                               FB2, RAR/7z-комиксы → CBZ, PDF идёт без convert как
                               localFormat 'pdf' и OPFS `<fileId>.pdf`) для читалки
                               и DownloadManager; book-file-store:
                               файлы книг в OPFS (каталог books,
                               имя `<fileId>.<format>` — расширение нужно движку;
                               незавершённые загрузки — `<fileId>.<format>.part`
                               с openPart/promotePart/deletePart; list() перечисляет
                               готовые файлы — сводка «На устройстве» и «сироты» —
                               файлы без манифеста, онлайн-кэш читалки).
                               Читалка открывает книгу из кэша без сети; фоновая
                               запись при чтении опциональна, а явные и
                               автоматические загрузки ведёт download-manager:
                               манифесты в коллекции downloads (LOCAL_DB_VERSION 5),
                               resume через Range (206; архивы отвечают 200 →
                               перезапись с нуля), проверка xxh64 (xxh64.ts, BigInt)
                               по заголовку X-Content-Hash, estimate()/persist().
                               Загрузки идут через ДВЕ последовательные полосы
                               очереди: explicit (явные жесты: кнопка, диапазон
                               томов) и auto (автосохранение читалки, предзагрузка)
                               — тяжёлый файл в одной полосе не блокирует другую;
                               внутри полосы строго одна передача, дедупликация
                               по ready/downloading/queued.
                               storage-policy.ts — политика хранения (per-device,
                               localStorage `bookcatalog.storagePolicy.v1`; бывший
                               флаг autoDownloadOnRead мигрирует в booksAutoSave и
                               ключ удаляется): раздельные autoSave/preloadNext
                               книг и комиксов, лимиты авто-кэша по видам,
                               потолок размера предзагрузки, evictionGraceDays,
                               wifiOnlyHeavy + networkAllowsHeavyTransfer()
                               (эвристика: saveData/effectiveType/type; десктоп
                               type не отдаёт — только saveData/effectiveType;
                               лимитность Wi-Fi браузер не сообщает — блокируем
                               только заведомо платные сети).
                               cache-gc.service.ts — вытеснение авто-кэша:
                               оркестратор между DownloadManager и данными чтения
                               (books не импортирует reading напрямую); хук
                               onBeforeTransfer ДО проверки квоты; вытесняет только
                               origin='auto' ready старше grace по
                               lastAccessedAt; приоритет: прочитанные комиксы
                               (fraction ≥ 0.98 из локальных позиций) первыми,
                               затем LRU; explicit и текущий файл читалки
                               (setCurrentFile) неприкосновенны; лимиты мягкие —
                               свежий авто-кэш временно живёт сверх.
                               auth-store хранит последний профиль
                               в localStorage для офлайн-входа PWA (сетевая ошибка
                               /auth/me, но не 401). Страница /downloads —
                               вкладка «На устройстве» в /reading
                               (modules/reading/components/downloads-panel: локальный поиск,
                               сводка-стек «что занято» (книги/комиксы ×
                               явные/авто + кэш читалки + прочее), квота, прогресс,
                               группы комиксов по сериям, очистка авто-кэша и
                               кэша читалки; /downloads — редирект туда).
                               reading-cache.service (LOCAL_DB_VERSION 6,
                               коллекция readingCache) хранит снимки полок и
                               «Продолжить чтение»: офлайн списки на главной и в
                               /reading остаются живыми, а нескачанные книги
                               (нет в OPFS — проверка DownloadManager.checkLocal,
                               включая онлайн-кэш читалки) блокируются для чтения.
                               download-publication.ts — общий чистый маппер
                               downloadToPublication(DownloadDoc) → карточка
                               catalog_Publication (манифест → карточка с file
                               availability='available', авторы/жанры/язык/
                               аннотация, включая seriesName/seriesNumber из
                               манифеста — карточка показывает серию и номер
                               выпуска); переиспользуется catalog-offline.ts
                               (реэкспорт оттуда сохранён), гидратацией полок
                               ShelvesStore и офлайн-страницами комиксов.
                               NetworkStatus (services/network-status.service) —
                               единый сигнал online: при офлайне Cover, каталог,
                               фасетки, полки, VersionCheck и SyncGateway не шлют
                               заведомо обречённые запросы, а страницы показывают
                               офлайн-заглушки (каталог — локальный поиск по
                               скачанным книгам, см. catalog-offline.ts).
                               В профиле («Моё чтение») настройки политики
                               хранения; registerOpened читалки сохраняет книгу
                               по booksAutoSave, удалённый комикс качает целиком
                               фоном по comicsAutoSave (чтение не блокируется)
```

## PWA и офлайн-загрузки

**PWA и офлайн-загрузки (M3)**: production-сборка Angular включает Service Worker (`web/ngsw-config.json`, `provideServiceWorker` только в prod; app shell prefetch + кэш обложек `book-covers` на 30 дней; книги автоматически не кэшируются), манифест `web/public/manifest.webmanifest` и иконки `public/icons/`. **Грабли: `navigationUrls` обязан содержать `!/api/**`** — иначе SW перехватывает полноценные навигации браузера на API (кнопка OIDC делает `window.location.href = '/api/v1/auth/oidc/login'`, callback от провайдера — тоже навигация) и отдаёт кэшированный index.html вместо редиректа: флоу молча ломается без единой строки в логах (SW отвечает до сети). Полный список навигаций на `/api/*` в UI — только `login.ts` и `profile.ts` (OIDC login/link), остальное — XHR/fetch, которые SW не трогает. При сетевом сбое (не 401) `AuthStore.load()` восстанавливает последний профиль из `localStorage`, чтобы `authGuard` пускал к скачанным книгам без сети; при logout кэш профиля очищается. **DownloadManager** (`web/src/app/services/books/download-manager.service.ts`, коллекция `downloads`, LOCAL_DB_VERSION 6): загрузки в OPFS через `BookFileStore` (`.part → ready`, resume через `Range` для folder-источников; архивы без 206 начинают с нуля), проверка `xxh64` по заголовку `X-Content-Hash` (потоковый `xxh64.ts` на BigInt; при докачке и конвертации checksum пропускается), контроль `navigator.storage.estimate()` и `persist()`. Манифест `DownloadDoc` несёт `origin` ('explicit' — никогда не вытесняется, 'auto'), `kind` ('books'|'comics'), `seriesName/seriesNumber` (группировка и диапазоны), `lastAccessedAt` (LRU + grace-вытеснение). Вкладка «На устройстве» в `/reading` — сводка-стек занятого места, локальный поиск, группы комиксов по сериям, бейджи «авто», очистка авто-кэша и «сирот» (файлы OPFS без манифеста — остатки онлайн-чтения). Кнопка «Сохранить на этом устройстве» — на странице публикации и в строках полок; на странице серии комиксов — «Скачать тома с … по …» (диапазон по числовым номерам, очередь explicit, в явный жест не действуют лимиты wifiOnlyHeavy). Политика хранения (`storage-policy.ts`, профиль → «Хранилище на этом устройстве»): autoSave при чтении раздельно книг/комиксов (комикс качается фоном, чтение-поток не прерывается), предзагрузка следующего тома/выпуска (размерный потолок, next-unread для комиксов, `CacheGc.canAccommodate` перед постановкой), раздельные лимиты авто-кэша, grace-период вытеснения, wifiOnlyHeavy. Снимки полок и «Продолжить чтение» кэшируются в SignalDB `readingCache` — офлайн списки живые, нескачанные книги заблокированы; при офлайне API-запросы не отправляются (`NetworkStatus`), показываются заглушки.
