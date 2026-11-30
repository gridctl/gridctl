import { describe, expect, it } from 'vitest';
import type { Consumer, Variable } from '../lib/api';
import { buildVariableExport, variableExportFilename } from '../lib/variableExport';

const now = new Date('2026-11-22T18:04:05.000Z');

describe('variableExportFilename', () => {
  it('matches the log export timestamp shape', () => {
    expect(variableExportFilename(now)).toBe('gridctl-variables-2026-11-22T18-04-05.json');
  });
});

describe('buildVariableExport', () => {
  const consumers: Consumer[] = [
    { kind: 'mcp-server', name: 'github', field: 'env.GITHUB_TOKEN' },
    {
      kind: 'secrets-set',
      name: 'prod',
      field: 'secrets.sets',
      target: 'github',
      targetKind: 'mcp-server',
    },
  ];

  it('copies the allowlisted fields and never a value', () => {
    const leaked = 'super-secret-value-xyz';
    const input = [
      {
        key: 'GITHUB_TOKEN',
        type: 'string' as const,
        is_secret: true,
        set: 'prod',
        description: 'token',
        docs: 'https://example.test',
        example: 'ghp_example',
        deprecated: '',
        last_rotated: '2026-11-01T10:00:00Z',
        value: leaked,
        password: leaked,
      },
      {
        key: 'LOOSE',
        type: 'number' as const,
        is_secret: false,
        value: leaked,
      },
    ];
    const doc = buildVariableExport(
      input as Variable[],
      { GITHUB_TOKEN: consumers },
      true,
      now,
    );
    const serialized = JSON.stringify(doc, null, 2);
    expect(serialized).not.toContain(leaked);
    expect(serialized).not.toContain('"value"');
    expect(serialized).toContain('\n  "version": 1');
    expect(doc).toEqual({
      version: 1,
      exported_at: '2026-11-22T18:04:05.000Z',
      count: 2,
      usage_known: true,
      variables: [
        {
          key: 'GITHUB_TOKEN',
          type: 'string',
          is_secret: true,
          set: 'prod',
          description: 'token',
          docs: 'https://example.test',
          example: 'ghp_example',
          deprecated: '',
          last_rotated: '2026-11-01T10:00:00Z',
          used_by: 2,
          consumers: [
            { kind: 'mcp-server', name: 'github', field: 'env.GITHUB_TOKEN' },
            {
              kind: 'secrets-set',
              name: 'prod',
              field: 'secrets.sets',
              target: 'github',
              targetKind: 'mcp-server',
            },
          ],
        },
        {
          key: 'LOOSE',
          type: 'number',
          is_secret: false,
          set: null,
          description: '',
          docs: '',
          example: '',
          deprecated: '',
          last_rotated: null,
          used_by: 0,
          consumers: [],
        },
      ],
    });
  });

  it('does not present unknown usage as zero', () => {
    const doc = buildVariableExport(
      [{ key: 'GITHUB_TOKEN', type: 'string', is_secret: true }],
      { GITHUB_TOKEN: consumers },
      false,
      now,
    );
    expect(doc.usage_known).toBe(false);
    expect(doc.variables[0].used_by).toBeNull();
    expect(doc.variables[0].consumers).toBeNull();
  });

  it('counts a scoped set once while still listing each consumer', () => {
    const scoped: Consumer[] = [
      { kind: 'secrets-set', name: 'prod', field: 'secrets.sets', target: 'one', targetKind: 'mcp-server' },
      { kind: 'secrets-set', name: 'prod', field: 'secrets.sets', target: 'two', targetKind: 'mcp-server' },
    ];
    const doc = buildVariableExport(
      [{ key: 'TOKEN', type: 'string', is_secret: true, set: 'prod' }],
      { TOKEN: scoped },
      true,
      now,
    );
    expect(doc.variables[0].used_by).toBe(1);
    expect(doc.variables[0].consumers).toHaveLength(2);
  });
});
