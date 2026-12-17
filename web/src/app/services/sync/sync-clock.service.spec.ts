import { TestBed } from '@angular/core/testing';

import { compareHlc, SyncClock } from './sync-clock.service';

describe('SyncClock', () => {
  let clock: SyncClock;

  beforeEach(() => {
    TestBed.configureTestingModule({});
    clock = TestBed.inject(SyncClock);
    clock.resetForTests();
  });

  afterEach(() => clock.resetForTests());

  it('applies the server time offset from sync responses', () => {
    const serverNow = Date.now() + 3_600_000;
    clock.observe(new Date(serverNow).toISOString());
    const localNow = Date.parse(clock.now());
    expect(Math.abs(localNow - serverNow)).toBeLessThan(2_000);
  });

  it('ignores missing and malformed serverTime', () => {
    const before = Date.parse(clock.now());
    clock.observe(undefined);
    clock.observe('');
    clock.observe('not-a-date');
    expect(Math.abs(Date.parse(clock.now()) - before)).toBeLessThan(2_000);
  });

  it('produces monotonic HLC stamps and advances logical counter on equal physical time', () => {
    const first = clock.stamp();
    const second = clock.stamp();
    expect(compareHlc(second.hlc, first.hlc)).toBe(1);
    expect(Date.parse(second.updatedAt)).toBeGreaterThanOrEqual(Date.parse(first.updatedAt));
  });

  it('keeps causal order after receive even when the wall clock is far behind', () => {
    const realNow = Date.now();
    const nowSpy = vi.spyOn(Date, 'now').mockReturnValue(realNow);
    try {
      const serverPhysical = (BigInt(realNow) + 3_600_000n) * 1_000_000n;
      const serverHlc = `${serverPhysical.toString().padStart(20, '0')}:000000000:server`;
      clock.observeHlc(serverHlc, null);
      // Часы устройства ушли на час назад — следующий stamp всё равно позже серверного.
      nowSpy.mockReturnValue(realNow - 3_600_000);
      const local = clock.stamp();
      expect(compareHlc(local.hlc, serverHlc)).toBe(1);
    } finally {
      nowSpy.mockRestore();
    }
  });
});
