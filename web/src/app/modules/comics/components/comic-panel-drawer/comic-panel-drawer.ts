import { ChangeDetectionStrategy, Component, computed, inject, input, output } from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';

import { RadioGroup } from '@app/ui/radio-group/radio-group';
import { ComicsPrefs, type ComicQuickFilterKey, type ComicsCardLayout } from '../../comics-prefs';
import type { ComicsQuery, ComicsView } from '../../comics-query';

interface QuickOption {
  key: ComicQuickFilterKey;
  labelKey: string;
  /** Фильтр доступен только в каталоге выпусков (/comics/issues). */
  issuesOnly?: boolean;
  /** Фильтр доступен только в каталоге серий (/comics). */
  seriesOnly?: boolean;
}

interface QuickOptionGroup {
  titleKey: string;
  options: readonly QuickOption[];
}

const QUICK_GROUPS: readonly QuickOptionGroup[] = [
  {
    titleKey: 'comics.groups.main',
    options: [
      { key: 'library', labelKey: 'filter.library' },
      { key: 'medium', labelKey: 'comics.medium.aria' },
      { key: 'readingStatus', labelKey: 'filter.readingStatus' },
      { key: 'seriesStatus', labelKey: 'comics.filter.seriesStatus', seriesOnly: true },
      { key: 'year', labelKey: 'filter.year' },
      { key: 'hideRead', labelKey: 'filter.hideRead' },
      { key: 'specialOnly', labelKey: 'comics.filter.specialOnly', issuesOnly: true },
    ],
  },
  {
    titleKey: 'comics.groups.metadata',
    options: [
      { key: 'publisher', labelKey: 'comics.filter.publisher' },
      { key: 'imprint', labelKey: 'comics.filter.imprint' },
      { key: 'ageRating', labelKey: 'comics.filter.ageRating' },
      { key: 'comicFormat', labelKey: 'comics.filter.comicFormat' },
      { key: 'storyArc', labelKey: 'comics.filter.storyArc' },
      { key: 'readingDirection', labelKey: 'comics.filter.readingDirection' },
      { key: 'issueKind', labelKey: 'comics.filter.issueKind' },
    ],
  },
  {
    titleKey: 'comics.groups.credits',
    options: [
      { key: 'writer', labelKey: 'comics.filter.writer' },
      { key: 'artist', labelKey: 'comics.filter.artist' },
      { key: 'inker', labelKey: 'comics.filter.inker' },
      { key: 'colorist', labelKey: 'comics.filter.colorist' },
      { key: 'letterer', labelKey: 'comics.filter.letterer' },
      { key: 'editor', labelKey: 'comics.filter.editor' },
      { key: 'translator', labelKey: 'comics.filter.translator' },
      { key: 'character', labelKey: 'comics.filter.character' },
      { key: 'team', labelKey: 'comics.filter.team' },
      { key: 'location', labelKey: 'comics.filter.location' },
    ],
  },
];

/** Настройки быстрых фильтров, компактной панели, вида выдачи и режима листания. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-comic-panel-drawer',
  imports: [FormsModule, TranslocoPipe, NzCheckboxComponent, NzDrawerModule, RadioGroup],
  templateUrl: './comic-panel-drawer.html',
  styleUrl: './comic-panel-drawer.scss',
})
export class ComicPanelDrawer {
  private readonly prefs = inject(ComicsPrefs);

  readonly open = input(false);
  readonly view = input<ComicsView>('series');
  readonly queryPage = input(1);
  readonly openChange = output<boolean>();
  readonly filtersChange = output<Partial<ComicsQuery>>();

  protected readonly quickGroups = QUICK_GROUPS;
  protected readonly quickFilters = computed(() => this.prefs.quickFilters());
  protected readonly infinite = computed(() => this.prefs.infiniteScroll());
  protected readonly compactPanel = computed(() => this.prefs.compactPanel());
  protected readonly cardLayout = computed(() => this.prefs.cardLayout());

  protected onQuickToggle(key: ComicQuickFilterKey, checked: boolean): void {
    this.prefs.toggleQuickFilter(key, checked);
  }

  protected onCompactToggle(checked: boolean): void {
    this.prefs.setCompactPanel(checked);
  }

  protected onCardLayoutChange(value: string): void {
    this.prefs.setCardLayout(value as ComicsCardLayout);
  }

  protected onInfiniteChange(checked: boolean): void {
    this.prefs.setInfiniteScroll(checked);
    if (checked && this.queryPage() > 1) {
      this.filtersChange.emit({ page: 1 });
    }
  }
}
