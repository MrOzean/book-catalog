import { Injectable, inject } from '@angular/core';

import { DeviceService } from '@app/services/device/device.service';

const HLC_STORAGE_KEY = 'bookcatalog.syncHlc.v1';
const LEGACY_OFFSET_STORAGE_KEY = 'bookcatalog.syncClockOffsetMs';
const DEVICE_FALLBACK = 'device';

interface ClockState {
  physical: bigint;
  logical: number;
}

export interface SyncStamp {
  /** HLC-метка для LWW (фиксированная ширина, лексикографически сортируема). */
  hlc: string;
  /** RFC3339-время для отображения/совместимости (из физической части HLC). */
  updatedAt: string;
}

function physicalFromMs(ms: number): bigint {
  const safe = Number.isFinite(ms) && ms > 0 ? Math.floor(ms) : 0;
  return BigInt(safe) * 1_000_000n;
}

function parseHlc(value: string | null | undefined): ClockState | null {
  if (!value) {
    return null;
  }
  const parts = value.trim().split(':');
  if (parts.length < 3 || !parts[0] || !parts[1]) {
    return null;
  }
  try {
    const physical = BigInt(parts[0]);
    const logical = Number.parseInt(parts[1], 10);
    if (physical < 0n || !Number.isFinite(logical) || logical < 0) {
      return null;
    }
    return { physical, logical };
  } catch {
    return null;
  }
}

/** Сравнивает две HLC-метки; null — хотя бы одна не задана/некорректна. */
export function compareHlc(left: string | null | undefined, right: string | null | undefined): number | null {
  const a = parseHlc(left);
  const b = parseHlc(right);
  if (!a || !b) {
    return null;
  }
  if (a.physical !== b.physical) {
    return a.physical < b.physical ? -1 : 1;
  }
  if (a.logical !== b.logical) {
    return a.logical < b.logical ? -1 : 1;
  }
  const tailA = left!.slice(left!.indexOf(':', left!.indexOf(':') + 1) + 1);
  const tailB = right!.slice(right!.indexOf(':', right!.indexOf(':') + 1) + 1);
  return tailA < tailB ? -1 : tailA > tailB ? 1 : 0;
}

/**
 * Гибридные часы синхронизации: HLC-метка (physical:logical:deviceId)
 * упорядочивает LWW-правки между устройствами. При получении серверной
 * метки (pull/push/SSE) применяется receive-правило, поэтому локальные
 * изменения после синхронизации причинно позже увиденных серверных даже при
 * уехавших часах устройства.
 */
@Injectable({ providedIn: 'root' })
export class SyncClock {
  private readonly device = inject(DeviceService);
  private state: ClockState = this.readState();
  private calibrated = false;

  private readState(): ClockState {
    try {
      const raw = globalThis.localStorage?.getItem(HLC_STORAGE_KEY);
      if (raw) {
        const parsed = JSON.parse(raw) as { physical?: string; logical?: number };
        const physical = typeof parsed.physical === 'string' ? BigInt(parsed.physical) : 0n;
        const logical = typeof parsed.logical === 'number' ? parsed.logical : 0;
        return { physical, logical };
      }
    } catch {
      // localStorage недоступен или повреждён — начинаем с нуля.
    }
    return { physical: 0n, logical: 0 };
  }

  private persist(): void {
    try {
      globalThis.localStorage?.setItem(
        HLC_STORAGE_KEY,
        JSON.stringify({ physical: this.state.physical.toString(), logical: this.state.logical }),
      );
    } catch {
      // localStorage недоступен — метка живёт до перезагрузки вкладки.
    }
  }

  private format(state: ClockState): string {
    const deviceId = this.device.id || DEVICE_FALLBACK;
    const physical = state.physical.toString().padStart(20, '0');
    const logical = String(Math.min(state.logical, 999_999_999)).padStart(9, '0');
    return `${physical}:${logical}:${deviceId}`;
  }

  private advancePhysical(nowPhysical: bigint): ClockState {
    if (nowPhysical > this.state.physical) {
      return { physical: nowPhysical, logical: 0 };
    }
    return { physical: this.state.physical, logical: this.state.logical + 1 };
  }

  /** Локальное событие: выдаёт новую HLC-метку и RFC3339-время для updatedAt. */
  stamp(): SyncStamp {
    this.state = this.advancePhysical(physicalFromMs(Date.now()));
    this.persist();
    const hlc = this.format(this.state);
    const ms = Number(this.state.physical / 1_000_000n);
    return { hlc, updatedAt: new Date(ms).toISOString() };
  }

  /** Текущая HLC без продвижения счётчика (для отладки/совместимости). */
  currentHlc(): string {
    const nowPhysical = physicalFromMs(Date.now());
    return this.format(nowPhysical > this.state.physical ? { physical: nowPhysical, logical: 0 } : this.state);
  }

  /**
   * Receive-правило HLC по серверной метке; serverTime используется как
   * fallback для старых ответов без serverHlc.
   */
  observeHlc(serverHlc?: string | null, serverTime?: string | null): void {
    let remote = parseHlc(serverHlc);
    if (!remote && serverTime) {
      const serverMs = Date.parse(serverTime);
      if (!Number.isNaN(serverMs)) {
        remote = { physical: physicalFromMs(serverMs), logical: 0 };
      }
    }
    if (!remote) {
      return;
    }
    const nowPhysical = physicalFromMs(Date.now());
    const physical = maxBigInt(this.state.physical, remote.physical, nowPhysical);
    let logical = 0;
    if (physical === this.state.physical && physical === remote.physical) {
      logical = Math.max(this.state.logical, remote.logical) + 1;
    } else if (physical === this.state.physical) {
      logical = this.state.logical + 1;
    } else if (physical === remote.physical) {
      logical = remote.logical + 1;
    }
    this.state = { physical, logical };
    this.calibrated = true;
    this.persist();
  }

  /** Совместимость: observe(serverTime) — калибровка по времени сервера. */
  observe(serverTime: string | null | undefined): void {
    this.observeHlc(undefined, serverTime);
  }

  /** Текущее серверное (HLC-physical) время в ISO-формате. */
  now(): string {
    const physical = maxBigInt(this.state.physical, physicalFromMs(Date.now()));
    return new Date(Number(physical / 1_000_000n)).toISOString();
  }

  isCalibrated(): boolean {
    return this.calibrated;
  }

  /** Сброс для тестов. */
  resetForTests(): void {
    this.state = { physical: 0n, logical: 0 };
    this.calibrated = false;
    try {
      globalThis.localStorage?.removeItem(HLC_STORAGE_KEY);
      globalThis.localStorage?.removeItem(LEGACY_OFFSET_STORAGE_KEY);
    } catch {
      // ignore
    }
  }
}

function maxBigInt(...values: bigint[]): bigint {
  return values.reduce((max, value) => (value > max ? value : max), values[0] ?? 0n);
}
