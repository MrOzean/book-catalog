import type { catalog_ComicMetadata } from '@app/api/generated/models/catalog_ComicMetadata';
import type { catalog_ComicSeriesIssue } from '@app/api/generated/models/catalog_ComicSeriesIssue';
import { comicIssueLabel } from './comic-issue-label';

const translate = (key: string, params?: Record<string, unknown>): string =>
  `${key}(${Object.values(params ?? {}).join('|')})`;

const issueOf = (comic: catalog_ComicMetadata | undefined, title = ''): catalog_ComicSeriesIssue => ({
  publication: { id: 'pub-1', title, comic }
});

describe('comicIssueLabel', () => {
  it('prefers chapter, then volume+number, then number, then title', () => {
    expect(comicIssueLabel(issueOf({ issueKind: 'regular', isSpecial: false, chapter: '24.1' }), translate)).toBe(
      'comics.issue.chapter(24.1)'
    );
    expect(comicIssueLabel(issueOf({ issueKind: 'regular', isSpecial: false, volume: '2', number: '15' }), translate)).toBe(
      'comics.issue.volumeNumber(2|15)'
    );
    expect(comicIssueLabel(issueOf({ issueKind: 'regular', isSpecial: false, number: '7' }), translate)).toBe(
      'comics.issue.number(7)'
    );
    expect(comicIssueLabel(issueOf(undefined, 'Annual 2024'), translate)).toBe('Annual 2024');
  });
});
