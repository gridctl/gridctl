import { useCallback, useEffect } from 'react';
import { readPref, removePref, usePref, writePref } from './preferences';

// Single source of truth for the interface scale. The inline boot script in
// index.html duplicates UI_SCALE_ALLOWED and the 100-clears rule; keep the
// two lists identical.

export const UI_SCALE = {
  name: 'ui-text-scale',
  default: 100,
  min: 87.5,
  max: 150,
  step: 12.5,
} as const;

export const UI_SCALE_ALLOWED = [87.5, 100, 112.5, 125, 137.5, 150] as const;

type UiScalePercent = (typeof UI_SCALE_ALLOWED)[number];

function isAllowed(value: number): value is UiScalePercent {
  return (UI_SCALE_ALLOWED as readonly number[]).includes(value);
}

// Missing, non-numeric, out of range, or off-step values read as the default.
// A multiple of the step inside the range is kept, including "112.50".
export function parseUiScale(stored: string | null): UiScalePercent {
  if (stored == null || stored === '') return UI_SCALE.default;
  const parsed = Number(stored);
  if (!Number.isFinite(parsed) || !isAllowed(parsed)) return UI_SCALE.default;
  return parsed;
}

export function readUiScale(): UiScalePercent {
  return parseUiScale(readPref(UI_SCALE.name));
}

export function uiScaleFactor(): number {
  return readUiScale() / 100;
}

// At 100, clear the inline style so the stylesheet and the browser default
// apply. Never write a pixel value to the root.
export function applyUiScale(percent: number): void {
  const root = document.documentElement;
  const next = parseUiScale(String(percent));
  root.style.fontSize = next === UI_SCALE.default ? '' : `${next}%`;
}

function stepTo(percent: UiScalePercent, direction: 1 | -1): UiScalePercent {
  const index = UI_SCALE_ALLOWED.indexOf(percent);
  const next = index + direction;
  if (next < 0 || next >= UI_SCALE_ALLOWED.length) return percent;
  return UI_SCALE_ALLOWED[next];
}

export function useUiScale() {
  const stored = usePref(UI_SCALE.name);
  const percent = parseUiScale(stored);

  const increase = useCallback(() => {
    const next = stepTo(percent, 1);
    writePref(UI_SCALE.name, String(next));
    applyUiScale(next);
  }, [percent]);

  const decrease = useCallback(() => {
    const next = stepTo(percent, -1);
    writePref(UI_SCALE.name, String(next));
    applyUiScale(next);
  }, [percent]);

  const reset = useCallback(() => {
    removePref(UI_SCALE.name);
    applyUiScale(UI_SCALE.default);
  }, []);

  return {
    percent,
    increase,
    decrease,
    reset,
    isMin: percent <= UI_SCALE.min,
    isMax: percent >= UI_SCALE.max,
    isDefault: percent === UI_SCALE.default,
  };
}

// Re-assert the stored scale on mount and apply later changes, including a
// write from another window. Mount once beside useThemeSync.
export function useUiScaleSync(): void {
  const stored = usePref(UI_SCALE.name);
  useEffect(() => {
    applyUiScale(parseUiScale(stored));
  }, [stored]);
}
