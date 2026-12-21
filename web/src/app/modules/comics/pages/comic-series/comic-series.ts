import { Location } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  ElementRef,
  inject,
  signal,
  viewChild
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink, UrlTree } from '@angular/router';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzProgressComponent } from 'ng-zorro-antd/progress';
import { NzResultComponent } from 'ng-zorro-antd/result';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import { ComicsService } from '@app/api/generated/services/ComicsService';
import type { catalog_ComicSeriesDetail } from '@app/api/generated/models/catalog_ComicSeriesDetail';
import type { catalog_ComicSeriesIssue } from '@app/api/generated/models/catalog_ComicSeriesIssue';
import { formatBytes } from '@app/services/format';
import { NavigationHistoryService } from '@app/services/navigation/navigation-history.service';
import { internalReturnTo } from '@app/services/navigation/return-url';
import { Cover } from '@app/ui/cover/cover';
import { Select } from '@app/ui/select/select';
import { readerLink } from '@app/modules/reader/readable-formats';
import { comicIssueLabel } from '../../comic-issue-label';

/** Размер порции выпусков при первичном рендере и догрузке при прокрутке. */
const ISSUES_BATCH_SIZE = 24;
/** Запас сентинела догрузки от нижнего края вьюпорта. */
const ISSUES_SENTINEL_MARGIN_PX = 400;

/** Карточка комиксной серии: порядок чтения, прогресс, недостающие выпуски и запуск читалки. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-comic-series',
  imports: [
    FormsModule,
    RouterLink,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzEmptyComponent,
    NzIconDirective,
    NzOptionComponent,
    NzSelectComponent,
    NzProgressComponent,
    NzResultComponent,
    NzSpinComponent,
    NzTagComponent,
    Cover,
    Select
  ],
  templateUrl: './comic-series.html',
  styleUrl: './comic-series.scss'
})
export class ComicSeriesPage {
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly location = inject(Location);
  private readonly navigationHistory = inject(NavigationHistoryService);
  private readonly comicsService = inject(ComicsService);
  private readonly transloco = inject(TranslocoService);

  protected readonly detail = signal<catalog_ComicSeriesDetail | null>(null);
  protected readonly loading = signal(true);
  protected readonly notFound = signal(false);
  protected readonly selectedVolume = signal<string>('');
  protected readonly visibleIssuesCount = signal(ISSUES_BATCH_SIZE);
  protected readonly returnTo = signal<string | null>(null);

  private readonly issuesSentinel = viewChild<ElementRef<HTMLElement>>('issuesSentinel');

  protected readonly backLink = computed<UrlTree>(() => {
    const target = this.returnTo() ?? '/comics';
    return this.router.parseUrl(target);
  });

  protected readonly filteredIssues = computed<catalog_ComicSeriesIssue[]>(() => {
    const all = this.detail()?.issues ?? [];
    const volume = this.selectedVolume();
    if (!volume) {
      return all;
    }
    return all.filter((issue) => (issue.publication?.comic?.volume ?? '') === volume);
  });

  /** Рендерим выпуски порциями, чтобы большая серия не блокировала main thread на 3 с. */
  protected readonly issues = computed<catalog_ComicSeriesIssue[]>(() =>
    this.filteredIssues().slice(0, this.visibleIssuesCount())
  );

  protected readonly hasMoreIssues = computed(
    () => this.visibleIssuesCount() < this.filteredIssues().length
  );

  protected readonly remainingIssuesCount = computed(() =>
    Math.max(0, this.filteredIssues().length - this.visibleIssuesCount())
  );

  /** Прогресс в выпусках по всей серии (без учёта фильтра по тому и недоступных файлов). */
  protected readonly issuesProgress = computed(() => {
    const available = (this.detail()?.issues ?? []).filter(
      (issue) => issue.publication?.file?.availability !== 'missing'
    );
    return {
      read: available.filter((issue) => issue.progress?.isRead).length,
      total: available.length
    };
  });

  /** Файл для продолжения серии: nextUnreadFileId, иначе первый доступный выпуск. */
  protected readonly continueTarget = computed<{ fileId: string; publicationId: string; format: string } | null>(() => {
    const data = this.detail();
    if (!data) {
      return null;
    }
    const available = (data.issues ?? []).filter(
      (issue): issue is catalog_ComicSeriesIssue & { publication: { id: string; file: { id: string; format: string } } } =>
        !!issue.publication?.id && !!issue.publication.file?.id && !!issue.publication.file.format &&
        issue.publication.file.availability !== 'missing'
    );
    const next = available.find((issue) => issue.publication.file.id === data.nextUnreadFileId) ?? available[0];
    if (!next) {
      return null;
    }
    return {
      fileId: next.publication.file.id,
      publicationId: next.publication.id,
      format: next.publication.file.format
    };
  });

  protected readonly continueLink = computed(() => {
    const target = this.continueTarget();
    return target ? readerLink(target.fileId, target.format, target.publicationId, this.router.url) : null;
  });

  protected readonly hasUnread = computed(() => {
    const next = this.detail()?.nextUnreadFileId;
    return !!next && this.continueTarget()?.fileId === next;
  });

  protected readonly hasProgress = computed(() => {
    const data = this.detail();
    if (!data) {
      return false;
    }
    return (
      (data.readPages ?? 0) > 0 ||
      (data.issues ?? []).some(
        (issue) => (issue.progress?.fraction ?? 0) > 0 || issue.progress?.isRead === true
      )
    );
  });

  protected readonly primaryActionKey = computed(() => {
    if (!this.hasProgress()) {
      return 'comics.startReading';
    }
    return this.hasUnread() ? 'comics.continueReading' : 'comics.readFromStart';
  });

  protected readonly progressPercent = computed(() => {
    const data = this.detail();
    const total = data?.totalPages ?? 0;
    return total > 0 ? Math.round(((data?.readPages ?? 0) / total) * 100) : 0;
  });

  constructor() {
    this.route.queryParamMap.subscribe((params) => {
      const value = internalReturnTo(params.get('returnTo'));
      this.returnTo.set(value && !value.startsWith('/comics/series/') ? value : null);
    });

    this.route.paramMap.subscribe((params) => {
      const seriesId = params.get('seriesId') ?? '';
      this.selectedVolume.set('');
      this.visibleIssuesCount.set(ISSUES_BATCH_SIZE);
      this.load(seriesId);
    });

    // IntersectionObserver срабатывает только на смене пересечения: если после
    // догрузки сентинел остался в пределах запаса, проверяем позицию кадром.
    effect((onCleanup) => {
      const el = this.issuesSentinel()?.nativeElement;
      if (!this.hasMoreIssues() || !el || typeof IntersectionObserver !== 'function') {
        return;
      }
      const observer = new IntersectionObserver(
        (entries) => {
          if (entries.some((entry) => entry.isIntersecting)) {
            this.showMoreIssues();
          }
        },
        { rootMargin: `${ISSUES_SENTINEL_MARGIN_PX}px` }
      );
      observer.observe(el);
      onCleanup(() => observer.disconnect());
    });

    effect((onCleanup) => {
      if (!this.hasMoreIssues() || typeof IntersectionObserver !== 'function') {
        return;
      }
      const frame = requestAnimationFrame(() => {
        const el = this.issuesSentinel()?.nativeElement;
        if (el && el.getBoundingClientRect().top <= window.innerHeight + ISSUES_SENTINEL_MARGIN_PX) {
          this.showMoreIssues();
        }
      });
      onCleanup(() => cancelAnimationFrame(frame));
    });
  }

  protected onVolumeChange(volume: string | null): void {
    this.selectedVolume.set(volume ?? '');
    this.visibleIssuesCount.set(ISSUES_BATCH_SIZE);
  }

  protected showMoreIssues(): void {
    this.visibleIssuesCount.update((count) => count + ISSUES_BATCH_SIZE);
  }

  protected onBackClick(event: MouseEvent): void {
    if (
      event.defaultPrevented ||
      event.button !== 0 ||
      event.metaKey ||
      event.ctrlKey ||
      event.shiftKey ||
      event.altKey
    ) {
      return;
    }
    event.preventDefault();
    const target = this.router.serializeUrl(this.backLink());
    if (this.navigationHistory.matchesPrevious(target)) {
      this.location.back();
    } else {
      void this.router.navigateByUrl(target);
    }
  }

  protected issueLabel = (issue: catalog_ComicSeriesIssue): string =>
    comicIssueLabel(issue, (key, params) => this.transloco.translate(key, params));

  protected issueLink(issue: catalog_ComicSeriesIssue) {
    const file = issue.publication?.file;
    return file?.availability === 'missing'
      ? null
      : readerLink(file?.id, file?.format, issue.publication?.id, this.router.url);
  }

  protected readonly formatBytes = formatBytes;

  private load(seriesId: string): void {
    if (!seriesId) {
      this.notFound.set(true);
      this.loading.set(false);
      return;
    }
    this.loading.set(true);
    this.notFound.set(false);
    this.detail.set(null);
    this.comicsService.getApiV1ComicsSeriesDetail({ seriesId }).subscribe({
      next: (detail) => {
        this.detail.set(detail);
        this.loading.set(false);
      },
      error: (err: { status?: number }) => {
        this.notFound.set(err?.status === 404);
        this.loading.set(false);
      }
    });
  }
}
