import { Injectable, inject, signal } from '@angular/core';

import { AuthStore } from '@app/services/auth/auth-store';
import { UserSettingsService } from '@app/services/settings/user-settings.service';

/**
 * Режим сохранения состояния страницы/списка:
 *  - none   — не сохранять (работает только history.back с query-параметрами);
 *  - menu   — сохранять при обычных переходах, но сбрасывать при клике по
 *             пункту меню (свежий вход в раздел);
 *  - always — сохранять всегда, в том числе при переходах через меню.
 */
export const VIEW_STATE_MODES = ['none', 'menu', 'always'] as const;
export type ViewStateMode = (typeof VIEW_STATE_MODES)[number];

/** Независимые области настройки сохранения состояния. */
export const VIEW_STATE_AREAS = ['catalog', 'comics', 'reading', 'facets', 'admin'] as const;
export type ViewStateArea = (typeof VIEW_STATE_AREAS)[number];
export type ViewStateModes = Record<ViewStateArea, ViewStateMode>;

export const DEFAULT_VIEW_STATE_MODE: ViewStateMode = 'always';
export const DEFAULT_VIEW_STATE_MODES: ViewStateModes = {
  catalog: DEFAULT_VIEW_STATE_MODE,
  comics: DEFAULT_VIEW_STATE_MODE,
  reading: DEFAULT_VIEW_STATE_MODE,
  facets: DEFAULT_VIEW_STATE_MODE,
  admin: DEFAULT_VIEW_STATE_MODE
};

const MODES_STORAGE_KEY = 'bookcatalog.viewStateModes';
/** Старый ключ одного режима на все области — читаем для миграции. */
const LEGACY_MODE_STORAGE_KEY = 'bookcatalog.viewStateMode';
const STATE_STORAGE_PREFIX = 'bookcatalog.viewState.';
/** Пауза перед записью позиции прокрутки: скролл не должен дёргать storage на каждый кадр. */
const SCROLL_SAVE_DELAY_MS = 150;
/** Сколько кадров ждём, пока список дорисуется до целевой позиции прокрутки. */
const SCROLL_RESTORE_MAX_FRAMES = 90;

export interface RestoreScrollOptions {
  /** Ключ снимка: пока идёт восстановление, trackScroll не затирает scrollY нулём. */
  key?: string;
  /** Отмена восстановления (смена запроса/уничтожение страницы). */
  signal?: AbortSignal;
}

/** Ключ настройки в документе пользовательского профиля (ui.viewState). */
const PROFILE_SETTING_KEY = 'viewState';

export interface ViewStateSnapshot {
  /** Сериализованные query-параметры страницы (query/filters/page). */
  query?: Record<string, string | string[]>;
  /** Позиция прокрутки документа на момент ухода со страницы. */
  scrollY?: number;
  updatedAt?: string;
  [key: string]: unknown;
}

/** Ключи состояния, сбрасываемые при переходе по пункту меню в режиме 'menu'. */
const MENU_STATE_KEYS: Readonly<Record<string, readonly string[]>> = {
  '/catalog': ['catalog'],
  '/comics': ['comics:series'],
  '/comics/issues': ['comics:issues'],
  '/catalog/authors': ['facets:authors'],
  '/catalog/series': ['facets:series'],
  '/reading': ['reading'],
  '/admin/libraries': ['admin.libraries'],
  '/admin/jobs': ['admin.jobs'],
  '/admin/users': ['admin.users'],
  '/admin/genres': ['admin.genres'],
  '/admin/genres/raw': ['admin.genres.raw'],
  '/admin/genres/aliases': ['admin.genres.aliases']
};

export function isViewStateMode(value: unknown): value is ViewStateMode {
  return typeof value === 'string' && (VIEW_STATE_MODES as readonly string[]).includes(value);
}

export function isViewStateArea(value: unknown): value is ViewStateArea {
  return typeof value === 'string' && (VIEW_STATE_AREAS as readonly string[]).includes(value);
}

/** Область настройки по ключу снимка состояния. */
export function viewStateAreaOfKey(key: string): ViewStateArea {
  if (key === 'catalog') {
    return 'catalog';
  }
  if (key === 'comics' || key.startsWith('comics:')) {
    return 'comics';
  }
  if (key === 'reading') {
    return 'reading';
  }
  if (key.startsWith('facets:')) {
    return 'facets';
  }
  if (key.startsWith('admin.')) {
    return 'admin';
  }
  return 'catalog';
}

/** localStorage может отсутствовать (тесты/приватный режим) — не падаем. */
function storage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch {
    return null;
  }
}

function normalizeModes(value: unknown): ViewStateModes {
  if (typeof value === 'string' && isViewStateMode(value)) {
    return {
      catalog: value,
      comics: value,
      reading: value,
      facets: value,
      admin: value
    };
  }
  const result: ViewStateModes = { ...DEFAULT_VIEW_STATE_MODES };
  if (typeof value === 'object' && value !== null && !Array.isArray(value)) {
    const record = value as Record<string, unknown>;
    for (const area of VIEW_STATE_AREAS) {
      if (isViewStateMode(record[area])) {
        result[area] = record[area] as ViewStateMode;
      }
    }
  }
  return result;
}

function loadModes(): ViewStateModes {
  const raw = storage()?.getItem(MODES_STORAGE_KEY);
  if (raw) {
    try {
      return normalizeModes(JSON.parse(raw));
    } catch {
      // Битый JSON — пробуем старый ключ/дефолты.
    }
  }
  const legacy = storage()?.getItem(LEGACY_MODE_STORAGE_KEY);
  return normalizeModes(legacy);
}

/**
 * Сохранение состояния списков/каталога между переходами и перезагрузками.
 * Режим («нет / сбрасывать через меню / сохранять всегда») задаётся отдельно
 * для каталога, комиксов, «Моего чтения», страниц авторов/серий и админских таблиц;
 * он хранится в профиле пользователя (ui.viewState) и дублируется в
 * localStorage для мгновенного чтения до загрузки профиля. Сами снимки
 * состояния — локальные (localStorage), раздельные по пользователю.
 */
@Injectable({ providedIn: 'root' })
export class ViewStateService {
  private readonly authStore = inject(AuthStore);
  private readonly userSettings = inject(UserSettingsService);
  private readonly modesSignal = signal<ViewStateModes>(loadModes());
  /** Фолбэк, если localStorage недоступен. */
  private memory = new Map<string, Record<string, ViewStateSnapshot>>();
  /** Разделы, куда пришли кликом по меню в режиме 'always' (для возврата состояния без пересоздания компонента). */
  private readonly menuRestoreKeys = new Set<string>();
  /** Активные восстановления прокрутки по ключам снимков (токен защищает от гонки). */
  private readonly activeScrollRestores = new Map<string, symbol>();

  readonly modes = this.modesSignal.asReadonly();

  /** Режим для конкретной области (реактивно читается из шаблона). */
  modeFor(area: ViewStateArea): ViewStateMode {
    return this.modesSignal()[area];
  }

  /** Включено ли сохранение состояния для конкретной области (режим не 'none'). */
  enabledFor(area: ViewStateArea): boolean {
    return this.modeFor(area) !== 'none';
  }

  /** Включено ли сохранение хотя бы для одной области. */
  enabled(): boolean {
    const modes = this.modesSignal();
    return VIEW_STATE_AREAS.some((area) => modes[area] !== 'none');
  }

  /** Применяет режимы из документа настроек пользователя (после load/remote apply). */
  async syncFromUserSettings(): Promise<void> {
    const saved = await this.userSettings.uiSetting(PROFILE_SETTING_KEY);
    if (isViewStateMode(saved) || (typeof saved === 'object' && saved !== null)) {
      this.applyModesLocally(normalizeModes(saved));
    }
  }

  /** Меняет режим области: сразу локально и фоном в профиль пользователя. */
  setMode(area: ViewStateArea, mode: ViewStateMode): void {
    if (!isViewStateArea(area) || !isViewStateMode(mode)) {
      return;
    }
    const next: ViewStateModes = { ...this.modesSignal(), [area]: mode };
    this.applyModesLocally(next);
    if (mode === 'none') {
      this.clearArea(area);
    }
    void this.userSettings.saveUiSetting(PROFILE_SETTING_KEY, next).catch(() => undefined);
  }

  private applyModesLocally(modes: ViewStateModes): void {
    try {
      storage()?.setItem(MODES_STORAGE_KEY, JSON.stringify(modes));
    } catch {
      // localStorage недоступен — живём в памяти.
    }
    this.modesSignal.set(modes);
  }

  private userStorageKey(): string {
    const userId = this.authStore.user()?.id || 'guest';
    return `${STATE_STORAGE_PREFIX}${userId}`;
  }

  private readAll(): Record<string, ViewStateSnapshot> {
    const key = this.userStorageKey();
    const raw = storage()?.getItem(key);
    if (!raw) {
      const fallback = this.memory.get(key);
      return fallback ? { ...fallback } : {};
    }
    try {
      const parsed: unknown = JSON.parse(raw);
      if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) {
        return {};
      }
      return parsed as Record<string, ViewStateSnapshot>;
    } catch {
      return {};
    }
  }

  private writeAll(map: Record<string, ViewStateSnapshot>): void {
    const key = this.userStorageKey();
    this.memory.set(key, { ...map });
    try {
      storage()?.setItem(key, JSON.stringify(map));
    } catch {
      // Квота/запрет storage — остаётся копия в памяти.
    }
  }

  /** Снимок состояния страницы; null в режиме 'none' для его области или если ничего не сохранено. */
  load<T extends ViewStateSnapshot = ViewStateSnapshot>(key: string): T | null {
    if (!this.enabledFor(viewStateAreaOfKey(key))) {
      return null;
    }
    const snapshot = this.readAll()[key];
    return snapshot && typeof snapshot === 'object' ? (snapshot as T) : null;
  }

  /** Сериализованные query-параметры снимка для ссылки возврата (null — нет снимка/режим none). */
  savedQuery(key: string): Record<string, string | string[]> | null {
    const snapshot = this.load<ViewStateSnapshot>(key);
    return snapshot?.query ? snapshot.query : null;
  }

  save(key: string, snapshot: ViewStateSnapshot): void {
    if (!this.enabledFor(viewStateAreaOfKey(key))) {
      return;
    }
    const map = this.readAll();
    map[key] = { ...snapshot, updatedAt: new Date().toISOString() };
    this.writeAll(map);
  }

  clear(key: string): void {
    const map = this.readAll();
    if (!(key in map)) {
      return;
    }
    delete map[key];
    this.writeAll(map);
  }

  clearByPrefix(prefix: string): void {
    const map = this.readAll();
    let changed = false;
    for (const key of Object.keys(map)) {
      if (key.startsWith(prefix)) {
        delete map[key];
        changed = true;
      }
    }
    if (changed) {
      this.writeAll(map);
    }
  }

  /** Сбрасывает все снимки одной области (например, при выключении сохранения). */
  clearArea(area: ViewStateArea): void {
    const map = this.readAll();
    let changed = false;
    for (const key of Object.keys(map)) {
      if (viewStateAreaOfKey(key) === area) {
        delete map[key];
        changed = true;
      }
    }
    if (changed) {
      this.writeAll(map);
    }
  }

  clearAll(): void {
    const key = this.userStorageKey();
    this.memory.delete(key);
    try {
      storage()?.removeItem(key);
    } catch {
      // ignore
    }
  }

  /**
   * Клик по пункту меню: в режиме 'menu' сбрасываем сохранённое состояние
   * целевого раздела (только если у его области включён режим 'menu').
   */
  onMenuNavigate(url: string): void {
    const path = url.split(/[?#]/)[0] || '/';
    if (path === '/admin') {
      if (this.modeFor('admin') === 'menu') {
        this.clearByPrefix('admin.');
      }
      return;
    }
    for (const key of MENU_STATE_KEYS[path] ?? []) {
      const mode = this.modeFor(viewStateAreaOfKey(key));
      if (mode === 'menu') {
        this.clear(key);
      } else if (mode === 'always') {
        this.menuRestoreKeys.add(key);
      }
    }
  }

  /** Забрать интент «возврат через меню» для раздела (одноразовый). */
  consumeMenuRestore(key: string): boolean {
    if (!this.menuRestoreKeys.has(key)) {
      return false;
    }
    this.menuRestoreKeys.delete(key);
    return true;
  }

  /** Сбросить интент «возврат через меню» (URL уже обработан/компонент создан). */
  clearMenuRestore(key: string): void {
    this.menuRestoreKeys.delete(key);
  }

  /** Текущая позиция прокрутки документа. */
  scrollPosition(): number {
    try {
      return typeof window === 'undefined'
        ? 0
        : Math.max(0, Math.round(window.scrollY || window.pageYOffset || 0));
    } catch {
      return 0;
    }
  }

  /** Идёт ли сейчас восстановление прокрутки для ключа снимка. */
  isScrollRestoring(key: string): boolean {
    return this.activeScrollRestores.has(key);
  }

  /**
   * Восстанавливает прокрутку после того, как список отрисован: повторяет
   * попытки по кадрам, пока документ не дорастёт до нужной высоты или цель
   * не будет достигнута. Промис резолвится, когда прокрутка применена либо
   * восстановление отменено/истекло по лимиту кадров.
   */
  restoreScroll(
    y: number | undefined | null,
    options: RestoreScrollOptions = {}
  ): Promise<boolean> {
    if (typeof window === 'undefined') {
      return Promise.resolve(false);
    }
    const target = typeof y === 'number' && Number.isFinite(y) ? Math.round(y) : -1;
    if (target < 0 || options.signal?.aborted) {
      return Promise.resolve(false);
    }
    const { key, signal } = options;
    const token = Symbol('scroll-restore');
    if (key) {
      this.activeScrollRestores.set(key, token);
    }
    return new Promise<boolean>((resolve) => {
      let finished = false;
      let frames = 0;
      let frameId: number | ReturnType<typeof setTimeout> | null = null;

      const clearScheduled = (): void => {
        if (frameId === null) {
          return;
        }
        if (typeof requestAnimationFrame === 'function') {
          cancelAnimationFrame(frameId as number);
        } else {
          clearTimeout(frameId as ReturnType<typeof setTimeout>);
        }
        frameId = null;
      };

      const finish = (applied: boolean): void => {
        if (finished) {
          return;
        }
        finished = true;
        clearScheduled();
        window.removeEventListener('wheel', onUserScroll);
        window.removeEventListener('touchstart', onUserScroll);
        window.removeEventListener('keydown', onUserScroll);
        signal?.removeEventListener('abort', onAbort);
        if (key && this.activeScrollRestores.get(key) === token) {
          this.activeScrollRestores.delete(key);
        }
        resolve(applied);
      };

      const onUserScroll = (): void => finish(false);
      const onAbort = (): void => finish(false);

      if (typeof window.addEventListener === 'function') {
        window.addEventListener('wheel', onUserScroll, { passive: true });
        window.addEventListener('touchstart', onUserScroll, { passive: true });
        window.addEventListener('keydown', onUserScroll, { passive: true });
      }
      signal?.addEventListener('abort', onAbort, { once: true });

      const attempt = (): void => {
        frameId = null;
        if (finished) {
          return;
        }
        if (signal?.aborted) {
          finish(false);
          return;
        }
        try {
          window.scrollTo(0, target);
        } catch {
          // jsdom/ограничения окружения — прокрутка не критична.
          finish(false);
          return;
        }
        const doc = typeof document === 'undefined' ? null : document.documentElement;
        const body = typeof document === 'undefined' ? null : document.body;
        const scrollHeight = Math.max(doc?.scrollHeight ?? 0, body?.scrollHeight ?? 0);
        if (scrollHeight <= 0) {
          // Окружение без layout (jsdom) — считаем попытку применённой.
          finish(true);
          return;
        }
        const current = window.scrollY || window.pageYOffset || 0;
        // scrollTo синхронен: если цель достижима по высоте, позиция уже равна ей.
        if (Math.abs(current - target) <= 2) {
          finish(true);
          return;
        }
        frames += 1;
        if (frames >= SCROLL_RESTORE_MAX_FRAMES) {
          finish(false);
          return;
        }
        if (typeof requestAnimationFrame === 'function') {
          frameId = requestAnimationFrame(attempt);
        } else {
          frameId = setTimeout(attempt, 0);
        }
      };

      // Даём Angular отрисовать список после мутации сигналов и начинаем со следующего кадра.
      if (typeof requestAnimationFrame === 'function') {
        frameId = requestAnimationFrame(attempt);
      } else {
        frameId = setTimeout(attempt, 0);
      }
    });
  }

  /**
   * Отслеживает прокрутку страницы и сохраняет снимок (patch) вместе с scrollY.
   * Возвращает cleanup: снимает слушатели и сохраняет финальную позицию.
   */
  trackScroll(key: string, patch: () => ViewStateSnapshot | null): () => void {
    let timer: ReturnType<typeof setTimeout> | null = null;
    const persist = (): void => {
      if (!this.enabledFor(viewStateAreaOfKey(key))) {
        return;
      }
      const current = patch();
      if (!current) {
        return;
      }
      const stored = this.load<ViewStateSnapshot>(key);
      const preservedScrollY =
        this.isScrollRestoring(key) && typeof stored?.scrollY === 'number'
          ? stored.scrollY
          : null;
      this.save(key, {
        ...current,
        scrollY:
          typeof current.scrollY === 'number'
            ? current.scrollY
            : (preservedScrollY ?? this.scrollPosition())
      });
    };
    const onScroll = (): void => {
      if (timer !== null) {
        return;
      }
      timer = setTimeout(() => {
        timer = null;
        persist();
      }, SCROLL_SAVE_DELAY_MS);
    };
    const onPageHide = (): void => persist();
    if (typeof window !== 'undefined') {
      window.addEventListener('scroll', onScroll, { passive: true });
      window.addEventListener('pagehide', onPageHide);
    }
    return () => {
      if (typeof window !== 'undefined') {
        window.removeEventListener('scroll', onScroll);
        window.removeEventListener('pagehide', onPageHide);
      }
      if (timer !== null) {
        clearTimeout(timer);
        timer = null;
      }
      persist();
    };
  }
}
