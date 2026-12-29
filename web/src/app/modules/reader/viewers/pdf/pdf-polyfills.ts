// Полный набор polyfills свежих JS API, которые вызывает pdfjs-dist 6.x (6.5.438),
// но которых может не быть в браузерах старше Chrome 93–140 / Firefox / Safari:
//   ES2024/ES2025/ES2026:
//   - Promise.withResolvers (Chrome 119) и Promise.try (Chrome 128, MessageHandler)
//   - Uint8Array#toHex (Chrome 140 — fingerprints PDF), #toBase64 и Uint8Array.fromBase64
//   - Map/WeakMap#getOrInsert, #getOrInsertComputed, #getOrRemove (Upsert proposal, 2025+)
//   - URL.parse / URL.canParse (Chrome 120/126)
//   - Set#intersection/union/difference/symmetricDifference/isSubsetOf/isSupersetOf/isDisjointFrom (Chrome 122)
//   - Array#toSpliced/toReversed/toSorted/with (ES2023, Chrome 110)
//   - Response#bytes и Blob#bytes
//   - AbortSignal.any (Chrome 116), Object.hasOwn (Chrome 93)
// У выделенного worker отдельный globalThis — там тот же набор ставит
// public/assets/pdfjs/worker-loader.mjs (держать синхронно!).

type CallbackFn = (...args: never[]) => unknown;

function hexOf(this: Uint8Array): string {
  if (!(this instanceof Uint8Array)) {
    throw new TypeError('Uint8Array.prototype.toHex called on non-Uint8Array');
  }
  const alphabet = '0123456789abcdef';
  let out = '';
  for (let i = 0; i < this.length; i += 1) {
    const b = this[i];
    out += alphabet[b >> 4] + alphabet[b & 0x0f];
  }
  return out;
}

function toBase64Of(this: Uint8Array, options?: { alphabet?: string; omitPadding?: boolean }): string {
  if (!(this instanceof Uint8Array)) {
    throw new TypeError('Uint8Array.prototype.toBase64 called on non-Uint8Array');
  }
  const alphabet = options?.alphabet ?? 'base64';
  let binary = '';
  const chunk = 0x8000;
  for (let i = 0; i < this.length; i += chunk) {
    binary += String.fromCharCode(...this.subarray(i, i + chunk));
  }
  let base64 = btoa(binary);
  if (alphabet === 'base64url') {
    base64 = base64.replace(/\+/g, '-').replace(/\//g, '_');
  }
  if (options?.omitPadding) {
    base64 = base64.replace(/=+$/g, '');
  }
  return base64;
}

function fromBase64(str: string, options?: { alphabet?: string }): Uint8Array {
  if (typeof str !== 'string') {
    throw new TypeError('Uint8Array.fromBase64 expects a string');
  }
  let normalized = str.replace(/\s+/g, '');
  if (options?.alphabet === 'base64url' || normalized.includes('-') || normalized.includes('_')) {
    normalized = normalized.replace(/-/g, '+').replace(/_/g, '/');
  }
  while (normalized.length % 4 !== 0) {
    normalized += '=';
  }
  const binary = atob(normalized);
  const out = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i += 1) {
    out[i] = binary.charCodeAt(i);
  }
  return out;
}

// Коллекции (Map/WeakMap и Set) типизируем структурно, чтобы не требовать lib ESNext в tsconfig.
interface UpsertCollection<K = unknown, V = unknown> {
  has(key: K): boolean;
  get(key: K): V | undefined;
  set(key: K, value: V): unknown;
  delete(key: K): boolean;
}

function installUpsertPolyfills(proto: UpsertCollection<unknown, unknown> & Record<string, unknown>): void {
  if (typeof proto['getOrInsert'] !== 'function') {
    proto['getOrInsert'] = function getOrInsert(this: UpsertCollection, key: unknown, defaultValue: unknown): unknown {
      if (this.has(key)) {
        return this.get(key);
      }
      this.set(key, defaultValue);
      return defaultValue;
    };
  }
  if (typeof proto['getOrInsertComputed'] !== 'function') {
    proto['getOrInsertComputed'] = function getOrInsertComputed(
      this: UpsertCollection,
      key: unknown,
      callbackfn: (key: unknown) => unknown
    ): unknown {
      if (typeof callbackfn !== 'function') {
        throw new TypeError('callbackfn must be a function');
      }
      if (this.has(key)) {
        return this.get(key);
      }
      const value = callbackfn(key);
      this.set(key, value);
      return value;
    };
  }
  if (typeof proto['getOrRemove'] !== 'function') {
    proto['getOrRemove'] = function getOrRemove(this: UpsertCollection, key: unknown): unknown {
      if (this.has(key)) {
        const value = this.get(key);
        this.delete(key);
        return value;
      }
      return undefined;
    };
  }
}

function installSetPolyfills(): void {
  const proto = Set.prototype as unknown as Record<string, unknown>;
  if (typeof proto['intersection'] !== 'function') {
    proto['intersection'] = function intersection(this: Set<unknown>, other: Set<unknown>): Set<unknown> {
      const out = new Set<unknown>();
      for (const v of this) {
        if (other.has(v)) out.add(v);
      }
      return out;
    };
  }
  if (typeof proto['union'] !== 'function') {
    proto['union'] = function union(this: Set<unknown>, other: Iterable<unknown>): Set<unknown> {
      const out = new Set<unknown>(this);
      for (const v of other) out.add(v);
      return out;
    };
  }
  if (typeof proto['difference'] !== 'function') {
    proto['difference'] = function difference(this: Set<unknown>, other: Set<unknown>): Set<unknown> {
      const out = new Set<unknown>();
      for (const v of this) {
        if (!other.has(v)) out.add(v);
      }
      return out;
    };
  }
  if (typeof proto['symmetricDifference'] !== 'function') {
    proto['symmetricDifference'] = function symmetricDifference(this: Set<unknown>, other: Set<unknown>): Set<unknown> {
      const out = new Set<unknown>(this);
      for (const v of other) {
        if (out.has(v)) out.delete(v);
        else out.add(v);
      }
      return out;
    };
  }
  if (typeof proto['isSubsetOf'] !== 'function') {
    proto['isSubsetOf'] = function isSubsetOf(this: Set<unknown>, other: Set<unknown>): boolean {
      for (const v of this) {
        if (!other.has(v)) return false;
      }
      return true;
    };
  }
  if (typeof proto['isSupersetOf'] !== 'function') {
    proto['isSupersetOf'] = function isSupersetOf(this: Set<unknown>, other: Iterable<unknown>): boolean {
      for (const v of other) {
        if (!this.has(v)) return false;
      }
      return true;
    };
  }
  if (typeof proto['isDisjointFrom'] !== 'function') {
    proto['isDisjointFrom'] = function isDisjointFrom(this: Set<unknown>, other: Iterable<unknown>): boolean {
      for (const v of other) {
        if (this.has(v)) return false;
      }
      return true;
    };
  }
}

function installArrayPolyfills(): void {
  const proto = Array.prototype as unknown as Record<string, unknown>;
  if (typeof proto['toSpliced'] !== 'function') {
    proto['toSpliced'] = function toSpliced(this: unknown[], start: number, deleteCount?: number, ...items: unknown[]): unknown[] {
      const copy = this.slice();
      if (deleteCount === undefined) {
        copy.splice(start);
      } else {
        copy.splice(start, deleteCount, ...items);
      }
      return copy;
    };
  }
  if (typeof proto['toReversed'] !== 'function') {
    proto['toReversed'] = function toReversed(this: unknown[]): unknown[] {
      return this.slice().reverse();
    };
  }
  if (typeof proto['toSorted'] !== 'function') {
    proto['toSorted'] = function toSorted(this: unknown[], compareFn?: (a: unknown, b: unknown) => number): unknown[] {
      return this.slice().sort(compareFn);
    };
  }
  if (typeof proto['with'] !== 'function') {
    proto['with'] = function withValue(this: unknown[], index: number, value: unknown): unknown[] {
      const copy = this.slice();
      copy[index] = value;
      return copy;
    };
  }
}

function installUrlAndSignalPolyfills(): void {
  if (typeof URL !== 'undefined') {
    const urlCtor = URL as unknown as Record<string, unknown>;
    if (typeof urlCtor['parse'] !== 'function') {
      urlCtor['parse'] = (url: string, base?: string | URL): URL | null => {
        try {
          return base !== undefined ? new URL(url, base) : new URL(url);
        } catch {
          return null;
        }
      };
    }
    if (typeof urlCtor['canParse'] !== 'function') {
      urlCtor['canParse'] = (url: string, base?: string | URL): boolean => {
        try {
          return base !== undefined ? !!new URL(url, base) : !!new URL(url);
        } catch {
          return false;
        }
      };
    }
  }
  if (typeof AbortSignal !== 'undefined') {
    const abortCtor = AbortSignal as unknown as Record<string, unknown>;
    if (typeof abortCtor['any'] !== 'function') {
      abortCtor['any'] = (signals: Iterable<AbortSignal>): AbortSignal => {
        const controller = new AbortController();
        const list = [...signals];
        const cleanups: Array<() => void> = [];
        const cleanupAll = (): void => {
          for (const c of cleanups) c();
        };
        for (const signal of list) {
          if (signal.aborted) {
            controller.abort(signal.reason);
            cleanupAll();
            return controller.signal;
          }
        }
        for (const signal of list) {
          const onAbort = (): void => {
            controller.abort(signal.reason);
            cleanupAll();
          };
          signal.addEventListener('abort', onAbort, { once: true });
          cleanups.push(() => signal.removeEventListener('abort', onAbort));
        }
        return controller.signal;
      };
    }
  }
}

/**
 * Точное суммирование по Шевчуку (partial sums expansion) по спецификации
 * Math.sumPrecise: сумма целых до 2^53 всегда точна, дробные — с точным
 * округлением к ближайшему double без накопления ошибок округления. Используется
 * pdf.js при сборке OpenType-таблиц (name/glyf) и ширинах глифов — без него
 * встроенные CFF/TrueType шрифты падают в TypeError и уходят в системный fallback.
 */
function sumPreciseOf(items: Iterable<unknown>): number {
  if (items === null || items === undefined || typeof (items as { [Symbol.iterator]?: unknown })[Symbol.iterator] !== 'function') {
    throw new TypeError('Math.sumPrecise expects an iterable argument');
  }
  const partials: number[] = [];
  let sawNaN = false;
  let posInf = false;
  let negInf = false;
  let sawNonZero = false;
  let sawPosZero = false;
  let anyValue = false;

  for (const item of items) {
    if (typeof item !== 'number') {
      throw new TypeError('Math.sumPrecise expects only numbers');
    }
    anyValue = true;
    if (Number.isNaN(item)) {
      sawNaN = true;
      continue;
    }
    if (item === Infinity) {
      posInf = true;
      continue;
    }
    if (item === -Infinity) {
      negInf = true;
      continue;
    }
    if (item !== 0) {
      sawNonZero = true;
      let x = item;
      let outCount = 0;
      for (let i = 0; i < partials.length; i += 1) {
        let y = partials[i];
        if (Math.abs(x) < Math.abs(y)) {
          const tmp = x;
          x = y;
          y = tmp;
        }
        const hi = x + y;
        const lo = y - (hi - x);
        if (lo !== 0) {
          partials[outCount++] = lo;
        }
        x = hi;
      }
      partials.length = outCount;
      partials.push(x);
    } else if (Object.is(item, 0)) {
      sawPosZero = true;
    }
  }

  if (sawNaN || (posInf && negInf)) {
    return NaN;
  }
  if (posInf) {
    return Infinity;
  }
  if (negInf) {
    return -Infinity;
  }
  if (!sawNonZero) {
    return !anyValue || sawPosZero ? 0 : -0;
  }
  let sum = 0;
  for (let i = partials.length - 1; i >= 0; i -= 1) {
    sum += partials[i];
  }
  return sum;
}

/** Идемпотентно ставит недостающие polyfills в текущий globalThis. */
export function ensurePdfRuntimePolyfills(): void {
  const mathObj = Math as unknown as Record<string, unknown>;
  if (typeof mathObj['sumPrecise'] !== 'function') {
    mathObj['sumPrecise'] = sumPreciseOf;
  }
  const promiseCtor = Promise as unknown as Record<string, unknown>;
  if (typeof promiseCtor['withResolvers'] !== 'function') {
    promiseCtor['withResolvers'] = function withResolvers<T>() {
      let resolve!: (value: T | PromiseLike<T>) => void;
      let reject!: (reason?: unknown) => void;
      const promise = new Promise<T>((res, rej) => {
        resolve = res;
        reject = rej;
      });
      return { promise, resolve, reject };
    };
  }
  if (typeof promiseCtor['try'] !== 'function') {
    promiseCtor['try'] = function promiseTry<T>(
      fn: (...args: never[]) => T | PromiseLike<T>,
      ...args: never[]
    ): Promise<T> {
      return new Promise<T>((resolve) => {
        resolve(fn(...args));
      });
    };
  }

  const uintProto = Uint8Array.prototype as unknown as Record<string, unknown>;
  if (typeof uintProto['toHex'] !== 'function') {
    uintProto['toHex'] = hexOf;
  }
  if (typeof uintProto['toBase64'] !== 'function') {
    uintProto['toBase64'] = toBase64Of;
  }
  const uintCtor = Uint8Array as unknown as Record<string, unknown>;
  if (typeof uintCtor['fromBase64'] !== 'function') {
    uintCtor['fromBase64'] = fromBase64;
  }

  installUpsertPolyfills(Map.prototype as unknown as UpsertCollection & Record<string, unknown>);
  installUpsertPolyfills(WeakMap.prototype as unknown as UpsertCollection & Record<string, unknown>);
  installSetPolyfills();
  installArrayPolyfills();
  installUrlAndSignalPolyfills();

  if (typeof Object.hasOwn !== 'function') {
    const objectCtor = Object as unknown as Record<string, unknown>;
    if (typeof objectCtor['hasOwn'] !== 'function') {
      objectCtor['hasOwn'] = (obj: object, prop: PropertyKey): boolean =>
        Object.prototype.hasOwnProperty.call(obj, prop);
    }
  }

  if (typeof Response !== 'undefined') {
    const responseProto = Response.prototype as unknown as Record<string, unknown>;
    if (typeof responseProto['bytes'] !== 'function') {
      responseProto['bytes'] = async function bytes(this: Response): Promise<Uint8Array> {
        return new Uint8Array(await this.arrayBuffer());
      };
    }
  }
  if (typeof Blob !== 'undefined') {
    const blobProto = Blob.prototype as unknown as Record<string, unknown>;
    if (typeof blobProto['bytes'] !== 'function') {
      blobProto['bytes'] = async function bytes(this: Blob): Promise<Uint8Array> {
        return new Uint8Array(await this.arrayBuffer());
      };
    }
  }
}
