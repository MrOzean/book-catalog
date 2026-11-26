import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { firstValueFrom } from 'rxjs';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzFormControlComponent, NzFormItemComponent, NzFormLabelComponent } from 'ng-zorro-antd/form';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputDirective } from 'ng-zorro-antd/input';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzModalModule } from 'ng-zorro-antd/modal';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzSwitchComponent } from 'ng-zorro-antd/switch';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { ImportsService } from '@app/api/generated/services/ImportsService';
import { LibrariesService } from '@app/api/generated/services/LibrariesService';
import { SearchService } from '@app/api/generated/services/SearchService';
import { DataTable } from '@app/ui/data-table/data-table';
import { JobLauncher } from '../../job-launcher';
import {
  LibraryForm,
  buildCreateInput,
  buildUpdateInput,
  canSaveLibrary,
  emptyLibraryForm,
  libraryFormFrom
} from './library-form';

@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-admin-libraries',
  imports: [
    FormsModule,
    RouterLink,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzFormItemComponent,
    NzFormControlComponent,
    NzFormLabelComponent,
    NzIconDirective,
    NzInputDirective,
    NzModalModule,
    NzOptionComponent,
    NzSelectComponent,
    NzSwitchComponent,
    NzTagComponent,
    DataTable
  ],
  templateUrl: './libraries.html',
  styleUrl: './libraries.scss'
})
export class AdminLibrariesPage {
  private readonly librariesService = inject(LibrariesService);
  private readonly importsService = inject(ImportsService);
  private readonly searchService = inject(SearchService);
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);
  protected readonly launcher = inject(JobLauncher);

  protected readonly libraries = signal<catalog_Library[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);
  protected readonly byId = (library: catalog_Library) => library.id;

  protected readonly modalOpen = signal(false);
  protected readonly saving = signal(false);
  protected readonly saveError = signal(false);
  /** null — создание нового источника, иначе UUID редактируемого. */
  protected readonly editingId = signal<string | null>(null);

  protected form: LibraryForm = emptyLibraryForm();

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

  protected openCreate(): void {
    this.form = emptyLibraryForm();
    this.editingId.set(null);
    this.saveError.set(false);
    this.modalOpen.set(true);
  }

  protected openEdit(library: catalog_Library): void {
    this.form = libraryFormFrom(library);
    this.editingId.set(library.id ?? null);
    this.saveError.set(false);
    this.modalOpen.set(true);
  }

  protected closeModal(): void {
    if (!this.saving()) {
      this.modalOpen.set(false);
    }
  }

  /** comics-библиотеки всегда folder-источники: подгоняем форму под допустимую комбинацию. */
  protected onKindChange(): void {
    if (this.form.kind === 'comics') {
      this.form.sourceType = 'folder';
    }
  }

  protected canSave(): boolean {
    return canSaveLibrary(this.form);
  }

  protected async save(): Promise<void> {
    if (!this.canSave() || this.saving()) {
      return;
    }
    this.saving.set(true);
    this.saveError.set(false);
    try {
      const editing = this.editingId();
      if (editing) {
        await firstValueFrom(
          this.librariesService.patchApiV1Libraries({ request: buildUpdateInput(this.form, editing) })
        );
      } else {
        await firstValueFrom(this.librariesService.postApiV1Libraries({ request: buildCreateInput(this.form) }));
      }
      this.modalOpen.set(false);
      this.load();
    } catch {
      this.saveError.set(true);
    } finally {
      this.saving.set(false);
    }
  }

  /** nz-switch односторонний: при ошибке значение в таблице не меняется, откатывать нечего. */
  protected toggleEnabled(library: catalog_Library, enabled: boolean): void {
    if (!library.id) {
      return;
    }
    this.librariesService.patchApiV1Libraries({ request: { id: library.id, enabled } }).subscribe({
      next: (updated) => {
        this.libraries.update((list) => list.map((item) => (item.id === updated.id ? updated : item)));
      },
      error: () => {
        this.message.error(this.transloco.translate('admin.libraries.toggleFailed'));
      }
    });
  }

  protected startImport(library: catalog_Library): void {
    this.launcher.launch(`${library.id}:import`, () => this.importsService.postApiV1LibrariesImport({ request: { libraryId: library.id } }), 'admin.libraries.importQueued');
  }

  protected startReindex(library: catalog_Library): void {
    this.launcher.launch(`${library.id}:reindex`, () => this.searchService.postApiV1SearchReindex({ request: { libraryId: library.id } }), 'admin.libraries.reindexQueued');
  }

  protected isLaunching(library: catalog_Library, action: string): boolean {
    return this.launcher.isLaunching(`${library.id}:${action}`);
  }
}
