import { createElement, useEffect, useLayoutEffect, useRef } from 'react';
import { CheckCircle2, Copy, Download, RefreshCw, ShieldAlert, Trash2 } from 'lucide-react';
import { useCommandRegistry } from '../../hooks/useCommandRegistry';
import { showToast } from '../ui/Toast';
import { PINS_APPROVE_KEYS } from '../../lib/shortcuts';
import type { PaletteCommand } from '../../types/palette';
import {
  APPROVE_BUTTON_ID,
  COPY_HASH_BUTTON_ID,
  EXPORT_BUTTON_ID,
  REVERIFY_BUTTON_ID,
} from './PinsDriftSection';
import { RESET_BUTTON_ID } from './PinsServerDetail';

interface UsePinsCommandsOptions {
  activeServerName: string;
  toggleAttention: () => void;
  toggleFindingsOnly: () => void;
}

const NOT_READY = 'Not ready yet; the panel is still loading';

// The tooltip stays mounted while closed, so its text is the button's reason
// even before the bubble opens.
function describedReason(el: HTMLButtonElement): string | null {
  const ids = el.getAttribute('aria-describedby');
  if (!ids) return null;
  const text = ids
    .split(/\s+/)
    .map((id) => document.getElementById(id)?.textContent?.trim() ?? '')
    .filter((part) => part !== '')
    .join(' ');
  return text || null;
}

// clickById dispatches through the rendered button so every entry point runs
// the same gated handler (the approve confirmation, the loaded-diff guards).
// A missing button means the action does not apply to the current selection.
// Native disabled means the panel is still loading. aria-disabled means the
// button named its own reason; do not click it.
function clickById(id: string, missingMessage: string): void {
  const el = document.getElementById(id);
  if (!(el instanceof HTMLButtonElement)) {
    showToast('warning', missingMessage);
    return;
  }
  if (el.disabled) {
    showToast('warning', NOT_READY);
    return;
  }
  if (el.getAttribute('aria-disabled') === 'true') {
    showToast('warning', describedReason(el) ?? NOT_READY);
    return;
  }
  el.click();
}

// approveChordHandler runs Ctrl/Cmd+Enter through the rendered Approve button.
// Text inputs are not exempt: the reason and evidence fields sit next to the
// button, and the chord submits from them. Dialogs keep their own keys, and on
// a link the chord is the browser's open-in-new-tab gesture. A held chord
// approves once: auto-repeat keydowns are cancelled and do nothing.
function approveChordHandler(e: KeyboardEvent): void {
  if (e.defaultPrevented || e.key !== 'Enter' || e.altKey) return;
  if (!e.metaKey && !e.ctrlKey) return;
  const target = e.target;
  if (
    target instanceof Element &&
    target.closest('[role="dialog"], [role="alertdialog"], a[href]') !== null
  ) {
    return;
  }
  const el = document.getElementById(APPROVE_BUTTON_ID);
  if (!(el instanceof HTMLButtonElement) || el.disabled || el.getAttribute('aria-disabled') === 'true') return;
  e.preventDefault();
  if (e.repeat) return;
  el.click();
}

/**
 * Workspace-scoped palette commands for /pins, plus the Ctrl/Cmd+Enter
 * approve chord. Registered once on mount (live
 * values are read through refs so poll-driven re-renders never churn the
 * registry), unregistered on unmount so other workspaces never see them.
 */
export function usePinsCommands({
  activeServerName,
  toggleAttention,
  toggleFindingsOnly,
}: UsePinsCommandsOptions): void {
  const { registerCommands, unregisterCommands } = useCommandRegistry();

  const serverRef = useRef(activeServerName);
  const attentionRef = useRef(toggleAttention);
  const findingsRef = useRef(toggleFindingsOnly);
  useLayoutEffect(() => {
    serverRef.current = activeServerName;
    attentionRef.current = toggleAttention;
    findingsRef.current = toggleFindingsOnly;
  });

  useEffect(() => {
    const commands: PaletteCommand[] = [
      {
        id: 'pins:approve',
        label: 'Pins: Approve Current Drift',
        section: 'pins',
        workspaces: ['pins'],
        icon: createElement(CheckCircle2, { size: 14 }),
        keywords: ['approve', 'drift', 'repin', 'accept'],
        shortcut: PINS_APPROVE_KEYS,
        onSelect: () =>
          clickById(APPROVE_BUTTON_ID, 'No reviewable drift on the selected item'),
      },
      {
        id: 'pins:reverify',
        label: 'Pins: Re-verify Selected MCP Server',
        section: 'pins',
        workspaces: ['pins'],
        icon: createElement(RefreshCw, { size: 14 }),
        keywords: ['verify', 'refresh', 'recompute', 'diff', 'server'],
        onSelect: () => clickById(REVERIFY_BUTTON_ID, 'No MCP server selected'),
      },
      {
        id: 'pins:export-diff',
        label: 'Pins: Export Drift Diff as JSON',
        section: 'pins',
        workspaces: ['pins'],
        icon: createElement(Download, { size: 14 }),
        keywords: ['export', 'download', 'json', 'audit'],
        onSelect: () => clickById(EXPORT_BUTTON_ID, 'No drift diff to export'),
      },
      {
        id: 'pins:copy-live-hash',
        label: 'Pins: Copy Live Server Hash',
        section: 'pins',
        workspaces: ['pins'],
        icon: createElement(Copy, { size: 14 }),
        keywords: ['copy', 'hash', 'expect', 'cli'],
        onSelect: () => clickById(COPY_HASH_BUTTON_ID, 'No drift diff loaded'),
      },
      {
        id: 'pins:toggle-attention',
        label: 'Pins: Toggle Attention Filter',
        section: 'pins',
        workspaces: ['pins'],
        icon: createElement(ShieldAlert, { size: 14 }),
        keywords: ['attention', 'filter', 'rail', 'all'],
        onSelect: () => attentionRef.current(),
      },
      {
        id: 'pins:toggle-findings',
        label: 'Pins: Toggle Findings Filter',
        section: 'pins',
        workspaces: ['pins'],
        icon: createElement(ShieldAlert, { size: 14 }),
        keywords: ['findings', 'filter', 'tools', 'scan'],
        onSelect: () => {
          if (!serverRef.current) {
            showToast('warning', 'No MCP server selected');
            return;
          }
          findingsRef.current();
        },
      },
      {
        id: 'pins:reset',
        label: 'Pins: Reset Pin for Selected Item',
        section: 'pins',
        workspaces: ['pins'],
        icon: createElement(Trash2, { size: 14 }),
        keywords: ['reset', 'delete', 'danger', 'trust', 'server'],
        onSelect: () => clickById(RESET_BUTTON_ID, 'No item selected'),
      },
    ];
    registerCommands('pins-workspace', commands);
    return () => unregisterCommands('pins-workspace');
  }, [registerCommands, unregisterCommands]);

  useEffect(() => {
    document.addEventListener('keydown', approveChordHandler);
    return () => document.removeEventListener('keydown', approveChordHandler);
  }, []);
}
