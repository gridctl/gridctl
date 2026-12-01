import { describe, it, expect } from 'vitest';
import { escapeNonPrintable, escapedLines, shortPinHash } from '../lib/nonPrintable';

describe('escapeNonPrintable', () => {
  it('leaves printable text untouched', () => {
    expect(escapeNonPrintable('plain text stays, even with punctuation!')).toBe(
      'plain text stays, even with punctuation!',
    );
  });

  it('escapes common control characters with their named forms', () => {
    expect(escapeNonPrintable('line\nbreak\tand\rreturn')).toBe(
      'line\\nbreak\\tand\\rreturn',
    );
  });

  it('escapes bidi overrides and zero-width characters as unicode escapes', () => {
    expect(escapeNonPrintable('rtl‮override')).toBe('rtl\\u202eoverride');
    expect(escapeNonPrintable('zero​width')).toBe('zero\\u200bwidth');
    expect(escapeNonPrintable('bom﻿here')).toBe('bom\\ufeffhere');
  });

  it('escapes backslash so escape-looking text cannot spoof real escapes', () => {
    expect(escapeNonPrintable('back\\slash')).toBe('back\\\\slash');
    expect(escapeNonPrintable('fake \\u202e text')).toBe('fake \\\\u202e text');
  });

  it('escapes bidi isolates, ALM, and astral tag characters', () => {
    expect(escapeNonPrintable('a\u2066b\u2069c')).toBe('a\\u2066b\\u2069c');
    expect(escapeNonPrintable('x\u061cy')).toBe('x\\u061cy');
    expect(escapeNonPrintable('tag\u{e0041}char')).toBe('tag\\u{e0041}char');
  });

  it('escapes C0 controls', () => {
    expect(escapeNonPrintable('bell')).toBe('bell\\u0007');
  });
});

describe('escapedLines', () => {
  it('joins back to escapeNonPrintable for the required cases', () => {
    const samples = [
      'line\nbreak',
      'crlf\r\nnext',
      'lone\rreturn',
      'literal \\n not a newline',
      'sep\u2028line',
      '',
      'trailing\n',
      '\n',
      'a\n\nb',
      'zero\u200bwidth\nsecond',
    ];
    for (const sample of samples) {
      expect(escapedLines(sample).join('')).toBe(escapeNonPrintable(sample));
    }
  });

  it('keeps a newline marker on the segment that ended with one and drops the empty tail', () => {
    expect(escapedLines('hello\nworld')).toEqual(['hello\\n', 'world']);
    expect(escapedLines('hello\r\nworld')).toEqual(['hello\\r\\n', 'world']);
    expect(escapedLines('hello\n')).toEqual(['hello\\n']);
  });

  it('does not split on a lone CR, a line separator, or a literal backslash-n', () => {
    expect(escapedLines('a\rb')).toEqual(['a\\rb']);
    expect(escapedLines('a\u2028b')).toEqual(['a\\u2028b']);
    expect(escapedLines('a\u2029b')).toEqual(['a\\u2029b']);
    expect(escapedLines('a\\nb')).toEqual(['a\\\\nb']);
  });
});

describe('shortPinHash', () => {
  it('keeps the scheme prefix and truncates to 12 hex chars', () => {
    expect(shortPinHash('h2:947cd68fbf83c18ca75435e6730174418b91fd0e')).toBe('h2:947cd68fbf83');
  });

  it('handles legacy unprefixed hashes', () => {
    expect(shortPinHash('947cd68fbf83c18ca75435e6730174418b91fd0e')).toBe('947cd68fbf83');
  });

  it('passes short values through', () => {
    expect(shortPinHash('h2:short')).toBe('h2:short');
    expect(shortPinHash('')).toBe('');
  });
});
