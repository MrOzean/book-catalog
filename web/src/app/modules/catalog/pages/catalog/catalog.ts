import { ChangeDetectionStrategy, Component, computed, effect, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router } from '@angular/router';
import { Subscription } from 'rxjs';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzInputNumberComponent } from 'ng-zorro-antd/input-number';
import { NzPaginationComponent } from 'ng-zorro-antd/pagination';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTreeSelectComponent } from 'ng-zorro-antd/tree-select';

import { SearchService } from '@app/api/generated/services/SearchService';import type { catalog_PublicationPage } from '@app/api/generated/models/catalog_PublicationPage';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { LanguageService } from '@app/services/i18n/language.service';
import { CoverLoader } from '@app/ui/cover/cover-loader';
import { FilterChipItem, FilterChips } from '@app/ui/filter-chips/filter-chips';
import { PublicationCard } from '@app/ui/publication-card/publication-card';
import { SearchInput } from '@app/ui/search-input/search-input';
import { SuggestInput } from '@app/ui/suggest-input/suggest-input';
import { CatalogFacetValues } from '../../catalog-facet-values';
import { activeFilterChips, parseCatalogQuery, CatalogQuery, FilterChipKey } from '../../catalog-query';
import { GenreDictionary } from '../../genre-dictionary';
import { languageName } from '../../language-names';

const PAGE_SIZE = 24;

const SORT_OPTIONS = [
  { value: 'relevance:desc', labelKey: 'catalog.sort.relevance' },
  { value: 'title:asc', labelKey: 'catalog.sort.titleAsc' },
  { value: 'title:desc', labelKey: 'catalog.sort.titleDesc' },
  { value: 'createdAt:desc', labelKey: 'catalog.sort.newest' },
  { value: 'createdAt:asc', labelKey: 'catalog.sort.oldest' }
] as const;

type CatalogError = 'search' | 'load' | '';

@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-catalog',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzAlertComponent,
    NzCheckboxComponent,
    NzEmptyComponent,
    NzInputNumberComponent,
    NzPaginationComponent,
    NzSelectComponent,
    NzOptionComponent,
    NzSpinComponent,
    FilterChips,
    PublicationCard,
    SearchInput,
    SuggestInput,
    NzTreeSelectComponent
  ],
  templateUrl: './catalog.html',
  styleUrl: './catalog.scss'
})
export class CatalogPage {
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly searchService = inject(SearchService);
  private readonly coverLoader = inject(CoverLoader);
  private readonly language = inject(LanguageService);
  private readonly facetValues = inject(CatalogFacetValues);
  private readonly genres = inject(GenreDictionary);

  protected readonly query = signal<CatalogQuery>(parseCatalogQuery(this.route.snapshot.queryParamMap));
  protected readonly page = signal<catalog_PublicationPage | null>(null);
  protected readonly loading = signal(true);
  protected readonly error = signal<CatalogError>('');
  protected readonly sortOptions = SORT_OPTIONS;

  protected readonly genreNodes = computed(() => this.genres.nodesPresent(this.genreCodes()));

  /** Библиотеки для фильтра. */
  protected readonly libraries = signal<catalog_Library[]>([]);

  /**
   * Библиотека для скоупа подсказок и фасеток: API фильтров принимает один
   * libraryId, поэтому скоупим только при выборе ровно одной библиотеки.
   */
  protected readonly facetLibraryId = computed(() =>
    this.query().libraryIds.length === 1 ? this.query().libraryIds[0] : ''
  );

  /** Коды языков, присутствующих в каталоге (маленький запрос к фасеткам). */
  protected readonly languageCodes = signal<string[]>([]);

  /**
   * Коды жанров каталога: null — список ещё грузится (дерево показываем
   * целиком), Set — дерево обрезается до существующих жанров.
   */
  protected readonly genreCodes = signal<Set<string> | null>(null);

  // Человеческие названия языков из Intl.DisplayNames — локальный массив
  // кодов (~800 языков) в UI не тащим, браузер это умеет сам.
  private readonly languageDisplay = computed<Intl.DisplayNames | null>(() => {
    try {
      return new Intl.DisplayNames([this.language.current()], { type: 'language' });
    } catch {
      return null;
    }
  });

  // Порядок — по популярности из фасетки (backend сортирует по числу книг):
  // основные языки библиотеки сверху, алфавитная пересортировка их хоронила.
  protected readonly languageOptions = computed(() => {
    const names = this.languageDisplay();
    const locale = this.language.current();
    return this.languageCodes().map((code) => ({ code, label: languageName(names, code, locale) }));
  });

  protected readonly chips = computed<FilterChipItem[]>(() =>
    activeFilterChips(this.query()).map((chip) => ({
      id: chip.id,
      labelKey: `filter.${chip.key}`,
      value: this.chipValue(chip.key, chip.value)
    }))
  );
  protected readonly sortValue = computed(() => `${this.query().sort}:${this.query().order}`);
  // nz-select «Рейтинг от» держит '' для «любого», в модели — 0.
  protected readonly anyRating = '';
  protected readonly ratingMinValue = computed(() => this.query().ratingMin || this.anyRating);
  protected readonly ratingMinOptions: readonly number[] = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10];
  protected readonly yearMinValue = computed(() => this.query().yearMin || null);
  protected readonly yearMaxValue = computed(() => this.query().yearMax || null);
  protected readonly pageSize = PAGE_SIZE;

  // API не возвращает общее число записей, только hasMore — имитируем total
  // для nz-pagination. Номер страницы берём из URL: в курсорном режиме
  // backend не знает номера запрошенной страницы.
  protected readonly total = computed(() => {
    const page = this.page();
    if (!page) {
      return 0;
    }
    const current = this.query().page;
    const items = page.items?.length ?? 0;
    return page.hasMore ? current * PAGE_SIZE + 1 : (current - 1) * PAGE_SIZE + items;
  });

  private activeRequest?: Subscription;

  // Кэш курсоров последовательного листания: номер страницы → cursor из
  // nextCursor предыдущей. OFFSET-пагинация деградирует линейно с номером
  // страницы (Bleve собирает и сортирует offset+size хитов), keyset-курсор
  // отдаёт страницу за постоянное время. Произвольный переход по номеру
  // (клик по пагинатору) идёт через OFFSET один раз, дальше — по курсорам.
  private pageCursors = new Map<number, string>();
  private cursorsQueryKey = '';

  constructor() {
    this.route.queryParamMap.pipe(takeUntilDestroyed()).subscribe((params) => {
      const query = parseCatalogQuery(params);
      const queryKey = JSON.stringify({ ...query, page: 0 });
      if (queryKey !== this.cursorsQueryKey) {
        this.pageCursors.clear();
        this.cursorsQueryKey = queryKey;
      }
      this.query.set(query);
      this.load(query);
    });

    // Фасетки каталога (языки, жанры) грузим один раз на библиотеку —
    // запросы мелкие, кэш — в CatalogFacetValues.
    effect(() => {
      const libraryId = this.facetLibraryId();
      void this.facetValues.languages(libraryId).then((codes) => this.languageCodes.set(codes));
      void this.facetValues.genreCodes(libraryId).then((codes) => this.genreCodes.set(new Set(codes)));
    });

    // Список библиотек для фильтра — один раз на страницу.
    void this.facetValues.libraries().then((libraries) => this.libraries.set(libraries));
  }

  /** Подпись чипса фильтра: коды языков и жанров показываем по-человечески. */
  private chipValue(key: FilterChipKey, value: string): string {
    if (key === 'genre') {
      return this.genres.name(value);
    }
    if (key === 'language') {
      return languageName(this.languageDisplay(), value, this.language.current());
    }
    return value;
  }

  protected updateParams(patch: Record<string, string | number | boolean | string[] | null>): void {
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: patch,
      queryParamsHandling: 'merge'
    });
  }

  /** Обновляет списочный query-параметр: пустой список удаляет параметр. */
  private updateListParam(key: string, values: string[], current: string[]): void {
    if (values.length === current.length && values.every((value, index) => value === current[index])) {
      return;
    }
    this.updateParams({ [key]: values.length ? values : null, page: null });
  }

  protected onLibraryChange(values: string[]): void {
    this.updateListParam('libraryId', values, this.query().libraryIds);
  }

  protected onSearch(value: string): void {
    if (value.trim() !== this.query().q) {
      this.updateParams({ q: value.trim() || null, page: null });
    }
  }

  protected onSortChange(value: string): void {
    const [sort, order] = value.split(':');
    this.updateParams({ sort, order, page: null });
  }

  protected onFormatChange(values: string[]): void {
    this.updateListParam('format', values, this.query().formats);
  }

  protected onAvailabilityChange(value: string): void {
    this.updateParams({ availability: value || null, page: null });
  }

  protected onAuthorChange(values: string[]): void {
    this.updateListParam('author', values, this.query().authors);
  }

  protected onSeriesChange(values: string[]): void {
    this.updateListParam('series', values, this.query().series);
  }

  protected onLanguageChange(values: string[]): void {
    this.updateListParam('language', values, this.query().languages);
  }

  protected onKeywordChange(values: string[]): void {
    this.updateListParam('keyword', values, this.query().keywords);
  }

  protected onIsbnChange(values: string[]): void {
    this.updateListParam('isbn', values, this.query().isbns);
  }

  // Границы диапазона лет не должны инвертироваться: backend отклоняет
  // yearMin > yearMax с 400, поэтому сдвиг одной границы подтягивает другую.
  protected onYearMinChange(value: number | null): void {
    const yearMin = value ?? 0;
    if (yearMin === this.query().yearMin) {
      return;
    }
    const patch: Record<string, number | null> = { yearMin: yearMin > 0 ? yearMin : null, page: null };
    if (yearMin > 0 && this.query().yearMax > 0 && yearMin > this.query().yearMax) {
      patch['yearMax'] = yearMin;
    }
    this.updateParams(patch);
  }

  protected onYearMaxChange(value: number | null): void {
    const yearMax = value ?? 0;
    if (yearMax === this.query().yearMax) {
      return;
    }
    const patch: Record<string, number | null> = { yearMax: yearMax > 0 ? yearMax : null, page: null };
    if (yearMax > 0 && this.query().yearMin > 0 && yearMax < this.query().yearMin) {
      patch['yearMin'] = yearMax;
    }
    this.updateParams(patch);
  }

  protected onRatingMinChange(value: number | ''): void {
    const ratingMin = value === '' ? 0 : value;
    if (ratingMin !== this.query().ratingMin) {
      this.updateParams({ ratingMin: ratingMin > 0 ? ratingMin : null, page: null });
    }
  }

  protected onGenreChange(values: string[] | null): void {
    this.updateListParam('genre', values ?? [], this.query().genres);
  }

  protected onHideDuplicatesChange(checked: boolean): void {
    this.updateParams({ hideDuplicates: checked ? true : null, page: null });
  }

  protected removeChip(id: string): void {
    // Чипсы значений списочных фильтров имеют id «ключ:значение» — снимаем
    // одно значение из списка; остальные чипсы очищают свой параметр целиком.
    const separator = id.indexOf(':');
    if (separator < 0) {
      this.updateParams({ [id]: null, page: null });
      return;
    }
    const key = id.slice(0, separator);
    const value = id.slice(separator + 1);
    const lists: Record<string, string[]> = {
      author: this.query().authors,
      series: this.query().series,
      genre: this.query().genres,
      language: this.query().languages,
      keyword: this.query().keywords,
      isbn: this.query().isbns
    };
    const next = (lists[key] ?? []).filter((item) => item !== value);
    this.updateParams({ [key]: next.length ? next : null, page: null });
  }

  protected goToPage(page: number): void {
    if (page >= 1) {
      this.updateParams({ page: page > 1 ? page : null });
    }
  }

  private load(query: CatalogQuery): void {
    this.activeRequest?.unsubscribe();
    // Карточки прежней страницы остаются в DOM до прихода новых данных:
    // гасим их загрузки обложек, чтобы не качать впустую и не держать
    // соединения браузера.
    this.coverLoader.cancelPending();
    this.loading.set(true);
    this.error.set('');

    // API принимает фильтры-списки (повтор параметра, OR внутри группы).
    const list = (values: string[]): string[] | undefined => (values.length ? values : undefined);
    const filters = {
      libraryId: list(query.libraryIds),
      pageSize: PAGE_SIZE,
      format: list(query.formats),
      availability: (query.availability || undefined) as 'available' | 'missing' | undefined,
      language: list(query.languages),
      author: list(query.authors),
      series: list(query.series),
      genre: list(query.genres),
      keyword: list(query.keywords),
      isbn: list(query.isbns),
      yearMin: query.yearMin > 0 ? query.yearMin : undefined,
      yearMax: query.yearMax > 0 ? query.yearMax : undefined,
      ratingMin: query.ratingMin > 0 ? query.ratingMin : undefined,
      sort: query.sort,
      order: query.order
    };

    // Каталог всегда идёт через поисковый endpoint: Bleve быстро обрабатывает
    // фильтры и сортировки, а чистый browse backend сам отдаёт в SQLite
    // (isBrowseQuery). /api/v1/libraries/publications — админский endpoint,
    // фильтры там могут выполняться десятки секунд.
    const cursor = this.pageCursors.get(query.page);
    this.activeRequest = this.searchService
      .getApiV1SearchPublications({
        ...filters,
        // page и cursor несовместимы (API отклоняет их вместе): с известным
        // курсором номер страницы не отправляем.
        page: cursor ? undefined : query.page,
        cursor: cursor || undefined,
        query: query.q || undefined,
        hideDuplicates: query.hideDuplicates || undefined
      })
      .subscribe({
      next: (page) => {
        if (page.nextCursor) {
          this.pageCursors.set(query.page + 1, page.nextCursor);
        }
        this.page.set(page);
        this.loading.set(false);
      },
      error: () => {
        this.page.set(null);
        this.error.set(query.q ? 'search' : 'load');
        this.loading.set(false);
      }
    });
  }
}
