import { describe, expect, it, vi } from 'vitest';
import { AuthError, HTTPError } from '../lib/api';
import {
  bulkConfirmLabel,
  bulkFailureMessage,
  bulkNoChangeMessage,
  bulkSuccessMessage,
  leavesInjectedSet,
  planMove,
  planVisibility,
  runSequential,
} from '../lib/variableBulk';

describe('runSequential', () => {
  it('runs one key at a time and reports progress before each attempt', async () => {
    const started: string[] = [];
    let release: () => void = () => {};
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const progress: number[] = [];
    const pending = runSequential(
      ['a', 'b'],
      async (key) => {
        started.push(key);
        if (key === 'a') await gate;
      },
      (completed) => progress.push(completed),
    );
    await Promise.resolve();
    expect(started).toEqual(['a']);
    expect(progress).toEqual([1]);
    release();
    await pending;
    expect(started).toEqual(['a', 'b']);
    expect(progress).toEqual([1, 2]);
  });

  it('continues after an ordinary HTTPError and records the failure', async () => {
    const seen: string[] = [];
    const result = await runSequential(['a', 'b', 'c', 'd', 'e'], async (key) => {
      seen.push(key);
      if (key === 'c') throw new HTTPError(500, 'store busy');
    });
    expect(seen).toEqual(['a', 'b', 'c', 'd', 'e']);
    expect(result.succeeded).toEqual(['a', 'b', 'd', 'e']);
    expect(result.failed).toEqual([{ key: 'c', error: expect.any(HTTPError) }]);
    expect(result.notAttempted).toEqual([]);
  });

  it('stops on status 423 and on AuthError, leaving the rest unattempted', async () => {
    const locked = await runSequential(['a', 'b', 'c'], async (key) => {
      if (key === 'b') throw new HTTPError(423, 'locked');
    });
    expect(locked.succeeded).toEqual(['a']);
    expect(locked.failed.map((item) => item.key)).toEqual(['b']);
    expect(locked.notAttempted).toEqual(['c']);

    const seen: string[] = [];
    const auth = await runSequential(['a', 'b', 'c'], async (key) => {
      seen.push(key);
      if (key === 'a') throw new AuthError('rejected');
    });
    expect(seen).toEqual(['a']);
    expect(auth.succeeded).toEqual([]);
    expect(auth.failed.map((item) => item.key)).toEqual(['a']);
    expect(auth.notAttempted).toEqual(['b', 'c']);
  });
});

describe('planners', () => {
  const variables = [
    { key: 'IN_PROD', set: 'prod', is_secret: true },
    { key: 'IN_DEV', set: 'dev', is_secret: false },
    { key: 'LOOSE', is_secret: false },
  ];

  it('skips variables already in the destination, including Unassigned', () => {
    expect(planMove(variables, ['IN_PROD', 'IN_DEV', 'GONE'], 'prod')).toEqual({
      toChange: ['IN_DEV'],
      skipped: ['IN_PROD'],
    });
    expect(planMove(variables, ['LOOSE', 'IN_DEV'], '')).toEqual({
      toChange: ['IN_DEV'],
      skipped: ['LOOSE'],
    });
  });

  it('skips variables already at the target visibility', () => {
    expect(planVisibility(variables, ['IN_PROD', 'IN_DEV', 'GONE'], true)).toEqual({
      toChange: ['IN_DEV'],
      skipped: ['IN_PROD'],
    });
    expect(planVisibility(variables, ['IN_DEV', 'LOOSE'], false)).toEqual({
      toChange: [],
      skipped: ['IN_DEV', 'LOOSE'],
    });
  });

  it('detects a move out of an injected set and ignores a different set', () => {
    const injected = [{ kind: 'secrets-set' as const, name: 'prod', field: 'secrets.sets' }];
    expect(leavesInjectedSet({ set: 'prod' }, injected)).toBe(true);
    expect(leavesInjectedSet({ set: 'dev' }, injected)).toBe(false);
    expect(leavesInjectedSet({}, injected)).toBe(false);
  });
});

describe('bulk messages', () => {
  it('uses singular and plural success text', () => {
    expect(bulkSuccessMessage('move', 10, 'prod')).toBe('Moved 10 variables to prod');
    expect(bulkSuccessMessage('move', 1, 'prod')).toBe('Moved 1 variable to prod');
    expect(bulkSuccessMessage('move', 2, '')).toBe('Moved 2 variables to Unassigned');
    expect(bulkSuccessMessage('delete', 1)).toBe('Deleted 1 variable');
    expect(bulkSuccessMessage('secret', 10)).toBe('Marked 10 variables secret');
    expect(bulkSuccessMessage('plaintext', 1)).toBe('Marked 1 variable plaintext');
  });

  it('names the key when a single variable is already in the target state', () => {
    expect(bulkNoChangeMessage('move', ['GITHUB_TOKEN'], 'prod')).toBe(
      'No changes: GITHUB_TOKEN is already in prod',
    );
    expect(bulkNoChangeMessage('move', ['GITHUB_TOKEN'], '')).toBe(
      'No changes: GITHUB_TOKEN is already unassigned',
    );
    expect(bulkNoChangeMessage('move', ['A', 'B'], 'prod')).toBe(
      'No changes: all 2 variables are already in prod',
    );
    expect(bulkNoChangeMessage('move', ['A', 'B'], '')).toBe(
      'No changes: all 2 variables are already unassigned',
    );
    expect(bulkNoChangeMessage('secret', ['A'])).toBe('No changes: A is already secret');
    expect(bulkNoChangeMessage('plaintext', ['A', 'B'])).toBe(
      'No changes: all 2 variables are already plaintext',
    );
  });

  it('puts the described error after the counts', () => {
    expect(bulkFailureMessage(4, 1, 'Move failed: store busy.')).toBe(
      '4 succeeded, 1 failed. Move failed: store busy.',
    );
    expect(bulkFailureMessage(1, 1, 'Delete failed: locked.', 3)).toBe(
      '1 succeeded, 1 failed, 3 not attempted. Delete failed: locked.',
    );
  });

  it('singularizes confirm labels except the plaintext mark', () => {
    expect(bulkConfirmLabel('Delete', 1)).toBe('Delete 1 variable');
    expect(bulkConfirmLabel('Delete', 10)).toBe('Delete 10 variables');
    expect(bulkConfirmLabel('Move', 2)).toBe('Move 2 variables');
    expect(bulkConfirmLabel('Mark', 3)).toBe('Mark 3 plaintext');
  });
});

describe('runSequential progress callback identity', () => {
  it('does not call progress when there is nothing to run', async () => {
    const onProgress = vi.fn();
    const result = await runSequential([], async () => {}, onProgress);
    expect(result).toEqual({ succeeded: [], failed: [], notAttempted: [] });
    expect(onProgress).not.toHaveBeenCalled();
  });
});
