import { ChangeDetectionStrategy, Component, computed, inject, signal } from '@angular/core';
import { Router, RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzPopconfirmDirective } from 'ng-zorro-antd/popconfirm';
import { NzProgressComponent } from 'ng-zorro-antd/progress';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import { DownloadDoc, DownloadManager, StorageInfo } from '@app/services/books/download-manager.service';
import { formatBytes } from '@app/services/format';
import { NetworkStatus } from '@app/services/network-status.service';
import { readerLink } from '@app/modules/reader/readable-formats';
import { Cover } from '@app/ui/cover/cover';
import { SearchInput } from '@app/ui/search-input/search-input';

function normalize(value: string): string {
  return value.toLowerCase().replaceAll('ё', 'е');
}

/** Вкладка «На устройстве» в /reading: офлайн-каталог скачанных книг (M3). */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-downloads-panel',
  imports: [
    RouterLink,
    TranslocoPipe,
    NzButtonComponent,
    NzEmptyComponent,
    NzIconDirective,
    NzPopconfirmDirective,
    NzProgressComponent,
    NzTagComponent,
    Cover,
    SearchInput
  ],
  templateUrl: './downloads-panel.html',
  styleUrl: './downloads-panel.scss'
})
export class DownloadsPanel {
  private readonly router = inject(Router);
  private readonly downloads = inject(DownloadManager);
  private readonly network = inject(NetworkStatus);

  protected readonly query = signal('');
  protected readonly online = this.network.online;
  protected readonly storage = signal<StorageInfo | null>(null);

  protected readonly items = this.downloads.items;
  protected readonly filtered = computed<DownloadDoc[]>(() => {
    const needle = normalize(this.query().trim());
    const list = this.items();
    if (!needle) {
      return list;
    }
    return list.filter((item) =>
      normalize([item.title, item.authors.join(' '), item.genres.join(' '), item.annotation].join(' ')).includes(needle)
    );
  });

  protected readonly formatBytes = formatBytes;

  constructor() {
    void this.downloads.ready().then(() => this.refreshStorage());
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

  protected resume(item: DownloadDoc): void {
    void this.downloads
      .download({
        id: item.publicationId,
        title: item.title,
        authors: item.authors.map((name) => ({ name })),
        language: item.language,
        genres: item.genres,
        annotation: item.annotation,
        file: {
          id: item.fileId,
          format: item.format,
          size: item.bytesTotal,
          availability: 'available'
        }
      })
      .then(() => this.refreshStorage());
  }

  protected async remove(item: DownloadDoc): Promise<void> {
    await this.downloads.remove(item.id);
    await this.refreshStorage();
  }

  protected async persist(): Promise<void> {
    await this.downloads.requestPersist();
    await this.refreshStorage();
  }

  private async refreshStorage(): Promise<void> {
    this.storage.set(await this.downloads.storageInfo());
  }
}
