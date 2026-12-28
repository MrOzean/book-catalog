import { Collection, DefaultDataAdapter } from '@signaldb/core';
import angularReactivityAdapter from '@signaldb/angular';
import prepareIndexedDB from '@signaldb/indexeddb';

/**
 * Единая локальная БД приложения (IndexedDB через SignalDB): настройки
 * пользователя, настройки читалки, позиции и аннотации, outbox/курсор
 * синхронизации, полки, умные списки, загрузки и кэш чтения.
 *
 * Все object stores объявляются ТОЛЬКО здесь: @signaldb/indexeddb при
 * открытии сверяет схему и удаляет сторы, которых нет в schema, а два
 * prepareIndexedDB с разными схемами на одну БД ломают друг друга
 * (второй открывается без upgradeneeded и не находит свой стор).
 * Добавление стора или индекса = bump LOCAL_DB_VERSION.
 */
export const LOCAL_DB_NAME = 'bookcatalog';
export const LOCAL_DB_VERSION = 8;

/** Реестр сторов: имя → индексируемые поля (кроме id, он keyPath). */
const LOCAL_DB_SCHEMA = {
  /** Персональные настройки (user-settings.service). */
  settings: [] as string[],
  /** Настройки читалки, per-device (reader-prefs.ts). */
  readerPrefs: [] as string[],
  /** Позиции чтения по fileId (reader-position.ts); userId — для sync. */
  readerPositions: ['userId'] as string[],
  /** Кэш аннотаций + очередь офлайн-правок (reader-annotations.ts). */
  readerAnnotations: ['userId', 'fileId'] as string[],
  /** Исходящая очередь операций cursor-sync M3 (sync-gateway.service). */
  syncOutbox: ['userId'] as string[],
  /** Позиция курсора журнала на пользователя (sync-gateway.service). */
  syncMetadata: [] as string[],
  /** Манифесты явно скачанных книг в OPFS (download-manager.service). */
  downloads: ['userId'] as string[],
  /** Снимки полок и «Продолжить чтение» для живого офлайн-режима. */
  readingCache: ['userId'] as string[],
  /** Личные полки (M2): метаданные, sync через outbox. */
  shelves: ['userId'] as string[],
  /** Элементы личных полок: ручной порядок position. */
  shelfItems: ['userId', 'shelfId'] as string[],
  /** Умные списки: сохранённые правила фильтров каталога. */
  smartLists: ['userId'] as string[],
  /** Кэш последней выдачи умных списков для офлайна. */
  smartListCache: ['userId', 'listId'] as string[],
  /** Явные статусы чтения комиксных серий: ключ `${userId}:${seriesId}`. */
  seriesStatuses: ['userId'] as string[],
};

export type LocalStoreName = keyof typeof LOCAL_DB_SCHEMA;

// В тестах (jsdom) IndexedDB нет — коллекции работают в памяти.
const prepare =
  typeof indexedDB === 'undefined'
    ? undefined
    : prepareIndexedDB({
        databaseName: LOCAL_DB_NAME,
        version: LOCAL_DB_VERSION,
        schema: LOCAL_DB_SCHEMA
      });

// Один экземпляр коллекции на стор: иначе в среде без IndexedDB (тесты)
// каждый сервис получал бы собственную копию в памяти и не видел записи
// другого сервиса (например, SyncGateway и ReaderAnnotationsStore).
const collections = new Map<LocalStoreName, Collection<{ id: string } & Record<string, unknown>, string>>();

/**
 * Коллекция SignalDB поверх общей IndexedDB. Сбой персистентности не роняет
 * приложение: DefaultDataAdapter с onError живёт дальше в памяти.
 */
export function createLocalCollection<T extends { id: string }>(name: LocalStoreName): Collection<T, string> {
  let collection = collections.get(name);
  if (!collection) {
    const storage = prepare?.<T & Record<string, unknown>, string>(name);
    const dataAdapter = new DefaultDataAdapter({
      storage: () => storage,
      onError: () => undefined
    });
    collection = new Collection(name, dataAdapter, {
      reactivity: angularReactivityAdapter
    });
    collections.set(name, collection);
  }
  return collection as unknown as Collection<T, string>;
}

/** Сброс реестра коллекций между тестами (в jsdom нет IndexedDB — кэш в памяти). */
export function resetLocalCollectionsForTests(): void {
  collections.clear();
}
