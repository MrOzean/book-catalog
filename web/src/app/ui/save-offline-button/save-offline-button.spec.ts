import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { WritableSignal } from '@angular/core';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { DownloadOutline, LoadingOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { AuthStore } from '@app/services/auth/auth-store';
import { DownloadDoc, DownloadManager } from '@app/services/books/download-manager.service';
import { resetLocalCollectionsForTests } from '@app/services/local-db';
import { NetworkStatus } from '@app/services/network-status.service';
import { SaveOfflineButton } from './save-offline-button';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

function setDocs(manager: DownloadManager, docs: DownloadDoc[]): void {
  (manager as unknown as { itemsSignal: WritableSignal<DownloadDoc[]> }).itemsSignal.set(docs);
}

const PUBLICATION: catalog_Publication = {
  id: 'pub-1',
  title: 'Война и мир',
  file: { id: 'file-1', format: 'fb2', size: 100, availability: 'available' }
};

function doc(state: DownloadDoc['state'], bytesReceived = 0): DownloadDoc {
  return {
    id: 'user-1:file-1',
    userId: 'user-1',
    publicationId: 'pub-1',
    fileId: 'file-1',
    format: 'fb2',
    localFormat: 'fb2',
    title: 'Война и мир',
    authors: [],
    language: '',
    genres: [],
    annotation: '',
    state,
    origin: 'explicit',
    kind: 'books',
    bytesTotal: 200,
    bytesReceived,
    createdAt: '2026-12-01T10:00:00Z',
    updatedAt: '2026-12-01T10:00:00Z'
  };
}

describe('SaveOfflineButton', () => {
  async function setup() {
    resetLocalCollectionsForTests();
    await TestBed.configureTestingModule({
      imports: [
        SaveOfflineButton,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [
        provideRouter([]),
        provideHttpClient(),
        provideHttpClientTesting(),
        provideNzIcons([DownloadOutline, LoadingOutline])
      ]
    }).compileComponents();

    const authStore = TestBed.inject(AuthStore);
    authStore.state.set('authenticated');
    authStore.applyUser({ id: 'user-1', login: 'reader', role: 'reader' });

    const fixture = TestBed.createComponent(SaveOfflineButton);
    fixture.componentRef.setInput('publication', PUBLICATION);
    fixture.detectChanges();
    return fixture;
  }

  it('starts a download on click and shows progress while downloading', async () => {
    const fixture = await setup();
    const manager = TestBed.inject(DownloadManager);
    const download = vi.spyOn(manager, 'download').mockResolvedValue(undefined);

    const button = (fixture.nativeElement as HTMLElement).querySelector<HTMLButtonElement>('button.save-offline-button')!;
    expect(button.textContent).toContain('publication.saveOffline');
    button.click();

    expect(download).toHaveBeenCalledWith({
      publicationId: PUBLICATION.id,
      fileId: PUBLICATION.file?.id,
      format: PUBLICATION.file?.format,
      title: PUBLICATION.title,
      authors: [],
      language: undefined,
      genres: [],
      annotation: undefined,
      seriesName: undefined,
      seriesNumber: undefined,
      size: PUBLICATION.file?.size,
    });

    setDocs(manager, [doc('downloading', 50)]);
    fixture.detectChanges();
    const downloading = (fixture.nativeElement as HTMLElement).querySelector<HTMLButtonElement>('button.save-offline-button')!;
    expect(downloading.disabled).toBe(true);
    expect((fixture.nativeElement as HTMLElement).querySelector('.save-offline-button__fill')?.getAttribute('style')).toContain('25%');
  });

  it('shows a link to downloads when the book is ready', async () => {
    const fixture = await setup();
    setDocs(TestBed.inject(DownloadManager), [doc('ready', 200)]);
    fixture.detectChanges();
    await tick();

    const link = (fixture.nativeElement as HTMLElement).querySelector<HTMLAnchorElement>('a.save-offline-button--saved');
    expect(link?.textContent).toContain('publication.offlineSaved');
    expect(link?.getAttribute('href')).toContain('tab=downloads');
  });

  it('disables saving while offline', async () => {
    const fixture = await setup();
    TestBed.inject(NetworkStatus).online.set(false);
    fixture.detectChanges();

    const button = (fixture.nativeElement as HTMLElement).querySelector<HTMLButtonElement>('button.save-offline-button')!;
    expect(button.disabled).toBe(true);
  });

  it('renders an icon-only compact button with an accessible label', async () => {
    const fixture = await setup();
    fixture.componentRef.setInput('compact', true);
    fixture.detectChanges();

    const button = (fixture.nativeElement as HTMLElement).querySelector<HTMLButtonElement>('button.save-offline-button')!;
    expect(button.classList.contains('save-offline-button--compact')).toBe(true);
    expect(button.textContent?.trim()).toBe('');
    expect(button.getAttribute('aria-label')).toBe('publication.saveOffline');
    expect(button.getAttribute('title')).toBe('publication.saveOffline');
  });
});
