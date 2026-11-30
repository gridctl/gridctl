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

  it('records the connections workspace change under Unreleased features', () => {
    const log = readFileSync(resolve(root, 'CHANGELOG.md'), 'utf8');
    const unreleased = log.split('## [Unreleased]')[1]?.split(/\n## \[/)[0] ?? '';
    expect(unreleased).toContain('### Features');
    const features = unreleased.split('### Features')[1]?.split(/\n### /)[0] ?? '';
    expect(features).toContain('Not detected on this machine');
    expect(features).toContain('failed copy');
  });
});