import type { NzTreeNodeOptions } from 'ng-zorro-antd/tree';

/** Группа жанров из справочника i18n (`genreTree`). */
export interface GenreTreeGroup {
  code: string;
  name: string;
  genres: { code: string; name: string }[];
}

/** Жанр с данными родительской группы. */
export interface GenreRef {
  group: GenreTreeGroup;
  genre: { code: string; name: string };
}

/**
 * Строит узлы nz-tree-select из локализованного справочника жанров.
 * Фильтр каталога — дерево с чекбоксами: группы раскрываются и участвуют
 * в поиске, но значениями не являются (selectable: false) — их чекбокс
 * просто выбирает всех детей, в модель попадают только коды жанров.
 *
 * present — коды жанров, реально присутствующих в каталоге (фоновый запрос
 * к фасеткам): null/undefined — справочник целиком (список ещё грузится),
 * Set — несуществующие жанры и опустевшие группы скрываются.
 */
export function genreTreeNodes(
  groups: GenreTreeGroup[] | null | undefined,
  present?: Set<string> | null
): NzTreeNodeOptions[] {
  if (!Array.isArray(groups)) {
    return [];
  }
  const nodes: NzTreeNodeOptions[] = [];
  for (const group of groups) {
    const children = group.genres
      .filter((genre) => !present || present.has(genre.code))
      .map((genre) => ({
        title: genre.name,
        key: genre.code,
        isLeaf: true
      }));
    if (present && children.length === 0) {
      continue;
    }
    nodes.push({
      title: group.name,
      key: `group:${group.code}`,
      selectable: false,
      children
    });
  }
  return nodes;
}

/** Ищет жанр по коду в справочнике; неизвестный код (не FB2) — null. */
export function findGenre(groups: GenreTreeGroup[] | null | undefined, code: string): GenreRef | null {
  if (!code || !Array.isArray(groups)) {
    return null;
  }
  for (const group of groups) {
    const genre = group.genres.find((item) => item.code === code);
    if (genre) {
      return { group, genre };
    }
  }
  return null;
}
