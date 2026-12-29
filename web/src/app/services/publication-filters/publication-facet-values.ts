import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { LibrariesService } from '@app/api/generated/services/LibrariesService';
import { SearchService } from '@app/api/generated/services/SearchService';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { LIBRARY_KIND_BOOKS, type LibraryKind } from '@app/services/library-kind';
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
  private readonly librariesPending = new Map<LibraryKind, Promise<catalog_Library[]>>();

  /**
   * Библиотеки для фильтра; список стабилен в рамках сессии. Книжный
   * каталог и умные списки запрашивают LIBRARY_KIND_BOOKS, комиксы —
   * LIBRARY_KIND_COMICS (смешивать типы в одном фильтре нельзя);
   * фильтрация — на backend (?kind=).
   */
  libraries(kind: LibraryKind = LIBRARY_KIND_BOOKS): Promise<catalog_Library[]> {
    if (!this.network.online()) {
      return Promise.resolve([]);
    }
    let pending = this.librariesPending.get(kind);
    if (!pending) {
      pending = firstValueFrom(this.librariesService.getApiV1Libraries({ kind }))
        .then((response) => response.items ?? [])
        .catch(() => {
          // Сетевой сбой не кэшируем: при следующем вызове онлайн повторим.
          this.librariesPending.delete(kind);
          return [] as catalog_Library[];
        });
      this.librariesPending.set(kind, pending);
    }
    return pending;
  }

  /** Коды языков каталога в порядке популярности (backend сортирует по числу книг). */
  languages(libraryId: string, kind: LibraryKind = LIBRARY_KIND_BOOKS): Promise<string[]> {
    return this.values('languages', libraryId, 100, kind);
  }

  /**
   * Коды жанров каталога. UI фоном выкачивает полный список и отсекает
   * из справочного дерева жанры, которых в библиотеке нет.
   */
  genreCodes(libraryId: string, kind: LibraryKind = LIBRARY_KIND_BOOKS): Promise<string[]> {
    return this.values('genres', libraryId, 1000, kind);
  }

  private values(
    field: 'languages' | 'genres',
    libraryId: string,
    limit: number,
    kind: LibraryKind
  ): Promise<string[]> {
    if (!this.network.online()) {
      return Promise.resolve([]);
    }
    const key = `${kind}:${field}:${libraryId || '*'}`;
    let pending = this.cache.get(key);
    if (!pending) {
      pending = firstValueFrom(
        this.searchService.getApiV1SearchFilters({
          field,
          libraryId: libraryId || undefined,
          kind,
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
