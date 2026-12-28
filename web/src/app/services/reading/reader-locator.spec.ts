import { fractionFromLocator, fractionLocator, isReaderLocator } from './reader-locator';

describe('reader-locator fraction', () => {
  it('builds and reads back a clamped fraction locator', () => {
    expect(fractionLocator(0.42)).toEqual({ type: 'fraction', fraction: 0.42 });
    expect(fractionLocator(-0.5)).toEqual({ type: 'fraction', fraction: 0 });
    expect(fractionLocator(1.4)).toEqual({ type: 'fraction', fraction: 1 });
    expect(isReaderLocator(fractionLocator(0.3))).toBe(true);

    expect(fractionFromLocator({ type: 'fraction', fraction: 2 })).toBe(1);
    expect(fractionFromLocator({ type: 'cfi', cfi: '/6/2' })).toBeNull();
    expect(fractionFromLocator({ type: 'fraction', fraction: '0.4' })).toBeNull();
    expect(fractionFromLocator(null)).toBeNull();
  });
});
