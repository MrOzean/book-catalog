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
  untracked
} from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';

import type { catalog_ComicSeries } from '@app/api/generated/models/catalog_ComicSeries';
import type { catalog_ComicSeriesDetail } from '@app/api/generated/models/catalog_ComicSeriesDetail';
import type { reading_Status } from '@app/api/generated/models/reading_Status';
import { ComicsService } from '@app/api/generated/services/ComicsService';
import { NetworkStatus } from '@app/services/network-status.service';
import {
  SeriesStatusStore,
  type SeriesStatusDoc
} from '@app/services/reading/series-status.service';
import { ShelvesStore } from '@app/services/reading/shelves.service';
import { SeriesReadingRow } from '../series-reading-row/series-reading-row';

/** Память о последних деталях серий между вкладками: свежие (<30 с) показываются мгновенно. */
const DETAIL_TTL_MS = 30_000;
const DETAIL_CACHE_MAX = 200;
const DETAIL_POOL_SIZE = 4;
const detailCache = new Map<string, { data: catalog_ComicSeriesDetail; cachedAt: number }>();

function normalizeText(value: string): string {
  return value.toLowerCase().replaceAll('ё', 'е');
}

export interface SeriesListRow {
  doc: SeriesStatusDoc;
  series: catalog_ComicSeries | null;
  detail: catalog_ComicSeriesDetail | null;
}

/** Список серий со статусом выбранной полки «Моего чтения» в карточках bc-series-reading-row. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-series-reading-list',
  imports: [TranslocoPipe, NzEmptyComponent, SeriesReadingRow],
  templateUrl: './series-reading-list.html',
  styleUrl: './series-reading-list.scss'
})
export class SeriesReadingList {
  private readonly store = inject(SeriesStatusStore);
  private readonly shelvesStore = inject(ShelvesStore);
  private readonly comicsApi = inject(ComicsService);
  private readonly network = inject(NetworkStatus);

  readonly status = input<string>('');
  readonly query = input<string>('');
  readonly contentReady = output<void>();

  protected readonly online = this.network.online;
  private readonly seriesCards = signal<Map<string, catalog_ComicSeries>>(new Map());
  private readonly details = signal<ReadonlyMap<string, catalog_ComicSeriesDetail>>(
    new Map([...detailCache].map(([k, v]) => [k, v.data]))
  );

  private cardsSeq = 0;
  private detailsSeq = 0;
  private readyTimer: ReturnType<typeof setTimeout> | null = null;

  protected readonly emptyKey = computed(() =>
    this.query().trim() ? 'reading.emptySearch' : 'reading.emptyShelf'
  );

  protected readonly rows = computed<SeriesListRow[]>(() => {
    const wanted = this.status();
    if (wanted !== 'want' && wanted !== 'reading' && wanted !== 'done') {
      return [];
    }
    const words = normalizeText(this.query()).split(/\s+/).filter(Boolean);
    const cards = this.seriesCards();
    const details = this.details();
    const out: SeriesListRow[] = [];
    for (const doc of this.store.bySeriesId().values()) {
      if (doc.status !== wanted) {
        continue;
      }
      const card = cards.get(doc.seriesId) ?? null;
      const haystack = normalizeText(`${card?.name ?? doc.seriesName ?? ''} ${card?.publisher ?? ''}`);
      if (words.length && !words.every((w) => haystack.includes(w))) {
        continue;
      }
      out.push({ doc, series: card, detail: details.get(doc.seriesId) ?? null });
    }
    out.sort((a, b) => b.doc.updatedAt.localeCompare(a.doc.updatedAt));
    return out;
  });

  private readonly idsKey = computed(() =>
    this.rows()
      .map((r) => r.doc.seriesId)
      .sort()
      .join(',')
  );

  constructor() {
    this.readyTimer = setTimeout(() => {
      this.readyTimer = null;
      this.contentReady.emit();
    }, 0);
    inject(DestroyRef).onDestroy(() => {
      if (this.readyTimer !== null) {
        clearTimeout(this.readyTimer);
      }
    });

    effect(() => {
      this.idsKey();
      this.online();
      const key = this.idsKey();
      untracked(() => void this.hydrateCards(key ? key.split(',') : []));
    });
    effect(() => {
      this.idsKey();
      this.online();
      const key = this.idsKey();
      untracked(() => void this.loadDetails(key ? key.split(',') : []));
    });
  }

  protected onStatusChange(doc: SeriesStatusDoc, status: reading_Status): void {
    const name = this.seriesCards().get(doc.seriesId)?.name ?? doc.seriesName;
    void this.store.setStatus(doc.seriesId, status, name);
  }

  private async hydrateCards(ids: string[]): Promise<void> {
    const seq = ++this.cardsSeq;
    if (!ids.length || !this.online()) {
      return;
    }
    try {
      const map = await this.shelvesStore.hydrateSeries(ids);
      if (seq !== this.cardsSeq) {
        return;
      }
      this.seriesCards.update((current) => {
        const merged = new Map(current);
        for (const [k, v] of map) {
          merged.set(k, v);
        }
        return merged;
      });
    } catch {
      // Офлайн/сбой — остаются локальные подписи из SeriesStatusDoc.
    }
  }

  private async loadDetails(ids: string[]): Promise<void> {
    const seq = ++this.detailsSeq;
    if (!this.online()) {
      return;
    }
    const now = Date.now();
    const missing = ids.filter((id) => {
      const hit = detailCache.get(id);
      return !hit || now - hit.cachedAt > DETAIL_TTL_MS;
    });
    if (!missing.length) {
      return;
    }
    let cursor = 0;
    const worker = async (): Promise<void> => {
      while (cursor < missing.length) {
        const id = missing[cursor++];
        try {
          const data = await firstValueFrom(this.comicsApi.getApiV1ComicsSeriesDetail({ seriesId: id }));
          detailCache.set(id, { data, cachedAt: Date.now() });
          while (detailCache.size > DETAIL_CACHE_MAX) {
            const oldest = detailCache.keys().next().value;
            if (!oldest) break;
            detailCache.delete(oldest);
          }
        } catch {
          // Пропускаем недоступную серию — карточка остаётся с базовыми полями.
        }
      }
    };
    await Promise.all(Array.from({ length: Math.min(DETAIL_POOL_SIZE, missing.length) }, () => worker()));
    if (seq !== this.detailsSeq) {
      return;
    }
    this.details.set(new Map([...detailCache].map(([k, v]) => [k, v.data])));
  }
}
