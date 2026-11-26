import { ChangeDetectionStrategy, Component, effect, inject, input, output, signal, viewChild } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormControl, ReactiveFormsModule } from '@angular/forms';
import { of, timer } from 'rxjs';
import { catchError, debounce, distinctUntilChanged, switchMap, tap } from 'rxjs/operators';

import {
  NzAutocompleteComponent,
  NzAutocompleteOptionComponent,
  NzAutocompleteTriggerDirective
} from 'ng-zorro-antd/auto-complete';
import { NzInputDirective } from 'ng-zorro-antd/input';

import { SearchService } from '@app/api/generated/services/SearchService';

/** Поля каталога, для которых есть серверные подсказки значений. */
export type SuggestField = 'authors' | 'series' | 'genres' | 'keywords' | 'languages';

/**
 * Поле фильтра с серверными автоподсказками (/api/v1/search/filters).
 * Подсказки грузятся с debounce, устаревшие запросы отменяются через switchMap;
 * клавиатурная навигация (стрелки/Enter/Esc) — встроенная в nz-autocomplete.
 * Событие commit — выбор подсказки либо Enter со свободным текстом.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-suggest-input',
  imports: [
    ReactiveFormsModule,
    NzAutocompleteComponent,
    NzAutocompleteOptionComponent,
    NzAutocompleteTriggerDirective,
    NzInputDirective
  ],
  templateUrl: './suggest-input.html',
  styleUrl: './suggest-input.scss'
})
export class SuggestInput {
  readonly field = input.required<SuggestField>();
  readonly value = input('');
  readonly placeholder = input('');
  readonly ariaLabel = input('');
  readonly libraryId = input('');
  readonly limit = input(20);
  readonly debounceMs = input(300);

  readonly commit = output<string>();

  protected readonly control = new FormControl('', { nonNullable: true });
  protected readonly options = signal<string[]>([]);

  private readonly searchService = inject(SearchService);
  private readonly autocomplete = viewChild.required(NzAutocompleteComponent);

  constructor() {
    effect(() => {
      const external = this.value();
      if (this.control.value !== external) {
        this.control.setValue(external, { emitEvent: false });
      }
    });

    this.control.valueChanges
      .pipe(
        debounce(() => timer(this.debounceMs())),
        distinctUntilChanged(),
        // switchMap отписывается от предыдущего запроса: устаревший ответ
        // не может перезаписать подсказки более свежего ввода.
        switchMap((value) => {
          const query = value.trim();
          if (!query) {
            this.options.set([]);
            return of(null);
          }
          return this.searchService
            .getApiV1SearchFilters({
              field: this.field(),
              query,
              libraryId: this.libraryId() || undefined,
              limit: this.limit()
            })
            .pipe(catchError(() => of(null)));
        }),
        takeUntilDestroyed()
      )
      .subscribe((page) => this.options.set(page?.items ?? []));
  }

  protected onSelectionChange(option: NzAutocompleteOptionComponent): void {
    this.commit.emit(String(option.nzValue));
  }

  protected onKeydown(event: KeyboardEvent): void {
    // Enter при открытой панели обрабатывает сам nz-autocomplete (выбор активной
    // опции); при закрытой — фиксируем свободный текст как значение фильтра.
    if (event.key === 'Enter' && !this.autocomplete().isOpen) {
      this.commit.emit(this.control.value.trim());
    }
  }
}
