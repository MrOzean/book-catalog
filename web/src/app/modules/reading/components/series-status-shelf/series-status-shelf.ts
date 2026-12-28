import { ChangeDetectionStrategy, Component, computed, effect, inject, input, signal, untracked } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import type { catalog_ComicSeries } from '@app/api/generated/models/catalog_ComicSeries';
import { NetworkStatus } from '@app/services/network-status.service';
import { internalReturnTo } from '@app/services/navigation/return-url';
import {
  SeriesStatusStore,
  type SeriesStatusDoc,
  type SeriesStatusValue
} from '@app/services/reading/series-status.service';
import { ShelvesStore } from '@app/services/reading/shelves.service';
import { Cover } from '@app/ui/cover/cover';

interface SeriesShelfRow {
  doc: SeriesStatusDoc;
  series: catalog_ComicSeries;
}

/**
 * Серии со статусом на вкладках «Читаю» / «Хочу прочитать» / «Прочитано» «Моего чтения».
 * Источник — локальный SeriesStatusStore (мгновенно, работает офлайн, обновляется от sync);
 * карточки серий для обложек догружаются батчем /comics/series/batch при наличии сети.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-series-status-shelf',
  imports: [FormsModule, RouterLink, TranslocoPipe, NzSelectComponent, NzOptionComponent, NzTagComponent, Cover],
  templateUrl: './series-status-shelf.html',
  styleUrl: './series-status-shelf.scss'
})
export class SeriesStatusShelf {
  private readonly store = inject(SeriesStatusStore);
  private readonly shelvesStore = inject(ShelvesStore);
  private readonly router = inject(Router);

  /** Вкладка «Моего чтения» (`reading` | `want` | `done` — остальные игнорируются). */
  readonly status = input<string>('');
  /** Поисковая строка статусной полки из URL (`q`) — фильтрует серии локально по названию. */
  readonly query = input<string>('');

  protected readonly enabled = this.store.enabled;
  protected readonly online = inject(NetworkStatus).online;

  private readonly seriesCards = signal<Map<string, catalog_ComicSeries>>(new Map());
  private loadSeq = 0;

  protected readonly isStatusTab = computed(() => {
    const s = this.status();
    return s === 'want' || s === 'reading' || s === 'done';
  });

  protected readonly rows = computed<SeriesShelfRow[]>(() => {
    const wanted = this.status();
    if (!this.isStatusTab()) {
      return [];
    }
    const needle = this.query().trim().toLowerCase();
    const cards = this.seriesCards();
    const docs: SeriesStatusDoc[] = [];
    for (const doc of this.store.bySeriesId().values()) {
      if (doc.status !== wanted) {
        continue;
      }
      const card = cards.get(doc.seriesId);
      const name = card?.name ?? doc.seriesName ?? '';
      if (needle && !name.toLowerCase().includes(needle)) {
        continue;
      }
      docs.push(doc);
    }
    docs.sort((a, b) => b.updatedAt.localeCompare(a.updatedAt));
    return docs.map((doc) => {
      const card = cards.get(doc.seriesId);
      return {
        doc,
        series:
          card ??
          ({
            id: doc.seriesId,
            name: doc.seriesName || undefined
          } as catalog_ComicSeries)
      };
    });
  });

  protected readonly visible = computed(() => this.enabled() && this.rows().length > 0);

  private readonly idsKey = computed(() => this.rows().map((row) => row.doc.seriesId).join(','));

  constructor() {
    // Догрузка обложек/издателей при сети — читает только idsKey и online, в seriesCards не читает (без цикла).
    effect(() => {
      this.idsKey();
      this.online();
      const key = this.idsKey();
      untracked(() => {
        void this.hydrateCards(key ? key.split(',') : []);
      });
    });
  }

  protected coverAlt(name: string | undefined): string {
    return name ?? '';
  }

  protected returnQueryParams(): Record<string, string> {
    const returnTo = internalReturnTo(this.router.url);
    return returnTo ? { returnTo } : {};
  }

  protected onStatusSelect(doc: SeriesStatusDoc, raw: unknown): void {
    const next: SeriesStatusValue | 'none' =
      raw === 'want' || raw === 'reading' || raw === 'done' ? raw : 'none';
    const name = this.seriesCards().get(doc.seriesId)?.name ?? doc.seriesName;
    void this.store.setStatus(doc.seriesId, next, name);
  }

  private async hydrateCards(ids: string[]): Promise<void> {
    const seq = ++this.loadSeq;
    if (!ids.length || !this.online()) {
      return;
    }
    try {
      const map = await this.shelvesStore.hydrateSeries(ids);
      if (seq !== this.loadSeq) {
        return;
      }
      const merged = new Map(this.seriesCards());
      for (const [id, series] of map) {
        merged.set(id, series);
      }
      this.seriesCards.set(merged);
    } catch {
      // Офлайн/ошибка сети — строки остаются на локальных названиях из SeriesStatusDoc.
    }
  }
}
