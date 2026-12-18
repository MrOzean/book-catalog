import { PASSPHRASE_WORDS } from './opds-words';

// Только буквы и цифры без визуально неоднозначных символов (0/O, 1/l/I):
// OPDS-пароль вводят вручную на экранной клавиатуре телефона или e-ink читалки,
// спецсимволы и похожие знаки там особенно неудобны. Трёх классов (строчные,
// заглавные, цифры) достаточно для strict-политики сервера.
const LOWERCASE = 'abcdefghjkmnpqrstuvwxyz';
const UPPERCASE = 'ABCDEFGHJKMNPQRSTUVWXYZ';
const DIGITS = '23456789';
const ALL_CHARS = LOWERCASE + UPPERCASE + DIGITS;

function randomIndex(max: number): number {
  if (max <= 1) {
    return 0;
  }
  // Отбраковка хвоста диапазона убирает modulo bias.
  const limit = Math.floor(0x100000000 / max) * max;
  const buffer = new Uint32Array(1);
  let value = 0;
  do {
    globalThis.crypto.getRandomValues(buffer);
    value = buffer[0];
  } while (value >= limit);
  return value % max;
}

function pick(alphabet: string): string {
  return alphabet[randomIndex(alphabet.length)];
}

/**
 * Генерирует случайный буквенно-цифровой OPDS-пароль под политику сервера:
 * strict — 20 символов (≥2 из каждого из 3 классов), standard/off — 16 символов
 * (≥1 из каждого класса, что проходит и strict).
 */
export function generateOPDSPassword(policy: string): string {
  const perClass = policy === 'strict' ? 2 : 1;
  const targetLength = policy === 'strict' ? 20 : 16;
  const chars: string[] = [];
  for (const alphabet of [LOWERCASE, UPPERCASE, DIGITS]) {
    for (let i = 0; i < perClass; i++) {
      chars.push(pick(alphabet));
    }
  }
  while (chars.length < targetLength) {
    chars.push(pick(ALL_CHARS));
  }
  for (let i = chars.length - 1; i > 0; i--) {
    const j = randomIndex(i + 1);
    [chars[i], chars[j]] = [chars[j], chars[i]];
  }
  return chars.join('');
}

/**
 * Генерирует запоминающуюся фразу из 7 случайных слов (63 бита энтропии).
 * Для strict-политики (≥3 класса символов) капитализирует каждое слово и
 * добавляет цифру в конец: BatteryStapleHorseCorrect7.
 */
export function generateOPDSPassphrase(policy: string): string {
  const strict = policy === 'strict';
  const words: string[] = [];
  for (let i = 0; i < 7; i++) {
    const word = PASSPHRASE_WORDS[randomIndex(PASSPHRASE_WORDS.length)];
    words.push(strict ? word[0].toUpperCase() + word.slice(1) : word);
  }
  if (strict) {
    words.push(pick(DIGITS));
  }
  return words.join('');
}

/**
 * Копирует текст в буфер обмена. Приложение часто открыто по HTTP в домашней
 * сети (не secure context), где Clipboard API недоступен — там используем
 * временный textarea + execCommand('copy').
 */
export async function copyToClipboard(text: string): Promise<boolean> {
  try {
    if (typeof navigator !== 'undefined' && navigator.clipboard) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Падаем в fallback ниже (например, браузер отклонил clipboard.writeText).
  }
  if (typeof document === 'undefined') {
    return false;
  }
  const textarea = document.createElement('textarea');
  textarea.value = text;
  textarea.setAttribute('readonly', '');
  textarea.style.position = 'fixed';
  textarea.style.top = '-1000px';
  textarea.style.opacity = '0';
  document.body.appendChild(textarea);
  textarea.select();
  try {
    return document.execCommand('copy');
  } catch {
    return false;
  } finally {
    textarea.remove();
  }
}
