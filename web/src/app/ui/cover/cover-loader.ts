import { HttpClient } from '@angular/common/http';
import { inject, Injectable } from '@angular/core';
import { Observable, Subscriber, Subscription } from 'rxjs';

import { CoverCache } from './cover-cache';

interface CoverTask {
  url: string;
  subscriber: Subscriber<Blob>;
  inner: Subscription | null;
  started: boolean;
}

/**
 * Загрузчик обложек с ограничением параллелизма.
 *
 * Браузер держит максимум 6 соединений на origin (HTTP/1.1), и сетка из
 * десятков обложек забивает весь пул: запрос списка публикаций при
 * перелистывании ждёт, пока докачаются картинки. Оставляем часть
 * соединений API-запросам, лишние загрузки встают в очередь.
 *
 * Отписка отменяет активный запрос либо вычёркивает ожидающий из очереди.
 * cancelPending() гасит всё разом: карточки прежней страницы каталога живут,
 * пока грузятся новые данные, и без этого их обложки докачивались бы впустую.
 */
@Injectable({ providedIn: 'root' })
export class CoverLoader {
  private readonly http = inject(HttpClient);
  private readonly cache = inject(CoverCache);

  private readonly maxConcurrent = 4;
  private active = 0;
  private readonly queue: CoverTask[] = [];
  private readonly running = new Set<CoverTask>();

  load(url: string): Observable<Blob> {
    return new Observable<Blob>((subscriber) => {
      const task: CoverTask = { url, subscriber, inner: null, started: false };
      if (this.active < this.maxConcurrent) {
        this.start(task);
      } else {
        this.queue.push(task);
      }

      // Teardown вызывается и при complete/error, и при отписке —
      // слот освобождается во всех случаях.
      return () => {
        this.running.delete(task);
        if (task.started) {
          task.inner?.unsubscribe();
          this.active--;
          this.pump();
        } else {
          const index = this.queue.indexOf(task);
          if (index >= 0) {
            this.queue.splice(index, 1);
          }
        }
      };
    });
  }

  /**
   * Отменяет все активные и ожидающие загрузки. Подписчики получают complete
   * без значения — компонент показывает плейсхолдер и ждёт уничтожения либо
   * смены fileId (повторный запуск — только через новый load).
   */
  cancelPending(): void {
    for (const task of this.queue.splice(0)) {
      task.subscriber.complete();
    }
    for (const task of [...this.running]) {
      task.subscriber.complete();
    }
  }

  private start(task: CoverTask): void {
    task.started = true;
    this.active++;
    this.running.add(task);
    task.inner = this.http.get(task.url, { responseType: 'blob' }).subscribe({
      next: (blob) => {
        if (blob?.size > 0) {
          void this.cache.put(task.url, blob);
        }
        task.subscriber.next(blob);
        task.subscriber.complete();
      },
      error: (error) => task.subscriber.error(error)
    });
  }

  private pump(): void {
    const task = this.queue.shift();
    if (task) {
      this.start(task);
    }
  }
}
