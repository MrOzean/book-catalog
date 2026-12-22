# AGENTS.md — Файлы книг, загрузки, PWA и офлайн

book-source-resolver, OPFS/BookFileStore, DownloadManager, PWA-кэш, readingCache и NetworkStatus.

## Устройство

```text
  books/                     — book-source-resolver: единые правила sourceFormat →
                               localFormat/convert/downloadUrl/OPFS-формата (TXT/MD →
                               FB2) для читалки и DownloadManager; book-file-store:
                               файлы книг в OPFS (каталог books,
                               имя `<fileId>.<format>` — расширение нужно движку;
                               незавершённые загрузки — `<fileId>.<format>.part`
                               с openPart/promotePart/deletePart). Читалка открывает
                               книгу из кэша без сети; фоновая запись при чтении
                               опциональна, а явные загрузки ведёт
                               download-manager.service (M3): манифесты в коллекции
                               downloads (LOCAL_DB_VERSION 5), resume через Range
                               (206; архивы отвечают 200 → перезапись с нуля),
                               проверка xxh64 (xxh64.ts, BigInt) по заголовку
                               X-Content-Hash, estimate()/persist(), прогрев
                               обложки через SW. auth-store хранит последний профиль
                               в localStorage для офлайн-входа PWA (сетевая ошибка
                               /auth/me, но не 401). Страница /downloads —
                               вкладка «На устройстве» в /reading
                               (modules/reading/components/downloads-panel: локальный поиск,
                               квота, прогресс; /downloads — редирект туда).
                               reading-cache.service (LOCAL_DB_VERSION 6,
                               коллекция readingCache) хранит снимки полок и
                               «Продолжить чтение»: офлайн списки на главной и в
                               /reading остаются живыми, а нескачанные книги
                               (нет в OPFS — проверка DownloadManager.checkLocal,
                               включая онлайн-кэш читалки) блокируются для чтения.
                               NetworkStatus (services/network-status.service) —
                               единый сигнал online: при офлайне Cover, каталог,
                               фасетки, полки, VersionCheck и SyncGateway не шлют
                               заведомо обречённые запросы, а страницы показывают
                               офлайн-заглушки (каталог — локальный поиск по
                               скачанным книгам, см. catalog-offline.ts).
                               В профиле («Моё чтение») настройка
                               autoDownloadOnRead — регистрация скачанного
                               читалкой blob в DownloadManager без повторного запроса
```

## PWA и офлайн-загрузки

**PWA и офлайн-загрузки (M3)**: production-сборка Angular включает Service Worker (`web/ngsw-config.json`, `provideServiceWorker` только в prod; app shell prefetch + кэш обложек `book-covers` на 30 дней; книги автоматически не кэшируются), манифест `web/public/manifest.webmanifest` и иконки `public/icons/`. **Грабли: `navigationUrls` обязан содержать `!/api/**`** — иначе SW перехватывает полноценные навигации браузера на API (кнопка OIDC делает `window.location.href = '/api/v1/auth/oidc/login'`, callback от провайдера — тоже навигация) и отдаёт кэшированный index.html вместо редиректа: флоу молча ломается без единой строки в логах (SW отвечает до сети). Полный список навигаций на `/api/*` в UI — только `login.ts` и `profile.ts` (OIDC login/link), остальное — XHR/fetch, которые SW не трогает. При сетевом сбое (не 401) `AuthStore.load()` восстанавливает последний профиль из `localStorage`, чтобы `authGuard` пускал к скачанным книгам без сети; при logout кэш профиля очищается. **DownloadManager** (`web/src/app/services/books/download-manager.service.ts`, коллекция `downloads`, LOCAL_DB_VERSION 6): явные загрузки в OPFS через `BookFileStore` (`.part → ready`, resume через `Range` для folder-источников; архивы без 206 начинают с нуля), проверка `xxh64` по заголовку `X-Content-Hash` (потоковый `xxh64.ts` на BigInt; при докачке и конвертации checksum пропускается), контроль `navigator.storage.estimate()` и `persist()`. Вкладка «На устройстве» в `/reading` — локальный поиск по скачанным книгам (название/авторы/жанры/аннотация, `ё/е`), квота, чтение/повтор/удаление. Кнопка «Сохранить на этом устройстве» — на странице публикации и в строках полок; настройка профиля `autoDownloadOnRead` сохраняет книгу при открытии читалки. Снимки полок и «Продолжить чтение» кэшируются в SignalDB `readingCache` — офлайн списки живые, нескачанные книги заблокированы; при офлайне API-запросы не отправляются (`NetworkStatus`), показываются заглушки.
