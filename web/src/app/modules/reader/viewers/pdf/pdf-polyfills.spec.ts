import { afterEach, describe, expect, it } from 'vitest';
import { PDFJS_WORKER_SRC } from './pdf-engine';
import { ensurePdfRuntimePolyfills } from './pdf-polyfills';

type UintWithMethods = Uint8Array & {
  toHex: () => string;
  toBase64: (options?: { alphabet?: string; omitPadding?: boolean }) => string;
};

describe('PDF ES2024/ES2025 runtime polyfills', () => {
  let saved: Record<string, unknown> = {};
  let savedUintCtor: unknown;

  const tracked: Array<{ target: Record<string, unknown>; key: string }> = [];


  afterEach(() => {
    // Универсальный откат свойств из последней группы тестов.
    if (tracked.length) {
      for (const { target, key } of tracked) {
        // Значение исходное сохранено в snapshotMap ниже.
        const orig = originalValues.get(target)?.get(key);
        if (orig === undefined) delete target[key];
        else target[key] = orig;
      }
      tracked.length = 0;
      originalValues = new Map();
    }
    for (const [k, v] of Object.entries(saved)) {
      if (k.startsWith('__target_')) continue;
      if (k === 'withResolvers' || k === 'try') {
        if (v === undefined) delete (Promise as unknown as Record<string, unknown>)[k];
        else (Promise as unknown as Record<string, unknown>)[k] = v;
      } else if (k === 'fromBase64') {
        if (v === undefined) delete (Uint8Array as unknown as Record<string, unknown>)['fromBase64'];
        else (Uint8Array as unknown as Record<string, unknown>)['fromBase64'] = v;
      } else {
        const uProto = Uint8Array.prototype as unknown as Record<string, unknown>;
        if (v === undefined) delete uProto[k];
        else uProto[k] = v;
      }
    }
    if (savedUintCtor === undefined) {
      delete (Uint8Array as unknown as Record<string, unknown>)['fromBase64'];
    } else {
      (Uint8Array as unknown as Record<string, unknown>)['fromBase64'] = savedUintCtor;
    }
    saved = {};
  });

  let originalValues = new Map<Record<string, unknown>, Map<string, unknown>>();
  const rememberDelete = (target: object, keys: string[]): void => {
    const t = target as Record<string, unknown>;
    if (!originalValues.has(t)) originalValues.set(t, new Map());
    for (const key of keys) {
      originalValues.get(t)!.set(key, t[key]);
      tracked.push({ target: t, key });
      delete t[key];
    }
  };


  it('ставит Promise.try, Promise.withResolvers, Uint8Array.toHex/toBase64/fromBase64, если их нет в браузере', async () => {
    const p = Promise as unknown as Record<string, unknown>;
    const uProto = Uint8Array.prototype as unknown as Record<string, unknown>;
    const uCtor = Uint8Array as unknown as Record<string, unknown>;

    saved = {
      withResolvers: p['withResolvers'],
      try: p['try'],
      toHex: uProto['toHex'],
      toBase64: uProto['toBase64'],
      fromBase64: uCtor['fromBase64']
    };
    savedUintCtor = uCtor['fromBase64'];

    // Моделируем браузер Chrome 118 (до появления этих API).
    delete p['withResolvers'];
    delete p['try'];
    delete uProto['toHex'];
    delete uProto['toBase64'];
    delete uCtor['fromBase64'];

    ensurePdfRuntimePolyfills();
    // Повторный вызов идемпотентен.
    ensurePdfRuntimePolyfills();

    const fromB64 = uCtor['fromBase64'] as (s: string) => Uint8Array;
    const bytes = new Uint8Array([0, 1, 15, 16, 254, 255]) as UintWithMethods;
    expect(bytes.toHex()).toBe('00010f10feff');
    expect(fromB64(bytes.toBase64())).toEqual(bytes);

    const big = new Uint8Array(70000).map((_, i) => i % 256) as UintWithMethods;
    expect(fromB64(big.toBase64()).length).toBe(70000);
    expect(big.toBase64({ omitPadding: true }).includes('=')).toBe(false);
    expect(big.toBase64({ alphabet: 'base64url' }).match(/[+/]/)).toBeNull();

    // Promise.try: синхронный вызов fn с аргументами, значение и ошибка → Promise.
    const promiseTry = p['try'] as (fn: (...a: number[]) => number, ...args: number[]) => Promise<number>;
    let calledSync = false;
    const resolved = await promiseTry(
      (a, b) => {
        calledSync = true;
        return a + b;
      },
      2,
      3
    );
    expect(calledSync).toBe(true);
    expect(resolved).toBe(5);
    await expect(
      promiseTry(() => {
        throw new Error('sync boom');
      })
    ).rejects.toThrow('sync boom');
    await expect(
      (p['try'] as (fn: () => Promise<string>) => Promise<string>)(async () => 'async-ok')
    ).resolves.toBe('async-ok');

    const withResolvers = p['withResolvers'] as () => {
      promise: Promise<number>;
      resolve: (v: number) => void;
    };
    const wr = withResolvers();
    wr.resolve(42);
    await expect(wr.promise).resolves.toBe(42);
  });

  it('ставит полный набор свежих методов коллекций, URL, Set, Array и Signal (как в pdf.js 6.5)', async () => {
    const mProto = Map.prototype as unknown as Record<string, unknown>;
    const wmProto = WeakMap.prototype as unknown as Record<string, unknown>;
    const setProto = Set.prototype as unknown as Record<string, unknown>;
    const arrProto = Array.prototype as unknown as Record<string, unknown>;
    const urlCtor = URL as unknown as Record<string, unknown>;
    const abCtor = AbortSignal as unknown as Record<string, unknown>;
    const objCtor = Object as unknown as Record<string, unknown>;
    const blobProto = Blob.prototype as unknown as Record<string, unknown>;

    rememberDelete(mProto, ['getOrInsert', 'getOrInsertComputed', 'getOrRemove']);
    rememberDelete(wmProto, ['getOrInsert', 'getOrInsertComputed', 'getOrRemove']);
    rememberDelete(setProto, ['intersection', 'union', 'difference', 'symmetricDifference', 'isSubsetOf', 'isSupersetOf', 'isDisjointFrom']);
    rememberDelete(arrProto, ['toSpliced', 'toReversed', 'toSorted', 'with']);
    rememberDelete(urlCtor, ['parse', 'canParse']);
    rememberDelete(abCtor, ['any']);
    rememberDelete(objCtor, ['hasOwn']);
    rememberDelete(blobProto, ['bytes']);
    rememberDelete(Response.prototype as object, ['bytes']);

    ensurePdfRuntimePolyfills();

    const map = new Map<string, unknown>();
    let calls = 0;
    const getOrInsComp = mProto['getOrInsertComputed'] as (this: Map<unknown, unknown>, k: unknown, fn: (k: unknown) => unknown) => unknown;
    const fn = getOrInsComp.bind(map);
    const v1 = fn('a', (k: unknown) => { calls++; return `val-${String(k)}`; });
    const v2 = fn('a', () => { calls++; return 'WRONG'; });
    expect(v1).toBe('val-a');
    expect(v2).toBe('val-a');
    expect(calls).toBe(1);
    const getOrIns = mProto['getOrInsert'] as (this: Map<unknown, unknown>, k: unknown, v: unknown) => unknown;
    expect(getOrIns.bind(map)('b', 7)).toBe(7);
    expect(map.get('b')).toBe(7);
    const getOrRem = mProto['getOrRemove'] as (this: Map<unknown, unknown>, k: unknown) => unknown;
    expect(getOrRem.bind(map)('b')).toBe(7);
    expect(map.has('b')).toBe(false);
    expect(getOrRem.bind(map)('missing')).toBeUndefined();
    expect(() => getOrInsComp.bind(map)('x', 123 as unknown as () => unknown)).toThrow(TypeError);

    // WeakMap тоже поддержан.
    const wm = new WeakMap<object, unknown>();
    const wKey = {};
    (wmProto['getOrInsertComputed'] as (this: WeakMap<object, unknown>, k: object, fn: () => unknown) => unknown).call(wm, wKey, () => 'w');
    expect(wm.get(wKey)).toBe('w');

    expect((setProto['intersection'] as (this: Set<number>, o: Set<number>) => Set<number>).call(new Set([1, 2, 3]), new Set([2, 3, 4]))).toEqual(new Set([2, 3]));
    expect((setProto['difference'] as (this: Set<number>, o: Set<number>) => Set<number>).call(new Set([1, 2, 3]), new Set([2]))).toEqual(new Set([1, 3]));
    expect((arrProto['toSpliced'] as (this: number[], s: number, dc: number, ...i: number[]) => number[]).call([1, 2, 3, 4], 1, 2, 9)).toEqual([1, 9, 4]);
    const nativeTs = arrProto['toSorted'] as (this: number[], f?: (a: number, b: number) => number) => number[];
    expect(nativeTs.call([3, 1, 2], (a, b) => a - b)).toEqual([1, 2, 3]);
    const arrTs = arrProto['toSorted'] as (this: number[], f?: (a: number, b: number) => number) => number[];
    expect(arrTs.call([3, 1, 2], (a, b) => a - b)).toEqual([1, 2, 3]);

    expect((urlCtor['parse'] as (u: string, b?: string) => URL | null)('/a', 'https://example.com/base')).toBeInstanceOf(URL);
    expect((urlCtor['parse'] as (u: string) => URL | null)('http://[broken')).toBeNull();

    const ac1 = new AbortController();
    const combined = (abCtor['any'] as (s: AbortSignal[]) => AbortSignal)([ac1.signal]);
    expect(combined.aborted).toBe(false);
    ac1.abort(new Error('abort-reason'));
    expect(combined.aborted).toBe(true);

    expect((objCtor['hasOwn'] as (o: object, k: string) => boolean)({ a: 1 }, 'a')).toBe(true);
    expect((objCtor['hasOwn'] as (o: object, k: string) => boolean)({ a: 1 }, 'toString')).toBe(false);

    const bBytes = await (blobProto['bytes'] as (this: Blob) => Promise<Uint8Array>).call(new Blob([new Uint8Array([1, 2, 3])]));
    expect(Array.from(bBytes)).toEqual([1, 2, 3]);
    const rBytesFn = (Response.prototype as unknown as Record<string, unknown>)['bytes'] as (this: Response) => Promise<Uint8Array>;
    const rBytes = await rBytesFn.call(new Response(new Uint8Array([4, 5])));
    expect(Array.from(rBytes)).toEqual([4, 5]);
  });

  it('Math.sumPrecise суммирует целые и дробные без ошибок округления и обрабатывает особые значения', () => {
    rememberDelete(Math, ['sumPrecise']);
    ensurePdfRuntimePolyfills();
    const sp = (Math as unknown as Record<string, unknown>)['sumPrecise'] as (it: Iterable<number>) => number;

    expect(sp([])).toBe(0);
    expect(sp([10, 20, 30, -5])).toBe(55);
    // Большие целые и точность: обычный sum дал бы потерю, Shewchuk — нет.
    const big = 2 ** 52;
    expect(sp([big, 1, 1, -big])).toBe(2);
    expect(sp([0.1, 0.2])).toBeCloseTo(0.3, 15);
    expect(Number.isNaN(sp([1, NaN]))).toBe(true);
    expect(sp([1, Infinity])).toBe(Infinity);
    expect(Number.isNaN(sp([Infinity, -Infinity]))).toBe(true);
    expect(Object.is(sp([-0, -0]), -0)).toBe(true);
    expect(Object.is(sp([-0, 0]), 0)).toBe(true);
    expect(() => sp('nope' as unknown as Iterable<number>)).toThrow(TypeError);
    expect(() => sp([1, 'x' as unknown as number])).toThrow(TypeError);
  });

  it('PDF engine указывает workerSrc на polyfill-wrapper (а не на голый pdf.worker.min.mjs)', () => {
    expect(PDFJS_WORKER_SRC).toBe('/assets/pdfjs/worker-loader.mjs');
  });
});
