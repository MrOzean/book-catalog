import { UpperCasePipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, effect, inject, input, signal } from '@angular/core';
import { Router, RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { GenreDictionary } from '@app/services/genres/genre-dictionary';
import { internalReturnTo } from '@app/services/navigation/return-url';
import { Cover } from '@app/ui/cover/cover';

/**
 * Раскладка карточки: grid — вертикальная плитка, list — широкая строка
 * списка, compact — компактная строка с маленькой обложкой и аннотацией.
 */
export type PublicationCardLayout = 'grid' | 'list' | 'compact';

@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-publication-card',
  imports: [RouterLink, UpperCasePipe, TranslocoPipe, Cover],
  templateUrl: './publication-card.html',
  styleUrl: './publication-card.scss'
})
export class PublicationCard {
  readonly publication = input.required<catalog_Publication>();
  readonly layout = input<PublicationCardLayout>('grid');

  private readonly genres = inject(GenreDictionary);
  private readonly router = inject(Router);

  /** Источник перехода для кнопки «Назад» на странице публикации. */
  protected returnQueryParams(): Record<string, string> {
    const returnTo = internalReturnTo(this.router.url);
    return returnTo ? { returnTo } : {};
  }

  /** Обложка ответила 410 Gone: файл пропал с диска позже индексации. */
  protected readonly fileGone = signal(false);

  protected readonly missing = computed(
    () => this.fileGone() || this.publication().file?.availability === 'missing'
  );

  private lastFileId?: string;

  constructor() {
    // Сбрасываем признак только при смене самого файла: при обновлении
    // списка bc-cover не перезапрашивает обложку с тем же fileId и
    // повторного 410 не будет.
    effect(() => {
      const fileId = this.publication().file?.id;
      if (fileId !== this.lastFileId) {
        this.lastFileId = fileId;
        this.fileGone.set(false);
      }
    });
  }

  protected readonly authorsLine = computed(() => {
    const authors = this.publication().authors ?? [];
    return authors.map((author) => author.name).filter(Boolean).join(', ');
  });

  /** Жанры человеческими названиями (справочник i18n); в grid-раскладке не показываются. */
  protected readonly genresLine = computed(() =>
    (this.publication().genres ?? []).map((code) => this.genres.name(code)).join(' · ')
  );

  protected readonly initials = computed(() => {
    const title = this.publication().title ?? '';
    const words = title.split(/\s+/).filter(Boolean).slice(0, 2);
    return words.map((word) => word[0]?.toUpperCase() ?? '').join('') || '?';
  });
}
