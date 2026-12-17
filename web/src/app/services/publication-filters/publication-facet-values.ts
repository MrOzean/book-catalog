import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { LibrariesService } from '@app/api/generated/services/LibrariesService';
import { SearchService } from '@app/api/generated/services/SearchService';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { NetworkStatus } from '@app/services/network-status.service';

/**
 * Значения подстановки для фильтров публикаций (не автоподсказок):
 * маленькие запросы к /search/filters и /libraries, результат кэшируется —
 * списки не меняются между переключениями фильтров. Используются и
 * каталогом, и формой умного списка.
 */
@Injectable({ providedIn: 'root' })
export class PublicationFacetValues {
  private readonly searchService = inject(SearchService);
  private readonly librariesService = inject(LibrariesService);
  private readonly network = inject(NetworkStatus);
  private readonly cache = new Map<string, Promise<string[]>>();
  private librariesPending?: Promise<catalog_Library[]>;

  /** Библиотеки для фильтра; список стабилен в рамках сессии. */
  libraries(): Promise<catalog_Library[]> {
    if (!this.network.online()) {
      return Promise.resolve([]);
    }
    this.librariesPending ??= firstValueFrom(this.librariesService.getApiV1Libraries())
      .then((response) => response.items ?? [])
      .catch(() => {
        // Сетевой сбой не кэшируем: при следующем вызове онлайн повторим.
        this.librariesPending = undefined;
        return [] as catalog_Library[];
      });
    return this.librariesPending;
  }

  /** Коды языков каталога в порядке популярности (backend сортирует по числу книг). */
  languages(libraryId: string): Promise<string[]> {
    return this.values('languages', libraryId, 100);
  }

  /**
   * Коды жанров каталога. UI фоном выкачивает полный список и отсекает
   * из справочного дерева жанры, которых в библиотеке нет.
   */
  genreCodes(libraryId: string): Promise<string[]> {
    return this.values('genres', libraryId, 1000);
  }

  private values(field: 'languages' | 'genres', libraryId: string, limit: number): Promise<string[]> {
    if (!this.network.online()) {
      return Promise.resolve([]);
    }
    const key = `${field}:${libraryId || '*'}`;
    let pending = this.cache.get(key);
    if (!pending) {
      pending = firstValueFrom(
        this.searchService.getApiV1SearchFilters({
          field,
          libraryId: libraryId || undefined,
          limit
        })
      )
        .then((page) => page.items ?? [])
        .catch(() => {
          this.cache.delete(key);
          return [] as string[];
        });
      this.cache.set(key, pending);
    }
    return pending;
  }
}
