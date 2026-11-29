import { useEffect, useLayoutEffect, useRef, type RefObject } from 'react';
import { useListNav } from '../../hooks/useListNav';
import { isModalDialogOpen, isTextInputTarget } from '../../lib/dom';

interface UseLibraryListKeysOptions {
  /** Visible items, in on-screen order. */
  names: readonly string[];
  selected: string | null;
  onSelect: (name: string) => void;
  /** Wraps the segment's cards or rows and nothing else, so file previews cannot match. */
  containerRef: RefObject<HTMLElement | null>;
  searchRef?: RefObject<HTMLInputElement | null>;
  /** Skills only. A bare `n` opens the new-skill editor. */
  onNew?: () => void;
  enabled?: boolean;
}

/**
 * Library list keys: `/` focuses search, j/k and the arrows move `?selected=`,
 * and `n` opens a new skill. Movement and `/` come from useListNav, which
 * already stands down in text fields and while a modal is open. `n` is bound
 * here because the shared hook has no slot for it.
 */
export function useLibraryListKeys({
  names,
  selected,
  onSelect,
  containerRef,
  searchRef,
  onNew,
  enabled = true,
}: UseLibraryListKeysOptions): void {
  const namesRef = useRef(names);
  const onSelectRef = useRef(onSelect);
  const onNewRef = useRef(onNew);
  const movedByKeys = useRef(false);
  useLayoutEffect(() => {
    namesRef.current = names;
    onSelectRef.current = onSelect;
    onNewRef.current = onNew;
  });

  const selectedIndex = selected == null ? -1 : names.indexOf(selected);
  const setSelectedIndex = (index: number) => {
    const name = namesRef.current[index];
    if (name === undefined) return;
    movedByKeys.current = true;
    onSelectRef.current(name);
  };

  useListNav({
    itemCount: names.length,
    selectedIndex,
    setSelectedIndex,
    onSlash: searchRef
      ? () => {
          const input = searchRef.current;
          if (!input) return;
          input.focus();
          input.select();
        }
      : undefined,
    enabled,
  });

  const hasNew = onNew !== undefined;
  useEffect(() => {
    if (!enabled || !hasNew) return;
    const handler = (event: KeyboardEvent) => {
      if (event.defaultPrevented) return;
      if (event.key !== 'n') return;
      if (event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return;
      if (isTextInputTarget(event.target)) return;
      if (isModalDialogOpen()) return;
      if (
        event.target instanceof HTMLElement &&
        event.target.closest('[role="dialog"], [role="alertdialog"]') !== null
      ) {
        return;
      }
      event.preventDefault();
      onNewRef.current?.();
    };
    document.addEventListener('keydown', handler);
    return () => document.removeEventListener('keydown', handler);
  }, [enabled, hasNew]);

  // After the render that follows a key move, scroll the newly selected card.
  // The lookup stays inside the list: the inspector's open file uses the same
  // marker, and a document-wide query would hit that button first.
  useEffect(() => {
    if (!movedByKeys.current) return;
    movedByKeys.current = false;
    const el = containerRef.current?.querySelector('[aria-current="true"]');
    if (el && typeof el.scrollIntoView === 'function') {
      el.scrollIntoView({ block: 'nearest' });
    }
  }, [selected, containerRef]);
}
