import { describe, expect, it } from 'vitest';
import type { Consumer, Variable } from '../lib/api';
import {
  resolveVariableSort,
  sortVariables,
  variableSortLabel,
  variableSortSearchParams,
} from '../lib/variableSort';

function variable(partial: Partial<Variable> & Pick<Variable, 'key'>): Variable {
  return {
    type: 'string',
    is_secret: true,
    ...partial,
  };
}

const usage: Record<string, Consumer[]> = {
  alpha: [{ kind: 'mcp-server', name: 'github', field: 'env.ALPHA' }],
  beta: [
    { kind: 'mcp-server', name: 'github', field: 'env.BETA' },
    { kind: 'resource', name: 'db', field: 'env.BETA' },
  ],
  scoped: [
    { kind: 'secrets-set', name: 'prod', field: 'secrets.sets', target: 'one', targetKind: 'mcp-server' },
    { kind: 'secrets-set', name: 'prod', field: 'secrets.sets', target: 'two', targetKind: 'mcp-server' },
  ],
};

describe('resolveVariableSort', () => {
  it('omits the default from the URL and restores it when the params are absent', () => {
    expect(variableSortSearchParams('key', 'asc')).toEqual({});
    expect(resolveVariableSort(null, null, true)).toEqual({ key: 'key', dir: 'asc' });
  });

  it('falls back to key ascending for an invalid sort or direction pair', () => {
    expect(resolveVariableSort('value', 'desc', true)).toEqual({ key: 'key', dir: 'asc' });
    expect(resolveVariableSort('nope', 'asc', true)).toEqual({ key: 'key', dir: 'asc' });
  });

  it('uses the column default when the direction is invalid', () => {
    expect(resolveVariableSort('changed', 'sideways', true)).toEqual({ key: 'changed', dir: 'desc' });
    expect(resolveVariableSort('type', null, true)).toEqual({ key: 'type', dir: 'asc' });
  });

  it('falls back to key ascending for used-by while usage is unknown', () => {
    expect(resolveVariableSort('usedBy', 'desc', false)).toEqual({ key: 'key', dir: 'asc' });
    expect(resolveVariableSort('usedBy', 'asc', true)).toEqual({ key: 'usedBy', dir: 'asc' });
  });
});

describe('variableSortLabel', () => {
  it('names the active direction in the terms the header speaks', () => {
    expect(variableSortLabel('changed', 'desc', true)).toBe('Sort by changed, newest first');
    expect(variableSortLabel('changed', 'asc', true)).toBe('Sort by changed, oldest first');
    expect(variableSortLabel('key', 'asc', true)).toBe('Sort by key, ascending');
    expect(variableSortLabel('usedBy', 'desc', true)).toBe('Sort by used by, most used first');
    expect(variableSortLabel('type', 'asc', false)).toBe('Sort by type');
  });
});

describe('sortVariables', () => {
  const rows = [
    variable({ key: 'zeta', set: 'Prod', last_rotated: '2026-11-01T00:00:00Z' }),
    variable({ key: 'alpha', set: 'dev', last_rotated: '2026-11-03T00:00:00Z' }),
    variable({ key: 'mid', set: 'dev', last_rotated: '2026-11-02T00:00:00Z' }),
    variable({ key: 'none' }),
    variable({ key: 'bad', last_rotated: 'not-a-date' }),
  ];

  it('sorts key and set case-insensitively, with key ascending as the tiebreak', () => {
    expect(sortVariables(rows, 'key', 'asc', {}, true).map((row) => row.key)).toEqual([
      'alpha',
      'bad',
      'mid',
      'none',
      'zeta',
    ]);
    expect(sortVariables(rows, 'key', 'desc', {}, true).map((row) => row.key)).toEqual([
      'zeta',
      'none',
      'mid',
      'bad',
      'alpha',
    ]);
    const bySet = sortVariables(rows, 'set', 'asc', {}, true).map((row) => row.key);
    expect(bySet.slice(0, 3)).toEqual(['alpha', 'mid', 'zeta']);
    expect(bySet.slice(3)).toEqual(['bad', 'none']);
    expect(sortVariables(rows, 'set', 'desc', {}, true).map((row) => row.key).slice(-2)).toEqual([
      'bad',
      'none',
    ]);
  });

  it('sorts changed newest or oldest first and keeps unknown stamps last either way', () => {
    expect(sortVariables(rows, 'changed', 'desc', {}, true).map((row) => row.key)).toEqual([
      'alpha',
      'mid',
      'zeta',
      'bad',
      'none',
    ]);
    expect(sortVariables(rows, 'changed', 'asc', {}, true).map((row) => row.key)).toEqual([
      'zeta',
      'mid',
      'alpha',
      'bad',
      'none',
    ]);
  });

  it('sorts used-by by consumerCount and does not treat unknown usage as zero', () => {
    const counted = [
      variable({ key: 'alpha' }),
      variable({ key: 'beta' }),
      variable({ key: 'scoped' }),
      variable({ key: 'bare' }),
    ];
    expect(sortVariables(counted, 'usedBy', 'desc', usage, true).map((row) => row.key)).toEqual([
      'beta',
      'alpha',
      'scoped',
      'bare',
    ]);
    expect(sortVariables(counted, 'usedBy', 'asc', usage, true).map((row) => row.key)).toEqual([
      'bare',
      'alpha',
      'scoped',
      'beta',
    ]);
    expect(sortVariables(counted, 'usedBy', 'desc', usage, false).map((row) => row.key)).toEqual([
      'alpha',
      'bare',
      'beta',
      'scoped',
    ]);
  });

  it('does not mutate the input', () => {
    const input = [variable({ key: 'b' }), variable({ key: 'a' })];
    sortVariables(input, 'key', 'asc', {}, true);
    expect(input.map((row) => row.key)).toEqual(['b', 'a']);
  });
});
