import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  effect,
  input,
  output,
  viewChild,
} from '@angular/core';
import { RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzDropdownModule } from 'ng-zorro-antd/dropdown';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzPaginationComponent } from 'ng-zorro-antd/pagination';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import type { catalog_ComicSeries } from '@app/api/generated/models/catalog_ComicSeries';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { AddToShelf } from '@app/ui/add-to-shelf/add-to-shelf';
import { Cover } from '@app/ui/cover/cover';
import { PublicationCard } from '@app/ui/publication-card/publication-card';
import type { ComicsCardLayout } from '../../comics-prefs';
import { COMICS_PAGE_SIZE, type ComicsView } from '../../comics-query';

/** Запас защитника ленты: догружаем, когда до низа списка осталось меньше. */
const SENTINEL_ROOT_MARGIN_PX = 600;

/** Выдача каталога комиксов (серии или выпуски), пагинация и сентинел ленты. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-comic-results',
  imports: [
    RouterLink,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzDropdownModule,
    NzEmptyComponent,
    NzIconDirective,
    NzPaginationComponent,
    NzSpinComponent,
    NzTagComponent,
    AddToShelf,
    Cover,
    PublicationCard,
  ],
  templateUrl: './comic-results.html',
  styleUrl: './comic-results.scss',
})
export class ComicResults {
  readonly view = input<ComicsView>('series');
  readonly cardLayout = input<ComicsCardLayout>('grid');
  readonly seriesItems = input<catalog_ComicSeries[]>([]);
  readonly issueItems = input<catalog_Publication[]>([]);
  readonly total = input(0);
  readonly page = input(1);
  readonly pageSize = input(COMICS_PAGE_SIZE);
  readonly loading = input(true);
  readonly error = input(false);
  readonly infinite = input(false);
  readonly hasMore = input(false);
  readonly loadingMore = input(false);
  readonly moreError = input(false);
  readonly returnUrl = input('');
  /** Корень иерархии (библиотеки/издатели): серии и пейджер не выводятся. */
  readonly hierarchyOnly = input(false);
  /** Над списком есть карточки папок — пустой список серий не рисует nz-empty. */
  readonly hasHierarchyCards = input(false);
  /** Снимок явных статусов серий для кнопки статуса на карточках серий. */
  readonly seriesStatusMap = input<ReadonlyMap<string, 'want' | 'reading' | 'done' | 'none'>>(new Map());
  readonly seriesStatusEnabled = input(true);
  readonly seriesStatusChange = output<{
    seriesId: string;
    status: 'want' | 'reading' | 'done' | 'none';
    seriesName?: string;
  }>();

  protected readonly seriesStatusOptions = [
    { value: 'want', labelKey: 'reading.status.want' },
    { value: 'reading', labelKey: 'reading.status.reading' },
    { value: 'done', labelKey: 'reading.status.done' },
  ] as const;

  protected seriesStatusOf(seriesId: string | undefined): 'want' | 'reading' | 'done' | 'none' {
    return (seriesId && this.seriesStatusMap().get(seriesId)) || 'none';
  }

  protected seriesStatusIcon(seriesId: string | undefined): string {
    switch (this.seriesStatusOf(seriesId)) {
      case 'want':
        return 'flag';
      case 'reading':
        return 'read';
      case 'done':
        return 'check';
      default:
        return 'flag';
    }
  }

  protected emitSeriesStatus(series: catalog_ComicSeries, status: 'want' | 'reading' | 'done' | 'none'): void {
    if (!series.id) return;
    if (status === 'none' && this.seriesStatusOf(series.id) === 'none') return;
    this.seriesStatusChange.emit({
      seriesId: series.id,
      status,
      ...(series.name ? { seriesName: series.name } : {}),
    });
  }

  /** Пустое состояние — по фактическому числу карточек: на SQLite-browse API не возвращает total. */
  protected readonly hasItems = computed(() =>
    this.view() === 'issues' ? this.issueItems().length > 0 : this.seriesItems().length > 0
  );

  readonly pageChange = output<number>();
  readonly loadMore = output<void>();
  readonly retry = output<void>();

  /** Сентинел бесконечной ленты: пересечение с вьюпортом догружает порцию. */
  private readonly sentinel = viewChild<ElementRef<HTMLElement>>('sentinel');

  constructor() {
    effect((onCleanup) => {
      if (!this.infinite()) {
        return;
      }
      const el = this.sentinel()?.nativeElement;
      if (!el || typeof IntersectionObserver === 'undefined') {
        return;
      }
      const observer = new IntersectionObserver(
        (entries) => {
          if (entries.some((entry) => entry.isIntersecting)) {
            this.loadMore.emit();
          }
        },
        { rootMargin: `${SENTINEL_ROOT_MARGIN_PX}px` },
      );
      observer.observe(el);
      onCleanup(() => observer.disconnect());
    });

    // IntersectionObserver стреляет только на СМЕНЕ пересечения. Если после
    // отрисовки порции сентинел остался видимым, повторного события не будет —
    // проверяем его положение вручную на следующем кадре.
    effect((onCleanup) => {
      if (
        !this.infinite() ||
        this.loading() ||
        this.loadingMore() ||
        this.moreError() ||
        !this.hasMore()
      ) {
        return;
      }
      const el = this.sentinel()?.nativeElement;
      if (!el || typeof IntersectionObserver === 'undefined') {
        return;
      }
      const frame = requestAnimationFrame(() => {
        if (el.getBoundingClientRect().top <= window.innerHeight + SENTINEL_ROOT_MARGIN_PX) {
          this.loadMore.emit();
        }
      });
      onCleanup(() => cancelAnimationFrame(frame));
    });
  }
}
