import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, ParamMap, convertToParamMap, provideRouter } from '@angular/router';
import { BehaviorSubject } from 'rxjs';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  CloseOutline,
  ColumnWidthOutline,
  FilterOutline,
  MenuOutline,
  MinusOutline,
  SearchOutline,
  SettingOutline,
  TableOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { NzMessageService } from 'ng-zorro-antd/message';

import { OpenAPI } from '@app/api/generated';
import { CatalogPage } from './catalog';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

/** Initial-загрузка топ-подсказок полей автора/серии/ключевого слова. */
function flushInitialSuggestions(http: HttpTestingController): void {
  for (const field of ['authors', 'series', 'keywords']) {
    http
      .expectOne((r) => r.url.startsWith('/api/v1/search/filters') && r.url.includes(`field=${field}`))
      .flush({ items: [] });
  }
}

describe('CatalogPage cursor pagination', () => {
  let params$: BehaviorSubject<ParamMap>;

  beforeEach(async () => {
    OpenAPI.BASE = '';
    // Тестовое окружение без localStorage — минимальный стаб для CatalogPrefs.
    const store = new Map<string, string>();
    (globalThis as Record<string, unknown>)['localStorage'] = {
      getItem: (key: string) => store.get(key) ?? null,
      setItem: (key: string, value: string) => void store.set(key, String(value)),
      removeItem: (key: string) => void store.delete(key),
      clear: () => store.clear(),
      key: (index: number) => [...store.keys()][index] ?? null,
      length: 0
    } as Storage;
    params$ = new BehaviorSubject(convertToParamMap({}));
    const routeStub = {
      snapshot: { data: {}, queryParamMap: convertToParamMap({}) },
      queryParamMap: params$.asObservable()
    };

    await TestBed.configureTestingModule({
      imports: [
        CatalogPage,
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
        provideNzIcons([
          CloseOutline,
          ColumnWidthOutline,
          FilterOutline,
          MenuOutline,
          MinusOutline,
          SearchOutline,
          SettingOutline,
          TableOutline
        ]),
        { provide: ActivatedRoute, useValue: routeStub },
        // CatalogPage показывает сообщения валидации фильтров тостами.
        { provide: NzMessageService, useValue: { warning: () => void 0, error: () => void 0 } }
      ]
    }).compileComponents();
  });

  afterEach(() => {
    // Angular запускает Vitest без изоляции файлов: не оставляем стабы и spy
    // следующему набору тестов в том же worker.
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('requests the next page by cursor from nextCursor and resets on filter change', async () => {
    const fixture = TestBed.createComponent(CatalogPage);
    await fixture.whenStable();
    const http = TestBed.inject(HttpTestingController);

    // Фоновые подстановки фильтров: список библиотек — один раз на старте.
    await tick();
    const libraries = http.expectOne((r) => r.url.startsWith('/api/v1/libraries'));
    libraries.flush({ items: [] });

    // Фасетки выпадающих списков (языки, жанры) — один раз на старте.
    const languages = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters') && r.url.includes('field=languages'));
    languages.flush({ items: ['ru', 'en'] });
    const genres = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters') && r.url.includes('field=genres'));
    genres.flush({ items: ['sf_action'] });
    flushInitialSuggestions(http);
    await tick();

    // Страница 1 — по номеру, backend возвращает курсор продолжения.
    const first = http.expectOne((r) => r.url.startsWith('/api/v1/search/publications'));
    expect(first.request.url).toContain('page=1');
    expect(first.request.url).not.toContain('cursor=');
    first.flush({ items: [], page: 1, pageSize: 24, hasMore: true, nextCursor: 'cursor-page-2' });
    await tick();

    // Страница 2 — по курсору, без номера страницы (API отклоняет их вместе).
    params$.next(convertToParamMap({ page: '2' }));
    await tick();
    const second = http.expectOne((r) => r.url.startsWith('/api/v1/search/publications'));
    expect(second.request.url).toContain('cursor=cursor-page-2');
    expect(second.request.url).not.toContain('page=');
    second.flush({ items: [], hasMore: true, nextCursor: 'cursor-page-3' });
    await tick();

    // Смена фильтра сбрасывает цепочку курсоров: снова номерная страница.
    params$.next(convertToParamMap({ page: '2', availability: 'missing' }));
    await tick();
    const filtered = http.expectOne((r) => r.url.startsWith('/api/v1/search/publications'));
    expect(filtered.request.url).toContain('page=2');
    expect(filtered.request.url).not.toContain('cursor=');
    filtered.flush({ items: [], page: 2, pageSize: 24, hasMore: false });
    await tick();

    http.verify();
  });

  it('sends list filters as repeated params and the year range as yearMin/yearMax', async () => {
    params$.next(
      convertToParamMap({
        genre: ['sf_action', 'fantasy'],
        format: ['fb2', 'epub'],
        language: 'ru',
        author: ['Абнетт', 'Макнилл'],
        keyword: 'imperium',
        isbn: ['978-5-17-000000-0', '978-5-17-000000-1'],
        yearMin: '1990',
        yearMax: '2000'
      })
    );

    const fixture = TestBed.createComponent(CatalogPage);
    await fixture.whenStable();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries')).flush({ items: [] });
    http
      .expectOne((r) => r.url.startsWith('/api/v1/search/filters') && r.url.includes('field=languages'))
      .flush({ items: [] });
    http
      .expectOne((r) => r.url.startsWith('/api/v1/search/filters') && r.url.includes('field=genres'))
      .flush({ items: [] });
    flushInitialSuggestions(http);
    await tick();

    // API принимает списки повторением параметра (OR внутри группы).
    const request = http.expectOne((r) => r.url.startsWith('/api/v1/search/publications'));
    expect(request.request.url).toContain('genre=sf_action');
    expect(request.request.url).toContain('genre=fantasy');
    expect(request.request.url).toContain('format=fb2');
    expect(request.request.url).toContain('format=epub');
    expect(request.request.url).toContain('language=ru');
    expect(request.request.url).toContain('author=%D0%90%D0%B1%D0%BD%D0%B5%D1%82%D1%82');
    expect(request.request.url).toContain('author=%D0%9C%D0%B0%D0%BA%D0%BD%D0%B8%D0%BB%D0%BB');
    expect(request.request.url).toContain('keyword=imperium');
    expect(request.request.url).toContain('isbn=978-5-17-000000-0');
    expect(request.request.url).toContain('isbn=978-5-17-000000-1');
    expect(request.request.url).toContain('yearMin=1990');
    expect(request.request.url).toContain('yearMax=2000');
    expect(request.request.url).not.toContain('year=');
    request.flush({ items: [], page: 1, pageSize: 24, hasMore: false });
    await tick();

    http.verify();
  });

  it('in infinite mode ignores the page param and appends the next portion by cursor', async () => {
    localStorage.setItem('bookcatalog.catalog.infiniteScroll', 'true');
    params$.next(convertToParamMap({ page: '5' }));

    const fixture = TestBed.createComponent(CatalogPage);
    await fixture.whenStable();
    const http = TestBed.inject(HttpTestingController);

    // Фоновые подстановки фильтров — как в обычном режиме.
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries')).flush({ items: [] });
    http
      .expectOne((r) => r.url.startsWith('/api/v1/search/filters') && r.url.includes('field=languages'))
      .flush({ items: [] });
    http
      .expectOne((r) => r.url.startsWith('/api/v1/search/filters') && r.url.includes('field=genres'))
      .flush({ items: [] });
    flushInitialSuggestions(http);
    await tick();

    // Лента всегда начинает с первой порции: номер страницы из URL игнорируем.
    const first = http.expectOne((r) => r.url.startsWith('/api/v1/search/publications'));
    expect(first.request.url).toContain('page=1');
    expect(first.request.url).not.toContain('cursor=');
    first.flush({ items: [{ id: 'p1' }], page: 1, pageSize: 24, hasMore: true, nextCursor: 'cursor-2' });
    await tick();

    // Следующая порция догружается по курсору и дописывается в список.
    const instance = fixture.componentInstance as unknown as { loadMore(): void };
    instance.loadMore();
    await tick();
    const second = http.expectOne((r) => r.url.startsWith('/api/v1/search/publications'));
    expect(second.request.url).toContain('cursor=cursor-2');
    expect(second.request.url).not.toContain('page=');
    second.flush({ items: [{ id: 'p2' }], page: 2, pageSize: 24, hasMore: false });
    await tick();

    const items = (
      fixture.componentInstance as unknown as { items: () => Array<{ id: string }> }
    ).items();
    expect(items.map((item) => item.id)).toEqual(['p1', 'p2']);

    http.verify();
  });

  it('auto-loads the next portion when the sentinel stays in the viewport after a load', async () => {
    localStorage.setItem('bookcatalog.catalog.infiniteScroll', 'true');

    // Воспроизводим гонку ленты: сентинел рендерится ещё во время первой
    // загрузки, стартовый колбэк IntersectionObserver проглатывается guard'ом
    // loading(), а после отрисовки порции сентинел остаётся в зоне видимости —
    // смены пересечения нет, наблюдатель молчит. Лента обязана догрузиться сама.
    vi.stubGlobal(
      'IntersectionObserver',
      class {
        observe(): void {}
        unobserve(): void {}
        disconnect(): void {}
      }
    );
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => setTimeout(() => cb(0), 0));
    vi.stubGlobal('cancelAnimationFrame', (id: number) => clearTimeout(id));
    // Сентинел «в зоне видимости»: его верх в пределах вьюпорта + rootMargin.
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({ top: 100 } as DOMRect);

    const fixture = TestBed.createComponent(CatalogPage);
    fixture.detectChanges();
    await fixture.whenStable();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries')).flush({ items: [] });
    http
      .expectOne((r) => r.url.startsWith('/api/v1/search/filters') && r.url.includes('field=languages'))
      .flush({ items: [] });
    http
      .expectOne((r) => r.url.startsWith('/api/v1/search/filters') && r.url.includes('field=genres'))
      .flush({ items: [] });
    flushInitialSuggestions(http);
    await tick();

    // Первая порция: hasMore, но сентинел остался на экране — ждём автодогрузку.
    const first = http.expectOne((r) => r.url.startsWith('/api/v1/search/publications'));
    first.flush({ items: [{ id: 'p1' }], page: 1, pageSize: 24, hasMore: true, nextCursor: 'cursor-2' });
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();
    await tick();

    const second = http.expectOne((r) => r.url.startsWith('/api/v1/search/publications'));
    expect(second.request.url).toContain('cursor=cursor-2');
    second.flush({ items: [{ id: 'p2' }], page: 2, pageSize: 24, hasMore: false });
    fixture.detectChanges();
    await tick();

    const items = (
      fixture.componentInstance as unknown as { items: () => Array<{ id: string }> }
    ).items();
    expect(items.map((item) => item.id)).toEqual(['p1', 'p2']);

    http.verify();
  });
});
