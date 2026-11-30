import { memo, useEffect, useRef } from 'react';
import { Link2 } from 'lucide-react';
import { cn } from '../../lib/cn';
import { listNavRowProps } from '../../hooks/useListNav';
import { formatStampOrUnknown } from '../../lib/time';
import { VariableTypeBadge } from './VariableTypeBadge';
import { VariableVisibilityIcon } from './VariableVisibilityIcon';
import type { Variable } from '../../lib/api';

// Shared column template so the sticky header row and every variable row
// align: Key | Type | Set | Value preview | Changed | Used by.
export const VARIABLE_ROW_GRID =
  'grid grid-cols-[minmax(0,1.6fr)_4rem_minmax(0,0.8fr)_minmax(0,1.2fr)_6rem_4.5rem] items-center gap-2';

// Two-column shell: a fixed checkbox track, then the row grid. Shared by the
// header and the body so the checkbox column stays aligned. 3rem fits the
// row's left padding plus the checkbox; a narrower track clips it.
export const VARIABLE_LIST_COLUMNS = 'grid grid-cols-[3rem_minmax(0,1fr)]';

// Fixed-length mask for secret previews — independent of the real value's
// length so the row leaks nothing.
export const SECRET_PREVIEW = '••••••••••';

export interface VariableRowProps {
  variable: Variable;
  selected: boolean;
  onSelect: (key: string) => void;
  // Enter on the focused row: select it and open it for editing.
  onActivate?: (key: string) => void;
  // Pre-computed preview text: the actual value for loaded plaintext, a
  // fixed-length mask for secrets — never the raw secret.
  preview: string;
  consumerCount: number;
  compact?: boolean;
  // Exactly one rendered row is a tab stop: the selected row, or the first
  // when the selection is not in this list.
  tabStop: boolean;
}

// VariableRow is the workspace's table-like list row. Unlike the former sidebar row (the
// sidebar's expandable card) it carries no inline expand/edit — clicking
// selects the variable and all depth lives in the right-rail inspector.
export const VariableRow = memo(function VariableRow({
  variable,
  selected,
  onSelect,
  onActivate,
  preview,
  consumerCount,
  compact,
  tabStop,
}: VariableRowProps) {
  const ref = useRef<HTMLButtonElement>(null);

  // Keep the selected row visible when selection moves via keyboard.
  // Move focus only when it is already inside this listbox, on another element.
  useEffect(() => {
    if (!selected || !ref.current) return;
    ref.current.scrollIntoView?.({ block: 'nearest' });
    const listbox = ref.current.closest('[role="listbox"]');
    const active = document.activeElement;
    if (
      listbox &&
      active instanceof HTMLElement &&
      active !== ref.current &&
      listbox.contains(active)
    ) {
      ref.current.focus();
    }
  }, [selected]);

  return (
    <button
      ref={ref}
      type="button"
      role="option"
      aria-selected={selected}
      tabIndex={tabStop ? 0 : -1}
      {...listNavRowProps}
      onClick={() => onSelect(variable.key)}
      onKeyDown={(e) => {
        if (e.key !== 'Enter' || !onActivate) return;
        if (e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
        e.preventDefault();
        onActivate(variable.key);
      }}
      className={cn(
        'w-full min-w-0 text-left pl-0 pr-6 border-b border-border-subtle/40 transition-colors',
        'focus-visible:-outline-offset-2',
        VARIABLE_ROW_GRID,
        compact ? 'py-1.5' : 'py-2.5',
        selected ? 'bg-primary/[0.06]' : 'hover:bg-surface-highlight/40',
      )}
    >
      <span className="flex items-center gap-2 min-w-0">
        <VariableVisibilityIcon isSecret={variable.is_secret} />
        <span className="text-xs font-mono font-medium text-text-primary truncate">
          {variable.key}
        </span>
      </span>
      <span>
        {variable.type === 'string' ? (
          <span className="text-3xs font-mono text-text-muted">
            string
          </span>
        ) : (
          <VariableTypeBadge type={variable.type} />
        )}
      </span>
      <span className="min-w-0">
        {variable.set ? (
          <span className="inline-flex max-w-full items-center text-3xs font-mono px-1.5 py-0.5 rounded bg-surface-elevated text-text-secondary truncate">
            {variable.set}
          </span>
        ) : (
          <span className="text-3xs text-text-muted">—</span>
        )}
      </span>
      <span className="text-3xs font-mono text-text-muted truncate">
        {preview}
      </span>
      <span
        className="text-3xs font-mono text-text-muted truncate"
        title={variable.last_rotated || undefined}
      >
        {formatStampOrUnknown(variable.last_rotated)}
      </span>
      <span className="flex justify-end">
        {consumerCount > 0 && (
          <span
            title={`Used by ${consumerCount} ${consumerCount === 1 ? 'consumer' : 'consumers'}`}
            className="inline-flex items-center gap-1 rounded-md px-1.5 py-px text-3xs font-mono bg-surface-elevated text-text-muted"
          >
            <Link2 size={9} />
            {consumerCount}
          </span>
        )}
      </span>
    </button>
  );
});

VariableRow.displayName = 'VariableRow';
