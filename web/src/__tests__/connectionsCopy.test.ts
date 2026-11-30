import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

// Vitest runs with cwd at web/.
const root = resolve(process.cwd(), '..');

describe('connections copy documentation', () => {
  it('names the empty and all-undetected connections states', () => {
    const doc = readFileSync(resolve(root, 'docs/troubleshooting.md'), 'utf8');
    expect(doc).not.toContain('No client registry available');
    expect(doc).toContain('"No clients available"');
    expect(doc).toContain('"Not detected on this machine"');
  });
});