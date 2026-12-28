import { Location } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  ElementRef,
  inject,
  signal,
  untracked,
  viewChild
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import { firstValueFrom } from 'rxjs';
import { ActivatedRoute, Router, RouterLink, UrlTree } from '@angular/router';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzProgressComponent } from 'ng-zorro-antd/progress';
import { NzResultComponent } from 'ng-zorro-antd/result';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import { ComicsService } from '@app/api/generated/services/ComicsService';
import { ReadingService } from '@app/api/generated/services/ReadingService';
import type { reading_Status } from '@app/api/generated/models/reading_Status';
import type { catalog_ComicSeriesDetail } from '@app/api/generated/models/catalog_ComicSeriesDetail';
import type { catalog_ComicSeriesIssue } from '@app/api/generated/models/catalog_ComicSeriesIssue';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { COMIC_SOURCE_FORMATS } from '@app/services/books/book-source-resolver';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { downloadToPublication } from '@app/services/books/download-publication';
import { formatBytes } from '@app/services/format';
import { NetworkStatus } from '@app/services/network-status.service';
import { NavigationHistoryService } from '@app/services/navigation/navigation-history.service';
import { internalReturnTo } from '@app/services/navigation/return-url';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { SeriesStatusStore, type SeriesStatusValue } from '@app/services/reading/series-status.service';
import { AddToShelf } from '@app/ui/add-to-shelf/add-to-shelf';
import { Cover } from '@app/ui/cover/cover';
import { PublicationCard } from '@app/ui/publication-card/publication-card';
import { RadioGroup } from '@app/ui/radio-group/radio-group';
import { Select } from '@app/ui/select/select';
import { Confirm } from '@app/ui/confirm/confirm';
import { readerLink } from '@app/modules/reader/readable-formats';
import { comicIssueLabel } from '../../comic-issue-label';
import { ComicSeriesIssueRow } from '../../components/comic-series-issue-row/comic-series-issue-row';

/** Размер порции выпусков при первичном рендере и догрузке при прокрутке. */
const ISSUES_BATCH_SIZE = 24;
/** Запас сентинела догрузки от нижнего края вьюпорта. */
const ISSUES_SENTINEL_MARGIN_PX = 400;

/** Размер серии, после которого «скачать все недостающие» спрашивает подтверждение. */
const MISSING_CONFIRM_BYTES = 2 * 1024 * 1024 * 1024;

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
    AddToShelf,
    Confirm,
    Cover,
    PublicationCard,
    RadioGroup,
    ComicSeriesIssueRow,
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
  private readonly readingApi = inject(ReadingService);
  private readonly reading = inject(ReadingStateService);
  private readonly seriesStatusStore = inject(SeriesStatusStore);
  private readonly downloads = inject(DownloadManager);
  private readonly network = inject(NetworkStatus);
  private readonly messages = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);
  protected readonly online = this.network.online;
  protected readonly readingEnabled = this.reading.enabled;
  protected readonly currentSeriesStatus = computed<reading_Status>(() => {
    const id = this.detail()?.series?.id;
    return id ? this.seriesStatusStore.bySeriesId().get(id)?.status ?? 'none' : 'none';
  });
  protected readonly markingAllRead = signal(false);

  protected readonly detail = signal<catalog_ComicSeriesDetail | null>(null);
  protected readonly loading = signal(true);
  protected readonly notFound = signal(false);
  /** Офлайн и страница серии не загружена: вместо ложного 404 показываем офлайн-экран. */
  protected readonly offlineUnavailable = signal(false);
  protected readonly offlineSeriesName = signal('');
  protected readonly selectedVolume = signal<string>('');
  protected readonly visibleIssuesCount = signal(ISSUES_BATCH_SIZE);
  protected readonly returnTo = signal<string | null>(null);
  /** Диапазон «скачать с … по …»: значения селектов — fileId выпусков,
   * диапазон позиционный (по порядку чтения), метки — названия глав. */
  protected readonly rangeFrom = signal<string | null>(null);
  protected readonly rangeTo = signal<string | null>(null);
  /** Режим множественного выбора выпусков (тап-тап = диапазон «с/по»). */
  protected readonly selecting = signal(false);
  /** Выбранные выпуски (fileId). */
  protected readonly selected = signal<ReadonlySet<string>>(new Set());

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

  /** Скачанные на устройство выпуски той же серии (по закэшированному имени серии). */
  protected readonly offlineIssues = computed<catalog_Publication[]>(() => {
    if (!this.offlineUnavailable()) {
      return [];
    }
    const seriesName = this.offlineSeriesName().trim().toLowerCase();
    if (!seriesName) {
      return [];
    }
    return this.downloads
      .items()
      .filter((doc) => doc.state === 'ready')
      .filter((doc) => doc.kind === 'comics' || COMIC_SOURCE_FORMATS.includes(doc.format.toLowerCase()))
      .filter((doc) => (doc.seriesName ?? '').trim().toLowerCase() === seriesName)
      .map(downloadToPublication);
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

  /** Порог подтверждения для «скачать все недостающие» (доступен шаблону). */
  protected readonly missingConfirmBytes = MISSING_CONFIRM_BYTES;

  private currentSeriesId = '';
  private wasOnline = this.online();

  constructor() {
    void this.downloads.ready();
    effect(() => {
      const online = this.online();
      if (online && !this.wasOnline && this.offlineUnavailable()) {
        this.wasOnline = online;
        untracked(() => this.retry());
      } else {
        this.wasOnline = online;
      }
    });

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

  protected readonly formatBytes = formatBytes;

  /** Доступные для скачивания выпуски в порядке чтения. */
  private readonly downloadableIssues = computed<catalog_ComicSeriesIssue[]>(() => {
    const result: catalog_ComicSeriesIssue[] = [];
    for (const issue of this.detail()?.issues ?? []) {
      const file = issue.publication?.file;
      if (!issue.publication?.id || !file?.id || !file.format || file.availability === 'missing') {
        continue;
      }
      result.push(issue);
    }
    return result;
  });

  /** Опции селектов диапазона: значение — fileId, метка — название главы. */
  protected readonly rangeOptions = computed<Array<{ value: string; label: string }>>(() => {
    const options: Array<{ value: string; label: string }> = [];
    for (const issue of this.downloadableIssues()) {
      const fileId = issue.publication?.file?.id;
      if (fileId) {
        options.push({ value: fileId, label: this.issueLabel(issue) });
      }
    }
    return options;
  });

  private readyFileIds(): Set<string> {
    return new Set(
      this.downloads.items().filter((item) => item.state === 'ready').map((item) => item.fileId),
    );
  }

  /** Элементы списка «скачать»: недокачанные выпуски + суммарный размер. */
  private queueTargets(issues: ReadonlyArray<catalog_ComicSeriesIssue>): {
    count: number;
    pending: number;
    bytes: number;
    issues: catalog_ComicSeriesIssue[];
  } {
    const readyIds = this.readyFileIds();
    const targets = issues.filter(
      (issue) =>
        !!issue.publication?.id &&
        !!issue.publication.file?.id &&
        !!issue.publication.file.format &&
        issue.publication.file.availability !== 'missing' &&
        !readyIds.has(issue.publication.file.id),
    );
    return {
      count: targets.length,
      pending: targets.length,
      bytes: targets.reduce((sum, issue) => sum + (issue.publication?.file?.size ?? 0), 0),
      issues: targets,
    };
  }

  /** Ставит выпуски в explicit-очередь и сообщает итог (в т.ч. пропущенные). */
  private queueDownload(issues: ReadonlyArray<catalog_ComicSeriesIssue>, total: number): number {
    let queued = 0;
    let bytes = 0;
    for (const issue of issues) {
      const publication = issue.publication;
      const file = publication?.file;
      if (!publication?.id || !file?.id || !file.format) {
        continue;
      }
      void this.downloads.download({
        publicationId: publication.id,
        fileId: file.id,
        format: file.format,
        title: publication.title,
        seriesName: publication.seriesName ?? this.detail()?.series?.name,
        seriesNumber: publication.seriesNumber,
        size: file.size,
      });
      queued += 1;
      bytes += file.size ?? 0;
    }
    const sizeText = bytes > 0 ? formatBytes(bytes) : '';
    this.transloco
      .selectTranslate('comics.rangeQueued', { count: queued, size: sizeText, skipped: Math.max(0, total - queued) })
      .subscribe((text) => this.messages.success(text));
    return queued;
  }

  /** Выпуски диапазона: позиционный диапазон в порядке чтения, границы
   * нормализуются (from позже to → меняются местами). */
  protected readonly rangeTargets = computed(() => {
    const from = this.rangeFrom();
    const to = this.rangeTo();
    if (!from || !to) {
      return null;
    }
    const order = this.downloadableIssues();
    const ids = order.map((issue) => issue.publication?.file?.id ?? '');
    const fromIndex = ids.indexOf(from);
    const toIndex = ids.indexOf(to);
    if (fromIndex < 0 || toIndex < 0) {
      return null;
    }
    const [low, high] = fromIndex < toIndex ? [fromIndex, toIndex] : [toIndex, fromIndex];
    return this.queueTargets(order.slice(low, high + 1));
  });

  protected onRangeFromChange(value: string | null): void {
    this.rangeFrom.set(value);
    this.syncSelectionWithRange();
  }

  protected onRangeToChange(value: string | null): void {
    this.rangeTo.set(value);
    this.syncSelectionWithRange();
  }

  /** В режиме выбора чекбоксы повторяют диапазон селектов. */
  private syncSelectionWithRange(): void {
    if (!this.selecting()) {
      return;
    }
    const targets = this.rangeTargets();
    if (!targets) {
      return;
    }
    this.selected.set(
      new Set(
        targets.issues
          .map((issue) => issue.publication?.file?.id)
          .filter((id): id is string => !!id),
      ),
    );
    this.anchorFileId = null;
  }

  protected downloadRange(): void {
    const targets = this.rangeTargets();
    if (targets) {
      this.queueDownload(targets.issues, targets.count);
    }
  }

  /** Все недокачанные выпуски серии (кнопка «скачать все недостающие»). */
  protected readonly missingTargets = computed(() =>
    this.queueTargets(this.detail()?.issues ?? []),
  );

  protected downloadAllMissing(): void {
    const targets = this.missingTargets();
    if (targets) {
      this.queueDownload(targets.issues, targets.count);
    }
  }

  // ── Режим множественного выбора ──────────────────────────────────────

  private anchorFileId: string | null = null;

  protected toggleSelecting(): void {
    this.selecting.update((value) => !value);
    this.clearSelection();
    // Включили режим при уже выбранном диапазоне — чекбоксы повторяют его.
    this.syncSelectionWithRange();
  }

  protected clearSelection(): void {
    this.selected.set(new Set());
    this.anchorFileId = null;
  }

  protected isSelected(fileId: string | undefined): boolean {
    return !!fileId && this.selected().has(fileId);
  }

  /** Выбрать всё в текущем виде (с учётом фильтра по тому). */
  protected selectAll(): void {
    const ids = new Set<string>();
    for (const issue of this.filteredIssues()) {
      const fileId = issue.publication?.file?.id;
      if (fileId && issue.publication?.file?.availability !== 'missing') {
        ids.add(fileId);
      }
    }
    this.selected.set(ids);
    this.anchorFileId = null;
  }

  /**
   * Тап по выпуску в режиме выбора: пусто → одиночный (якорь); выбран один →
   * диапазон «с/по» от якоря до тапнутого (как в Gmail); иначе → заменить
   * выбор на одиночный.
   */
  protected toggleIssueSelect(issue: catalog_ComicSeriesIssue): void {
    const fileId = issue.publication?.file?.id;
    if (!fileId || issue.publication?.file?.availability === 'missing') {
      return;
    }
    const current = new Set(this.selected());
    if (current.has(fileId)) {
      current.delete(fileId);
      this.anchorFileId = current.size === 1 ? [...current][0] : null;
    } else if (current.size === 1 && this.anchorFileId && this.anchorFileId !== fileId) {
      const order = this.filteredIssues()
        .map((item) => item.publication?.file?.id)
        .filter((id): id is string => !!id);
      const from = order.indexOf(this.anchorFileId);
      const to = order.indexOf(fileId);
      if (from >= 0 && to >= 0) {
        const [low, high] = from < to ? [from, to] : [to, from];
        for (let i = low; i <= high; i += 1) {
          current.add(order[i]);
        }
      } else {
        current.add(fileId);
      }
      this.anchorFileId = null;
    } else {
      current.clear();
      current.add(fileId);
      this.anchorFileId = fileId;
    }
    this.selected.set(current);
  }

  /** Сводка выбора: сколько, какой объём, сколько ещё не на устройстве. */
  protected readonly selectionSummary = computed(() => {
    const ids = this.selected();
    if (ids.size === 0) {
      return null;
    }
    const readyIds = this.readyFileIds();
    let bytes = 0;
    let pending = 0;
    for (const issue of this.detail()?.issues ?? []) {
      const file = issue.publication?.file;
      if (!file?.id || !ids.has(file.id)) {
        continue;
      }
      bytes += file.size ?? 0;
      if (!readyIds.has(file.id)) {
        pending += 1;
      }
    }
    return { count: ids.size, pending, bytes };
  });

  protected downloadSelected(): void {
    const ids = this.selected();
    if (ids.size === 0) {
      return;
    }
    const chosen = (this.detail()?.issues ?? []).filter((issue) => {
      const fileId = issue.publication?.file?.id;
      return !!fileId && ids.has(fileId);
    });
    this.queueDownload(chosen, ids.size);
    this.toggleSelecting();
  }

  protected retry(): void {
    this.load(this.currentSeriesId);
  }

  protected async setSeriesStatus(raw: string | reading_Status): Promise<void> {
    const allowed: readonly string[] = ['want', 'reading', 'done', 'none'];
    if (!allowed.includes(raw)) return;
    const id = this.detail()?.series?.id;
    if (!id || !this.readingEnabled()) return;
    await this.seriesStatusStore.setStatus(id, raw as SeriesStatusValue | 'none', this.detail()?.series?.name);
  }

  /** Массово отмечает выпуски серии прочитанными; явный статус серии не трогает. */
  protected async markAllIssuesRead(): Promise<void> {
    const seriesId = this.detail()?.series?.id;
    if (!seriesId || !this.online() || this.markingAllRead() || !this.readingEnabled()) return;
    this.markingAllRead.set(true);
    let succeeded = false;
    try {
      const response = await firstValueFrom(
        this.readingApi.postApiV1ReadingSeriesIssuesStatus({
          request: { seriesId, status: 'done' },
        }),
      );
      this.messages.success(
        this.transloco.translate('comics.markSeriesReadDone', { count: response.updated ?? 0 }),
      );
      succeeded = true;
    } catch {
      this.messages.error(this.transloco.translate('comics.markSeriesReadFailed'));
    } finally {
      this.markingAllRead.set(false);
    }
    if (succeeded) {
      this.retry();
    }
  }

  private seriesNameCacheKey(seriesId: string): string {
    return `bc:comic-series-name:${seriesId}`;
  }

  private cacheSeriesName(seriesId: string, name: string): void {
    try {
      if (typeof sessionStorage !== 'undefined' && name) {
        sessionStorage.setItem(this.seriesNameCacheKey(seriesId), name);
      }
    } catch {
      // sessionStorage недоступен (приватный режим) — работаем без кэша имени.
    }
  }

  private cachedSeriesName(seriesId: string): string {
    try {
      return typeof sessionStorage !== 'undefined'
        ? (sessionStorage.getItem(this.seriesNameCacheKey(seriesId)) ?? '')
        : '';
    } catch {
      return '';
    }
  }

  private load(seriesId: string): void {
    this.currentSeriesId = seriesId;
    this.offlineUnavailable.set(false);
    if (!seriesId) {
      this.notFound.set(true);
      this.loading.set(false);
      return;
    }
    if (!this.online()) {
      this.notFound.set(false);
      this.detail.set(null);
      this.offlineSeriesName.set(this.cachedSeriesName(seriesId));
      this.offlineUnavailable.set(true);
      this.loading.set(false);
      return;
    }
    this.loading.set(true);
    this.notFound.set(false);
    this.detail.set(null);
    this.comicsService.getApiV1ComicsSeriesDetail({ seriesId }).subscribe({
      next: (detail) => {
        const name = detail.series?.name ?? '';
        this.cacheSeriesName(seriesId, name);
        this.offlineSeriesName.set(name);
        this.detail.set(detail);
        this.loading.set(false);
      },
      error: (err: { status?: number }) => {
        if (!this.online() || (err?.status === 0 && !this.online())) {
          this.notFound.set(false);
          this.offlineSeriesName.set(this.cachedSeriesName(seriesId));
          this.offlineUnavailable.set(true);
        } else {
          this.notFound.set(err?.status === 404);
        }
        this.loading.set(false);
      }
    });
  }
}
