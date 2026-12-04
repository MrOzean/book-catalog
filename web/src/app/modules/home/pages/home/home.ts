import { ChangeDetectionStrategy, Component, effect, inject, signal } from '@angular/core';
import { RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCardComponent } from 'ng-zorro-antd/card';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzProgressComponent } from 'ng-zorro-antd/progress';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import { LibrariesService } from '@app/api/generated/services/LibrariesService';
import { SearchService } from '@app/api/generated/services/SearchService';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import type { httpserver_ReadingContinueItem } from '@app/api/generated/models/httpserver_ReadingContinueItem';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { readerLink } from '@app/modules/reader/readable-formats';
import { Cover } from '@app/ui/cover/cover';
import { PublicationCard } from '@app/ui/publication-card/publication-card';

const RECENT_PAGE_SIZE = 12;
const CONTINUE_PAGE_SIZE = 12;

/**
 * Главная — дашборд: свежие поступления каталога (тот же поисковый API,
 * сортировка по дате добавления) и компактный список библиотек.
 */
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
    NzProgressComponent,
    NzSpinComponent,
    NzTagComponent,
    Cover,
    PublicationCard
  ],
  templateUrl: './home.html',
  styleUrl: './home.scss'
})
export class HomePage {
  private readonly librariesService = inject(LibrariesService);
  private readonly searchService = inject(SearchService);
  private readonly reading = inject(ReadingStateService);

  protected readonly libraries = signal<catalog_Library[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);

  protected readonly recent = signal<catalog_Publication[]>([]);
  protected readonly recentLoading = signal(true);
  protected readonly recentError = signal(false);

  /** «Продолжить чтение»: видно только пользователю (включая open mode). */
  protected readonly readingEnabled = this.reading.enabled;
  protected readonly continueItems = signal<httpserver_ReadingContinueItem[]>([]);
  protected readonly continueLoading = signal(true);
  protected readonly continueError = signal(false);

  constructor() {
    this.loadLibraries();
    this.loadRecent();
    // Сессия загружается после конструктора — реагируем на появление
    // пользователя; для гостя секция так и останется скрытой.
    effect(() => {
      if (this.reading.enabled()) {
        this.loadContinue();
      }
    });
  }

  /** «Продолжить чтение»: свежие начатые книги; элементы без карточки (книга исчезла из каталога) пропускаем. */
  protected loadContinue(): void {
    this.continueLoading.set(true);
    this.continueError.set(false);
    this.reading.continueReading(1, CONTINUE_PAGE_SIZE).subscribe({
      next: (response) => {
        this.continueItems.set((response.items ?? []).filter((item) => item.publication));
        this.continueLoading.set(false);
      },
      error: () => {
        this.continueError.set(true);
        this.continueLoading.set(false);
      }
    });
  }

  /** Ссылка на читалку для элемента «Продолжить чтение»; null — формат не читается в браузере. */
  protected continueLink(item: httpserver_ReadingContinueItem): { commands: string[]; queryParams: Record<string, string> } | null {
    return readerLink(item.progress?.fileId, item.progress?.format, item.publication?.id);
  }

  /** Прогресс элемента «Продолжить чтение» в процентах. */
  protected continuePercent(item: httpserver_ReadingContinueItem): number {
    return Math.round((item.progress?.fraction ?? 0) * 100);
  }

  protected loadLibraries(): void {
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

  /** Свежие поступления: первые N публикаций по дате добавления в каталог. */
  protected loadRecent(): void {
    this.recentLoading.set(true);
    this.recentError.set(false);
    this.searchService
      .getApiV1SearchPublications({
        page: 1,
        pageSize: RECENT_PAGE_SIZE,
        sort: 'createdAt',
        order: 'desc'
      })
      .subscribe({
        next: (page) => {
          this.recent.set(page.items ?? []);
          this.recentLoading.set(false);
        },
        error: () => {
          this.recentError.set(true);
          this.recentLoading.set(false);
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
