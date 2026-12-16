import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  effect,
  input,
  output,
  viewChild
} from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputDirective } from 'ng-zorro-antd/input';

import { RadioGroup } from '@app/ui/radio-group/radio-group';
import type {
  ReaderSearchErrorCode,
  ReaderSearchMatch,
  ReaderSearchSettings
} from '../../reader-contract';
import { readerLocatorKey } from '../../reader-contract';
import type { ReaderSearchGroup, ReaderSearchStatus } from '../../reader-search-session';

/** Дровер поиска по книге: поле, опции, прогресс, результаты по главам. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reader-search-drawer',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzButtonComponent,
    NzCheckboxComponent,
    NzDrawerModule,
    NzIconDirective,
    NzInputDirective,
    RadioGroup
  ],
  templateUrl: './reader-search-drawer.html',
  styleUrl: './reader-search-drawer.scss'
})
export class ReaderSearchDrawer {
  readonly open = input(false);
  readonly focusTick = input(0);
  readonly query = input('');
  readonly settings = input.required<ReaderSearchSettings>();
  readonly status = input<ReaderSearchStatus>('idle');
  readonly error = input<ReaderSearchErrorCode | null>(null);
  readonly groups = input<ReaderSearchGroup[]>([]);
  readonly total = input(0);
  readonly progress = input<{ scanned: number; total: number }>({ scanned: 0, total: 0 });
  readonly activeKey = input<string | null>(null);

  readonly queryChange = output<string>();
  readonly settingsChange = output<Partial<ReaderSearchSettings>>();
  readonly goTo = output<ReaderSearchMatch>();
  readonly next = output<void>();
  readonly prev = output<void>();
  readonly close = output<void>();

  private readonly inputRef = viewChild<ElementRef<HTMLInputElement>>('searchInput');

  protected readonly progressPercent = computed(() => {
    const { scanned, total } = this.progress();
    return total > 0 ? Math.min(100, Math.round((scanned / total) * 100)) : 0;
  });

  constructor() {
    effect(() => {
      if (!this.open()) {
        return;
      }
      this.focusTick();
      setTimeout(() => this.focusInput(), 0);
    });
  }

  protected onQueryChange(value: string): void {
    this.queryChange.emit(value);
  }

  protected clearQuery(): void {
    this.queryChange.emit('');
    this.focusInput();
  }

  protected onInputKeydown(event: KeyboardEvent): void {
    if (event.key === 'Enter') {
      event.preventDefault();
      event.stopPropagation();
      if (event.shiftKey) {
        this.prev.emit();
      } else {
        this.next.emit();
      }
    } else if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      this.close.emit();
    }
  }

  protected setMode(checked: boolean): void {
    this.settingsChange.emit({ mode: checked ? 'regex' : 'text' });
  }

  protected isActive(match: ReaderSearchMatch): boolean {
    return readerLocatorKey(match.locator) === this.activeKey();
  }

  protected matchKey(match: ReaderSearchMatch): string {
    return readerLocatorKey(match.locator);
  }

  protected percent(match: ReaderSearchMatch): number {
    return Math.round(Math.min(1, Math.max(0, match.fraction)) * 100);
  }

  private focusInput(): void {
    if (!this.open()) {
      return;
    }
    const input = this.inputRef()?.nativeElement;
    if (input) {
      input.focus();
      input.select();
    }
  }
}
