import { NgTemplateOutlet } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  effect,
  inject,
  signal,
  viewChild
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { Subscription } from 'rxjs';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzBadgeComponent } from 'ng-zorro-antd/badge';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputNumberComponent } from 'ng-zorro-antd/input-number';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzModalModule } from 'ng-zorro-antd/modal';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzSpinComponent } from 'ng-zorro-antd/spin';

import { SearchService } from '@app/api/generated/services/SearchService';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import type { catalog_PublicationPage } from '@app/api/generated/models/catalog_PublicationPage';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { DeviceService } from '@app/services/device/device.service';
import { GenreDictionary } from '@app/services/genres/genre-dictionary';
import { LanguageService } from '@app/services/i18n/language.service';
import { NetworkStatus } from '@app/services/network-status.service';
import { CoverLoader } from '@app/ui/cover/cover-loader';
import { FilterChipItem, FilterChips } from '@app/ui/filter-chips/filter-chips';
import { NumberInput } from '@app/ui/number-input/number-input';
import { PublicationCard } from '@app/ui/publication-card/publication-card';
import { SearchInput } from '@app/ui/search-input/search-input';
import { Select } from '@app/ui/select/select';
import { SuggestInput } from '@app/ui/suggest-input/suggest-input';
import { CatalogFacetValues } from '../../catalog-facet-values';
import {
  OfflineSearchResult,
  offlineAuthorNames,
  offlineFilterResetPatch,
  offlineGenreCodes,
  offlineLanguageCodes,
  searchOfflineCatalog
} from '../../catalog-offline';
import { CatalogPrefs, QuickFilterKey } from '../../catalog-prefs';
import { activeFilterChips, parseCatalogQuery, CatalogQuery, FilterChipKey } from '../../catalog-query';
import { GenreSelect } from '../../genre-select/genre-select';
import { languageName } from '../../language-names';

const PAGE_SIZE = 24;

/** Запас защитника ленты: догружаем, когда до низа списка осталось меньше. */
const SENTINEL_ROOT_MARGIN_PX = 600;

const SORT_OPTIONS = [
  { value: 'relevance:desc', labelKey: 'catalog.sort.relevance' },
  { value: 'title:asc', labelKey: 'catalog.sort.titleAsc' },
  { value: 'title:desc', labelKey: 'catalog.sort.titleDesc' },
  { value: 'createdAt:desc', labelKey: 'catalog.sort.newest' },
  { value: 'createdAt:asc', labelKey: 'catalog.sort.oldest' }
] as const;

/** Опции настройки панели: все фильтры, которые можно вынести рядом с поиском. */
const QUICK_OPTIONS: ReadonlyArray<{ key: QuickFilterKey; labelKey: string }> = [
  { key: 'library', labelKey: 'filter.library' },
  { key: 'format', labelKey: 'filter.format' },
  { key: 'availability', labelKey: 'filter.availability' },
  { key: 'language', labelKey: 'filter.language' },
  { key: 'author', labelKey: 'filter.author' },
  { key: 'series', labelKey: 'filter.series' },
  { key: 'genre', labelKey: 'filter.genre' },
  { key: 'keyword', labelKey: 'filter.keyword' },
  { key: 'isbn', labelKey: 'filter.isbn' },
  { key: 'year', labelKey: 'filter.year' },
  { key: 'rating', labelKey: 'filter.ratingMin' },
  { key: 'hideDuplicates', labelKey: 'catalog.hideDuplicates' },
  { key: 'hideRead', labelKey: 'filter.hideRead' }
];

type CatalogError = 'search' | 'load' | '';

/**
 * Сообщение бэкенда из тела ошибки (формат {error: "..."} у 400-х валидации
 * фильтров). Сгенерированный клиент отдаёт тело то строкой, то объектом —
// пробуем оба.
 */
function backendErrorMessage(err: unknown): string | null {
  const body = (err as { error?: unknown } | null)?.error;
  if (typeof body === 'string') {
    try {
      return (JSON.parse(body) as { error?: string }).error ?? body;
    } catch {
      return body;
    }
  }
  if (body && typeof body === 'object') {
    return (body as { error?: string }).error ?? null;
  }
  return null;
}

@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-catalog',
  imports: [
    FormsModule,
    NgTemplateOutlet,
    RouterLink,
    TranslocoPipe,
    NzAlertComponent,
    NzBadgeComponent,
    NzButtonComponent,
    NzCheckboxComponent,
    NzDrawerModule,
    NzEmptyComponent,
    NzIconDirective,
    NzInputNumberComponent,
    NzModalModule,
    NzSelectComponent,
    NzOptionComponent,
    NzSpinComponent,
    FilterChips,
    GenreSelect,
    NumberInput,
    PublicationCard,
    SearchInput,
    Select,
    SuggestInput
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
  private readonly prefs = inject(CatalogPrefs);
  private readonly device = inject(DeviceService);
  private readonly message = inject(NzMessageService);
  private readonly network = inject(NetworkStatus);
  private readonly downloads = inject(DownloadManager);

  protected readonly online = this.network.online;
  protected readonly offline = computed(() => !this.online());
  /** Первичное чтение манифестов загрузок из IndexedDB завершено. */
  protected readonly offlineReady = signal(false);
  private readonly downloadedDocs = this.downloads.items;
  private wasOffline = !this.online();

  protected readonly query = signal<CatalogQuery>(parseCatalogQuery(this.route.snapshot.queryParamMap));
  protected readonly page = signal<catalog_PublicationPage | null>(null);
  protected readonly loading = signal(true);
  protected readonly error = signal<CatalogError>('');
  protected readonly sortOptions = SORT_OPTIONS;

  protected readonly genreNodes = computed(() =>
    this.genres.nodesPresent(this.offline() ? offlineGenreCodes(this.downloadedDocs()) : this.genreCodes())
  );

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
    const codes = this.offline() ? offlineLanguageCodes(this.downloadedDocs()) : this.languageCodes();
    return codes.map((code) => ({ code, label: languageName(names, code, locale) }));
  });

  /** Локальные подсказки автора из скачанных книг (офлайн). */
  protected readonly offlineAuthors = computed(() => offlineAuthorNames(this.downloadedDocs()));
  protected readonly hasDownloaded = computed(() =>
    this.downloadedDocs().some((doc) => doc.state === 'ready')
  );

  /** Порция накопления бесконечной ленты в офлайне (кратна PAGE_SIZE). */
  private readonly offlineLimit = signal(PAGE_SIZE);

  private readonly offlineResult = computed<OfflineSearchResult | null>(() => {
    if (!this.offline() || !this.offlineReady()) {
      return null;
    }
    const page = this.infinite() ? Math.max(1, Math.ceil(this.offlineLimit() / PAGE_SIZE)) : this.query().page;
    return searchOfflineCatalog(this.downloadedDocs(), this.query(), { page, pageSize: PAGE_SIZE });
  });

  protected readonly chips = computed<FilterChipItem[]>(() =>
    activeFilterChips(this.query()).map((chip) => {
      const item: FilterChipItem = {
        id: chip.id,
        // Дубликаты — единственный фильтр, чья подпись живёт не в filter.*.
        labelKey: chip.key === 'hideDuplicates' ? 'catalog.hideDuplicates' : `filter.${chip.key}`,
        value: this.chipValue(chip.key, chip.value)
      };
      if (chip.key === 'availability') {
        // Значение доступности локализуем через valueKey, а не сырую строку.
        item.valueKey = `catalog.availability.${chip.value}`;
      }
      return item;
    })
  );
  protected readonly sortValue = computed(() => `${this.query().sort}:${this.query().order}`);
  // nz-select «Рейтинг от» держит '' для «любого», в модели — 0.
  protected readonly anyRating = '';
  protected readonly ratingMinValue = computed(() => this.query().ratingMin || this.anyRating);
  protected readonly ratingMinOptions: readonly number[] = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10];
  protected readonly yearMinValue = computed(() => this.query().yearMin || null);
  protected readonly yearMaxValue = computed(() => this.query().yearMax || null);
  // Режим контрола года: точный год (yearMin === yearMax) или диапазон.
  protected readonly yearRangeMode = signal(false);
  // Точный год показываем только когда границы совпадают; разошедшийся
  // диапазон (старая ссылка) в exact-инпут не подставляем.
  protected readonly yearExactValue = computed(() => {
    const { yearMin, yearMax } = this.query();
    return yearMin > 0 && yearMin === yearMax ? yearMin : null;
  });

  // --- Настройка панели и режим листания (CatalogPrefs, localStorage) ---
  protected readonly quickOptions = QUICK_OPTIONS;
  protected readonly quickFilters = computed(() => this.prefs.quickFilters());
  protected readonly infinite = computed(() => this.prefs.infiniteScroll());
  protected readonly compactPanel = computed(() => this.prefs.compactPanel());
  /** Вид каталога: список широких карточек вместо сетки (настройка в профиле). */
  protected readonly listView = computed(() => this.prefs.listView());
  /** Телефон + компактная панель: сортировка — иконка-кнопка с модалкой. */
  protected readonly sortAsButton = computed(
    () => this.device.formFactor === 'mobile' && this.compactPanel()
  );
  protected readonly sortOpen = signal(false);
  protected readonly filtersOpen = signal(false);
  protected readonly panelOpen = signal(false);

  /** Показанные карточки: офлайн — локальный поиск по загрузкам, иначе ответ сервера. */
  protected readonly items = computed<catalog_Publication[]>(() => {
    if (this.offline()) {
      return this.offlineResult()?.items ?? [];
    }
    return this.infinite() ? this.accumulated() : (this.page()?.items ?? []);
  });
  protected readonly hasMore = computed(() =>
    this.offline() ? (this.offlineResult()?.hasMore ?? false) : (this.page()?.hasMore ?? false)
  );
  protected readonly loadingMore = signal(false);
  protected readonly moreError = signal(false);
  private readonly accumulated = signal<catalog_Publication[]>([]);

  private activeRequest?: Subscription;
  private lastLoadedPage = 1;

  // Кэш курсоров последовательного листания: номер страницы → cursor из
  // nextCursor предыдущей. OFFSET-пагинация деградирует линейно с номером
  // страницы (Bleve собирает и сортирует offset+size хитов), keyset-курсор
  // отдаёт страницу за постоянное время. Произвольный переход по номеру
  // (клик по пагинатору) идёт через OFFSET один раз, дальше — по курсорам.
  private pageCursors = new Map<number, string>();
  private cursorsQueryKey = '';

  /** Сентинел бесконечной ленты: пересечение с вьюпортом догружает порцию. */
  private readonly sentinel = viewChild<ElementRef<HTMLElement>>('sentinel');

  /** Сентинел над тулбаром: его уход вверх = тулбар «прилип», нужна тень. */
  private readonly toolbarSentinel = viewChild<ElementRef<HTMLElement>>('toolbarSentinel');
  protected readonly toolbarStuck = signal(false);

  constructor() {
    void this.downloads.ready().then(() => this.offlineReady.set(true));

    // Диапазон включаем сразу, если в URL пришли разные границы года.
    const initial = this.query();
    this.yearRangeMode.set(initial.yearMin > 0 && initial.yearMax > 0 && initial.yearMin !== initial.yearMax);

    this.route.queryParamMap.pipe(takeUntilDestroyed()).subscribe((params) => {
      const query = parseCatalogQuery(params);
      const queryKey = JSON.stringify({ ...query, page: 0 });
      if (queryKey !== this.cursorsQueryKey) {
        this.pageCursors.clear();
        this.cursorsQueryKey = queryKey;
      }
      this.query.set(query);
      if (this.offline() && this.resetOfflineFilters(query)) {
        return;
      }
      this.offlineLimit.set(PAGE_SIZE);
      this.load(query);
    });

    // Переход в офлайн: сбрасываем неприменимые фильтры и считаем локально.
    // Возврат сети после офлайна: загружаем серверную выдачу текущего запроса.
    effect(() => {
      const online = this.online();
      if (!online) {
        this.offlineLimit.set(PAGE_SIZE);
        if (!this.resetOfflineFilters(this.query())) {
          this.load(this.query());
        }
      } else if (this.wasOffline) {
        this.load(this.query());
      }
      this.wasOffline = !online;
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

    // Бесконечная лента: пока режим включён, сентинел подгружает следующую
    // порцию при приближении к нижней кромке списка.
    effect((onCleanup) => {
      if (!this.infinite()) {
        return;
      }
      const el = this.sentinel()?.nativeElement;
      if (!el || typeof IntersectionObserver === 'undefined') {
        return;
      }
      const observer = new IntersectionObserver(
        (entries) => {
          if (entries.some((entry) => entry.isIntersecting)) {
            this.loadMore();
          }
        },
        { rootMargin: `${SENTINEL_ROOT_MARGIN_PX}px` }
      );
      observer.observe(el);
      onCleanup(() => observer.disconnect());
    });

    // Страховка IntersectionObserver: он стреляет только на СМЕНЕ пересечения.
    // Защитник рендерится во время первой загрузки и стартовый колбэк
    // наблюдателя может проглотить loading() в guard loadMore; если после
    // отрисовки порции защитник остался в зоне видимости (высокий экран,
    // короткая выдача), повторного события не будет и лента «застрянет».
    // Поэтому при каждом завершении загрузки проверяем позицию вручную.
    effect((onCleanup) => {
      if (!this.infinite() || this.loading() || this.loadingMore() || this.moreError() || !this.hasMore()) {
        return;
      }
      const el = this.sentinel()?.nativeElement;
      if (!el || typeof IntersectionObserver === 'undefined') {
        return;
      }
      // Порция уже в signals, но DOM мог ещё не переложиться — меряем на
      // следующем кадре, когда браузер посчитает layout.
      const frame = requestAnimationFrame(() => {
        if (el.getBoundingClientRect().top <= window.innerHeight + SENTINEL_ROOT_MARGIN_PX) {
          this.loadMore();
        }
      });
      onCleanup(() => cancelAnimationFrame(frame));
    });

    // Тень/рамка тулбара — только в «прилипшем» состоянии: сентинел над
    // тулбаром ушёл из вьюпорта вверх.
    effect((onCleanup) => {
      const el = this.toolbarSentinel()?.nativeElement;
      if (!el || typeof IntersectionObserver === 'undefined') {
        return;
      }
      const observer = new IntersectionObserver((entries) => {
        this.toolbarStuck.set(!entries.some((entry) => entry.isIntersecting));
      });
      observer.observe(el);
      onCleanup(() => observer.disconnect());
    });
  }

  /** Подпись чипса фильтра: id библиотеки и коды языков/жанров показываем по-человечески. */
  private chipValue(key: FilterChipKey, value: string): string {
    if (key === 'library') {
      return this.libraries().find((library) => library.id === value)?.name ?? value;
    }
    if (key === 'genre') {
      return this.genres.name(value);
    }
    if (key === 'language') {
      return languageName(this.languageDisplay(), value, this.language.current());
    }
    return value;
  }

  protected updateParams(
    patch: Record<string, string | number | boolean | string[] | null>,
    replaceUrl = false
  ): void {
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: patch,
      queryParamsHandling: 'merge',
      replaceUrl
    });
  }

  /**
   * В офлайне сбрасывает из URL фильтры, которые нельзя применить к локальным
   * манифестам, и номер страницы (он мог указывать за пределы скачанного списка).
   * Возвращает true, если навигация инициирована.
   */
  private resetOfflineFilters(query: CatalogQuery): boolean {
    if (this.online()) {
      return false;
    }
    const patch = offlineFilterResetPatch(query);
    if (!patch && query.page <= 1) {
      return false;
    }
    this.updateParams({ ...(patch ?? {}), page: null }, true);
    return true;
  }

  /** Обновляет списочный query-параметр: пустой список удаляет параметр. */
  private updateListParam(key: string, values: string[], current: string[]): void {
    if (values.length === current.length && values.every((value, index) => value === current[index])) {
      return;
    }
    this.updateParams({ [key]: values.length ? values : null, page: null });
  }

  protected onQuickToggle(key: QuickFilterKey, checked: boolean): void {
    this.prefs.toggleQuickFilter(key, checked);
  }

  protected onCompactToggle(checked: boolean): void {
    this.prefs.setCompactPanel(checked);
  }

  /** Режим листания (чекбокс в настройках панели); в ленте номер страницы из URL не используется. */
  protected onInfiniteChange(checked: boolean): void {
    this.prefs.setInfiniteScroll(checked);
    if (checked && this.query().page > 1) {
      this.updateParams({ page: null });
    }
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

  /** Выбор сортировки в модалке (телефон + компактная панель). */
  protected onSortPick(value: string): void {
    this.sortOpen.set(false);
    if (value !== this.sortValue()) {
      this.onSortChange(value);
    }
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

  // Точный год: обе границы диапазона ставим в одно значение (backend
  // принимает yearMin === yearMax), пустой ввод снимает фильтр целиком.
  protected onExactYearChange(value: number | null): void {
    const year = value ?? 0;
    const query = this.query();
    if (year === query.yearMin && year === query.yearMax) {
      return;
    }
    this.updateParams({ yearMin: year > 0 ? year : null, yearMax: year > 0 ? year : null, page: null });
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

  protected onHideReadChange(checked: boolean): void {
    this.updateParams({ hideRead: checked ? true : null, page: null });
  }

  /** Сброс всех фильтров дровера разом; поиск (q) и сортировка не фильтры — не трогаем. */
  protected resetAllFilters(): void {
    this.updateParams({
      libraryId: null,
      format: null,
      availability: null,
      language: null,
      author: null,
      series: null,
      genre: null,
      keyword: null,
      isbn: null,
      yearMin: null,
      yearMax: null,
      ratingMin: null,
      hideDuplicates: null,
      hideRead: null,
      page: null
    });
  }

  protected removeChip(id: string): void {
    // Точный год — чипс без значения, но снимает обе границы диапазона.
    if (id === 'year') {
      this.updateParams({ yearMin: null, yearMax: null, page: null });
      return;
    }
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
      library: this.query().libraryIds,
      format: this.query().formats,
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

  /** Догрузка следующей порции в режиме бесконечной ленты. */
  protected loadMore(): void {
    if (!this.infinite() || this.loading() || this.loadingMore() || !this.hasMore()) {
      return;
    }
    if (this.offline()) {
      this.offlineLimit.update((limit) => limit + PAGE_SIZE);
      return;
    }
    const query = this.query();
    const nextPage = this.lastLoadedPage + 1;
    const cursor = this.pageCursors.get(nextPage);
    this.loadingMore.set(true);
    this.moreError.set(false);
    this.searchService
      .getApiV1SearchPublications({
        ...this.buildFilters(query),
        page: cursor ? undefined : nextPage,
        cursor: cursor || undefined,
        query: query.q || undefined,
        hideDuplicates: query.hideDuplicates || undefined,
        hideRead: query.hideRead || undefined
      })
      .subscribe({
        next: (page) => {
          if (page.nextCursor) {
            this.pageCursors.set(nextPage + 1, page.nextCursor);
          }
          this.lastLoadedPage = nextPage;
          this.page.set(page);
          this.accumulated.update((items) => [...items, ...(page.items ?? [])]);
          this.loadingMore.set(false);
        },
        error: (err) => {
          // Список на экране оставляем как есть — под ним кнопка повтора.
          const backendMessage = backendErrorMessage(err);
          if (backendMessage) {
            this.message.warning(backendMessage);
          }
          this.loadingMore.set(false);
          this.moreError.set(true);
        }
      });
  }

  // API принимает фильтры-списки (повтор параметра, OR внутри группы).
  private buildFilters(query: CatalogQuery) {
    const list = (values: string[]): string[] | undefined => (values.length ? values : undefined);
    return {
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
  }

  private load(query: CatalogQuery): void {
    this.activeRequest?.unsubscribe();
    if (!this.online()) {
      // Без сети серверный каталог не запрашиваем — выдача считается локально
      // по манифестам загрузок в offlineResult.
      this.coverLoader.cancelPending();
      this.loading.set(false);
      this.loadingMore.set(false);
      this.moreError.set(false);
      this.error.set('');
      return;
    }
    // Карточки прежней страницы остаются в DOM до прихода новых данных:
    // гасим их загрузки обложек, чтобы не качать впустую и не держать
    // соединения браузера.
    this.coverLoader.cancelPending();
    this.loading.set(true);
    this.loadingMore.set(false);
    this.moreError.set(false);
    this.error.set('');

    // Каталог всегда идёт через поисковый endpoint: Bleve быстро обрабатывает
    // фильтры и сортировки, а чистый browse backend сам отдаёт в SQLite
    // (isBrowseQuery). /api/v1/libraries/publications — админский endpoint,
    // фильтры там могут выполняться десятки секунд.
    //
    // В режиме ленты номер страницы из URL игнорируем: накопление всегда
    // начинается с первой порции, дальше листаем по курсорам.
    const pageNumber = this.infinite() ? 1 : query.page;
    const cursor = this.pageCursors.get(pageNumber);
    this.activeRequest = this.searchService
      .getApiV1SearchPublications({
        ...this.buildFilters(query),
        // page и cursor несовместимы (API отклоняет их вместе): с известным
        // курсором номер страницы не отправляем.
        page: cursor ? undefined : pageNumber,
        cursor: cursor || undefined,
        query: query.q || undefined,
        hideDuplicates: query.hideDuplicates || undefined,
        hideRead: query.hideRead || undefined
      })
      .subscribe({
        next: (page) => {
          if (page.nextCursor) {
            this.pageCursors.set(pageNumber + 1, page.nextCursor);
          }
          this.lastLoadedPage = pageNumber;
          this.page.set(page);
          this.accumulated.set(page.items ?? []);
          this.loading.set(false);
        },
        error: (err) => {
          this.loading.set(false);
          // 400 валидации фильтров (лимиты значений и т.п.): показываем
          // сообщение бэкенда тостом, прежнюю выдачу оставляем на месте.
          const backendMessage = backendErrorMessage(err);
          if (backendMessage) {
            this.message.warning(backendMessage);
            return;
          }
          this.page.set(null);
          this.accumulated.set([]);
          this.error.set(query.q ? 'search' : 'load');
        }
      });
  }
}
