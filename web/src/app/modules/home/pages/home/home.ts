import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCardComponent } from 'ng-zorro-antd/card';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import { LibrariesService } from '@app/api/generated/services/LibrariesService';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';

@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-home',
  imports: [
    RouterLink,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzCardComponent,
    NzEmptyComponent,
    NzSpinComponent,
    NzTagComponent
  ],
  templateUrl: './home.html',
  styleUrl: './home.scss'
})
export class HomePage {
  private readonly librariesService = inject(LibrariesService);

  protected readonly libraries = signal<catalog_Library[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);

  constructor() {
    this.load();
  }

  protected load(): void {
    this.loading.set(true);
    this.error.set(false);
    this.librariesService.getApiV1Libraries().subscribe({
      next: (response) => {
        this.libraries.set(response.items ?? []);
        this.loading.set(false);
      },
      error: () => {
        this.error.set(true);
        this.loading.set(false);
      }
    });
  }

  protected kindKey(library: catalog_Library): string {
    return library.kind === 'comics' ? 'library.kind.comics' : 'library.kind.books';
  }

  protected sourceKey(library: catalog_Library): string {
    return library.sourceType === 'inpx' ? 'library.source.inpx' : 'library.source.folder';
  }
}
