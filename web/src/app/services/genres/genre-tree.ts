import type { NzTreeNodeOptions } from 'ng-zorro-antd/tree';

/** Группа жанров из справочника backend. */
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
 * Строит плоский список групп для nz-tree-select жанров каталога.
 * Группы — только навигация (selectable: false): чекбокс группы каскадно
 * выбирает её листья, но сами группы значениями не являются.
 *
 * present — набор жанров, доступных в каталоге: null/undefined — показать
 * весь справочник, Set — отфильтровать листья и пустые группы. Сырые
 * значения каталога (например, произвольные темы EPUB), которых нет в
 * справочнике, показываются листьями отдельной группы с подписью otherLabel.
 */
export function genreTreeNodes(
  groups: GenreTreeGroup[] | null | undefined,
  present?: Set<string> | null,
  otherLabel = 'Other'
): NzTreeNodeOptions[] {
  if (!Array.isArray(groups)) {
    return [];
  }
  const nodes: NzTreeNodeOptions[] = [];
  const known = new Set<string>();
  for (const group of groups) {
    for (const genre of group.genres) {
      known.add(genre.code);
    }
  }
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
  if (present) {
    const rawCodes = [...present].filter((code) => code && !known.has(code)).sort((a, b) => a.localeCompare(b));
    if (rawCodes.length > 0) {
      nodes.push({
        title: otherLabel,
        key: 'group:raw',
        selectable: false,
        children: rawCodes.map((code) => ({ title: code, key: code, isLeaf: true }))
      });
    }
  }
  return nodes;
}

/** Находит жанр по коду в справочнике; неизвестный код (сырьё) — null. */
export function findGenre(groups: GenreTreeGroup[] | null | undefined, code: string): GenreRef | null {
  if (!code || !Array.isArray(groups)) {
    return null;
  }
  for (const group of groups) {
    const genre = group.genres?.find((item) => item.code === code);
    if (genre) {
      return { group, genre };
    }
  }
  return null;
}
