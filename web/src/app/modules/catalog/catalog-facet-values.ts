import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { SearchService } from '@app/api/generated/services/SearchService';

/**
 * Значения фасеток каталога для выпадающих списков (не автоподсказок):
 * маленькие запросы к /search/filters, результат кэшируется по библиотеке —
 * списки не меняются между переключениями фильтров.
 */
@Injectable({ providedIn: 'root' })
export class CatalogFacetValues {
  private readonly searchService = inject(SearchService);
  private readonly cache = new Map<string, Promise<string[]>>();

  /** Коды языков, реально присутствующих в каталоге (сортировка — на UI). */
  languages(libraryId: string): Promise<string[]> {
    return this.values('languages', libraryId, 100);
  }

  /**
   * Все коды жанров каталога. UI фоном выкачивает полный список и отсекает
   * из справочного дерева жанры, которых в библиотеке нет.
   */
  genreCodes(libraryId: string): Promise<string[]> {
    return this.values('genres', libraryId, 1000);
  }

  private values(field: 'languages' | 'genres', libraryId: string, limit: number): Promise<string[]> {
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
        .catch(() => [] as string[]);
      this.cache.set(key, pending);
    }
    return pending;
  }
}
