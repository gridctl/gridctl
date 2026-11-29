import type { KeyboardEvent } from 'react';

// stepRadio moves a segmented radiogroup by one option and focuses that
// radio immediately. A plain arrow that the group does not apply still
// stops, so the variable list does not move. Modified arrows are ignored.
export function stepRadio(
  event: KeyboardEvent<HTMLButtonElement>,
  index: number,
  count: number,
  wrap: boolean,
): number | null {
  if (event.altKey || event.ctrlKey || event.metaKey) return null;
  const delta =
    event.key === 'ArrowRight' || event.key === 'ArrowDown'
      ? 1
      : event.key === 'ArrowLeft' || event.key === 'ArrowUp'
        ? -1
        : 0;
  if (delta === 0) return null;
  const next = index + delta;
  if (!wrap && (next < 0 || next >= count)) {
    event.preventDefault();
    event.stopPropagation();
    return null;
  }
  event.preventDefault();
  event.stopPropagation();
  const target = (next + count) % count;
  const radios = event.currentTarget.parentElement?.querySelectorAll<HTMLButtonElement>(
    '[role="radio"]',
  );
  radios?.[target]?.focus();
  return target;
}
