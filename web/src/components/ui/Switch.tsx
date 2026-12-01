import type { MouseEvent } from 'react';
import { cn } from '../../lib/cn';
import { Tooltip } from './Tooltip';

interface SwitchProps {
  checked: boolean;
  onChange: (next: boolean) => void;
  /** Accessible name. Rendered as aria-label, not as visible text. */
  label: string;
  disabled?: boolean;
  /**
   * Why a disabled switch cannot be used. Keeps the control focusable and
   * shows the reason on hover and focus. Ignored unless `disabled` is set.
   */
  disabledReason?: string;
  /** Id of visible text that explains a disabled switch. */
  describedBy?: string;
  size?: 'sm' | 'md';
  className?: string;
  /** Passthrough so a row click can stopPropagation without owning the toggle. */
  onClick?: (event: MouseEvent<HTMLButtonElement>) => void;
}

export function Switch({
  checked,
  onChange,
  label,
  disabled,
  disabledReason,
  describedBy,
  size = 'md',
  className,
  onClick,
}: SwitchProps) {
  const compact = size === 'sm';
  const explain = Boolean(disabled && disabledReason);
  const button = (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      aria-describedby={describedBy}
      disabled={disabled && !explain}
      aria-disabled={explain ? true : undefined}
      onClick={(event) => {
        onClick?.(event);
        if (event.defaultPrevented || disabled) return;
        onChange(!checked);
      }}
      className={cn(
        'relative inline-flex flex-shrink-0 items-center rounded-full border transition-colors',
        'disabled:opacity-40 disabled:cursor-not-allowed',
        'aria-disabled:opacity-40 aria-disabled:cursor-not-allowed',
        compact ? 'h-4 w-7' : 'h-5 w-9',
        checked
          ? 'bg-primary/30 border-primary/50'
          : 'bg-surface-highlight border-border',
        className,
      )}
    >
      <span
        className={cn(
          'inline-block rounded-full transition-transform duration-150',
          checked ? 'bg-primary' : 'bg-text-muted',
          compact ? 'h-3 w-3' : 'h-3.5 w-3.5',
          checked
            ? compact
              ? 'translate-x-3.5'
              : 'translate-x-[1.125rem]'
            : 'translate-x-0.5',
        )}
      />
    </button>
  );
  if (!explain) return button;
  return <Tooltip content={disabledReason}>{button}</Tooltip>;
}
