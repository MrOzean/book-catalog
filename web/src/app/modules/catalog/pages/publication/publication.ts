import { ChangeDetectionStrategy, Component, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { of } from 'rxjs';
import { catchError, map, switchMap, tap } from 'rxjs/operators';

import { FormsModule } from '@angular/forms';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzDescriptionsComponent, NzDescriptionsItemComponent } from 'ng-zorro-antd/descriptions';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzRadioComponent, NzRadioGroupComponent } from 'ng-zorro-antd/radio';
import { NzResultComponent } from 'ng-zorro-antd/result';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTagComponent } from 'ng-zorro-antd/tag';
import { NzTooltipDirective } from 'ng-zorro-antd/tooltip';

import { PublicationsService } from '@app/api/generated/services/PublicationsService';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import type { reading_Progress } from '@app/api/generated/models/reading_Progress';
import type { reading_Status } from '@app/api/generated/models/reading_Status';
import { downloadUrl, formatBytes } from '@app/services/format';
import { GenreDictionary } from '@app/services/genres/genre-dictionary';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { Cover } from '@app/ui/cover/cover';
import { isReadableFormat } from '@app/modules/reader/readable-formats';

@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-publication',
  imports: [
    RouterLink,
    FormsModule,
    TranslocoPipe,
    NzButtonComponent,
    NzDescriptionsComponent,
    NzDescriptionsItemComponent,
    NzIconDirective,
    NzRadioComponent,
    NzRadioGroupComponent,
    NzResultComponent,
    NzSpinComponent,
    NzTagComponent,
    NzTooltipDirective,
    Cover
  ],
  templateUrl: './publication.html',
  styleUrl: './publication.scss'
})
export class PublicationPage {
  private readonly route = inject(ActivatedRoute);
  private readonly publicationsService = inject(PublicationsService);
  private readonly genreDictionary = inject(GenreDictionary);
  private readonly reading = inject(ReadingStateService);

  protected readonly publication = signal<catalog_Publication | null>(null);
  protected readonly loading = signal(true);
  protected readonly notFound = signal(false);

  /** Колонки nz-descriptions по брейкпоинтам: на телефоне — одна. */
  protected readonly descriptionColumns = { xxl: 2, xl: 2, lg: 2, md: 2, sm: 2, xs: 1 };

  /** Личные данные чтения: статус публикации и позиции по форматам. */
  protected readonly readingEnabled = this.reading.enabled;
  protected readonly status = signal<reading_Status>('none');
  protected readonly statusSaving = signal(false);
  protected readonly progressItems = signal<reading_Progress[]>([]);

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

  /** Локализованное название жанра; код вне словаря показываем как есть. */
  protected readonly genreName = (code: string): string => this.genreDictionary.name(code);

  protected readonly download = computed(() => {
    const file = this.publication()?.file;
    if (file?.availability === 'missing') {
      return null;
    }
    return downloadUrl(file?.id, file?.format);
  });

  /** Ссылка на читалку, если формат файла читается в браузере (fb2/epub). */
  protected readonly readLink = computed(() => {
    const publication = this.publication();
    const file = publication?.file;
    if (!publication?.id || !file?.id || file.availability === 'missing' || !isReadableFormat(file.format)) {
      return null;
    }
    return {
      commands: ['/read', file.id],
      queryParams: { format: file.format, publication: publication.id }
    };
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

  constructor() {
    this.route.paramMap
      .pipe(
        map((params) => params.get('id') ?? ''),
        switchMap((id) => {
          this.loading.set(true);
          this.notFound.set(false);
          this.publication.set(null);
          this.status.set('none');
          this.progressItems.set([]);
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
              this.notFound.set(true);
              this.loading.set(false);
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
  }
}
