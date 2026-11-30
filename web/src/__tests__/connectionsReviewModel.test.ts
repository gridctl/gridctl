import { describe, expect, it } from 'vitest';
import type { ClientUnlinkPreview, ContextClientStatus } from '../lib/api';
import {
  appliedChangesSummary,
  syncActionText,
  unlinkPreviewNote,
  unsyncConsequence,
  unsyncDriftWarning,
} from '../components/connections/connectionsModel';

function context(overrides: Partial<ContextClientStatus>): ContextClientStatus {
  return {
    slug: 'claude-code',
    name: 'Claude Code',
    supported: true,
    available: true,
    state: 'in-sync',
    target_path: '/home/u/.claude/CLAUDE.md',
    ...overrides,
  };
}

function unlink(overrides: Partial<ClientUnlinkPreview>): ClientUnlinkPreview {
  return {
    client: 'claude',
    serverName: 'gridctl',
    detected: true,
    declared: true,
    action: 'would-remove',
    before: '{}',
    after: '{}\n',
    ...overrides,
  };
}

describe('unlinkPreviewNote', () => {
  it('says nothing extra when the config would change', () => {
    expect(unlinkPreviewNote(unlink({ before: 'a', after: 'b' }))).toBeNull();
  });

  it('explains an already-gone entry and mentions the declaration only when declared', () => {
    expect(unlinkPreviewNote(unlink({ before: '{}', after: '{}' }))?.text).toContain('link: declaration');
    expect(unlinkPreviewNote(unlink({ before: '{}', after: '{}', declared: false }))?.text).not.toContain('link:');
  });

  it('warns when Apply will report an error', () => {
    expect(unlinkPreviewNote(unlink({ action: 'not-linked', declared: false }))?.text).toBe(
      'This client is neither linked nor declared. Apply will report an error for it.',
    );
  });

  it('describes a client that is not installed, and mentions the declaration only when declared', () => {
    expect(unlinkPreviewNote(unlink({ action: 'not-detected', detected: false, declared: true }))?.text).toBe(
      'This client is not installed here. Any ownership record gridctl holds for it and the link: declaration are removed.',
    );
    const undeclared = unlinkPreviewNote(unlink({ action: 'not-detected', detected: false, declared: false }));
    expect(undeclared?.tone).toBe('warning');
    expect(undeclared?.text).toBe(
      'This client is not installed here. Any ownership record gridctl holds for it is removed. Apply reports an error if gridctl holds no record.',
    );
    expect(undeclared?.text).not.toContain('link:');
  });

  it('styles an engine error as the detail', () => {
    const note = unlinkPreviewNote(unlink({ action: 'error', detail: 'cannot read config' }));
    expect(note?.tone).toBe('error');
    expect(note?.text).toBe('cannot read config');
    expect(unlinkPreviewNote(unlink({ action: 'error', detail: '' }))?.text).toBe('Unlink preview failed.');
  });

  it('passes refused detail and remediation through verbatim', () => {
    const note = unlinkPreviewNote(unlink({
      action: 'skipped-drift',
      detail: 'edited since write',
      remediation: 'adopt it',
    }));
    expect(note?.text).toBe('This unlink will be refused.');
    expect(note?.detail).toBe('edited since write');
    expect(note?.remediation).toBe('adopt it');
  });
});

describe('unsyncConsequence', () => {
  it('says a dedicated file is deleted', () => {
    expect(unsyncConsequence(context({ strategy: 'dedicated-file' }))).toContain('deletes this file');
  });

  it('does not claim one path is deleted in multi-file mode', () => {
    const text = unsyncConsequence(context({ mode: 'multi-file', strategy: 'dedicated-file' }));
    expect(text).toContain('each rule file');
    expect(text).toContain('~/.gridctl/project-backups/context/');
    expect(text).not.toContain('deletes this file');
  });

  it('describes shim and block removal, and falls back otherwise', () => {
    expect(unsyncConsequence(context({ strategy: 'block' }))).toContain('managed section');
    expect(unsyncConsequence(context({ strategy: 'import-shim' }))).toContain('managed section');
    expect(unsyncConsequence(context({ strategy: 'unknown' }))).toContain('after a backup');
  });

  it('warns that drifted edits are removed', () => {
    expect(unsyncDriftWarning()).toContain('edited after gridctl wrote it');
  });
});

describe('syncActionText', () => {
  it('uses plain words for dry-run actions', () => {
    expect(syncActionText('would-create')).toBe('will be created');
    expect(syncActionText('would-update')).toBe('will be updated');
    expect(syncActionText('would-remove')).toBe('will be removed');
    expect(syncActionText('unchanged')).toBe('already up to date');
    expect(syncActionText('skipped-drift')).toBe('skipped: edited since last sync');
    expect(syncActionText('error', 'disk full')).toBe('disk full');
  });
});

describe('appliedChangesSummary', () => {
  it('capitalizes the first verb and lists up to four', () => {
    expect(appliedChangesSummary([
      { name: 'Grok Build', enable: true },
      { name: 'Claude Desktop', enable: false },
    ])).toBe('Linked Grok Build, unlinked Claude Desktop');
  });

  it('stops after four and counts the rest', () => {
    const items = ['A', 'B', 'C', 'D', 'E', 'F'].map((name) => ({ name, enable: true }));
    expect(appliedChangesSummary(items)).toBe('Linked A, linked B, linked C, linked D, and 2 more');
  });
});
