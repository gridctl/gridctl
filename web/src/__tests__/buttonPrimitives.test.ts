import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

const srcRoot = join(dirname(fileURLToPath(import.meta.url)), '..');
const repoRoot = join(srcRoot, '../..');

function source(path: string): string {
  return readFileSync(path, 'utf8');
}

describe('button primitive source contracts', () => {
  it('keeps focus classes off Button, IconButton, and ConfirmDialog', () => {
    const files = [
      'components/ui/Button.tsx',
      'components/ui/IconButton.tsx',
      'components/ui/ConfirmDialog.tsx',
    ];
    const hits = files.flatMap((file) => {
      const text = source(join(srcRoot, file));
      return [...text.matchAll(/outline-none|focus:ring|focus:border/g)].map((match) => `${file}: ${match[0]}`);
    });
    expect(hits).toEqual([]);
  });

  it('migrates the shared dialogs and zoom controls off raw buttons', () => {
    const files = [
      'components/ui/ConfirmDialog.tsx',
      'components/ui/Modal.tsx',
      'components/ui/SlideOver.tsx',
      'components/ui/ZoomControls.tsx',
    ];
    const hits = files.flatMap((file) => {
      const text = source(join(srcRoot, file));
      return [...text.matchAll(/<button/g)].map(() => file);
    });
    expect(hits).toEqual([]);
  });

  it('leaves only the ClientGroup disclosure as a raw button in ResetDialog', () => {
    const text = source(join(srcRoot, 'components/system/ResetDialog.tsx'));
    expect([...text.matchAll(/<button/g)]).toHaveLength(1);
    expect(text).toContain('variant="secondary"');
    expect(text).toContain('variant="outline-danger"');
    expect(text).toContain('variant="danger"');
    expect(text).toContain('variant="soft-primary"');
  });

  it('passes the access editor close name from AccessLens', () => {
    const text = source(join(srcRoot, 'components/stack/AccessLens.tsx'));
    expect(text).toContain('closeLabel="Close access editor"');
  });

  it('documents Button and the IconButton sizes', () => {
    const readme = source(join(srcRoot, 'components/README.md'));
    const buttonRow = readme.split('\n').find((line) => line.startsWith('| `Button` |'));
    expect(buttonRow).toBeDefined();
    expect(buttonRow).toContain('type="button"');
    expect(buttonRow).toContain('`xs`');
    expect(buttonRow).toContain('`sm`');
    expect(buttonRow).toContain('`md`');
    expect(buttonRow).toContain('`lg`');
    expect(buttonRow).toContain('soft-primary');
    expect(buttonRow).toContain('flat');
    expect(buttonRow).toContain(':focus-visible');

    const iconRow = readme.split('\n').find((line) => line.startsWith('| `IconButton` |'));
    expect(iconRow).toContain('24 px');
    expect(iconRow).toContain('32 px');
    expect(iconRow).toContain('36 px');
    expect(iconRow).toContain('44 px');
    expect(iconRow).toContain('spinning');
    expect(iconRow).toContain('aria-busy');
    expect(iconRow).toContain('default');
  });

  it('records one changelog entry under Unreleased', () => {
    const changelog = source(join(repoRoot, 'CHANGELOG.md'));
    const unreleased = changelog.split(/^## /m)[1];
    expect(unreleased.startsWith('[Unreleased]')).toBe(true);
    const changed = unreleased.split(/^### /m).find((section) => section.startsWith('Changed'));
    expect(changed).toBeDefined();
    expect(changed).toContain('solid red button');
    expect(changed).toContain('zoom reset button is named');
    expect(changed).not.toContain('Close access editor');
  });
});
