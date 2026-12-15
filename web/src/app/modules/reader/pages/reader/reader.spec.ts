import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  CloseCircleFill,
  CloseOutline,
  DeleteOutline,
  EditOutline,
  FlagFill,
  FlagOutline,
  HighlightOutline,
  LeftOutline,
  MenuOutline,
  MinusOutline,
  PlusOutline,
  RightOutline,
  SettingOutline,
  WarningFill
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { OpenAPI } from '@app/api/generated';
import { AuthStore } from '@app/services/auth/auth-store';
import { resetLocalCollectionsForTests } from '@app/services/local-db';
import { ReaderEngine } from '../../reader-engine';
import { ReaderPositionService } from '../../reader-position';
import { ReaderPage } from './reader';

/** Несколько циклов микрозадач: openBook ждёт движок и SignalDB. */
const settle = async (): Promise<void> => {
  for (let i = 0; i < 6; i += 1) {
    await new Promise((resolve) => setTimeout(resolve));
  }
};

interface EngineMock {
  open: ReturnType<typeof vi.fn>;
  init: ReturnType<typeof vi.fn>;
  setStyles: ReturnType<typeof vi.fn>;
  setFlow: ReturnType<typeof vi.fn>;
  setColumns: ReturnType<typeof vi.fn>;
  setMargin: ReturnType<typeof vi.fn>;
  setMaxInlineSize: ReturnType<typeof vi.fn>;
  next: ReturnType<typeof vi.fn>;
  prev: ReturnType<typeof vi.fn>;
  goLeft: ReturnType<typeof vi.fn>;
  goRight: ReturnType<typeof vi.fn>;
  scrollBy: ReturnType<typeof vi.fn>;
  goTo: ReturnType<typeof vi.fn>;
  historyBack: ReturnType<typeof vi.fn>;
  historyForward: ReturnType<typeof vi.fn>;
  goToFraction: ReturnType<typeof vi.fn>;
  currentCFI: ReturnType<typeof vi.fn>;
  cfiForRange: ReturnType<typeof vi.fn>;
  sectionIndexOf: ReturnType<typeof vi.fn>;
  sectionMetas: ReturnType<typeof vi.fn>;
  fractionOfCFI: ReturnType<typeof vi.fn>;
  addAnnotation: ReturnType<typeof vi.fn>;
  removeAnnotation: ReturnType<typeof vi.fn>;
  destroy: ReturnType<typeof vi.fn>;
}

function createEngineMock(): EngineMock {
  return {
    open: vi.fn(async () => ({
      metadata: { title: 'Война и мир' },
      toc: [
        { label: 'Часть первая', href: 'part1', subitems: [{ label: 'Глава 1', href: 'part1-ch1' }] }
      ]
    })),
    init: vi.fn(async () => undefined),
    setStyles: vi.fn(),
    setFlow: vi.fn(),
    setColumns: vi.fn(),
    setMargin: vi.fn(),
    setMaxInlineSize: vi.fn(),
    next: vi.fn(),
    prev: vi.fn(),
    goLeft: vi.fn(),
    goRight: vi.fn(),
    scrollBy: vi.fn(),
    goTo: vi.fn(),
    historyBack: vi.fn(),
    historyForward: vi.fn(),
    goToFraction: vi.fn(),
    currentCFI: vi.fn(() => null),
    cfiForRange: vi.fn(() => null),
    sectionIndexOf: vi.fn(() => null),
    sectionMetas: vi.fn(() => []),
    fractionOfCFI: vi.fn(async () => null),
    addAnnotation: vi.fn(),
    removeAnnotation: vi.fn(),
    destroy: vi.fn()
  };
}

describe('ReaderPage', () => {
  let http: HttpTestingController;
  let engine: EngineMock;

  async function setup(queryParams: Record<string, string> = { format: 'fb2', publication: 'pub-1' }) {
    OpenAPI.BASE = '';
    resetLocalCollectionsForTests();
    engine = createEngineMock();
    await TestBed.configureTestingModule({
      imports: [
        ReaderPage,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [
        provideRouter([]),
        provideHttpClient(),
        provideHttpClientTesting(),
        provideNzI18n(ru_RU),
        provideNzIcons([
          CloseCircleFill,
          CloseOutline,
          DeleteOutline,
          EditOutline,
          FlagFill,
          FlagOutline,
          HighlightOutline,
          LeftOutline,
          MenuOutline,
          MinusOutline,
          PlusOutline,
          RightOutline,
          SettingOutline,
          WarningFill
        ]),
        {
          provide: ActivatedRoute,
          useValue: {
            snapshot: {
              paramMap: convertToParamMap({ fileId: 'file-1' }),
              queryParamMap: convertToParamMap(queryParams)
            }
          }
        }
      ]
    })
      .overrideComponent(ReaderPage, {
        set: { providers: [{ provide: ReaderEngine, useValue: engine }] }
      })
      .compileComponents();
    http = TestBed.inject(HttpTestingController);
    const fixture = TestBed.createComponent(ReaderPage);
    fixture.detectChanges();
    return fixture;
  }

  /** Доводит happy path до состояния ready. */
  async function openBook(fixture: { detectChanges: () => void }): Promise<void> {
    await settle();
    const request = http.expectOne('/api/v1/publications/file?fileId=file-1&format=fb2');
    request.flush(new Blob(['<FictionBook/>']));
    await settle();
    fixture.detectChanges();
  }

  afterEach(() => {
    http.verify();
  });

  it('opens the book: fetches the file, shows title and initial position', async () => {
    const fixture = await setup();
    await openBook(fixture);

    const page = fixture.componentInstance as unknown as { state: () => string; title: () => string };
    expect(page.state()).toBe('ready');
    expect(page.title()).toBe('Война и мир');
    expect(engine.init).toHaveBeenCalledWith(null);
    expect(engine.setFlow).toHaveBeenCalledWith('paginated');

    const title: HTMLElement | null = fixture.nativeElement.querySelector('.reader__title');
    expect(title?.textContent).toContain('Война и мир');
  });

  it('uploads multiple custom fonts and applies weight/italic styles to the engine', async () => {
    const fixture = await setup();
    await openBook(fixture);
    const page = fixture.componentInstance as unknown as {
      onCustomFontFiles: (event: Event) => void;
      prefsService: {
        prefs: () => { font: string; customFonts: Array<{ id: string; name: string }> };
        update: (patch: object) => void;
      };
    };

    const makeFile = (name: string): File => {
      const file = new File(['fake-font'], name, { type: 'font/woff2' });
      Object.defineProperty(file, 'size', { value: 9 });
      return file;
    };
    const input = document.createElement('input');
    Object.defineProperty(input, 'files', {
      value: [makeFile('PTSerif.woff2'), makeFile('Literata.ttf')]
    });
    page.onCustomFontFiles({ target: input } as unknown as Event);
    await settle();
    fixture.detectChanges();

    const prefs = page.prefsService.prefs();
    expect(prefs.customFonts.map((font) => font.name)).toEqual(['PTSerif', 'Literata']);
    expect(prefs.font).toBe(`custom:${prefs.customFonts[1].id}`);
    // @font-face загруженных шрифтов доступен и родительскому документу (для превью).
    expect(document.head.querySelector('style[data-reader-custom-fonts]')?.textContent).toContain('Literata');

    const lastCss = engine.setStyles.mock.calls.at(-1)?.[0] as string;
    expect(lastCss).toContain("font-family: 'Literata';");
    expect(lastCss).toContain('font-weight: 400 !important');

    page.prefsService.update({ fontWeight: 600, italic: 'on' });
    fixture.detectChanges();
    const updatedCss = engine.setStyles.mock.calls.at(-1)?.[0] as string;
    expect(updatedCss).toContain('font-weight: 600 !important');
    expect(updatedCss).toContain('font-style: italic !important');
  });

  it('restores the saved reading position', async () => {
    const fixture = await setup();
    await TestBed.inject(ReaderPositionService).save('file-1', 'cfi-saved', 0.3);
    await openBook(fixture);

    expect(engine.init).toHaveBeenCalledWith('cfi-saved');
  });

  it('shows unsupported state for non-readable formats without requesting the file', async () => {
    const fixture = await setup({ format: 'pdf' });
    await settle();
    http.expectNone((r) => r.url.includes('/api/v1/publications/file'));
    expect((fixture.componentInstance as unknown as { state: () => string }).state()).toBe('unsupported');
  });

  it.each(['txt', 'md'])('requests server-side conversion for %s and opens the result as fb2', async (format) => {
    const fixture = await setup({ format });
    await settle();
    const request = http.expectOne(`/api/v1/publications/file?fileId=file-1&format=${format}&convert=fb2`);
    request.flush(new Blob(['<FictionBook/>']));
    await settle();
    fixture.detectChanges();

    expect((fixture.componentInstance as unknown as { state: () => string }).state()).toBe('ready');
    // Движок определяет FB2 по расширению, поэтому файл открывается как book.fb2.
    const file = engine.open.mock.calls[0][1] as File;
    expect(file.name).toBe('book.fb2');
  });

  it('maps 404/410 to the missing state', async () => {
    const fixture = await setup();
    await settle();
    const request = http.expectOne('/api/v1/publications/file?fileId=file-1&format=fb2');
    request.flush(new Blob(['gone']), { status: 410, statusText: 'Gone' });
    await settle();
    expect((fixture.componentInstance as unknown as { state: () => string }).state()).toBe('missing');
  });

  it('turns pages with the keyboard', async () => {
    const fixture = await setup();
    await openBook(fixture);

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight' }));
    expect(engine.next).toHaveBeenCalled();
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft' }));
    expect(engine.prev).toHaveBeenCalled();
  });

  it('seeks by fraction and navigates by TOC', async () => {
    const fixture = await setup();
    await openBook(fixture);
    const page = fixture.componentInstance as unknown as {
      onSeek: (value: number) => void;
      goToTocItem: (item: { href?: string }) => void;
    };

    page.onSeek(50);
    expect(engine.goToFraction).toHaveBeenCalledWith(0.5);

    page.goToTocItem({ href: 'part1-ch1' });
    expect(engine.goTo).toHaveBeenCalledWith('part1-ch1');
  });

  it('turns pages by clicks near the edges of the book document', async () => {
    const fixture = await setup();
    await openBook(fixture);

    // onLoad-колбэк движка: документ секции книги внутри iframe.
    const onLoad = engine.open.mock.calls[0]?.[2].onLoad as (doc: Document) => void;
    const iframe = document.createElement('iframe');
    document.body.append(iframe);
    const doc = iframe.contentDocument!;
    doc.body.innerHTML = '<p>текст</p><a href="#x">ссылка</a>';
    onLoad(doc);

    const width = iframe.contentWindow!.innerWidth;
    const click = (x: number, target: Element = doc.body) =>
      target.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: x }));

    click(1);
    expect(engine.goLeft).toHaveBeenCalledTimes(1);
    click(width - 1);
    expect(engine.goRight).toHaveBeenCalledTimes(1);
    // Центр — не листает; ссылка — обрабатывает движок.
    click(Math.floor(width / 2));
    click(width - 1, doc.querySelector('a')!);
    expect(engine.goLeft).toHaveBeenCalledTimes(1);
    expect(engine.goRight).toHaveBeenCalledTimes(1);

    // Постраничный режим: iframe шириной со всю книгу, видимая страница —
    // «окно» контейнера (iframe смещён влево на ширину прочитанного).
    // Зоны считаются по видимой странице, а не по ленте книги.
    vi.spyOn(iframe, 'getBoundingClientRect').mockReturnValue({ left: -4000 } as DOMRect);
    click(4050); // левый край видимой страницы (x ≈ 50px во вьюпорте)
    expect(engine.goLeft).toHaveBeenCalledTimes(2);
    click(4000 + width - 1); // правый край видимой страницы
    expect(engine.goRight).toHaveBeenCalledTimes(2);

    // Настройка «листать кликом» выключена — зоны не срабатывают.
    const page = fixture.componentInstance as unknown as {
      prefsService: { update: (patch: object) => void };
    };
    page.prefsService.update({ clickTurn: false });
    click(1);
    click(width - 1);
    expect(engine.goLeft).toHaveBeenCalledTimes(2);
    expect(engine.goRight).toHaveBeenCalledTimes(2);

    iframe.remove();
  });

  it('turns pages with the wheel in paginated mode and scrolls the engine in scrolled mode', async () => {
    const fixture = await setup();
    await openBook(fixture);
    const page = fixture.componentInstance as unknown as {
      prefsService: { update: (patch: object) => void };
    };

    const onLoad = engine.open.mock.calls[0]?.[2].onLoad as (doc: Document) => void;
    const iframe = document.createElement('iframe');
    document.body.append(iframe);
    const doc = iframe.contentDocument!;
    onLoad(doc);
    const wheel = (deltaY: number) =>
      doc.body.dispatchEvent(new WheelEvent('wheel', { bubbles: true, deltaY, cancelable: true }));

    wheel(60);
    expect(engine.next).toHaveBeenCalledTimes(1);

    // В режиме прокрутки колесо крутит контейнер движка (патч paginator).
    page.prefsService.update({ flow: 'scrolled' });
    wheel(40);
    expect(engine.scrollBy).toHaveBeenCalledWith(40);

    // Настройка «листать колесом» выключена — колесо не перехватывается.
    page.prefsService.update({ wheelTurn: false });
    const event = new WheelEvent('wheel', { bubbles: true, deltaY: 40, cancelable: true });
    doc.body.dispatchEvent(event);
    expect(engine.scrollBy).toHaveBeenCalledTimes(1);
    expect(event.defaultPrevented).toBe(false);

    iframe.remove();
  });

  it('advances chapters at scroll edges only deliberately: extra wheel tick or vertical swipe', async () => {
    const fixture = await setup();
    await openBook(fixture);
    const page = fixture.componentInstance as unknown as {
      prefsService: { update: (patch: object) => void };
      onDocWheel: (event: WheelEvent) => void;
    };
    const callbacks = engine.open.mock.calls[0]?.[2] as {
      onLoad: (doc: Document) => void;
      onRendererRelocate: (detail: object) => void;
    };
    page.prefsService.update({ flow: 'scrolled' });
    const wheel = (deltaY: number) => page.onDocWheel(new WheelEvent('wheel', { deltaY, cancelable: true }));
    const pause = () => new Promise((resolve) => setTimeout(resolve, 210));

    // Доскроллили до конца главы — перехода НЕТ: последний абзац читается
    // спокойно. Края при этом запоминаются.
    callbacks.onRendererRelocate({ reason: 'scroll', atStart: false, atEnd: true });
    expect(engine.next).not.toHaveBeenCalled();

    // Ещё один тик колеса на краю — переход; инерция (cooldown) — нет.
    wheel(40);
    expect(engine.next).toHaveBeenCalledTimes(1);
    wheel(40);
    expect(engine.next).toHaveBeenCalledTimes(1);
    await pause();
    wheel(-40);
    // atStart не выставлен — колесо вверх крутит контейнер, а не листает.
    expect(engine.prev).not.toHaveBeenCalled();
    expect(engine.scrollBy).toHaveBeenCalledWith(-40);

    // Вертикальный свайп «за край» — тоже переход (жест тача на краю:
    // нативный скролл его не потребляет).
    const onLoad = callbacks.onLoad;
    const iframe = document.createElement('iframe');
    document.body.append(iframe);
    const doc = iframe.contentDocument!;
    onLoad(doc);
    const pointer = (type: string, y: number) => {
      const event = new MouseEvent(type, { bubbles: true, clientX: 300, clientY: y });
      Object.defineProperties(event, { pointerType: { value: 'touch' }, isPrimary: { value: true } });
      doc.body.dispatchEvent(event);
    };

    callbacks.onRendererRelocate({ reason: 'navigation', atStart: false, atEnd: true });
    pointer('pointerdown', 500);
    pointer('pointerup', 100); // свайп вверх в конце главы
    expect(engine.next).toHaveBeenCalledTimes(2);

    callbacks.onRendererRelocate({ reason: 'navigation', atStart: true, atEnd: false });
    pointer('pointerdown', 100);
    pointer('pointerup', 500); // свайп вниз в начале главы
    expect(engine.prev).toHaveBeenCalledTimes(1);

    // Вертикальный свайп в середине главы — не переход.
    callbacks.onRendererRelocate({ reason: 'navigation', atStart: false, atEnd: false });
    pointer('pointerdown', 500);
    pointer('pointerup', 100);
    expect(engine.next).toHaveBeenCalledTimes(2);

    // В середине главы колесо снова крутит контейнер движка.
    await pause();
    wheel(40);
    expect(engine.scrollBy).toHaveBeenCalledWith(40);
    expect(engine.next).toHaveBeenCalledTimes(2);

    iframe.remove();
  });

  it('turns pages by mouse swipe, skips touch in paginated mode and honors the toggle', async () => {
    const fixture = await setup();
    await openBook(fixture);
    const page = fixture.componentInstance as unknown as {
      prefsService: { update: (patch: object) => void };
    };

    const onLoad = engine.open.mock.calls[0]?.[2].onLoad as (doc: Document) => void;
    const iframe = document.createElement('iframe');
    document.body.append(iframe);
    const doc = iframe.contentDocument!;
    onLoad(doc);

    const pointer = (type: string, x: number, pointerType = 'mouse') => {
      const event = new MouseEvent(type, { bubbles: true, clientX: x, clientY: 100 });
      Object.defineProperties(event, {
        pointerType: { value: pointerType },
        isPrimary: { value: true }
      });
      doc.body.dispatchEvent(event);
    };
    const click = (x: number) =>
      doc.body.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: x }));
    const width = iframe.contentWindow!.innerWidth;

    // Свайп мыши влево — вперёд, вправо — назад.
    pointer('pointerdown', 500);
    pointer('pointerup', 100);
    expect(engine.goRight).toHaveBeenCalledTimes(1);
    pointer('pointerdown', 100);
    pointer('pointerup', 500);
    expect(engine.goLeft).toHaveBeenCalledTimes(1);

    // Клик, порождённый свайпом мыши, погашен — второго листания нет.
    click(width - 1);
    expect(engine.goRight).toHaveBeenCalledTimes(1);
    await new Promise((resolve) => setTimeout(resolve));
    click(width - 1);
    expect(engine.goRight).toHaveBeenCalledTimes(2);

    // Вертикальное протаскивание — не свайп.
    pointer('pointerdown', 500);
    pointer('pointerup', 480);
    expect(engine.goRight).toHaveBeenCalledTimes(2);

    // Тач в постраничном режиме обрабатывает пагинатор — наш обработчик молчит.
    pointer('pointerdown', 500, 'touch');
    pointer('pointerup', 100, 'touch');
    expect(engine.goRight).toHaveBeenCalledTimes(2);

    // Настройка «свайпом» выключена.
    page.prefsService.update({ swipeTurn: false });
    pointer('pointerdown', 500);
    pointer('pointerup', 100);
    expect(engine.goRight).toHaveBeenCalledTimes(2);

    iframe.remove();
  });

  it('keeps slow drags as selection but treats fast flicks as swipes', async () => {
    const fixture = await setup();
    await openBook(fixture);

    const onLoad = engine.open.mock.calls[0]?.[2].onLoad as (doc: Document) => void;
    const iframe = document.createElement('iframe');
    document.body.append(iframe);
    const doc = iframe.contentDocument!;
    onLoad(doc);

    let now = 10_000;
    const nowSpy = vi.spyOn(Date, 'now').mockImplementation(() => now);
    // Драг по тексту на десктопе всегда выделяет — эмулируем выделение.
    const selection = { isCollapsed: false, removeAllRanges: vi.fn() };
    const selectionSpy = vi
      .spyOn(iframe.contentWindow!, 'getSelection')
      .mockReturnValue(selection as unknown as Selection);

    const pointer = (type: string, x: number) => {
      const event = new MouseEvent(type, { bubbles: true, clientX: x, clientY: 100 });
      Object.defineProperties(event, {
        pointerType: { value: 'mouse' },
        isPrimary: { value: true }
      });
      doc.body.dispatchEvent(event);
    };
    const drag = (from: number, to: number, ms: number) => {
      pointer('pointerdown', from);
      now += ms;
      pointer('pointerup', to);
    };

    // Медленное протаскивание с выделением — остаётся выделением.
    drag(500, 100, 400);
    expect(engine.goRight).not.toHaveBeenCalled();
    expect(selection.removeAllRanges).not.toHaveBeenCalled();

    // Быстрый флик — свайп: случайное выделение снимается, страница листается.
    now += 1000;
    drag(500, 100, 100);
    expect(engine.goRight).toHaveBeenCalledTimes(1);
    expect(selection.removeAllRanges).toHaveBeenCalledTimes(1);

    nowSpy.mockRestore();
    selectionSpy.mockRestore();
    iframe.remove();
  });

  it('computes panel colors by chrome mode', async () => {
    const fixture = await setup();
    await openBook(fixture);
    const page = fixture.componentInstance as unknown as {
      chromeVars: () => Record<string, string>;
      prefsService: { update: (patch: object) => void };
    };

    // app: панели на токенах приложения, переопределений нет — только фон книги.
    expect(page.chromeVars()['background-color']).toBeTruthy();
    expect(page.chromeVars()['--reader-chrome-bg']).toBeUndefined();

    // book: палитра темы книги (sepia) — и акцент из неё, а не приложения.
    page.prefsService.update({ chrome: 'book', theme: 'sepia' });
    expect(page.chromeVars()['--reader-chrome-bg']).toBe('#f7eeda');
    expect(page.chromeVars()['--reader-chrome-text']).toBe('#4b3a26');
    expect(page.chromeVars()['--reader-chrome-accent']).toBe('#8a5a2b');

    // transparent + ручной акцент.
    page.prefsService.update({ chrome: 'transparent', chromeAccent: '#112233' });
    expect(page.chromeVars()['--reader-chrome-bg']).toBe('transparent');
    expect(page.chromeVars()['--reader-chrome-accent']).toBe('#112233');

    // Фон-картинка живёт на контейнере читалки: tile мостится, cover — на экран.
    page.prefsService.update({
      theme: 'custom',
      custom: { background: '#101010', color: '#eeeeee', image: 'https://x/bg.png', imageMode: 'tile' }
    });
    expect(page.chromeVars()['background-image']).toBe('url("https://x/bg.png")');
    expect(page.chromeVars()['background-repeat']).toBe('repeat');
    expect(page.chromeVars()['background-color']).toBe('#101010');

    page.prefsService.update({
      custom: { background: '#101010', color: '#eeeeee', image: 'https://x/bg.png', imageMode: 'cover' }
    });
    expect(page.chromeVars()['background-repeat']).toBe('no-repeat');
    expect(page.chromeVars()['background-size']).toBe('cover');

    // Лист попапа сноски — та же палитра и картинка (документ попапа прозрачен).
    const footnoteVars = (page as unknown as { footnoteVars: () => Record<string, string> }).footnoteVars();
    expect(footnoteVars['background-color']).toBe('#101010');
    expect(footnoteVars['color']).toBe('#eeeeee');
    expect(footnoteVars['background-image']).toBe('url("https://x/bg.png")');
    expect(footnoteVars['background-size']).toBe('cover');
  });

  it('turns pages by clicks on the page margins outside the book iframe', async () => {
    const fixture = await setup();
    await openBook(fixture);
    const page = fixture.componentInstance as unknown as {
      prefsService: { update: (patch: object) => void };
    };

    // Поля страницы — вне iframe; их клики приходят на stage родителя.
    const stage = fixture.nativeElement.querySelector('.reader__stage') as HTMLElement;
    vi.spyOn(stage, 'getBoundingClientRect').mockReturnValue({ left: 0, width: 1000 } as DOMRect);
    const click = (x: number) =>
      stage.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: x }));

    click(10);
    expect(engine.goLeft).toHaveBeenCalledTimes(1);
    click(990);
    expect(engine.goRight).toHaveBeenCalledTimes(1);
    click(500);
    expect(engine.goLeft).toHaveBeenCalledTimes(1);
    expect(engine.goRight).toHaveBeenCalledTimes(1);

    page.prefsService.update({ clickTurn: false });
    click(10);
    expect(engine.goLeft).toHaveBeenCalledTimes(1);
  });

  it('shows footnotes in a popup and navigates back through history', async () => {
    const fixture = await setup();
    await openBook(fixture);
    const page = fixture.componentInstance as unknown as {
      prefsService: { update: (patch: object) => void };
    };
    const callbacks = engine.open.mock.calls[0]?.[2] as {
      onFootnoteBeforeRender: (view: unknown) => void;
      onFootnote: (detail: object) => void;
      onHistoryChange: (canGoBack: boolean, canGoForward: boolean) => void;
      navigateFootnotes: () => boolean;
    };

    // Режим «переходом»: движок не перехватывает сноски (обычный goTo).
    expect(callbacks.navigateFootnotes()).toBe(false);
    page.prefsService.update({ footnoteMode: 'navigate' });
    expect(callbacks.navigateFootnotes()).toBe(true);
    page.prefsService.update({ footnoteMode: 'popup' });

    // Попап сноски: before-render настраивает вью движка (прокрутка, тема)
    // и СРАЗУ вставляет его в DOM (оверлей постоянно в разметке) — detached
    // iframe не грузится и перезагружается при вставке.
    const popup = document.createElement('div') as unknown as HTMLElement & {
      renderer: { setAttribute: ReturnType<typeof vi.fn>; setStyles: ReturnType<typeof vi.fn> };
      close: () => void;
    };
    popup.close = vi.fn();
    popup.renderer = { setAttribute: vi.fn(), setStyles: vi.fn() };
    callbacks.onFootnoteBeforeRender(popup);
    expect(popup.renderer.setAttribute).toHaveBeenCalledWith('flow', 'scrolled');
    expect(popup.renderer.setStyles).toHaveBeenCalled();
    expect(popup.parentElement?.classList.contains('reader__footnote-body')).toBe(true);

    // render — оверлей открывается.
    callbacks.onFootnote({ view: popup, href: 'notes#n1', type: 'footnote', hidden: false });
    fixture.detectChanges();
    const overlay = fixture.nativeElement.querySelector('.reader__footnote') as HTMLElement;
    expect(overlay).toBeTruthy();
    expect(
      (fixture.nativeElement.querySelector('.reader__footnote-backdrop') as HTMLElement).classList.contains(
        'reader__footnote-backdrop--open'
      )
    ).toBe(true);

    // «К сноске» — обычный переход в книге с закрытием попапа.
    const goButton = overlay.querySelector('.reader__footnote-head button') as HTMLButtonElement;
    goButton.click();
    expect(engine.goTo).toHaveBeenCalledWith('notes#n1');
    expect(popup.close).toHaveBeenCalled();
    fixture.detectChanges();
    expect(
      (fixture.nativeElement.querySelector('.reader__footnote-backdrop') as HTMLElement).classList.contains(
        'reader__footnote-backdrop--open'
      )
    ).toBe(false);

    // История переходов: стрелки всегда в шапке, активность — по сигналу движка.
    const backButton = fixture.nativeElement.querySelector(
      '[aria-label="reader.historyBack"]'
    ) as HTMLButtonElement;
    const forwardButton = fixture.nativeElement.querySelector(
      '[aria-label="reader.historyForward"]'
    ) as HTMLButtonElement;
    expect(backButton.disabled).toBe(true);
    expect(forwardButton.disabled).toBe(true);

    callbacks.onHistoryChange(true, false);
    fixture.detectChanges();
    expect(backButton.disabled).toBe(false);
    expect(forwardButton.disabled).toBe(true);
    backButton.click();
    expect(engine.historyBack).toHaveBeenCalled();

    callbacks.onHistoryChange(true, true);
    fixture.detectChanges();
    forwardButton.click();
    expect(engine.historyForward).toHaveBeenCalled();
  });

  it('saves the position after relocate (debounced)', async () => {
    const fixture = await setup();
    await openBook(fixture);

    // Эмулируем relocate от движка и ждём срабатывания debounce (500 мс).
    const onRelocate = engine.open.mock.calls[0]?.[2].onRelocate as (location: unknown) => void;
    onRelocate({ fraction: 0.25, cfi: 'cfi-new', tocItem: { href: 'part1' } });
    await new Promise((resolve) => setTimeout(resolve, 700));

    const position = await TestBed.inject(ReaderPositionService).positionOf('file-1');
    expect(position).toMatchObject({ cfi: 'cfi-new', fraction: 0.25 });
    expect((fixture.componentInstance as unknown as { progress: () => number }).progress()).toBe(25);
  });

  /** Аутентифицирует пользователя: включает серверную синхронизацию позиции. */
  function authenticate(): void {
    const authStore = TestBed.inject(AuthStore);
    authStore.state.set('authenticated');
    authStore.applyUser({ id: 'user-1', login: 'reader', role: 'reader' });
  }

  const PROGRESS_GET = (r: { url: string; method: string }): boolean =>
    r.url.startsWith('/api/v1/reading/progress') && r.method === 'GET';
  const SYNC_PUSH = (r: { url: string; method: string }): boolean =>
    r.url === '/api/v1/sync/push' && r.method === 'POST';
  const SYNC_PULL = (r: { url: string }): boolean => r.url.startsWith('/api/v1/sync/pull');

  function flushSyncPull(changes: unknown[] = []): void {
    http.expectOne(SYNC_PULL).flush({ changes, nextCursor: 1, hasMore: false });
  }

  /** Отвечает на push аннотации успехом с серверным снимком и завершает pull. */
  async function flushAnnotationPush(entity: Record<string, unknown>, patchCheck?: (op: Record<string, unknown>) => void): Promise<void> {
    const push = http.expectOne(SYNC_PUSH);
    const op = JSON.parse(push.request.body as string).operations[0];
    expect(op.entityType).toBe('annotation');
    patchCheck?.(op);
    push.flush({
      results: [{
        operationId: op.operationId,
        status: 'applied',
        entity: {
          version: 1,
          updatedAt: '2026-12-09T10:06:00.000Z',
          createdAt: '2026-12-09T10:06:00.000Z',
          ...entity,
          id: op['entityId']
        }
      }],
      nextCursor: 1
    });
    await settle();
    flushSyncPull();
    await settle();
  }
  const ANNOTATIONS_GET = (r: { url: string; method: string }): boolean =>
    r.url.startsWith('/api/v1/reading/annotations') && r.method === 'GET';

  /** Догружает фоновый список аннотаций (у аутентифицированного он всегда запрашивается). */
  async function flushAnnotations(items: unknown[] = []): Promise<void> {
    http.expectOne(ANNOTATIONS_GET).flush({ items, pageSize: 200, hasMore: false, total: items.length });
    await settle();
  }

  it('restores the newer server position for an authenticated user', async () => {
    const fixture = await setup();
    authenticate();
    const positions = TestBed.inject(ReaderPositionService);
    await positions.save('file-1', 'cfi-local', 0.3, '2026-12-04T10:00:00.000Z');
    await settle();
    http.expectOne('/api/v1/publications/file?fileId=file-1&format=fb2').flush(new Blob(['<FictionBook/>']));
    await settle();
    http.expectOne(PROGRESS_GET).flush({
      progress: {
        fileId: 'file-1',
        fraction: 0.8,
        locator: { type: 'cfi', cfi: 'cfi-server' },
        updatedAt: '2026-12-04T12:00:00.000Z'
      },
      applied: true
    });
    await settle();
    await flushAnnotations();
    fixture.detectChanges();

    expect(engine.init).toHaveBeenCalledWith('cfi-server');
    // Локальная запись схлопнута к серверной с ИСХОДНОЙ LWW-меткой.
    const position = await positions.positionOf('file-1');
    expect(position).toMatchObject({ cfi: 'cfi-server', fraction: 0.8, updatedAt: '2026-12-04T12:00:00.000Z' });
  });

  it('keeps the local position when it is newer than the server one', async () => {
    const fixture = await setup();
    authenticate();
    await TestBed.inject(ReaderPositionService).save('file-1', 'cfi-local', 0.3, '2026-12-04T13:00:00.000Z');
    await settle();
    http.expectOne('/api/v1/publications/file?fileId=file-1&format=fb2').flush(new Blob(['<FictionBook/>']));
    await settle();
    http.expectOne(PROGRESS_GET).flush({
      progress: {
        fileId: 'file-1',
        fraction: 0.8,
        locator: { type: 'cfi', cfi: 'cfi-server' },
        updatedAt: '2026-12-04T12:00:00.000Z'
      },
      applied: true
    });
    await settle();
    await flushAnnotations();
    fixture.detectChanges();

    expect(engine.init).toHaveBeenCalledWith('cfi-local');
  });

  it('ignores a broken server locator and opens from the local position', async () => {
    const fixture = await setup();
    authenticate();
    await TestBed.inject(ReaderPositionService).save('file-1', 'cfi-local', 0.3);
    await settle();
    http.expectOne('/api/v1/publications/file?fileId=file-1&format=fb2').flush(new Blob(['<FictionBook/>']));
    await settle();
    http.expectOne(PROGRESS_GET).flush({
      progress: { fileId: 'file-1', fraction: 0.8, locator: { page: 42 }, updatedAt: '2999-12-04T12:00:00.000Z' },
      applied: true
    });
    await settle();
    await flushAnnotations();
    fixture.detectChanges();

    expect(engine.init).toHaveBeenCalledWith('cfi-local');
  });

  it('pushes the position to the server on page leave', async () => {
    const fixture = await setup();
    authenticate();
    await openBook(fixture);
    // Позиции на сервере нет (404) — открытие с начала.
    http.expectOne(PROGRESS_GET).flush({ error: 'not found' }, { status: 404, statusText: 'Not Found' });
    await settle();
    await flushAnnotations();

    const onRelocate = engine.open.mock.calls[0]?.[2].onRelocate as (location: unknown) => void;
    onRelocate({ fraction: 0.25, cfi: 'cfi-new', tocItem: { href: 'part1' } });
    // Локальный debounce (500 мс) прошёл, отправка outbox — ещё нет.
    await new Promise((resolve) => setTimeout(resolve, 700));
    http.expectNone(SYNC_PUSH);

    // Уход со страницы дожимает push немедленно.
    fixture.destroy();
    await settle();
    const push = http.expectOne(SYNC_PUSH);
    const body = JSON.parse(push.request.body as string);
    const op = body.operations[0];
    expect(op.entityType).toBe('progress');
    expect(op['entityId']).toBe('file-1');
    expect(op['data'].locator).toEqual({ type: 'cfi', cfi: 'cfi-new' });
    expect(op['data'].fraction).toBe(0.25);
    expect(typeof op.deviceId).toBe('string');
    expect(typeof op.updatedAt).toBe('string');
    push.flush({
      results: [{
        operationId: op.operationId,
        status: 'applied',
        entity: { fileId: 'file-1', fraction: 0.25, locator: { type: 'cfi', cfi: 'cfi-new' }, updatedAt: op.updatedAt }
      }],
      nextCursor: 1
    });
    await settle();
    flushSyncPull();
    await settle();
  });

  it('converges the local record to the server position when push loses LWW', async () => {
    const fixture = await setup();
    authenticate();
    await openBook(fixture);
    http.expectOne(PROGRESS_GET).flush({ error: 'not found' }, { status: 404, statusText: 'Not Found' });
    await settle();
    await flushAnnotations();

    const onRelocate = engine.open.mock.calls[0]?.[2].onRelocate as (location: unknown) => void;
    onRelocate({ fraction: 0.25, cfi: 'cfi-new', tocItem: { href: 'part1' } });
    await new Promise((resolve) => setTimeout(resolve, 700));

    fixture.destroy();
    await settle();
    const push = http.expectOne(SYNC_PUSH);
    const op = JSON.parse(push.request.body as string).operations[0];
    // Другое устройство записало более свежую позицию — сервер вернул conflict.
    push.flush({
      results: [{
        operationId: op.operationId,
        status: 'conflict',
        entity: {
          fileId: 'file-1',
          fraction: 0.9,
          locator: { type: 'cfi', cfi: 'cfi-other-device' },
          updatedAt: '2999-12-04T12:00:00.000Z'
        }
      }],
      nextCursor: 1
    });
    await settle();
    flushSyncPull();
    await settle();

    // Открытую книгу не двигали, но локальная запись сошлась к серверной.
    const position = await TestBed.inject(ReaderPositionService).positionOf('file-1');
    expect(position).toMatchObject({ cfi: 'cfi-other-device', fraction: 0.9 });
  });

  /** Внутренности страницы, нужные тестам аннотаций (protected API компонента). */
  interface AnnotationPageApi {
    annotations: () => Array<{ id: string; kind: string; cfi: string; color: string; body: string }>;
    currentCfi: { set: (value: string) => void };
    currentTocLabel: { set: (value: string) => void };
    bookmarked: () => boolean;
    toggleBookmark: () => void;
    selectionDraft: {
      set: (value: { cfi: string; text: string; x: number; y: number; above: boolean } | null) => void;
    };
    highlightSelection: (color: string) => void;
    removeAnnotation: (item: { id: string; cfi: string }) => Promise<void>;
    editNote: (item: { id: string; kind?: string; excerpt?: string; body: string }) => void;
    updateNoteDraftText: (text: string) => void;
    saveNoteDraft: () => void;
    groupedAnnotations: () => Array<{ key: string; title: string; items: Array<{ id: string; fraction: number | null }> }>;
  }

  const ANNOTATION_HIGHLIGHT = {
    id: 'ann-1',
    fileId: 'file-1',
    publicationId: 'pub-1',
    kind: 'highlight',
    locator: { type: 'cfi', cfi: 'cfi-h1' },
    color: '#ffcc00',
    excerpt: 'выделенный фрагмент',
    createdAt: '2026-12-09T10:00:00.000Z'
  };

  it('loads annotations on open and draws only highlights', async () => {
    const fixture = await setup();
    authenticate();
    await openBook(fixture);
    http.expectOne(PROGRESS_GET).flush({ error: 'not found' }, { status: 404, statusText: 'Not Found' });
    await settle();
    await flushAnnotations([
      ANNOTATION_HIGHLIGHT,
      {
        id: 'ann-2',
        fileId: 'file-1',
        kind: 'bookmark',
        locator: { type: 'cfi', cfi: 'cfi-b1' },
        createdAt: '2026-12-09T10:01:00.000Z'
      },
      // Локатор без CFI (чужой формат) — пропускается, не роняет список.
      { id: 'ann-3', fileId: 'file-1', kind: 'highlight', locator: { page: 7 } }
    ]);
    fixture.detectChanges();

    const page = fixture.componentInstance as unknown as AnnotationPageApi;
    expect(page.annotations().length).toBe(2);
    // В тексте рисуется только выделение; закладка — позиция, не диапазон.
    expect(engine.addAnnotation).toHaveBeenCalledTimes(1);
    expect(engine.addAnnotation).toHaveBeenCalledWith({ value: 'cfi-h1', kind: 'highlight', color: '#ffcc00' });
  });

  it('toggles a bookmark at the current position', async () => {
    const fixture = await setup();
    authenticate();
    await openBook(fixture);
    http.expectOne(PROGRESS_GET).flush({ error: 'not found' }, { status: 404, statusText: 'Not Found' });
    await settle();
    await flushAnnotations();

    const page = fixture.componentInstance as unknown as AnnotationPageApi;
    page.currentCfi.set('cfi-pos');
    page.currentTocLabel.set('Глава 1');
    page.toggleBookmark();
    await settle();
    await flushAnnotationPush(
      { fileId: 'file-1', kind: 'bookmark', locator: { type: 'cfi', cfi: 'cfi-pos' }, excerpt: 'Глава 1' },
      (op) => {
        expect(op['data']).toMatchObject({
          fileId: 'file-1',
          kind: 'bookmark',
          locator: { type: 'cfi', cfi: 'cfi-pos' },
          excerpt: 'Глава 1'
        });
      }
    );
    expect(page.annotations().length).toBe(1);
    expect(page.bookmarked()).toBe(true);

    // Повторное нажатие на той же позиции снимает закладку.
    page.toggleBookmark();
    await settle();
    await flushAnnotationPush({}, (op) => expect(op['operation']).toBe('delete'));
    expect(page.annotations().length).toBe(0);
    expect(page.bookmarked()).toBe(false);
  });

  it('creates a highlight from the selection draft', async () => {
    const fixture = await setup();
    authenticate();
    await openBook(fixture);
    http.expectOne(PROGRESS_GET).flush({ error: 'not found' }, { status: 404, statusText: 'Not Found' });
    await settle();
    await flushAnnotations();

    const page = fixture.componentInstance as unknown as AnnotationPageApi;
    page.selectionDraft.set({ cfi: 'cfi-sel', text: 'важный абзац', x: 10, y: 10, above: true });
    page.highlightSelection('#7ed67e');
    await settle();
    await flushAnnotationPush(
      { fileId: 'file-1', kind: 'highlight', locator: { type: 'cfi', cfi: 'cfi-sel' }, color: '#7ed67e', excerpt: 'важный абзац' },
      (op) => {
        expect(op['data']).toMatchObject({
          kind: 'highlight',
          locator: { type: 'cfi', cfi: 'cfi-sel' },
          color: '#7ed67e',
          excerpt: 'важный абзац'
        });
      }
    );

    expect(engine.addAnnotation).toHaveBeenCalledWith({ value: 'cfi-sel', kind: 'highlight', color: '#7ed67e' });
    expect(page.annotations().length).toBe(1);
  });

  it('edits a note and deletes an annotation from the list', async () => {
    const fixture = await setup();
    authenticate();
    await openBook(fixture);
    http.expectOne(PROGRESS_GET).flush({ error: 'not found' }, { status: 404, statusText: 'Not Found' });
    await settle();
    await flushAnnotations([
      {
        id: 'ann-n1',
        fileId: 'file-1',
        kind: 'note',
        locator: { type: 'cfi', cfi: 'cfi-n1' },
        excerpt: 'контекст',
        body: 'первая мысль',
        version: 1,
        createdAt: '2026-12-09T10:04:00.000Z',
        updatedAt: '2026-12-09T10:04:00.000Z'
      }
    ]);

    const page = fixture.componentInstance as unknown as AnnotationPageApi;
    // Правка заметки через модалку.
    page.editNote({ id: 'ann-n1', body: 'первая мысль' });
    page.updateNoteDraftText('вторая редакция');
    page.saveNoteDraft();
    await settle();
    await flushAnnotationPush(
      { fileId: 'file-1', kind: 'note', locator: { type: 'cfi', cfi: 'cfi-n1' }, body: 'вторая редакция', version: 2 },
      (op) => {
        expect(op['entityId']).toBe('ann-n1');
        expect(op['data']).toMatchObject({ body: 'вторая редакция', kind: 'note' });
      }
    );
    expect(page.annotations()[0].body).toBe('вторая редакция');

    // Удаление: список и движок обновляются после подтверждения сервера.
    page.removeAnnotation({ id: 'ann-n1', cfi: 'cfi-n1' });
    await settle();
    await flushAnnotationPush({}, (op) => expect(op['operation']).toBe('delete'));
    expect(engine.removeAnnotation).toHaveBeenCalledWith('cfi-n1');
    expect(page.annotations().length).toBe(0);
  });

  it('truncates an oversized chapter label for a bookmark', async () => {
    const fixture = await setup();
    authenticate();
    await openBook(fixture);
    http.expectOne(PROGRESS_GET).flush({ error: 'not found' }, { status: 404, statusText: 'Not Found' });
    await settle();
    await flushAnnotations();

    const page = fixture.componentInstance as unknown as AnnotationPageApi;
    page.currentCfi.set('cfi-long');
    page.currentTocLabel.set(`Глава с очень длинным названием ${'слово '.repeat(200)}`);
    page.toggleBookmark();
    await settle();

    let excerpt = '';
    await flushAnnotationPush(
      { fileId: 'file-1', kind: 'bookmark', locator: { type: 'cfi', cfi: 'cfi-long' } },
      (op) => {
        excerpt = (op['data'] as { excerpt: string }).excerpt;
        expect(excerpt.length).toBeLessThanOrEqual(500);
        expect(excerpt.endsWith('…')).toBe(true);
      }
    );
    expect(page.annotations().length).toBe(1);
  });

  it('upgrades a highlight to a note when text is added', async () => {
    const fixture = await setup();
    authenticate();
    await openBook(fixture);
    http.expectOne(PROGRESS_GET).flush({ error: 'not found' }, { status: 404, statusText: 'Not Found' });
    await settle();
    await flushAnnotations([ANNOTATION_HIGHLIGHT]);

    const page = fixture.componentInstance as unknown as AnnotationPageApi;
    page.editNote({ id: 'ann-1', kind: 'highlight', body: '', excerpt: 'выделенный фрагмент' });
    page.updateNoteDraftText('мысль к фрагменту');
    page.saveNoteDraft();
    await settle();

    await flushAnnotationPush(
      { ...ANNOTATION_HIGHLIGHT, kind: 'note', body: 'мысль к фрагменту', version: 2 },
      (op) => {
        expect(op['entityId']).toBe('ann-1');
        expect(op['data']).toMatchObject({ body: 'мысль к фрагменту', kind: 'note' });
      }
    );

    expect(page.annotations()[0]).toMatchObject({ id: 'ann-1', kind: 'note', color: '#ffcc00', body: 'мысль к фрагменту' });
  });

  it('groups annotations by book section in book order', async () => {
    const fixture = await setup();
    authenticate();
    engine.sectionIndexOf.mockImplementation((cfi: string) => (cfi === 'cfi-a' ? 0 : cfi === 'cfi-b' ? 1 : null));
    engine.sectionMetas.mockReturnValue([
      { index: 0, total: 2, fraction: 0, label: 'Глава 1' },
      { index: 1, total: 2, fraction: 0.5, label: 'Глава 2' }
    ]);
    engine.fractionOfCFI.mockImplementation(async (cfi: string) => (cfi === 'cfi-a' ? 0.2 : 0.75));
    await openBook(fixture);
    http.expectOne(PROGRESS_GET).flush({ error: 'not found' }, { status: 404, statusText: 'Not Found' });
    await settle();
    await flushAnnotations([
      { ...ANNOTATION_HIGHLIGHT, id: 'ann-b', locator: { type: 'cfi', cfi: 'cfi-b' }, createdAt: '2026-12-09T10:00:00.000Z' },
      { ...ANNOTATION_HIGHLIGHT, id: 'ann-a', locator: { type: 'cfi', cfi: 'cfi-a' }, createdAt: '2026-12-09T10:01:00.000Z' }
    ]);

    const page = fixture.componentInstance as unknown as AnnotationPageApi;
    const groups = page.groupedAnnotations();
    expect(groups.map((group) => group.title)).toEqual(['Глава 1', 'Глава 2']);
    // Точная позиция внутри раздела заменяет процент начала главы (0% → 20%).
    expect(groups[0].items[0]).toMatchObject({ id: 'ann-a', fraction: 0.2 });
    expect(groups[1].items[0]).toMatchObject({ id: 'ann-b', fraction: 0.75 });
  });

  it('keeps a bookmark created offline and syncs it on retry', async () => {
    const fixture = await setup();
    authenticate();
    await openBook(fixture);
    http.expectOne(PROGRESS_GET).flush({ error: 'not found' }, { status: 404, statusText: 'Not Found' });
    await settle();
    await flushAnnotations();

    const page = fixture.componentInstance as unknown as AnnotationPageApi;
    page.currentCfi.set('cfi-offline');
    page.currentTocLabel.set('Офлайн-глава');
    page.toggleBookmark();
    await settle();

    // Первый push упал (нет сети) — закладка осталась в списке с локальным id.
    const { ReaderAnnotationsStore } = await import('../../reader-annotations');
    const store = TestBed.inject(ReaderAnnotationsStore);
    const firstFlush = store.flush();
    await settle();
    const failed = http.expectOne(SYNC_PUSH);
    const operationId = JSON.parse(failed.request.body as string).operations[0].operationId;
    failed.flush({ error: 'offline' }, { status: 0, statusText: 'Unknown Error' });
    await firstFlush;
    await settle();
    expect(page.annotations().length).toBe(1);
    const localId = page.annotations()[0].id;

    const retry = store.flush();
    await settle();
    const resent = http.expectOne(SYNC_PUSH);
    expect(JSON.parse(resent.request.body as string).operations[0].operationId).toBe(operationId);
    resent.flush({
      results: [{
        operationId,
        status: 'applied',
        entity: {
          id: localId,
          fileId: 'file-1',
          kind: 'bookmark',
          locator: { type: 'cfi', cfi: 'cfi-offline' },
          excerpt: 'Офлайн-глава',
          version: 1,
          createdAt: '2026-12-09T10:06:00.000Z',
          updatedAt: '2026-12-09T10:06:00.000Z'
        }
      }],
      nextCursor: 1
    });
    await settle();
    flushSyncPull();
    await retry;
    await settle();

    // Локальный UUIDv4 закладки сохраняется и после синхронизации.
    expect(page.annotations().map((item) => item.id)).toEqual([localId]);
  });
});
