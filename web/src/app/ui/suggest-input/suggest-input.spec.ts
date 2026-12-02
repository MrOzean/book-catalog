import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { OpenAPI } from '@app/api/generated';
import { SuggestInput } from './suggest-input';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('SuggestInput', () => {
  beforeEach(async () => {
    OpenAPI.BASE = '';
    await TestBed.configureTestingModule({
      imports: [SuggestInput],
      providers: [provideHttpClient(), provideHttpClientTesting()]
    }).compileComponents();
  });

  /** Создаёт компонент и обрабатывает initial-запрос топ-значений (пустой query). */
  async function createAndFlush(field: string, initialItems: string[] = []) {
    const fixture = TestBed.createComponent(SuggestInput);
    if (field) {
      fixture.componentRef.setInput('field', field);
    }
    fixture.componentRef.setInput('debounceMs', 0);
    fixture.detectChanges();
    const http = TestBed.inject(HttpTestingController);
    if (field) {
      await tick();
      const initial = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters'));
      expect(initial.request.url).not.toContain('query=');
      initial.flush({ items: initialItems });
      await fixture.whenStable();
    } else {
      await fixture.whenStable();
    }
    return fixture;
  }

  it('loads top suggestions on init so the opened dropdown is not empty', async () => {
    const fixture = await createAndFlush('authors', ['Пушкин Александр Сергеевич']);

    expect(fixture.componentInstance['options']()).toEqual(['Пушкин Александр Сергеевич']);
    TestBed.inject(HttpTestingController).verify();
  });

  it('fetches suggestions for the typed value', async () => {
    const fixture = await createAndFlush('authors');
    const http = TestBed.inject(HttpTestingController);

    fixture.componentInstance['onSearch']('пуш');
    await tick();
    const request = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters'));
    expect(request.request.url).toContain('field=authors');
    expect(request.request.url).toContain('query=%D0%BF%D1%83%D1%88');
    request.flush({ items: ['Пушкин Александр Сергеевич'] });
    await fixture.whenStable();

    expect(fixture.componentInstance['options']()).toEqual(['Пушкин Александр Сергеевич']);
    http.verify();
  });

  it('cancels the stale request when the value changes quickly', async () => {
    const fixture = await createAndFlush('series');
    const http = TestBed.inject(HttpTestingController);

    fixture.componentInstance['onSearch']('hor');
    await tick();
    const stale = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters'));
    fixture.componentInstance['onSearch']('horus');
    await tick();
    const fresh = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters'));

    expect(stale.cancelled).toBe(true);
    expect(fresh.request.url).toContain('query=horus');
    fresh.flush({ items: ['Horus Heresy'] });
    await fixture.whenStable();

    expect(fixture.componentInstance['options']()).toEqual(['Horus Heresy']);
    http.verify();
  });

  it('reloads top suggestions when the library scope changes', async () => {
    const fixture = await createAndFlush('authors', ['Общий Автор']);
    const http = TestBed.inject(HttpTestingController);

    fixture.componentRef.setInput('libraryId', 'lib-1');
    fixture.detectChanges();
    await tick();
    const scoped = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters'));
    expect(scoped.request.url).toContain('libraryId=lib-1');
    expect(scoped.request.url).not.toContain('query=');
    scoped.flush({ items: ['Библиотечный Автор'] });
    await fixture.whenStable();

    expect(fixture.componentInstance['options']()).toEqual(['Библиотечный Автор']);
    http.verify();
  });

  it('reports loading while suggestions are in flight and clears it on response or error', async () => {
    const fixture = TestBed.createComponent(SuggestInput);
    fixture.componentRef.setInput('field', 'authors');
    fixture.componentRef.setInput('debounceMs', 0);
    fixture.detectChanges();
    const http = TestBed.inject(HttpTestingController);
    const loading = fixture.componentInstance['loading'];

    // Initial-запрос топ-значений.
    await tick();
    const initial = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters'));
    expect(loading()).toBe(true);
    initial.flush({ items: [] });
    await fixture.whenStable();
    expect(loading()).toBe(false);

    // Ошибка сети тоже гасит индикатор (подсказки просто пустеют).
    fixture.componentInstance['onSearch']('гого');
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/search/filters'))
      .flush('boom', { status: 500, statusText: 'Server Error' });
    await fixture.whenStable();
    expect(loading()).toBe(false);
    expect(fixture.componentInstance['options']()).toEqual([]);
    http.verify();
  });

  it('does not request suggestions without a field', async () => {
    const fixture = await createAndFlush('');
    const http = TestBed.inject(HttpTestingController);

    fixture.componentInstance['onSearch']('текст');
    await tick();

    http.expectNone((r) => r.url.startsWith('/api/v1/search/filters'));
    expect(fixture.componentInstance['options']()).toEqual([]);
    http.verify();
  });

  it('emits normalized values on model change (trim, no empties or duplicates)', async () => {
    const fixture = await createAndFlush('authors');
    const emitted: string[][] = [];
    fixture.componentInstance.valuesChange.subscribe((values: string[]) => emitted.push(values));

    fixture.componentInstance['onModelChange']([' Пушкин ', '', 'Пушкин', 'Гоголь']);

    expect(emitted).toEqual([['Пушкин', 'Гоголь']]);
  });

  it('wraps the select in bc-select when a label is set (no placeholder duplicate)', async () => {
    const fixture = TestBed.createComponent(SuggestInput);
    fixture.componentRef.setInput('label', 'Автор');
    fixture.componentRef.setInput('placeholder', 'Автор…');
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    const root = fixture.nativeElement as HTMLElement;
    expect(root.querySelector('bc-select .select__label')?.textContent).toContain('Автор');
    // Плейсхолдер у nz-select не задаём — его роль выполняет лейбл
    // (nz-select-placeholder рендерится всегда, но остаётся пустым).
    const placeholder = root.querySelector('.ant-select-selection-placeholder');
    expect(placeholder?.textContent?.trim() ?? '').toBe('');
  });

  it('passes external values into the select', async () => {
    const fixture = await createAndFlush('authors');
    fixture.componentRef.setInput('values', ['Пушкин', 'Гоголь']);
    await fixture.whenStable();
    fixture.detectChanges();

    const tags = [...(fixture.nativeElement as HTMLElement).querySelectorAll('.ant-select-selection-item')].map(
      (el) => el.textContent?.trim()
    );
    expect(tags.join(' ')).toContain('Пушкин');
    expect(tags.join(' ')).toContain('Гоголь');
  });
});
