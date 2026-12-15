import { HttpErrorResponse } from '@angular/common/http';
import {
  ChangeDetectionStrategy,
  booleanAttribute,
  Component,
  DestroyRef,
  effect,
  ElementRef,
  inject,
  input,
  output,
  signal
} from '@angular/core';

import { NzSpinComponent } from 'ng-zorro-antd/spin';

import { coverUrl } from '@app/services/format';
import { NetworkStatus } from '@app/services/network-status.service';
import { CoverCache } from './cover-cache';
import { CoverLoader } from './cover-loader';

/**
 * Обложка публикации, загружаемая через HttpClient (а не <img src>):
 * запрос отменяется при уничтожении компонента (уход со страницы),
 * у <img> браузер продолжал бы качать. Параллелизм загрузок ограничен
 * CoverLoader'ом, чтобы обложки не забивали пул соединений браузера.
 * Ответ — blob → object URL, который освобождается при смене fileId
 * и уничтожении.
 *
 * По умолчанию загрузка стартует только при появлении в viewport
 * (IntersectionObserver, замена нативного loading="lazy"); без него —
 * сразу. `eager` отключает ожидание видимости (детальные страницы).
 *
 * Пока идёт загрузка — спиннер; если обложки нет (204 от API, ошибка)
 * или компонент ещё вне viewport — проецируется плейсхолдер из ng-content.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-cover',
  imports: [NzSpinComponent],
  templateUrl: './cover.html',
  styleUrl: './cover.scss'
})
export class Cover {
  private readonly loader = inject(CoverLoader);
  private readonly cache = inject(CoverCache);
  private readonly network = inject(NetworkStatus);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly destroyRef = inject(DestroyRef);

  readonly fileId = input<string | undefined>(undefined);
  readonly alt = input('');
  readonly eager = input(false, { transform: booleanAttribute });
  /** API ответил 410 Gone: файл недоступен на диске. */
  readonly gone = output<void>();

  protected readonly src = signal<string | null>(null);
  protected readonly loading = signal(false);
  private readonly visible = signal(false);

  private objectUrl: string | null = null;
  /** URL, для которого создан текущий objectUrl (чтобы не отзывать его при offline). */
  private loadedUrl: string | null = null;

  constructor() {
    effect((onCleanup) => {
      if (this.eager() || typeof IntersectionObserver !== 'function') {
        this.visible.set(true);
        return;
      }
      const observer = new IntersectionObserver(
        (entries) => {
          if (entries.some((entry) => entry.isIntersecting)) {
            observer.disconnect();
            this.visible.set(true);
          }
        },
        { rootMargin: '300px' }
      );
      observer.observe(this.host.nativeElement);
      onCleanup(() => observer.disconnect());
    });

    effect((onCleanup) => {
      const url = coverUrl(this.fileId());
      const visible = this.visible();
      const online = this.network.online();
      if (!url) {
        this.reset();
        return;
      }
      if (url !== this.loadedUrl) {
        this.reset();
      }
      // Офлайн сеть не дёргаем, но уже загруженную обложку (object URL живёт
      // в памяти вкладки) оставляем, а для новой смотрим локальный кэш.
      if (!visible || this.loadedUrl === url) {
        return;
      }
      if (!online) {
        let cancelled = false;
        void this.cache.get(url).then((blob) => {
          if (cancelled || !blob?.size || typeof URL.createObjectURL !== 'function') {
            return;
          }
          this.objectUrl = URL.createObjectURL(blob);
          this.loadedUrl = url;
          this.src.set(this.objectUrl);
        });
        onCleanup(() => {
          cancelled = true;
        });
        return;
      }
      this.loading.set(true);
      // Отписка (смена fileId, уничтожение) отменяет HTTP-запрос.
      const subscription = this.loader.load(url).subscribe({
        next: (blob) => {
          this.loading.set(false);
          // API отвечает 204 без тела, когда обложки нет.
          if (!blob || blob.size === 0 || typeof URL.createObjectURL !== 'function') {
            return;
          }
          this.objectUrl = URL.createObjectURL(blob);
          this.loadedUrl = url;
          this.src.set(this.objectUrl);
        },
        // Ошибка (404/сеть) — остаётся плейсхолдер; 410 дополнительно
        // сообщаем наверх: файл пропал, это не временный сбой.
        error: (error) => {
          this.loading.set(false);
          this.reset();
          if (error instanceof HttpErrorResponse && error.status === 410) {
            this.gone.emit();
          }
        },
        // complete без значения — отмена через CoverLoader.cancelPending
        // (страница каталога загружает новые данные): гасим спиннер.
        complete: () => this.loading.set(false)
      });
      onCleanup(() => {
        this.loading.set(false);
        subscription.unsubscribe();
      });
    });

    this.destroyRef.onDestroy(() => this.revokeObjectUrl());
  }

  protected onError(): void {
    this.reset();
  }

  private reset(): void {
    this.revokeObjectUrl();
    this.loadedUrl = null;
    this.src.set(null);
  }

  private revokeObjectUrl(): void {
    if (this.objectUrl) {
      URL.revokeObjectURL(this.objectUrl);
      this.objectUrl = null;
    }
  }
}
