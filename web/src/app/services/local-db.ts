import { Collection, DefaultDataAdapter } from '@signaldb/core';
import angularReactivityAdapter from '@signaldb/angular';
import prepareIndexedDB from '@signaldb/indexeddb';

/**
 * Единая локальная БД приложения (IndexedDB через SignalDB): настройки
 * пользователя, настройки читалки, позиции чтения; позже — журнал sync M3.
 *
 * Все object stores объявляются ТОЛЬКО здесь: @signaldb/indexeddb при
 * открытии сверяет схему и удаляет сторы, которых нет в schema, а два
 * prepareIndexedDB с разными схемами на одну БД ломают друг друга
 * (второй открывается без upgradeneeded и не находит свой стор).
 * Добавление стора или индекса = bump LOCAL_DB_VERSION.
 */
export const LOCAL_DB_NAME = 'bookcatalog';
export const LOCAL_DB_VERSION = 3;

/** Реестр сторов: имя → индексируемые поля (кроме id, он keyPath). */
const LOCAL_DB_SCHEMA = {
  /** Персональные настройки (user-settings.service). */
  settings: [] as string[],
  /** Настройки читалки, per-device (reader-prefs.ts). */
  readerPrefs: [] as string[],
  /** Позиции чтения по fileId (reader-position.ts); userId — для будущего sync. */
  readerPositions: ['userId'] as string[],
  /** Кэш аннотаций + очередь офлайн-правок (reader-annotations.ts). */
  readerAnnotations: ['userId', 'fileId'] as string[]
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

/**
 * Коллекция SignalDB поверх общей IndexedDB. Сбой персистентности не роняет
 * приложение: DefaultDataAdapter с onError живёт дальше в памяти.
 */
export function createLocalCollection<T extends { id: string }>(name: LocalStoreName): Collection<T, string> {
  const storage = prepare?.<T & Record<string, unknown>, string>(name);
  const dataAdapter = new DefaultDataAdapter({
    storage: () => storage,
    onError: () => undefined
  });
  return new Collection<T, string>(name, dataAdapter, {
    reactivity: angularReactivityAdapter
  });
}
