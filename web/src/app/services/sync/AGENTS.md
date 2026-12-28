# AGENTS.md — Клиентская синхронизация (SyncGateway)

Единый клиентский цикл push → pull, outbox, конфликты, SSE. Серверная часть (журнал, API, HLC, идемпотентность) — в [docs/agents/sync.md](../../../../../docs/agents/sync.md).

## Устройство

```text
  sync/                      — sync-gateway.service (M3): единый клиентский цикл
                               синхронизации личных данных push → pull поверх
                               серверного журнала (/api/v1/sync/*). Локальные сервисы
                               (позиции, аннотации, явные статусы серий seriesStatus,
                               полки/элементы/умные списки,
                               настройки; статусы выпусков из UI идут через API или
                               onDidApply('status')) мгновенно пишут
                               в свои коллекции и ставят операцию в outbox (syncOutbox,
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
                               Смена пользователя/logout увеличивает epoch сессии:
                               in-flight ответы старого цикла игнорируются и не пишут
                               в коллекции; перед logout app.ts делает best-effort
                               flushBeforeLogout (2 с), outbox при этом не чистится и
                               досылается после повторного входа.
                               Конфликты: сервер выигрывает и сущность применяется
                               локально; если ответ пришёл для уже устаревшей outbox-
                               операции, а в очереди лежит более свежая правка,
                               свежая не затирается — для аннотации ей подтягивается
                               `baseVersion` из ответа (rebase) и она уходит следующим
                               push. Серверный tombstone аннотации, полки, элемента
                               полки или умного списка применяется безусловно (без
                               сравнения deletedAt с локальными часами) и убирает
                               локальную копию и pending-операцию; удаление полки
                               локально каскадно сносит её элементы. Статусы выпусков
                               не имеют локального стора в gateway: входящий status идёт
                               событием onDidApply, страницы/кэш полок подтягивают данные.
                               Статусы серий ('seriesStatus', entityId = UUID серии,
                               локальный ключ `${userId}:${seriesId}` в коллекции
                               seriesStatuses): applyEntry валидирует status upsert
                               (want/reading/done), пропускает входящее при pending outbox
                               с compareEntityClock >= 0, delete применяет с удалением
                               локальной копии и pending (новый локальный upsert с HLC
                               позже tombstone сохраняется, как у shelfItem);
                               applyServerEntity снимает запись при deleted:true или
                               status:'none' (tombstone-конфликт push / ack удаления),
                               иначе putSeriesStatus (dirty:false) с сохранением
                               локального seriesName. resetCleanCaches при reset=true
                               удаляет только !dirty записи seriesStatuses. ShelfItem
                               в applyServerEntity принимает shelfId + (publicationId
                               ИЛИ seriesId) и через $unset убирает поле другого типа
                               цели при смене варианта. putOutbox при delete снимает
                               старое поле data через $unset, чтобы коалесценция
                               upsert → delete не отправляла протухший payload.
                               Метки для новых правок — HLC из SyncClock
                               (`stamp()` возвращает hlc + updatedAt; receive-правило по
                               serverHlc из pull/push/SSE ready, персист в localStorage),
                               поэтому порядок причинный даже при уехавших часах; старые
                               записи без hlc сравниваются по updatedAt+deviceId.
                               Серверный LWW статусов/прогресса и tombstone-гарды тоже
                               работают по HLC. Подписка на входящие
                               изменения — onDidApply (для настроек несёт data с
                               JSON-документом)
```
