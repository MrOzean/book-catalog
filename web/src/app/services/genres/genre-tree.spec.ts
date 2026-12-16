import { findGenre, genreTreeNodes, GenreTreeGroup } from './genre-tree';

const GROUPS: GenreTreeGroup[] = [
  {
    code: 'sf',
    name: 'Фантастика',
    genres: [
      { code: 'sf_action', name: 'Боевая фантастика' },
      { code: 'sf_space', name: 'Космическая фантастика' }
    ]
  },
  {
    code: 'detective',
    name: 'Детективы',
    genres: [{ code: 'detective', name: 'Детективы' }]
  }
];

describe('genreTreeNodes', () => {
  it('builds group nodes with non-selectable groups and leaf genres', () => {
    const nodes = genreTreeNodes(GROUPS);

    expect(nodes).toEqual([
      {
        title: 'Фантастика',
        key: 'group:sf',
        selectable: false,
        children: [
          { title: 'Боевая фантастика', key: 'sf_action', isLeaf: true },
          { title: 'Космическая фантастика', key: 'sf_space', isLeaf: true }
        ]
      },
      {
        title: 'Детективы',
        key: 'group:detective',
        selectable: false,
        children: [{ title: 'Детективы', key: 'detective', isLeaf: true }]
      }
    ]);
  });

  it('returns an empty list for missing translations', () => {
    expect(genreTreeNodes(null)).toEqual([]);
    expect(genreTreeNodes('genreTree' as unknown as GenreTreeGroup[])).toEqual([]);
  });

  it('keeps the full tree while the catalog genre list is loading (null)', () => {
    expect(genreTreeNodes(GROUPS, null)[0].children).toHaveLength(2);
  });

  it('filters out missing genres and empty groups when presence set is loaded', () => {
    const nodes = genreTreeNodes(GROUPS, new Set(['sf_space']));

    expect(nodes).toHaveLength(1);
    expect(nodes[0].key).toBe('group:sf');
    expect(nodes[0].children).toEqual([{ title: 'Космическая фантастика', key: 'sf_space', isLeaf: true }]);
  });

  it('keeps an empty group when nothing is filtered', () => {
    const nodes = genreTreeNodes(GROUPS, new Set());

    expect(nodes).toEqual([]);
  });

  it('shows raw unknown genre values in a separate non-selectable group', () => {
    const nodes = genreTreeNodes(GROUPS, new Set(['sf_space', 'Фанфик имени меня', 'sf_action']), 'Прочие жанры');

    expect(nodes).toHaveLength(2);
    expect(nodes[1]).toEqual({
      title: 'Прочие жанры',
      key: 'group:raw',
      selectable: false,
      children: [{ title: 'Фанфик имени меня', key: 'Фанфик имени меня', isLeaf: true }]
    });
  });
});

describe('findGenre', () => {
  it('finds a genre with its group', () => {
    expect(findGenre(GROUPS, 'sf_action')).toEqual({
      group: GROUPS[0],
      genre: { code: 'sf_action', name: 'Боевая фантастика' }
    });
  });

  it('returns null for an unknown code', () => {
    expect(findGenre(GROUPS, 'fantasy')).toBeNull();
    expect(findGenre(GROUPS, '')).toBeNull();
    expect(findGenre(null, 'sf_action')).toBeNull();
  });
});
