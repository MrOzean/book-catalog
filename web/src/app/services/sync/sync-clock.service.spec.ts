import { TestBed } from '@angular/core/testing';

import { SyncClock } from './sync-clock.service';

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
});
