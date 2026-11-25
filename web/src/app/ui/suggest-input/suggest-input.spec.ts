import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { NzAutocompleteOptionComponent } from 'ng-zorro-antd/auto-complete';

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

  async function typeValue(fixture: { nativeElement: HTMLElement }, value: string): Promise<void> {
    const input = fixture.nativeElement.querySelector('input')!;
    input.value = value;
    input.dispatchEvent(new Event('input'));
    await tick();
  }

  it('fetches suggestions for the typed value', async () => {
    const fixture = TestBed.createComponent(SuggestInput);
    fixture.componentRef.setInput('field', 'authors');
    fixture.componentRef.setInput('debounceMs', 0);
    await fixture.whenStable();
    const http = TestBed.inject(HttpTestingController);

    await typeValue(fixture, 'пуш');
    const request = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters'));
    expect(request.request.url).toContain('field=authors');
    expect(request.request.url).toContain('query=%D0%BF%D1%83%D1%88');
    request.flush({ items: ['Пушкин Александр Сергеевич'] });
    await fixture.whenStable();

    expect(fixture.componentInstance['options']()).toEqual(['Пушкин Александр Сергеевич']);
    http.verify();
  });

  it('cancels the stale request when the value changes quickly', async () => {
    const fixture = TestBed.createComponent(SuggestInput);
    fixture.componentRef.setInput('field', 'series');
    fixture.componentRef.setInput('debounceMs', 0);
    await fixture.whenStable();
    const http = TestBed.inject(HttpTestingController);

    await typeValue(fixture, 'hor');
    const stale = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters'));
    await typeValue(fixture, 'horus');
    const fresh = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters'));

    expect(stale.cancelled).toBe(true);
    expect(fresh.request.url).toContain('query=horus');
    fresh.flush({ items: ['Horus Heresy'] });
    await fixture.whenStable();

    expect(fixture.componentInstance['options']()).toEqual(['Horus Heresy']);
    http.verify();
  });

  it('does not request suggestions for an empty value', async () => {
    const fixture = TestBed.createComponent(SuggestInput);
    fixture.componentRef.setInput('field', 'genres');
    fixture.componentRef.setInput('debounceMs', 0);
    await fixture.whenStable();
    const http = TestBed.inject(HttpTestingController);

    await typeValue(fixture, '   ');

    http.expectNone((r) => r.url.startsWith('/api/v1/search/filters'));
    expect(fixture.componentInstance['options']()).toEqual([]);
    http.verify();
  });

  // Регрессия: nz-auto-option рендерит только ng-content, nzLabel в списке не
  // отображается — текст опции должен быть спроецирован явно.
  it('renders suggestion text inside the dropdown options', async () => {
    const fixture = TestBed.createComponent(SuggestInput);
    fixture.componentRef.setInput('field', 'authors');
    fixture.componentRef.setInput('debounceMs', 0);
    await fixture.whenStable();
    const http = TestBed.inject(HttpTestingController);

    const input = (fixture.nativeElement as HTMLElement).querySelector('input')!;
    input.dispatchEvent(new Event('focusin'));
    await typeValue(fixture, 'пуш');
    http.expectOne((r) => r.url.startsWith('/api/v1/search/filters')).flush({ items: ['Пушкин А.'] });
    await fixture.whenStable();
    fixture.detectChanges();
    await tick();

    const contents = [...document.querySelectorAll('.ant-select-item-option-content')].map((el) =>
      el.textContent?.trim()
    );
    expect(contents).toContain('Пушкин А.');
    http.verify();
  });

  it('emits commit on option selection', async () => {
    const fixture = TestBed.createComponent(SuggestInput);
    fixture.componentRef.setInput('field', 'authors');
    await fixture.whenStable();
    const emitted: string[] = [];
    fixture.componentInstance.commit.subscribe((value: string) => emitted.push(value));

    const option = { nzValue: 'Пушкин Александр Сергеевич' } as NzAutocompleteOptionComponent;
    fixture.componentInstance['onSelectionChange'](option);

    expect(emitted).toEqual(['Пушкин Александр Сергеевич']);
  });

  it('emits commit with free text on Enter when the panel is closed', async () => {
    const fixture = TestBed.createComponent(SuggestInput);
    fixture.componentRef.setInput('field', 'authors');
    await fixture.whenStable();
    const emitted: string[] = [];
    fixture.componentInstance.commit.subscribe((value: string) => emitted.push(value));

    const input = (fixture.nativeElement as HTMLElement).querySelector('input')!;
    fixture.componentInstance['control'].setValue('струг');
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));

    expect(emitted).toEqual(['струг']);
  });
});
