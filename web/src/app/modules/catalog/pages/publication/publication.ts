import { Location } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, effect, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router, RouterLink, UrlTree } from '@angular/router';
import { of } from 'rxjs';
import { catchError, map, switchMap, tap } from 'rxjs/operators';

import { FormsModule } from '@angular/forms';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzDescriptionsComponent, NzDescriptionsItemComponent } from 'ng-zorro-antd/descriptions';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputModule } from 'ng-zorro-antd/input';
import { NzResultComponent } from 'ng-zorro-antd/result';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTagComponent } from 'ng-zorro-antd/tag';
import { NzTooltipDirective } from 'ng-zorro-antd/tooltip';

import { PublicationsService } from '@app/api/generated/services/PublicationsService';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import type { reading_Progress } from '@app/api/generated/models/reading_Progress';
import type { reading_Status } from '@app/api/generated/models/reading_Status';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { downloadUrl, formatBytes } from '@app/services/format';
import { GenreDictionary } from '@app/services/genres/genre-dictionary';
import { NetworkStatus } from '@app/services/network-status.service';
import { NavigationHistoryService } from '@app/services/navigation/navigation-history.service';
import { internalReturnTo } from '@app/services/navigation/return-url';
import { ViewStateService } from '@app/services/navigation/view-state.service';
import { ReadingCacheService } from '@app/services/reading/reading-cache.service';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { ShelfDoc, ShelvesStore } from '@app/services/reading/shelves.service';
import { AuthStore } from '@app/services/auth/auth-store';
import { Cover } from '@app/ui/cover/cover';
import { RadioGroup } from '@app/ui/radio-group/radio-group';
import { SaveOfflineButton } from '@app/ui/save-offline-button/save-offline-button';
import { readerLink } from '@app/modules/reader/readable-formats';

@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-publication',
  imports: [
    RouterLink,
    FormsModule,
    TranslocoPipe,
    NzButtonComponent,
    NzCheckboxComponent,
    NzDescriptionsComponent,
    NzDescriptionsItemComponent,
    NzIconDirective,
    NzInputModule,
    NzResultComponent,
    NzSpinComponent,
    NzTagComponent,
    NzTooltipDirective,
    Cover,
    RadioGroup,
    SaveOfflineButton
  ],
  templateUrl: './publication.html',
  styleUrl: './publication.scss'
})
export class PublicationPage {
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly location = inject(Location);
  private readonly navigationHistory = inject(NavigationHistoryService);
  private readonly publicationsService = inject(PublicationsService);
  private readonly genreDictionary = inject(GenreDictionary);
  private readonly reading = inject(ReadingStateService);
  private readonly shelvesStore = inject(ShelvesStore);
  private readonly downloads = inject(DownloadManager);
  private readonly readingCache = inject(ReadingCacheService);
  private readonly network = inject(NetworkStatus);
  private readonly authStore = inject(AuthStore);
  private readonly viewState = inject(ViewStateService);

  protected readonly online = this.network.online;
  /** Параметры возврата в каталог: снимок фильтров в menu/always, иначе чистый /catalog. */
  protected readonly catalogQueryParams = this.viewState.savedQuery('catalog');
  /** Внутренний источник перехода (returnTo из ссылки на карточку). */
  protected readonly returnTo = signal<string | null>(null);
  /** Куда ведёт «Назад»: источник перехода, иначе каталог со снимком фильтров. */
  protected readonly backLink = computed<UrlTree>(() => {
    const returnTo = this.returnTo();
    if (returnTo) {
      return this.router.parseUrl(returnTo);
    }
    return this.router.createUrlTree(['/catalog'], { queryParams: this.catalogQueryParams ?? undefined });
  });
  /** Файл публикации доступен в OPFS (скачан явно или сохранён читалкой). */
  protected readonly fileOnDevice = signal(false);

  protected readonly publication = signal<catalog_Publication | null>(null);
  protected readonly loading = signal(true);
  protected readonly notFound = signal(false);
  /** Книга не найдена в локальных кэшах, а сервер без сети недоступен. */
  protected readonly offlineUnavailable = signal(false);
  /** Карточка показана из локального манифеста загрузок без сети. */
  protected readonly offlineFallback = signal(false);

  /** Колонки nz-descriptions по брейкпоинтам: на телефоне — одна. */
  protected readonly descriptionColumns = { xxl: 2, xl: 2, lg: 2, md: 2, sm: 2, xs: 1 };

  /** Личные данные чтения: статус публикации и позиции по форматам. */
  protected readonly readingEnabled = this.reading.enabled;
  protected readonly status = signal<reading_Status>('none');
  protected readonly statusSaving = signal(false);
  protected readonly progressItems = signal<reading_Progress[]>([]);
  /** Личные полки: список, членство текущей публикации и поле новой полки. */
  protected readonly shelves = signal<ShelfDoc[]>([]);
  protected readonly shelfMembership = signal<ReadonlySet<string>>(new Set());
  protected newShelfName = '';
  protected readonly shelfBusy = signal(false);

  /** Максимальный прогресс по форматам в процентах; null — книгу не читали. */
  protected readonly progressPercent = computed(() => {
    const fractions = this.progressItems().map((item) => item.fraction ?? 0);
    if (!fractions.length) {
      return null;
    }
    return Math.round(Math.max(...fractions) * 100);
  });

  /** Смена статуса — оптимистично, при сбое откат к прежнему. */
  protected setStatus(next: reading_Status): void {
    const publicationId = this.publication()?.id;
    if (!publicationId || this.statusSaving() || next === this.status()) {
      return;
    }
    const previous = this.status();
    this.status.set(next);
    this.statusSaving.set(true);
    void this.reading.putStatus(publicationId, next).then((saved) => {
      this.statusSaving.set(false);
      this.status.set(saved ?? previous);
    });
  }

  /** «Назад»: браузерная история, если предыдущая запись — целевой источник, иначе переход по цели. */
  protected onBackClick(event: MouseEvent): void {
    if (
      event.defaultPrevented ||
      event.button !== 0 ||
      event.metaKey ||
      event.ctrlKey ||
      event.shiftKey ||
      event.altKey
    ) {
      return;
    }
    event.preventDefault();
    const target = this.router.serializeUrl(this.backLink());
    if (this.navigationHistory.matchesPrevious(target)) {
      this.location.back();
    } else {
      void this.router.navigateByUrl(target);
    }
  }

  /** Локализованное название жанра; код вне словаря показываем как есть. */
  protected readonly genreName = (code: string): string => this.genreDictionary.name(code);

  protected readonly download = computed(() => {
    const file = this.publication()?.file;
    if (file?.availability === 'missing') {
      return null;
    }
    return downloadUrl(file?.id, file?.format);
  });

  /** Ссылка на читалку строится тем же helper'ом, что на главной и в полках. */
  protected readonly readLink = computed(() => {
    const publication = this.publication();
    const file = publication?.file;
    if (file?.availability === 'missing') {
      return null;
    }
    return readerLink(file?.id, file?.format, publication?.id, this.router.url);
  });

  /** Обложка ответила 410 Gone: файл пропал с диска позже индексации. */
  protected markFileMissing(): void {
    const publication = this.publication();
    if (publication?.file) {
      this.publication.set({
        ...publication,
        file: { ...publication.file, availability: 'missing' }
      });
    }
  }

  protected readonly filePath = computed(() => {
    const file = this.publication()?.file;
    if (!file) {
      return '';
    }
    if (file.archivePath) {
      return file.innerPath ? `${file.archivePath} → ${file.innerPath}` : file.archivePath;
    }
    return file.relativePath ?? '';
  });

  protected readonly fileSize = computed(() => formatBytes(this.publication()?.file?.size));
  protected readonly formatBytes = formatBytes;

  constructor() {
    void this.downloads.ready();

    this.route.queryParamMap.pipe(takeUntilDestroyed()).subscribe((params) => {
      const value = internalReturnTo(params.get('returnTo'));
      const currentPath = this.router.url.split(/[?#]/, 1)[0];
      const targetPath = value?.split(/[?#]/, 1)[0];
      // Ссылка на саму карточку не должна зацикливать кнопку «Назад».
      this.returnTo.set(value && targetPath !== currentPath ? value : null);
    });

    // Проверяем наличие файла в OPFS: без сети кнопку скачивания блокируем.
    effect(() => {
      const file = this.publication()?.file;
      this.downloads.items();
      if (!file?.id) {
        this.fileOnDevice.set(false);
        return;
      }
      const fileId = file.id;
      void this.downloads
        .checkLocal([{ fileId, format: file.format ?? 'fb2' }])
        .then((ids) => this.fileOnDevice.set(ids.has(fileId)));
    });

    this.route.paramMap
      .pipe(
        map((params) => params.get('id') ?? ''),
        switchMap((id) => {
          this.loading.set(true);
          this.notFound.set(false);
          this.offlineUnavailable.set(false);
          this.offlineFallback.set(false);
          this.publication.set(null);
          this.status.set('none');
          this.progressItems.set([]);
          this.shelves.set([]);
          this.shelfMembership.set(new Set());
          if (!id) {
            this.notFound.set(true);
            this.loading.set(false);
            return of(null);
          }
          return this.publicationsService.getApiV1Publications({ id }).pipe(
            tap({
              next: (publication) => {
                this.publication.set(publication);
                this.loading.set(false);
                this.loadReadingState(publication);
              }
            }),
            catchError(() => {
              // Без сети ищем карточку в манифестах загрузок и кэше полок.
              void Promise.all([this.downloads.ready(), this.readingCache.get(this.authStore.user()?.id ?? '', 'continue')])
                .then(async () => {
                  const local = this.downloads.items().find((item) => item.publicationId === id);
                  const cached =
                    (await this.readingCache.findPublication(this.authStore.user()?.id ?? '', id)) ?? null;
                  if (local) {
                    this.publication.set({
                      id: local.publicationId,
                      title: local.title,
                      authors: local.authors.map((name) => ({ name })),
                      language: local.language,
                      genres: local.genres,
                      annotation: local.annotation,
                      file: {
                        id: local.fileId,
                        format: local.format,
                        size: local.bytesTotal,
                        availability: 'available'
                      }
                    });
                    this.offlineFallback.set(true);
                  } else if (cached) {
                    this.publication.set(cached);
                    this.offlineFallback.set(true);
                  } else if (!this.network.online()) {
                    this.offlineUnavailable.set(true);
                  } else {
                    this.notFound.set(true);
                  }
                  this.loading.set(false);
                });
              return of(null);
            })
          );
        }),
        takeUntilDestroyed()
      )
      .subscribe();
  }

  /** Фоновая подгрузка личных данных чтения; их сбой страницу не роняет. */
  private loadReadingState(publication: catalog_Publication): void {
    if (!publication.id || !this.reading.enabled()) {
      return;
    }
    void this.reading.statusOf(publication.id).then((status) => this.status.set(status));
    void this.reading.progressByPublication(publication.id).then((items) => this.progressItems.set(items));
    void this.loadShelves(publication.id);
  }

  private async loadShelves(publicationId: string): Promise<void> {
    const [shelves, membership] = await Promise.all([
      this.shelvesStore.listShelves(),
      this.shelvesStore.membership(publicationId)
    ]);
    this.shelves.set(shelves);
    this.shelfMembership.set(membership);
  }

  protected async toggleShelf(shelfId: string, member: boolean): Promise<void> {
    const publicationId = this.publication()?.id;
    if (!publicationId || this.shelfBusy()) return;
    this.shelfBusy.set(true);
    await this.shelvesStore.setMembership(shelfId, publicationId, member);
    const membership = new Set(this.shelfMembership());
    if (member) membership.add(shelfId);
    else membership.delete(shelfId);
    this.shelfMembership.set(membership);
    this.shelfBusy.set(false);
  }

  protected async createShelfAndAdd(): Promise<void> {
    const publicationId = this.publication()?.id;
    const name = this.newShelfName.trim();
    if (!publicationId || !name || this.shelfBusy()) return;
    this.shelfBusy.set(true);
    const created = await this.shelvesStore.createShelf(name);
    if (created) {
      await this.shelvesStore.addToShelf(created.id, publicationId);
      this.shelves.set(await this.shelvesStore.listShelves());
      const membership = new Set(this.shelfMembership());
      membership.add(created.id);
      this.shelfMembership.set(membership);
      this.newShelfName = '';
    }
    this.shelfBusy.set(false);
  }
}
