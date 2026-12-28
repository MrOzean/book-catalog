/** Типы клиентского outbox и курсора синхронизации (M3). */

export type SyncEntityType =
  | 'progress'
  | 'status'
  | 'seriesStatus'
  | 'annotation'
  | 'settings'
  | 'shelf'
  | 'shelfItem'
  | 'smartList';
export type SyncOperationKind = 'upsert' | 'delete';

/** Документ очереди исходящих операций (одна отложенная операция на сущность). */
export interface OutboxDoc {
  /** `${userId}:${entityType}:${entityId}` — ключ коалесценции. */
  id: string;
  /** UUID операции: ключ идемпотентности на сервере (меняется при новой правке). */
  operationId: string;
  userId: string;
  entityType: SyncEntityType;
  entityId: string;
  operation: SyncOperationKind;
  baseVersion: number;
  updatedAt: string;
  /** HLC-метка правки (physical:logical:deviceId) — ключ LWW на сервере. */
  hlc?: string;
  deviceId: string;
  data?: unknown;
  createdAt: string;
}

/** Курсор серверного журнала пользователя. */
export interface SyncMetadataDoc {
  id: string;
  cursor: number;
}

/** Событие применения серверного изменения к локальному кэшу. */
export interface SyncApplyEvent {
  userId: string;
  entityType: SyncEntityType;
  entityId: string;
  operation: SyncOperationKind;
  /** Полезная нагрузка (для settings — JSON-документ настроек). */
  data?: unknown;
}

/** Вход постановки операции в outbox. */
export interface EnqueueInput {
  entityType: SyncEntityType;
  entityId: string;
  operation: SyncOperationKind;
  baseVersion?: number;
  updatedAt: string;
  hlc?: string;
  data?: unknown;
}

/** UUID v4 без crypto.randomUUID (на http://<nas> контекст не secure). */
export function newSyncId(): string {
  const bytes = new Uint8Array(16);
  if (globalThis.crypto?.getRandomValues) {
    globalThis.crypto.getRandomValues(bytes);
  } else {
    for (let i = 0; i < bytes.length; i += 1) {
      bytes[i] = Math.floor(Math.random() * 256);
    }
  }
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}
