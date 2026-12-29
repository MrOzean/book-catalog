# AGENTS.md — Модуль home

Главная-дашборд.

```text
  home/    home.routes.ts + pages/home/          — главная-дашборд: «Продолжить чтение»
           (для авторизованных с включённым reading.enabled, офлайн-снимок в
           ReadingCacheService с ключом 'continue'), свежие поступления каталога
           (search API, sort=createdAt:desc) + компактные карточки библиотек
           (libraryLink: книжные ведут в `/catalog?libraryId=…`, комиксные
           (`kind === 'comics'`) — в `/comics?libraryId=…` каталог серий).
           «Продолжить чтение» живо обновляется от SyncGateway.onDidApply
           (`progress`/`status`, дебаунс CONTINUE_LIVE_DEBOUNCE_MS 2.5 с) через
           loadContinue(quiet = true) — без скелетона continueLoading и без
           перехода в кэш при временной ошибке запроса; отписка и таймер через
           DestroyRef.
```
