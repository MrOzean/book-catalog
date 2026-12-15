import { Injectable, signal } from '@angular/core';

const INFINITE_STORAGE_KEY = 'bookcatalog.reading.infiniteScroll';
const AUTO_DOWNLOAD_STORAGE_KEY = 'bookcatalog.reading.autoDownloadOnRead';

/** localStorage может отсутствовать (тесты) — не падаем. */
function storage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch {
    return null;
  }
}

function loadInfiniteScroll(): boolean {
  return storage()?.getItem(INFINITE_STORAGE_KEY) === 'true';
}

/**
 * Предпочтения «Моего чтения»: режим листания списков (пейджер /
 * бесконечная лента). localStorage, как плотность таблиц и настройки
 * панели каталога; позже переедет в профиль.
 */
@Injectable({ providedIn: 'root' })
export class ReadingPrefs {
  readonly infiniteScroll = signal<boolean>(loadInfiniteScroll());
  /** Автоматически сохранять книгу на устройство при открытии в читалке (M3). */
  readonly autoDownloadOnRead = signal<boolean>(
    storage()?.getItem(AUTO_DOWNLOAD_STORAGE_KEY) === 'true'
  );

  setInfiniteScroll(value: boolean): void {
    storage()?.setItem(INFINITE_STORAGE_KEY, String(value));
    this.infiniteScroll.set(value);
  }

  setAutoDownloadOnRead(value: boolean): void {
    storage()?.setItem(AUTO_DOWNLOAD_STORAGE_KEY, String(value));
    this.autoDownloadOnRead.set(value);
  }
}
