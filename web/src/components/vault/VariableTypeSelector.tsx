import type { KeyboardEvent } from 'react';
import { cn } from '../../lib/cn';
import type { VariableType } from '../../lib/api';
import { stepRadio } from './segmentedRadio';

const TYPES: VariableType[] = ['string', 'json', 'list', 'number', 'bool'];

// VariableTypeSelector is a compact segmented control for choosing a
// variable's type in add/edit forms. PR 1 records the type as metadata only;
// PR 2 will wire type-aware expansion.
export function VariableTypeSelector({
  value,
  onChange,
  className,
}: {
  value: VariableType;
  onChange: (next: VariableType) => void;
  className?: string;
}) {
  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    // Entering bool clears the typed value, so arrows do not wrap.
    const next = stepRadio(event, index, TYPES.length, false);
    if (next === null) return;
    onChange(TYPES[next]);
  };

  return (
    <div
      role="radiogroup"
      aria-label="Variable type"
      className={cn(
        'inline-flex items-center rounded-md border border-border/40 bg-background/60 p-px',
        className,
      )}
    >
      {TYPES.map((t, index) => {
        const active = t === value;
        return (
          <button
            key={t}
            type="button"
            role="radio"
            aria-checked={active}
            tabIndex={active ? 0 : -1}
            onClick={() => onChange(t)}
            onKeyDown={(event) => onKeyDown(event, index)}
            className={cn(
              'rounded px-2 py-1 text-3xs font-mono transition-colors',
              active
                ? 'bg-primary/20 text-primary'
                : 'text-text-muted hover:text-text-primary hover:bg-surface-overlay-2',
            )}
          >
            {t}
          </button>
        );
      })}
    </div>
  );
}
