import { ChangeDetectionStrategy, Component, computed, effect, inject, signal } from '@angular/core';
import { NgTemplateOutlet } from '@angular/common';
import { Router, RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzProgressComponent } from 'ng-zorro-antd/progress';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import {
  DownloadDoc,
  DownloadManager,
  StorageInfo,
} from '@app/services/books/download-manager.service';
import { formatBytes } from '@app/services/format';
import { NetworkStatus } from '@app/services/network-status.service';
import { readerLink } from '@app/modules/reader/readable-formats';
import { Confirm } from '@app/ui/confirm/confirm';
import { Cover } from '@app/ui/cover/cover';
import { SearchInput } from '@app/ui/search-input/search-input';

function normalize(value: string): string {
  return value.toLowerCase().replaceAll('ё', 'е');
}

/** Числовой префикс номера выпуска для сортировки внутри серии. */
function issueNumberOf(item: DownloadDoc): number {
  const match = /(\d+(\.\d+)?)/.exec(item.seriesNumber ?? '');
  return match ? Number(match[1]) : Number.MAX_SAFE_INTEGER;
}

/** Связка «серия комиксов»: выпуски с seriesName сгруппированы, одиночные —
 * группа из одного элемента. */
interface ComicGroup {
  key: string;
  title: string;
  seriesId?: string;
  items: DownloadDoc[];
  bytes: number;
  autoCount: number;
}

/** Сводка занятого места: что именно держит хранилище браузера. */
export interface StorageBreakdown {
  info: StorageInfo;
  booksExplicit: number;
  booksAuto: number;
  comicsExplicit: number;
  comicsAuto: number;
  /** Файлы OPFS без манифеста (онлайн-кэш читалки). */
  orphans: number;
  /** Остаток usage: IndexedDB, SW-кэш обложек и shell. */
  other: number;
  usage: number;
}

/**
 * Вкладка «На устройстве» в /reading: офлайн-каталог скачанных файлов.
 * Сводка занятого места (книги/комиксы × явные/авто, кэш читалки, прочее),
 * активные загрузки сверху, комиксы сгруппированы по сериям, при поиске —
 * плоский список.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-downloads-panel',
  imports: [
    RouterLink,
    NgTemplateOutlet,
    TranslocoPipe,
    NzButtonComponent,
    NzEmptyComponent,
    NzIconDirective,
    NzProgressComponent,
    NzTagComponent,
    Confirm,
    Cover,
    SearchInput,
  ],
  templateUrl: './downloads-panel.html',
  styleUrl: './downloads-panel.scss',
})
export class DownloadsPanel {
  private readonly router = inject(Router);
  private readonly downloads = inject(DownloadManager);
  private readonly network = inject(NetworkStatus);

  protected readonly query = signal('');
  protected readonly online = this.network.online;
  protected readonly breakdown = signal<StorageBreakdown | null>(null);
  /** Свёрнутые группы серий (key → скрыта). */
  protected readonly collapsed = signal<ReadonlySet<string>>(new Set());

  protected readonly items = this.downloads.items;
  protected readonly filtered = computed<DownloadDoc[]>(() => {
    const needle = normalize(this.query().trim());
    const list = this.items();
    if (!needle) {
      return list;
    }
    return list.filter((item) =>
      normalize(
        [item.title, item.seriesName ?? '', item.authors.join(' '), item.genres.join(' '), item.annotation].join(' '),
      ).includes(needle),
    );
  });

  /** В работе и в очередях — секция «Загружается» поверх списка. */
  protected readonly active = computed<DownloadDoc[]>(() =>
    this.items().filter((item) => item.state !== 'ready'),
  );

  protected readonly comicGroups = computed<ComicGroup[]>(() => {
    if (this.query().trim()) {
      return [];
    }
    const groups = new Map<string, ComicGroup>();
    const singles: ComicGroup[] = [];
    for (const item of this.items()) {
      if (item.state !== 'ready' || item.kind !== 'comics') {
        continue;
      }
      if (!item.seriesName) {
        singles.push({
          key: item.id,
          title: item.title,
          items: [item],
          bytes: item.bytesTotal,
          autoCount: item.origin === 'auto' ? 1 : 0,
        });
        continue;
      }
      const key = item.seriesName;
      let group = groups.get(key);
      if (!group) {
        group = { key, title: item.seriesName ?? item.title, items: [], bytes: 0, autoCount: 0 };
        groups.set(key, group);
      }
      group.items.push(item);
      group.bytes += item.bytesTotal;
      if (item.origin === 'auto') {
        group.autoCount += 1;
      }
    }
    const sorted = [...groups.values()].sort((a, b) => a.title.localeCompare(b.title));
    for (const group of sorted) {
      group.items.sort((a, b) => issueNumberOf(a) - issueNumberOf(b));
    }
    return [...sorted, ...singles.sort((a, b) => a.title.localeCompare(b.title))];
  });

  protected readonly bookItems = computed<DownloadDoc[]>(() => {
    if (this.query().trim()) {
      return [];
    }
    return this.items().filter((item) => item.state === 'ready' && item.kind === 'books');
  });

  protected readonly hasContent = computed(
    () => this.filtered().length > 0,
  );

  /** Сегменты полосы сводки (только непустые, для легенды и ширин). */
  protected readonly segments = computed<
    Array<{ key: string; bytes: number }>
  >(() => {
    const b = this.breakdown();
    if (!b || b.usage <= 0) {
      return [];
    }
    return (
      [
        { key: 'booksExplicit', bytes: b.booksExplicit },
        { key: 'booksAuto', bytes: b.booksAuto },
        { key: 'comicsExplicit', bytes: b.comicsExplicit },
        { key: 'comicsAuto', bytes: b.comicsAuto },
        { key: 'orphans', bytes: b.orphans },
        { key: 'other', bytes: b.other },
      ] as Array<{ key: string; bytes: number }>
    ).filter((segment) => segment.bytes > 0);
  });

  protected segmentWidth(bytes: number): number {
    const usage = this.breakdown()?.usage ?? 0;
    return usage > 0 ? Math.max(0, Math.min(100, (bytes / usage) * 100)) : 0;
  }

  protected readonly hasAuto = computed(
    () => this.items().some((item) => item.origin === 'auto' && item.state === 'ready'),
  );

  protected readonly formatBytes = formatBytes;

  private lastBreakdownRefresh = 0;

  constructor() {
    void this.downloads.ready().then(() => this.refreshStorage(true));
    // Пересчёт сводки при изменении списка, не чаще раза в секунду:
    // прогресс загрузки флушится каждые 300 мс.
    effect(() => {
      this.items();
      void this.refreshStorage();
    });
  }

  protected readLinkOf(item: DownloadDoc): { commands: string[]; queryParams: Record<string, string> } | null {
    return readerLink(item.fileId, item.format, item.publicationId, this.router.url);
  }

  protected percentOf(item: DownloadDoc): number {
    if (item.state === 'ready') {
      return 100;
    }
    if (!item.bytesTotal || item.bytesTotal <= 0) {
      return 0;
    }
    return Math.min(100, Math.round((item.bytesReceived / item.bytesTotal) * 100));
  }

  protected toggleGroup(key: string): void {
    const next = new Set(this.collapsed());
    if (next.has(key)) {
      next.delete(key);
    } else {
      next.add(key);
    }
    this.collapsed.set(next);
  }

  protected isCollapsed(key: string): boolean {
    return this.collapsed().has(key);
  }

  protected resume(item: DownloadDoc): void {
    void this.downloads
      .download(
        {
          publicationId: item.publicationId,
          fileId: item.fileId,
          format: item.format,
          title: item.title,
          authors: item.authors,
          language: item.language,
          genres: item.genres,
          annotation: item.annotation,
          seriesName: item.seriesName,
          seriesNumber: item.seriesNumber,
          size: item.bytesTotal,
        },
        item.origin,
      )
      .then(() => this.refreshStorage(true));
  }

  protected async remove(item: DownloadDoc): Promise<void> {
    await this.downloads.remove(item.id);
    await this.refreshStorage(true);
  }

  protected async removeGroup(group: ComicGroup): Promise<void> {
    for (const item of group.items) {
      await this.downloads.remove(item.id);
    }
    await this.refreshStorage(true);
  }

  protected async clearAutoCache(): Promise<void> {
    await this.downloads.removeAllAuto();
    await this.refreshStorage(true);
  }

  protected async clearOrphans(): Promise<void> {
    await this.downloads.removeOrphans();
    await this.refreshStorage(true);
  }

  protected async persist(): Promise<void> {
    await this.downloads.requestPersist();
    await this.refreshStorage(true);
  }

  private async refreshStorage(force = false): Promise<void> {
    const now = Date.now();
    if (!force && now - this.lastBreakdownRefresh < 1000) {
      return;
    }
    this.lastBreakdownRefresh = now;
    const [info, orphans] = await Promise.all([this.downloads.storageInfo(), this.downloads.orphanFiles()]);
    const ready = this.downloads.items().filter((item) => item.state === 'ready');
    let booksExplicit = 0;
    let booksAuto = 0;
    let comicsExplicit = 0;
    let comicsAuto = 0;
    for (const item of ready) {
      if (item.kind === 'comics') {
        if (item.origin === 'auto') {
          comicsAuto += item.bytesTotal;
        } else {
          comicsExplicit += item.bytesTotal;
        }
      } else if (item.origin === 'auto') {
        booksAuto += item.bytesTotal;
      } else {
        booksExplicit += item.bytesTotal;
      }
    }
    const orphanBytes = orphans.reduce((sum, orphan) => sum + orphan.size, 0);
    const known = booksExplicit + booksAuto + comicsExplicit + comicsAuto + orphanBytes;
    const usage = info.usage > 0 ? info.usage : known;
    this.breakdown.set({
      info,
      booksExplicit,
      booksAuto,
      comicsExplicit,
      comicsAuto,
      orphans: orphanBytes,
      other: Math.max(0, usage - known),
      usage,
    });
  }
}
