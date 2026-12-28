import { TestBed } from '@angular/core/testing';

import { AuthStore } from '@app/services/auth/auth-store';
import { DeviceService } from '@app/services/device/device.service';
import {
  DEFAULT_READER_PREFS,
  defaultReaderPrefs,
  parseReaderPrefs,
  READER_FONT_SIZE_MAX,
  READER_INLINE_SIZE_MIN,
  READER_LINE_HEIGHT_MIN,
  READER_MARGIN_MAX,
  ReaderPrefsService
} from './reader-prefs';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

const USER_A = {
  id: '11111111-1111-1111-1111-111111111111',
  login: 'a',
  role: 'reader' as const,
  createdAt: '2026-11-01T10:00:00Z',
  updatedAt: '2026-11-01T10:00:00Z'
};
const USER_B = { ...USER_A, id: '22222222-2222-2222-2222-222222222222', login: 'b' };

describe('parseReaderPrefs', () => {
  it('returns defaults for empty or broken input', () => {
    expect(parseReaderPrefs(null)).toEqual(DEFAULT_READER_PREFS);
    expect(parseReaderPrefs('not json')).toEqual(DEFAULT_READER_PREFS);
    expect(parseReaderPrefs('{"theme":"neon","flow":"diagonal","font":"comic"}')).toEqual(DEFAULT_READER_PREFS);
  });

  it('keeps valid values and clamps numbers', () => {
    expect(
      parseReaderPrefs(
        '{"theme":"dark","flow":"scrolled","fontSize":100000,"lineHeight":0.01,"columns":1,"margin":5000,"maxInlineSize":10}'
      )
    ).toEqual({
      ...DEFAULT_READER_PREFS,
      theme: 'dark',
      flow: 'scrolled',
      fontSize: READER_FONT_SIZE_MAX,
      lineHeight: READER_LINE_HEIGHT_MIN,
      columns: 1,
      margin: READER_MARGIN_MAX,
      maxInlineSize: READER_INLINE_SIZE_MIN,
      // До выделения comic-объекта общие flow/columns мигрируют и в настройки комиксов.
      comic: { ...DEFAULT_READER_PREFS.comic, flow: 'scrolled', columns: 1 }
    });
  });

  it('parses header/footer modes and custom theme', () => {
    const prefs = parseReaderPrefs(
      '{"header":"hidden","footer":"bar","theme":"custom",' +
        '"custom":{"background":"#112233","color":"#EEDDCC","image":"https://x/pic.jpg"}}'
    );
    expect(prefs.header).toBe('hidden');
    expect(prefs.footer).toBe('bar');
    expect(prefs.custom).toEqual({
      background: '#112233',
      color: '#eeddcc',
      image: 'https://x/pic.jpg',
      imageMode: 'tile'
    });
  });

  it('parses the footnote mode with popup default', () => {
    expect(parseReaderPrefs(null).footnoteMode).toBe('popup');
    expect(parseReaderPrefs('{"footnoteMode":"navigate"}').footnoteMode).toBe('navigate');
    expect(parseReaderPrefs('{"footnoteMode":"weird"}').footnoteMode).toBe('popup');
  });

  it('parses chrome settings with color overrides', () => {
    const prefs = parseReaderPrefs('{"chrome":"book","chromeColor":"#AABBCC","chromeAccent":"oops"}');
    expect(prefs.chrome).toBe('book');
    expect(prefs.chromeColor).toBe('#aabbcc');
    // Невалидный цвет — «авто».
    expect(prefs.chromeAccent).toBe('');
    expect(parseReaderPrefs('{"chrome":"neon"}').chrome).toBe('app');
  });

  it('parses input toggles and defaults them to enabled', () => {
    expect(parseReaderPrefs('{"clickTurn":false,"wheelTurn":false,"swipeTurn":false}')).toMatchObject({
      clickTurn: false,
      wheelTurn: false,
      swipeTurn: false
    });
    expect(parseReaderPrefs('{"clickTurn":"yes"}')).toMatchObject({
      clickTurn: true,
      wheelTurn: true,
      swipeTurn: true
    });
  });

  it('migrates legacy shared comic settings once and then keeps them isolated', () => {
    const migrated = parseReaderPrefs(
      '{"flow":"scrolled","columns":1,"comicDirection":"rtl","comicFit":"width"}'
    );
    expect(migrated.flow).toBe('scrolled');
    expect(migrated.comic).toEqual({
      flow: 'scrolled',
      columns: 1,
      direction: 'rtl',
      turnDirection: 'ltr',
      zoomPanEnabled: true,
      keepZoomOnTurn: false,
      fit: 'width',
      fitWidth: 100,
      header: 'full',
      footer: 'full'
    });

    // Книжный flow больше не перетягивает комиксный, если объект comic уже сохранён.
    const isolated = parseReaderPrefs(
      '{"flow":"scrolled","comic":{"flow":"paginated","columns":2,"fit":"custom","fitWidth":999}}'
    );
    expect(isolated.comic.flow).toBe('paginated');
    expect(isolated.comic.fit).toBe('custom');
    expect(isolated.comic.fitWidth).toBe(250);
  });

  it('parses font weight, italics and uploaded fonts', () => {
    const raw = JSON.stringify({
      font: 'custom:abc',
      fontWeight: 600,
      italic: 'off',
      customFonts: [
        {
          id: 'abc',
          name: 'PT "Serif"',
          fileName: 'PTSerif.ttf',
          format: 'truetype',
          data: 'data:font/ttf;base64,AAEAAA'
        },
        // Битая запись без data отбрасывается.
        { id: 'broken', name: 'Empty' }
      ]
    });
    const prefs = parseReaderPrefs(raw);
    expect(prefs.font).toBe('custom:abc');
    expect(prefs.fontWeight).toBe(600);
    expect(prefs.italic).toBe('off');
    expect(prefs.customFonts).toHaveLength(1);
    // Кавычки в имени семейства вычищены.
    expect(prefs.customFonts[0].name).toBe('PT Serif');

    // Ссылка на несуществующий шрифт и невалидные значения — дефолты.
    const invalid = parseReaderPrefs('{"font":"custom:missing","fontWeight":123,"italic":"maybe"}');
    expect(invalid.font).toBe('serif');
    expect(invalid.fontWeight).toBe(400);
    expect(invalid.italic).toBe('auto');
  });

  it('sanitizes custom theme values', () => {
    const prefs = parseReaderPrefs(
      '{"theme":"custom","custom":{"background":"red","color":"#12345","image":"x\\")}body{display:none"}}'
    );
    expect(prefs.custom.background).toBe(DEFAULT_READER_PREFS.custom.background);
    expect(prefs.custom.color).toBe(DEFAULT_READER_PREFS.custom.color);
    // Опасные для CSS-синтаксиса символы вычищены.
    expect(prefs.custom.image).not.toMatch(/["'()\\\s]/);
  });
});

describe('defaultReaderPrefs', () => {
  it('defaults to scrolled flow and compact chrome on mobile', () => {
    const mobile = defaultReaderPrefs('mobile');
    expect(mobile.flow).toBe('scrolled');
    expect(mobile.header).toBe('compact');
    expect(mobile.footer).toBe('bar');
    expect(defaultReaderPrefs('tablet')).toEqual(DEFAULT_READER_PREFS);
    expect(defaultReaderPrefs('desktop')).toEqual(DEFAULT_READER_PREFS);
  });
});

describe('ReaderPrefsService on mobile', () => {
  it('starts with the mobile defaults', () => {
    TestBed.configureTestingModule({
      providers: [
        {
          provide: DeviceService,
          useValue: { id: 'dev-1', name: 'Chrome · Android', formFactor: 'mobile', touch: true }
        }
      ]
    });
    expect(TestBed.inject(ReaderPrefsService).prefs().flow).toBe('scrolled');
  });
});

describe('ReaderPrefsService', () => {
  let service: ReaderPrefsService;
  let authStore: AuthStore;

  beforeEach(() => {
    TestBed.configureTestingModule({});
    service = TestBed.inject(ReaderPrefsService);
    authStore = TestBed.inject(AuthStore);
  });

  it('starts with defaults and applies patches', () => {
    expect(service.prefs()).toEqual(DEFAULT_READER_PREFS);
    service.update({ theme: 'sepia', fontSize: 130 });
    expect(service.prefs()).toEqual({ ...DEFAULT_READER_PREFS, theme: 'sepia', fontSize: 130 });
  });

  it('updates custom theme piecemeal', () => {
    service.updateCustom({ background: '#101010' });
    service.updateCustom({ image: 'https://x/bg.png', imageMode: 'cover' });
    expect(service.prefs().custom).toEqual({
      background: '#101010',
      color: DEFAULT_READER_PREFS.custom.color,
      image: 'https://x/bg.png',
      imageMode: 'cover'
    });
  });

  it('updates comic prefs without touching book flow, columns, header and footer', () => {
    service.update({ flow: 'scrolled', columns: 1, header: 'full', footer: 'bar' });
    service.updateComic({ flow: 'paginated', columns: 2, direction: 'rtl', turnDirection: 'ltr', zoomPanEnabled: false, fit: 'custom', fitWidth: 140, header: 'hidden', footer: 'off' });
    expect(service.prefs().flow).toBe('scrolled');
    expect(service.prefs().columns).toBe(1);
    expect(service.prefs().header).toBe('full');
    expect(service.prefs().footer).toBe('bar');
    expect(service.prefs().comic).toEqual({
      flow: 'paginated',
      columns: 2,
      direction: 'rtl',
      turnDirection: 'ltr',
      zoomPanEnabled: false,
      keepZoomOnTurn: false,
      fit: 'custom',
      fitWidth: 140,
      header: 'hidden',
      footer: 'off'
    });
  });

  it('clamps updates through parse', () => {
    service.update({ fontSize: 100000 });
    expect(service.prefs().fontSize).toBe(READER_FONT_SIZE_MAX);
  });

  it('renames and removes uploaded fonts, resetting selection on delete', () => {
    const font = {
      id: 'f1',
      name: 'Literata',
      fileName: 'Literata.woff2',
      format: 'woff2' as const,
      data: 'data:font/woff2;base64,d09GMg'
    };
    service.update({ customFonts: [font], font: 'custom:f1' });
    service.updateCustomFont('f1', { name: 'My Literata' });
    expect(service.prefs().customFonts[0].name).toBe('My Literata');
    expect(service.prefs().font).toBe('custom:f1');

    service.removeCustomFont('f1');
    expect(service.prefs().customFonts).toEqual([]);
    expect(service.prefs().font).toBe('serif');
  });

  it('keeps prefs per user', async () => {
    authStore.applyUser(USER_A);
    TestBed.flushEffects();
    await tick();
    service.update({ theme: 'dark' });
    await tick();

    // Другой пользователь видит свои (дефолтные) настройки…
    authStore.applyUser(USER_B);
    TestBed.flushEffects();
    await tick();
    expect(service.prefs().theme).toBe('light');

    // …а при возврате первого его настройки поднимаются обратно.
    authStore.applyUser(USER_A);
    TestBed.flushEffects();
    await tick();
    expect(service.prefs().theme).toBe('dark');
  });
});
