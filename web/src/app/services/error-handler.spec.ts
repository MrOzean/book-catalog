import { isBenignError } from './error-handler';

describe('isBenignError', () => {
  it('filters ResizeObserver loop errors in any wrapping', () => {
    expect(isBenignError(new Error('ResizeObserver loop completed with undelivered notifications'))).toBe(true);
    expect(
      isBenignError(
        new Error('An ErrorEvent with no error occurred. See Error.cause for details: ' +
          'ResizeObserver loop completed with undelivered notifications.')
      )
    ).toBe(true);
    expect(isBenignError(new Error('ResizeObserver loop limit exceeded'))).toBe(true);
    expect(isBenignError(new Error('wrapper', { cause: new Error('ResizeObserver loop') }))).toBe(true);
  });

  it('passes real errors through', () => {
    expect(isBenignError(new Error('Http failure 500'))).toBe(false);
    expect(isBenignError('plain string failure')).toBe(false);
    expect(isBenignError(undefined)).toBe(false);
  });
});
