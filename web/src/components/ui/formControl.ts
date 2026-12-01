import type { FieldControl } from './Field';
import { cn } from '../../lib/cn';

export interface ControlProps {
  size?: 'xs' | 'sm' | 'md';
  variant?: 'field' | 'bare';
  mono?: boolean;
  invalid?: boolean;
  field?: FieldControl;
}

const fieldSizes = {
  md: 'rounded-lg px-3 py-2 text-xs',
  sm: 'rounded-lg px-2 py-1.5 text-2xs',
  xs: 'rounded px-2 py-1 text-3xs',
} as const;

export function controlClasses(opts: {
  size: NonNullable<ControlProps['size']>;
  variant: NonNullable<ControlProps['variant']>;
  mono?: boolean;
  invalid: boolean;
}): string {
  const { size, variant, mono, invalid } = opts;
  if (variant === 'bare') {
    // Full-bleed editors fill a padded parent that clips the global outline.
    // A negative offset draws that 2px outline inside the box.
    return cn(
      'w-full bg-transparent border-0 text-text-primary placeholder:text-text-muted',
      'focus-visible:-outline-offset-2',
      'disabled:opacity-50 disabled:cursor-not-allowed',
      mono && 'font-mono',
    );
  }
  return cn(
    'w-full bg-background/60 border text-text-primary placeholder:text-text-muted transition-colors',
    'disabled:opacity-50 disabled:cursor-not-allowed',
    invalid ? 'border-status-error' : 'border-border-input',
    fieldSizes[size],
    mono && 'font-mono',
  );
}

export function controlAria(opts: {
  field?: FieldControl;
  invalid?: boolean;
  id?: string;
  ariaInvalid?: unknown;
  ariaDescribedBy?: string;
}): {
  id: string | undefined;
  'aria-describedby': string | undefined;
  'aria-invalid': true | undefined;
  invalid: boolean;
} {
  const callerInvalid = opts.ariaInvalid === true || opts.ariaInvalid === 'true';
  const invalid = Boolean(opts.invalid || opts.field?.invalid || callerInvalid);
  const described = [opts.field?.describedBy, opts.ariaDescribedBy].filter(
    (part): part is string => Boolean(part),
  );
  return {
    id: opts.id ?? opts.field?.id,
    'aria-describedby': described.length > 0 ? described.join(' ') : undefined,
    'aria-invalid': invalid ? true : undefined,
    invalid,
  };
}
