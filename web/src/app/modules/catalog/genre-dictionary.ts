import { Injectable, computed, inject } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';

import { TranslocoService } from '@jsverse/transloco';
import type { NzTreeNodeOptions } from 'ng-zorro-antd/tree';

import { findGenre, genreTreeNodes, GenreTreeGroup } from './genre-tree';

/**
 * Локализованный справочник жанров из i18n (`genreTree`, 24 группы/275 жанров
 * FB2-Флибусты). Единая точка доступа: `nodes()` — для дерева фильтра каталога,
 * `name()` — для отображения человеческих названий вместо кодов (`sf_action`).
 * Смена языка интерфейса перевыпускает перевод, всё пересчитывается сигналами.
 */
@Injectable({ providedIn: 'root' })
export class GenreDictionary {
  private readonly transloco = inject(TranslocoService);

  private readonly groups = toSignal(this.transloco.selectTranslate<GenreTreeGroup[]>('genreTree'), {
    initialValue: [] as GenreTreeGroup[]
  });

  /** Узлы nz-tree-select для фильтра каталога (полный справочник). */
  readonly nodes = computed(() => genreTreeNodes(this.groups()));

  /**
   * Узлы дерева жанров, обрезанные до жанров каталога: null — список кодов
   * ещё грузится (показываем справочник целиком). Метод читает сигнал
   * справочника — computed снаружи остаётся реактивным.
   */
  nodesPresent(present: Set<string> | null): NzTreeNodeOptions[] {
    return genreTreeNodes(this.groups(), present);
  }

  /** Человеческое название жанра; код не из словаря показываем как есть. */
  name(code: string): string {
    return findGenre(this.groups(), code)?.genre.name ?? code;
  }
}
