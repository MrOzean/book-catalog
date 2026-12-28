# AGENTS.md — Сервисы личного чтения

ShelvesStore, SmartListsStore, ReadingStateService и общие local-first сторы читалки. Серверные контракты — [docs/agents/shelves.md](../../../../../docs/agents/shelves.md), [docs/agents/reading.md](../../../../../docs/agents/reading.md), [docs/agents/annotations.md](../../../../../docs/agents/annotations.md).

## Устройство

```text
  reading/                   — shelves.service.ts: local-first ShelvesStore и SmartListsStore
                               (коллекции shelves/shelfItems/smartLists/smartListCache,
                               LOCAL_DB_VERSION 8): полки и правила мгновенно пишутся
                               в SignalDB + outbox (shelf/shelfItem/smartList).
                               ShelfItemDoc — цель строго XOR: publicationId? (выпуск) ИЛИ
                               seriesId? (комиксная серия), плюс необязательные локальные
                               подсказки seriesName/seriesCoverFileId для офлайна (в push
                               data не входят; itemSyncData формирует data только с
                               присутствующим целевым ключом и используется и в addToShelf,
                               и в addSeriesToShelf, и в reorderShelf — перестановка не
                               теряет тип цели). ID серии на полке — seriesShelfItemId
                               (`${shelfId}:series:${seriesId}` в том же UUIDv5 namespace,
                               ID выпусков shelfItemId не менялись). Методы
                               addSeriesToShelf(shelfId, seriesId, meta?) (идемпотентно),
                               seriesMembership, setSeriesMembership (опционально meta
                               для подсказок), hydrateSeries(ids) (POST /comics/series/batch
                               чанками по 200 онлайн + service-level Map снимок
                               seriesSnapshotCache для офлайна/сбоя чанков). Пуш
                               shelfItem seriesId поддерживается SyncGateway (applyServerEntity
                               делает $unset полю другого типа цели).
                               Гидратация карточек выпусков полок батчем (онлайн), а офлайн/
                               при сбое — из ReadingCacheService с финальным
                               фолбэком на готовые манифесты DownloadManager
                               (через общий downloadToPublication — так на полках
                               офлайн видны скачанные комиксы и книги вне снимков
                               статусов), выдача умного списка с сервера
                               (page/pageSize или cursor) + кэш последней
                               выдачи для офлайна (догрузка курсором кэш первой
                               порции не затирает);
                               smart-list-rule.ts — SmartListRule (поля книжного
                               фильтра + `kind?: 'books' | 'comics'` и `comic?:
                               SmartListComicFilter` с ключами ComicIssueFilter),
                               normalizeSmartListRule (трим/дедуп/удаление пустых
                               comic-списков, omit пустого `comic`), хелперы
                               isComicSmartListRule, маппинг фильтров каталога ↔
                               правило (ruleFromPublicationFilters сохраняет
                               `kind`/`comic`/`sort`/`order` из `base` при правке
                               формы), ruleToCatalogParams и ruleToComicsParams
                               (query-параметры /comics/issues для правила), сводка
                               ruleSummaryParts (включая medium/publisher/writer/
                               specialOnly из `comic`).
                               reading.service (ReadingStateService): фасад личных данных
                               чтения (M2) поверх сгенерированного ReadingService — серверный
                               прогресс, статусы, «Продолжить чтение», полки, история,
                               аннотации (закладки/выделения/заметки файла).
                               Единая семантика: гость — всё выключено (enabled=false,
                               только локальные позиции reader-position), open mode —
                               работает (backend пишет под Nil UUID); сбои сети/404 не
                               пробрасываются (null/пусто), конфликты позиций решает
                               серверный LWW. Хелперы локатора: toLocator/cfiFromLocator
                               ({type:'cfi',cfi}; неизвестный type → null),
                               fractionLocator/fractionFromLocator ({type:'fraction',fraction}
                               для моста KOSync с KOReader, кламп [0,1]) и pickFresher
                               (LWW-выбор по updatedAt, при равенстве — серверная).
                               Списки (continue/shelf/history) отдают Observable как есть; `shelf` принимает опциональный `q` (поиск внутри полки на сервере);
                               page/pageSize-режим API (с total), cursor-режим — keyset
                               для полок/истории. Локальные позиции, аннотации, полки,
                               элементы полок и умные списки синхронизируются через
                               SyncGateway/outbox (HLC, tombstones, baseVersion).
                               Здесь же series-status.service.ts — SeriesStatusStore:
                               явные статусы чтения серий want/reading/done в коллекции
                               seriesStatuses (локальный id `${userId}:${seriesId}`,
                               sync entityId = UUID серии seriesId). Реактивный
                               bySeriesId (ReadonlyMap) обновляется оптимистично сразу
                               в setStatus, перечитывается на смену пользователя/enabled
                               и по onDidApply('seriesStatus') с коалесцированием
                               таймера 60 мс (reloadSeq защищает от гонок). Снятие
                               статуса — status='none' → локальное удаление + outbox
                               delete (без data); постановка — outbox upsert с data
                               { status } (никогда не 'none' и без seriesName).
                               Онлайн после enqueue вызывает sync.syncNow(). statusOf,
                               listByStatus(status) (сортировка updatedAt desc), enabled
                               = ReadingStateService.enabled.
                               Здесь же reader-locator (opaque ReaderLocator любого
                               типа) и local-first stores reader-position/
                               reader-annotations: они общие для sync и читалки,
                               поэтому не живут в modules/reader
```
