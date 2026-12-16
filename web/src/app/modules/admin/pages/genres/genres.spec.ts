import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  CloseOutline,
  DeleteOutline,
  DownOutline,
  EditOutline,
  InfoCircleFill,
  LinkOutline,
  LoadingOutline,
  PlusOutline,
  ReloadOutline,
  SearchOutline,
  StopOutline,
  SyncOutline,
  UpOutline,
  WarningFill
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import { describeGenreError, localizedName, nameRows, namesFromRows } from './genre-admin-utils';
import { GenreCatalog } from '../../components/genre-catalog/genre-catalog';
import { AdminGenresPage } from './genres';
import { GenresAdminStore } from './genres-admin-store';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

const CATALOG = {
  languages: ['ru', 'en'],
  groups: [
    {
      id: 'group:prose',
      order: 1,
      origin: 'builtin',
      names: { ru: 'Проза', en: 'Prose' },
      genres: [
        {
          id: 'prose',
          groupId: 'group:prose',
          order: 1,
          origin: 'builtin',
          names: { ru: 'Проза', en: 'Prose' }
        }
      ]
    }
  ]
};

describe('genre admin utils', () => {
  it('localizes names with fallback', () => {
    expect(localizedName({ ru: 'Проза', en: 'Prose' }, 'en')).toBe('Prose');
    expect(localizedName({ ru: 'Проза' }, 'en')).toBe('Проза');
    expect(localizedName(undefined, 'en', 'fallback')).toBe('fallback');
  });

  it('round-trips name rows and drops empty values', () => {
    const rows = nameRows({ ru: 'Проза' }, ['ru', 'en']);
    expect(rows).toEqual([
      { lang: 'ru', value: 'Проза' },
      { lang: 'en', value: '' }
    ]);
    expect(namesFromRows([...rows, { lang: 'de', value: ' ' }])).toEqual({ ru: 'Проза' });
  });

  it('returns fallback for non-ApiError', () => {
    expect(describeGenreError(new Error('boom'), 'fallback')).toBe('fallback');
  });
});

describe('AdminGenresPage', () => {
  async function setup() {
    OpenAPI.BASE = '';
    await TestBed.configureTestingModule({
      imports: [
        AdminGenresPage,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [
        provideRouter([{ path: '', component: GenreCatalog }]),
        provideHttpClient(),
        provideHttpClientTesting(),
        provideNzIcons([
          CloseOutline,
          DeleteOutline,
          DownOutline,
          EditOutline,
          InfoCircleFill,
          LinkOutline,
          LoadingOutline,
          PlusOutline,
          ReloadOutline,
          SearchOutline,
          StopOutline,
          SyncOutline,
          UpOutline,
          WarningFill
        ])
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(AdminGenresPage);
    await TestBed.inject(Router).navigateByUrl('/');
    fixture.detectChanges();
    await fixture.whenStable();
    await tick();
    return fixture;
  }

  function flushInitial(http: HttpTestingController): void {
    const dictionary = http.expectOne((r) => r.url === '/api/v1/genres' && r.method === 'GET');
    dictionary.flush({ languages: ['ru', 'en'], groups: [] });
    const manage = http.expectOne((r) => r.url === '/api/v1/genres/manage' && r.method === 'GET');
    manage.flush(CATALOG);
  }

  it('loads admin catalog and renders groups', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    flushInitial(http);
    await tick();
    fixture.detectChanges();

    const store = fixture.debugElement.injector.get(GenresAdminStore);
    expect(store.groups().length).toBe(1);
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('Проза');
    http.verify();
  });

  it('creates a group and reloads catalog + dictionary', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    flushInitial(http);
    await tick();
    fixture.detectChanges();

    const catalog = fixture.debugElement
      .query((node) => node.componentInstance instanceof GenreCatalog)
      .componentInstance as GenreCatalog;
    catalog['openCreateGroup']();
    catalog['groupForm'].id = 'group:test';
    catalog['groupForm'].order = 5;
    catalog['groupForm'].names = [
      { lang: 'ru', value: 'Тестовая' },
      { lang: 'en', value: 'Test' }
    ];

    const saving = catalog['saveGroup']();
    await tick();
    const request = http.expectOne((r) => r.url === '/api/v1/genres/groups' && r.method === 'POST');
    expect(JSON.parse(request.request.body as string)).toEqual({
      id: 'group:test',
      order: 5,
      names: { ru: 'Тестовая', en: 'Test' }
    });
    request.flush({
      id: 'group:test',
      order: 5,
      origin: 'custom',
      names: { ru: 'Тестовая', en: 'Test' }
    });
    await saving;
    await tick();

    http.expectOne((r) => r.url === '/api/v1/genres/manage' && r.method === 'GET').flush(CATALOG);
    http.expectOne((r) => r.url === '/api/v1/genres' && r.method === 'GET').flush({ languages: ['ru'], groups: [] });
    await tick();
    expect(catalog['groupDrawerOpen']()).toBe(false);
    http.verify();
  });
});
