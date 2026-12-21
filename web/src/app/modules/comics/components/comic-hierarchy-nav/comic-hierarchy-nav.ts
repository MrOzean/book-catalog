import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import type { catalog_ComicFolderItem } from '@app/api/generated/models/catalog_ComicFolderItem';
import type { catalog_ComicLibraryFolderSummary } from '@app/api/generated/models/catalog_ComicLibraryFolderSummary';
import type { catalog_ComicPublisherFacet } from '@app/api/generated/models/catalog_ComicPublisherFacet';
import { Cover } from '@app/ui/cover/cover';
import { comicFolderBreadcrumbs, type ComicsGroup, type ComicsQuery } from '../../comics-query';

/** Хлебные крошки, переключатель «Включая вложенные» и карточки библиотек/папок/издателей. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-comic-hierarchy-nav',
  imports: [FormsModule, TranslocoPipe, NzCheckboxComponent, NzIconDirective, NzTagComponent, Cover],
  templateUrl: './comic-hierarchy-nav.html',
  styleUrl: './comic-hierarchy-nav.scss'
})
export class ComicHierarchyNav {
  readonly group = input<ComicsGroup>('none');
  readonly folder = input('');
  readonly includeSubfolders = input(false);
  readonly libraryId = input('');
  readonly libraryName = input('');
  readonly publishers = input<readonly string[]>([]);
  readonly emptyPublisher = input(false);
  readonly libraries = input<readonly catalog_ComicLibraryFolderSummary[]>([]);
  readonly folders = input<readonly catalog_ComicFolderItem[]>([]);
  readonly publishersList = input<readonly catalog_ComicPublisherFacet[]>([]);

  readonly navigate = output<Partial<ComicsQuery>>();

  protected readonly folderCrumbs = computed(() => comicFolderBreadcrumbs(this.folder()));
  protected readonly showFolderLibraries = computed(
    () => this.group() === 'folder' && !this.libraryId() && this.libraries().length > 0
  );
  protected readonly showFolderCards = computed(
    () => this.group() === 'folder' && !!this.libraryId() && this.folders().length > 0
  );
  protected readonly showPublisherRoot = computed(
    () =>
      this.group() === 'publisher' &&
      this.publishers().length === 0 &&
      !this.emptyPublisher() &&
      this.publishersList().length > 0
  );
  protected readonly showPublisherBreadcrumbs = computed(
    () =>
      this.group() === 'publisher' &&
      (this.emptyPublisher() || this.publishers().length > 0)
  );
  protected readonly activePublisherName = computed(() => this.publishers()[0] ?? '');

  /** Ключ локализации профиля парсера — общий с формой библиотеки в админке. */
  protected profileLabelKey(profile: string | undefined): string {
    if (profile === 'comic_vine') {
      return 'admin.libraries.profile.comicVine';
    }
    return profile ? `admin.libraries.profile.${profile}` : '';
  }

  protected openLibrary(libraryId: string | undefined): void {
    if (libraryId) {
      this.navigate.emit({ libraryId, folder: '', page: 1 });
    }
  }

  protected openFolder(path: string | undefined): void {
    if (path !== undefined) {
      this.navigate.emit({ folder: path, page: 1 });
    }
  }

  protected openPublisher(item: catalog_ComicPublisherFacet): void {
    const name = item.name ?? '';
    this.navigate.emit({
      publishers: name ? [name] : [],
      emptyPublisher: !name,
      page: 1
    });
  }
}
