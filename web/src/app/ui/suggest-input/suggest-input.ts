import { NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, effect, inject, input, output, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { Subject, of, timer } from 'rxjs';
import { catchError, debounce, switchMap } from 'rxjs/operators';

import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';

import { ComicsService } from '@app/api/generated/services/ComicsService';
import { SearchService } from '@app/api/generated/services/SearchService';
import { LIBRARY_KIND_BOOKS } from '@app/services/library-kind';
import { NetworkStatus } from '@app/services/network-status.service';
import { Select } from '@app/ui/select/select';

/** Поля каталога книг, для которых есть серверные подсказки значений. */
export type BookSuggestField = 'authors' | 'series' | 'genres' | 'keywords' | 'languages';

/** Поля фасетов серий/выпусков комиксов (/api/v1/comics/filters). */
export type ComicSuggestField =
  | 'comicMediums'
  | 'comicPublishers'
  | 'comicImprints'
  | 'comicAgeRatings'
  | 'comicFormats'
  | 'comicStoryArcs'
  | 'comicCharacters'
  | 'comicTeams'
  | 'comicLocations'
  | 'comicWriters'
  | 'comicArtists'
  | 'comicInkers'
  | 'comicColorists'
  | 'comicLetterers'
  | 'comicEditors'
  | 'comicTranslators'
  | 'comicIssueKinds'
  | 'comicReadingDirections';

export type SuggestField = BookSuggestField | ComicSuggestField;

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
  /** Источник подсказок: книжный /search/filters или комиксный /comics/filters. */
  readonly source = input<'books' | 'comics'>('books');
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
  private readonly comicsService = inject(ComicsService);
  private readonly network = inject(NetworkStatus);
  private readonly search$ = new Subject<string>();
  private lastQuery = '';

  constructor() {
    // Первичная загрузка топ-значений и перезагрузка при смене поля,
    // библиотеки или возврате сети: открыв дропдаун, пользователь должен
    // видеть хотя бы топ, а не пустую панель. Офлайн запросы не шлём.
    effect(() => {
      this.field();
      this.source();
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
          const field = this.field() as SuggestField;
          const request =
            this.source() === 'comics'
              ? this.comicsService.getApiV1ComicsFilters({
                  field: field as ComicSuggestField,
                  query: query || undefined,
                  libraryId: this.libraryId() || undefined,
                  limit: this.limit()
                })
              : this.searchService.getApiV1SearchFilters({
                  field: field as BookSuggestField,
                  query: query || undefined,
                  libraryId: this.libraryId() || undefined,
                  kind: LIBRARY_KIND_BOOKS,
                  limit: this.limit()
                });
          return request.pipe(catchError(() => of(null)));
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
