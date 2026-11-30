import { Trash2, X } from 'lucide-react';
import { Button } from '../ui/Button';
import { BULK_UNASSIGN_OPTION } from '../../lib/variableBulk';

export interface VariableBulkBarProps {
  count: number;
  hiddenCount: number;
  setNames: string[];
  busy: boolean;
  progress: string | null;
  onMove: (destination: string) => void;
  onMarkSecret: () => void;
  onMarkPlaintext: () => void;
  onDelete: () => void;
  onClear: () => void;
}

const actionClass =
  'inline-flex items-center gap-1 px-2 py-1 rounded-md text-2xs font-medium text-text-secondary border border-border/40 hover:bg-surface-highlight transition-colors disabled:opacity-40 disabled:hover:bg-transparent';

export function VariableBulkBar({
  count,
  hiddenCount,
  setNames,
  busy,
  progress,
  onMove,
  onMarkSecret,
  onMarkPlaintext,
  onDelete,
  onClear,
}: VariableBulkBarProps) {
  return (
    <div
      role="region"
      aria-label="Bulk actions"
      className="flex items-center gap-2 flex-wrap px-6 py-2 bg-primary/[0.06] border-b border-primary/20 flex-shrink-0"
    >
      <span aria-live="polite" className="text-xs font-medium text-text-secondary">
        {progress ?? `${count} selected`}
        {!progress && hiddenCount > 0 && (
          <span className="font-normal text-text-muted">, {hiddenCount} not shown</span>
        )}
      </span>
      <div className="ml-auto flex items-center gap-1.5 flex-wrap">
        <select
          aria-label="Move to set"
          disabled={busy}
          value=""
          onChange={(event) => {
            const next = event.target.value;
            if (next) onMove(next);
          }}
          className="bg-surface border border-border rounded-lg px-2 py-1 text-2xs text-text-secondary disabled:opacity-40"
        >
          <option value="">Move to set…</option>
          {setNames.map((name) => (
            <option key={name} value={name}>
              {name}
            </option>
          ))}
          <option value={BULK_UNASSIGN_OPTION}>Unassigned (remove from set)</option>
        </select>
        <button type="button" className={actionClass} disabled={busy} onClick={onMarkSecret}>
          Mark secret
        </button>
        <button type="button" className={actionClass} disabled={busy} onClick={onMarkPlaintext}>
          Mark plaintext
        </button>
        <Button
          type="button"
          variant="outline-danger"
          size="sm"
          onClick={onDelete}
          disabled={busy}
          className="gap-1 px-2 py-1 rounded-md text-2xs"
        >
          <Trash2 size={11} /> Delete
        </Button>
        <button
          type="button"
          onClick={onClear}
          disabled={busy}
          aria-label="Clear selection"
          className="inline-flex items-center gap-1 px-2 py-1 rounded-md text-2xs text-text-muted border border-transparent hover:bg-surface-highlight transition-colors disabled:opacity-40"
        >
          <X size={11} /> Clear
        </button>
      </div>
    </div>
  );
}
