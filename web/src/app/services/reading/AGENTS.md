# AGENTS.md — Сервисы личного чтения

ShelvesStore, SmartListsStore, ReadingStateService и общие local-first сторы читалки. Серверные контракты — [docs/agents/shelves.md](../../../../../docs/agents/shelves.md), [docs/agents/reading.md](../../../../../docs/agents/reading.md), [docs/agents/annotations.md](../../../../../docs/agents/annotations.md).

## Устройство

```text
  reading/                   — shelves.service.ts: local-first ShelvesStore и SmartListsStore
                               (коллекции shelves/shelfItems/smartLists/smartListCache,
                               LOCAL_DB_VERSION 7): полки и правила мгновенно пишутся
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
                               ({type:'cfi',cfi}; неизвестный type → null),
                               fractionLocator/fractionFromLocator ({type:'fraction',fraction}
                               для моста KOSync с KOReader, кламп [0,1]) и pickFresher
                               (LWW-выбор по updatedAt, при равенстве — серверная).
                               Списки (continue/shelf/history) отдают Observable как есть; `shelf` принимает опциональный `q` (поиск внутри полки на сервере);
                               page/pageSize-режим API (с total), cursor-режим — keyset
                               для полок/истории. Локальные позиции, аннотации, полки,
                               элементы полок и умные списки синхронизируются через
                               SyncGateway/outbox (HLC, tombstones, baseVersion).
                               Здесь же reader-locator (opaque ReaderLocator любого
                               типа) и local-first stores reader-position/
                               reader-annotations: они общие для sync и читалки,
                               поэтому не живут в modules/reader
```
