import { ChangeDetectionStrategy, Component, computed, inject, input, output } from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';

import { CatalogParamsPatch } from '../../catalog-query';
import { CatalogPrefs, QuickFilterKey } from '../../catalog-prefs';

const QUICK_OPTIONS: ReadonlyArray<{ key: QuickFilterKey; labelKey: string }> = [
  { key: 'library', labelKey: 'filter.library' },
  { key: 'format', labelKey: 'filter.format' },
  { key: 'availability', labelKey: 'filter.availability' },
  { key: 'language', labelKey: 'filter.language' },
  { key: 'author', labelKey: 'filter.author' },
  { key: 'series', labelKey: 'filter.series' },
  { key: 'genre', labelKey: 'filter.genre' },
  { key: 'keyword', labelKey: 'filter.keyword' },
  { key: 'isbn', labelKey: 'filter.isbn' },
  { key: 'year', labelKey: 'filter.year' },
  { key: 'rating', labelKey: 'filter.ratingMin' },
  { key: 'hideDuplicates', labelKey: 'catalog.hideDuplicates' },
  { key: 'hideRead', labelKey: 'filter.hideRead' },
];

/** Настройки быстрых фильтров, компактной панели и режима листания. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-catalog-panel-drawer',
  imports: [FormsModule, TranslocoPipe, NzCheckboxComponent, NzDrawerModule],
  templateUrl: './catalog-panel-drawer.html',
  styleUrl: './catalog-panel-drawer.scss',
})
export class CatalogPanelDrawer {
  private readonly prefs = inject(CatalogPrefs);

  readonly open = input(false);
  readonly queryPage = input(1);
  readonly openChange = output<boolean>();
  readonly paramsChange = output<CatalogParamsPatch>();

  protected readonly quickOptions = QUICK_OPTIONS;
  protected readonly quickFilters = computed(() => this.prefs.quickFilters());
  protected readonly infinite = computed(() => this.prefs.infiniteScroll());
  protected readonly compactPanel = computed(() => this.prefs.compactPanel());

  protected onQuickToggle(key: QuickFilterKey, checked: boolean): void {
    this.prefs.toggleQuickFilter(key, checked);
  }

  protected onCompactToggle(checked: boolean): void {
    this.prefs.setCompactPanel(checked);
  }

  protected onInfiniteChange(checked: boolean): void {
    this.prefs.setInfiniteScroll(checked);
    if (checked && this.queryPage() > 1) {
      this.paramsChange.emit({ page: null });
    }
  }
}
