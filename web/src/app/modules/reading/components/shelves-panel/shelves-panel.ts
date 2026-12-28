import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  untracked,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import { CdkDragDrop, DragDropModule } from '@angular/cdk/drag-drop';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputModule } from 'ng-zorro-antd/input';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTagComponent } from 'ng-zorro-antd/tag';
import { NzTooltipDirective } from 'ng-zorro-antd/tooltip';

import type { catalog_ComicSeries } from '@app/api/generated/models/catalog_ComicSeries';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { AuthStore } from '@app/services/auth/auth-store';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { NetworkStatus } from '@app/services/network-status.service';
import { ReadingStateService } from '@app/services/reading/reading.service';
import {
  ShelfDoc,
  ShelfItemDoc,
  ShelvesStore,
} from '@app/services/reading/shelves.service';
import { internalReturnTo } from '@app/services/navigation/return-url';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { Confirm } from '@app/ui/confirm/confirm';
import { Cover } from '@app/ui/cover/cover';
import { SaveOfflineButton } from '@app/ui/save-offline-button/save-offline-button';
import { readerLink } from '@app/modules/reader/readable-formats';
import { ReadingSplit } from '../reading-split/reading-split';

interface ShelfRow {
  item: ShelfItemDoc;
  publication: catalog_Publication | null;
  series: catalog_ComicSeries | null;
}

/** Вкладка «Мои полки»: ручные полки, добавление/удаление книг, порядок. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-shelves-panel',
  imports: [
    FormsModule,
    RouterLink,
    DragDropModule,
    TranslocoPipe,
    NzButtonComponent,
    NzCheckboxComponent,
    NzEmptyComponent,
    NzIconDirective,
    NzInputModule,
    NzSpinComponent,
    NzTagComponent,
    NzTooltipDirective,
    Confirm,
    Cover,
    SaveOfflineButton,
    ReadingSplit,
  ],
  templateUrl: './shelves-panel.html',
  styleUrl: './shelves-panel.scss',
})
export class ShelvesPanel {
  private readonly store = inject(ShelvesStore);
  private readonly reading = inject(ReadingStateService);
  private readonly auth = inject(AuthStore);
  private readonly sync = inject(SyncGateway);
  private readonly router = inject(Router);
  private readonly downloads = inject(DownloadManager);
  private readonly network = inject(NetworkStatus);
  private readonly transloco = inject(TranslocoService);
  protected readonly online = this.network.online;
  protected readonly localFileIds = signal<Set<string>>(new Set());

  /** Выбранная полка из URL; пустое/несуществующее значение заменяется первой полкой. */
  readonly shelfId = input<string>('');
  readonly selectionChange = output<{ id: string; replace: boolean }>();
  readonly contentReady = output<void>();

  protected readonly enabled = this.reading.enabled;
  protected readonly shelves = signal<ShelfDoc[]>([]);
  private readonly ready = signal(false);
  protected readonly selectedId = computed(() => {
    const shelves = this.shelves();
    const wanted = this.shelfId();
    if (shelves.some((shelf) => shelf.id === wanted)) {
      return wanted;
    }
    return shelves[0]?.id ?? '';
  });
  protected readonly rows = signal<ShelfRow[]>([]);
  protected readonly loading = signal(true);
  protected newName = '';
  protected editName = '';
  protected readonly editingId = signal('');
  protected readonly selectedItemIds = signal<Set<string>>(new Set());
  protected readonly selectedItemCount = computed(() => this.selectedItemIds().size);
  protected readonly allItemsSelected = computed(() => {
    const rows = this.rows();
    return rows.length > 0 && rows.every((row) => this.selectedItemIds().has(row.item.id));
  });
  protected readonly selectedShelf = computed(
    () => this.shelves().find((shelf) => shelf.id === this.selectedId()) ?? null,
  );

  private appliedSelection: string | null = null;
  private availabilitySeq = 0;
  private wasOnline = this.online();

  constructor() {
    void this.downloads.ready();
    void this.reload();
    // Локальное наличие файлов строк пересчитывается при смене состава/манифестов/сети.
    effect(() => {
      const list = this.rows();
      this.downloads.items();
      this.online();
      untracked(() => this.refreshLocalAvailability(list));
    });
    // Возврат сети перечитывает полки и карточки с сервера (один раз на переход).
    effect(() => {
      const online = this.online();
      if (online && !this.wasOnline) {
        this.wasOnline = online;
        untracked(() => void this.reload());
      } else {
        this.wasOnline = online;
      }
    });
    // Внешняя смена URL (назад/вперёд, ссылка): подгружаем состав выбранной полки.
    effect(() => {
      if (!this.ready()) {
        return;
      }
      const id = this.selectedId();
      if (id === this.appliedSelection) {
        return;
      }
      this.appliedSelection = id;
      this.editingId.set('');
      this.selectedItemIds.set(new Set());
      void this.loadItems(id);
    });
    // Канонизируем выбор в URL: несуществующая/удалённая полка → первая или пусто.
    effect(() => {
      if (!this.ready()) {
        return;
      }
      const canonical = this.selectedId();
      if (canonical !== this.shelfId()) {
        this.selectionChange.emit({ id: canonical, replace: true });
      }
    });
    const unsubscribeSync = this.sync.onDidApply((event) => {
      if (event.entityType === 'shelf' || event.entityType === 'shelfItem') {
        void this.reload();
      }
    });
    inject(DestroyRef).onDestroy(unsubscribeSync);
  }

  private async reload(): Promise<void> {
    if (!this.enabled()) {
      this.loading.set(false);
      return;
    }
    const shelves = await this.store.listShelves();
    this.shelves.set(shelves);
    this.ready.set(true);
    const selected = this.selectedId();
    this.appliedSelection = selected;
    await this.loadItems(selected);
    this.loading.set(false);
  }

  protected selectShelf(id: string): void {
    this.editingId.set('');
    this.selectedItemIds.set(new Set());
    this.selectionChange.emit({ id, replace: false });
  }

  private async loadItems(shelfId = this.selectedId()): Promise<void> {
    if (!shelfId) {
      this.rows.set([]);
      this.selectedItemIds.set(new Set());
      this.contentReady.emit();
      return;
    }
    const items = await this.store.listItems(shelfId);
    const pubIds = items
      .map((item) => item.publicationId)
      .filter((id): id is string => typeof id === 'string' && id.length > 0);
    const seriesIds = items
      .map((item) => item.seriesId)
      .filter((id): id is string => typeof id === 'string' && id.length > 0);
    const [publications, seriesMap] = await Promise.all([
      this.store.hydratePublications(pubIds),
      seriesIds.length ? this.store.hydrateSeries(seriesIds) : Promise.resolve(new Map<string, catalog_ComicSeries>()),
    ]);
    if (this.selectedId() !== shelfId) {
      return;
    }
    this.rows.set(
      items.map((item) => {
        const seriesId = item.seriesId ?? '';
        const series =
          item.seriesId
            ? seriesMap.get(seriesId) ??
              ({
                id: seriesId,
                ...(item.seriesName ? { name: item.seriesName } : {}),
                ...(item.seriesCoverFileId ? { coverFileId: item.seriesCoverFileId } : {}),
              } as catalog_ComicSeries)
            : null;
        return {
          item,
          publication: item.publicationId ? publications.get(item.publicationId) ?? null : null,
          series,
        };
      }),
    );
    const existing = new Set(items.map((item) => item.id));
    this.selectedItemIds.update((set) => {
      const kept = new Set([...set].filter((id) => existing.has(id)));
      return kept.size === set.size ? set : kept;
    });
    this.contentReady.emit();
  }

  protected async createShelf(): Promise<void> {
    const name = this.newName.trim();
    if (!name) return;
    const created = await this.store.createShelf(name);
    this.newName = '';
    if (created) {
      await this.reload();
      this.selectionChange.emit({ id: created.id, replace: false });
    }
  }

  protected startRename(shelf: ShelfDoc): void {
    this.editingId.set(shelf.id);
    this.editName = shelf.name;
  }

  protected async saveRename(): Promise<void> {
    const id = this.editingId();
    const name = this.editName.trim();
    if (id && name) {
      await this.store.updateShelf(id, { name });
    }
    this.editingId.set('');
    await this.reload();
  }

  protected async deleteShelf(shelf: ShelfDoc): Promise<void> {
    await this.store.deleteShelf(shelf.id);
    await this.reload();
  }

  protected isItemSelected(id: string): boolean {
    return this.selectedItemIds().has(id);
  }

  protected toggleItemSelected(id: string, checked: boolean): void {
    this.selectedItemIds.update((set) => {
      const next = new Set(set);
      if (checked) {
        next.add(id);
      } else {
        next.delete(id);
      }
      return next;
    });
  }

  protected toggleAllItems(checked: boolean): void {
    this.selectedItemIds.set(checked ? new Set(this.rows().map((row) => row.item.id)) : new Set());
  }

  protected async removeItem(row: ShelfRow): Promise<void> {
    await this.store.removeFromShelf(row.item.id);
    this.selectedItemIds.update((set) => {
      if (!set.has(row.item.id)) return set;
      const next = new Set(set);
      next.delete(row.item.id);
      return next;
    });
    await this.loadItems(this.selectedId());
  }

  protected async removeSelectedItems(): Promise<void> {
    const ids = [...this.selectedItemIds()];
    if (!ids.length) {
      return;
    }
    for (const id of ids) {
      await this.store.removeFromShelf(id);
    }
    this.selectedItemIds.set(new Set());
    await this.loadItems(this.selectedId());
  }

  protected async move(index: number, delta: number): Promise<void> {
    const target = index + delta;
    const rows = this.rows();
    if (target < 0 || target >= rows.length) return;
    const ids = rows.map((row) => row.item.id);
    [ids[index], ids[target]] = [ids[target], ids[index]];
    await this.store.reorderShelf(this.selectedId(), ids);
    await this.loadItems(this.selectedId());
  }

  protected async drop(event: CdkDragDrop<ShelfRow[]>): Promise<void> {
    if (event.previousIndex === event.currentIndex) return;
    const rows = [...this.rows()];
    const [moved] = rows.splice(event.previousIndex, 1);
    rows.splice(event.currentIndex, 0, moved);
    // Оптимистично показываем новый порядок, затем сохраняем позиции в полке.
    this.rows.set(rows);
    await this.store.reorderShelf(this.selectedId(), rows.map((row) => row.item.id));
    await this.loadItems(this.selectedId());
  }

  /** Источник перехода для кнопки «Назад» в карточке публикации. */
  protected returnQueryParams(): Record<string, string> {
    const returnTo = internalReturnTo(this.router.url);
    return returnTo ? { returnTo } : {};
  }

  protected authorsLine(publication: catalog_Publication): string {
    return (publication.authors ?? []).map((author) => author.name).filter(Boolean).join(', ');
  }

  protected seriesMeta(series: catalog_ComicSeries): string {
    return [series.publisher, series.medium === 'manga' ? this.translocoMediumManga() : '']
      .filter(Boolean)
      .join(' · ');
  }

  private translocoMediumManga(): string {
    return this.transloco.translate('comics.medium.manga');
  }

  /** Серия и номер/глава выпуска (для комиксов — основная подпись вместо авторов). */
  protected metaLine(publication: catalog_Publication): string {
    const number = publication.comic?.number || publication.seriesNumber || '';
    const issueLabel = number
      ? `#${number}`
      : publication.comic?.chapter
        ? `Гл. ${publication.comic.chapter}`
        : '';
    if (publication.seriesName && issueLabel) {
      return `${publication.seriesName} · ${issueLabel}`;
    }
    if (publication.seriesName) {
      return publication.seriesName;
    }
    if (issueLabel) {
      return issueLabel;
    }
    return publication.comic?.publisher ?? '';
  }

  protected readLink(publication: catalog_Publication): { commands: string[]; queryParams: Record<string, string> } | null {
    return readerLink(publication.file?.id, publication.file?.format, publication.id, this.router.url);
  }

  protected refreshLocalAvailability(list: ShelfRow[] = this.rows()): void {
    const files = list
      .map((row) => row.publication?.file)
      .filter((file): file is NonNullable<typeof file> & { id: string; format: string } => !!file?.id && !!file.format)
      .map((file) => ({ fileId: file.id, format: file.format }));
    const seq = ++this.availabilitySeq;
    void this.downloads.checkLocal(files).then((available) => {
      if (seq !== this.availabilitySeq) {
        return;
      }
      this.localFileIds.update((prev) => {
        if (prev.size === available.size && [...available].every((id) => prev.has(id))) {
          return prev;
        }
        return available;
      });
    });
  }

  protected userId(): string {
    return this.auth.user()?.id ?? '';
  }
}
