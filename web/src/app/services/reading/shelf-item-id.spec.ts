import { canonicalShelfItemId, seriesShelfItemId, shelfItemId, uuidV5 } from './shelf-item-id';

describe('shelf-item-id', () => {
  it('builds a standard 36-character UUIDv5 for shelf items', () => {
    const shelfId = '84658de5-a3a2-4f86-abe1-7575b872852c';
    const publicationId = '01a1f1c7-3cb7-7cd8-bef5-64fc2cdfa666';
    const id = shelfItemId(shelfId, publicationId);
    expect(id).toBe('a7c9d1c8-1381-53de-b778-28ab9b42a8f8');
    expect(id).toHaveLength(36);
  });

  it('builds deterministic series item ids distinct from issue item ids', () => {
    const shelfId = '84658de5-a3a2-4f86-abe1-7575b872852c';
    const seriesId = '01a1f1c7-3cb7-7cd8-bef5-64fc2cdfa666';
    const id = seriesShelfItemId(shelfId, seriesId);
    expect(id).toBe(seriesShelfItemId(shelfId, seriesId));
    expect(id).not.toBe(shelfItemId(shelfId, seriesId));
    expect(id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
    expect(seriesShelfItemId(shelfId, `${seriesId}-other`)).not.toBe(id);
  });

  it('produces deterministic RFC 4122 UUIDv5 values', () => {
    const id = uuidV5('6ba7b810-9dad-11d1-80b4-00c04fd430c8', 'www.example.com');
    expect(id).toBe('2ed6657d-e927-568b-95e1-2665a8aea6a2');
  });

  it('truncates legacy 44-character shelf item ids to the canonical UUID', () => {
    expect(canonicalShelfItemId('a7c9d1c8-1381-53de-b778-28ab9b42a8f8547d1c76')).toBe(
      'a7c9d1c8-1381-53de-b778-28ab9b42a8f8',
    );
    expect(canonicalShelfItemId('a7c9d1c8-1381-53de-b778-28ab9b42a8f8')).toBe(
      'a7c9d1c8-1381-53de-b778-28ab9b42a8f8',
    );
    expect(canonicalShelfItemId('file-1')).toBe('file-1');
  });
});
