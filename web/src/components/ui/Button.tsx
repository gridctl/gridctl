import { forwardRef, type ReactNode, type ButtonHTMLAttributes } from 'react';
import { cn } from '../../lib/cn';

interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: 'primary' | 'secondary' | 'ghost' | 'danger' | 'outline-danger' | 'soft-primary';
  size?: 'xs' | 'sm' | 'md' | 'lg';
  /** Drops gradient, shadow, and lift on primary, danger, and secondary. */
  flat?: boolean;
  children: ReactNode;
}

const variants = {
  primary: cn(
    'bg-gradient-to-r from-primary to-primary-dark text-background font-semibold',
    'hover:from-primary-light hover:to-primary',
    'shadow-[0_2px_12px_--alpha(var(--color-primary)/20%)]',
    'hover:shadow-[0_4px_20px_--alpha(var(--color-primary)/30%)]',
    'hover:-translate-y-0.5 active:translate-y-0'
  ),
  secondary: cn(
    'bg-surface-elevated text-text-primary border border-border',
    'hover:bg-surface-highlight hover:border-text-muted/30',
    'hover:-translate-y-0.5 active:translate-y-0'
  ),
  ghost: cn(
    'text-text-secondary hover:text-text-primary',
    'hover:bg-surface-highlight'
  ),
  danger: cn(
    'bg-danger text-white font-semibold hover:bg-danger-hover',
    'shadow-[0_2px_12px_--alpha(var(--color-danger)/20%)]',
    'hover:shadow-[0_4px_20px_--alpha(var(--color-danger)/30%)]',
    'hover:-translate-y-0.5 active:translate-y-0'
  ),
  'outline-danger': 'text-status-error border border-status-error/25 hover:bg-status-error/10',
  'soft-primary': 'border border-primary/40 bg-primary/10 text-primary hover:bg-primary/20',
};

// ghost, outline-danger, and soft-primary are already flat, so they stay on `variants`.
const flatVariants: Partial<Record<keyof typeof variants, string>> = {
  primary: 'bg-primary text-background font-semibold hover:bg-primary-light',
  danger: 'bg-danger text-white font-semibold hover:bg-danger-hover',
  secondary: cn(
    'bg-surface-elevated text-text-primary border border-border',
    'hover:bg-surface-highlight hover:border-text-muted/30',
  ),
};

const sizes = {
  xs: 'px-2 py-1 text-2xs gap-1.5 rounded-md',
  sm: 'px-3 py-1.5 text-xs',
  md: 'px-4 py-2 text-sm',
  lg: 'px-5 py-2.5 text-base',
};

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(function Button({
  variant = 'secondary',
  size = 'md',
  flat = false,
  children,
  className,
  disabled,
  type = 'button',
  ...props
}, ref) {
  const variantClass = flat && flatVariants[variant] ? flatVariants[variant] : variants[variant];
  return (
    <button
      ref={ref}
      className={cn(
        'inline-flex items-center justify-center gap-2 rounded-lg font-medium',
        'transition-all duration-200 ease-out',
        'disabled:opacity-50 disabled:cursor-not-allowed disabled:transform-none disabled:shadow-none',
        variantClass,
        sizes[size],
        className
      )}
      disabled={disabled}
      {...props}
      type={type}
    >
      {children}
    </button>
  );
});
