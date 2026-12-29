import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  effect,
  inject,
  signal
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, ParamMap, Router, RouterLink, convertToParamMap } from '@angular/router';
import { Subscription } from 'rxjs';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzSpinComponent } from 'ng-zorro-antd/spin';

import { SearchService } from '@app/api/generated/services/SearchService';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { LIBRARY_KIND_BOOKS } from '@app/services/library-kind';
import { NetworkStatus } from '@app/services/network-status.service';
import { ViewStateService, ViewStateSnapshot } from '@app/services/navigation/view-state.service';
import { ViewStateLocator } from '@app/services/navigation/view-state-locator';
import { SearchInput } from '@app/ui/search-input/search-input';

/** Фасеты каталога с отдельными страницами навигации. */
export type FacetKind = 'authors' | 'series';

const FACET_FIELDS = {
  authors: 'authors',
  series: 'series'
} as const;

const FILTER_PARAMS = {
  authors: 'author',
  series: 'series'
} as const;

/** Серверный максимум значений фасета (/api/v1/search/filters). */
const LIMIT = 100;

const ALPHABET = [
  ...'АБВГДЕЁЖЗИЙКЛМНОПРСТУФХЦЧШЩЭЮЯ',
  ...'ABCDEFGHIJKLMNOPQRSTUVWXYZ',
  ...'0123456789'
];

/** Состояние страницы фасета из query-параметров URL (постоянные ссылки). */
export interface FacetQuery {
  letter: string;
  q: string;
  libraryId: string;
}

export function parseFacetQuery(params: ParamMap): FacetQuery {
  const letter = params.get('letter') ?? '';
  return {
    letter: letter.length === 1 ? letter : '',
    q: params.get('q')?.trim() ?? '',
    libraryId: params.get('libraryId') ?? ''
  };
}

export function facetQueryToParams(query: FacetQuery): Record<string, string> {
  const params: Record<string, string> = {};
  if (query.letter) {
    params['letter'] = query.letter;
  }
  if (query.q) {
    params['q'] = query.q;
  }
  if (query.libraryId) {
    params['libraryId'] = query.libraryId;
  }
  return params;
}

/**
 * Алфавитная навигация по авторам и сериям (/catalog/authors, /catalog/series).
 * Буква — серверный prefix-поиск, строка поиска — подстрока; выбор значения
 * ведёт в каталог с применённым фильтром.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-facets',
  imports: [RouterLink, TranslocoPipe, NzAlertComponent, NzEmptyComponent, NzSpinComponent, SearchInput],
  templateUrl: './facets.html',
  styleUrl: './facets.scss'
})
export class FacetsPage {
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly searchService = inject(SearchService);
  private readonly network = inject(NetworkStatus);
  private readonly downloads = inject(DownloadManager);
  private readonly viewState = inject(ViewStateService);

  protected readonly facet: FacetKind = this.route.snapshot.data['facet'] ?? 'authors';
  protected readonly placeholderKey = `facet.${this.facet}.placeholder`;
  protected readonly alphabet = ALPHABET;
  protected readonly limit = LIMIT;

  protected readonly online = this.network.online;
  protected readonly query = signal<FacetQuery>(parseFacetQuery((this.route.snapshot?.queryParamMap ?? convertToParamMap({}))));
  protected readonly items = signal<string[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);

  private activeRequest?: Subscription;
  private readonly locator: ViewStateLocator<FacetQuery>;

  private get stateKey(): string {
    return `facets:${this.facet}`;
  }

  constructor() {
    void this.downloads.ready();

    this.locator = new ViewStateLocator<FacetQuery>(this.viewState, this.route, this.router, {
      key: this.stateKey,
      parse: parseFacetQuery,
      toParams: facetQueryToParams
    });
    const restoredQuery = this.locator.restoredQuery;
    if (restoredQuery) {
      this.query.set(restoredQuery);
    }

    this.locator
      .query$()
      .pipe(takeUntilDestroyed())
      .subscribe((query) => {
        this.query.set(query);
        this.saveState();
      });

    // Загружаем список при старте, смене фильтров и возврате сети.
    effect(() => {
      this.online();
      this.load(this.query());
    });

    const cleanupScroll = this.viewState.trackScroll(this.stateKey, () => this.savedSnapshot());
    inject(DestroyRef).onDestroy(() => {
      cleanupScroll();
      this.saveState();
      this.locator.cancelScrollRestore();
    });
  }

  private savedSnapshot(): ViewStateSnapshot | null {
    return this.locator.snapshot(this.query());
  }

  private saveState(): void {
    if (!this.locator.enabled) {
      return;
    }
    this.locator.save(this.query());
  }

  protected updateParams(patch: Record<string, string | null>): void {
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: patch,
      queryParamsHandling: 'merge'
    });
  }

  protected onLetter(letter: string): void {
    if (letter !== this.query().letter || this.query().q) {
      this.updateParams({ letter: letter || null, q: null });
    }
  }

  protected onSearch(value: string): void {
    if (value.trim() !== this.query().q) {
      this.updateParams({ q: value.trim() || null, letter: null });
    }
  }

  protected catalogParams(item: string): Record<string, string> {
    const params: Record<string, string> = { [FILTER_PARAMS[this.facet]]: item };
    const libraryId = this.query().libraryId;
    if (libraryId) {
      params['libraryId'] = libraryId;
    }
    return params;
  }

  private load(query: FacetQuery): void {
    this.activeRequest?.unsubscribe();
    this.error.set(false);

    if (!this.online()) {
      // Без сети бэк не дёргаем: авторов собираем из скачанных книг,
      // для серий локальных данных нет — страница покажет заглушку.
      this.loading.set(false);
      this.items.set(this.facet === 'authors' ? this.localAuthors(query) : []);
      this.locator.markReady();
      this.locator.finishScrollRestore();
      return;
    }

    this.loading.set(true);
    // Буква алфавита — prefix-запрос («А…»), свободный текст — подстрока.
    this.activeRequest = this.searchService
      .getApiV1SearchFilters({
        field: FACET_FIELDS[this.facet],
        query: query.q || query.letter || undefined,
        match: query.q ? 'contains' : query.letter ? 'prefix' : undefined,
        libraryId: query.libraryId || undefined,
        kind: LIBRARY_KIND_BOOKS,
        limit: LIMIT
      })
      .subscribe({
        next: (page) => {
          // Фасет отсортирован по популярности; для навигации удобнее алфавит.
          const items = [...(page.items ?? [])].sort((a, b) => a.localeCompare(b));
          this.items.set(items);
          this.loading.set(false);
          this.locator.markReady();
          this.locator.finishScrollRestore();
        },
        error: () => {
          if (!this.online()) {
            this.items.set([]);
            this.error.set(false);
          } else {
            this.items.set([]);
            this.error.set(true);
          }
          this.loading.set(false);
          this.locator.finishScrollRestore();
        }
      });
  }

  /** Авторы скачанных на устройство книг с локальным фильтром по букве/подстроке. */
  private localAuthors(query: FacetQuery): string[] {
    const letter = query.letter.toLowerCase();
    const needle = query.q.toLowerCase();
    const names = new Set<string>();
    for (const doc of this.downloads.items()) {
      for (const author of doc.authors) {
        const name = author.trim();
        if (!name) {
          continue;
        }
        const lower = name.toLowerCase();
        if (letter && !lower.startsWith(letter)) {
          continue;
        }
        if (needle && !lower.includes(needle)) {
          continue;
        }
        names.add(name);
      }
    }
    return [...names].sort((a, b) => a.localeCompare(b));
  }
}
