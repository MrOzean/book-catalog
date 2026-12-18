import { generateOPDSPassphrase, generateOPDSPassword } from './opds';
import { PASSPHRASE_WORDS } from './opds-words';

describe('generateOPDSPassword', () => {
  it('generates 16-char alphanumeric passwords with all 3 character classes for standard/off policies', () => {
    for (const policy of ['standard', 'off', '']) {
      const password = generateOPDSPassword(policy);
      expect(password).toMatch(/^[A-Za-z0-9]{16}$/);
      expect(password).toMatch(/[a-z]/);
      expect(password).toMatch(/[A-Z]/);
      expect(password).toMatch(/[0-9]/);
    }
  });

  it('generates 20-char alphanumeric passwords with at least 2 chars per class for strict policy', () => {
    for (let i = 0; i < 20; i += 1) {
      const password = generateOPDSPassword('strict');
      expect(password).toMatch(/^[A-Za-z0-9]{20}$/);
      expect(password.match(/[a-z]/g)!.length).toBeGreaterThanOrEqual(2);
      expect(password.match(/[A-Z]/g)!.length).toBeGreaterThanOrEqual(2);
      expect(password.match(/[0-9]/g)!.length).toBeGreaterThanOrEqual(2);
    }
  });

  it('generates distinct passwords', () => {
    const passwords = new Set(Array.from({ length: 20 }, () => generateOPDSPassword('strict')));
    expect(passwords.size).toBe(20);
  });
});

describe('generateOPDSPassphrase', () => {
  const wordPattern = PASSPHRASE_WORDS.join('|');
  const phrasePattern = new RegExp(`^(?:${wordPattern}){7}$`);
  const capitalizedWords = PASSPHRASE_WORDS.map((word) => word[0].toUpperCase() + word.slice(1));
  const strictPhrasePattern = new RegExp(`^(?:${capitalizedWords.join('|')}){7}[2-9]$`);

  it('keeps the word list clean and unambiguous', () => {
    expect(PASSPHRASE_WORDS.length).toBe(512);
    expect(new Set(PASSPHRASE_WORDS).size).toBe(512);
    for (const word of PASSPHRASE_WORDS) {
      expect(word).toMatch(/^[a-z]{3,8}$/);
    }
  });

  it('joins 7 lowercase dictionary words for standard/off policies', () => {
    for (const policy of ['standard', 'off', '']) {
      const passphrase = generateOPDSPassphrase(policy);
      expect(passphrase).toMatch(phrasePattern);
      expect(passphrase.length).toBeLessThanOrEqual(128);
    }
  });

  it('capitalizes words and appends a digit for strict policy (3 character classes)', () => {
    for (let i = 0; i < 10; i += 1) {
      const passphrase = generateOPDSPassphrase('strict');
      expect(passphrase).toMatch(strictPhrasePattern);
      expect(passphrase).toMatch(/[A-Z]/);
      expect(passphrase).toMatch(/[a-z]/);
      expect(passphrase).toMatch(/[0-9]/);
      expect(passphrase.length).toBeLessThanOrEqual(128);
    }
  });
});
