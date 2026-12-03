import { ChangeDetectionStrategy, Component, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { of } from 'rxjs';
import { catchError, map, switchMap, tap } from 'rxjs/operators';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzDescriptionsComponent, NzDescriptionsItemComponent } from 'ng-zorro-antd/descriptions';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzResultComponent } from 'ng-zorro-antd/result';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import { PublicationsService } from '@app/api/generated/services/PublicationsService';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { downloadUrl, formatBytes } from '@app/services/format';
import { Cover } from '@app/ui/cover/cover';
import { isReadableFormat } from '@app/modules/reader/readable-formats';
import { GenreDictionary } from '../../genre-dictionary';

@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-publication',
  imports: [
    RouterLink,
    TranslocoPipe,
    NzButtonComponent,
    NzDescriptionsComponent,
    NzDescriptionsItemComponent,
    NzIconDirective,
    NzResultComponent,
    NzSpinComponent,
    NzTagComponent,
    Cover
  ],
  templateUrl: './publication.html',
  styleUrl: './publication.scss'
})
export class PublicationPage {
  private readonly route = inject(ActivatedRoute);
  private readonly publicationsService = inject(PublicationsService);
  private readonly genreDictionary = inject(GenreDictionary);

  protected readonly publication = signal<catalog_Publication | null>(null);
  protected readonly loading = signal(true);
  protected readonly notFound = signal(false);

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
}
