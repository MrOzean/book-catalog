import { Component, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { FormsModule } from '@angular/forms';

import { RadioGroup, RadioGroupOption } from './radio-group';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve, 25));

type Mode = 'pages' | 'infinite';

// Хост с ngModel: компонент — ControlValueAccessor, потребители работают
// с ним как с обычным контролом формы.
@Component({
  imports: [RadioGroup, FormsModule],
  template: `
    <bc-radio-group
      ariaLabel="Режим ленты"
      [options]="options()"
      [ngModel]="mode()"
      (ngModelChange)="mode.set($event)"
      [disabled]="disabled()"
      size="small"
    />
  `
})
class Host {
  readonly options = signal<readonly RadioGroupOption<Mode>[]>([
    { value: 'pages', label: 'Страницы' },
    { value: 'infinite', label: 'Лента' }
  ]);
  readonly mode = signal<Mode>('pages');
  readonly disabled = signal(false);
}

/** Полный цикл CD приложения: дочерние zorro-контролы сидят внутри OnPush. */
async function settle(fixture: ComponentFixture<unknown>): Promise<void> {
  fixture.detectChanges();
  await tick();
  TestBed.tick();
  fixture.detectChanges();
}

describe('RadioGroup (bc-radio-group)', () => {
  beforeEach(async () => {
    await TestBed.configureTestingModule({ imports: [Host] }).compileComponents();
  });

  it('renders solid radio buttons from options and marks the current value', async () => {
    const fixture = TestBed.createComponent(Host);
    await settle(fixture);

    const group = fixture.nativeElement.querySelector('nz-radio-group');
    expect(group?.classList.contains('ant-radio-group-solid')).toBe(true);
    expect(group?.classList.contains('ant-radio-group-small')).toBe(true);
    expect(group?.getAttribute('aria-label')).toBe('Режим ленты');

    const buttons = fixture.nativeElement.querySelectorAll('.ant-radio-button-wrapper');
    expect(buttons.length).toBe(2);
    expect(buttons[0].textContent?.trim()).toBe('Страницы');
    expect(buttons[0].classList.contains('ant-radio-button-wrapper-checked')).toBe(true);
    expect(buttons[1].classList.contains('ant-radio-button-wrapper-checked')).toBe(false);
  });

  it('propagates clicks to ngModel and applies external ngModel changes', async () => {
    const fixture = TestBed.createComponent(Host);
    await settle(fixture);

    const buttons = (fixture.nativeElement as HTMLElement).querySelectorAll<HTMLElement>('.ant-radio-button-wrapper');
    buttons[1].click();
    await settle(fixture);
    expect(fixture.componentInstance.mode()).toBe('infinite');
    expect(buttons[1].classList.contains('ant-radio-button-wrapper-checked')).toBe(true);

    fixture.componentInstance.mode.set('pages');
    await settle(fixture);
    expect(buttons[0].classList.contains('ant-radio-button-wrapper-checked')).toBe(true);
  });

  it('supports numeric option values', async () => {
    @Component({
      imports: [RadioGroup, FormsModule],
      template: `
        <bc-radio-group [options]="columns" [(ngModel)]="count" />
      `
    })
    class NumericHost {
      readonly columns: readonly RadioGroupOption<number>[] = [
        { value: 1, label: 'Одна' },
        { value: 2, label: 'Две' }
      ];
      count = 2;
    }

    const fixture = TestBed.createComponent(NumericHost);
    await settle(fixture);

    const buttons = (fixture.nativeElement as HTMLElement).querySelectorAll<HTMLElement>('.ant-radio-button-wrapper');
    expect(buttons[1].classList.contains('ant-radio-button-wrapper-checked')).toBe(true);
    buttons[0].click();
    await settle(fixture);
    expect(fixture.componentInstance.count).toBe(1);
  });

  it('disables the whole group from the disabled input', async () => {
    const fixture = TestBed.createComponent(Host);
    await settle(fixture);

    const group = fixture.nativeElement.querySelector('bc-radio-group');
    fixture.componentInstance.disabled.set(true);
    await settle(fixture);
    expect(group?.querySelector('input[type="radio"]')?.hasAttribute('disabled')).toBe(true);

    fixture.componentInstance.disabled.set(false);
    await settle(fixture);
    const buttons = (fixture.nativeElement as HTMLElement).querySelectorAll<HTMLElement>('.ant-radio-button-wrapper');
    buttons[1].click();
    await settle(fixture);
    expect(fixture.componentInstance.mode()).toBe('infinite');
  });

  it('works as a direct root component with setInput', async () => {
    const fixture = TestBed.createComponent(RadioGroup);
    fixture.componentRef.setInput('options', [
      { value: 'pages', label: 'Страницы' },
      { value: 'infinite', label: 'Лента' }
    ]);
    const received: string[] = [];
    fixture.componentInstance.registerOnChange((v) => received.push(v as string));
    fixture.detectChanges();
    await fixture.whenStable();
    await tick();
    fixture.detectChanges();

    const buttons = (fixture.nativeElement as HTMLElement).querySelectorAll<HTMLElement>('.ant-radio-button-wrapper');
    buttons[1].click();
    await fixture.whenStable();
    expect(received).toEqual(['infinite']);

    fixture.componentRef.setInput('disabled', true);
    await fixture.whenStable();
    fixture.detectChanges();
    expect(buttons[0].querySelector('input')?.disabled).toBe(true);

    vi.spyOn(buttons[0], 'getBoundingClientRect').mockReturnValue({ top: 0 } as DOMRect);
    vi.spyOn(buttons[1], 'getBoundingClientRect').mockReturnValue({ top: 40 } as DOMRect);
    fixture.componentRef.setInput('options', [
      { value: 'pages', label: 'Страницы' },
      { value: 'infinite', label: 'Лента длинная' }
    ]);
    await fixture.whenStable();
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('nz-radio-group')?.classList.contains('radio-group--wrapped')).toBe(true);
  });

  it('switches to detached chips when buttons wrap to another row', async () => {
    const fixture = TestBed.createComponent(Host);
    await settle(fixture);

    const buttons = (fixture.nativeElement as HTMLElement).querySelectorAll<HTMLElement>('.ant-radio-button-wrapper');
    const group = fixture.nativeElement.querySelector('nz-radio-group')!;
    expect(group.classList.contains('radio-group--wrapped')).toBe(false);

    // jsdom не считает геометрию — мокаем перенос второй кнопки на новую строку
    // и триггерим проверку сменой опций (как при смене языка).
    vi.spyOn(buttons[0], 'getBoundingClientRect').mockReturnValue({ top: 0 } as DOMRect);
    vi.spyOn(buttons[1], 'getBoundingClientRect').mockReturnValue({ top: 38 } as DOMRect);

    fixture.componentInstance.options.update((opts) => [...opts]);
    await settle(fixture);
    expect(group.classList.contains('radio-group--wrapped')).toBe(true);

    // Контейнер расширился: обе кнопки снова в одну строку — единый сегмент.
    vi.spyOn(buttons[1], 'getBoundingClientRect').mockReturnValue({ top: 0 } as DOMRect);
    fixture.componentInstance.options.update((opts) => [...opts]);
    await settle(fixture);
    expect(group.classList.contains('radio-group--wrapped')).toBe(false);
  });
});
