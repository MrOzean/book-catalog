import { Injectable, signal } from '@angular/core';

/**
 * Как показывать подтверждения деструктивных действий.
 * — auto: popconfirm на устройствах с мышкой, модальный диалог на сенсорных;
 * — popup: всегда popconfirm (всплывающее подтверждение у кнопки);
 * — modal: всегда модальный диалог.
 */
export type ConfirmationMode = 'auto' | 'popup' | 'modal';
export type ConfirmationPresentation = 'popup' | 'modal';

const STORAGE_KEY = 'bookcatalog.confirm.mode';

/** localStorage может отсутствовать (тесты) — не падаем. */
function storage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch {
    return null;
  }
}

function parseMode(raw: string | null): ConfirmationMode {
  return raw === 'popup' || raw === 'modal' ? raw : 'auto';
}

/** Итоговый вид подтверждения: preference + класс устройства. */
export function resolveConfirmationPresentation(
  mode: ConfirmationMode,
  touch: boolean,
): ConfirmationPresentation {
  if (mode === 'popup' || mode === 'modal') {
    return mode;
  }
  return touch ? 'modal' : 'popup';
}

/**
 * Настройка подтверждений — per-device (localStorage), как тема/плотность:
 * телефону и десктопу нужны разные режимы, и она нужна в open mode/гостю.
 */
@Injectable({ providedIn: 'root' })
export class ConfirmationPrefs {
  readonly mode = signal<ConfirmationMode>(parseMode(storage()?.getItem(STORAGE_KEY) ?? null));

  setMode(mode: ConfirmationMode): void {
    const next = parseMode(mode);
    storage()?.setItem(STORAGE_KEY, next);
    this.mode.set(next);
  }
}
