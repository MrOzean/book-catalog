import { NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, effect, inject, input, output, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { Subject, of, timer } from 'rxjs';
import { catchError, debounce, switchMap } from 'rxjs/operators';

import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';

import { SearchService } from '@app/api/generated/services/SearchService';
import { NetworkStatus } from '@app/services/network-status.service';
import { Select } from '@app/ui/select/select';

/** Поля каталога, для которых есть серверные подсказки значений. */
export type SuggestField = 'authors' | 'series' | 'genres' | 'keywords' | 'languages';

/**
 * Мультизначное поле фильтра (nz-select в режиме tags) с серверными
 * автоподсказками (/api/v1/search/filters): топ значений грузится сразу
 * (пустой запрос), дальше подсказки обновляются по вводу с debounce,
 * устаревшие запросы отменяются через switchMap; Enter со свободным текстом
 * добавляет значение без подсказки — поведение tags-режима nz-select.
 * Значения нормализуются (трим, без пустых и дубликатов) и эмитятся целым
 * списком через valuesChange. Без field — просто tags-ввод (например, ISBN).
 *
 * Опциональный label включает плавающий лейбл (обёртка bc-select): лейбл
 * заменяет плейсхолдер, в покое сидит на его месте, при фокусе/выбранных
 * тегах уезжает на рамку.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-suggest-input',
  imports: [FormsModule, NgTemplateOutlet, NzSelectComponent, NzOptionComponent, Select],
  templateUrl: './suggest-input.html',
  styleUrl: './suggest-input.scss'
})
export class SuggestInput {
  /** Поле подсказок; пустое — без автоподсказок (свободный ввод тегов). */
  readonly field = input<SuggestField | ''>('');
  readonly values = input<string[]>([]);
  /** Плавающий лейбл; задан — заменяет плейсхолдер (обёртка bc-select). */
  readonly label = input('');
  readonly placeholder = input('');
  readonly ariaLabel = input('');
  readonly libraryId = input('');
  readonly limit = input(20);
  readonly debounceMs = input(300);
  readonly maxTagCount = input(2);
  readonly disabled = input(false);
  /** Локальный источник подсказок (без HTTP): null — обычные серверные подсказки. */
  readonly localOptions = input<string[] | null>(null);

  readonly valuesChange = output<string[]>();

  protected readonly options = signal<string[]>([]);

  /** Индикатор загрузки подсказок: true, пока в полёте запрос к /search/filters. */
  protected readonly loading = signal(false);

  private readonly searchService = inject(SearchService);
  private readonly network = inject(NetworkStatus);
  private readonly search$ = new Subject<string>();
  private lastQuery = '';

  constructor() {
    // Первичная загрузка топ-значений и перезагрузка при смене поля,
    // библиотеки или возврате сети: открыв дропдаун, пользователь должен
    // видеть хотя бы топ, а не пустую панель. Офлайн запросы не шлём.
    effect(() => {
      this.field();
      this.libraryId();
      this.disabled();
      this.localOptions();
      this.network.online();
      this.search$.next(this.lastQuery);
    });

    this.search$
      .pipe(
        // Debounce — только для набора текста; initial-загрузка топ-значений
        // (пустой запрос) стартует сразу.
        debounce((value) => timer(value.trim() && !this.localOptions() ? this.debounceMs() : 0)),
        // switchMap отписывается от предыдущего запроса: устаревший ответ
        // не может перезаписать подсказки более свежего ввода. Индикатор
        // при отмене не гасим — его погасит ответ актуального запроса.
        switchMap((value) => {
          if (this.disabled()) {
            this.options.set([]);
            return of(null);
          }
          const local = this.localOptions();
          if (local) {
            const needle = value.trim().toLowerCase().replaceAll('ё', 'е');
            this.options.set(
              local
                .filter((option) => !needle || option.toLowerCase().replaceAll('ё', 'е').includes(needle))
                .slice(0, this.limit())
            );
            return of(null);
          }
          if (!this.field() || !this.network.online()) {
            this.options.set([]);
            return of(null);
          }
          this.loading.set(true);
          // Пустой запрос — топ значений фасетки (initial-наполнение дропдауна).
          const query = value.trim();
          return this.searchService
            .getApiV1SearchFilters({
              field: this.field() as SuggestField,
              query: query || undefined,
              libraryId: this.libraryId() || undefined,
              limit: this.limit()
            })
            .pipe(catchError(() => of(null)));
        }),
        takeUntilDestroyed()
      )
      .subscribe((page) => {
        this.loading.set(false);
        this.options.set(page?.items ?? []);
      });
  }

  protected onSearch(value: string): void {
    this.lastQuery = value;
    this.search$.next(value);
  }

  protected onModelChange(raw: string[]): void {
    const normalized: string[] = [];
    for (const item of raw) {
      const value = item.trim();
      if (value !== '' && !normalized.includes(value)) {
        normalized.push(value);
      }
    }
    this.valuesChange.emit(normalized);
  }
}
