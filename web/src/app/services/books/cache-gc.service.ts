import { Injectable, inject } from '@angular/core';

import { ReaderPositionService } from '@app/services/reading/reader-position';
import { DownloadManager, type DownloadDoc } from './download-manager.service';
import {
  StoragePolicyService,
  autoCacheLimitBytes,
  evictionGraceMs,
} from './storage-policy';

/**
 * Вытеснение авто-кэша по политике хранения. Оркестратор: решает, что можно
 * вытеснить, DownloadManager выполняет удаление. Стоит между DownloadManager
 * и данными чтения, чтобы не было зависимости books → reading у файлового
 * слоя.
 *
 * Правила:
 * - вытесняются только `origin='auto'` в состоянии ready; явные загрузки
 *   («Сохранить на этом устройстве») неприкосновенны;
 * - grace-период: элемент моложе N дней с последнего открытия не трогаем
 *   (только что прочитанный комикс не улетает повторно на скачивание);
 * - приоритет: прочитанные авто-комиксы первыми (fraction ≥ 0.98 по
 *   локальным позициям), затем всё остальное по LRU (lastAccessedAt);
 * - файл, открытый в читалке прямо сейчас, никогда не вытесняется;
 * - лимиты вида мягкие: свежий авто-кэш может временно жить сверх лимита.
 */
@Injectable({ providedIn: 'root' })
export class CacheGc {
  private readonly downloads = inject(DownloadManager);
  private readonly positions = inject(ReaderPositionService);
  private readonly policyService = inject(StoragePolicyService);

  constructor() {
    // Хук жизненного цикла: DownloadManager не знает о политике хранения,
    // CacheGc подписывается на события «перед стартом передачи».
    this.downloads.onBeforeTransfer((neededBytes, kind) =>
      this.beforeTransfer(neededBytes, kind),
    );
  }

  /** Перед загрузкой: освободить место под файл и ужать авто-кэш вида до лимита. */
  async beforeTransfer(neededBytes: number, kind: DownloadDoc['kind']): Promise<void> {
    if (neededBytes > 0) {
      await this.evictBytes(neededBytes);
    }
    await this.enforceLimit(kind);
  }

  /**
   * Проверка «влезет ли файл» для предзагрузки: вытесняем что можно, затем
   * смотрим квоту. false — предзагрузку пропускаем (не выкидываем свежий
   * кэш ради неё).
   */
  async canAccommodate(bytes: number): Promise<boolean> {
    if (bytes <= 0) {
      return true;
    }
    await this.evictBytes(bytes);
    const info = await this.downloads.storageInfo();
    if (info.quota <= 0) {
      // Квота неизвестна — не мешаем предзагрузке.
      return true;
    }
    return info.quota - info.usage >= bytes;
  }

  /** Освобождает минимум bytes байт вытесняемого авто-кэша (любого вида). */
  async evictBytes(bytes: number): Promise<void> {
    if (bytes <= 0) {
      return;
    }
    const candidates = await this.candidates();
    let freed = 0;
    for (const candidate of candidates) {
      if (freed >= bytes) {
        break;
      }
      await this.downloads.evict(candidate.id);
      freed += candidate.bytesTotal;
    }
  }

  /** Ужимает авто-кэш вида до лимита политики (мягко, с учётом grace). */
  async enforceLimit(kind: DownloadDoc['kind']): Promise<void> {
    const policy = this.policyService.snapshot();
    const limit = autoCacheLimitBytes(policy, kind);
    if (limit <= 0) {
      return;
    }
    const autos = this.downloads
      .items()
      .filter((item) => item.origin === 'auto' && item.kind === kind && item.state === 'ready');
    let total = autos.reduce((sum, item) => sum + item.bytesTotal, 0);
    if (total <= limit) {
      return;
    }
    const candidates = await this.candidates(kind);
    for (const candidate of candidates) {
      if (total <= limit) {
        break;
      }
      await this.downloads.evict(candidate.id);
      total -= candidate.bytesTotal;
    }
  }

  /**
   * Вытесняемые кандидаты в порядке приоритета: прочитанные авто-комиксы,
   * затем остальное по LRU. При фильтре kind — только этот вид (для
   * лимитов); для освобождения места kind не ограничивает.
   */
  private async candidates(kind?: DownloadDoc['kind']): Promise<DownloadDoc[]> {
    const policy = this.policyService.snapshot();
    const grace = evictionGraceMs(policy);
    const now = Date.now();
    const autos = this.downloads
      .items()
      .filter(
        (item) =>
          item.origin === 'auto' &&
          item.state === 'ready' &&
          (!kind || item.kind === kind) &&
          !this.isCurrent(item),
      );
    const evictable: DownloadDoc[] = [];
    for (const item of autos) {
      const accessedAt = item.lastAccessedAt ?? item.updatedAt;
      const age = now - new Date(accessedAt).getTime();
      if (age >= grace) {
        evictable.push(item);
      }
    }
    const readFlags = await Promise.all(evictable.map((item) => this.isRead(item)));
    const read: DownloadDoc[] = [];
    const unread: DownloadDoc[] = [];
    evictable.forEach((item, index) => {
      (readFlags[index] && item.kind === 'comics' ? read : unread).push(item);
    });
    const byLru = (a: DownloadDoc, b: DownloadDoc) =>
      (a.lastAccessedAt ?? a.updatedAt).localeCompare(b.lastAccessedAt ?? b.updatedAt);
    read.sort(byLru);
    unread.sort(byLru);
    return [...read, ...unread];
  }

  private isCurrent(item: DownloadDoc): boolean {
    return this.downloads.isCurrent(item.fileId);
  }

  /** Прочитанность по локальным позициям — работает офлайн. */
  private async isRead(item: DownloadDoc): Promise<boolean> {
    const position = await this.positions.positionOf(item.fileId);
    return position !== null && position.fraction >= 0.98;
  }
}
