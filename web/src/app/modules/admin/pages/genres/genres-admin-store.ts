import { Injectable, computed, inject, signal } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';

import { TranslocoService } from '@jsverse/transloco';

import type { genres_AdminCatalog } from '@app/api/generated/models/genres_AdminCatalog';
import type { genres_AdminGroup } from '@app/api/generated/models/genres_AdminGroup';
import type { genres_GenreRecord } from '@app/api/generated/models/genres_GenreRecord';
import { GenresService } from '@app/api/generated/services/GenresService';
import { GenreDictionary } from '@app/services/genres/genre-dictionary';
import { NetworkStatus } from '@app/services/network-status.service';

import { localizedName } from './genre-admin-utils';

export interface GenrePickerOption {
  id: string;
  label: string;
  group: string;
}

export interface GroupOption {
  id: string;
  label: string;
}

/**
 * Общее состояние админской страницы жанров: полный справочник с order/origin
 * (`GET /api/v1/genres/manage`) для вкладок и пикера жанров. Живёт в
 * providers AdminGenresPage — вкладки и дочерние компоненты делят один кэш.
 */
@Injectable()
export class GenresAdminStore {
  private readonly genresService = inject(GenresService);
  private readonly dictionary = inject(GenreDictionary);
  private readonly network = inject(NetworkStatus);
  private readonly transloco = inject(TranslocoService);

  private readonly language = toSignal(this.transloco.langChanges$, {
    initialValue: this.transloco.getActiveLang()
  });

  readonly catalog = signal<genres_AdminCatalog | null>(null);
  readonly loading = signal(false);
  readonly error = signal(false);

  private loaded = false;

  readonly languages = computed(() => this.catalog()?.languages ?? []);
  readonly groups = computed<genres_AdminGroup[]>(() => this.catalog()?.groups ?? []);
  readonly genres = computed<genres_GenreRecord[]>(() =>
    this.groups().flatMap((group) => group.genres ?? [])
  );

  readonly groupOptions = computed<GroupOption[]>(() => {
    const language = this.language();
    return this.groups().map((group) => ({
      id: group.id ?? '',
      label: localizedName(group.names, language, group.id ?? '')
    }));
  });

  readonly genreOptions = computed<GenrePickerOption[]>(() => {
    const language = this.language();
    return this.groups().flatMap((group) => {
      const groupLabel = localizedName(group.names, language, group.id ?? '');
      return (group.genres ?? []).map((genre) => ({
        id: genre.id ?? '',
        label: localizedName(genre.names, language, genre.id ?? ''),
        group: groupLabel
      }));
    });
  });

  readonly genreLabels = computed(() => {
    const language = this.language();
    const map = new Map<string, string>();
    for (const group of this.groups()) {
      for (const genre of group.genres ?? []) {
        if (genre.id) {
          map.set(genre.id, localizedName(genre.names, language, genre.id));
        }
      }
    }
    return map;
  });

  /** Загружает админский справочник (однократно, если force=false). */
  load(force = false): void {
    if (!this.network.online()) {
      this.loading.set(false);
      return;
    }
    if (this.loading() || (this.loaded && !force)) {
      return;
    }
    this.loading.set(true);
    this.error.set(false);
    this.genresService.getApiV1GenresManage().subscribe({
      next: (catalog) => {
        this.catalog.set(catalog);
        this.loaded = true;
        this.loading.set(false);
      },
      error: () => {
        this.error.set(true);
        this.loading.set(false);
      }
    });
  }

  /** Принудительно перечитывает справочник после мутации. */
  reload(): void {
    this.loaded = false;
    this.load(true);
  }

  /** После правки справочника обновляет и админский каталог, и публичный справочник UI. */
  afterMutation(): void {
    this.reload();
    void this.dictionary.refresh();
  }

  genreLabel(id: string | undefined): string {
    if (!id) {
      return '';
    }
    return this.genreLabels().get(id) ?? id;
  }
}
