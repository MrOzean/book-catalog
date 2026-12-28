import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { PlusOutline, DownloadOutline, LoadingOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { TranslocoTestingModule } from '@jsverse/transloco';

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
  async function setup(authState: 'authenticated' | 'guest') {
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
        provideNzIcons([PlusOutline, DownloadOutline, LoadingOutline])
      ]
    }).compileComponents();

    TestBed.inject(AuthStore).state.set(authState);
    const fixture = TestBed.createComponent(ComicResults);
    fixture.componentRef.setInput('view', 'issues');
    fixture.componentRef.setInput('loading', false);
    fixture.componentRef.setInput('total', 2);
    fixture.componentRef.setInput('infinite', false);
    fixture.componentRef.setInput('issueItems', [publication('pub-1', 'Batman #1'), publication('pub-2', 'Batman #2')]);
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
});
