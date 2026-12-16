import { DestroyRef, Injectable, computed, inject, signal } from '@angular/core';

import { LanguageService } from '@app/services/i18n/language.service';
import type { ReaderLocator } from '@app/services/reading/reader-locator';
import type {
  ReaderSearchEngine,
  ReaderSearchErrorCode,
  ReaderSearchMatch,
  ReaderSearchMatchesEvent,
  ReaderSearchSettings
} from './reader-contract';
import { ReaderSearchError, readerLocatorKey } from './reader-contract';

const SEARCH_DEBOUNCE_MS = 250;

export type ReaderSearchStatus = 'idle' | 'searching' | 'done' | 'empty' | 'error';

/** Группа результатов одной главы для списка в дровере. */
export interface ReaderSearchGroup {
  key: string;
  sectionIndex: number;
  label: string;
  items: ReaderSearchMatch[];
}

export interface ReaderSearchSessionOptions {
  engine: () => ReaderSearchEngine | undefined;
  /** Индекс раздела, в котором сейчас позиция чтения (область «текущая глава»). */
  currentSectionIndex: () => number | null;
  goTo: (locator: ReaderLocator) => void;
}

const DEFAULT_SETTINGS: ReaderSearchSettings = {
  mode: 'text',
  scope: 'book',
  matchCase: false,
  matchWholeWords: false,
  matchDiacritics: false
};

/**
 * Состояние и жизненный цикл поиска по открытой книге: debounce ввода,
 * отмена устаревших запусков, накопление результатов по главам, переходы по
 * совпадениям и снятие подсветок. Не знает о формате книги и CFI.
 */
@Injectable()
export class ReaderSearchSession {
  private readonly destroyRef = inject(DestroyRef);
  private readonly languageService = inject(LanguageService);

  readonly open = signal(false);
  /** Увеличивается при каждом запросе фокуса в поле поиска. */
  readonly focusTick = signal(0);
  readonly query = signal('');
  readonly settings = signal<ReaderSearchSettings>(DEFAULT_SETTINGS);
  readonly status = signal<ReaderSearchStatus>('idle');
  readonly error = signal<ReaderSearchErrorCode | null>(null);
  readonly groups = signal<ReaderSearchGroup[]>([]);
  readonly progress = signal<{ scanned: number; total: number }>({ scanned: 0, total: 0 });
  readonly activeKey = signal<string | null>(null);

  readonly total = computed(() => this.groups().reduce((sum, group) => sum + group.items.length, 0));
  readonly matches = computed<ReaderSearchMatch[]>(() => this.groups().flatMap((group) => group.items));
  readonly activeMatch = computed<ReaderSearchMatch | null>(() => {
    const key = this.activeKey();
    return key ? this.matches().find((match) => readerLocatorKey(match.locator) === key) ?? null : null;
  });
  readonly hasActiveSearch = computed(() => this.status() !== 'idle' || this.query().trim().length > 0);

  private options: ReaderSearchSessionOptions | null = null;
  private timer: ReturnType<typeof setTimeout> | null = null;
  private abort: AbortController | null = null;
  private runId = 0;

  constructor() {
    this.destroyRef.onDestroy(() => {
      this.cancelRun();
      if (this.timer !== null) {
        clearTimeout(this.timer);
        this.timer = null;
      }
    });
  }

  init(options: ReaderSearchSessionOptions): void {
    this.options = options;
  }

  /** Открывает дровер и просит компонент сфокусировать поле поиска. */
  openSearch(): void {
    if (!this.options?.engine()) {
      return;
    }
    this.open.set(true);
    this.focusTick.update((tick) => tick + 1);
  }

  /** Закрывает дровер, сохраняя активный поиск и подсветку (после перехода). */
  closeDrawer(): void {
    this.open.set(false);
  }

  /** Явное закрытие поиска: отмена, сброс результатов и подсветки. */
  clear(): void {
    this.cancelRun();
    this.clearTimer();
    this.open.set(false);
    this.query.set('');
    this.groups.set([]);
    this.activeKey.set(null);
    this.status.set('idle');
    this.error.set(null);
    this.progress.set({ scanned: 0, total: 0 });
    this.options?.engine()?.clearHighlights();
  }

  setQuery(query: string): void {
    this.query.set(query);
    this.schedule(SEARCH_DEBOUNCE_MS);
  }

  updateSettings(patch: Partial<ReaderSearchSettings>): void {
    const current = this.settings();
    const next = { ...current, ...patch };
    if (
      next.mode === current.mode &&
      next.scope === current.scope &&
      next.matchCase === current.matchCase &&
      next.matchWholeWords === current.matchWholeWords &&
      next.matchDiacritics === current.matchDiacritics
    ) {
      return;
    }
    this.settings.set(next);
    this.schedule(0);
  }

  /** Клик по результату в дровере: переход к месту и закрытие дровера. */
  selectMatch(match: ReaderSearchMatch): void {
    this.open.set(false);
    this.goToMatch(match);
  }

  /** Следующее совпадение (по кругу); при отсутствии текущего — первое. */
  next(): void {
    this.step(1);
  }

  /** Предыдущее совпадение (по кругу); при отсутствии текущего — последнее. */
  prev(): void {
    this.step(-1);
  }

  private step(direction: 1 | -1): void {
    const list = this.matches();
    if (!list.length) {
      return;
    }
    const key = this.activeKey();
    const currentIndex = key ? list.findIndex((match) => readerLocatorKey(match.locator) === key) : -1;
    let nextIndex: number;
    if (currentIndex < 0) {
      nextIndex = direction > 0 ? 0 : list.length - 1;
    } else {
      nextIndex = (currentIndex + direction + list.length) % list.length;
    }
    this.goToMatch(list[nextIndex]);
  }

  private goToMatch(match: ReaderSearchMatch): void {
    this.activeKey.set(readerLocatorKey(match.locator));
    this.options?.engine()?.setActiveMatch(match.locator);
    this.options?.goTo(match.locator);
  }

  private schedule(debounceMs: number): void {
    this.cancelRun();
    this.clearTimer();
    this.activeKey.set(null);
    this.groups.set([]);
    this.error.set(null);
    this.progress.set({ scanned: 0, total: 0 });
    this.options?.engine()?.clearHighlights();
    const query = this.query();
    if (!this.options?.engine() || !query.trim()) {
      this.status.set('idle');
      return;
    }
    this.status.set('searching');
    if (debounceMs <= 0) {
      void this.run();
      return;
    }
    this.timer = setTimeout(() => {
      this.timer = null;
      void this.run();
    }, debounceMs);
  }

  private async run(): Promise<void> {
    const engine = this.options?.engine();
    const query = this.query();
    if (!engine || !query.trim()) {
      return;
    }
    this.cancelRun();
    const runId = ++this.runId;
    const abort = new AbortController();
    this.abort = abort;
    const settings = this.settings();
    const sectionIndex = settings.scope === 'section' ? this.options?.currentSectionIndex() ?? null : null;
    this.status.set('searching');
    try {
      const events = engine.search(
        {
          query,
          ...settings,
          sectionIndex,
          locale: this.languageService.current()
        },
        abort.signal
      );
      for await (const event of events) {
        if (runId !== this.runId || abort.signal.aborted) {
          return;
        }
        if (event.type === 'progress') {
          this.progress.set({ scanned: event.scanned, total: event.total });
        } else if (event.type === 'matches') {
          this.addMatches(event);
        }
      }
      if (runId !== this.runId || abort.signal.aborted) {
        return;
      }
      this.status.set(this.total() > 0 ? 'done' : 'empty');
    } catch (error) {
      if (runId !== this.runId || abort.signal.aborted) {
        return;
      }
      if (error instanceof ReaderSearchError) {
        this.error.set(error.code);
      } else {
        console.error('reader: поиск по книге завершился ошибкой', error);
        this.error.set('search-failed');
      }
      this.status.set('error');
    } finally {
      if (this.abort === abort) {
        this.abort = null;
      }
    }
  }

  private addMatches(event: ReaderSearchMatchesEvent): void {
    const group: ReaderSearchGroup = {
      key: `section-${event.sectionIndex}`,
      sectionIndex: event.sectionIndex,
      label: event.label,
      items: event.items
    };
    this.groups.update((groups) => {
      const existing = groups.findIndex((item) => item.sectionIndex === event.sectionIndex);
      if (existing >= 0) {
        const copy = [...groups];
        copy[existing] = group;
        return copy;
      }
      return [...groups, group].sort((a, b) => a.sectionIndex - b.sectionIndex);
    });
  }

  private cancelRun(): void {
    this.runId += 1;
    if (this.abort) {
      this.abort.abort();
      this.abort = null;
    }
  }

  private clearTimer(): void {
    if (this.timer !== null) {
      clearTimeout(this.timer);
      this.timer = null;
    }
  }
}
