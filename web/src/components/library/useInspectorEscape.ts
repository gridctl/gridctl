import { useEffect } from 'react';
import { isModalDialogOpen, isTextInputTarget } from '../../lib/dom';

/**
 * Closes the open inspector on Escape. Does nothing when inactive, when the
 * key came from a text field, when a modal is open, when the target sits
 * inside a dialog, or when an earlier handler already claimed the event.
 * An inline review group claims Escape so it can close itself without
 * closing the inspector. Listens on window in the bubble phase so
 * ConfirmDialog and other layers that stop the event keep precedence.
 */
export function useInspectorEscape(active: boolean, onEscape: () => void): void {
  useEffect(() => {
    if (!active) return;
    const handler = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented) return;
      if (isTextInputTarget(event.target) || isModalDialogOpen()) return;
      if (event.target instanceof Element && event.target.closest('[role="dialog"], [role="alertdialog"]')) {
        return;
      }
      onEscape();
    };
    window.addEventListener('keydown', handler);
    return () => window.removeEventListener('keydown', handler);
  }, [active, onEscape]);
}
