# AGENTS.md — Модуль admin

Админка: библиотеки, задачи, пользователи, жанры. Серверные контракты — [docs/agents/genres.md](../../../../../docs/agents/genres.md), [docs/agents/import.md](../../../../../docs/agents/import.md), [docs/agents/auth.md](../../../../../docs/agents/auth.md).

```text
  admin/   admin.routes.ts + pages/admin-layout/ (локальная навигация, провайдер JobLauncher)
           + pages/libraries/ + pages/library/ + pages/jobs/ + pages/users/ + pages/genres/
           + components/ (genre-catalog, raw-genres, genre-aliases, genre-picker,
           generations, issues)
           job-launcher.ts — общий запуск фоновых задач (защита от повторного клика,
           success/409/error-сообщения); провайдер в AdminLayout, состояние общее
           для всех страниц админки
           /admin/libraries — CRUD источников (library-form.ts — чистые хелперы формы,
           правила полей повторяют валидацию backend), форма создания/редактирования —
           дровер на контролах с плавающими лейблами (bc-input/bc-select); подпись и
           подсказка rootPath зависят от kind/sourceType (rootPathLabelKey/rootPathHintKey),
           для comics sourceType принудительно folder и его селект disabled;
           чипы фильтров raw-genres/genre-aliases выводятся в слоте [dataTableFilters]
           под шапкой таблицы, а не внутри bc-filter-drawer,
           запуск импорта/reindex одного источника и полного reindex всех источников
           (POST /search/reindex с пустым request, 409 → warning);
           /admin/libraries/:id — детали библиотеки: статистика (nz-statistic + skeleton
           на время загрузки), действия (импорт/reindex/доступность/извлечение
           аннотаций/вычисление хешей/очистка), удаление
           с подтверждением точным именем; components/generations/ и components/issues/ — секции на bc-data-table
           с серверной пагинацией (backend отдаёт total); эффект читает фильтры через
           untracked, чтобы page() не сбрасывал сам себя; очистка через bc-confirm;
           issues фильтруется по поколению (кнопка «Ошибки» в строке поколения →
           input generationId, чип в слоте [dataTableFilters]), по коду проблемы
           (сводные кликабельные чипы codeCounts из byCode ответа — бэкенд считает
           byCode без учёта фильтра code, поэтому чипы не пропадают при фильтрации;
           повторный клик снимает фильтр) и по активному поколению (activeOnly
           default true → active=true; при выбранном generationId отключается).
           GET /api/v1/libraries/issues — только для админа; коды показываются
           локализованными метками admin.issues.codeLabels.* с цветом тега по
           серьёзности (issueCodeColor: red — ошибки чтения/архива/парсинга,
           orange — дубли и конфликты, gold — пропущенный номер/неразобранное имя)
           и подсказкой admin.issues.codeHints.*; очистка передаёт выбранный codes
           и заблокирована при activeOnly без конкретного generationId (чтобы не
           снести ошибки всех поколений, видя только активное);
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
           /admin/genres — управление справочником жанров плоскими пунктами админ-меню
           (без вложенных вкладок): `genres` — «Справочник жанров» (группы/жанры с
           order/origin, CRUD кастомных групп и жанров, локализованные названия,
           общий genre-picker, ремап всех жанров), `genres/raw` — «Сырые значения»
           (серверные фильтры search/libraryId, выбор пачкой до 100, назначение на
           жанр), `genres/aliases` — «Алиасы» (фильтры search/genreId/origin/enabled,
           создание/правка, switch enabled, удаление пользовательских/отключение
           встроенных). Общее состояние — GenresAdminStore в providers каркаса
           AdminGenresPage (`GET /api/v1/genres/manage`); после правок справочника
           вызывается GenreDictionary.refresh(), чтобы каталог видел новые названия
           без перезагрузки.
           В /admin/jobs добавлен вид `genres.remap`.
           Роут /admin защищён adminGuard, пункт меню виден по authStore.isAdmin()
```
