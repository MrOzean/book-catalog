import { ChangeDetectionStrategy, Component, computed, inject, input, output } from '@angular/core';
import { RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzTooltipDirective } from 'ng-zorro-antd/tooltip';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { NetworkStatus } from '@app/services/network-status.service';

/**
 * Кнопка явного сохранения книги на устройство («Сохранить на этом устройстве» →
 * прогресс внутри кнопки → «Сохранено на этом устройстве» со ссылкой на вкладку
 * загрузок). Состояние берёт из DownloadManager, без сети новая загрузка
 * блокируется. Используется на странице публикации и в строках полок.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-save-offline-button',
  imports: [RouterLink, TranslocoPipe, NzButtonComponent, NzIconDirective, NzTooltipDirective],
  templateUrl: './save-offline-button.html',
  styleUrl: './save-offline-button.scss'
})
export class SaveOfflineButton {
  readonly publication = input.required<catalog_Publication>();
  /** Компактный режим для плотных строк: только иконка, подпись — в tooltip/aria-label. */
  readonly compact = input(false);
  /** Загрузка завершилась (успешно или с ошибкой) — потребитель может перепроверить OPFS. */
  readonly finished = output<void>();

  private readonly downloads = inject(DownloadManager);
  private readonly network = inject(NetworkStatus);

  protected readonly online = this.network.online;

  protected readonly doc = computed(() => {
    const fileId = this.publication().file?.id;
    return fileId ? this.downloads.items().find((item) => item.fileId === fileId) : undefined;
  });

  /** Процент активной загрузки для полосы прогресса внутри кнопки (null — размер неизвестен). */
  protected readonly percent = computed(() => {
    const doc = this.doc();
    if (!doc || doc.state !== 'downloading' || !doc.bytesTotal || doc.bytesTotal <= 0) {
      return null;
    }
    return Math.min(99, Math.round((doc.bytesReceived / doc.bytesTotal) * 100));
  });

  constructor() {
    void this.downloads.ready();
  }

  protected save(): void {
    const book = this.publication();
    const file = book?.file;
    if (!book?.id || !file?.id || !file.format || !this.online()) {
      return;
    }
    void this.downloads
      .download({
        publicationId: book.id,
        fileId: file.id,
        format: file.format,
        title: book.title,
        authors: (book.authors ?? []).map((author) => author.name ?? '').filter(Boolean),
        language: book.language,
        genres: book.genres ?? [],
        annotation: book.annotation,
        seriesName: book.seriesName,
        seriesNumber: book.seriesNumber,
        size: file.size,
      })
      .then(() => this.finished.emit());
  }
}
