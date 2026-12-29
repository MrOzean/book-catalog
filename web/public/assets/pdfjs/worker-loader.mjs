// Модульный загрузчик worker-скрипта PDF.js с polyfills свежих стандартов ES.
// У выделенного worker свой globalThis — polyfills главной вкладки внутрь него
// не попадают, а pdf.js 6.5+ вызывает новые методы: Uint8Array#toHex (ES2025),
// Map/WeakMap#getOrInsertComputed (Upsert), Promise.try, URL.parse, Set#intersection
// и др. Polyfills ставим ДО загрузки pdf.worker (top-level await import — не
// static import, чтобы модуль worker не вычислился раньше). Экспорт
// WorkerMessageHandler нужен на случай fallback pdf.js на fake worker.
// Логика совпадает с ../src/app/modules/reader/viewers/pdf/pdf-polyfills.ts.

function sumPreciseOf(items) {
  if (items === null || items === undefined || typeof items[Symbol.iterator] !== 'function') {
    throw new TypeError('Math.sumPrecise expects an iterable argument');
  }
  const partials = [];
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

function installPolyfills() {
  if (typeof Math.sumPrecise !== 'function') {
    Math.sumPrecise = sumPreciseOf;
  }
  const promiseCtor = Promise;
  if (typeof promiseCtor.withResolvers !== 'function') {
    promiseCtor.withResolvers = function withResolvers() {
      let resolve;
      let reject;
      const promise = new Promise((res, rej) => {
        resolve = res;
        reject = rej;
      });
      return { promise, resolve, reject };
    };
  }
  if (typeof promiseCtor.try !== 'function') {
    promiseCtor.try = function promiseTry(fn, ...args) {
      return new Promise((resolve) => {
        resolve(fn(...args));
      });
    };
  }

  const uintProto = Uint8Array.prototype;
  if (typeof uintProto.toHex !== 'function') {
    uintProto.toHex = function toHex() {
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
    };
  }
  if (typeof uintProto.toBase64 !== 'function') {
    uintProto.toBase64 = function toBase64(options) {
      if (!(this instanceof Uint8Array)) {
        throw new TypeError('Uint8Array.prototype.toBase64 called on non-Uint8Array');
      }
      const alphabet = (options && options.alphabet) || 'base64';
      let binary = '';
      for (let i = 0; i < this.length; i += 0x8000) {
        binary += String.fromCharCode(...this.subarray(i, i + 0x8000));
      }
      let base64 = btoa(binary);
      if (alphabet === 'base64url') {
        base64 = base64.replace(/\+/g, '-').replace(/\//g, '_');
      }
      if (options && options.omitPadding) {
        base64 = base64.replace(/=+$/g, '');
      }
      return base64;
    };
  }
  if (typeof Uint8Array.fromBase64 !== 'function') {
    Uint8Array.fromBase64 = function fromBase64(str, options) {
      if (typeof str !== 'string') {
        throw new TypeError('Uint8Array.fromBase64 expects a string');
      }
      let normalized = str.replace(/\s+/g, '');
      if ((options && options.alphabet === 'base64url') || normalized.includes('-') || normalized.includes('_')) {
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
    };
  }

  for (const proto of [Map.prototype, WeakMap.prototype]) {
    if (typeof proto.getOrInsert !== 'function') {
      proto.getOrInsert = function getOrInsert(key, defaultValue) {
        if (this.has(key)) return this.get(key);
        this.set(key, defaultValue);
        return defaultValue;
      };
    }
    if (typeof proto.getOrInsertComputed !== 'function') {
      proto.getOrInsertComputed = function getOrInsertComputed(key, callbackfn) {
        if (typeof callbackfn !== 'function') throw new TypeError('callbackfn must be a function');
        if (this.has(key)) return this.get(key);
        const value = callbackfn(key);
        this.set(key, value);
        return value;
      };
    }
    if (typeof proto.getOrRemove !== 'function') {
      proto.getOrRemove = function getOrRemove(key) {
        if (this.has(key)) {
          const value = this.get(key);
          this.delete(key);
          return value;
        }
        return undefined;
      };
    }
  }

  const setProto = Set.prototype;
  if (typeof setProto.intersection !== 'function') {
    setProto.intersection = function intersection(other) {
      const out = new Set();
      for (const v of this) if (other.has(v)) out.add(v);
      return out;
    };
  }
  if (typeof setProto.union !== 'function') {
    setProto.union = function union(other) {
      const out = new Set(this);
      for (const v of other) out.add(v);
      return out;
    };
  }
  if (typeof setProto.difference !== 'function') {
    setProto.difference = function difference(other) {
      const out = new Set();
      for (const v of this) if (!other.has(v)) out.add(v);
      return out;
    };
  }
  if (typeof setProto.symmetricDifference !== 'function') {
    setProto.symmetricDifference = function symmetricDifference(other) {
      const out = new Set(this);
      for (const v of other) {
        if (out.has(v)) out.delete(v);
        else out.add(v);
      }
      return out;
    };
  }
  if (typeof setProto.isSubsetOf !== 'function') {
    setProto.isSubsetOf = function isSubsetOf(other) {
      for (const v of this) if (!other.has(v)) return false;
      return true;
    };
  }
  if (typeof setProto.isSupersetOf !== 'function') {
    setProto.isSupersetOf = function isSupersetOf(other) {
      for (const v of other) if (!this.has(v)) return false;
      return true;
    };
  }
  if (typeof setProto.isDisjointFrom !== 'function') {
    setProto.isDisjointFrom = function isDisjointFrom(other) {
      for (const v of other) if (this.has(v)) return false;
      return true;
    };
  }

  const arrProto = Array.prototype;
  if (typeof arrProto.toSpliced !== 'function') {
    arrProto.toSpliced = function toSpliced(start, deleteCount, ...items) {
      const copy = this.slice();
      if (deleteCount === undefined) copy.splice(start);
      else copy.splice(start, deleteCount, ...items);
      return copy;
    };
  }
  if (typeof arrProto.toReversed !== 'function') {
    arrProto.toReversed = function toReversed() {
      return this.slice().reverse();
    };
  }
  if (typeof arrProto.toSorted !== 'function') {
    arrProto.toSorted = function toSorted(compareFn) {
      return this.slice().sort(compareFn);
    };
  }
  if (typeof arrProto.with !== 'function') {
    arrProto.with = function withValue(index, value) {
      const copy = this.slice();
      copy[index] = value;
      return copy;
    };
  }

  if (typeof URL !== 'undefined') {
    if (typeof URL.parse !== 'function') {
      URL.parse = function parse(url, base) {
        try {
          return base !== undefined ? new URL(url, base) : new URL(url);
        } catch {
          return null;
        }
      };
    }
    if (typeof URL.canParse !== 'function') {
      URL.canParse = function canParse(url, base) {
        try {
          return base !== undefined ? !!new URL(url, base) : !!new URL(url);
        } catch {
          return false;
        }
      };
    }
  }
  if (typeof AbortSignal !== 'undefined' && typeof AbortSignal.any !== 'function') {
    AbortSignal.any = function any(signals) {
      const controller = new AbortController();
      const list = [...signals];
      const cleanups = [];
      const cleanupAll = () => {
        for (const c of cleanups) c();
      };
      for (const s of list) {
        if (s.aborted) {
          controller.abort(s.reason);
          cleanupAll();
          return controller.signal;
        }
      }
      for (const s of list) {
        const onAbort = () => {
          controller.abort(s.reason);
          cleanupAll();
        };
        s.addEventListener('abort', onAbort, { once: true });
        cleanups.push(() => s.removeEventListener('abort', onAbort));
      }
      return controller.signal;
    };
  }
  if (typeof Object.hasOwn !== 'function') {
    Object.hasOwn = (obj, prop) => Object.prototype.hasOwnProperty.call(obj, prop);
  }

  if (typeof Response !== 'undefined' && typeof Response.prototype.bytes !== 'function') {
    Response.prototype.bytes = async function bytes() {
      return new Uint8Array(await this.arrayBuffer());
    };
  }
  if (typeof Blob !== 'undefined' && typeof Blob.prototype.bytes !== 'function') {
    Blob.prototype.bytes = async function bytes() {
      return new Uint8Array(await this.arrayBuffer());
    };
  }
}

installPolyfills();

const workerModule = await import('./pdf.worker.min.mjs');
export const WorkerMessageHandler = workerModule.WorkerMessageHandler;
