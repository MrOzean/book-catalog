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

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzModalModule } from 'ng-zorro-antd/modal';
import { NzOptionComponent, NzOptionGroupComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzResultComponent } from 'ng-zorro-antd/result';
import { NzSliderComponent } from 'ng-zorro-antd/slider';
import { NzSpinComponent } from 'ng-zorro-antd/spin';

import { BookFileStore } from '@app/services/books/book-file-store';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { downloadUrl } from '@app/services/format';
import { NetworkStatus } from '@app/services/network-status.service';
import {
  ReadingStateService,
  cfiFromLocator,
  pickFresher,
  toLocator
} from '@app/services/reading/reading.service';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { ColorInput } from '@app/ui/color-input/color-input';
import { RadioGroup } from '@app/ui/radio-group/radio-group';
import { Textarea } from '@app/ui/textarea/textarea';
import { LanguageService } from '@app/services/i18n/language.service';
import { metadataText } from '../../book-metadata';
import { bookStyles, customFontFaceCss, fontStack, READER_FONTS, themePalette } from '../../book-styles';
import { AnnotationHit, FootnoteDetail, ReaderEngine, ReaderSectionInfo } from '../../reader-engine';
import { ReaderAnnotationDoc, ReaderAnnotationsStore } from '../../reader-annotations';
import { AnnotationGroup, HIGHLIGHT_COLORS, ReaderAnnotationItem } from '../../annotation-types';
import { ReaderAnnotationsDrawer } from '../../annotations-drawer/annotations-drawer';
import { computePopupLayout, PopupAnchor } from '../../popup-layout';
import {
  customFontNameOf,
  defaultCustomFontName,
  fontFormatOf,
  newCustomFontId,
  READER_CUSTOM_FONT_MAX_BYTES,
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
  ReaderBuiltinFont,
  ReaderCustomFont,
  ReaderFont,
  ReaderPrefsService
} from '../../reader-prefs';
import { ReaderPosition, ReaderPositionService } from '../../reader-position';
import { ReadingPrefs } from '@app/modules/reading/reading-prefs';
import { isReadableFormat, SERVER_CONVERTED_FORMATS } from '../../readable-formats';
import { compare as compareCfi } from '../../vendor/foliate-js/epubcfi.js';
import type {
  Location as ReaderLocation,
  RendererRelocateDetail,
  TocItem,
  View as FoliateView
} from '../../vendor/foliate-js/view';

/** Состояние загрузки книги. */
type ReaderState = 'loading' | 'ready' | 'missing' | 'unsupported' | 'error' | 'offline';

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

/** Лимит снимка выделенного текста (зеркало серверного reading.MaxExcerptSize). */
const EXCERPT_MAX_CHARS = 500;
/** Debounce selectionchange: событие стреляет на каждый сдвиг выделения. */
const SELECTION_DEBOUNCE_MS = 250;

/** Черновик выделения для попапа: якорь + позиция в координатах stage-wrap. */
interface SelectionDraft {
  cfi: string;
  text: string;
  x: number;
  y: number;
  /** false — места сверху нет, попап показывается под выделением. */
  above: boolean;
  /** Объединённый bbox выделения — для точного клампа после измерения попапа. */
  anchor?: PopupAnchor;
}

/** Попап существующей аннотации (клик по выделению в тексте). */
interface AnnotationPeek {
  annotation: ReaderAnnotationItem;
  x: number;
  y: number;
  above: boolean;
  anchor?: PopupAnchor;
}

/** Черновик заметки в модалке: создание по выделению или правка. */
interface NoteDraft {
  mode: 'create' | 'edit';
  cfi?: string;
  excerpt?: string;
  annotationId?: string;
  text: string;
}

/** Снимок текста аннотации: без обрыва посередине слова на границе лимита. */
export function truncateExcerpt(text: string, max: number = EXCERPT_MAX_CHARS): string {
  const trimmed = text.trim();
  if (trimmed.length <= max) {
    return trimmed;
  }
  return `${trimmed.slice(0, max - 1).trimEnd()}…`;
}

/** Сравнение аннотаций по порядку в книге; битый CFI не роняет сортировку. */
function compareAnnotations(a: ReaderAnnotationItem, b: ReaderAnnotationItem): number {
  try {
    const result = compareCfi(a.cfi, b.cfi);
    if (result !== 0) {
      return result;
    }
  } catch {
    // Некорректный CFI — упорядочиваем по времени создания.
  }
  return a.createdAt.localeCompare(b.createdAt);
}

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
    NzModalModule,
    NzOptionComponent,
    NzOptionGroupComponent,
    NzResultComponent,
    NzSelectComponent,
    NzSliderComponent,
    NzSpinComponent,
    ColorInput,
    RadioGroup,
    Textarea,
    ReaderAnnotationsDrawer
  ],
  templateUrl: './reader.html',
  styleUrl: './reader.scss',
  host: {
    '(window:keydown)': 'onKeydown($event)',
    '(window:resize)': 'onWindowResize()'
  }
})
export class ReaderPage {
  private readonly route = inject(ActivatedRoute);
  private readonly http = inject(HttpClient);
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);
  private readonly destroyRef = inject(DestroyRef);
  private readonly bookFiles = inject(BookFileStore);
  private readonly downloads = inject(DownloadManager);
  private readonly network = inject(NetworkStatus);
  private readonly positions = inject(ReaderPositionService);
  private readonly reading = inject(ReadingStateService);
  private readonly annotationStore = inject(ReaderAnnotationsStore);
  private readonly sync = inject(SyncGateway);
  protected readonly engine = inject(ReaderEngine);
  protected readonly prefsService = inject(ReaderPrefsService);
  private readonly readingPrefs = inject(ReadingPrefs);
  protected readonly languageService = inject(LanguageService);

  private readonly stage = viewChild<ElementRef<HTMLElement>>('stage');
  private readonly stageWrap = viewChild<ElementRef<HTMLElement>>('stageWrap');
  private readonly footnoteHost = viewChild<ElementRef<HTMLElement>>('footnoteHost');
  private readonly selectionPopup = viewChild<ElementRef<HTMLElement>>('selectionPopup');
  private readonly peekPopup = viewChild<ElementRef<HTMLElement>>('peekPopup');
  private readonly headerBar = viewChild<ElementRef<HTMLElement>>('headerBar');

  protected readonly state = signal<ReaderState>('loading');
  protected readonly title = signal('');
  protected readonly toc = signal<TocItem[]>([]);
  /** Общий прогресс книги, % (0–100). */
  protected readonly progress = signal(0);
  /** href текущего пункта оглавления (подсветка в дровере). */
  protected readonly currentTocHref = signal('');
  protected readonly tocOpen = signal(false);
  protected readonly settingsOpen = signal(false);
  /** CFI текущей позиции (по relocate) — состояние кнопки закладки. */
  protected readonly currentCfi = signal('');
  /** Подпись текущей главы — excerpt закладки. */
  protected readonly currentTocLabel = signal('');
  /** Аннотации файла (закладки/выделения/заметки); гость — всегда пусто. */
  protected readonly annotations = signal<ReaderAnnotationItem[]>([]);
  protected readonly annotationsOpen = signal(false);
  /** Попап создания по выделению текста. */
  protected readonly selectionDraft = signal<SelectionDraft | null>(null);
  /** Попап существующей аннотации (клик по выделению в тексте). */
  protected readonly annotationPeek = signal<AnnotationPeek | null>(null);
  /** Модалка заметки (создание/правка). */
  protected readonly noteDraft = signal<NoteDraft | null>(null);
  protected readonly highlightColors = HIGHLIGHT_COLORS;
  /** Серверные личные данные доступны (гость — без аннотаций). */
  protected readonly annotationsEnabled = this.reading.enabled;
  /** Закладка на текущей позиции (точное совпадение CFI). */
  protected readonly bookmarked = computed(() =>
    this.annotations().some((item) => item.kind === 'bookmark' && item.cfi === this.currentCfi())
  );
  /** Аннотации в порядке чтения (по CFI), а не создания — для дровера. */
  protected readonly sortedAnnotations = computed(() => [...this.annotations()].sort(compareAnnotations));
  /** Порядок списка в дровере: по книге (группы по главам) или по дате создания. */
  protected readonly annotationSort = signal<'book' | 'date'>('book');
  /** Метаданные разделов книги (номер, % начала, заголовок главы). */
  protected readonly sectionMetas = signal<ReaderSectionInfo[]>([]);
  protected readonly sectionCount = computed(() => this.sectionMetas().length);
  protected readonly groupedAnnotations = computed<AnnotationGroup[]>(() => {
    const list = this.annotations();
    if (this.annotationSort() === 'date') {
      const items = [...list].sort((a, b) => b.createdAt.localeCompare(a.createdAt));
      return items.length ? [{ key: 'date', title: '', sectionIndex: null, items }] : [];
    }
    const metas = new Map(this.sectionMetas().map((meta) => [meta.index, meta]));
    const byKey = new Map<string, AnnotationGroup>();
    for (const item of [...list].sort(compareAnnotations)) {
      const key = item.sectionIndex !== null ? `sec-${item.sectionIndex}` : 'other';
      let group = byKey.get(key);
      if (!group) {
        const meta = item.sectionIndex !== null ? metas.get(item.sectionIndex) : undefined;
        const title = meta?.label ?? '';
        group = { key, title, sectionIndex: item.sectionIndex, items: [] };
        byKey.set(key, group);
      }
      group.items.push(item);
    }
    return [...byKey.values()].sort((a, b) => (a.sectionIndex ?? Infinity) - (b.sectionIndex ?? Infinity));
  });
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

  /** Встроенные варианты шрифта + системный по имени. */
  protected readonly fontOptions: readonly { value: ReaderBuiltinFont | 'system'; labelKey: string }[] = [
    { value: 'serif', labelKey: 'reader.font.serif' },
    { value: 'sans', labelKey: 'reader.font.sans' },
    { value: 'mono', labelKey: 'reader.font.mono' },
    { value: 'georgia', labelKey: 'reader.font.georgia' },
    { value: 'times', labelKey: 'reader.font.times' },
    { value: 'arial', labelKey: 'reader.font.arial' },
    { value: 'verdana', labelKey: 'reader.font.verdana' },
    { value: 'tahoma', labelKey: 'reader.font.tahoma' },
    { value: 'trebuchet', labelKey: 'reader.font.trebuchet' },
    { value: 'courier', labelKey: 'reader.font.courier' },
    { value: 'system', labelKey: 'reader.font.system' }
  ];
  /** Загруженные пользователем шрифты — отдельной группой в селекте. */
  protected readonly customFontOptions = computed(() =>
    this.prefsService.prefs().customFonts.map((font) => ({
      value: `custom:${font.id}` as const,
      label: font.name
    }))
  );

  private fileId = '';
  private bookFormat = 'fb2';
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
  private selectionTimer: ReturnType<typeof setTimeout> | null = null;
  /** Документ последнего выделения — снять выделение после создания аннотации. */
  private selectionDoc: Document | null = null;
  /** Момент открытия peek-попапа: клик, открывший его, не должен его же закрыть. */
  private peekOpenedAt = 0;
  /** CFI выделений, сейчас нарисованных в движке (для снятия устаревших). */
  private readonly drawnCfis = new Set<string>();
  private layoutFrame = 0;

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
    // Фоновый обмен с сервером мог заменить локальный id на серверный —
    // подтягиваем актуальный список из кэша, пока книга открыта.
    this.annotationStore.onSynced = (fileId) => {
      if (fileId === this.fileId) {
        void this.refreshLocalAnnotations();
      }
    };
    // Входящие изменения от других устройств (SyncGateway pull): обновляем
    // подсветку/дровер аннотаций открытой книги без перезагрузки страницы.
    const unsubscribeSync = this.sync.onDidApply((event) => {
      if (event.entityType === 'annotation' && event.entityId && this.fileId) {
        void this.annotationStore.listLocal(this.fileId).then((docs) => {
          if (docs.some((doc) => doc.id === event.entityId || event.operation === 'delete')) {
            void this.refreshLocalAnnotations();
          }
        });
      }
    });
    // После появления/смены попапа или шапки измеряем его реальные размеры.
    effect(() => {
      this.selectionDraft();
      this.annotationPeek();
      this.headerPeek();
      this.prefsService.prefs().annotationPopup;
      this.schedulePopupLayout();
    });
    // Регистрируем загруженные шрифты в родительском документе: пункты селекта
    // и строка предпросмотра рисуются реальной гарнитурой ещё до выбора.
    let fontStyleEl: HTMLStyleElement | null = null;
    effect(() => {
      const fonts = this.prefsService.prefs().customFonts;
      if (typeof document === 'undefined') {
        return;
      }
      if (!fonts.length) {
        fontStyleEl?.remove();
        fontStyleEl = null;
        return;
      }
      if (!fontStyleEl) {
        fontStyleEl = document.createElement('style');
        fontStyleEl.dataset['readerCustomFonts'] = '';
        document.head.append(fontStyleEl);
      }
      fontStyleEl.textContent = fonts.map((font) => customFontFaceCss(font)).join('\n');
    });
    this.destroyRef.onDestroy(() => {
      fontStyleEl?.remove();
      unsubscribeSync();
      if (this.annotationStore.onSynced) {
        this.annotationStore.onSynced = undefined;
      }
      if (this.layoutFrame) {
        cancelAnimationFrame(this.layoutFrame);
        this.layoutFrame = 0;
      }
      if (this.positionSaveTimer !== null) {
        clearTimeout(this.positionSaveTimer);
        this.positionSaveTimer = null;
      }
      if (this.pushTimer !== null) {
        clearTimeout(this.pushTimer);
        this.pushTimer = null;
      }
      if (this.selectionTimer !== null) {
        clearTimeout(this.selectionTimer);
        this.selectionTimer = null;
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
    const css = bookStyles(prefs);
    this.engine.setStyles(css);
    // Открытый попап сноски живёт отдельным view — держим его стили в синхроне.
    this.footnote()?.view.renderer.setStyles(css);
    this.engine.setFlow(prefs.flow);
    this.engine.setColumns(prefs.columns);
    this.engine.setMargin(prefs.margin);
    this.engine.setMaxInlineSize(prefs.maxInlineSize);
  }

  /** Стек текущего шрифта — для живого предпросмотра в настройках. */
  protected currentFontStack(): string {
    return fontStack(this.prefsService.prefs());
  }

  /** Стек встроенного варианта списка — подпись пункта его же гарнитурой. */
  protected fontStackFor(font: ReaderBuiltinFont): string {
    return READER_FONTS[font];
  }

  /** Множественная загрузка своих шрифтов прямо в браузере (IndexedDB). */
  protected onCustomFontFiles(event: Event): void {
    const input = event.target as HTMLInputElement;
    const files = Array.from(input.files ?? []);
    input.value = '';
    if (!files.length) {
      return;
    }
    const valid: { file: File; format: NonNullable<ReturnType<typeof fontFormatOf>> }[] = [];
    let tooLarge = false;
    for (const file of files) {
      const format = fontFormatOf(file.name);
      if (!format) {
        this.message.warning(this.transloco.translate('reader.customFont.invalid', { name: file.name }));
        continue;
      }
      if (file.size > READER_CUSTOM_FONT_MAX_BYTES) {
        tooLarge = true;
        continue;
      }
      valid.push({ file, format });
    }
    if (tooLarge) {
      this.message.warning(this.transloco.translate('reader.customFont.tooLarge'));
    }
    for (const { file, format } of valid) {
      const reader = new FileReader();
      reader.onload = () => {
        const data = typeof reader.result === 'string' ? reader.result : '';
        if (!data) {
          return;
        }
        const font: ReaderCustomFont = {
          id: newCustomFontId(),
          name: defaultCustomFontName(file.name),
          fileName: file.name,
          format,
          data
        };
        this.prefsService.update({
          customFonts: [...this.prefsService.prefs().customFonts, font],
          font: `custom:${font.id}`
        });
      };
      reader.readAsDataURL(file);
    }
  }

  /** Переименование семейства загруженного шрифта. */
  protected onCustomFontName(id: string, value: string): void {
    const name = customFontNameOf(value);
    if (name) {
      this.prefsService.updateCustomFont(id, { name });
    }
  }

  protected removeCustomFont(id: string): void {
    this.prefsService.removeCustomFont(id);
  }

  /** Имя системного шрифта — вариант для уже установленных в ОС шрифтов. */
  protected onSystemFontName(value: string): void {
    this.prefsService.update({ systemFontName: value });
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
    this.bookFormat = bookFormat;

    // Зависший/недоступный OPFS не должен мешать открытию по сети.
    const cached = await withTimeout(this.bookFiles.get(fileId, bookFormat), OPFS_TIMEOUT_MS, 'чтение OPFS-кэша').catch(
      () => null
    );
    if (cached) {
      await this.openBook(host, cached, bookFormat);
      return;
    }
    if (!this.network.online()) {
      this.state.set('offline');
      return;
    }
    this.http
      .get(url, { responseType: 'blob' })
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: (blob) => {
          // Кэш пишется фоном: открытию книги он не нужен.
          void this.bookFiles.put(fileId, bookFormat, blob);
          void this.openBook(host, blob, bookFormat).then(() => {
            // Автозагрузка при чтении (настройка в профиле): регистрируем
            // уже скачанный blob без повторного сетевого запроса.
            if (this.readingPrefs.autoDownloadOnRead() && this.reading.enabled()) {
              void this.downloads.registerDownloaded(
                {
                  publicationId: this.route.snapshot.queryParamMap.get('publication') ?? '',
                  fileId,
                  format: bookFormat,
                  title: this.title()
                },
                blob
              );
            }
          });
        },
        error: (err: unknown) => {
          const status = err instanceof HttpErrorResponse ? err.status : 0;
          this.state.set(status === 0 ? 'offline' : status === 404 || status === 410 ? 'missing' : 'error');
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
            onAnnotationHit: (hit) => this.onAnnotationHit(hit),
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
      this.sectionMetas.set(this.engine.sectionMetas());
      // Стили и режим — до init, чтобы первая страница сразу была в теме.
      this.applyPrefs();
      await withTimeout(this.engine.init(saved?.cfi ?? null), ENGINE_TIMEOUT_MS, 'показ первой страницы');
      this.state.set('ready');
      // Аннотации — фоном: чтение не ждёт их загрузки, отрисовка догонит
      // (движок перерисовывает реестр на каждой загруженной секции).
      void this.loadAnnotations();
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
    this.currentCfi.set(location.cfi ?? '');
    this.currentTocLabel.set(location.tocItem?.label ?? '');
    // Перелистнули — попапы аннотаций «повисли» бы над чужим текстом.
    this.selectionDraft.set(null);
    this.annotationPeek.set(null);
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
   * Локальная запись мгновенна (SignalDB), постановка в outbox SyncGateway —
   * отдельным длинным debounce: серия листаний схлопывается в одну операцию.
   */
  private async savePosition(cfi: string, fraction: number): Promise<void> {
    const saved = await this.positions
      .save(this.fileId, cfi, fraction, undefined, { dirty: this.reading.enabled() })
      .catch(() => null);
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

  /** Постановка ожидающей позиции в outbox SyncGateway (таймер/уход со страницы). */
  private async flushPush(): Promise<void> {
    const pending = this.pendingPush;
    this.pendingPush = null;
    if (!pending || !this.reading.enabled()) {
      return;
    }
    // LWW-конфликт и схождение локальной записи с серверной выполняет
    // SyncGateway по ответу push/pull — открытую книгу он не дёргает.
    await this.sync.enqueue({
      entityType: 'progress',
      entityId: this.fileId,
      operation: 'upsert',
      updatedAt: pending.updatedAt,
      data: {
        locator: toLocator(pending.cfi),
        fraction: pending.fraction,
        format: this.bookFormat
      }
    });
  }

  /** Flush позиции при уничтожении страницы: локальная запись + push по цепочке. */
  private async flushPosition(): Promise<void> {
    if (this.lastPosition) {
      const { cfi, fraction } = this.lastPosition;
      this.lastPosition = null;
      const saved = await this.positions
        .save(this.fileId, cfi, fraction, undefined, { dirty: this.reading.enabled() })
        .catch(() => null);
      if (saved) {
        this.pendingPush = { cfi, fraction, updatedAt: saved.updatedAt };
      }
    }
    await this.flushPush();
    if (this.reading.enabled()) {
      await this.sync.syncNow();
    }
  }

  /**
   * Загружает аннотации: сначала мгновенно из локального кэша (IndexedDB),
   * затем сверяет с сервером в фоне. Сбой сети не мешает чтению и офлайн-правкам.
   */
  private async loadAnnotations(): Promise<void> {
    if (!this.annotationsEnabled() || !this.fileId) {
      return;
    }
    const fileId = this.fileId;
    const local = await this.annotationStore.listLocal(fileId);
    if (this.fileId !== fileId) {
      return;
    }
    this.applyAnnotations(local);
    const merged = await this.annotationStore.reconcile(fileId);
    if (this.fileId !== fileId) {
      return;
    }
    this.applyAnnotations(merged);
  }

  /** Подтягивает локальный кэш после фоновой синхронизации (смена temp-id на серверный). */
  private async refreshLocalAnnotations(): Promise<void> {
    if (!this.annotationsEnabled() || !this.fileId) {
      return;
    }
    const fileId = this.fileId;
    const local = await this.annotationStore.listLocal(fileId);
    if (this.fileId === fileId) {
      this.applyAnnotations(local);
    }
  }

  private applyAnnotations(docs: ReaderAnnotationDoc[]): void {
    const items = docs.map((doc) => this.toItem(doc));
    this.annotations.set(items);
    const active = new Set<string>();
    for (const item of items) {
      if (item.kind !== 'bookmark') {
        active.add(item.cfi);
        this.drawAnnotation(item);
      }
    }
    for (const cfi of this.drawnCfis) {
      if (!active.has(cfi)) {
        this.engine.removeAnnotation(cfi);
      }
    }
    this.drawnCfis.clear();
    for (const cfi of active) {
      this.drawnCfis.add(cfi);
    }
    void this.resolveAnnotationFractions(items);
  }

  /** Уточняет процент каждой аннотации по её реальной позиции внутри раздела. */
  private async resolveAnnotationFractions(items: ReaderAnnotationItem[]): Promise<void> {
    const fileId = this.fileId;
    const resolved = await Promise.all(
      items.map(async (item) => [item.id, await this.engine.fractionOfCFI(item.cfi)] as const)
    );
    if (this.fileId !== fileId) {
      return;
    }
    const fractions = new Map(resolved.filter((entry): entry is readonly [string, number] => entry[1] !== null));
    if (!fractions.size) {
      return;
    }
    this.annotations.update((list) =>
      list.map((item) => (fractions.has(item.id) ? { ...item, fraction: fractions.get(item.id)! } : item))
    );
  }

  private toItem(doc: ReaderAnnotationDoc): ReaderAnnotationItem {
    const cfi = cfiFromLocator(doc.locator) ?? '';
    const sectionIndex = cfi ? this.engine.sectionIndexOf(cfi) : null;
    const fraction =
      sectionIndex !== null ? (this.sectionMetas().find((meta) => meta.index === sectionIndex)?.fraction ?? null) : null;
    return {
      id: doc.id,
      kind: doc.kind,
      cfi,
      color: doc.color,
      excerpt: doc.excerpt,
      body: doc.body,
      createdAt: doc.createdAt,
      sectionIndex,
      fraction
    };
  }

  /** Отрисовка в тексте: выделения/заметки — заливкой; закладки не рисуются. */
  private drawAnnotation(item: ReaderAnnotationItem): void {
    if (item.kind === 'bookmark') {
      return;
    }
    this.drawnCfis.add(item.cfi);
    this.engine.addAnnotation({ value: item.cfi, kind: item.kind, color: item.color });
  }

  /**
   * Объединённый bbox диапазона в координатах stage-wrap. Начальная оценка
   * позиции сразу держится в безопасных границах; после рендера попапа
   * positionFloatingPopups() уточняет её по реальной высоте.
   */
  private popupPosition(doc: Document, range: Range): { x: number; y: number; above: boolean; anchor: PopupAnchor } | null {
    const frame = doc.defaultView?.frameElement;
    const wrap = this.stageWrap()?.nativeElement;
    if (!frame || !wrap) {
      return null;
    }
    const frameRect = frame.getBoundingClientRect();
    const wrapRect = wrap.getBoundingClientRect();
    const rect = range.getBoundingClientRect();
    const x = frameRect.left - wrapRect.left + rect.left;
    const y = frameRect.top - wrapRect.top + rect.top;
    const bottom = frameRect.top - wrapRect.top + rect.bottom;
    const topInset = this.prefsService.prefs().header === 'hidden' && this.headerPeek()
      ? (this.headerBar()?.nativeElement.offsetHeight ?? 0)
      : 0;
    const maxX = Math.max(wrapRect.width - 240 - 8, 8);
    return {
      x: Math.min(Math.max(x, 8), maxX),
      y: Math.max(y, topInset + 8),
      above: y >= topInset + 96,
      anchor: { x, y, bottom, width: rect.width }
    };
  }

  private schedulePopupLayout(): void {
    if (this.layoutFrame || this.prefsService.prefs().annotationPopup !== 'floating') {
      return;
    }
    if (typeof requestAnimationFrame === 'undefined') {
      this.positionFloatingPopups();
      return;
    }
    this.layoutFrame = requestAnimationFrame(() => {
      this.layoutFrame = 0;
      this.positionFloatingPopups();
    });
  }

  /** Точный кламп плавающих попапов по их измеренным размерам и высоте шапки. */
  private positionFloatingPopups(): void {
    if (this.prefsService.prefs().annotationPopup !== 'floating') {
      return;
    }
    const wrap = this.stageWrap()?.nativeElement;
    if (!wrap) {
      return;
    }
    const wrapRect = wrap.getBoundingClientRect();
    if (!wrapRect.width || !wrapRect.height) {
      return;
    }
    const topInset = this.prefsService.prefs().header === 'hidden' && this.headerPeek()
      ? (this.headerBar()?.nativeElement.offsetHeight ?? 0)
      : 0;
    const viewport = { width: wrapRect.width, height: wrapRect.height, topInset };

    const draft = this.selectionDraft();
    const draftEl = this.selectionPopup()?.nativeElement;
    if (draft?.anchor && draftEl) {
      const layout = computePopupLayout(
        draft.anchor,
        { width: draftEl.offsetWidth, height: draftEl.offsetHeight },
        viewport
      );
      if (draft.x !== layout.left || draft.y !== layout.top || draft.above !== !layout.below) {
        this.selectionDraft.update((current) => (current ? { ...current, ...layout, above: !layout.below } : current));
      }
    }

    const peek = this.annotationPeek();
    const peekEl = this.peekPopup()?.nativeElement;
    if (peek?.anchor && peekEl) {
      const layout = computePopupLayout(
        peek.anchor,
        { width: peekEl.offsetWidth, height: peekEl.offsetHeight },
        viewport
      );
      if (peek.x !== layout.left || peek.y !== layout.top || peek.above !== !layout.below) {
        this.annotationPeek.update((current) => (current ? { ...current, ...layout, above: !layout.below } : current));
      }
    }
  }

  protected onWindowResize(): void {
    this.schedulePopupLayout();
  }

  /** Выделение текста в книге: показать/спрятать попап создания аннотации. */
  private onDocSelectionChange(doc: Document): void {
    if (this.selectionTimer !== null) {
      clearTimeout(this.selectionTimer);
    }
    this.selectionTimer = setTimeout(() => {
      this.selectionTimer = null;
      this.updateSelectionDraft(doc);
    }, SELECTION_DEBOUNCE_MS);
  }

  private updateSelectionDraft(doc: Document): void {
    if (!this.annotationsEnabled() || this.state() !== 'ready') {
      return;
    }
    const selection = doc.getSelection();
    const text = selection?.toString().trim() ?? '';
    if (!selection || selection.isCollapsed || selection.rangeCount === 0 || !text) {
      this.selectionDraft.set(null);
      return;
    }
    const range = selection.getRangeAt(0);
    const cfi = this.engine.cfiForRange(doc, range);
    const position = cfi ? this.popupPosition(doc, range) : null;
    if (!cfi || !position) {
      this.selectionDraft.set(null);
      return;
    }
    this.selectionDoc = doc;
    this.selectionDraft.set({ cfi, text: truncateExcerpt(text), ...position });
  }

  /** Снять выделение в документе книги после создания аннотации. */
  private clearBookSelection(): void {
    this.selectionDoc?.getSelection()?.removeAllRanges();
    this.selectionDoc = null;
  }

  /** Цветное выделение по черновику выделения текста. */
  protected highlightSelection(color: string): void {
    const draft = this.selectionDraft();
    if (!draft) {
      return;
    }
    this.selectionDraft.set(null);
    this.clearBookSelection();
    void this.createAnnotation({ kind: 'highlight', cfi: draft.cfi, color, excerpt: draft.text });
  }

  /** Произвольный цвет из color-picker'а (change — по закрытии пикера, не на каждый drag). */
  protected onCustomColor(event: Event, target: 'selection' | 'peek'): void {
    const color = (event.target as HTMLInputElement).value;
    if (!color) {
      return;
    }
    this.prefsService.update({ customHighlightColor: color });
    if (target === 'selection') {
      this.highlightSelection(color);
    } else {
      const peek = this.annotationPeek();
      if (peek) {
        void this.changeAnnotationColor(peek.annotation, color);
      }
    }
  }

  /** Заметка по черновику выделения: открывает модалку текста. */
  protected noteFromSelection(): void {
    const draft = this.selectionDraft();
    if (!draft) {
      return;
    }
    this.selectionDraft.set(null);
    this.clearBookSelection();
    this.noteDraft.set({ mode: 'create', cfi: draft.cfi, excerpt: draft.text, text: '' });
  }

  /** Закладка на текущей позиции: повторное нажатие снимает её. */
  protected toggleBookmark(): void {
    const cfi = this.currentCfi();
    if (!cfi || !this.annotationsEnabled()) {
      return;
    }
    const existing = this.annotations().find((item) => item.kind === 'bookmark' && item.cfi === cfi);
    if (existing) {
      void this.removeAnnotation(existing);
      return;
    }
    // Подпись главы может оказаться длинной (встречается в оглавлениях EPUB) —
    // сервер ограничивает excerpt 500 символами, поэтому обрезаем заранее.
    const excerpt = truncateExcerpt(this.currentTocLabel() || this.title());
    void this.createAnnotation({ kind: 'bookmark', cfi, excerpt });
  }

  /** Клик по выделению в тексте: попап с деталями аннотации. */
  private onAnnotationHit(hit: AnnotationHit): void {
    const item = this.annotations().find((annotation) => annotation.cfi === hit.value);
    if (!item || !hit.doc) {
      return;
    }
    const position = this.popupPosition(hit.doc, hit.range);
    if (!position) {
      return;
    }
    this.peekOpenedAt = Date.now();
    this.annotationPeek.set({ annotation: item, ...position });
  }

  /** Переход к аннотации из дровера. */
  protected goToAnnotation(item: ReaderAnnotationItem): void {
    this.annotationPeek.set(null);
    this.annotationsOpen.set(false);
    this.engine.goTo(item.cfi);
  }

  /** Смена цвета выделения/заметки (попап аннотации): мгновенно локально + фоном на сервер. */
  protected async changeAnnotationColor(item: ReaderAnnotationItem, color: string): Promise<void> {
    if (item.color === color) {
      return;
    }
    const updated = await this.annotationStore.update(item.id, { color });
    if (!updated) {
      return;
    }
    const next = { ...item, color };
    this.annotations.update((list) => list.map((entry) => (entry.id === item.id ? next : entry)));
    this.annotationPeek.update((peek) => (peek?.annotation.id === item.id ? { ...peek, annotation: next } : peek));
    // Перерисовка: addAnnotation с тем же value заменяет отрисовку.
    this.drawAnnotation(next);
  }

  /** Правка заметки или добавление текста к выделению (станет заметкой). */
  protected editNote(item: ReaderAnnotationItem): void {
    this.annotationPeek.set(null);
    this.noteDraft.set({ mode: 'edit', annotationId: item.id, excerpt: item.excerpt, text: item.body });
  }

  /** Сохранение модалки заметки: создание по выделению или правка. */
  protected saveNoteDraft(): void {
    const draft = this.noteDraft();
    const text = draft?.text.trim() ?? '';
    if (!draft || !text) {
      return;
    }
    this.noteDraft.set(null);
    if (draft.mode === 'create' && draft.cfi) {
      void this.createAnnotation({ kind: 'note', cfi: draft.cfi, excerpt: draft.excerpt ?? '', body: text });
      return;
    }
    if (draft.mode === 'edit' && draft.annotationId) {
      const annotationId = draft.annotationId;
      void this.annotationStore.update(annotationId, { body: text }).then((updated) => {
        if (updated) {
          this.annotations.update((list) =>
            list.map((entry) =>
              entry.id === annotationId ? { ...entry, kind: updated.kind, body: updated.body } : entry
            )
          );
        }
      });
    }
  }

  protected updateNoteDraftText(text: string): void {
    this.noteDraft.update((draft) => (draft ? { ...draft, text } : draft));
  }

  /** Удаление аннотации (дровер/попап): локальный tombstone + фоновый DELETE. */
  protected async removeAnnotation(item: ReaderAnnotationItem): Promise<void> {
    const removed = await this.annotationStore.remove(item.id);
    if (!removed) {
      return;
    }
    this.annotations.update((list) => list.filter((entry) => entry.id !== item.id));
    this.drawnCfis.delete(item.cfi);
    this.engine.removeAnnotation(item.cfi);
    this.annotationPeek.update((peek) => (peek?.annotation.id === item.id ? null : peek));
  }

  /** Создание аннотации: мгновенно в локальный кэш, на сервер — фоновым flush. */
  private async createAnnotation(input: {
    kind: 'bookmark' | 'highlight' | 'note';
    cfi: string;
    color?: string;
    excerpt?: string;
    body?: string;
  }): Promise<void> {
    const created = await this.annotationStore.create({
      fileId: this.fileId,
      kind: input.kind,
      locator: toLocator(input.cfi),
      color: input.color,
      excerpt: truncateExcerpt(input.excerpt ?? ''),
      body: input.body
    });
    if (!created) {
      return;
    }
    const item = this.toItem(created);
    this.annotations.update((list) => [...list.filter((entry) => entry.id !== item.id), item]);
    this.drawAnnotation(item);
    void this.resolveAnnotationFractions([item]);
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
    doc.addEventListener('selectionchange', () => this.onDocSelectionChange(doc));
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
    // Клик по тексту закрывает попап аннотации… кроме клика, который его
    // открыл: hitTest overlayer'а и этот обработчик — два слушателя одного
    // события, порядок их вызова не гарантирован.
    if (this.annotationPeek() && Date.now() - this.peekOpenedAt > 100) {
      this.annotationPeek.set(null);
    }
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
    // Модалка заметки: клавиатура принадлежит полю ввода (Esc — сама nz-modal).
    if (this.noteDraft()) {
      return;
    }
    // Попапы аннотаций: Escape закрывает, листание заблокировано.
    if (this.selectionDraft() || this.annotationPeek()) {
      if (event.key === 'Escape') {
        event.preventDefault();
        this.selectionDraft.set(null);
        this.annotationPeek.set(null);
      }
      return;
    }
    // Открытая сноска: Escape закрывает, листание заблокировано.
    if (this.footnote()) {
      if (event.key === 'Escape') {
        event.preventDefault();
        this.closeFootnote();
      }
      return;
    }
    // Не листаем книгу, пока открыт дровер или фокус в поле ввода.
    if (this.tocOpen() || this.settingsOpen() || this.annotationsOpen()) {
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
