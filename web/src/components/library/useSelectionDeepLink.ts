import { useEffect, useRef } from 'react';
import { showToast } from '../ui/Toast';

interface SelectionDeepLinkOptions {
  /** The `?selected=` value, or null when the parameter is absent. */
  selected: string | null;
  /** True once the segment's own list fetch has settled with data. */
  loaded: boolean;
  /** True when `selected` names an item in that list. */
  exists: boolean;
  /** Singular kind, as in `Skill "x" not found`. */
  kindLabel: string;
  onClear: () => void;
}

/**
 * Resolves `?selected=` once the segment's list has loaded. A value that
 * names nothing toasts and clears the parameter. The check runs once per
 * value and resets when the parameter is removed, so a later link to the
 * same missing name toasts again.
 */
export function useSelectionDeepLink({
  selected,
  loaded,
  exists,
  kindLabel,
  onClear,
}: SelectionDeepLinkOptions): void {
  const lastResolvedRef = useRef<string | null>(null);

  useEffect(() => {
    if (!selected) {
      lastResolvedRef.current = null;
      return;
    }
    if (!loaded || lastResolvedRef.current === selected) return;
    lastResolvedRef.current = selected;
    if (!exists) {
      showToast('error', `${kindLabel} "${selected}" not found`);
      onClear();
    }
  }, [selected, loaded, exists, kindLabel, onClear]);
}
