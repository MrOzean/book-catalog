import { UpperCasePipe } from '@angular/common';
import { Component, computed, input, signal } from '@angular/core';
import { RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { coverUrl } from '@app/services/format';

@Component({
  selector: 'app-publication-card',
  imports: [RouterLink, UpperCasePipe, TranslocoPipe],
  templateUrl: './publication-card.html',
  styleUrl: './publication-card.scss'
})
export class PublicationCard {
  readonly publication = input.required<catalog_Publication>();

  protected readonly coverFailed = signal(false);

  protected readonly cover = computed(() =>
    this.coverFailed() ? null : coverUrl(this.publication().file?.id)
  );

  /** API отдаёт 204 без тела, когда обложки нет: показываем плейсхолдер. */
  protected onCoverLoad(event: Event): void {
    if (!(event.target as HTMLImageElement).naturalWidth) {
      this.coverFailed.set(true);
    }
  }

  protected readonly authorsLine = computed(() => {
    const authors = this.publication().authors ?? [];
    return authors.map((author) => author.name).filter(Boolean).join(', ');
  });

  protected readonly initials = computed(() => {
    const title = this.publication().title ?? '';
    const words = title.split(/\s+/).filter(Boolean).slice(0, 2);
    return words.map((word) => word[0]?.toUpperCase() ?? '').join('') || '?';
  });
}
