import { ActivatedRoute, ParamMap, Router, convertToParamMap } from '@angular/router';
import { Observable } from 'rxjs';

import { ViewStateService, ViewStateSnapshot, viewStateAreaOfKey } from './view-state.service';

/** Описание страницы для локатора состояния: ключ снимка и сериализация query. */
export interface ViewStateLocatorOptions<T> {
  /** Ключ снимка в ViewStateService ('catalog', 'facets:authors', 'admin.jobs'...). */
  key: string;
  /** Разбор query-параметров URL в состояние страницы. */
  parse: (params: ParamMap) => T;
  /** Обратная сериализация состояния в query-параметры (только не дефолтные значения). */
  toParams: (value: T) => Record<string, string | string[]>;
  /** Ключ состояния без позиции прокрутки/частных деталей; по умолчанию — JSON значения. */
  keyOf?: (value: T) => string;
  /** Сравнение разобранных URL и снимка; по умолчанию — JSON. */
  equals?: (a: T, b: T) => boolean;
}

export type ViewStateExtras =
  | Record<string, unknown>
  | ((existing: ViewStateSnapshot | null) => Record<string, unknown>);

/**
 * Единый механизм возврата на то же место: снимок query/scroll/extras в
 * ViewStateService + синхронизация с URL.
 *
 * Правила:
 *  - явные query-параметры URL всегда важнее снимка; снимок лишь поставляет
 *    scrollY/extra, если разобранный URL совпал с сохранённым query;
 *  - при входе с пустым URL снимок восстанавливается через replaceUrl;
 *  - при клике по пункту меню в режиме 'always' тот же раздел (маршрут не
 *    пересоздаётся, URL становится пустым) получает снимок обратно; в 'menu'
 *    ViewStateService снимок уже очистил, поэтому раздел сбрасывается;
 *  - в режиме 'none' load() возвращает null — ничего не восстанавливается.
 */
export class ViewStateLocator<T> {
  /** Разобранный снимок, который странице нужно применить после подписки на query$. */
  readonly restoredQuery: T | null;

  /** Ключ восстановленного query (для возврата позиции ленты/скролла). */
  restoreKey = '';

  private pendingRestoreParams: Record<string, string | string[]> | null = null;
  private pendingScrollY: number | null = null;
  private restoredSnapshot: ViewStateSnapshot | null = null;
  private stateReady = false;
  private restoreInFlight = false;
  private restoreController: AbortController | null = null;
  private restoreGeneration = 0;

  constructor(
    private readonly viewState: ViewStateService,
    private readonly route: ActivatedRoute,
    private readonly router: Router,
    private readonly options: ViewStateLocatorOptions<T>
  ) {
    const initialParams = this.initialParams();
    const saved = this.viewState.load<ViewStateSnapshot>(this.options.key);
    const hasUrlParams = initialParams.keys.length > 0;
    let restored: T | null = null;
    if (saved?.query && !hasUrlParams) {
      const savedQuery = this.parseSnapshot(saved.query);
      this.restoreKey = this.keyOf(savedQuery);
      this.restoredSnapshot = saved;
      this.setPendingScroll(saved.scrollY);
      if (Object.keys(saved.query).length > 0) {
        restored = savedQuery;
        this.navigateToSnapshot(saved.query);
      }
    } else if (saved?.query && hasUrlParams) {
      const urlQuery = this.options.parse(initialParams);
      const savedQuery = this.parseSnapshot(saved.query);
      if (this.equals(urlQuery, savedQuery)) {
        this.restoreKey = this.keyOf(savedQuery);
        this.restoredSnapshot = saved;
        this.setPendingScroll(saved.scrollY);
      }
    }
    this.restoredQuery = restored;
    // Новый экземпляр страницы уже сам применил снимок; интент меню не нужен.
    this.viewState.clearMenuRestore(this.options.key);
  }

  /** Включено ли сохранение состояния для области страницы (режим не 'none'). */
  get enabled(): boolean {
    return this.viewState.enabledFor(viewStateAreaOfKey(this.options.key));
  }

  /** Уже загружены первые данные (до завершения restore снимок всё ещё хранит целевую позицию). */
  markReady(): void {
    this.stateReady = true;
  }

  /** Загружены ли первые данные страницы. */
  get ready(): boolean {
    return this.stateReady;
  }

  /** Запланировано или идёт восстановление прокрутки из снимка. */
  get restoring(): boolean {
    return this.restoreInFlight || this.pendingScrollY !== null;
  }

  /** Доп. поле восстановленного снимка (например, infinitePages). */
  extra<K>(name: string): K | undefined {
    const value = this.restoredSnapshot?.[name];
    return value === undefined ? undefined : (value as K);
  }

  /** Текущий сохранённый снимок страницы (для специфичных полей вроде infinitePages). */
  existing(): ViewStateSnapshot | null {
    return this.viewState.load<ViewStateSnapshot>(this.options.key);
  }

  /**
   * Поток состояния из URL: эхо собственной replaceUrl-навигации отбрасывается,
   * пустой URL после клика по меню в режиме 'always' восстанавливает снимок.
   */
  query$(): Observable<T> {
    return new Observable<T>((subscriber) => {
      const subscription = this.route.queryParamMap.subscribe((params) => {
        if (params.keys.length > 0) {
          this.viewState.clearMenuRestore(this.options.key);
        }
        if (this.pendingRestoreParams !== null) {
          // Пустой URL — стартовое событие до нашей replaceUrl-навигации.
          if (params.keys.length === 0) {
            return;
          }
          const parsed = this.options.parse(params);
          const savedParsed = this.parseSnapshot(this.pendingRestoreParams);
          this.pendingRestoreParams = null;
          if (this.equals(parsed, savedParsed)) {
            return;
          }
          subscriber.next(parsed);
          return;
        }
        if (params.keys.length === 0) {
          // Клик по пункту меню в том же разделе (режим 'always'): URL опустел,
          // но состояние сбрасывать нельзя — возвращаем параметры снимка.
          if (
            this.viewState.consumeMenuRestore(this.options.key) &&
            this.restoreFromCurrentSnapshot()
          ) {
            return;
          }
        }
        subscriber.next(this.options.parse(params));
      });
      return () => subscription.unsubscribe();
    });
  }

  /**
   * Восстанавливает прокрутку из снимка (один раз, после отрисовки списка).
   * Пока промис восстановления не завершён, snapshot() продолжает хранить
   * целевую позицию, а не подменяет её нулём до применения scrollTo.
   * Можно передать собственный обработчик (например, для восстановления по якорю).
   */
  finishScrollRestore(
    apply?: (y: number, options: { key: string; signal: AbortSignal }) => Promise<unknown> | void
  ): void {
    if (this.restoreInFlight) {
      return;
    }
    const y = this.pendingScrollY;
    if (typeof y !== 'number') {
      return;
    }
    const generation = ++this.restoreGeneration;
    this.restoreController?.abort();
    const controller = new AbortController();
    this.restoreController = controller;
    this.restoreInFlight = true;
    const options = { key: this.options.key, signal: controller.signal };
    let result: Promise<unknown> | void;
    try {
      result = apply ? apply(y, options) : this.viewState.restoreScroll(y, options);
    } catch {
      result = undefined;
    }
    void Promise.resolve(result)
      .catch(() => undefined)
      .finally(() => {
        if (generation !== this.restoreGeneration) {
          return;
        }
        this.restoreInFlight = false;
        this.restoreController = null;
        this.pendingScrollY = null;
      });
  }

  /** Отменяет запланированное/идущее восстановление прокрутки (снимок устарел). */
  cancelScrollRestore(): void {
    this.restoreGeneration += 1;
    this.restoreController?.abort();
    this.restoreController = null;
    this.restoreInFlight = false;
    this.pendingScrollY = null;
  }

  /** Запоминает целевую позицию прокрутки, сбрасывая прежнее восстановление. */
  private setPendingScroll(y: unknown): void {
    this.restoreGeneration += 1;
    this.restoreController?.abort();
    this.restoreController = null;
    this.restoreInFlight = false;
    this.pendingScrollY = typeof y === 'number' && Number.isFinite(y) ? y : null;
  }

  /** Снимок состояния для trackScroll/сохранения (query + queryKey + scrollY + extras). */
  snapshot(value: T, extras?: ViewStateExtras): ViewStateSnapshot {
    const query = this.options.toParams(value);
    const queryKey = this.keyOf(value);
    const existing = this.existing();
    const existingKey = existing?.['queryKey'];
    const sameQuery =
      existingKey !== undefined ? existingKey === queryKey : existing?.query !== undefined;
    const currentScroll = this.viewState.scrollPosition();
    const scrollY =
      this.pendingScrollY !== null
        ? this.pendingScrollY
        : this.stateReady
          ? currentScroll
          : sameQuery && typeof existing?.scrollY === 'number'
            ? existing.scrollY
            : currentScroll;
    const extra = typeof extras === 'function' ? extras(existing) : extras;
    return {
      ...(extra ?? {}),
      query,
      queryKey,
      scrollY
    };
  }

  /** Сохраняет снимок текущего состояния страницы. */
  save(value: T, extras?: ViewStateExtras): void {
    if (!this.enabled) {
      return;
    }
    this.viewState.save(this.options.key, this.snapshot(value, extras));
  }

  private initialParams(): ParamMap {
    return this.route.snapshot?.queryParamMap ?? convertToParamMap({});
  }

  private parseSnapshot(query: Record<string, string | string[]>): T {
    return this.options.parse(convertToParamMap(query));
  }

  private keyOf(value: T): string {
    return this.options.keyOf ? this.options.keyOf(value) : JSON.stringify(value);
  }

  private equals(a: T, b: T): boolean {
    return this.options.equals ? this.options.equals(a, b) : JSON.stringify(a) === JSON.stringify(b);
  }

  private navigateToSnapshot(query: Record<string, string | string[]>): void {
    this.pendingRestoreParams = query;
    void Promise.resolve(
      this.router.navigate([], {
        relativeTo: this.route,
        queryParams: query,
        replaceUrl: true
      })
    ).finally(() => {
      this.pendingRestoreParams = null;
    });
  }

  /** Пустой URL в том же разделе: возвращаем URL снимка без перезагрузки страницы. */
  private restoreFromCurrentSnapshot(): boolean {
    const saved = this.viewState.load<ViewStateSnapshot>(this.options.key);
    if (!saved?.query || Object.keys(saved.query).length === 0) {
      return false;
    }
    const savedQuery = this.parseSnapshot(saved.query);
    this.restoreKey = this.keyOf(savedQuery);
    this.restoredSnapshot = saved;
    this.setPendingScroll(saved.scrollY);
    this.navigateToSnapshot(saved.query);
    return true;
  }
}

/** Локатор только позиции прокрутки для страниц без query-состояния. */
export class ScrollViewStateLocator {
  private pendingScrollY: number | null;
  private restoreController: AbortController | null = null;

  constructor(
    private readonly viewState: ViewStateService,
    private readonly key: string
  ) {
    this.pendingScrollY = this.viewState.load<ViewStateSnapshot>(key)?.scrollY ?? null;
  }

  /** Отслеживание прокрутки страницы; возвращает cleanup. */
  track(): () => void {
    return this.viewState.trackScroll(this.key, () => ({}));
  }

  /** Восстанавливает прокрутку после отрисовки списка (один раз). */
  finishScrollRestore(): void {
    const y = this.pendingScrollY;
    this.pendingScrollY = null;
    if (typeof y === 'number') {
      this.restoreController?.abort();
      const controller = new AbortController();
      this.restoreController = controller;
      // Ключ нужен trackScroll, чтобы во время восстановления не сохранить 0.
      void Promise.resolve(
        this.viewState.restoreScroll(y, { key: this.key, signal: controller.signal })
      ).finally(() => {
        if (this.restoreController === controller) {
          this.restoreController = null;
        }
      });
    }
  }

  /** Отменяет восстановление при уходе со страницы. */
  cancelScrollRestore(): void {
    this.pendingScrollY = null;
    this.restoreController?.abort();
    this.restoreController = null;
  }
}
