import { Component, computed, inject, signal } from '@angular/core';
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
import { coverUrl, downloadUrl, formatBytes } from '@app/services/format';

@Component({
  selector: 'app-publication',
  imports: [
    RouterLink,
    TranslocoPipe,
    NzButtonComponent,
    NzDescriptionsComponent,
    NzDescriptionsItemComponent,
    NzIconDirective,
    NzResultComponent,
    NzSpinComponent,
    NzTagComponent
  ],
  templateUrl: './publication.html',
  styleUrl: './publication.scss'
})
export class PublicationPage {
  private readonly route = inject(ActivatedRoute);
  private readonly publicationsService = inject(PublicationsService);

  protected readonly publication = signal<catalog_Publication | null>(null);
  protected readonly loading = signal(true);
  protected readonly notFound = signal(false);
  protected readonly coverFailed = signal(false);

  protected readonly cover = computed(() => {
    if (this.coverFailed()) {
      return null;
    }
    return coverUrl(this.publication()?.file?.id);
  });

  /** API отдаёт 204 без тела, когда обложки нет: показываем плейсхолдер. */
  protected onCoverLoad(event: Event): void {
    if (!(event.target as HTMLImageElement).naturalWidth) {
      this.coverFailed.set(true);
    }
  }

  protected readonly download = computed(() => {
    const file = this.publication()?.file;
    return downloadUrl(file?.id, file?.format);
  });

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
          this.coverFailed.set(false);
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
