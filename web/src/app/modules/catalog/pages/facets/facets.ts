import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, ParamMap, Router, RouterLink } from '@angular/router';
import { Subscription } from 'rxjs';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzSpinComponent } from 'ng-zorro-antd/spin';

import { SearchService } from '@app/api/generated/services/SearchService';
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

  protected readonly facet: FacetKind = this.route.snapshot.data['facet'] ?? 'authors';
  protected readonly titleKey = `nav.${this.facet === 'authors' ? 'authors' : 'series'}`;
  protected readonly placeholderKey = `facet.${this.facet}.placeholder`;
  protected readonly alphabet = ALPHABET;
  protected readonly limit = LIMIT;

  protected readonly query = signal<FacetQuery>(parseFacetQuery(this.route.snapshot.queryParamMap));
  protected readonly items = signal<string[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);

  private activeRequest?: Subscription;

  constructor() {
    this.route.queryParamMap.pipe(takeUntilDestroyed()).subscribe((params) => {
      const query = parseFacetQuery(params);
      this.query.set(query);
      this.load(query);
    });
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
    this.loading.set(true);
    this.error.set(false);

    // Буква алфавита — prefix-запрос («А…»), свободный текст — подстрока.
    this.activeRequest = this.searchService
      .getApiV1SearchFilters({
        field: FACET_FIELDS[this.facet],
        query: query.q || query.letter || undefined,
        match: query.q ? 'contains' : query.letter ? 'prefix' : undefined,
        libraryId: query.libraryId || undefined,
        limit: LIMIT
      })
      .subscribe({
        next: (page) => {
          // Фасет отсортирован по популярности; для навигации удобнее алфавит.
          const items = [...(page.items ?? [])].sort((a, b) => a.localeCompare(b));
          this.items.set(items);
          this.loading.set(false);
        },
        error: () => {
          this.items.set([]);
          this.error.set(true);
          this.loading.set(false);
        }
      });
  }
}
