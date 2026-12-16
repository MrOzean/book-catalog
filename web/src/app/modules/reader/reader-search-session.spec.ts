import { TestBed } from '@angular/core/testing';

import { LanguageService } from '@app/services/i18n/language.service';
import { toLocator } from '@app/services/reading/reader-locator';
import type {
  ReaderSearchEngine,
  ReaderSearchEvent,
  ReaderSearchMatch,
  ReaderSearchRequest
} from './reader-contract';
import { ReaderSearchError } from './reader-contract';
import { ReaderSearchSession } from './reader-search-session';

function match(sectionIndex: number, cfi: string, fraction = 0.5, text = 'мир'): ReaderSearchMatch {
  return {
    locator: toLocator(cfi),
    sectionIndex,
    fraction,
    excerpt: { pre: '…', match: text, post: '…' }
  };
}

const flush = async (): Promise<void> => {
  for (let i = 0; i < 8; i += 1) {
    await Promise.resolve();
  }
};

interface EngineHarness {
  search: ReturnType<typeof vi.fn>;
  setActiveMatch: ReturnType<typeof vi.fn>;
  clearHighlights: ReturnType<typeof vi.fn>;
}

function makeEngine(
  implementation?: (request: ReaderSearchRequest, signal: AbortSignal) => AsyncIterable<ReaderSearchEvent>
): EngineHarness {
  const search = vi.fn(
    implementation ??
      (() => (async function* (): AsyncGenerator<ReaderSearchEvent> {
        yield { type: 'progress', scanned: 1, total: 1 };
        yield {
          type: 'matches',
          sectionIndex: 0,
          label: 'Глава 1',
          items: [match(0, '/6/0!/4/1')]
        };
        yield { type: 'done' };
      })())
  );
  return {
    search,
    setActiveMatch: vi.fn(),
    clearHighlights: vi.fn()
  };
}

describe('ReaderSearchSession', () => {
  let session: ReaderSearchSession;
  let engine: EngineHarness;
  const goTo = vi.fn();
  const currentSectionIndex = vi.fn<() => number | null>(() => 1);

  beforeEach(async () => {
    vi.useFakeTimers();
    engine = makeEngine();
    await TestBed.configureTestingModule({
      providers: [
        ReaderSearchSession,
        { provide: LanguageService, useValue: { current: () => 'ru' } }
      ]
    }).compileComponents();
    session = TestBed.inject(ReaderSearchSession);
    session.init({
      engine: () => engine as unknown as ReaderSearchEngine,
      currentSectionIndex,
      goTo
    });
    goTo.mockClear();
    currentSectionIndex.mockClear();
  });

  afterEach(() => {
    vi.useRealTimers();
    TestBed.resetTestingModule();
  });

  it('debounces input, runs progressively and accumulates groups', async () => {
    engine = makeEngine(() => (async function* (): AsyncGenerator<ReaderSearchEvent> {
      yield { type: 'progress', scanned: 1, total: 2 };
      yield { type: 'matches', sectionIndex: 0, label: 'Глава 1', items: [match(0, '/6/0!/4/1')] };
      yield { type: 'progress', scanned: 2, total: 2 };
      yield { type: 'matches', sectionIndex: 2, label: 'Глава 3', items: [match(2, '/6/2!/4/2'), match(2, '/6/2!/4/3')] };
      yield { type: 'done' };
    })());
    TestBed.resetTestingModule();
    await TestBed.configureTestingModule({
      providers: [ReaderSearchSession, { provide: LanguageService, useValue: { current: () => 'ru' } }]
    }).compileComponents();
    session = TestBed.inject(ReaderSearchSession);
    session.init({
      engine: () => engine as unknown as ReaderSearchEngine,
      currentSectionIndex,
      goTo
    });

    session.setQuery('мир');
    expect(session.status()).toBe('searching');
    expect(session.query()).toBe('мир');
    expect(engine.search).not.toHaveBeenCalled();

    await vi.advanceTimersByTimeAsync(249);
    expect(engine.search).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    await flush();

    expect(engine.search).toHaveBeenCalledTimes(1);
    expect(engine.search.mock.calls[0][0]).toMatchObject({
      query: 'мир',
      mode: 'text',
      scope: 'book',
      matchCase: false,
      matchWholeWords: false,
      matchDiacritics: false,
      sectionIndex: null,
      locale: 'ru'
    });
    expect(session.groups().map((group) => group.sectionIndex)).toEqual([0, 2]);
    expect(session.total()).toBe(3);
    expect(session.progress()).toEqual({ scanned: 2, total: 2 });
    expect(session.status()).toBe('done');
  });

  it('clears the input results immediately and ignores an aborted stale run', async () => {
    const signals: AbortSignal[] = [];
    let calls = 0;
    engine = makeEngine((request, signal) => {
      calls += 1;
      signals.push(signal);
      if (calls === 1) {
        return (async function* (): AsyncGenerator<ReaderSearchEvent> {
          yield { type: 'progress', scanned: 1, total: 2 };
          yield { type: 'matches', sectionIndex: 0, label: 'Глава 1', items: [match(0, '/6/0!/4/1')] };
          await new Promise<void>((resolve) => {
            signal.addEventListener('abort', () => resolve(), { once: true });
          });
          yield {
            type: 'matches',
            sectionIndex: 1,
            label: 'Глава 2',
            items: [match(1, '/6/1!/4/2')]
          };
          yield { type: 'done' };
        })();
      }
      return (async function* (): AsyncGenerator<ReaderSearchEvent> {
        yield { type: 'matches', sectionIndex: 1, label: 'Глава 2', items: [match(1, '/6/1!/4/9')] };
        yield { type: 'done' };
      })();
    });
    TestBed.resetTestingModule();
    await TestBed.configureTestingModule({
      providers: [ReaderSearchSession, { provide: LanguageService, useValue: { current: () => 'ru' } }]
    }).compileComponents();
    session = TestBed.inject(ReaderSearchSession);
    session.init({
      engine: () => engine as unknown as ReaderSearchEngine,
      currentSectionIndex,
      goTo
    });

    session.setQuery('мир');
    await vi.advanceTimersByTimeAsync(250);
    await flush();
    expect(session.total()).toBe(1);
    expect(session.groups()[0].items[0].locator).toEqual(toLocator('/6/0!/4/1'));

    session.setQuery('нов');
    await flush();
    expect(signals[0].aborted).toBe(true);
    expect(session.total()).toBe(0);
    expect(session.groups()).toEqual([]);
    expect(session.status()).toBe('searching');

    await vi.advanceTimersByTimeAsync(250);
    await flush();
    expect(signals).toHaveLength(2);
    expect(session.total()).toBe(1);
    expect(session.groups()[0].items[0].locator).toEqual(toLocator('/6/1!/4/9'));
    expect(session.status()).toBe('done');
  });

  it('passes regex and current-chapter settings and reports invalid-regex', async () => {
    engine = makeEngine((request) => (async function* (): AsyncGenerator<ReaderSearchEvent> {
      if (request.mode === 'regex' && request.query === '(') {
        throw new ReaderSearchError('invalid-regex');
      }
      yield { type: 'done' };
    })());
    TestBed.resetTestingModule();
    await TestBed.configureTestingModule({
      providers: [ReaderSearchSession, { provide: LanguageService, useValue: { current: () => 'en' } }]
    }).compileComponents();
    session = TestBed.inject(ReaderSearchSession);
    session.init({
      engine: () => engine as unknown as ReaderSearchEngine,
      currentSectionIndex,
      goTo
    });

    session.setQuery('x');
    await vi.advanceTimersByTimeAsync(250);
    await flush();
    engine.search.mockClear();

    session.updateSettings({ mode: 'regex', scope: 'section', matchCase: true });
    await flush();
    expect(engine.search).toHaveBeenCalledTimes(1);
    expect(engine.search.mock.calls[0][0]).toMatchObject({
      query: 'x',
      mode: 'regex',
      scope: 'section',
      matchCase: true,
      sectionIndex: 1,
      locale: 'en'
    });

    session.setQuery('(');
    await vi.advanceTimersByTimeAsync(250);
    await flush();
    expect(session.status()).toBe('error');
    expect(session.error()).toBe('invalid-regex');
  });

  it('navigates matches with wrap-around and selectMatch closes the drawer', async () => {
    engine = makeEngine(() => (async function* (): AsyncGenerator<ReaderSearchEvent> {
      yield {
        type: 'matches',
        sectionIndex: 0,
        label: 'Глава 1',
        items: [match(0, '/6/0!/4/1'), match(0, '/6/0!/4/2')]
      };
      yield { type: 'matches', sectionIndex: 1, label: 'Глава 2', items: [match(1, '/6/1!/4/3')] };
      yield { type: 'done' };
    })());
    TestBed.resetTestingModule();
    await TestBed.configureTestingModule({
      providers: [ReaderSearchSession, { provide: LanguageService, useValue: { current: () => 'ru' } }]
    }).compileComponents();
    session = TestBed.inject(ReaderSearchSession);
    session.init({
      engine: () => engine as unknown as ReaderSearchEngine,
      currentSectionIndex,
      goTo
    });
    session.openSearch();
    expect(session.open()).toBe(true);
    expect(session.focusTick()).toBe(1);
    session.setQuery('мир');
    await vi.advanceTimersByTimeAsync(250);
    await flush();

    session.next();
    expect(session.activeKey()).toBe(JSON.stringify(toLocator('/6/0!/4/1')));
    expect(goTo).toHaveBeenLastCalledWith(toLocator('/6/0!/4/1'));
    expect(engine.setActiveMatch).toHaveBeenLastCalledWith(toLocator('/6/0!/4/1'));

    session.next();
    session.next();
    expect(goTo).toHaveBeenLastCalledWith(toLocator('/6/1!/4/3'));
    session.next();
    expect(goTo).toHaveBeenLastCalledWith(toLocator('/6/0!/4/1'));
    session.prev();
    expect(goTo).toHaveBeenLastCalledWith(toLocator('/6/1!/4/3'));

    session.selectMatch(match(0, '/6/0!/4/2'));
    expect(session.open()).toBe(false);
    expect(goTo).toHaveBeenLastCalledWith(toLocator('/6/0!/4/2'));
  });

  it('clears timers, results and highlights explicitly', async () => {
    session.openSearch();
    session.setQuery('мир');
    await vi.advanceTimersByTimeAsync(250);
    await flush();
    expect(session.total()).toBe(1);

    session.clear();
    expect(session.open()).toBe(false);
    expect(session.query()).toBe('');
    expect(session.groups()).toEqual([]);
    expect(session.total()).toBe(0);
    expect(session.status()).toBe('idle');
    expect(session.activeKey()).toBeNull();
    expect(engine.clearHighlights).toHaveBeenCalled();

    engine.search.mockClear();
    session.setQuery('мир');
    session.clear();
    await vi.advanceTimersByTimeAsync(300);
    expect(engine.search).not.toHaveBeenCalled();
  });
});
