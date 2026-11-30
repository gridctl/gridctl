import { describe, it, expect } from 'vitest';
import { globToRegExp, planBulkAction } from '../lib/toolBulk';
import type { MCPServerStatus } from '../types';

function srv(name: string, tools: string[], toolWhitelist?: string[]): MCPServerStatus {
  return { name, tools, toolWhitelist } as unknown as MCPServerStatus;
}

describe('globToRegExp', () => {
  it('matches a trailing wildcard', () => {
    const re = globToRegExp('delete_*');
    expect(re.test('delete_row')).toBe(true);
    expect(re.test('delete_')).toBe(true);
    expect(re.test('list_rows')).toBe(false);
    expect(re.test('soft_delete_row')).toBe(false); // anchored
  });

  it('treats ? as a single char and escapes regex metachars', () => {
    expect(globToRegExp('get_?').test('get_x')).toBe(true);
    expect(globToRegExp('get_?').test('get_xy')).toBe(false);
    // A literal dot must not act as "any char".
    expect(globToRegExp('a.b').test('axb')).toBe(false);
    expect(globToRegExp('a.b').test('a.b')).toBe(true);
  });
});

describe('planBulkAction — expose-all', () => {
  it('targets only servers that currently restrict tools', () => {
    const servers = [
      srv('github', ['a', 'b'], ['a']), // restricts → change to []
      srv('atlassian', ['x'], []), // already expose-all → unchanged
      srv('gitlab', ['m', 'n']), // no whitelist → unchanged
    ];
    const plan = planBulkAction(servers, 'expose-all', '');
    expect(plan.entries).toEqual([{ name: 'github', tools: [], hidden: [], exposed: ['b'] }]);
    expect(plan.blocked).toEqual([]);
  });

  it('lists advertised tools that are not in the whitelist, sorted', () => {
    const plan = planBulkAction([srv('github', ['c', 'a', 'b'], ['a'])], 'expose-all', '');
    expect(plan.entries).toEqual([{ name: 'github', tools: [], hidden: [], exposed: ['b', 'c'] }]);
  });

  it('de-duplicates advertised tools that expose-all will newly expose', () => {
    const plan = planBulkAction([srv('github', ['c', 'b', 'a', 'b'], ['a'])], 'expose-all', '');
    expect(plan.entries).toEqual([{ name: 'github', tools: [], hidden: [], exposed: ['b', 'c'] }]);
  });

  it('keeps an entry with an empty exposed list when the whitelist already names every advertised tool', () => {
    const plan = planBulkAction([srv('s', ['a', 'b'], ['b', 'a'])], 'expose-all', '');
    expect(plan.entries).toEqual([{ name: 's', tools: [], hidden: [], exposed: [] }]);
  });
});

describe('planBulkAction — hide-pattern', () => {
  it('hides matching exposed tools and keeps the rest as an explicit whitelist', () => {
    const servers = [
      srv('github', ['create_issue', 'delete_issue', 'delete_repo']), // expose-all
    ];
    const plan = planBulkAction(servers, 'hide-pattern', 'delete_*');
    expect(plan.matchedTools).toBe(2);
    expect(plan.entries).toEqual([
      { name: 'github', tools: ['create_issue'], hidden: ['delete_issue', 'delete_repo'], exposed: [] },
    ]);
    expect(plan.blocked).toEqual([]);
  });

  it('operates on the currently-exposed set when a whitelist exists', () => {
    const servers = [srv('s', ['a', 'b', 'delete_x', 'delete_y'], ['a', 'delete_x'])];
    const plan = planBulkAction(servers, 'hide-pattern', 'delete_*');
    // Only delete_x is exposed-and-matching; delete_y is already hidden.
    expect(plan.matchedTools).toBe(1);
    expect(plan.entries).toEqual([{ name: 's', tools: ['a'], hidden: ['delete_x'], exposed: [] }]);
  });

  it('skips servers with no match', () => {
    const plan = planBulkAction([srv('s', ['a', 'b'])], 'hide-pattern', 'delete_*');
    expect(plan.entries).toEqual([]);
    expect(plan.matchedTools).toBe(0);
  });

  it('blocks (does not re-expose) a server whose every exposed tool matches', () => {
    // Hiding delete_* would leave zero exposed tools; [] = expose-all, so we
    // must refuse rather than silently re-expose everything.
    const servers = [srv('s', ['delete_a', 'delete_b'])];
    const plan = planBulkAction(servers, 'hide-pattern', 'delete_*');
    expect(plan.entries).toEqual([]);
    expect(plan.blocked).toEqual(['s']);
    expect(plan.matchedTools).toBe(0);
  });

  it('counts matches only on servers that get an entry when another server is blocked', () => {
    const servers = [
      srv('github', ['create_issue', 'delete_issue', 'delete_repo']),
      srv('s', ['delete_a']),
    ];
    const plan = planBulkAction(servers, 'hide-pattern', 'delete_*');
    expect(plan.entries).toEqual([
      { name: 'github', tools: ['create_issue'], hidden: ['delete_issue', 'delete_repo'], exposed: [] },
    ]);
    expect(plan.blocked).toEqual(['s']);
    expect(plan.matchedTools).toBe(2);
  });

  it('returns an empty plan for a blank pattern', () => {
    const plan = planBulkAction([srv('s', ['a'])], 'hide-pattern', '   ');
    expect(plan.entries).toEqual([]);
    expect(plan.matchedTools).toBe(0);
  });
});

describe('planBulkAction — disable-unused', () => {
  const WINDOW = 7 * 24 * 60 * 60 * 1000;
  const NOW = Date.parse('2026-07-26T12:00:00Z');
  const ctx = (usage: Record<string, Record<string, { calls: number; lastCalledAt?: string }>>) => ({
    usage,
    windowMs: WINDOW,
    now: NOW,
  });

  it('keeps used tools as an explicit whitelist and hides the unused rest', () => {
    const servers = [srv('github', ['used_a', 'stale_b', 'never_c'])];
    const plan = planBulkAction(
      servers,
      'disable-unused',
      '',
      ctx({
        github: {
          used_a: { calls: 2, lastCalledAt: '2026-07-26T00:00:00Z' },
          stale_b: { calls: 9, lastCalledAt: '2026-06-01T00:00:00Z' },
        },
      }),
    );
    expect(plan.entries).toEqual([
      { name: 'github', tools: ['used_a'], hidden: ['never_c', 'stale_b'], exposed: [] },
    ]);
    expect(plan.matchedTools).toBe(2);
    expect(plan.blocked).toEqual([]);
  });

  it('operates on the currently-exposed set when a whitelist exists', () => {
    // disabled_d is already whitelisted out; it must not count as unused.
    const servers = [srv('s', ['used_a', 'stale_b', 'disabled_d'], ['used_a', 'stale_b'])];
    const plan = planBulkAction(
      servers,
      'disable-unused',
      '',
      ctx({ s: { used_a: { calls: 1, lastCalledAt: '2026-07-26T00:00:00Z' } } }),
    );
    expect(plan.entries).toEqual([{ name: 's', tools: ['used_a'], hidden: ['stale_b'], exposed: [] }]);
    expect(plan.matchedTools).toBe(1);
  });

  it('blocks a server whose every exposed tool is unused', () => {
    const servers = [srv('cold', ['a', 'b'])];
    const plan = planBulkAction(servers, 'disable-unused', '', ctx({}));
    expect(plan.entries).toEqual([]);
    expect(plan.blocked).toEqual(['cold']);
    // Blocked servers contribute nothing to the count: the preview pairs it
    // with entries.length, so it must reflect only what the apply will do.
    expect(plan.matchedTools).toBe(0);
  });

  it('returns an empty plan without a usage snapshot (never guesses)', () => {
    const plan = planBulkAction([srv('s', ['a'])], 'disable-unused', '');
    expect(plan.entries).toEqual([]);
    expect(plan.blocked).toEqual([]);
    expect(plan.matchedTools).toBe(0);
  });

  it('skips servers with nothing unused', () => {
    const servers = [srv('busy', ['a'])];
    const plan = planBulkAction(
      servers,
      'disable-unused',
      '',
      ctx({ busy: { a: { calls: 4, lastCalledAt: '2026-07-26T00:00:00Z' } } }),
    );
    expect(plan.entries).toEqual([]);
    expect(plan.blocked).toEqual([]);
  });
});
