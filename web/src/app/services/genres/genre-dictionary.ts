import { Injectable, computed, inject, signal } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';

import { TranslocoService } from '@jsverse/transloco';
import type { NzTreeNodeOptions } from 'ng-zorro-antd/tree';
import { firstValueFrom } from 'rxjs';

import { GenresService } from '@app/api/generated/services/GenresService';
import { NetworkStatus } from '@app/services/network-status.service';

import { findGenre, genreTreeNodes, GenreTreeGroup } from './genre-tree';

interface BackendGenre {
  id?: string;
  names?: Record<string, string>;
}

interface BackendGroup extends BackendGenre {
  genres?: BackendGenre[];
}

interface BackendDictionary {
  languages?: string[];
  groups?: BackendGroup[];
}

/**
 * Справочник жанров с backend (`GET /api/v1/genres`, genres.sqlite поверх
 * канонического JSON): 24 группы / 275 листовых жанров Флибусты с
 * локализованными названиями. Единая точка доступа: `nodes()` — дерево
 * фильтра, `name()` — человеческое название вместо кода (`sf_action`).
 * Грузится один раз при инициализации, как остальные справочники; смена
 * языка UI пересчитывает названия сигналом.
 */
@Injectable({ providedIn: 'root' })
export class GenreDictionary {
  private readonly transloco = inject(TranslocoService);
  private readonly genresService = inject(GenresService);
  private readonly network = inject(NetworkStatus);

  private readonly dictionary = signal<BackendDictionary | null>(null);
  private readonly language = toSignal(this.transloco.langChanges$, {
    initialValue: this.transloco.getActiveLang()
  });

  private readonly groups = computed<GenreTreeGroup[]>(() =>
    localizeGroups(this.dictionary(), this.language())
  );

  private readonly names = computed(() => {
    const map = new Map<string, string>();
    for (const group of this.groups()) {
      for (const genre of group.genres) {
        map.set(genre.code, genre.name);
      }
    }
    return map;
  });

  constructor() {
    void this.refresh();
  }

  /** Узлы nz-tree-select для фильтра каталога (полный справочник). */
  readonly nodes = computed(() => genreTreeNodes(this.groups()));

  /**
   * Узлы дерева жанров, обрезанные до жанров каталога: null — список кодов
   * ещё грузится (показываем справочник целиком). Сырые значения, которых
   * нет в справочнике, показываются отдельной группой «Прочие жанры».
   */
  nodesPresent(present: Set<string> | null): NzTreeNodeOptions[] {
    const otherLabel = this.transloco.translate('filter.otherGenres');
    // Чтение языка подписывает вызывающий computed на смену языка.
    this.language();
    return genreTreeNodes(this.groups(), present, otherLabel);
  }

  /** Человеческое название жанра; сырое значение показываем как есть. */
  name(code: string): string {
    return this.names().get(code) ?? code;
  }

  /** Загружает справочник с backend. */
  async refresh(): Promise<void> {
    if (!this.network.online()) {
      return;
    }
    try {
      const response = await firstValueFrom(this.genresService.getApiV1Genres());
      this.dictionary.set({
        languages: response.languages ?? [],
        groups: response.groups ?? []
      });
    } catch {
      // Ошибка сети: названия покажем кодами; справочник запросится заново
      // при следующей инициализации сервиса (перезагрузка приложения).
    }
  }

  /** Поиск жанра с группой. */
  find(code: string): ReturnType<typeof findGenre> {
    return findGenre(this.groups(), code);
  }
}

function localizeGroups(dictionary: BackendDictionary | null, language: string): GenreTreeGroup[] {
  if (!dictionary || !Array.isArray(dictionary.groups)) {
    return [];
  }
  const languages = language ? [language, 'ru', 'en'] : ['ru', 'en'];
  const localized = (names: Record<string, string> | undefined, fallback: string): string => {
    if (!names) {
      return fallback;
    }
    for (const lang of languages) {
      const value = names[lang];
      if (value) {
        return value;
      }
    }
    return Object.values(names)[0] || fallback;
  };
  return dictionary.groups
    .filter((group): group is BackendGroup => Boolean(group))
    .map((group) => {
      const groupId = group.id || '';
      const groupCode = groupId.startsWith('group:') ? groupId.slice(6) : groupId;
      return {
        code: groupCode,
        name: localized(group.names, groupCode),
        genres: (group.genres ?? []).map((genre) => {
          const code = genre.id || '';
          return { code, name: localized(genre.names, code) };
        })
      };
    });
}
