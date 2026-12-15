# AGENTS.md — Web UI (Angular)

Angular 22 (standalone, signals, zoneless) + NG-ZORRO + Transloco. Собранный UI встраивается в Go-бинарник через `go:embed` (см. `postbuild`).

## Структура `src/app/`

```
app.ts|html|scss|spec        — корневой shell (topbar, язык, пользователь, router-outlet);
                               навигация только для authenticated (гостю — логотип и язык),
                               селект языка в topbar — ТОЛЬКО для гостей (авторизованные
                               меняют язык в профиле); в open mode вместо имени/logout —
                               иконка-ссылка на /profile (там настройки интерфейса);
                               кнопка «Войти» скрыта на /login; после загрузки сессии
                               применяет язык из профиля (user-settings); запускает
                               VersionCheckService и показывает баннер «доступна новая
                               версия UI» между topbar и контентом; на /read shell
                               переключается в full-bleed (класс shell--reader:
                               flex-колонка на паре 100vh → 100dvh без полей —
                               без vh-фолбэка браузеры без dvh схлопывали
                               flex-цепочку (stage абсолютный, своей высоты нет),
                               а одиночный 100vh у body/:host давал пустую
                               полосу под читалкой при показанной адресной
                               строке; контент тянется
                               flex'ом), а topbar не рендерится вовсе — у читалки
                               свой хром
app.config.ts                — провайдеры: http+interceptor, router, zorro icons/i18n, transloco
app.routes.ts                — lazy loadChildren по модулям; защищённые роуты под authGuard

api/generated/               — swagger-gen клиенты. НЕ РЕДАКТИРОВАТЬ и не писать свои:
                               перегенерация `npm run api:generate` (из ../docs/swagger.json,
                               запускается автоматически в prebuild)

services/                    — публичные сервисы приложения
  auth/                      — auth-store (signals), auth.guard, admin.guard (только роль admin),
                               auth.interceptor (401 → /login)
  local-db.ts                — ЕДИНАЯ локальная БД (SignalDB + @signaldb/indexeddb,
                               база bookcatalog): все object stores объявляются только
                               здесь (settings, readerPrefs, readerPositions,
                               readerAnnotations, syncOutbox, syncMetadata) — адаптер
                               при открытии удаляет сторы вне schema, а два
                               prepareIndexedDB с разными схемами на одну БД ломают
                               друг друга. Новый стор/индекс = bump LOCAL_DB_VERSION.
                               createLocalCollection(name) — разделяемая коллекция
                               (один экземпляр на стор через реестр) с write-through
                               в IndexedDB; в тестах (нет indexedDB) — общий кэш
                               в памяти, между тестами сбрасывается через
                               resetLocalCollectionsForTests()
  sync/                      — sync-gateway.service (M3): единый клиентский цикл
                               синхронизации личных данных push → pull поверх
                               серверного журнала (/api/v1/sync/*). Локальные сервисы
                               (позиции, аннотации, настройки) мгновенно пишут в свои
                               коллекции и ставят операцию в outbox (syncOutbox,
                               ключ `${userId}:${entityType}:${entityId}`, повторная
                               правка заменяет операцию с НОВЫМ operationId — старая
                               могла уже уйти на сервер). syncNow() отправляет батч
                               (debounce 1.5 с, retry 10 с, online/visibilitychange),
                               обрабатывает applied/conflict
                               (сходится к серверной сущности, открытую книгу не
                               двигает) и затем тянет pull по монотонному курсору
                               (syncMetadata). reset=true от сервера (после restore
                               БД) очищает чистые кэши, сохраняя dirty-правки.
                               Собственных online-слушателей в сервисах больше нет —
                               только SyncGateway. Realtime — EventSource на
                               /api/v1/sync/events: события ready/change будят
                               syncNow() (SSE — только ускоритель pull, reconnect
                               EventSource + ready с cursor наверстывают пропущенное);
                               при смене пользователя/logout поток закрывается.
                               Подписка на входящие изменения —
                               onDidApply (для настроек несёт data с JSON-документом)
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
                               CSS-медиазапросах. deviceId пишется в документы
                               readerPrefs/readerPositions — задел sync M3
                               (серверный ключ настроек станет (userId, deviceId))
  error-handler.ts           — AppErrorHandler: гасит безобидный спам «ResizeObserver
                               loop…» от пагинатора читалки (в dev он летит сотнями
                               через provideBrowserGlobalErrorListeners и топит
                               реальные ошибки); остальные ошибки — как обычно
  books/                     — book-file-store: файлы книг в OPFS (каталог books,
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
                               (modules/reading/downloads-panel: локальный поиск,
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
  settings/                  — user-settings.service: персональные настройки (язык ui.language).
                               Коллекция settings (документ на userId) из общей
                               локальной БД (local-db.ts), локальные правки мгновенны,
                               на сервер уезжают через SyncGateway (enqueue settings
                               upsert + push по SETTINGS_PUSH_DEBOUNCE_MS); конфликт —
                               last-writer-wins по _updatedAt внутри JSON-документа
                               (как на клиенте, так и в syncer на сервере), входящие
                               изменения применяются через applyRemoteSettings из App.
                               Гость и open mode — без персистентности. Грабли SignalDB v2:
                               синхронный findOne вне reactive scope запрещён — читаем
                               findOne({id}, { async: true }); upsert не создаёт документ из
                               селектора — update + insert с fallback при гонке
  reading/                   — reading.service (ReadingStateService): фасад личных данных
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
                               page/pageSize-режим API (с total), cursor-режим — для M3
  i18n/                      — language.service (ru/en, localStorage, синхрон с zorro-локалью),
                               transloco-loader (fetch /i18n/<lang>.json); выбор языка
                               авторизованного пользователя дополнительно сохраняется в профиль
                               через user-settings (приоритет над localStorage при входе)
  genres/                    — genre-dictionary + genre-tree: локализованный справочник
                               жанров FB2-Флибусты из i18n (genreTree, 24 группы/275 жанров,
                               ru/en в одной структуре): nodes()/nodesPresent() для дерева
                               фильтра, name() для отображения кодов человеческими
                               названиями (карточки, чипсы, страница публикации). Живёт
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
  timeout.interceptor.ts     — клиентский backstop-таймаут (45 с) для /api/-запросов:
                               сервер отвечает 503 по своему дедлайну (30 с) раньше,
                               интерцептор страхует от полностью зависших ответов —
                               компонент получает TimeoutError и показывает error-состояние
                               вместо вечного спиннера; не-/api/ URL не ограничивает;
                               исключения (TIMEOUT_EXEMPT_URLS) повторяют серверные
                               timeoutExemptPaths: потоковая отдача (файл/обложка/ресурс)
                               и тяжёлые аналитические выборки (libraries/stats,
                               libraries/publications) не ограничиваются

ui/                          — переиспользуемые компоненты без бизнес-логики модулей
  data-table/                — ЕДИНСТВЕННЫЙ способ рендерить таблицы: заголовок с действиями,
                               состояния error/empty, слоты (плотность переключается в
                               профиле, секция «Интерфейс»)
                               [dataTableActions]/[dataTableFilters], шаблоны #head/#row,
                               пагинация трёх режимов (total → nz-pagination, только
                               hasMore → «Назад/Вперёд», ничего → без пагинации).
                               nzFrontPagination=false зашит внутри
  filter-drawer/             — узел фильтрации таблиц: кнопка «Фильтры» со счётчиком,
                               чипы активных (снятие мгновенное), drawer с ng-content
                               контролами и футером «Сбросить/Применить» (черновик)
  cover/                     — обложка публикации: загрузка blob'ом через HttpClient
                               (отмена запроса при уничтожении компонента, object URL
                               с revoke; уже показанная обложка НЕ сбрасывается при
                               переходе в offline, а для новой без сети читается
                               CoverCache — cover-cache.ts на Cache API, до 500 шт.,
                               прогревается при скачивании книги в DownloadManager), lazy-старт по IntersectionObserver,
                               спиннер на время загрузки — в СОБСТВЕННОМ
                               абсолютном центрирующем слое (.cover__spin):
                               страницы вешают на хост классы с display: block,
                               которые бьют :host по специфичности, и центровка
                               не должна от display хоста зависеть (спиннер
                               прилипал к верху обложки), плейсхолдер — проецируемый
                               ng-content; output (gone) — API ответил 410 Gone
                               (файл пропал с диска): карточка показывает бейдж
                               «нет файла», страница публикации — статус missing
                               и прячет скачивание; cover-loader.ts — очередь с
                               лимитом одновременных загрузок (4), чтобы обложки
                               не забивали пул из 6 соединений браузера и не
                               блокировали API-запросы; cancelPending() гасит все
                               активные и ожидающие загрузки — страница каталога
                               вызывает его при старте загрузки новой порции,
                               т.к. старые карточки живут до прихода данных
  save-offline-button/       — кнопка «Сохранить на этом устройстве» / прогресс
                               внутри кнопки / «Сохранено на этом устройстве»
                               (ссылка на /reading?tab=downloads); состояние из
                               DownloadManager, без сети новая загрузка disabled;
                               выход finished — для перепроверки OPFS. Используется
                               на странице публикации и в строках полок /reading
  publication-card/          — карточка книги (обложка, авторы, серия, жанры,
                               аннотация — publication.annotation, бейджи);
                               input layout: 'grid' (плитка) | 'list' (широкая
                               строка — обложка слева); жанры локализуются
                               через GenreDictionary, в плитке обрезаются
                               сильнее (1 строка жанров, 3 — аннотации)
  search-input/              — строка поиска с debounce, синхрон с внешним value;
                               опциональный label включает плавающий лейбл
                               (обёртка bc-input): лейбл сдвинут вправо через
                               --input-label-left, чтобы не налезать на
                               иконку-префикс
  suggest-input/             — мультизначное поле фильтра: nz-select в режиме tags
                               с серверными подсказками (/search/filters), debounce +
                               switchMap отменяет устаревшие запросы; Enter со свободным
                               текстом добавляет тег; valuesChange — нормализованный
                               список (трим, без пустых и дубликатов); без field —
                               просто tags-ввод (например, ISBN); опциональный label
                               включает плавающий лейбл (обёртка bc-select, плейсхолдер
                               при этом не задаём — его роль выполняет лейбл)
  filter-chips/              — чипы активных фильтров (nz-tag closeable)
  select/                    — селект с плавающим лейблом (Material-style):
                               обёртка над nz-select; лейбл в покое на месте
                               плейсхолдера, при фокусе/выбранном значении
                               встаёт на рамку (детект — по
                               .ant-select-selection-item в DOM). Плейсхолдер
                               у nz-select НЕ задаём: его роль выполняет
                               лейбл, иначе дубль. Обёртка — flex-column
                               (контрол растягивается, инкапсуляция мешает
                               стилизовать спроецированный nz-select напрямую)
  input/                     — то же для input[nz-input]: детект заполнения
                               по :placeholder-shown, поэтому у input
                               ОБЯЗАТЕЛЕН placeholder (хотя бы из пробела) —
                               без него лейбл парит всегда. Стили между
                               контролами НЕ шарим (фокусы типов правим
                               независимо)
  number-input/              — то же для nz-input-number: placeholder=" "
                               на внутреннем input обёртка ставит САМА
                               (ngAfterViewInit), т.к. значение выставляется
                               и программно через ngModel (состояние в URL) —
                               требовать placeholder от потребителя нельзя;
                               nzPlaceHolder не задаём. Там же ставит
                               inputmode="numeric" + pattern="[0-9]*" —
                               nz-input-number рендерит text-input без
                               inputmode, на тачах открывалась обычная
                               клавиатура. Справа у лейбла
                               резерв под степпер (.ant-input-number-handler-wrap)
  color-input/               — нативный input type=color с причёсанным свотчем:
                               без стилей псевдоэлементов Windows/Chrome рисует
                               серую кнопку с прямоугольным блоком цвета внутри —
                               компонент запирает ::-webkit-color-swatch*/
                               ::-moz-color-swatch в одном месте (раньше блок
                               дублировался в профиле и читалке). CVA — ngModel
                               работает как у обычного контрола; подпись —
                               input label или ng-content (кнопка «Авто» у
                               chrome-цветов читалки)
   textarea/                  — многострочное поле (bc-textarea): плавающий
                               лейбл как у bc-input (плейсхолдер НЕ задаём —
                               его роль выполняет лейбл, иначе дубль), CVA
                               (ngModel), авторост высоты minRows..maxRows
                               по scrollHeight, maxlength + счётчик символов,
                               output submitted по Ctrl/Cmd+Enter (модалка
                               заметок читалки)
  radio-group/                — ЕДИНСТВЕННЫЙ способ рендерить радиогруппы-«прессы»
                                (bc-radio-group): solid-кнопки nz-radio-button
                                по конфигу options [{value, label, disabled?}]
                                (строки/числа), CVA (ngModel), size
                                default|small, disabled (инпут + CVA). Пока
                                кнопки помещаются в одну строку — единый сегмент;
                                при переносе на несколько строк разъединяются
                                в чипы (column/row-gap 6px, полная рамка,
                                скрытый ::before) ПО ФАКТУ переноса
                                (ResizeObserver + effect на опции/размер,
                                без медиазапросов на страницах). Disabled-статика
                                zorro (#f5f5f5/#e6e6e6) перекрашена в токены

modules/                     — смысловые блоки = lazy chunks
  auth/    auth.routes.ts + pages/login/         — вход; кнопка OIDC показывается только
           при oidc=true из GET /api/v1/auth/methods; ошибка OIDC callback приходит
           редиректом с ?error=oidc, конфликт логина (учётка с таким логином уже
           есть, дубликат не создаётся) — с ?error=oidc_login_taken и подсказкой
           привязать OIDC в профиле; уже аутентифицированного (включая open mode)
           страница сразу уводит на returnUrl. Open mode (authStore.isOpenMode,
           id = Nil UUID): топбар не показывает ни имя, ни logout — выходить
           некуда и незачем
  profile/ profile.routes.ts + pages/profile/    — личный профиль (/profile): факты
           учётной записи, карточка «Интерфейс» (видна и в open mode), разбитая
           на группы с подзаголовками: «Общее» (язык — LanguageService + фоном
           в серверный профиль; тема — ThemeService, у custom четыре
           bc-color-input; плотность таблиц — DensityService радиогруппой),
           «Каталог» (вид ленты страницы/бесконечный скролл и вид карточек
           сетка/список — радиогруппы поверх boolean-предпочтений CatalogPrefs,
           компактная панель — чекбокс), «Моё чтение» (вид ленты — радиогруппа
           поверх ReadingPrefs); всё per-device из localStorage, радиогруппы
           на bc-radio-group (сами разъединяются в чипы при переносе);
           смена отображаемого
           имени (PATCH /api/v1/profile), карточка
           «Способы входа» (тело — flex-колонка с гэпом: у nz-alert своих
           отступов нет, без гэпа алерты липли к блокам; подсекции «Пароль» и
           «OIDC» с подзаголовками: статус пароля + предупреждение об
           отсутствии, привязки из user.identities:
           привязка через GET /api/v1/auth/oidc/link — полная навигация, результат
           приходит редиректом ?linked=1 / ?error=oidc_link*, отвязка через
           POST /api/v1/profile/oidc/unlink, последний способ входа заблокирован),
           смена пароля (POST /api/v1/profile/password, текущая сессия сохраняется,
           остальные завершаются); у OIDC-only (hasPassword=false) поле текущего
           пароля скрыто — первый пароль задаётся без него; серверные 400 мапятся
           на локализованные тексты по подстроке; для синтетического пользователя
           open mode (id = Nil UUID) формы скрыты
  home/    home.routes.ts + pages/home/          — главная-дашборд: свежие поступления
           каталога (search API, sort=createdAt:desc) + компактные карточки библиотек
  admin/   admin.routes.ts + admin-layout/ (локальная навигация, провайдер JobLauncher)
           + pages/libraries/ + pages/library/ + pages/jobs/ + pages/users/
           job-launcher.ts — общий запуск фоновых задач (защита от повторного клика,
           success/409/error-сообщения); провайдер в AdminLayout, состояние общее
           для всех страниц админки
           /admin/libraries — CRUD источников (library-form.ts — чистые хелперы формы,
           правила полей повторяют валидацию backend), форма создания/редактирования —
           дровер на контролах с плавающими лейблами (bc-input/bc-select),
           запуск импорта/reindex (409 → warning);
           /admin/libraries/:id — детали библиотеки: статистика (nz-statistic + skeleton
           на время загрузки), действия (импорт/reindex/доступность/извлечение
           аннотаций/вычисление хешей/очистка), удаление
           с подтверждением точным именем; generations/ и issues/ — секции на bc-data-table
           с серверной пагинацией (backend отдаёт total); эффект читает фильтры через
           untracked, чтобы page() не сбрасывал сам себя; очистка через nz-popconfirm;
           issues фильтруется по поколению (кнопка «Ошибки» в строке поколения →
           input generationId, чип в слоте [dataTableFilters]);
           /admin/jobs — список задач с polling (setTimeout-цепочка только пока есть
           активные задачи, JOBS_POLL_INTERVAL_MS) и живыми счётчиками импорта
           (/libraries/import/status). Realtime в backend нет — только polling.
           /admin/users — управление пользователями: таблица (колонка «Источник» —
           теги local по hasPassword и по тегу на каждую OIDC-привязку, имя
           провайдера — hostname issuer'а), создание (дровер), смена роли
           (inline nz-select), установка пароля (дровер, завершает все сессии
           пользователя; для OIDC-only — подсказка, что пароль даёт вход без
           провайдера), дровер OIDC-привязок (перенос привязки к другому
           пользователю — POST /api/v1/users/oidc/relink, сценарий «провайдер
           заменён, вход создал дубликат»; отвязка — POST /api/v1/users/oidc/unlink,
           последний способ входа backend отклоняет 409), удаление через
           nz-popconfirm; свои роль/удаление заблокированы в UI (backend тоже
           защищает: self-delete 400, последний admin 409); серверный текст
           ошибки показывается как есть
           Роут /admin защищён adminGuard, пункт меню виден по authStore.isAdmin()
  reader/  reader.routes.ts + pages/reader/      — читалка (/read/:fileId?format=&publication=):
           движок — вендоренный foliate-js (vendor/foliate-js, коммит и правила
           обновления — в VENDORED.md; pdf.js заменён заглушкой, типы — наш
           view.d.ts; в npm пакет foliate-js публикует третья сторона — не
           использовать). reader-engine.ts — тонкая обёртка над <foliate-view>
           (динамический import: движок в lazy chunks view/paginator/epub/fb2/…,
           в тестах страница мокает engine через overrideComponent); страница:
           загрузка файла blob'ом через HttpClient с OPFS-кэшем (BookFileStore)
           до сети, TOC-дровер (рекурсивный ng-template), дровер настроек
           (тема light/sepia/dark/custom — у custom свои цвета фона/текста
           (bc-color-input) и фон-картинка по URL или файлом
           (dataURL в настройках, лимит READER_CUSTOM_IMAGE_MAX_CHARS,
           санитайзер imageOf вычищает CSS-опасные символы) с режимами
           imageMode tile/cover. Картинка рисуется НЕ в документе книги,
           а на контейнере читалки (chromeVars, лонгхенды background-* —
           шорткат под ngStyle сносил бы соседние свойства): внутри
           iframe-ленты текстура скроллится вместе со страницами
           («ползёт» при листании), а cover растягивался бы на всю ленту;
           на контейнере она неподвижна, а документ книги в этом случае
           прозрачный (book-styles); режим
           страницы/прокрутка; страниц в развороте 1/2 (max-column-count
           пагинатора); шрифт (nz-select: встроенные системные стеки READER_FONTS,
           системный по имени 'system' и загруженные пользователем файлы
           'custom:<id>' — множественная загрузка .woff2/.woff/.ttf/.otf до 5 МБ/файл
           в customFonts SignalDB per-device, переименование семейства; @font-face
           выбранного шрифта инжектируется в iframe книги, а всех загруженных —
           в <style> родителя для живого превью и подписей пунктов); базовая
           жирность fontWeight 300–700 (b/strong остаются акцентными: до 900);
           курсив italic: auto (как в книге) / off (без курсива) / on (курсив везде);
           размер шрифта, интерлиньяж; поля (margin) и ширина текста (max-inline-size);
           вид шапки и прогресса; окраска панелей chrome app/book/
           transparent (+ chromeColor/chromeAccent — переопределения
           текста и акцента панелей, пусто = авто из палитры книги;
           страница выставляет CSS-переменные --reader-chrome-* через
           ngStyle, scss панелей держит фолбэки на токены приложения,
           слайдер в футере перекрашен от --reader-chrome-accent через
           локальный --ant-primary-* — иначе на сепии акцент приложения
           нечитаем; дроверы живут в body и остаются в app-теме);
           чекбоксы листания clickTurn/wheelTurn/
           swipeTurn с подписями, зависящими от режима (в постраничном —
           «страницы», в прокрутке — «главы»/«прокрутка»); свайп —
           pointerdown/up на документе секции: горизонталь ≥60px с
           доминантой 1.5 над вертикалью и ≤600 мс, ссылки пропускаются,
           pointercancel (нативный drag картинок) сбрасывает жест; выделение
           текста отменяет свайп, КРОМЕ быстрого флика (≤300 мс — на
           десктопе любой drag по тексту выделяет, без послабления мышиный
           свайп мёртв; случайное выделение снимается); клик после drag
           мышью гасится (suppressClick); тач в постраничном режиме
           обработчику не принадлежит — там drag+snap встроены в
           пагинатор). Хром читалки:
           шапка full/compact/hidden
           (hidden — hot-зона сверху + overlay-шапка, прячется по
           mouseleave/кнопке; % прогресса при не-full футере переезжает в
           шапку), прогресс full (seek-слайдер + кнопки)/bar (тонкая
           полоса)/off. Ввод внутри книги: обработчики вешаются на документ
           КАЖДОЙ секции через onLoad движка (события через границу iframe
           не всплывают!): клик по краям 25% листает (goLeft/goRight с
           учётом RTL; ссылки и выделение текста пропускаются; координата
           клика переводится во вьюпорт РОДИТЕЛЯ через frameElement —
           в постраничном режиме iframe шириной со всю книгу-ленту и
           clientX/innerWidth внутри документа даёт позицию в ленте,
           а не на видимой странице). Поля страницы — ВНЕ iframe (grid-
           полосы пагинатора), их клики до документа книги не доходят:
           отдельный обработчик на stage в родителе (onStageClick) закрывает
           зоны вплоть до краёв экрана; двойного срабатывания нет — клики
           внутри iframe до stage не всплывают. Колесо в
           постраничном режиме листает (порог + cooldown), в режиме
           прокрутки крутит контейнер движка через engine.scrollBy
           (deltaMode строк Firefox нормализуется). Режим прокрутки опирается
           на ПАТЧ вендоренного paginator.js (см. VENDORED.md,
           `PATCH(book-catalog)`): scrollBy без клампа к #scrollBounds
           (апстримный кламп ±экран ломал колесо), atStart/atEnd в detail
           relocate и fraction/seek от прокручиваемого диапазона (апстрим
           делил на высоту контента — процент в конце главы не достигал
           конца и скакал на стыках). Пагинатор держит одну секцию,
           нативный скролл в её конце упирается; АВТОперехода на краю НЕТ
           намеренно (он «выдёргивал» до прочтения последнего абзаца) —
           onRendererRelocate только ЗАПОМИНАЕТ края, а переход осознанный:
           ещё один тик колеса на краю (с cooldown от инерции) или
           вертикальный свайп «за край» (на краю нативный скролл жест не
           потребляет — pointer-события доходят до нас; в середине браузер
           забирает жест скроллом через pointercancel), плюс клик-зоны и
           клавиатура; глава в один экран приходит с atStart+atEnd сразу
           и листается теми же жестами),
           клавиатура (←/→/PgUp/PgDn/
           пробел, не срабатывает при открытом дровере), позиция — CFI с
           debounce 500 мс. Каждый шаг открытия (OPFS, позиция, движок) обёрнут
           withTimeout со сторожем: молчаливый вечный спиннер невозможен —
           таймаут даёт error-состояние с retry и console.error с именем шага
           (типичный сценарий зависания — upgrade IndexedDB, заблокированный
           второй вкладкой со старой версией приложения; OPFS/позиция при
           таймауте деградируют молча, книга открывается без них). book-styles.ts — палитры тем и CSS, инжектируемый
           движком в документ книги (это НЕ стили компонентов, hex допустим;
           paginator форсирует свои layout-свойства через !important — их не
           трогаем). reader-prefs.ts — настройки per-device в SignalDB
           (коллекция readerPrefs, документ на userId, гость — 'guest';
            в документе deviceId/deviceName; дефолт flow зависит от
            formFactor — на телефоне лента);
           reader-position.ts — позиции CFI+fraction в SignalDB (readerPositions,
           id `<userId>:<fileId>`, deviceId последнего изменения) — модель
            dirty. Серверная синхронизация позиции (M2 → M3): локальная запись
            мгновенна (debounce 500 мс), постановка в outbox SyncGateway — с
            debounce SERVER_PUSH_DEBOUNCE_MS (5 с) и flush при уходе со
            страницы (запрос переживает компонент); push/pull, retry и
            разрешение конфликтов выполняет SyncGateway. При открытии
            книги локальная и серверная позиции сходятся по LWW
            (savedPosition: победившая серверная фиксируется локально с
            ИСХОДНЫМ updatedAt — перезапись свежей меткой сломала бы LWW);
            конфликт при push/pull НЕ двигает открытую книгу — только
            сходится локальная запись; гость — без сервера. save()
            reader-position принимает явный updatedAt, options.dirty и
            возвращает записанную позицию (метка LWW для push).
           Сноски — вендоренный footnotes.js: клик по ссылке-сноске
           (EPUB-семантика или эвристика superscript) перехватывается
           движком, фрагмент рендерится ОТДЕЛЬНЫМ попап-вью в нижнем листе;
           режим footnoteMode popup/navigate — в navigate перехват выключен
           (navigateFootnotes-колбэк движка), сноска — обычный переход
           (назад — историей). Оверлей постоянно в DOM (скрыт классом),
           а попап-вью вставляется в host в before-render — ДО goTo
           движка: detached iframe не грузится, а пересоздание/перенос
           перезагружает его и роняет пагинатор попапа (contentDocument
           === null); лист красится палитрой книги + фон-картинкой
           (footnoteVars, документ попапа прозрачен при картинке), шапка
           листа — на chrome-переменных (ведёт себя как шапка читалки),
           overflow: hidden на листе — иначе шапка перекрывает скругление;
           ссылки внутри сноски — переход в основном виде с закрытием,
           кнопка «К сноске» — goTo к её месту (скрыта для aside).
           История переходов — view.history движка (goTo пушит,
           листание страниц — нет): стрелки ←/→ в шапке всегда на месте,
           disabled по onHistoryChange; крестик в шапке закрывает читалку
           (на страницу публикации). Аннотации (M2 → задел M3): закладки/
           выделения/заметки — через ReaderAnnotationsStore (коллекция
           readerAnnotations, IndexedDB; гостю UI скрыт — annotationsEnabled
           = reading.enabled). Создание/правка/удаление мгновенно пишутся
           локально (удаление синхронизированной — tombstone dirty/deleted,
           неотправленной — удаление из кэша и outbox) и уезжают через
           SyncGateway; сервер принимает клиентский UUID аннотации, поэтому
           локальный id стабилен и не заменяется серверным. Входящие
           pull-изменения обновляют подсветку/дровер через onDidApply. Выделение
           текста в книге (selectionchange с debounce; попап позиционируется
           в координатах stage-wrap через frameElement — приём клик-зон;
           mousedown на попапе гасится, чтобы не схлопнуть выделение) →
           палитра HIGHLIGHT_COLORS + свой цвет (input type=color, последний
           в prefs.customHighlightColor) или заметка (nz-modal с textarea).
           Попап либо плавающий — позиция после рендера считается по
           измеренным размерам через computePopupLayout (учёт overlay-шапки
           header=hidden, кламп к вьюпорту), либо нижним листом как сноска
           (настройка annotationPopup: floating|bottom). Флажок в шапке —
           закладка на текущем CFI с excerpt = truncateExcerpt(подпись главы)
           (повторное нажатие снимает по точному совпадению CFI). Клик по
           выделению (show-annotation → onAnnotationHit) — попап с excerpt
           (курсив + кавычки <q class="reader__quote">), сменой цвета,
           добавлением/правкой текста (непустой body у highlight переводит
           его в note на backend и локально) и удалением; закрытие кликом
           по тексту с guard по peekOpenedAt. Дровер аннотаций — отдельный
           презентационный bc-reader-annotations-drawer (annotations-drawer/,
           свой SCSS — иначе reader.scss упирался в бюджет 8 кБ; типы и
           HIGHLIGHT_COLORS — в annotation-types.ts): группировка по разделам/
           главам (ReaderEngine.sectionIndexOf/sectionMetas: номер раздела,
           точный % позиции по CFI через cfiSectionFraction — срезает шаг
           /6/N перед CFI.toRange, иначе #document даёт 100%; заголовок TOC)
           либо сортировка по дате; клик → engine.goTo(cfi). Отрисовка —
           ReaderEngine: реестр
           аннотаций + addAnnotation (Overlayer.highlight по draw-annotation;
           закладки не рисуются), перерисовка на create-overlay (пагинатор
           держит одну секцию); cfiForRange мапит выделение в CFI через
           getContents()/getCFI движка.
           readable-formats.ts — форматы,
           открываемые в браузере (fb2, epub, txt, md); используется и
           страницей публикации (кнопка «Читать»). TXT/Markdown
           (SERVER_CONVERTED_FORMATS) открываются через серверную
           конвертацию (downloadUrl с convert=fb2): движок, OPFS-ключ
           (<fileId>.fb2) и CFI-позиции работают с форматом результата
           (book.fb2), а не с исходным файлом
  reading/ reading.routes.ts + reading-prefs.ts + pages/reading/
           — «Моё чтение» (/reading): полки по статусам (Читаю/Хочу
           прочитать/Прочитано — /reading/statuses, с последней позицией
           progress в каждом элементе) и история сессий (/reading/history)
           вкладками nz-tabs; заголовка страницы нет намеренно (место
           дороже, вкладки самодостаточны); состояние (вкладка, страница) —
           в query-параметрах (?tab=&page=, parseReadingQuery чистой
           функцией); режим листания — пейджер (nz-pagination по total) или
           бесконечная лента (keyset-курсоры, сентинел + ручная проверка
           позиции после догрузки — паттерн каталога), предпочтение —
           ReadingPrefs (localStorage), переключается ТОЛЬКО в профиле
           (секция «Интерфейс»), кнопки на странице нет;
           строки — обложка, название-ссылка на публикацию, мета (дата
           статуса/сессии), прогресс-бар (nz-progress, у полок — из
           item.progress, у истории — endFraction сессии); действия
           колонкой: крупная primary-кнопка чтения сверху («Продолжить
           чтение» на полке «Читаю», «Читать» на остальных; открывает файл
           ПОСЛЕДНЕЙ ПОЗИЦИИ, а не главный файл публикации), под ней
           радиогруппа статуса (смена убирает книгу с текущей полки,
           оптимистично после подтверждения сервера, при сбое — откат
           пересозданием списка); элементы без карточки публикации (книга
           исчезла из каталога до reconciler'а) пропускаются; пункт топбара
           виден всем аутентифицированным (включая open mode)
  catalog/ catalog.routes.ts + components/ + pages/catalog/ + pages/publication/ + pages/facets/
           /catalog, /catalog/authors, /catalog/series, /catalog/:id
           components/ — standalone-блоки страницы каталога: catalog-toolbar,
           catalog-filter-control (один контрол по QuickFilterKey, общий для
           тулбара и дровера), catalog-filters-drawer, catalog-panel-drawer,
           catalog-results, genre-select. Каждый блок держит свои HTML/SCSS,
           поэтому стили страницы не упираются в anyComponentStyle
           pages/catalog/ — координатор: URL, фасетки, online/offline-выдача,
           курсоры и накопление ленты; catalog-search.ts — чистые параметры
           SearchService и разбор backend-ошибок. Дочерние компоненты
           обмениваются с ним CatalogParamsPatch через input()/output(),
           сами в Router и SearchService не ходят
           catalog-query.ts — модель состояния каталога из query-параметров URL
           (текстовый поиск без явного sort ранжируется по релевантности:
           sort=relevance, order всегда desc), patch'и сброса/снятия чипсов
           catalog-offline.ts — офлайн-поиск по готовым (ready) манифестам
           DownloadManager (название/авторы/жанры/аннотация с нормализацией
           ё/е + фильтры format/language/author/genre, сортировка, пагинация
           страниц и накопление ленты); неприменимые к манифестам фильтры
           (библиотека, доступность, серия, ключевые слова, ISBN, год,
           рейтинг, hideDuplicates, hideRead) при входе в офлайн сбрасываются
           из URL (replaceUrl) и блокируются в контролах; языки, жанры и
           подсказки автора строятся локально из скачанных книг
           facets — общая страница авторов/серий (route data facet), алфавитная
           навигация: буква = match=prefix, строка поиска = match=contains;
           без сети к бэку не обращается: на авторах фильтрует локальный список
           авторов скачанных книг (DownloadManager), на сериях — заглушка;
           заголовка h1 нет намеренно (статичный текст дублировал активный
           пункт навигации и съедал первый экран)
           расширенные фильтры каталога: API принимает OR-списки повторением
           query-параметра, URL каталога повторяет эту схему (genre=sf&genre=fantasy).
           Панель каталога — компактный sticky-тулбар: поиск, сортировка,
           быстрые фильтры, кнопка «Фильтры» (бейдж — число активных),
           кнопка-шестерёнка (дровер настройки панели: вид — компактная
           панель и режим листания чекбоксами; какие фильтры показывать
           на панели). Контролы
           фильтров — общие bc-catalog-filter-control, рендерятся и на панели,
           и в дровере «Все фильтры» (группы: основные/метаданные/параметры,
           изменения применяются сразу, состояние — в URL); настройки панели,
           режим ленты, компактный режим и вид списка — CatalogPrefs
           (localStorage, дефолт панели: язык+доступность; дефолт
           compactPanel — телефон по detectFormFactor, чистая функция —
           сервис не инжектим, prefs создают и вне DI-контекста в тестах).
           Вид списка (listView, переключается ТОЛЬКО в профиле, секция
           «Интерфейс»): сетка карточек или список широких
           (.results__grid--list: minmax(min(460px,100%),1fr) — одна колонка
           на узком экране, две на широком; карточки получают layout="list"). Компактная панель (чекбокс
           в дровере настройки панели, класс toolbar--compact):
           без быстрых фильтров всё в одну строку — поиск 1 1 100px,
           сортировка 0 1 104px (плавающий лейбл сохраняется), кнопка
           «Фильтры» без подписи; блок стилей стоит ПОСЛЕ медиазапросов —
           при равной специфичности выигрывает порядком. На телефоне
           (formFactor mobile) + компактная панель сортировка вместо
           селекта — иконка-кнопка (sortAsButton), выбор — в стандартной
           nz-modal списком кнопок (активная — primary, onSortPick). Жанр — bc-genre-select (modules/catalog/components/genre-select):
           витрина — nz-tree-select (теги выбранных жанров), но она ИНЕРТНА
           (pointer-events: none на контроле): перехват клика висит на обёртке
           в bubble-фазе, т.е. срабатывает ПОСЛЕ собственных обработчиков
           селекта, и на тачах вместе с модалкой открывались нативный дропдаун
           и клавиатура. Клик по обёртке (mousedown+click,
           preventDefault/stopPropagation)
           открывает почти полноэкранную модалку с nz-tree (чекбоксы,
           каскад, поиск) — дропдаун tree-select в дровере позиционировался
           криво (CDK мерял высоту до клампа), на телефоне модалка — единственный
           удобный вариант. Год — контрол с двумя режимами: точный год
           (yearMin === yearMax, один чипс «year») и диапазон от/до.
           Пагинация: пейджер «Назад/Страница N/Вперёд» (total API не
           отдаёт, курсоры — см. ниже) или бесконечная лента (накопление
           items, догрузка по IntersectionObserver-сентинелу, номер страницы
           из URL в ленте игнорируется). Чипсы активных фильтров: на каждое
           значение списочных фильтров (id «ключ:значение») + библиотека,
           формат, доступность, дубликаты, прочитанное; точный год — одним чипсом.
           hideRead («Скрывать прочитанное», filter.hideRead) — чекбокс в группе
           «основные» дровера и быстрый фильтр панели; на панели оба
           чекбокса-переключателя (hideDuplicates/hideRead) рендерятся ОДНОЙ
           колонкой .toolbar__toggles (одна ячейка тулбара, не расползаются
           при переносах): hideRead рисуется внутри @case('hideDuplicates'),
           отдельный @case('hideRead') — только когда hideDuplicates выключен.
           Сервер скрывает книги
           со статусом done или fraction ≥ 0.98 (SQLite pushdown / Bleve
           readUsers; 409 старого индекса показывается тостом с текстом
           бэкенда, как и 400 валидации). Страница публикации (/catalog/:id)
           содержит блок «Моё чтение» (только для аутентифицированных):
           радиогруппа статуса want/reading/done со снятием (оптимистично,
           при сбое откат), прогресс — максимум fraction по форматам
           (GET /reading/progress?publicationId=). Статусы не только ручные:
           сервер ставит автостатус от принятого прогресса (none/want →
           reading, fraction ≥ 0.98 → done, явный done не понижается) —
           полки наполняются чтением сами; главная содержит секцию
           «Продолжить чтение» (/reading/continue, скрыта для гостя и при
           пустом списке, ссылка «Все →» на /reading).
           Все контролы панели и дровера (общий CatalogFilterControl) — с плавающими
           лейблами: поиск — bc-search-input с label (catalog.searchAria),
           сортировка и селекты — bc-select, автор/серия/ключевые слова/ISBN —
           bc-suggest-input с label, год — bc-number-input; подписи фильтров —
           ключи filter.*, сортировки — catalog.sort.aria.
           Библиотека (список из /api/v1/libraries, кэш в CatalogFacetValues),
           формат и язык — мультиселекты (nzMode="multiple", nzMaxTagCount=1,
           пустой выбор = без фильтра); автор/серия/ключевые слова —
           bc-suggest-input (tags + серверные подсказки), ISBN — тот же
           suggest-input без field (свободные теги),
           год — диапазон yearMin/yearMax (пара bc-number-input «от/до»,
           сдвиг границы подтягивает вторую, чтобы не словить 400),
           рейтинг — nz-select «от N и выше» (ratingMin); все — в URL + чипсы
           (у списочных фильтров чипс на каждое значение, id «ключ:значение»).
           Жанр — nz-tree-select с чекбоксами (nzCheckable + nzMultiple +
           nzCheckStrategy="child": в модель попадают только коды жанров,
           чекбокс группы выбирает всех её детей) по справочному дереву
           genreTree из i18n (24 группы/275 жанров FB2-Флибусты, ru/en в одной
           структуре); группы раскрываются и ищутся, значениями не являются.
           GenreDictionary (services/genres, providedIn root) — единая точка
           доступа к дереву: nodesPresent() для фильтра, name() для отображения
           (карточки, страница публикации, чипсы). Дерево обрезается до жанров
           каталога: CatalogFacetValues фоном кэширует /search/filters
           (languages limit=100, genres limit=2000 — бэкенд
           MaxFilterValueLimit=2000). Скоуп подсказок/фасеток — facetLibraryId:
           один выбранный libraryId или глобально. Язык — мультиселект
           с поиском: список кодов с фасетки в порядке популярности
           (backend сортирует по числу книг — алфавитно НЕ пересортировывать),
           человеческие названия через language-names (Intl.DisplayNames +
           компактный фолбэк-карт для редких кодов, локальный словарь языков
           не тащим). Чипсы жанра/языка показывают локализованные названия,
           а не коды
```

Новые блоки (читалка, админка) — новая папка в `modules/` со своим `<name>.routes.ts`,
подключается в `app.routes.ts` через `loadChildren`. Сервисы, нужные только модулю, живут
внутри модуля; в `services/` — только общие.

## Конвенции

- **Префикс селекторов — `bc`** (Book Catalog): `bc-data-table`, `bc-root` и т.д.; задан в angular.json.
- **Компонент = папка**: `name.ts` + `name.html` + `name.scss` + `name.spec.ts` (+ ассеты при необходимости). Без inline template/styles. Суффиксы `.component` не используем.
- **Таблицы — только через `bc-data-table`**, голый nz-table в страницах не используем.
- **Цвета/шрифты/радиусы — только дизайн-токены из styles.scss** (`var(--color-*)`, `var(--font-display)`, `var(--radius-card)`), ни одного hex в стилях компонентов. **Темы приложения** (white/sepia/dark/black-OLED/custom): блоки `[data-theme='...']` с переопределением токенов в `src/themes.scss` (подключён в angular.json после styles.scss), custom — инлайн-переменные на `<html>` из ThemeService (muted/border/code выводятся color-mix'ом из трёх базовых цветов). Нейтральные цвета zorro (фоны/рамки/текст — variable-сборка выносит в переменные ТОЛЬКО палитру `--ant-primary-*` и статусы, остальное статика под светлую тему) переопределены в themes.scss ГЛОБАЛЬНО значениями `var(--color-*)` — без скоупа по теме: в светлой токены ≈ дефолтам, в тёмных темнота приходит через токены. Скоуп `[data-theme-scheme='dark']` НЕ использовать для этого: Blink запускает `transition: all` свежевставленных при SPA-навигации элементов от «до-сменного» значения по статике zorro — скоупленные правила давали вспышку «светлый → тёмный» на каждом переходе (data-theme-scheme сервис всё равно ставит — задел). Три связанные грабли там же: класс типа кнопки (ant-btn-default/…) nz-button ставит ПОСЛЕ первой отрисовки — голая кнопка красится правилом `.ant-btn:not([class*='ant-btn-'])` + у .ant-btn убран background из transition-property; маска nz-spin (`::after` контейнера) у zorro белая — перекрашена в --color-background; :disabled кнопок — в токены, НО только не-text/link (бокс с рамкой на бесфоновых text-кнопках читалки выглядел «странной обводкой» — им отдельное правило: transparent + muted); у .ant-btn из transition-property убраны и background, и border-color (анимированная рамка голая→text-кнопка — та же вспышка). Ещё одна: правила СОСТОЯНИЙ zorro часто специфичнее базовых (`tr.ant-table-row:hover>td`, `.ant-select-item-option-*:not(.ant-select-item-option-disabled)`, `.ant-switch-checked`) — наши переопределения обязаны ЗЕРКАЛИТЬ их селекторы, иначе проигрывают специфичностью (белый hover строки) или побеждают там, где не должны (общий `.ant-switch` перекрашивал и включённый — только `:not(.ant-switch-checked)`). Анти-FOUC: инлайн-скрипт в index.html применяет тему до загрузки Angular, дублирует `ThemeService.apply` — держать синхронно; фон `<html>` всегда инлайн (THEME_BACKGROUNDS у встроенных, background у custom) — закрашивает страницу до прихода CSS и в overscroll, жёсткий «всем чёрный» не годится: вспышка станет чёрной у светлой темы. zorro подключён variable-сборкой (`ng-zorro-antd.variable.min.css`), акцентные цвета компонентов замкнуты на токены через `--ant-*` в styles.scss.
- **Адаптивная вёрстка — только CSS-медиазапросы** (formFactor из device.service для вёрстки не используем). Шкала брейкпоинтов: **768px** — мобильный/планшетный расклад (topbar: навигация второй строкой с горизонтальным скроллом; сетки; тулбар каталога), **576px** — узкий телефон (тонкая подгонка, мелкие карточки). Новые медиазапросы — на этих двух значениях. Глобальные правила в styles.scss: кламп `.ant-drawer-content-wrapper`/`.ant-modal` к вьюпорту (nzWidth задаётся инлайном и без клампа вылезает за экран), горизонтальный скролл `.ant-table-content` + `min-width: 640px` у таблицы на ≤768px (одного скролла мало: table с width:100% предпочитает сжать колонки, и строки вырастают в «колодец» на несколько экранов; у пустой таблицы min-width сброшен через `:has(.ant-table-placeholder)` — класс `.ant-table-empty` zorro 22 НЕ ставит — иначе пустая таблица даёт скролл за шапкой), на ≤576px у nz-pagination скрыты номера страниц (остаются стрелки). Пустое состояние таблиц рисует САМ bc-data-table блоком под таблицей (`.data-table__empty` с нижней рамкой), а штатный плейсхолдер zorro скрыт стилем: его colspan вычисляется по content-query NzTheadComponent, но thead рендерится через ngTemplateOutlet (tr во вложенном embedded-view, query его не видит) → colspan не выставляется и «пусто» жмётся в первую колонку; CSS-растяжение не лечит — block-tbody внутри display:table оборачивается анонимной ячейкой шириной в первую колонку. Медиаправило `.shell` пишется с `:not(.shell--reader)`: оно позже `.shell--reader` в файле при той же специфичности и перебивало бы full-bleed читалки. Радиогруппы-«прессы» (nz-radio-button) — только через `bc-radio-group`: при переносе на несколько строк компонент сам разъединяет кнопки в чипы по факту переноса, без `::ng-deep` и медиазапросов в страницах.
- **Импорты**: через границы (`api`, `services`, `ui`, `modules`) — alias `@app/*`; внутри своего модуля — относительные.
- Standalone-компоненты (standalone по умолчанию, без `standalone: true` в декораторе), **всегда `changeDetection: ChangeDetectionStrategy.OnPush`**, `inject()`, signals (`input()`/`output()`/`computed()`), новый control flow (`@if/@for`). Из-за OnPush мутации только через signals — plain-поля допустимы лишь под шаблонными событиями (ngModel и т.п.).
- Все состояния страницы каталога — в query-параметрах URL (постоянные ссылки), парсинг в `catalog-query.ts` чистыми функциями.
- **API — только через сгенерированные сервисы** (`api/generated/services/*`). `OpenAPI.BASE = ''` выставлен в `app.config.ts` — запросы same-origin (dev-proxy → Go, cookie-сессии работают); в тестах без `app.config` его нужно выставлять вручную. Обложки/скачивание — прямые URL из `services/format.ts`.
- **UI-kit — NG-ZORRO**, велосипеды не изобретаем. Используемые иконки регистрируются в `APP_ICONS` в `app.config.ts` (иначе NzIconService тянет svg по HTTP). В v22 вместо `nz-input-group` — `nz-input-wrapper` + `nzInputPrefix`.
- **i18n — Transloco 9** (для Angular ≥20; стоит 9.0.0-alpha, stable 8.x несовместим по peer deps). Все строки — ключи в `public/i18n/ru.json` и `en.json` (оба файла всегда синхронно), в шаблонах `| transloco`, локаль zorro переключается в `LanguageService.setLanguage`.

## Тесты (vitest, `npx ng test --watch=false`)

- Сгенерированный клиент отправляет HTTP после резолва промисов → перед `http.expectOne()` нужен `await tick()` (`setTimeout 0`); тело запроса — JSON-строка (`JSON.parse(request.body)`).
- Компоненты с `| transloco` → `TranslocoTestingModule.forRoot({ langs, preloadLangs: true, translocoConfig })` в imports теста.
- Компоненты с nz-icon → `provideNzIcons([...нужные иконки])`, иначе уйдут HTTP-запросы за svg и `http.verify()` упадёт.
- zorro-локаль в тестах: `provideNzI18n(ru_RU)`.
- `localStorage`/`navigator` в тестовом окружении могут отсутствовать — обращаться через защищённые обёртки (см. `language.service.ts`).

## Кодировка файлов

Все файлы — **UTF-8 без BOM**. Правила работы с кодировкой на Windows (запрет правок через PowerShell, признаки mojibake, способ починки) — в корневом [AGENTS.md](../AGENTS.md#кодировка-файлов-windows). Кратко: файлы правим только edit/write-инструментами агента, после массовых правок проверяем `JSON.parse` и grep по `РЎ|С‚|в†|�`.

## Команды

```bash
npm start                 # dev-server :4200, proxy /api → 127.0.0.1:8080 (нужен запущенный Go backend)
npm run build             # api:generate + production build + sync в ../internal/webui/dist (go:embed)
                          # + генерация version.json (идентификатор сборки для VersionCheckService)
npm run api:generate      # перегенерация клиента из ../docs/swagger.json
npx ng test --watch=false # тесты одним прогоном
```

## Особенности

- **nz-table с серверными данными требует `[nzFrontPagination]="false"`** (иначе молча режет
  `nzData` до `nzPageSize=10`) — поэтому таблицы рендерятся только через `bc-data-table`,
  где это зашито; голый nz-table в страницах не заводим.
- nz-table перекладывает `nzData` в свой RxJS-конвейер → в тестах после изменения items
  нужен второй цикл CD (`detectChanges` + `await tick()` + `detectChanges`).
- Фильтры таблиц — через `bc-filter-drawer` (кнопка со счётчиком + чипы + drawer
  «черновик/Применить/Сбросить»); состояние фильтров страница хранит в query-параметрах URL
  (см. `pages/jobs`: `parseJobsFilters` чистой функцией, применение через router.navigate).
- Общие строки (refresh/retry/cancel/loadError/пагинация/плотность) — в неймспейсе
  `common.*` i18n-файлов, секционные ключи заводим только для специфичного текста.
- `npm run build` перезаписывает `internal/webui/dist` — после него Go-бинарник нужно пересобрать, а запущенный dev-инстанс (`go run`) отдаёт СТАРЫЙ встроенный UI до перезапуска. Осторожно: `go run` плодит процессы — перед проверкой в браузере убеждаться, что порт 8080 не держит старый инстанс.
- Бюджеты бандла в `angular.json` подняты под zorro css (~1.5MB warning / 3MB error initial).
- Пагинация: API отдаёт только `hasMore` без total — `total` для nz-pagination имитируется в `pages/catalog` (см. комментарий в коде).
- Каталог всегда ходит через `/api/v1/search/publications` (backend сам отдаёт browse-запросы в SQLite). `/api/v1/libraries/publications` — админский endpoint, из UI каталога не использовать.
- Обложки: рендерятся только через `bc-cover` — голый `<img src>` не используем, т.к. браузер не отменяет такие запросы при уходе со страницы. `bc-cover` грузит blob через HttpClient (отписка отменяет запрос), по умолчанию ждёт видимости (IntersectionObserver, замена `loading="lazy"`; `eager` — грузить сразу). `/api/v1/publications/cover` отвечает **204 без тела**, если обложки нет — пустой blob трактуется как «нет обложки», показывается проецируемый плейсхолдер. В тестах jsdom не имеет IntersectionObserver и URL.createObjectURL — стабы см. в `cover.spec.ts`.

## Грабли (накопано на практике, проверять при правках UI)

- **Инкапсуляция спроецированного контента.** Стили компонента не достают до ng-content-проекций (чужой ngcontent-атрибут на конечном селекторе): `data-table` держит слот действий в собственной обёртке `data-table__actions-slot`, `bc-select`/`bc-input` растягивают контрол через `display: flex; flex-direction: column` на СВОЕМ div (ни одного стиля на спроецированном элементе).
- **CDK-оверлеи живут в `<body>`.** Дропдауны/модалки/ng-deep: без `::ng-deep` селектор требует ngcontent-атрибут на элементе оверлея и молча не матчится (класс дерева жанров, тултипы). Специфичность `[_nghost] .class` (0-2-0) проигрывает zorro (0-3-0) — или длиннее селектор, или `!important`.
- **Стекинг плавающего лейбла.** Лейбл `bc-select`/`bc-input` должен перекрывать рамку контрола: `isolation: isolate` на обёртке + `z-index` лейбла, иначе витрина (nz-input-wrapper) перекрывает его вне зависимости от здравого смысла. Белая подложка лейбла на белом поле визуально «тонет» (читается как «под инпутом») — подложка только `--color-field`.
- **nz-input-wrapper с префиксом** (иконка): лейбл сдвигаем из потребителя через `:host ::ng-deep` с ancestor-классом (равная специфичность решается порядком в бандле — не полагаться).
- **Эмиттеры zorro чувствительны к регистру:** у дерева `nzCheckboxChange`, а не `nzCheckBoxChange` . Внутри оверлеев (модалки) не искать контролы через viewChild — брать данные из событий (`nzCheckedKeysChange` отдаёт весь список ключей с каскадом).
- **Позиция дропдауна CDK** считается до применения `nzDropdownStyle` (меряет неограниченную высоту, ставит «наверх», верх обрезается вьюпортом). Для больших списков — не дропдаун, а модалка (bc-genre-select).
- **flex на контроле внутри обёртки с плавающим лейблом** (`bc-select`/`bc-genre-select` — column-флекс): `flex-basis` голого nz-select задаёт ВЫСОТУ поля, а не ширину. Раскладочные flex-свойства вешать только на обёртку (прямого ребёнка флекс-контейнера, селектор `>`), внутреннему контролу — максимум width/min-width.
- **`cdk-global-scrollblock`** (BlockScrollStrategy дроверов/модалок) рисует нерабочий скроллбар-заглушку — прячем `overflow-y: hidden !important` в styles.scss.
- **Hover-рамки zorro** идут через палитру `--ant-primary-5/7`, трек и ручка nz-slider — через `--ant-primary-3/4`, фокус-кольца (ручка слайдера, радиокнопки) и прочие акценты — через `--ant-primary-color(-active)-deprecated-*` (t/l/f/d-варианты; дефолт голубой) — мост в styles.scss обязан переопределять всю эту семью, не только `--ant-primary-color-hover`.
- **Плавающий лейбл, детект заполнения:** nz-select — `:has(.ant-select-selection-item)`; input — `:placeholder-shown`, поэтому у инпута внутри `bc-input` обязателен `placeholder` (хотя бы `" "`). Плейсхолдер у оборачиваемого контрола не задаём — дубль с лейблом.
- **nz-badge со счётчиком:** центр бейджа ставим на угол (`[nzOffset]="[0, 0]"`), отступ резервируем на ХОСТЕ nz-badge (`margin-right`), не на кнопке внутри — иначе бейдж якорится к углу пустого места.
- **`viewChild('#ref')` на компоненте zorro** возвращает экземпляр компонента (в Ivy `#ref` на компоненте — это директива, а не DOM-узел): для `ResizeObserver`/замеров DOM нужен `viewChild('ref', { read: ElementRef })` (см. `bc-radio-group`). В зоналес-тестах zorro-контролы обновляют хост-биндинги следующим тиком планировщика (~rAF в jsdom) — `settle` с `setTimeout` + `TestBed.tick()`, а поля хоста-сигналы (мутация plain-полей хоста зоналес-планировщик не будит).

