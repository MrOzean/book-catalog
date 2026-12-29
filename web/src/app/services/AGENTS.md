# AGENTS.md — Services (общие)

Общие сервисы Angular-приложения. Клиентская синхронизация — [sync/AGENTS.md](sync/AGENTS.md), файлы/офлайн/PWA — [books/AGENTS.md](books/AGENTS.md), личное чтение — [reading/AGENTS.md](reading/AGENTS.md).

## auth, local-db

```text
services/                    — публичные сервисы приложения
  auth/                      — auth-store (signals), auth.guard, admin.guard (только роль admin),
                               auth.interceptor (401 → /login)
  local-db.ts                — ЕДИНАЯ локальная БД (SignalDB + @signaldb/indexeddb,
                               база bookcatalog): все object stores объявляются только
                               здесь (settings, readerPrefs, readerPositions,
                               readerAnnotations, syncOutbox, syncMetadata, downloads,
                               readingCache, shelves, shelfItems, smartLists,
                               smartListCache, seriesStatuses) — адаптер
                               при открытии удаляет сторы вне schema, а два
                               prepareIndexedDB с разными схемами на одну БД ломают
                               друг друга. Новый стор/индекс = bump LOCAL_DB_VERSION.
                               createLocalCollection(name) — разделяемая коллекция
                               (один экземпляр на стор через реестр) с write-through
                               в IndexedDB; в тестах (нет indexedDB) — общий кэш
                               в памяти, между тестами сбрасывается через
                               resetLocalCollectionsForTests()
```

## navigation (return-url, navigation-history)

- `services/navigation/return-url.ts` — `internalReturnTo()` (безопасный внутренний путь из `returnTo`) и `readerReturnTo()` (для читалки: главная → `/reading`, `/read/*` запрещён). Ссылки на карточку публикации несут `returnTo` текущего URL; страница публикации использует его для кнопки «Назад», а без него — снимок каталога.
- `services/navigation/navigation-history.service.ts` — помнит предыдущий внутренний URL вкладки с первой навигации; инжектится в `App`, чтобы не пропустить старт. Нужен кнопкам «Назад»: `history.back()` только если `matchesPrevious(target)`, иначе переход по целевому URL (важно для цепочки карточка → читалка → карточка).

## device, error-handler

```text
  device/                    — device.service: идентичность устройства (стабильный
                               deviceId в localStorage — нужен синхронно и до БД;
                               потерял localStorage = новое устройство) + имя
                               «браузер · ОС» (своя эвристика по UA, iPad-маскарад
                               под Macintosh разруливается тачем; имена —
                               локаль-нейтральные бренды, НЕ через i18n: имя
                               хранится в документах и едет в sync, язык UI
                               может смениться) + класс устройства
                               (formFactor desktop/mobile/tablet, touch). formFactor —
                               для дефолтов и данных; адаптивная вёрстка — на
                               CSS-медиазапросах. deviceId — tie-break LWW и
                               origin-устройство в sync-документах (позиции,
                               аннотации, полки, статусы), имя — для будущего
                               экрана «Мои устройства»
  error-handler.ts           — AppErrorHandler: гасит безобидный спам «ResizeObserver
                               loop…» от пагинатора читалки (в dev он летит сотнями
                               через provideBrowserGlobalErrorListeners и топит
                               реальные ошибки); остальные ошибки — как обычно
```

## settings, i18n, genres, density/theme/version/format/timeout

```text
  settings/                  — user-settings.service: персональные настройки (ui.language,
                               ui.viewState; тема/плотность/CatalogPrefs/читалка —
                               per-device и сюда не входят). Коллекция settings
                               (документ на userId) из общей локальной БД (local-db.ts),
                               локальные правки мгновенны, на сервер и обратно уезжают
                               через SyncGateway (сущность settings, outbox/pull/SSE);
                               конфликт — last-writer-wins по _hlc (fallback _updatedAt)
                               внутри JSON-документа (как на клиенте, так и в syncer на
                               сервере), входящие изменения применяются через
                               applyRemoteSettings из App.
                               Гость и open mode — без персистентности. Грабли SignalDB v2:
                               синхронный findOne вне reactive scope запрещён — читаем
                               findOne({id}, { async: true }); upsert не создаёт документ из
                               селектора — update + insert с fallback при гонке
  reading/                   — shelves.service.ts: local-first ShelvesStore и SmartListsStore
                               (коллекции shelves/shelfItems/smartLists/smartListCache,
                               LOCAL_DB_VERSION 8): полки (элементы-выпуски и
                               элементы-серии сериализуются в outbox строго со своим
                               целевым ID) и правила мгновенно пишутся
                               в SignalDB + outbox (shelf/shelfItem/smartList),
                               гидратация карточек полок батчем, выдача умного списка
                               с сервера (page/pageSize или cursor) + кэш последней
                               выдачи для офлайна (догрузка курсором кэш первой
                               порции не затирает);
                               smart-list-rule.ts — SmartListRule и маппинг фильтров
                               каталога ↔ правило ↔ query-параметры ссылки.
                               reading.service (ReadingStateService): фасад личных данных
                               чтения (M2) поверх сгенерированного ReadingService — серверный
                               прогресс, статусы, «Продолжить чтение», полки, история,
                               аннотации (закладки/выделения/заметки файла).
                               Единая семантика: гость — всё выключено (enabled=false,
                               только локальные позиции reader-position), open mode —
                               работает (backend пишет под Nil UUID); сбои сети/404 не
                               пробрасываются (null/пусто), конфликты позиций решает
                               серверный LWW. Хелперы локатора: toLocator/cfiFromLocator
                               ({type:'cfi',cfi}; неизвестный type → null) и pickFresher
                               (LWW-выбор по updatedAt, при равенстве — серверная).
                               Списки (continue/shelf/history) отдают Observable как есть;
                               page/pageSize-режим API (с total), cursor-режим — keyset
                               для полок/истории. Здесь же series-status.service.ts
                               (SeriesStatusStore — local-first явные статусы комиксных
                               серий в коллекции seriesStatuses, синхронизация сущностью
                               seriesStatus) и reader-locator (opaque ReaderLocator
                               любого типа), local-first stores
                               reader-position/reader-annotations (плюс shelves.service
                               выше): они общие для sync и читалки/каталога, поэтому
                               не живут в modules/reader; исходящие правки идут через
                               outbox SyncGateway (HLC/tombstone/LWW)
  i18n/                      — language.service (ru/en, localStorage, синхрон с zorro-локалью),
                               transloco-loader (fetch /i18n/<lang>.json),
                               date.pipe.ts (bcDate: formatDate по LanguageService.current,
                               регистрирует locale-данные ru/en; в шаблонах вместо штатного date);
                               выбор языка авторизованного пользователя дополнительно
                               сохраняется в профиль через user-settings (приоритет над
                               localStorage при входе)
  publication-filters/       — publication-filters.ts: общая модель PublicationFilters
                               (фильтры поиска публикаций), PUBLICATION_FILTER_KEYS,
                               PublicationFilterPatch и applyPublicationFilterPatch
                               (каталог мержит патч в URL, умные списки — в форму);
                               publication-facet-values.ts — кэш библиотек/языков/жанров
                               (/libraries, /search/filters) для контролов каталога и
                               умных списков; библиотеки и фасетки языков/жанров
                               кэшируются отдельно на kind (каталог/списки — 'books',
                               комиксы — 'comics', фильтрация серверная через ?kind=);
                               language-names.ts —
                               человеческие названия языков (Intl.DisplayNames + компактный фолбэк)
  genres/                    — genre-dictionary + genre-tree: справочник жанров с backend
                               (`GET /api/v1/genres`, genres.sqlite поверх канонического JSON,
                               24 группы/275 жанров, названия для всех языков); грузится
                               один раз при инициализации сервиса, без localStorage и
                               персистентного кэша, как остальные справочники; при ошибке
                               названия показываются кодами; реактивен к смене языка UI.
                               nodes()/nodesPresent()
                               для дерева фильтра (сырые значения не из справочника —
                               отдельной группой «Прочие жанры», filter.otherGenres),
                               name() для отображения кодов названиями, неизвестное сырьё —
                               как есть (карточки, чипсы, страница публикации). Живёт
                               в services, т.к. используется и ui/publication-card
  density.service.ts         — глобальная плотность таблиц (comfortable/compact, localStorage,
                               data-density на <html>; отступы — токены в styles.scss)
  theme.service.ts           — тема приложения (white/sepia/dark/black/custom, localStorage):
                               data-theme + data-theme-scheme (light/dark по яркости фона)
                               на <html>, у custom — инлайн-токены (см. конвенцию про темы);
                               ранняя копия логики — инлайн-скрипт index.html (анти-FOUC)
  version-check.service.ts   — механизм «доступна новая версия UI»: postbuild пишет
                               version.json со списком хешированных ассетов из index.html
                               (webui отдаёт его с no-cache), сервис периодически
                               (VERSION_CHECK_INTERVAL_MS, setTimeout-цепочка) сверяет его
                               со своими script/link-тегами
  format.ts                  — formatBytes, coverUrl, downloadUrl
  library-kind.ts            — LIBRARY_KIND_BOOKS/LIBRARY_KIND_COMICS и тип LibraryKind:
                               значения привязаны через satisfies к сгенерированному
                               catalog_LibraryKind; сравнения kind в UI — только
                               через эти константы
  timeout.interceptor.ts     — клиентский backstop-таймаут (45 с) для /api/-запросов:
                               сервер отвечает 503 по своему дедлайну (30 с) раньше,
                               интерцептор страхует от полностью зависших ответов —
                               компонент получает TimeoutError и показывает error-состояние
                               вместо вечного спиннера; не-/api/ URL не ограничивает;
                               исключения (TIMEOUT_EXEMPT_URLS) повторяют серверные
                               timeoutExemptPaths: потоковая отдача (файл/обложка/ресурс)
                               и тяжёлые аналитические выборки (libraries/stats,
                               libraries/publications) не ограничиваются

```
