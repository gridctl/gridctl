import type { Consumer, Variable } from './api';
import { consumerCount } from '../components/vault/consumerHelpers';

// Sort vocabulary for the Variables list. Pure (no React, no clock) so the
// comparator is unit-testable and the workspace can memoize the derived list.

export type VariableSortKey = 'key' | 'type' | 'set' | 'changed' | 'usedBy';

export type SortDir = 'asc' | 'desc';

export const VARIABLE_SORT_COLUMNS: {
  id: VariableSortKey;
  label: string;
  defaultDir: SortDir;
}[] = [
  { id: 'key', label: 'key', defaultDir: 'asc' },
  { id: 'type', label: 'type', defaultDir: 'asc' },
  { id: 'set', label: 'set', defaultDir: 'asc' },
  { id: 'changed', label: 'changed', defaultDir: 'desc' },
  { id: 'usedBy', label: 'used by', defaultDir: 'desc' },
];

export function isVariableSortKey(value: unknown): value is VariableSortKey {
  return VARIABLE_SORT_COLUMNS.some((column) => column.id === value);
}

export function isSortDir(value: unknown): value is SortDir {
  return value === 'asc' || value === 'desc';
}

export interface ResolvedVariableSort {
  key: VariableSortKey;
  dir: SortDir;
}

// Invalid values, and used-by while the usage index is unknown, fall back to
// key ascending. An unknown index must not sort as zero uses.
export function resolveVariableSort(
  sortParam: string | null,
  dirParam: string | null,
  usageLoaded: boolean,
): ResolvedVariableSort {
  if (!isVariableSortKey(sortParam) || (sortParam === 'usedBy' && !usageLoaded)) {
    return { key: 'key', dir: 'asc' };
  }
  const column = VARIABLE_SORT_COLUMNS.find((item) => item.id === sortParam);
  const dir = isSortDir(dirParam) ? dirParam : (column?.defaultDir ?? 'asc');
  return { key: sortParam, dir };
}

// The default (key ascending) is omitted so a reload of a clean URL stays default.
export function variableSortSearchParams(
  key: VariableSortKey,
  dir: SortDir,
): { sort?: string; dir?: string } {
  if (key === 'key' && dir === 'asc') return {};
  return { sort: key, dir };
}

export function variableSortLabel(
  key: VariableSortKey,
  dir: SortDir,
  active: boolean,
): string {
  const column = VARIABLE_SORT_COLUMNS.find((item) => item.id === key);
  const name = column?.label ?? key;
  if (!active) return `Sort by ${name}`;
  if (key === 'changed') {
    return `Sort by changed, ${dir === 'desc' ? 'newest first' : 'oldest first'}`;
  }
  if (key === 'usedBy') {
    return `Sort by used by, ${dir === 'desc' ? 'most used first' : 'least used first'}`;
  }
  return `Sort by ${name}, ${dir === 'asc' ? 'ascending' : 'descending'}`;
}

type Sortable = Pick<Variable, 'key' | 'type' | 'set' | 'last_rotated'>;

function byKey(a: Sortable, b: Sortable): number {
  return a.key.localeCompare(b.key, undefined, { sensitivity: 'base' });
}

function stampMs(stamp: string | undefined): number | null {
  if (!stamp) return null;
  const ms = Date.parse(stamp);
  return Number.isNaN(ms) ? null : ms;
}

function directed(diff: number, dir: SortDir): number {
  if (diff === 0) return 0;
  return dir === 'asc' ? diff : -diff;
}

function compareChanged(a: Sortable, b: Sortable, dir: SortDir): number {
  const left = stampMs(a.last_rotated);
  const right = stampMs(b.last_rotated);
  // Missing and unparseable stamps sort last in both directions.
  if (left === null && right === null) return 0;
  if (left === null) return 1;
  if (right === null) return -1;
  return directed(left - right, dir);
}

function compareSet(a: Sortable, b: Sortable, dir: SortDir): number {
  const leftMissing = !a.set;
  const rightMissing = !b.set;
  // Unassigned sorts last in both directions, same rule as an unknown stamp.
  if (leftMissing && rightMissing) return 0;
  if (leftMissing) return 1;
  if (rightMissing) return -1;
  return directed(
    a.set!.localeCompare(b.set!, undefined, { sensitivity: 'base' }),
    dir,
  );
}

function compareUsed(
  a: Sortable,
  b: Sortable,
  dir: SortDir,
  usage: Record<string, Consumer[]>,
): number {
  return directed(consumerCount(usage[a.key]) - consumerCount(usage[b.key]), dir);
}

// sortVariables returns a copy. Ties break by key ascending, and that tiebreak
// is not reversed when the primary direction flips. usedBy while usage is
// unknown falls back to key ascending rather than treating every count as zero.
export function sortVariables<T extends Sortable>(
  variables: T[],
  key: VariableSortKey,
  dir: SortDir,
  usage: Record<string, Consumer[]>,
  usageLoaded: boolean,
): T[] {
  const effectiveKey: VariableSortKey = key === 'usedBy' && !usageLoaded ? 'key' : key;
  const effectiveDir: SortDir = key === 'usedBy' && !usageLoaded ? 'asc' : dir;
  const sorted = [...variables];
  sorted.sort((a, b) => {
    let primary = 0;
    switch (effectiveKey) {
      case 'key':
        primary = directed(byKey(a, b), effectiveDir);
        break;
      case 'type':
        primary = directed(
          a.type.localeCompare(b.type, undefined, { sensitivity: 'base' }),
          effectiveDir,
        );
        break;
      case 'set':
        primary = compareSet(a, b, effectiveDir);
        break;
      case 'changed':
        primary = compareChanged(a, b, effectiveDir);
        break;
      case 'usedBy':
        primary = compareUsed(a, b, effectiveDir, usage);
        break;
    }
    if (primary !== 0) return primary;
    return byKey(a, b);
  });
  return sorted;
}
