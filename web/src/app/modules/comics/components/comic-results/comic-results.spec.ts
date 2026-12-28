import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import {
  CheckOutline,
  DownloadOutline,
  FlagOutline,
  LoadingOutline,
  PlusOutline,
  ReadOutline,
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { TranslocoTestingModule } from '@jsverse/transloco';

import type { catalog_ComicSeries } from '@app/api/generated/models/catalog_ComicSeries';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { AuthStore } from '@app/services/auth/auth-store';
import { AddToShelfDrawerState } from '@app/ui/add-to-shelf/add-to-shelf-state';
import { ComicResults } from './comic-results';

function publication(id: string, title: string): catalog_Publication {
  return {
    id,
    title,
    file: { id: `file-${id}`, format: 'cbz', availability: 'available' }
  } as catalog_Publication;
}

describe('ComicResults add-to-shelf button', () => {
  async function setup(
    authState: 'authenticated' | 'guest',
    seriesMode = false,
  ) {
    await TestBed.configureTestingModule({
      imports: [
        ComicResults,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        provideRouter([]),
        provideNzIcons([PlusOutline, DownloadOutline, LoadingOutline, FlagOutline, ReadOutline, CheckOutline])
      ]
    }).compileComponents();

    TestBed.inject(AuthStore).state.set(authState);
    const fixture = TestBed.createComponent(ComicResults);
    fixture.componentRef.setInput('view', seriesMode ? 'series' : 'issues');
    fixture.componentRef.setInput('loading', false);
    fixture.componentRef.setInput('total', 2);
    fixture.componentRef.setInput('infinite', false);
    if (seriesMode) {
      fixture.componentRef.setInput('seriesItems', [
        { id: 'series-1', name: 'Batman', medium: 'comic' },
        { id: 'series-2', name: 'Naruto', medium: 'manga' },
      ] as catalog_ComicSeries[]);
    } else {
      fixture.componentRef.setInput('issueItems', [publication('pub-1', 'Batman #1'), publication('pub-2', 'Batman #2')]);
    }
    fixture.detectChanges();
    return fixture;
  }

  it('renders an add-to-shelf button on every issue card for authenticated user and opens the drawer on click', async () => {
    const fixture = await setup('authenticated');
    const shelfHosts = fixture.nativeElement.querySelectorAll('bc-add-to-shelf') as NodeListOf<HTMLElement>;
    expect(shelfHosts.length).toBe(2);

    const firstButton = shelfHosts[0].querySelector('a.add-shelf__toggle') as HTMLAnchorElement | null;
    expect(firstButton).not.toBeNull();

    firstButton!.click();
    const drawer = TestBed.inject(AddToShelfDrawerState);
    expect(drawer.open()).toBe(true);
    expect(drawer.publicationId()).toBe('pub-1');
  });

  it('renders issue cards and shelf buttons even when total is 0 (API omitted total on browse)', async () => {
    const fixture = await setup('authenticated');
    fixture.componentRef.setInput('total', 0);
    fixture.componentRef.setInput('hasMore', true);
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('nz-empty')).toBeNull();
    expect(host.querySelectorAll('.results__item').length).toBe(2);
    expect(host.querySelectorAll('bc-add-to-shelf a.add-shelf__toggle').length).toBe(2);
    expect(host.querySelector('nz-pagination')).not.toBeNull();
  });

  it('does not render shelf controls for guest (matching catalog shelf behavior)', async () => {
    const fixture = await setup('guest');
    expect(fixture.nativeElement.querySelectorAll('bc-add-to-shelf a.add-shelf__toggle').length).toBe(0);
  });

  it('renders series status and shelf sibling controls outside the card link and emits status changes', async () => {
    const fixture = await setup('authenticated', true);
    fixture.componentRef.setInput(
      'seriesStatusMap',
      new Map([
        ['series-1', 'want'],
        ['series-2', 'none'],
      ]),
    );
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelectorAll('a.series-card').length).toBe(2);
    // Кнопки лежат сиблингами ссылки, а не внутри <a>.
    expect(host.querySelector('a.series-card button')).toBeNull();
    expect(host.querySelectorAll('.series-card__tools').length).toBe(2);
    expect(host.querySelectorAll('bc-add-to-shelf').length).toBe(2);
    expect(host.querySelectorAll('.series-card__status-btn').length).toBe(2);
    const buttons = host.querySelectorAll<HTMLButtonElement>('.series-card__status-btn');
    expect(buttons[0].classList.contains('series-card__status-btn--none')).toBe(false);
    expect(buttons[1].classList.contains('series-card__status-btn--none')).toBe(true);

    // Кнопка полки открывает дровер по seriesId и сбрасывает publicationId.
    (host.querySelector('bc-add-to-shelf a.add-shelf__toggle') as HTMLAnchorElement).click();
    const drawer = TestBed.inject(AddToShelfDrawerState);
    expect(drawer.open()).toBe(true);
    expect(drawer.seriesId()).toBe('series-1');
    expect(drawer.publicationId()).toBe('');

    const emitted: unknown[] = [];
    fixture.componentInstance.seriesStatusChange.subscribe((event) => emitted.push(event));
    fixture.componentInstance['emitSeriesStatus']({ id: 'series-1', name: 'Batman' }, 'done');
    // Повторный сброс при уже пустом статусе игнорируется.
    fixture.componentInstance['emitSeriesStatus']({ id: 'series-2', name: 'Naruto' }, 'none');
    expect(emitted).toEqual([{ seriesId: 'series-1', status: 'done', seriesName: 'Batman' }]);

    expect(fixture.componentInstance['seriesStatusIcon']('series-1')).toBe('flag');
    fixture.componentRef.setInput('seriesStatusMap', new Map([['series-1', 'reading']]));
    expect(fixture.componentInstance['seriesStatusIcon']('series-1')).toBe('read');
    fixture.componentRef.setInput('seriesStatusMap', new Map([['series-1', 'done']]));
    expect(fixture.componentInstance['seriesStatusIcon']('series-1')).toBe('check');
  });
});
