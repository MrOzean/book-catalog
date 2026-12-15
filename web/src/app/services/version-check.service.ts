import { DestroyRef, Injectable, inject, signal } from '@angular/core';

import { NetworkStatus } from './network-status.service';

/** Как часто сверяем сборку UI с серверной (setTimeout-цепочка, как в jobs). */
export const VERSION_CHECK_INTERVAL_MS = 5 * 60 * 1000;

/** Формат version.json, который пишет postbuild (web/scripts/sync-embedded.mjs). */
interface VersionManifest {
  assets?: string[];
}

/**
 * Имена хешированных ассетов (main-XXX.js, styles-YYY.css) из script/link-тегов
 * документа. Это идентификатор загруженной в браузер сборки: postbuild кладёт
 * тот же список в version.json, и расхождение означает, что сервер уже отдаёт
 * другую сборку. Нехешированные файлы (i18n, favicon) игнорируются — они
 * подгружаются с no-cache и обновления страницы не требуют.
 */
export function extractHashedAssets(root: ParentNode): string[] {
  const names = new Set<string>();
  for (const element of root.querySelectorAll('script[src], link[rel="stylesheet"][href]')) {
    const url = element.getAttribute('src') ?? element.getAttribute('href') ?? '';
    const name = url.split('/').pop() ?? '';
    if (/-[A-Za-z0-9_-]{8,}\.(js|css)$/.test(name)) {
      names.add(name);
    }
  }
  return [...names].sort();
}

/**
 * Механизм «доступна новая версия UI»: периодически запрашивает /version.json
 * (лежит рядом с index.html, отдаётся с no-cache) и сравнивает список ассетов
 * со своим. При расхождении выставляет updateAvailable — shell показывает
 * баннер с предложением перезагрузить страницу.
 */
@Injectable({ providedIn: 'root' })
export class VersionCheckService {
  private readonly destroyRef = inject(DestroyRef);
  private readonly network = inject(NetworkStatus);

  private readonly updateAvailableState = signal(false);
  /** На сервере лежит сборка, отличная от загруженной в браузер. */
  readonly updateAvailable = this.updateAvailableState.asReadonly();

  private timer: ReturnType<typeof setTimeout> | null = null;
  private dismissed = false;

  /** Запускает периодическую проверку. Повторный вызов игнорируется. */
  start(): void {
    if (this.timer !== null || typeof fetch !== 'function') {
      return;
    }
    this.destroyRef.onDestroy(() => this.stop());
    // Первая проверка — через полный интервал: страница только что загрузила
    // свежую сборку, дёргать сервер сразу незачем.
    this.timer = setTimeout(() => void this.checkLoop(), VERSION_CHECK_INTERVAL_MS);
  }

  /**
   * Одноразовая проверка версии. Ошибки сети и парсинга игнорируются:
   * dev-server без version.json и временная недоступность — не повод для шума.
   */
  async check(): Promise<void> {
    if (!this.network.online()) {
      return;
    }
    try {
      // fetch, а не HttpClient: проверка не должна проходить через
      // auth-интерцептор (401 → /login) и клиентский таймаут API.
      const response = await fetch('/version.json', { cache: 'no-store' });
      if (!response.ok) {
        return;
      }
      const manifest = (await response.json()) as VersionManifest;
      const remote = [...(manifest.assets ?? [])].sort();
      if (remote.length > 0 && remote.join('\n') !== extractHashedAssets(document).join('\n')) {
        if (!this.dismissed) {
          this.updateAvailableState.set(true);
        }
      }
    } catch {
      // Нет сети / не JSON / dev-режим без version.json — пропускаем цикл.
    }
  }

  /** Перезагружает страницу: index.html отдаётся с no-cache, придёт новая сборка. */
  reload(): void {
    document.location.reload();
  }

  /** Скрывает баннер и прекращает проверки до следующей загрузки страницы. */
  dismiss(): void {
    this.dismissed = true;
    this.updateAvailableState.set(false);
    this.stop();
  }

  private async checkLoop(): Promise<void> {
    await this.check();
    this.timer = setTimeout(() => void this.checkLoop(), VERSION_CHECK_INTERVAL_MS);
  }

  private stop(): void {
    if (this.timer !== null) {
      clearTimeout(this.timer);
      this.timer = null;
    }
  }
}
