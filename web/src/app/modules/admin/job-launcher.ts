import { Injectable, inject, signal } from '@angular/core';

import { TranslocoService } from '@jsverse/transloco';
import type { Observable } from 'rxjs';
import { NzMessageService } from 'ng-zorro-antd/message';

import { ApiError } from '@app/api/generated/core/ApiError';
import type { jobs_Job } from '@app/api/generated/models/jobs_Job';
import { NetworkStatus } from '@app/services/network-status.service';

/**
 * Запуск фоновых задач из админки: защита от повторного клика по ключу,
 * единые уведомления об успехе, конфликте (409) и ошибке.
 * Провайдер — AdminLayout, поэтому состояние общее для всех страниц админки.
 */
@Injectable()
export class JobLauncher {
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);
  private readonly network = inject(NetworkStatus);

  readonly online = this.network.online;

  private readonly active = signal<ReadonlySet<string>>(new Set());

  isLaunching(key: string): boolean {
    return this.active().has(key);
  }

  launch(
    key: string,
    call: () => Observable<jobs_Job>,
    successKey: string,
    onSuccess?: (job: jobs_Job) => void
  ): void {
    if (this.active().has(key)) {
      return;
    }
    if (!this.online()) {
      this.message.warning(this.transloco.translate('common.offlineActionDisabled'));
      return;
    }
    this.active.update((set) => new Set(set).add(key));
    call().subscribe({
      next: (job) => {
        this.release(key);
        this.message.success(this.transloco.translate(successKey));
        onSuccess?.(job);
      },
      error: (err: unknown) => {
        this.release(key);
        if (err instanceof ApiError && err.status === 409) {
          this.message.warning(this.transloco.translate('admin.launch.conflict'));
        } else {
          this.message.error(this.transloco.translate('admin.launch.failed'));
        }
      }
    });
  }

  private release(key: string): void {
    this.active.update((set) => {
      const next = new Set(set);
      next.delete(key);
      return next;
    });
  }
}
