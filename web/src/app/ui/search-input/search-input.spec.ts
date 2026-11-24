import { TestBed } from '@angular/core/testing';

import { provideNzIcons } from 'ng-zorro-antd/icon';
import { SearchOutline } from '@ant-design/icons-angular/icons';

import { SearchInput } from './search-input';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('SearchInput', () => {
  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [SearchInput],
      providers: [provideNzIcons([SearchOutline])]
    }).compileComponents();
  });

  it('emits debounced value changes', async () => {
    const fixture = TestBed.createComponent(SearchInput);
    fixture.componentRef.setInput('debounceMs', 0);
    const emitted: string[] = [];
    fixture.componentInstance.valueChange.subscribe((value: string) => emitted.push(value));
    await fixture.whenStable();

    const input = (fixture.nativeElement as HTMLElement).querySelector('input')!;
    input.value = 'strugatsky';
    input.dispatchEvent(new Event('input'));
    await tick();

    expect(emitted).toEqual(['strugatsky']);
  });

  it('syncs external value without emitting', async () => {
    const fixture = TestBed.createComponent(SearchInput);
    fixture.componentRef.setInput('debounceMs', 0);
    const emitted: string[] = [];
    fixture.componentInstance.valueChange.subscribe((value: string) => emitted.push(value));

    fixture.componentRef.setInput('value', 'lem');
    await fixture.whenStable();
    await tick();

    const input = (fixture.nativeElement as HTMLElement).querySelector('input')!;
    expect(input.value).toBe('lem');
    expect(emitted).toEqual([]);
  });
});
