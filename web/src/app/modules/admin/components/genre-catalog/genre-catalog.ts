import { ChangeDetectionStrategy, Component, computed, inject, signal } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { firstValueFrom } from 'rxjs';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCollapseModule } from 'ng-zorro-antd/collapse';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputDirective } from 'ng-zorro-antd/input';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzPopconfirmDirective } from 'ng-zorro-antd/popconfirm';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import type { genres_AdminGroup } from '@app/api/generated/models/genres_AdminGroup';
import type { genres_GenreRecord } from '@app/api/generated/models/genres_GenreRecord';
import { GenresService } from '@app/api/generated/services/GenresService';
import { NetworkStatus } from '@app/services/network-status.service';
import { Input } from '@app/ui/input/input';
import { Select } from '@app/ui/select/select';

import { GenresAdminStore } from '../../pages/genres/genres-admin-store';
import {
  NameRow,
  describeGenreError,
  localizedName,
  nameRows,
  namesFromRows,
  removedNameLangs
} from '../../pages/genres/genre-admin-utils';

interface GroupForm {
  id: string;
  order: number;
  names: NameRow[];
}

interface GenreForm {
  id: string;
  groupId: string;
  order: number;
  names: NameRow[];
}

/** Вкладка «Справочник»: группы и жанры, создание/редактирование/удаление. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-genre-catalog',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzCollapseModule,
    NzDrawerModule,
    NzEmptyComponent,
    NzIconDirective,
    NzInputDirective,
    NzOptionComponent,
    NzPopconfirmDirective,
    NzSelectComponent,
    NzSpinComponent,
    NzTagComponent,
    Input,
    Select
  ],
  templateUrl: './genre-catalog.html',
  styleUrl: './genre-catalog.scss'
})
export class GenreCatalog {
  private readonly service = inject(GenresService);
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);
  private readonly network = inject(NetworkStatus);
  protected readonly store = inject(GenresAdminStore);

  protected readonly online = this.network.online;
  private readonly language = toSignal(this.transloco.langChanges$, {
    initialValue: this.transloco.getActiveLang()
  });

  protected readonly query = signal('');
  protected readonly remapping = signal(false);
  protected readonly busyIds = signal<ReadonlySet<string>>(new Set());
  /** Раскрытые группы: по умолчанию все свёрнуты, чтобы не рендерить 275 жанров сразу. */
  protected readonly expandedGroups = signal<ReadonlySet<string>>(new Set());

  protected readonly filteredGroups = computed(() => {
    const needle = normalize(this.query());
    const groups = this.store.groups();
    if (!needle) {
      return groups;
    }
    const result: genres_AdminGroup[] = [];
    for (const group of groups) {
      const groupMatches = matchesGroup(group, needle);
      const genres = (group.genres ?? []).filter((genre) => matchesGenre(genre, needle));
      if (groupMatches || genres.length > 0) {
        result.push(groupMatches ? group : { ...group, genres });
      }
    }
    return result;
  });

  protected readonly totalGroups = computed(() => this.store.groups().length);
  protected readonly totalGenres = computed(() => this.store.genres().length);

  protected readonly groupDrawerOpen = signal(false);
  protected readonly editingGroupId = signal<string | null>(null);
  protected readonly groupSaving = signal(false);
  protected readonly groupError = signal('');
  protected groupForm: GroupForm = { id: '', order: 0, names: [] };
  private groupOriginalNames: Record<string, string> = {};

  protected readonly genreDrawerOpen = signal(false);
  protected readonly editingGenreId = signal<string | null>(null);
  protected readonly genreSaving = signal(false);
  protected readonly genreError = signal('');
  protected genreForm: GenreForm = { id: '', groupId: '', order: 0, names: [] };
  private genreOriginalNames: Record<string, string> = {};

  protected groupName(group: genres_AdminGroup): string {
    return localizedName(group.names, this.language(), group.id ?? '');
  }

  protected genreName(genre: genres_GenreRecord): string {
    return localizedName(genre.names, this.language(), genre.id ?? '');
  }

  protected isBusy(key: string): boolean {
    return this.busyIds().has(key);
  }

  protected isGroupExpanded(group: genres_AdminGroup): boolean {
    if (this.query().trim().length > 0) {
      return true;
    }
    return group.id !== undefined && this.expandedGroups().has(group.id);
  }

  protected onGroupActiveChange(group: genres_AdminGroup, active: boolean): void {
    if (this.query().trim().length > 0) {
      return;
    }
    this.setGroupExpanded(group.id, active);
  }

  protected setGroupExpanded(groupId: string | undefined, expanded: boolean): void {
    if (!groupId) {
      return;
    }
    this.expandedGroups.update((set) => {
      const next = new Set(set);
      if (expanded) {
        next.add(groupId);
      } else {
        next.delete(groupId);
      }
      return next;
    });
  }

  protected openCreateGroup(): void {
    if (!this.online()) {
      return;
    }
    const maxOrder = Math.max(0, ...this.store.groups().map((group) => group.order ?? 0));
    this.groupForm = {
      id: '',
      order: maxOrder + 1,
      names: nameRows(undefined, this.store.languages())
    };
    this.groupOriginalNames = {};
    this.editingGroupId.set(null);
    this.groupError.set('');
    this.groupDrawerOpen.set(true);
  }

  protected openEditGroup(group: genres_AdminGroup): void {
    if (!this.online() || !group.id) {
      return;
    }
    this.groupForm = {
      id: group.id,
      order: group.order ?? 0,
      names: nameRows(group.names, this.store.languages())
    };
    this.groupOriginalNames = { ...(group.names ?? {}) };
    this.editingGroupId.set(group.id);
    this.groupError.set('');
    this.groupDrawerOpen.set(true);
  }

  protected closeGroupDrawer(): void {
    if (!this.groupSaving()) {
      this.groupDrawerOpen.set(false);
    }
  }

  protected addGroupNameRow(): void {
    this.groupForm.names = [...this.groupForm.names, { lang: '', value: '' }];
  }

  protected removeGroupNameRow(index: number): void {
    this.groupForm.names = this.groupForm.names.filter((_, i) => i !== index);
  }

  protected canSaveGroup(): boolean {
    const names = namesFromRows(this.groupForm.names);
    return (
      this.online() &&
      (this.editingGroupId() !== null || this.groupForm.id.trim().length > 0) &&
      Object.keys(names).length > 0
    );
  }

  protected async saveGroup(): Promise<void> {
    if (!this.canSaveGroup() || this.groupSaving()) {
      return;
    }
    this.groupSaving.set(true);
    this.groupError.set('');
    const names = namesFromRows(this.groupForm.names);
    const order = Number(this.groupForm.order) || 0;
    try {
      const editing = this.editingGroupId();
      if (editing) {
        const removeNames = removedNameLangs(this.groupOriginalNames, names);
        await firstValueFrom(
          this.service.patchApiV1GenresGroups({
            request: { id: editing, order, names, ...(removeNames.length ? { removeNames } : {}) }
          })
        );
      } else {
        await firstValueFrom(
          this.service.postApiV1GenresGroups({
            request: {
              id: this.groupForm.id.trim(),
              order,
              names
            }
          })
        );
      }
      this.groupDrawerOpen.set(false);
      this.message.success(this.transloco.translate('admin.genres.groupSaved'));
      this.store.afterMutation();
    } catch (err: unknown) {
      this.groupError.set(
        describeGenreError(err, this.transloco.translate('admin.genres.groupSaveFailed'))
      );
    } finally {
      this.groupSaving.set(false);
    }
  }

  protected async deleteGroup(group: genres_AdminGroup): Promise<void> {
    if (!group.id || !this.online() || this.isBusy(`group:${group.id}`)) {
      return;
    }
    const key = `group:${group.id}`;
    this.markBusy(key, true);
    try {
      await firstValueFrom(this.service.postApiV1GenresGroupsDelete({ request: { id: group.id } }));
      this.message.success(this.transloco.translate('admin.genres.groupDeleted'));
      this.store.afterMutation();
    } catch (err: unknown) {
      this.message.error(
        describeGenreError(err, this.transloco.translate('admin.genres.groupDeleteFailed'))
      );
    } finally {
      this.markBusy(key, false);
    }
  }

  protected openCreateGenre(groupId?: string): void {
    if (!this.online()) {
      return;
    }
    const groups = this.store.groups();
    const preferredGroup =
      groupId ?? groups.find((group) => group.id)?.id ?? '';
    this.setGroupExpanded(preferredGroup, true);
    const group = groups.find((item) => item.id === preferredGroup);
    const maxOrder = Math.max(0, ...(group?.genres ?? []).map((genre) => genre.order ?? 0));
    this.genreForm = {
      id: '',
      groupId: preferredGroup,
      order: maxOrder + 1,
      names: nameRows(undefined, this.store.languages())
    };
    this.genreOriginalNames = {};
    this.editingGenreId.set(null);
    this.genreError.set('');
    this.genreDrawerOpen.set(true);
  }

  protected openEditGenre(group: genres_AdminGroup, genre: genres_GenreRecord): void {
    if (!this.online() || !genre.id) {
      return;
    }
    this.genreForm = {
      id: genre.id,
      groupId: genre.groupId ?? group.id ?? '',
      order: genre.order ?? 0,
      names: nameRows(genre.names, this.store.languages())
    };
    this.genreOriginalNames = { ...(genre.names ?? {}) };
    this.editingGenreId.set(genre.id);
    this.genreError.set('');
    this.genreDrawerOpen.set(true);
  }

  protected closeGenreDrawer(): void {
    if (!this.genreSaving()) {
      this.genreDrawerOpen.set(false);
    }
  }

  protected addGenreNameRow(): void {
    this.genreForm.names = [...this.genreForm.names, { lang: '', value: '' }];
  }

  protected removeGenreNameRow(index: number): void {
    this.genreForm.names = this.genreForm.names.filter((_, i) => i !== index);
  }

  protected canSaveGenre(): boolean {
    const names = namesFromRows(this.genreForm.names);
    return (
      this.online() &&
      this.genreForm.groupId.trim().length > 0 &&
      (this.editingGenreId() !== null || this.genreForm.id.trim().length > 0) &&
      Object.keys(names).length > 0
    );
  }

  protected async saveGenre(): Promise<void> {
    if (!this.canSaveGenre() || this.genreSaving()) {
      return;
    }
    this.genreSaving.set(true);
    this.genreError.set('');
    const names = namesFromRows(this.genreForm.names);
    const order = Number(this.genreForm.order) || 0;
    try {
      const editing = this.editingGenreId();
      if (editing) {
        const removeNames = removedNameLangs(this.genreOriginalNames, names);
        await firstValueFrom(
          this.service.patchApiV1Genres({
            request: {
              id: editing,
              groupId: this.genreForm.groupId.trim(),
              order,
              names,
              ...(removeNames.length ? { removeNames } : {})
            }
          })
        );
      } else {
        await firstValueFrom(
          this.service.postApiV1Genres({
            request: {
              id: this.genreForm.id.trim(),
              groupId: this.genreForm.groupId.trim(),
              order,
              names
            }
          })
        );
      }
      this.genreDrawerOpen.set(false);
      this.message.success(this.transloco.translate('admin.genres.genreSaved'));
      this.store.afterMutation();
    } catch (err: unknown) {
      this.genreError.set(
        describeGenreError(err, this.transloco.translate('admin.genres.genreSaveFailed'))
      );
    } finally {
      this.genreSaving.set(false);
    }
  }

  protected async deleteGenre(genre: genres_GenreRecord): Promise<void> {
    if (!genre.id || !this.online() || this.isBusy(`genre:${genre.id}`)) {
      return;
    }
    const key = `genre:${genre.id}`;
    this.markBusy(key, true);
    try {
      await firstValueFrom(this.service.postApiV1GenresDelete({ request: { id: genre.id } }));
      this.message.success(this.transloco.translate('admin.genres.genreDeleted'));
      this.store.afterMutation();
    } catch (err: unknown) {
      this.message.error(
        describeGenreError(err, this.transloco.translate('admin.genres.genreDeleteFailed'))
      );
    } finally {
      this.markBusy(key, false);
    }
  }

  protected async remapAll(): Promise<void> {
    if (!this.online() || this.remapping()) {
      return;
    }
    this.remapping.set(true);
    try {
      await firstValueFrom(this.service.postApiV1GenresRemap({ request: {} }));
      this.message.success(this.transloco.translate('admin.genres.remapQueued'));
    } catch (err: unknown) {
      this.message.error(
        describeGenreError(err, this.transloco.translate('admin.genres.remapFailed'))
      );
    } finally {
      this.remapping.set(false);
    }
  }

  private markBusy(key: string, busy: boolean): void {
    this.busyIds.update((set) => {
      const next = new Set(set);
      if (busy) {
        next.add(key);
      } else {
        next.delete(key);
      }
      return next;
    });
  }
}

function normalize(value: string): string {
  return value.trim().toLowerCase().replaceAll('ё', 'е');
}

function matchesText(values: (string | undefined)[], needle: string): boolean {
  return values.some((value) => value && normalize(value).includes(needle));
}

function matchesGroup(group: genres_AdminGroup, needle: string): boolean {
  return matchesText([group.id, ...Object.values(group.names ?? {})], needle);
}

function matchesGenre(genre: genres_GenreRecord, needle: string): boolean {
  return matchesText([genre.id, genre.groupId, ...Object.values(genre.names ?? {})], needle);
}
