import { forwardRef } from 'react';
import type { LucideIcon } from 'lucide-react';
import { cn } from '../../lib/cn';

interface IconButtonBase {
  icon: LucideIcon;
  onClick?: () => void;
  disabled?: boolean;
  className?: string;
  size?: 'xs' | 'sm' | 'md' | 'lg';
  variant?: 'default' | 'ghost';
  /** For stateful toggles: rendered as aria-pressed. */
  pressed?: boolean;
  /** Spins the glyph (never the button) and marks the button aria-busy. */
  spinning?: boolean;
  /** Rendered as aria-haspopup for a menu or dialog trigger. */
  hasPopup?: 'menu' | 'dialog';
  /** Rendered as aria-expanded alongside `hasPopup`. */
  expanded?: boolean;
  /** Extra classes for the glyph. */
  iconClassName?: string;
}

type IconButtonProps = IconButtonBase & (
  | {
      /** Accessible name when it must differ from the hover text. Wins over `tooltip`. */
      ariaLabel: string;
      /**
       * Hover text. Mirrored into aria-label when `ariaLabel` is omitted, because
       * `title` alone is not reliably exposed as an accessible name.
       */
      tooltip?: string;
    }
  | {
      tooltip: string;
      ariaLabel?: string;
    }
);

export const IconButton = forwardRef<HTMLButtonElement, IconButtonProps>(function IconButton({
  icon: Icon,
  onClick,
  disabled,
  tooltip,
  ariaLabel,
  className,
  size = 'md',
  variant = 'default',
  pressed,
  spinning,
  hasPopup,
  expanded,
  iconClassName,
}, ref) {
  const accessibleName = ariaLabel ?? tooltip;
  // Fixed squares, border included. Preflight border-box keeps the 1px border inside the size.
  const sizeClasses = {
    xs: 'size-6',
    sm: 'size-8',
    md: 'size-9',
    lg: 'size-11',
  };
  const iconSizes = { xs: 12, sm: 14, md: 16, lg: 16 } as const;
  const iconSize = iconSizes[size];

  const variantClasses = {
    default: cn(
      'bg-surface-elevated/60 text-text-muted border border-border/50',
      'hover:bg-surface-highlight hover:text-text-primary hover:border-text-muted/30',
      'backdrop-blur-sm'
    ),
    ghost: cn(
      'text-text-muted',
      'hover:text-text-primary hover:bg-surface-highlight/60'
    ),
  };

  return (
    <button
      ref={ref}
      type="button"
      onClick={onClick}
      disabled={disabled}
      title={tooltip}
      aria-label={accessibleName}
      aria-pressed={pressed}
      aria-busy={spinning ? true : undefined}
      aria-haspopup={hasPopup}
      aria-expanded={expanded}
      className={cn(
        'inline-flex items-center justify-center shrink-0 p-0 rounded-lg transition-all duration-200 ease-out',
        'disabled:opacity-50 disabled:cursor-not-allowed',
        variantClasses[variant],
        sizeClasses[size],
        className
      )}
    >
      <Icon size={iconSize} aria-hidden="true" className={cn(spinning && 'animate-spin', iconClassName) || undefined} />
    </button>
  );
});
