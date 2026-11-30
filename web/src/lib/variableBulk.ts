import { AuthError, HTTPError, type Consumer, type Variable } from './api';

// Sequential bulk plans and the runner. Calls stay in order: each store write
// takes a file lock, and an encrypted store re-runs Argon2id, so parallel
// writes would pile up on that lock rather than finish sooner.

export interface BulkFailure {
  key: string;
  error: unknown;
}

export interface BulkResult {
  succeeded: string[];
  failed: BulkFailure[];
  notAttempted: string[];
}

export interface BulkPlan {
  toChange: string[];
  skipped: string[];
}

export type BulkProgress = (completed: number, total: number) => void;

// Sentinel for the Move select. A real set cannot use this name without
// colliding with the option; the inspector uses the same sentinel.
export const BULK_UNASSIGN_OPTION = '__unassign__';

export function isStopError(error: unknown): boolean {
  if (error instanceof AuthError) return true;
  return error instanceof HTTPError && error.status === 423;
}

// runSequential awaits each key before starting the next. A locked store or a
// rejected credential stops the batch; every other failure is recorded and
// the rest still run. Progress is the 1-based attempt about to start.
export async function runSequential(
  keys: readonly string[],
  fn: (key: string) => Promise<void>,
  onProgress?: BulkProgress,
): Promise<BulkResult> {
  const succeeded: string[] = [];
  const failed: BulkFailure[] = [];
  const notAttempted: string[] = [];
  const pending = [...keys];
  const total = pending.length;
  for (let index = 0; index < pending.length; index++) {
    const key = pending[index];
    onProgress?.(index + 1, total);
    try {
      await fn(key);
      succeeded.push(key);
    } catch (error) {
      failed.push({ key, error });
      if (isStopError(error)) {
        notAttempted.push(...pending.slice(index + 1));
        break;
      }
    }
  }
  return { succeeded, failed, notAttempted };
}

function byKey<T extends { key: string }>(variables: readonly T[]): Map<string, T> {
  return new Map(variables.map((variable) => [variable.key, variable]));
}

// planMove skips variables already in the destination. An empty destination
// is Unassigned. Keys absent from the list are dropped, not counted as skips.
export function planMove(
  variables: readonly Pick<Variable, 'key' | 'set'>[],
  checked: readonly string[],
  destination: string,
): BulkPlan {
  const known = byKey(variables);
  const toChange: string[] = [];
  const skipped: string[] = [];
  for (const key of checked) {
    const variable = known.get(key);
    if (!variable) continue;
    const current = variable.set ?? '';
    if (current === destination) skipped.push(key);
    else toChange.push(key);
  }
  return { toChange, skipped };
}

export function planVisibility(
  variables: readonly Pick<Variable, 'key' | 'is_secret'>[],
  checked: readonly string[],
  isSecret: boolean,
): BulkPlan {
  const known = byKey(variables);
  const toChange: string[] = [];
  const skipped: string[] = [];
  for (const key of checked) {
    const variable = known.get(key);
    if (!variable) continue;
    if (variable.is_secret === isSecret) skipped.push(key);
    else toChange.push(key);
  }
  return { toChange, skipped };
}

// Same test the inspector uses for "this variable's own set is injected".
export function leavesInjectedSet(
  variable: Pick<Variable, 'set'>,
  consumers: readonly Consumer[],
): boolean {
  return (
    variable.set !== undefined &&
    consumers.some((consumer) => consumer.kind === 'secrets-set' && consumer.name === variable.set)
  );
}

function noun(count: number): string {
  return count === 1 ? 'variable' : 'variables';
}

export function bulkSuccessMessage(
  kind: 'move' | 'delete' | 'secret' | 'plaintext',
  count: number,
  destination = '',
): string {
  switch (kind) {
    case 'move':
      return `Moved ${count} ${noun(count)} to ${destination === '' ? 'Unassigned' : destination}`;
    case 'delete':
      return `Deleted ${count} ${noun(count)}`;
    case 'secret':
      return `Marked ${count} ${noun(count)} secret`;
    case 'plaintext':
      return `Marked ${count} ${noun(count)} plaintext`;
  }
}

export function bulkNoChangeMessage(
  kind: 'move' | 'secret' | 'plaintext',
  keys: readonly string[],
  destination = '',
): string {
  if (keys.length === 1) {
    const key = keys[0];
    if (kind === 'move') {
      return destination === ''
        ? `No changes: ${key} is already unassigned`
        : `No changes: ${key} is already in ${destination}`;
    }
    return `No changes: ${key} is already ${kind === 'secret' ? 'secret' : 'plaintext'}`;
  }
  if (kind === 'move') {
    return destination === ''
      ? `No changes: all ${keys.length} variables are already unassigned`
      : `No changes: all ${keys.length} variables are already in ${destination}`;
  }
  return `No changes: all ${keys.length} variables are already ${kind === 'secret' ? 'secret' : 'plaintext'}`;
}

export function bulkFailureMessage(
  succeeded: number,
  failed: number,
  describedText: string,
  notAttempted = 0,
): string {
  const counts = notAttempted > 0
    ? `${succeeded} succeeded, ${failed} failed, ${notAttempted} not attempted`
    : `${succeeded} succeeded, ${failed} failed`;
  return `${counts}. ${describedText}`;
}

export function bulkConfirmLabel(verb: 'Delete' | 'Move' | 'Mark', count: number): string {
  if (verb === 'Mark') return `Mark ${count} plaintext`;
  return `${verb} ${count} ${noun(count)}`;
}
