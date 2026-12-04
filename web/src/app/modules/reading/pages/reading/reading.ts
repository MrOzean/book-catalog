import { DatePipe } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  effect,
  inject,
  signal,
  viewChild
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, ParamMap, Router, RouterLink } from '@angular/router';
import { Subscription } from 'rxjs';
import { map } from 'rxjs/operators';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzPaginationComponent } from 'ng-zorro-antd/pagination';
import { NzProgressComponent } from 'ng-zorro-antd/progress';
import { NzRadioComponent, NzRadioGroupComponent } from 'ng-zorro-antd/radio';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTabsComponent, NzTabComponent } from 'ng-zorro-antd/tabs';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import type { httpserver_ReadingHistoryItem } from '@app/api/generated/models/httpserver_ReadingHistoryItem';
import type { httpserver_ReadingStatusShelfItem } from '@app/api/generated/models/httpserver_ReadingStatusShelfItem';
import type { reading_Status } from '@app/api/generated/models/reading_Status';
import { ReadingStateService, ShelfStatus } from '@app/services/reading/reading.service';
import { readerLink } from '@app/modules/reader/readable-formats';
import { Cover } from '@app/ui/cover/cover';
import { ReadingPrefs } from '../../reading-prefs';

/** Вкладки «Моего чтения»: три полки по статусам и история сессий. */
export type ReadingTab = ShelfStatus | 'history';

export const READING_TABS: readonly ReadingTab[] = ['reading', 'want', 'done', 'history'];

const PAGE_SIZE = 20;
/** Запас сентинела ленты до нижней кромки: догрузка начинается заранее. */
const SENTINEL_ROOT_MARGIN_PX = 400;

/** Состояние страницы из query-параметров (?tab=&page=) — постоянные ссылки. */
export function parseReadingQuery(params: ParamMap): { tab: ReadingTab; page: number } {
  const tab = params.get('tab') as ReadingTab | null;
  const page = Number(params.get('page'));
  return {
    tab: tab && READING_TABS.includes(tab) ? tab : 'reading',
    page: Number.isInteger(page) && page > 0 ? page : 1
  };
}

/** Нормализованная строка списка: полка (статус) или сессия истории. */
export interface ReadingRow {
  key: string;
  publication: catalog_Publication;
  /** Текущий статус публикации ('none' для истории — он там неизвестен). */
  status: reading_Status;
  /** Дата установки статуса (полки). */
  statusUpdatedAt?: string;
  /** Дата последней активности сессии (история). */
  sessionAt?: string;
  /** Прогресс на конец сессии, 0..1 (история). */
  sessionFraction?: number;
  /** Последняя позиция чтения публикации, 0..1 (полки; undefined — не читалась). */
  fraction?: number;
  /** Файл/формат последней позиции — «Продолжить чтение» открывает именно его. */
  progressFileId?: string;
  progressFormat?: string;
}

function shelfRow(item: httpserver_ReadingStatusShelfItem): ReadingRow | null {
  if (!item.publication) {
    return null;
  }
  return {
    key: `s:${item.status?.publicationId ?? item.publication.id}`,
    publication: item.publication,
    status: item.status?.status ?? 'none',
    statusUpdatedAt: item.status?.updatedAt,
    fraction: item.progress?.fraction,
    progressFileId: item.progress?.fileId,
    progressFormat: item.progress?.format
  };
}

function historyRow(item: httpserver_ReadingHistoryItem): ReadingRow | null {
  if (!item.publication) {
    return null;
  }
  return {
    key: `h:${item.event?.id ?? item.publication.id}`,
    publication: item.publication,
    status: 'none',
    sessionAt: item.event?.updatedAt,
    sessionFraction: item.event?.endFraction
  };
}

/**
 * «Моё чтение» (/reading): полки «Читаю/Хочу прочитать/Прочитано» и история
 * чтения. Вкладка — в query-параметре (?tab=), страница пейджера — там же
 * (?page=); режим ленты (ReadingPrefs) листает курсорами и номер страницы
 * из URL игнорирует. Элементы без карточки публикации (книга исчезла из
 * каталога до reconciler'а) пропускаются. Доступен и в open mode (данные
 * под синтетическим Nil UUID).
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reading',
  imports: [
    DatePipe,
    RouterLink,
    FormsModule,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzEmptyComponent,
    NzIconDirective,
    NzPaginationComponent,
    NzProgressComponent,
    NzRadioComponent,
    NzRadioGroupComponent,
    NzSpinComponent,
    NzTabsComponent,
    NzTabComponent,
    Cover
  ],
  templateUrl: './reading.html',
  styleUrl: './reading.scss'
})
export class ReadingPage {
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly reading = inject(ReadingStateService);
  private readonly prefs = inject(ReadingPrefs);

  protected readonly tabs = READING_TABS;
  protected readonly pageSize = PAGE_SIZE;

  protected readonly tab = signal<ReadingTab>('reading');
  protected readonly page = signal(1);
  protected readonly total = signal(0);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);

  /** Режим листания: пейджер или бесконечная лента (предпочтение в localStorage). */
  protected readonly infinite = this.prefs.infiniteScroll;

  private readonly pageRows = signal<ReadingRow[]>([]);
  private readonly accumulated = signal<ReadingRow[]>([]);
  protected readonly loadingMore = signal(false);
  protected readonly moreError = signal(false);
  private readonly hasMoreSignal = signal(false);
  protected readonly hasMore = this.hasMoreSignal.asReadonly();
  private nextCursor = '';

  /** Показанные строки: в режиме ленты — накопленные порции, иначе страница. */
  protected readonly rows = computed<ReadingRow[]>(() =>
    this.infinite() ? this.accumulated() : this.pageRows()
  );

  private activeRequest?: Subscription;
  /** Сентинел бесконечной ленты: пересечение с вьюпортом догружает порцию. */
  private readonly sentinel = viewChild<ElementRef<HTMLElement>>('sentinel');

  constructor() {
    this.route.queryParamMap
      .pipe(
        map((params) => parseReadingQuery(params)),
        takeUntilDestroyed()
      )
      .subscribe(({ tab, page }) => {
        this.tab.set(tab);
        this.page.set(page);
        this.load();
      });

    // Бесконечная лента: пока режим включён, сентинел подгружает следующую
    // порцию при приближении к нижней кромке списка.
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
            this.loadMore();
          }
        },
        { rootMargin: `${SENTINEL_ROOT_MARGIN_PX}px` }
      );
      observer.observe(el);
      onCleanup(() => observer.disconnect());
    });

    // Страховка IntersectionObserver (как в каталоге): он стреляет только
    // на СМЕНЕ пересечения, поэтому после каждой догрузки позицию сентинела
    // проверяем вручную — иначе на высоком экране лента «застрянет».
    effect((onCleanup) => {
      if (!this.infinite() || this.loading() || this.loadingMore() || this.moreError() || !this.hasMore()) {
        return;
      }
      const el = this.sentinel()?.nativeElement;
      if (!el || typeof IntersectionObserver === 'undefined') {
        return;
      }
      const frame = requestAnimationFrame(() => {
        if (el.getBoundingClientRect().top <= window.innerHeight + SENTINEL_ROOT_MARGIN_PX) {
          this.loadMore();
        }
      });
      onCleanup(() => cancelAnimationFrame(frame));
    });
  }

  protected selectTab(index: number): void {
    const tab = this.tabs[index] ?? 'reading';
    if (tab !== this.tab()) {
      void this.router.navigate(['/reading'], { queryParams: { tab, page: null } });
    }
  }

  protected selectPage(page: number): void {
    void this.router.navigate(['/reading'], {
      queryParams: { tab: this.tab(), page: page > 1 ? page : null }
    });
  }

  /** Переключение пейджер/лента: предпочтение сохраняется, список перезагружается. */
  protected onModeToggle(): void {
    this.prefs.setInfiniteScroll(!this.infinite());
    this.load();
  }

  /** Первая порция текущей вкладки (пейджер — страница из URL, лента — с начала). */
  protected load(): void {
    this.activeRequest?.unsubscribe();
    this.loading.set(true);
    this.loadingMore.set(false);
    this.moreError.set(false);
    this.error.set(false);
    this.nextCursor = '';
    this.accumulated.set([]);
    this.request(this.infinite() ? 1 : this.page(), '');
  }

  /** Догрузка следующей порции ленты по keyset-курсору (и повтор после сбоя). */
  protected loadMore(): void {
    if (!this.infinite() || this.loading() || this.loadingMore() || !this.hasMore()) {
      return;
    }
    this.moreError.set(false);
    this.loadingMore.set(true);
    this.request(0, this.nextCursor);
  }

  /** Запрос порции: page>0 — page-режим (с total), cursor — keyset-догрузка. */
  private request(page: number, cursor: string): void {
    const tab = this.tab();
    const onError = () => {
      if (cursor) {
        // Догрузка ленты: показанные строки остаются, под ними — повтор.
        this.loadingMore.set(false);
        this.moreError.set(true);
        return;
      }
      this.error.set(true);
      this.loading.set(false);
    };
    const onNext = (response: {
      items?: (httpserver_ReadingStatusShelfItem | httpserver_ReadingHistoryItem)[];
      total?: number;
      hasMore?: boolean;
      nextCursor?: string;
    }) => {
      const rows = (response.items ?? [])
        .map((item) => ('event' in item ? historyRow(item) : shelfRow(item)))
        .filter((row): row is ReadingRow => row !== null);
      if (cursor) {
        this.accumulated.update((items) => [...items, ...rows]);
        this.loadingMore.set(false);
      } else {
        this.pageRows.set(rows);
        this.accumulated.set(rows);
        this.total.set(response.total ?? 0);
        this.loading.set(false);
      }
      this.nextCursor = response.nextCursor ?? '';
      this.hasMoreSignal.set(response.hasMore ?? false);
    };

    this.activeRequest =
      tab === 'history'
        ? this.reading.history(page || 1, PAGE_SIZE, cursor || undefined).subscribe({ next: onNext, error: onError })
        : this.reading.shelf(tab, page || 1, PAGE_SIZE, cursor || undefined).subscribe({ next: onNext, error: onError });
  }

  /** Ссылка на читалку для строки; null — формат не читается в браузере. */
  protected readLink(row: ReadingRow): { commands: string[]; queryParams: Record<string, string> } | null {
    // При наличии позиции открываем файл, который реально читали.
    return readerLink(
      row.progressFileId ?? row.publication.file?.id,
      row.progressFormat ?? row.publication.file?.format,
      row.publication.id
    );
  }

  /** Подпись главной кнопки строки: на полке «Читаю» — «Продолжить чтение». */
  protected readonly readLabelKey = computed(() =>
    this.tab() === 'reading' ? 'reading.continueTitle' : 'publication.read'
  );

  protected authorsLine(row: ReadingRow): string {
    return (row.publication.authors ?? [])
      .map((author) => author.name)
      .filter(Boolean)
      .join(', ');
  }

  /** Прогресс строки в процентах: сессия истории или последняя позиция полки. */
  protected rowPercent(row: ReadingRow): number {
    return Math.round((row.sessionFraction ?? row.fraction ?? 0) * 100);
  }

  /**
   * Смена статуса с полки: книга уходит с текущей вкладки (оптимистично —
   * после подтверждения сервера), при сбое радиогруппа откатывается
   * пересозданием списка.
   */
  protected setStatus(row: ReadingRow, status: reading_Status): void {
    const publicationId = row.publication.id;
    if (!publicationId || status === row.status) {
      return;
    }
    void this.reading.putStatus(publicationId, status).then((saved) => {
      if (saved === null) {
        // Откат визуального состояния радиогруппы — пересозданием списка.
        this.pageRows.set([...this.pageRows()]);
        this.accumulated.set([...this.accumulated()]);
        return;
      }
      this.pageRows.update((rows) => rows.filter((candidate) => candidate.key !== row.key));
      this.accumulated.update((rows) => rows.filter((candidate) => candidate.key !== row.key));
      this.total.update((total) => Math.max(0, total - 1));
    });
  }
}
