import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  signal,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { Subscription } from 'rxjs';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzMessageService } from 'ng-zorro-antd/message';

import { SearchService } from '@app/api/generated/services/SearchService';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import type { catalog_PublicationPage } from '@app/api/generated/models/catalog_PublicationPage';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { GenreDictionary } from '@app/services/genres/genre-dictionary';
import { LanguageService } from '@app/services/i18n/language.service';
import { NetworkStatus } from '@app/services/network-status.service';
import { CoverLoader } from '@app/ui/cover/cover-loader';
import { FilterChipItem, FilterChips } from '@app/ui/filter-chips/filter-chips';
import { CatalogFacetValues } from '../../catalog-facet-values';
import {
  OfflineSearchResult,
  offlineAuthorNames,
  offlineFilterResetPatch,
  offlineGenreCodes,
  offlineLanguageCodes,
  searchOfflineCatalog,
} from '../../catalog-offline';
import { CatalogPrefs } from '../../catalog-prefs';
import {
  CatalogParamsPatch,
  CatalogQuery,
  FilterChipKey,
  activeFilterChips,
  parseCatalogQuery,
  removeCatalogFilterChip,
} from '../../catalog-query';
import { CatalogFiltersDrawer } from '../../components/catalog-filters-drawer/catalog-filters-drawer';
import { CatalogPanelDrawer } from '../../components/catalog-panel-drawer/catalog-panel-drawer';
import { CatalogResults, CatalogError } from '../../components/catalog-results/catalog-results';
import { CatalogToolbar } from '../../components/catalog-toolbar/catalog-toolbar';
import { languageName } from '../../language-names';
import { CATALOG_PAGE_SIZE, backendErrorMessage, catalogSearchParams } from './catalog-search';

/** Страница каталога: URL, фасетки, серверная/офлайн-выдача и курсорная загрузка. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-catalog',
  imports: [
    TranslocoPipe,
    NzAlertComponent,
    FilterChips,
    CatalogToolbar,
    CatalogResults,
    CatalogFiltersDrawer,
    CatalogPanelDrawer,
  ],
  templateUrl: './catalog.html',
  styleUrl: './catalog.scss',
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
  private readonly message = inject(NzMessageService);
  private readonly network = inject(NetworkStatus);
  private readonly downloads = inject(DownloadManager);

  protected readonly online = this.network.online;
  protected readonly offline = computed(() => !this.online());
  /** Первичное чтение манифестов загрузок из IndexedDB завершено. */
  protected readonly offlineReady = signal(false);
  private readonly downloadedDocs = this.downloads.items;
  private wasOffline = !this.online();

  protected readonly query = signal<CatalogQuery>(
    parseCatalogQuery(this.route.snapshot.queryParamMap),
  );
  protected readonly page = signal<catalog_PublicationPage | null>(null);
  protected readonly loading = signal(true);
  protected readonly error = signal<CatalogError>('');

  protected readonly genreNodes = computed(() =>
    this.genres.nodesPresent(
      this.offline() ? offlineGenreCodes(this.downloadedDocs()) : this.genreCodes(),
    ),
  );

  /** Библиотеки для фильтра. */
  protected readonly libraries = signal<catalog_Library[]>([]);

  /**
   * Библиотека для скоупа подсказок и фасеток: API фильтров принимает один
   * libraryId, поэтому скоупим только при выборе ровно одной библиотеки.
   */
  protected readonly facetLibraryId = computed(() =>
    this.query().libraryIds.length === 1 ? this.query().libraryIds[0] : '',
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

  // Порядок — по популярности из фасетки (backend сортирует по числу книг).
  protected readonly languageOptions = computed(() => {
    const names = this.languageDisplay();
    const locale = this.language.current();
    const codes = this.offline()
      ? offlineLanguageCodes(this.downloadedDocs())
      : this.languageCodes();
    return codes.map((code) => ({ code, label: languageName(names, code, locale) }));
  });

  /** Локальные подсказки автора из скачанных книг (офлайн). */
  protected readonly offlineAuthors = computed(() => offlineAuthorNames(this.downloadedDocs()));
  protected readonly hasDownloaded = computed(() =>
    this.downloadedDocs().some((doc) => doc.state === 'ready'),
  );

  /** Порция накопления бесконечной ленты в офлайне (кратна CATALOG_PAGE_SIZE). */
  private readonly offlineLimit = signal(CATALOG_PAGE_SIZE);

  private readonly offlineResult = computed<OfflineSearchResult | null>(() => {
    if (!this.offline() || !this.offlineReady()) {
      return null;
    }
    const page = this.infinite()
      ? Math.max(1, Math.ceil(this.offlineLimit() / CATALOG_PAGE_SIZE))
      : this.query().page;
    return searchOfflineCatalog(this.downloadedDocs(), this.query(), {
      page,
      pageSize: CATALOG_PAGE_SIZE,
    });
  });

  protected readonly chips = computed<FilterChipItem[]>(() =>
    activeFilterChips(this.query()).map((chip) => {
      const item: FilterChipItem = {
        id: chip.id,
        // Дубликаты — единственный фильтр, чья подпись живёт не в filter.*.
        labelKey: chip.key === 'hideDuplicates' ? 'catalog.hideDuplicates' : `filter.${chip.key}`,
        value: this.chipValue(chip.key, chip.value),
      };
      if (chip.key === 'availability') {
        // Значение доступности локализуем через valueKey, а не сырую строку.
        item.valueKey = `catalog.availability.${chip.value}`;
      }
      return item;
    }),
  );

  protected readonly infinite = computed(() => this.prefs.infiniteScroll());
  /** Вид каталога: список широких карточек вместо сетки (настройка в профиле). */
  protected readonly listView = computed(() => this.prefs.listView());
  // Общий режим контрола года на тулбаре и в дровере.
  protected readonly yearRangeMode = signal(false);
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
    this.offline() ? (this.offlineResult()?.hasMore ?? false) : (this.page()?.hasMore ?? false),
  );
  protected readonly loadingMore = signal(false);
  protected readonly moreError = signal(false);
  private readonly accumulated = signal<catalog_Publication[]>([]);

  private activeRequest?: Subscription;
  private lastLoadedPage = 1;

  // Кэш курсоров последовательного листания: номер страницы → cursor из
  // nextCursor предыдущей. Произвольный переход по номеру идёт через OFFSET
  // один раз, дальше — по курсорам.
  private pageCursors = new Map<number, string>();
  private cursorsQueryKey = '';

  constructor() {
    void this.downloads.ready().then(() => this.offlineReady.set(true));

    // Диапазон включаем сразу, если в URL пришли разные границы года.
    const initial = this.query();
    this.yearRangeMode.set(
      initial.yearMin > 0 && initial.yearMax > 0 && initial.yearMin !== initial.yearMax,
    );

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
      this.offlineLimit.set(CATALOG_PAGE_SIZE);
      this.load(query);
    });

    // Переход в офлайн: сбрасываем неприменимые фильтры и считаем локально.
    // Возврат сети после офлайна: загружаем серверную выдачу текущего запроса.
    effect(() => {
      const online = this.online();
      if (!online) {
        this.offlineLimit.set(CATALOG_PAGE_SIZE);
        if (!this.resetOfflineFilters(this.query())) {
          this.load(this.query());
        }
      } else if (this.wasOffline) {
        this.load(this.query());
      }
      this.wasOffline = !online;
    });

    // Фасетки каталога (языки, жанры) грузим один раз на библиотеку.
    effect(() => {
      const libraryId = this.facetLibraryId();
      void this.facetValues.languages(libraryId).then((codes) => this.languageCodes.set(codes));
      void this.facetValues
        .genreCodes(libraryId)
        .then((codes) => this.genreCodes.set(new Set(codes)));
    });

    // Список библиотек для фильтра — один раз на страницу.
    void this.facetValues.libraries().then((libraries) => this.libraries.set(libraries));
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

  protected updateParams(patch: CatalogParamsPatch, replaceUrl = false): void {
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: patch,
      queryParamsHandling: 'merge',
      replaceUrl,
    });
  }

  /**
   * В офлайне сбрасывает из URL фильтры, которые нельзя применить к локальным
   * манифестам, и номер страницы. Возвращает true, если инициирована навигация.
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

  protected removeChip(id: string): void {
    this.updateParams(removeCatalogFilterChip(this.query(), id));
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
      this.offlineLimit.update((limit) => limit + CATALOG_PAGE_SIZE);
      return;
    }
    const query = this.query();
    const nextPage = this.lastLoadedPage + 1;
    const cursor = this.pageCursors.get(nextPage);
    this.loadingMore.set(true);
    this.moreError.set(false);
    this.searchService
      .getApiV1SearchPublications(catalogSearchParams(query, nextPage, cursor))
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
        },
      });
  }

  private load(query: CatalogQuery): void {
    this.activeRequest?.unsubscribe();
    if (!this.online()) {
      // Без сети серверный каталог не запрашиваем — выдача считается локально.
      this.coverLoader.cancelPending();
      this.loading.set(false);
      this.loadingMore.set(false);
      this.moreError.set(false);
      this.error.set('');
      return;
    }
    // Старые карточки остаются в DOM до прихода данных: гасим их обложки.
    this.coverLoader.cancelPending();
    this.loading.set(true);
    this.loadingMore.set(false);
    this.moreError.set(false);
    this.error.set('');

    // В режиме ленты номер страницы из URL игнорируем: накопление всегда
    // начинается с первой порции, дальше листаем по курсорам.
    const pageNumber = this.infinite() ? 1 : query.page;
    const cursor = this.pageCursors.get(pageNumber);
    this.activeRequest = this.searchService
      .getApiV1SearchPublications(catalogSearchParams(query, pageNumber, cursor))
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
          // 400 валидации фильтров: показываем сообщение бэкенда тостом,
          // прежнюю выдачу оставляем на месте.
          const backendMessage = backendErrorMessage(err);
          if (backendMessage) {
            this.message.warning(backendMessage);
            return;
          }
          this.page.set(null);
          this.accumulated.set([]);
          this.error.set(query.q ? 'search' : 'load');
        },
      });
  }
}
