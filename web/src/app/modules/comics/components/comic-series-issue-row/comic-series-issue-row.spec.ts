import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { PlusOutline, DownloadOutline, LoadingOutline, CheckOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { TranslocoTestingModule } from '@jsverse/transloco';

import type { catalog_ComicSeriesIssue } from '@app/api/generated/models/catalog_ComicSeriesIssue';
import { AuthStore } from '@app/services/auth/auth-store';
import { AddToShelfDrawerState } from '@app/ui/add-to-shelf/add-to-shelf-state';
import { ComicSeriesIssueRow } from './comic-series-issue-row';

describe('ComicSeriesIssueRow add-to-shelf button', () => {
  it('renders add-to-shelf inside row actions next to save-offline and opens drawer for issue publicationId', async () => {
    await TestBed.configureTestingModule({
      imports: [
        ComicSeriesIssueRow,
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
        provideNzIcons([PlusOutline, DownloadOutline, LoadingOutline, CheckOutline])
      ]
    }).compileComponents();

    TestBed.inject(AuthStore).state.set('authenticated');
    const fixture = TestBed.createComponent(ComicSeriesIssueRow);
    fixture.componentRef.setInput('label', '#1');
    fixture.componentRef.setInput('issue', {
      publication: {
        id: 'pub-99',
        title: 'Batman #1',
        file: { id: 'file-99', format: 'cbr', availability: 'available' }
      }
    } as catalog_ComicSeriesIssue);
    fixture.detectChanges();

    const actions = fixture.nativeElement.querySelector('.series__issue-actions') as HTMLElement;
    expect(actions).not.toBeNull();
    const btn = actions.querySelector('bc-add-to-shelf a.add-shelf__toggle') as HTMLAnchorElement | null;
    expect(btn).not.toBeNull();

    btn!.click();
    const drawer = TestBed.inject(AddToShelfDrawerState);
    expect(drawer.open()).toBe(true);
    expect(drawer.publicationId()).toBe('pub-99');
  });
});
