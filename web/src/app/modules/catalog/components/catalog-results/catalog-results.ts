import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  effect,
  input,
  output,
  viewChild,
} from '@angular/core';
import { RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzSpinComponent } from 'ng-zorro-antd/spin';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { AddToShelf } from '@app/ui/add-to-shelf/add-to-shelf';
import { PublicationCard } from '@app/ui/publication-card/publication-card';
import { CatalogQuery } from '../../catalog-query';

/** Запас защитника ленты: догружаем, когда до низа списка осталось меньше. */
const SENTINEL_ROOT_MARGIN_PX = 600;

export type CatalogError = 'search' | 'load' | '';

/** Выдача каталога, пагинация и сентинел бесконечной ленты. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-catalog-results',
  imports: [
    RouterLink,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzEmptyComponent,
    NzSpinComponent,
    PublicationCard,
    AddToShelf,
  ],
  templateUrl: './catalog-results.html',
  styleUrl: './catalog-results.scss',
})
export class CatalogResults {
  readonly query = input.required<CatalogQuery>();
  readonly items = input<catalog_Publication[]>([]);
  readonly error = input<CatalogError>('');
  readonly loading = input(true);
  readonly offline = input(false);
  readonly offlineReady = input(false);
  readonly hasDownloaded = input(false);
  readonly activeFilterCount = input(0);
  readonly infinite = input(false);
  readonly listView = input(false);
  readonly hasMore = input(false);
  readonly loadingMore = input(false);
  readonly moreError = input(false);

  readonly pageChange = output<number>();
  readonly loadMore = output<void>();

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
