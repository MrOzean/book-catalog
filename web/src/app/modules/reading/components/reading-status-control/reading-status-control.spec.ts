import { ComponentFixture, TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { DownOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { ReadingStatusControl } from './reading-status-control';

describe('ReadingStatusControl', () => {
  let fixture: ComponentFixture<ReadingStatusControl>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [
        ReadingStatusControl,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [provideNzIcons([DownOutline])]
    }).compileComponents();
    fixture = TestBed.createComponent(ReadingStatusControl);
    fixture.componentRef.setInput('value', 'reading');
    fixture.detectChanges();
  });

  it('renders a desktop segment and a mobile select for the three statuses', () => {
    const element = fixture.nativeElement as HTMLElement;
    const component = fixture.componentInstance as unknown as {
      options: () => { value: string }[];
    };
    expect(element.querySelector('bc-radio-group')).not.toBeNull();
    expect(element.querySelector('nz-select.status-control__select')).not.toBeNull();
    expect(component.options().map((option) => option.value)).toEqual(['want', 'reading', 'done']);
  });

  it('emits only a changed status', () => {
    const emitted: string[] = [];
    fixture.componentInstance.valueChange.subscribe((value) => emitted.push(value));
    const component = fixture.componentInstance as unknown as { onChange: (value: string) => void };

    component.onChange('reading');
    component.onChange('done');

    expect(emitted).toEqual(['done']);
  });
});
