import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

const root = join(dirname(fileURLToPath(import.meta.url)), '../../..');

describe('variable consequence docs', () => {
  it('records the whitespace change and the lock confirmation', () => {
    const changelog = readFileSync(join(root, 'CHANGELOG.md'), 'utf8');
    const start = changelog.indexOf('## [Unreleased]');
    const next = changelog.indexOf('\n## [', start + 1);
    const unreleased = changelog.slice(start, next === -1 ? undefined : next);
    expect(unreleased).toContain('no longer remove leading and trailing whitespace');
    expect(unreleased).toContain('trimmed value');
    expect(unreleased).toContain('without the padding');

    const trouble = readFileSync(join(root, 'docs/troubleshooting.md'), 'utf8');
    expect(trouble).toContain(
      'The UI asks for confirmation unless the store was unlocked through the API.',
    );
  });
});
