import { memo } from 'react';
import { Check } from 'lucide-react';
import { cn } from '../../lib/cn';

export interface VariableCheckCellProps {
  variableKey: string;
  checked: boolean;
  selected: boolean;
  compact?: boolean;
  disabled?: boolean;
  onToggle: (key: string, shiftKey: boolean) => void;
}

// The checkbox lives outside the listbox. It carries the row's left edge so
// an inspected row still reads as one band across both columns.
export const VariableCheckCell = memo(function VariableCheckCell({
  variableKey,
  checked,
  selected,
  compact,
  disabled,
  onToggle,
}: VariableCheckCellProps) {
  return (
    <div
      className={cn(
        'flex items-center pl-6 border-l-2 border-b border-border-subtle/40',
        compact ? 'py-1.5' : 'py-2.5',
        selected ? 'border-l-primary bg-primary/[0.06]' : 'border-l-transparent',
      )}
    >
      <button
        type="button"
        role="checkbox"
        aria-checked={checked}
        aria-label={checked ? `Deselect ${variableKey}` : `Select ${variableKey}`}
        disabled={disabled}
        onClick={(event) => onToggle(variableKey, event.shiftKey)}
        className={cn(
          'hit-target w-4 h-4 rounded border flex items-center justify-center transition-colors disabled:opacity-40',
          checked
            ? 'bg-primary/20 border-primary/50 text-primary'
            : 'border-border/50 text-transparent hover:border-border',
        )}
      >
        {checked && <Check size={11} />}
      </button>
    </div>
  );
});

VariableCheckCell.displayName = 'VariableCheckCell';
