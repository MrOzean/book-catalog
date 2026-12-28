import { Injectable, computed, inject } from '@angular/core';
import { Observable, firstValueFrom } from 'rxjs';

import { ReadingService } from '@app/api/generated/services/ReadingService';
import type { httpserver_ReadingAnnotationListResponse } from '@app/api/generated/models/httpserver_ReadingAnnotationListResponse';
import type { httpserver_ReadingContinueResponse } from '@app/api/generated/models/httpserver_ReadingContinueResponse';
import type { httpserver_ReadingProgressResponse } from '@app/api/generated/models/httpserver_ReadingProgressResponse';
import type { httpserver_ReadingHistoryResponse } from '@app/api/generated/models/httpserver_ReadingHistoryResponse';
import type { httpserver_ReadingStatusShelfResponse } from '@app/api/generated/models/httpserver_ReadingStatusShelfResponse';
import type { catalog_PublicationPage } from '@app/api/generated/models/catalog_PublicationPage';
import type { reading_Annotation } from '@app/api/generated/models/reading_Annotation';
import type { reading_AnnotationKind } from '@app/api/generated/models/reading_AnnotationKind';
import type { reading_Progress } from '@app/api/generated/models/reading_Progress';
import type { reading_Status } from '@app/api/generated/models/reading_Status';
import { AuthStore } from '@app/services/auth/auth-store';
import { DeviceService } from '@app/services/device/device.service';
import { NetworkStatus } from '@app/services/network-status.service';
import { compareHlc, SyncClock } from '@app/services/sync/sync-clock.service';
import type { ReaderLocator } from './reader-locator';

export { cfiFromLocator, cfiLocator, isReaderLocator, toLocator } from './reader-locator';
export type { ReaderLocator, ReaderLocatorField } from './reader-locator';

/**
 * Фасад личных данных чтения (M2): серверный прогресс по ReaderLocator,
 * статусы, «Продолжить чтение», полки и история. Единая точка для reader,
 * каталога, главной и модуля /reading — все ходят через сгенерированный
 * ReadingService, но с общей семантикой:
 * - гость (без сессии) — серверные данные отключены, всё остаётся локальным;
 * - сбои сети/404 не пробрасываются: чтение книги и каталог важнее,
 *   локальные копии (SignalDB) — источник для офлайн-режима; исходящие
 *   правки позиций/аннотаций/полок идут через outbox SyncGateway;
 * - конфликты позиций решает LWW по HLC (fallback updatedAt + deviceId
 *   tie-break); клиент лишь сходится к эффективной позиции из ответа.
 */

/** Результат записи прогресса: эффективная серверная позиция и признак LWW-применения. */
export interface PushProgressResult {
  progress: reading_Progress;
  /** false — запись отклонена LWW как устаревшая; progress — актуальная серверная позиция. */
  applied: boolean;
}

function timestampOf(value: string | undefined): number {
  const parsed = value ? Date.parse(value) : NaN;
  return Number.isNaN(parsed) ? 0 : parsed;
}

/**
 * LWW-выбор между локальной и серверной позицией: свежее updatedAt,
 * при равенстве — серверная (она каноничная: уже пережила tie-break
 * по deviceId на записи). null с любой стороны — побеждает вторая.
 */
export function pickFresher<
  L extends { updatedAt?: string; hlc?: string; deviceId?: string },
  S extends { updatedAt?: string; hlc?: string; deviceId?: string },
>(local: L | null, server: S | null): L | S | null {
  if (!local) {
    return server;
  }
  if (!server) {
    return local;
  }
  const hlcOrder = compareHlc(local.hlc, server.hlc);
  if (hlcOrder !== null && hlcOrder !== 0) {
    return hlcOrder > 0 ? local : server;
  }
  const localTime = timestampOf(local.updatedAt);
  const serverTime = timestampOf(server.updatedAt);
  if (localTime !== serverTime) {
    return serverTime > localTime ? server : local;
  }
  const localDevice = local.deviceId ?? '';
  const serverDevice = server.deviceId ?? '';
  if (localDevice !== serverDevice && hlcOrder === null) {
    return localDevice > serverDevice ? local : server;
  }
  // Равные метки: серверная запись канонична (уже прошла tie-break).
  return server;
}

/** Полки по статусам чтения (status "none" полкой не бывает). */
export type ShelfStatus = 'want' | 'reading' | 'done';

@Injectable({ providedIn: 'root' })
export class ReadingStateService {
  private readonly api = inject(ReadingService);
  private readonly authStore = inject(AuthStore);
  private readonly device = inject(DeviceService);
  private readonly network = inject(NetworkStatus);
  private readonly clock = inject(SyncClock);

  /**
   * Личные данные чтения есть у любого аутентифицированного пользователя,
   * включая open mode (там backend пишет под синтетического Nil UUID).
   * Гость — только локальные позиции (ReaderPositionService).
   */
  readonly enabled = computed(() => this.authStore.state() === 'authenticated');

  /** Серверная позиция файла; null — не читалась (404) или сервер недоступен. */
  async progressOf(fileId: string): Promise<reading_Progress | null> {
    if (!this.enabled() || !this.network.online()) {
      return null;
    }
    try {
      // Endpoint отвечает двумя формами (fileId → одна позиция, publicationId
      // → список), генератор типизировал только списочную — сужаем вручную.
      const response = (await firstValueFrom(
        this.api.getApiV1ReadingProgress({ fileId }),
      )) as unknown as httpserver_ReadingProgressResponse;
      return response.progress ?? null;
    } catch {
      return null;
    }
  }

  /** Все позиции публикации (разные файлы/форматы); пусто при сбое. */
  async progressByPublication(publicationId: string): Promise<reading_Progress[]> {
    if (!this.enabled() || !this.network.online()) {
      return [];
    }
    try {
      const response = await firstValueFrom(this.api.getApiV1ReadingProgress({ publicationId }));
      return response.items ?? [];
    } catch {
      return [];
    }
  }

  /**
   * Best-effort запись позиции на сервер. null — не записано (гость, сеть):
   * локальная копия остаётся, следующее сохранение/открытие сойдётся по LWW.
   */
  async pushProgress(
    fileId: string,
    locator: ReaderLocator,
    fraction: number,
    updatedAt: string,
    hlc?: string,
  ): Promise<PushProgressResult | null> {
    if (!this.enabled()) {
      return null;
    }
    try {
      const response = await firstValueFrom(
        this.api.putApiV1ReadingProgress({
          request: {
            fileId,
            locator,
            fraction,
            updatedAt,
            ...(hlc ? { hlc } : {}),
            deviceId: this.device.id,
          },
        }),
      );
      return response.progress
        ? { progress: response.progress, applied: response.applied ?? false }
        : null;
    } catch {
      return null;
    }
  }

  /** Статус чтения публикации; 'none' — не задан или сервер недоступен. */
  async statusOf(publicationId: string): Promise<reading_Status> {
    if (!this.enabled() || !this.network.online()) {
      return 'none';
    }
    try {
      const response = await firstValueFrom(this.api.getApiV1ReadingStatus({ publicationId }));
      return response.status?.status ?? 'none';
    } catch {
      return 'none';
    }
  }

  /** Записывает статус ('none' снимает); null — не записано (откатить оптимистичное обновление). */
  async putStatus(publicationId: string, status: reading_Status): Promise<reading_Status | null> {
    if (!this.enabled()) {
      return null;
    }
    try {
      const stamp = this.clock.stamp();
      const response = await firstValueFrom(
        this.api.putApiV1ReadingStatus({
          request: {
            publicationId,
            status,
            deviceId: this.device.id,
            updatedAt: stamp.updatedAt,
            hlc: stamp.hlc,
          },
        }),
      );
      return response.status?.status ?? status;
    } catch {
      return null;
    }
  }

  /** «Продолжить чтение»: последняя позиция каждой публикации, свежие первыми. */
  continueReading(page: number, pageSize: number): Observable<httpserver_ReadingContinueResponse> {
    return this.api.getApiV1ReadingContinue({ page, pageSize });
  }

  /** Полка по статусу чтения, свежие первыми. cursor (keyset) несовместим с page. */
  shelf(
    status: ShelfStatus,
    page: number,
    pageSize: number,
    cursor?: string,
    q?: string,
  ): Observable<httpserver_ReadingStatusShelfResponse> {
    return this.api.getApiV1ReadingStatuses({
      status,
      page: cursor ? undefined : page,
      pageSize,
      cursor,
      q: q || undefined,
    });
  }

  /** История чтения: коалесцированные сессии, свежие первыми. cursor (keyset) несовместим с page. */
  history(
    page: number,
    pageSize: number,
    cursor?: string,
  ): Observable<httpserver_ReadingHistoryResponse> {
    return this.api.getApiV1ReadingHistory({ page: cursor ? undefined : page, pageSize, cursor });
  }

  /** Выдача умного списка: сохранённое правило вычисляется сервером. cursor (keyset) несовместим с page. */
  smartListPublications(
    smartListId: string,
    page = 1,
    pageSize = 20,
    cursor?: string,
  ): Observable<catalog_PublicationPage> {
    return this.api.getApiV1ReadingSmartListsPublications({
      smartListId,
      page: cursor ? undefined : page,
      pageSize,
      cursor,
    });
  }

  /** Аннотации файла книги (закладки/выделения/заметки) в порядке создания. cursor (keyset) несовместим с page. */
  annotations(
    fileId: string,
    page: number,
    pageSize: number,
    cursor?: string,
  ): Observable<httpserver_ReadingAnnotationListResponse> {
    return this.api.getApiV1ReadingAnnotations({
      fileId,
      page: cursor ? undefined : page,
      pageSize,
      cursor,
    });
  }

  /**
   * Создаёт аннотацию; null — не записано (гость, сеть, валидация):
   * локальная копия в читалке откатывается, следующее открытие сойдётся
   * со списком сервера.
   */
  async createAnnotation(input: {
    fileId: string;
    kind: reading_AnnotationKind;
    locator: ReaderLocator;
    color?: string;
    excerpt?: string;
    body?: string;
  }): Promise<reading_Annotation | null> {
    if (!this.enabled()) {
      return null;
    }
    try {
      const response = await firstValueFrom(
        this.api.postApiV1ReadingAnnotations({
          request: { ...input, deviceId: this.device.id },
        }),
      );
      return response.annotation ?? null;
    } catch {
      return null;
    }
  }

  /** Правит цвет/текст аннотации; null — не записано. */
  async updateAnnotation(
    annotationId: string,
    patch: { color?: string; body?: string },
  ): Promise<reading_Annotation | null> {
    if (!this.enabled()) {
      return null;
    }
    try {
      const response = await firstValueFrom(
        this.api.patchApiV1ReadingAnnotations({
          request: { annotationId, ...patch, deviceId: this.device.id },
        }),
      );
      return response.annotation ?? null;
    } catch {
      return null;
    }
  }

  /** Удаляет аннотацию; false — не удалено (гость, сеть). */
  async deleteAnnotation(annotationId: string): Promise<boolean> {
    if (!this.enabled()) {
      return false;
    }
    try {
      await firstValueFrom(
        this.api.postApiV1ReadingAnnotationsDelete({ request: { annotationId } }),
      );
      return true;
    } catch {
      return false;
    }
  }
}
