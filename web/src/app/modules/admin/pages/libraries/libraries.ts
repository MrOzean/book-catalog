import { ChangeDetectionStrategy, Component, DestroyRef, effect, inject, signal, untracked } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { firstValueFrom } from 'rxjs';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputDirective } from 'ng-zorro-antd/input';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzSwitchComponent } from 'ng-zorro-antd/switch';
import { NzTagComponent } from 'ng-zorro-antd/tag';
import { NzTooltipDirective } from 'ng-zorro-antd/tooltip';

import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { ImportsService } from '@app/api/generated/services/ImportsService';
import { LibrariesService } from '@app/api/generated/services/LibrariesService';
import { SearchService } from '@app/api/generated/services/SearchService';
import { LIBRARY_KIND_COMICS } from '@app/services/library-kind';
import { NetworkStatus } from '@app/services/network-status.service';
import { ViewStateService } from '@app/services/navigation/view-state.service';
import { ScrollViewStateLocator } from '@app/services/navigation/view-state-locator';
import { DataTable } from '@app/ui/data-table/data-table';
import { Input } from '@app/ui/input/input';
import { Select } from '@app/ui/select/select';
import { JobLauncher } from '../../job-launcher';
import {
  LibraryForm,
  buildCreateInput,
  buildUpdateInput,
  canSaveLibrary,
  emptyLibraryForm,
  libraryFormFrom,
  rootPathHintKey,
  rootPathLabelKey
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
    NzDrawerModule,
    NzIconDirective,
    NzInputDirective,
    NzOptionComponent,
    NzSelectComponent,
    NzSwitchComponent,
    NzTagComponent,
    NzTooltipDirective,
    DataTable,
    Input,
    Select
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
  private readonly network = inject(NetworkStatus);
  private readonly viewState = inject(ViewStateService);
  protected readonly launcher = inject(JobLauncher);

  protected readonly online = this.network.online;
  private readonly scrollLocator: ScrollViewStateLocator;

  protected readonly libraries = signal<catalog_Library[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);
  protected readonly byId = (library: catalog_Library) => library.id;

  protected readonly drawerOpen = signal(false);
  protected readonly saving = signal(false);
  protected readonly saveError = signal(false);
  /** null — создание нового источника, иначе UUID редактируемого. */
  protected readonly editingId = signal<string | null>(null);

  protected form: LibraryForm = emptyLibraryForm();

  constructor() {
    this.scrollLocator = new ScrollViewStateLocator(this.viewState, 'admin.libraries');
    const cleanupScroll = this.scrollLocator.track();
    inject(DestroyRef).onDestroy(() => {
      cleanupScroll();
      this.scrollLocator.cancelScrollRestore();
    });
    // Загружаем при старте и при возврате сети; без сети бэк не дёргаем.
    effect(() => {
      if (this.online()) {
        untracked(() => this.load());
      } else {
        this.loading.set(false);
      }
    });
  }

  protected load(): void {
    if (!this.online()) {
      this.loading.set(false);
      return;
    }
    this.loading.set(true);
    this.error.set(false);
    this.librariesService.getApiV1Libraries({}).subscribe({
      next: (response) => {
        this.libraries.set(response.items ?? []);
        this.loading.set(false);
        this.scrollLocator.finishScrollRestore();
      },
      error: () => {
        this.error.set(true);
        this.loading.set(false);
        this.scrollLocator.finishScrollRestore();
      }
    });
  }

  protected openCreate(): void {
    if (!this.online()) {
      return;
    }
    this.form = emptyLibraryForm();
    this.editingId.set(null);
    this.saveError.set(false);
    this.drawerOpen.set(true);
  }

  protected openEdit(library: catalog_Library): void {
    if (!this.online()) {
      return;
    }
    this.form = libraryFormFrom(library);
    this.editingId.set(library.id ?? null);
    this.saveError.set(false);
    this.drawerOpen.set(true);
  }

  protected closeDrawer(): void {
    if (!this.saving()) {
      this.drawerOpen.set(false);
    }
  }

  /** comics-библиотеки всегда folder-источники: подгоняем форму под допустимую комбинацию. */
  protected onKindChange(): void {
    if (this.form.kind === LIBRARY_KIND_COMICS) {
      this.form.sourceType = 'folder';
    }
  }

  protected rootPathLabel(): string {
    return rootPathLabelKey(this.form);
  }

  protected rootPathHint(): string {
    return rootPathHintKey(this.form);
  }

  protected canSave(): boolean {
    return this.online() && canSaveLibrary(this.form);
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
      this.drawerOpen.set(false);
      this.load();
    } catch {
      this.saveError.set(true);
    } finally {
      this.saving.set(false);
    }
  }

  /** nz-switch односторонний: при ошибке значение в таблице не меняется, откатывать нечего. */
  protected toggleEnabled(library: catalog_Library, enabled: boolean): void {
    if (!library.id || !this.online()) {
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
    if (!this.online()) {
      return;
    }
    this.launcher.launch(`${library.id}:import`, () => this.importsService.postApiV1LibrariesImport({ request: { libraryId: library.id } }), 'admin.libraries.importQueued');
  }

  protected startReindex(library: catalog_Library): void {
    if (!this.online()) {
      return;
    }
    this.launcher.launch(`${library.id}:reindex`, () => this.searchService.postApiV1SearchReindex({ request: { libraryId: library.id } }), 'admin.libraries.reindexQueued');
  }

  /** Полный reindex без libraryId: backend пересоздаёт индекс и обходит все источники. */
  protected startFullReindex(): void {
    if (!this.online()) {
      return;
    }
    this.launcher.launch(
      'all:reindex',
      () => this.searchService.postApiV1SearchReindex({ request: {} }),
      'admin.libraries.fullReindexQueued'
    );
  }

  protected isLaunching(library: catalog_Library, action: string): boolean {
    return this.launcher.isLaunching(`${library.id}:${action}`);
  }
}
