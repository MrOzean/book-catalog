import { NgStyle, NgTemplateOutlet } from '@angular/common';
import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  computed,
  effect,
  inject,
  signal,
  viewChild
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzRadioComponent, NzRadioGroupComponent } from 'ng-zorro-antd/radio';
import { NzResultComponent } from 'ng-zorro-antd/result';
import { NzSliderComponent } from 'ng-zorro-antd/slider';
import { NzSpinComponent } from 'ng-zorro-antd/spin';

import { BookFileStore } from '@app/services/books/book-file-store';
import { downloadUrl } from '@app/services/format';
import { ReadingStateService, cfiFromLocator, pickFresher } from '@app/services/reading/reading.service';
import { ColorInput } from '@app/ui/color-input/color-input';
import { metadataText } from '../../book-metadata';
import { bookStyles, themePalette } from '../../book-styles';
import { FootnoteDetail, ReaderEngine } from '../../reader-engine';
import {
  READER_CUSTOM_IMAGE_MAX_CHARS,
  READER_FONT_SIZE_MAX,
  READER_FONT_SIZE_MIN,
  READER_FONT_SIZE_STEP,
  READER_INLINE_SIZE_MAX,
  READER_INLINE_SIZE_MIN,
  READER_INLINE_SIZE_STEP,
  READER_LINE_HEIGHT_MAX,
  READER_LINE_HEIGHT_MIN,
  READER_MARGIN_MAX,
  READER_MARGIN_MIN,
  READER_MARGIN_STEP,
  ReaderPrefsService
} from '../../reader-prefs';
import { ReaderPosition, ReaderPositionService } from '../../reader-position';
import { isReadableFormat, SERVER_CONVERTED_FORMATS } from '../../readable-formats';
import type {
  Location as ReaderLocation,
  RendererRelocateDetail,
  TocItem,
  View as FoliateView
} from '../../vendor/foliate-js/view';

/** Состояние загрузки книги. */
type ReaderState = 'loading' | 'ready' | 'missing' | 'unsupported' | 'error';

/** Задержка сохранения позиции: relocate стреляет на каждый скролл. */
const POSITION_SAVE_DEBOUNCE_MS = 500;
/**
 * Задержка серверного push позиции: локальная запись мгновенна (500 мс),
 * на сервер серия листаний уезжает одной записью. Flush — при уходе
 * со страницы. Retry-очередь не нужна: best-effort, схождение по LWW
 * при следующем открытии (полноценный outbox — cursor-sync M3).
 */
const SERVER_PUSH_DEBOUNCE_MS = 5_000;

/** Лимиты шагов открытия: вместо вечного спиннера — диагностика и retry. */
const OPFS_TIMEOUT_MS = 5_000;
const POSITION_TIMEOUT_MS = 3_000;
const ENGINE_TIMEOUT_MS = 60_000;

/** Доля ширины страницы у краёв, клик по которой листает книгу. */
const CLICK_ZONE_FRACTION = 0.25;
/** Колесо в постраничном режиме: порог накопленной дельты и пауза между листаниями. */
const WHEEL_THRESHOLD = 50;
const WHEEL_COOLDOWN_MS = 200;
/** Свайп: минимальная горизонтальная дистанция, лимит времени, доминанта над вертикалью. */
const SWIPE_MIN_PX = 60;
const SWIPE_MAX_MS = 600;
const SWIPE_DOMINANCE = 1.5;
/** Быстрее этого — флик: считаем свайпом даже со случайным выделением текста. */
const SWIPE_FLICK_MS = 300;

/** Таймаут шага открытия книги (отличаем от «формат не поддержан»). */
class ReaderStepTimeoutError extends Error {}

/**
 * Сторож асинхронного шага: OPFS/IndexedDB/движок могут зависнуть 
 * (например, upgrade IndexedDB блокируется второй вкладкой со старой
 * версией приложения) — превращаем это в ошибку с именем шага.
 */
function withTimeout<T>(promise: Promise<T>, ms: number, step: string): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  return Promise.race([
    promise.finally(() => clearTimeout(timer)),
    new Promise<never>((_, reject) => {
      timer = setTimeout(() => reject(new ReaderStepTimeoutError(`шаг «${step}» не завершился за ${ms} мс`)), ms);
    })
  ]);
}

@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reader',
  providers: [ReaderEngine],
  imports: [
    RouterLink,
    FormsModule,
    NgStyle,
    NgTemplateOutlet,
    TranslocoPipe,
    NzButtonComponent,
    NzCheckboxComponent,
    NzDrawerModule,
    NzIconDirective,
    NzRadioComponent,
    NzRadioGroupComponent,
    NzResultComponent,
    NzSliderComponent,
    NzSpinComponent,
    ColorInput
  ],
  templateUrl: './reader.html',
  styleUrl: './reader.scss',
  host: {
    '(window:keydown)': 'onKeydown($event)'
  }
})
export class ReaderPage {
  private readonly route = inject(ActivatedRoute);
  private readonly http = inject(HttpClient);
  private readonly destroyRef = inject(DestroyRef);
  private readonly bookFiles = inject(BookFileStore);
  private readonly positions = inject(ReaderPositionService);
  private readonly reading = inject(ReadingStateService);
  protected readonly engine = inject(ReaderEngine);
  protected readonly prefsService = inject(ReaderPrefsService);

  private readonly stage = viewChild<ElementRef<HTMLElement>>('stage');
  private readonly footnoteHost = viewChild<ElementRef<HTMLElement>>('footnoteHost');

  protected readonly state = signal<ReaderState>('loading');
  protected readonly title = signal('');
  protected readonly toc = signal<TocItem[]>([]);
  /** Общий прогресс книги, % (0–100). */
  protected readonly progress = signal(0);
  /** href текущего пункта оглавления (подсветка в дровере). */
  protected readonly currentTocHref = signal('');
  protected readonly tocOpen = signal(false);
  protected readonly settingsOpen = signal(false);
  /** Показ скрытой шапки (режим header=hidden): hot-зона сверху. */
  protected readonly headerPeek = signal(false);
  /** Открытая сноска (попап с извлечённым фрагментом книги). */
  protected readonly footnote = signal<FootnoteDetail | null>(null);
  /**
   * Стили листа попапа сноски: палитра книги + фон-картинка (та же схема,
   * что у контейнера читалки — документ попапа прозрачен при картинке).
   */
  protected readonly footnoteVars = computed<Record<string, string>>(() => {
    const prefs = this.prefsService.prefs();
    const palette = themePalette(prefs);
    const vars: Record<string, string> = {
      'background-color': palette.background,
      color: palette.color
    };
    if (prefs.theme === 'custom' && prefs.custom.image) {
      vars['background-image'] = `url("${prefs.custom.image}")`;
      vars['background-repeat'] = prefs.custom.imageMode === 'cover' ? 'no-repeat' : 'repeat';
      vars['background-size'] = prefs.custom.imageMode === 'cover' ? 'cover' : 'auto';
      vars['background-position'] = 'center';
    }
    return vars;
  });
  /** Доступны переходы назад/вперёд по истории (ссылки, оглавление, сноски). */
  protected readonly canGoBack = signal(false);
  protected readonly canGoForward = signal(false);

  protected readonly fontSizeMin = READER_FONT_SIZE_MIN;
  protected readonly fontSizeMax = READER_FONT_SIZE_MAX;
  protected readonly fontSizeStep = READER_FONT_SIZE_STEP;
  protected readonly lineHeightMin = READER_LINE_HEIGHT_MIN;
  protected readonly lineHeightMax = READER_LINE_HEIGHT_MAX;
  protected readonly marginMin = READER_MARGIN_MIN;
  protected readonly marginMax = READER_MARGIN_MAX;
  protected readonly marginStep = READER_MARGIN_STEP;
  protected readonly inlineSizeMin = READER_INLINE_SIZE_MIN;
  protected readonly inlineSizeMax = READER_INLINE_SIZE_MAX;
  protected readonly inlineSizeStep = READER_INLINE_SIZE_STEP;

  private fileId = '';
  private started = false;
  private positionSaveTimer: ReturnType<typeof setTimeout> | null = null;
  /** Последняя позиция из relocate — для flush при уходе со страницы. */
  private lastPosition: { cfi: string; fraction: number } | null = null;
  private pushTimer: ReturnType<typeof setTimeout> | null = null;
  /** Ожидающая серверного push позиция (updatedAt — метка LWW локальной записи). */
  private pendingPush: { cfi: string; fraction: number; updatedAt: string } | null = null;
  private wheelAccum = 0;
  private wheelCooldownUntil = 0;
  /** Края текущей секции из последнего relocate рендерера (режим прокрутки). */
  private edges = { atStart: false, atEnd: false };
  private swipeStart: { x: number; y: number; time: number } | null = null;
  /** Клик после свайпа мышью гасим, чтобы клик-зона не листала второй раз. */
  private suppressClick = false;

  constructor() {
    // Настройки применяются к движку при любом изменении; до открытия
    // книги методы движка — no-op.
    effect(() => this.applyPrefs());
    // stage появляется в DOM после первого рендера — стартуем один раз.
    effect(() => {
      const stage = this.stage();
      if (stage && !this.started) {
        this.started = true;
        void this.load(stage.nativeElement);
      }
    });
    this.destroyRef.onDestroy(() => {
      if (this.positionSaveTimer !== null) {
        clearTimeout(this.positionSaveTimer);
        this.positionSaveTimer = null;
      }
      if (this.pushTimer !== null) {
        clearTimeout(this.pushTimer);
        this.pushTimer = null;
      }
      // Уход со страницы — не повод терять позицию: дожимаем локальную
      // запись и серверный push немедленно (запрос переживает компонент).
      void this.flushPosition();
      this.closeFootnote();
      this.engine.destroy();
    });
  }

  private applyPrefs(): void {
    const prefs = this.prefsService.prefs();
    this.engine.setStyles(bookStyles(prefs));
    this.engine.setFlow(prefs.flow);
    this.engine.setColumns(prefs.columns);
    this.engine.setMargin(prefs.margin);
    this.engine.setMaxInlineSize(prefs.maxInlineSize);
  }

  /**
   * CSS-переменные панелей читалки. Фон области вокруг книги всегда = фону
   * темы книги; при chrome book/transparent панели красятся в палитру книги,
   * цвет текста и акцент переопределяются настройками (пусто — авто из
   * палитры: иначе акцент приложения на сепии/тёмной теме не читается).
   */
  protected readonly chromeVars = computed<Record<string, string>>(() => {
    const prefs = this.prefsService.prefs();
    const palette = themePalette(prefs);
    // Лонгхенды, не шорткат background: ngStyle переставляет только
    // изменившиеся свойства, и перезапись шортката сносила бы картинку.
    const vars: Record<string, string> = { 'background-color': palette.background };
    // Фон-картинка — на контейнере читалки: неподвижна при листании
    // (документ книги в этом случае прозрачный, см. book-styles).
    if (prefs.theme === 'custom' && prefs.custom.image) {
      vars['background-image'] = `url("${prefs.custom.image}")`;
      vars['background-repeat'] = prefs.custom.imageMode === 'cover' ? 'no-repeat' : 'repeat';
      vars['background-size'] = prefs.custom.imageMode === 'cover' ? 'cover' : 'auto';
      vars['background-position'] = 'center';
    }
    if (prefs.chrome === 'app') {
      return vars;
    }
    const text = prefs.chromeColor || palette.color;
    const accent = prefs.chromeAccent || palette.link;
    vars['--reader-chrome-bg'] = prefs.chrome === 'transparent' ? 'transparent' : palette.background;
    vars['--reader-chrome-text'] = text;
    vars['--reader-chrome-accent'] = accent;
    vars['--reader-chrome-muted'] = `color-mix(in srgb, ${text} 65%, transparent)`;
    vars['--reader-chrome-border'] = `color-mix(in srgb, ${text} 22%, transparent)`;
    return vars;
  });

  /** Возврат на страницу публикации, если она известна, иначе в каталог. */
  protected backLink(): string[] {
    const publicationId = this.route.snapshot.queryParamMap.get('publication');
    return publicationId ? ['/catalog', publicationId] : ['/catalog'];
  }

  protected retry(): void {
    const stage = this.stage();
    if (!stage) {
      return;
    }
    this.state.set('loading');
    this.engine.destroy();
    void this.load(stage.nativeElement);
  }

  /**
   * Открывает книгу: сначала OPFS-кэш (офлайн и без повторной распаковки
   * на сервере), при промахе — скачивание с фоновой записью в кэш.
   */
  private async load(host: HTMLElement): Promise<void> {
    const fileId = this.route.snapshot.paramMap.get('fileId') ?? '';
    const format = (this.route.snapshot.queryParamMap.get('format') ?? '').toLowerCase() || 'fb2';
    // TXT/Markdown читаются через серверную конвертацию в FB2: движок,
    // OPFS-ключ (<fileId>.fb2) и CFI-позиции работают с форматом результата.
    const convert = SERVER_CONVERTED_FORMATS.includes(format) ? 'fb2' : undefined;
    const bookFormat = convert ?? format;
    const url = downloadUrl(fileId, format, convert);
    if (!fileId || !url) {
      this.state.set('missing');
      return;
    }
    if (!isReadableFormat(format)) {
      this.state.set('unsupported');
      return;
    }
    this.fileId = fileId;

    // Зависший/недоступный OPFS не должен мешать открытию по сети.
    const cached = await withTimeout(this.bookFiles.get(fileId, bookFormat), OPFS_TIMEOUT_MS, 'чтение OPFS-кэша').catch(
      () => null
    );
    if (cached) {
      await this.openBook(host, cached, bookFormat);
      return;
    }
    this.http
      .get(url, { responseType: 'blob' })
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: (blob) => {
          // Кэш пишется фоном: открытию книги он не нужен.
          void this.bookFiles.put(fileId, bookFormat, blob);
          void this.openBook(host, blob, bookFormat);
        },
        error: (err: unknown) => {
          const status = err instanceof HttpErrorResponse ? err.status : 0;
          this.state.set(status === 404 || status === 410 ? 'missing' : 'error');
        }
      });
  }

  private async openBook(host: HTMLElement, blob: Blob, format: string): Promise<void> {
    try {
      // Имя файла важно: FB2 движок определяет по расширению, EPUB — по сигнатуре zip.
      const file = new File([blob], `book.${format}`);
      const [book, saved] = await withTimeout(
        Promise.all([
          this.engine.open(host, file, {
            onRelocate: (location) => this.onRelocate(location),
            onLoad: (doc) => this.attachDocInput(doc),
            onRendererRelocate: (detail) => this.onRendererRelocate(detail),
            onFootnoteBeforeRender: (view) => this.onFootnoteBeforeRender(view),
            onFootnote: (detail) => this.footnote.set(detail),
            navigateFootnotes: () => this.prefsService.prefs().footnoteMode === 'navigate',
            onHistoryChange: (canGoBack, canGoForward) => {
              this.canGoBack.set(canGoBack);
              this.canGoForward.set(canGoForward);
            }
          }),
          // Позиция грузится параллельно с движком; её сбой (например,
          // заблокированный upgrade IndexedDB) не должен мешать открытию.
          this.savedPosition()
        ]),
        ENGINE_TIMEOUT_MS,
        'открытие книги'
      );
      this.title.set(metadataText(book.metadata?.title));
      this.toc.set(book.toc ?? []);
      // Стили и режим — до init, чтобы первая страница сразу была в теме.
      this.applyPrefs();
      await withTimeout(this.engine.init(saved?.cfi ?? null), ENGINE_TIMEOUT_MS, 'показ первой страницы');
      this.state.set('ready');
    } catch (err) {
      console.error('reader: не удалось открыть книгу', err);
      this.state.set(err instanceof ReaderStepTimeoutError ? 'error' : 'unsupported');
    }
  }

  /**
   * Позиция для открытия книги: локальная (SignalDB) и серверная сходятся
   * по LWW — чтение на другом устройстве подхватывается автоматически.
   * Победившая серверная позиция фиксируется локально с ИСХОДНЫМ updatedAt
   * (перезапись свежей меткой сломала бы LWW). Любой сбой (IndexedDB,
   * сеть, таймаут) — не препятствие: книга открывается с начала.
   */
  private async savedPosition(): Promise<ReaderPosition | null> {
    const [local, server] = await Promise.all([
      withTimeout(this.positions.positionOf(this.fileId), POSITION_TIMEOUT_MS, 'загрузка позиции').catch(() => null),
      this.reading.progressOf(this.fileId)
    ]);
    const serverCfi = server ? cfiFromLocator(server.locator) : null;
    const serverPosition: ReaderPosition | null =
      server && serverCfi && server.updatedAt
        ? { cfi: serverCfi, fraction: server.fraction ?? 0, updatedAt: server.updatedAt }
        : null;
    const winner = pickFresher(local, serverPosition);
    if (winner && winner === serverPosition) {
      await this.positions
        .save(this.fileId, serverPosition.cfi, serverPosition.fraction, serverPosition.updatedAt)
        .catch(() => null);
    }
    return winner;
  }

  /**
   * Запоминает края текущей секции (патч paginator). Автоматического
   * перехода при достижении конца НЕТ намеренно: он «выдёргивал» до
   * прочтения последнего абзаца. Переход — осознанный: ещё один тик колеса
   * на краю (onDocWheel) или вертикальный свайп за край (onDocPointerUp),
   * плюс клик-зоны и клавиатура. Пагинатор держит одну секцию, поэтому
   * нативный скролл в её конце просто упирается.
   */
  private onRendererRelocate(detail: RendererRelocateDetail): void {
    if (detail.atStart !== undefined) {
      this.edges.atStart = detail.atStart;
    }
    if (detail.atEnd !== undefined) {
      this.edges.atEnd = detail.atEnd;
    }
  }

  private onRelocate(location: ReaderLocation): void {
    const fraction = location.fraction ?? 0;
    this.progress.set(Math.round(fraction * 100));
    this.currentTocHref.set(location.tocItem?.href ?? '');
    if (this.fileId && location.cfi) {
      if (this.positionSaveTimer !== null) {
        clearTimeout(this.positionSaveTimer);
      }
      const cfi = location.cfi;
      this.lastPosition = { cfi, fraction };
      this.positionSaveTimer = setTimeout(() => {
        this.positionSaveTimer = null;
        void this.savePosition(cfi, fraction);
      }, POSITION_SAVE_DEBOUNCE_MS);
    }
  }

  /**
   * Локальная запись мгновенна (SignalDB), серверный push — отдельным
   * длинным debounce: серия листаний схлопывается в один PUT.
   */
  private async savePosition(cfi: string, fraction: number): Promise<void> {
    const saved = await this.positions.save(this.fileId, cfi, fraction).catch(() => null);
    if (saved) {
      this.schedulePush({ cfi, fraction, updatedAt: saved.updatedAt });
    }
  }

  private schedulePush(position: { cfi: string; fraction: number; updatedAt: string }): void {
    if (!this.reading.enabled()) {
      return;
    }
    this.pendingPush = position;
    if (this.pushTimer !== null) {
      clearTimeout(this.pushTimer);
    }
    this.pushTimer = setTimeout(() => {
      this.pushTimer = null;
      void this.flushPush();
    }, SERVER_PUSH_DEBOUNCE_MS);
  }

  /** Немедленная отправка ожидающей позиции на сервер (таймер/уход со страницы). */
  private async flushPush(): Promise<void> {
    const pending = this.pendingPush;
    this.pendingPush = null;
    if (!pending) {
      return;
    }
    const result = await this.reading.pushProgress(this.fileId, pending.cfi, pending.fraction, pending.updatedAt);
    if (result && !result.applied) {
      // LWW отклонил запись: на другом устройстве позиция свежее. Открытую
      // книгу не дёргаем (читатель на месте), но локальную запись сходим к
      // серверной — при следующем открытии возьмётся она.
      const cfi = cfiFromLocator(result.progress.locator);
      if (cfi && result.progress.updatedAt) {
        await this.positions
          .save(this.fileId, cfi, result.progress.fraction ?? 0, result.progress.updatedAt)
          .catch(() => null);
      }
    }
  }

  /** Flush позиции при уничтожении страницы: локальная запись + push по цепочке. */
  private async flushPosition(): Promise<void> {
    if (this.lastPosition) {
      const { cfi, fraction } = this.lastPosition;
      this.lastPosition = null;
      const saved = await this.positions.save(this.fileId, cfi, fraction).catch(() => null);
      if (saved) {
        this.pendingPush = { cfi, fraction, updatedAt: saved.updatedAt };
      }
    }
    await this.flushPush();
  }

  /**
   * Обработчики ввода внутри документа книги (iframe): клик по краям
   * листает, колесо листает/скроллит. Вешаются на каждую загруженную
   * секцию — события через границу iframe не всплывают.
   */
  private attachDocInput(doc: Document): void {
    doc.addEventListener('click', (event) => this.onDocClick(doc, event));
    doc.addEventListener('wheel', (event) => this.onDocWheel(event), { passive: false });
    doc.addEventListener('pointerdown', (event) => this.onDocPointerDown(event));
    doc.addEventListener('pointerup', (event) => this.onDocPointerUp(doc, event));
    // Нативный drag (картинки) отменяет pointer-последовательность.
    doc.addEventListener('pointercancel', () => {
      this.swipeStart = null;
    });
  }

  /**
   * Клики по полям страницы. Поля — области пагинатора ВНЕ iframe книги
   * (~полоса margin+gap у краёв), клики по ним до документа книги не
   * доходят и без этого обработчика были мёртвой зоной; клики внутри
   * iframe сюда не всплывают, так что двойного срабатывания нет.
   */
  protected onStageClick(event: MouseEvent): void {
    // Свайп, отпущенный над полем, порождает клик здесь — гасим, как в книге.
    if (this.suppressClick) {
      this.suppressClick = false;
      return;
    }
    if (!this.prefsService.prefs().clickTurn) {
      return;
    }
    const stage = this.stage()?.nativeElement;
    const rect = stage?.getBoundingClientRect();
    if (!rect || !rect.width) {
      return;
    }
    const x = (event.clientX - rect.left) / rect.width;
    if (x <= CLICK_ZONE_FRACTION) {
      this.engine.goLeft();
    } else if (x >= 1 - CLICK_ZONE_FRACTION) {
      this.engine.goRight();
    }
  }

  private onDocClick(doc: Document, event: MouseEvent): void {
    // Клик, порождённый свайпом мышью, уже обработан как листание.
    if (this.suppressClick) {
      this.suppressClick = false;
      return;
    }
    if (!this.prefsService.prefs().clickTurn) {
      return;
    }
    const target = event.target as HTMLElement | null;
    // Ссылки обрабатывает движок; выделение текста не должно листать.
    if (target?.closest('a')) {
      return;
    }
    const selection = doc.defaultView?.getSelection();
    if (selection && !selection.isCollapsed) {
      return;
    }
    // В постраничном режиме iframe шириной со ВСЮ книгу (страницы — колонки
    // одной ленты, контейнер её скроллит), поэтому clientX — позиция во всей
    // ленте. Переводим клик во вьюпорт родителя через положение iframe —
    // получаем позицию на ВИДИМОЙ странице.
    const frame = doc.defaultView?.frameElement;
    const parentWindow = doc.defaultView?.parent;
    const width = parentWindow?.innerWidth ?? 0;
    if (!frame || !width) {
      return;
    }
    const x = (event.clientX + frame.getBoundingClientRect().left) / width;
    if (x <= CLICK_ZONE_FRACTION) {
      this.engine.goLeft();
    } else if (x >= 1 - CLICK_ZONE_FRACTION) {
      this.engine.goRight();
    }
  }

  /**
   * Свайп/перетаскивание. В постраничном режиме тач-свайп уже делает
   * пагинатор (drag + snap) — там обрабатываем только мышь; в режиме
   * прокрутки — тач (горизонтальный свайп листает главы, вертикаль
   * остаётся нативным скроллом) и мышь.
   */
  private onDocPointerDown(event: PointerEvent): void {
    const prefs = this.prefsService.prefs();
    if (!prefs.swipeTurn || !event.isPrimary) {
      return;
    }
    if (event.pointerType === 'touch' && prefs.flow === 'paginated') {
      return;
    }
    if ((event.target as HTMLElement | null)?.closest('a')) {
      return;
    }
    this.swipeStart = { x: event.clientX, y: event.clientY, time: Date.now() };
  }

  private onDocPointerUp(doc: Document, event: PointerEvent): void {
    const start = this.swipeStart;
    this.swipeStart = null;
    if (!start || !this.prefsService.prefs().swipeTurn) {
      return;
    }
    const dx = event.clientX - start.x;
    const dy = event.clientY - start.y;
    if (Date.now() - start.time > SWIPE_MAX_MS) {
      return;
    }
    const horizontal = Math.abs(dx) >= SWIPE_MIN_PX && Math.abs(dx) >= Math.abs(dy) * SWIPE_DOMINANCE;
    const vertical = Math.abs(dy) >= SWIPE_MIN_PX && Math.abs(dy) >= Math.abs(dx) * SWIPE_DOMINANCE;
    if (!horizontal && !vertical) {
      return;
    }
    // Протаскивание с выделением текста — не свайп… кроме быстрого флика:
    // на десктопе любой drag по тексту выделяет, и без этого послабления
    // мышиный свайп не срабатывает никогда. Случайное выделение снимаем.
    const selection = doc.defaultView?.getSelection();
    if (selection && !selection.isCollapsed) {
      if (Date.now() - start.time > SWIPE_FLICK_MS) {
        return;
      }
      selection.removeAllRanges();
    }
    // Клик после протаскивания мышью стреляет всегда — гасим его, иначе
    // клик-зона долистает второй раз (click приходит до таймера).
    this.suppressClick = true;
    setTimeout(() => {
      this.suppressClick = false;
    }, 0);
    if (horizontal) {
      // Физическое направление: свайп влево открывает контент справа;
      // goLeft/goRight сами разруливают RTL книги.
      if (dx < 0) {
        this.engine.goRight();
      } else {
        this.engine.goLeft();
      }
      return;
    }
    // Вертикальный свайп «за край» в режиме прокрутки — переход главы.
    // На краю нативный скролл жест не потребляет (скроллить некуда),
    // поэтому pointer-события доходят до нас; в середине главы браузер
    // забирает жест скроллом (pointercancel) и сюда мы не попадаем.
    if (this.prefsService.prefs().flow === 'scrolled') {
      if (dy < 0 && this.edges.atEnd) {
        this.engine.next();
      } else if (dy > 0 && this.edges.atStart) {
        this.engine.prev();
      }
    }
  }

  private onDocWheel(event: WheelEvent): void {
    // Ctrl+колесо — зум браузера, не трогаем.
    if (event.ctrlKey || !this.prefsService.prefs().wheelTurn) {
      return;
    }
    event.preventDefault();
    // Firefox отдаёт дельты строками (deltaMode=1) — нормализуем в px.
    const delta = event.deltaMode === 1 ? event.deltaY * 16 : event.deltaY;
    if (this.prefsService.prefs().flow === 'scrolled') {
      // На краю главы скроллить некуда (глава в один экран или уже на краю)
      // — колесо листает главы, иначе такая глава «запирала» читалку.
      // Cooldown — от инерции колеса, чтобы не перескочить несколько глав.
      const atEdge = delta > 0 ? this.edges.atEnd : this.edges.atStart;
      if (atEdge) {
        const now = Date.now();
        if (now < this.wheelCooldownUntil) {
          return;
        }
        this.wheelCooldownUntil = now + WHEEL_COOLDOWN_MS;
        if (delta > 0) {
          this.engine.next();
        } else {
          this.engine.prev();
        }
        return;
      }
      // Колесо над iframe не достаёт до скролл-контейнера движка — крутим
      // его сами (кламп к реальным границам — патч paginator).
      this.engine.scrollBy(delta);
      return;
    }
    const now = Date.now();
    if (now < this.wheelCooldownUntil) {
      return;
    }
    this.wheelAccum += delta;
    if (Math.abs(this.wheelAccum) >= WHEEL_THRESHOLD) {
      if (this.wheelAccum > 0) {
        this.engine.next();
      } else {
        this.engine.prev();
      }
      this.wheelAccum = 0;
      this.wheelCooldownUntil = now + WHEEL_COOLDOWN_MS;
    }
  }

  protected onSeek(value: number | number[]): void {
    if (typeof value === 'number') {
      this.engine.goToFraction(value / 100);
    }
  }

  /**
   * Попап сноски: стили текущей темы и переходы по ссылкам внутри неё.
   * Вью обязан попасть в DOM ДО goTo движка (поэтому оверлей постоянно в
   * DOM, скрыт классом): detached-iframe не грузится, а при вставке в DOM
   * перезагружается — пагинатор попапа падал с contentDocument === null.
   */
  private onFootnoteBeforeRender(view: FoliateView): void {
    view.style.display = 'block';
    view.style.width = '100%';
    view.style.height = '100%';
    // Ссылка внутри сноски — переход в основном виде с закрытием попапа.
    view.addEventListener('link', (event) => {
      event.preventDefault();
      const href = (event as CustomEvent<{ href: string }>).detail.href;
      this.closeFootnote();
      this.engine.goTo(href);
    });
    view.renderer.setAttribute('flow', 'scrolled');
    view.renderer.setAttribute('margin', '12px');
    // Документ попапа прозрачен при фон-картинке — её рисует лист (footnoteVars).
    view.renderer.setStyles(bookStyles(this.prefsService.prefs()));
    this.footnoteHost()?.nativeElement.append(view as unknown as HTMLElement);
  }

  protected closeFootnote(): void {
    const note = this.footnote();
    if (note) {
      (note.view as unknown as { close?: () => void }).close?.();
      (note.view as unknown as HTMLElement).remove?.();
      this.footnote.set(null);
    }
  }

  /** Кнопка «перейти к сноске»: обычный переход к её месту в книге. */
  protected goToFootnote(note: FootnoteDetail): void {
    this.closeFootnote();
    this.engine.goTo(note.href);
  }

  protected goToTocItem(item: TocItem): void {
    if (item.href) {
      this.engine.goTo(item.href);
      this.tocOpen.set(false);
    }
  }

  protected changeFontSize(delta: number): void {
    this.prefsService.update({ fontSize: this.prefsService.prefs().fontSize + delta });
  }

  /** Файл фон-картинки произвольной темы → dataURL в настройках. */
  protected onCustomImageFile(event: Event): void {
    const input = event.target as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    if (!file || !file.type.startsWith('image/')) {
      return;
    }
    const reader = new FileReader();
    reader.onload = () => {
      const dataUrl = typeof reader.result === 'string' ? reader.result : '';
      if (dataUrl && dataUrl.length <= READER_CUSTOM_IMAGE_MAX_CHARS) {
        this.prefsService.updateCustom({ image: dataUrl });
      }
    };
    reader.readAsDataURL(file);
  }

  /** URL картинки в текстовом поле; dataURL полем не редактируем. */
  protected customImageUrl(): string {
    const image = this.prefsService.prefs().custom.image;
    return image.startsWith('data:') ? '' : image;
  }

  protected onCustomImageUrl(value: string): void {
    this.prefsService.updateCustom({ image: value.trim() });
  }

  protected onKeydown(event: KeyboardEvent): void {
    // Открытая сноска: Escape закрывает, листание заблокировано.
    if (this.footnote()) {
      if (event.key === 'Escape') {
        event.preventDefault();
        this.closeFootnote();
      }
      return;
    }
    // Не листаем книгу, пока открыт дровер или фокус в поле ввода.
    if (this.tocOpen() || this.settingsOpen()) {
      return;
    }
    const target = event.target as HTMLElement | null;
    if (target && ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName)) {
      return;
    }
    switch (event.key) {
      case 'ArrowLeft':
      case 'PageUp':
        event.preventDefault();
        this.engine.prev();
        break;
      case 'ArrowRight':
      case 'PageDown':
      case ' ':
        event.preventDefault();
        this.engine.next();
        break;
    }
  }
}
