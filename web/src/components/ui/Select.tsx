import { forwardRef, type SelectHTMLAttributes } from 'react';
import { cn } from '../../lib/cn';
import { controlAria, controlClasses, type ControlProps } from './formControl';

type SelectProps = Omit<SelectHTMLAttributes<HTMLSelectElement>, 'size'> & ControlProps;

export const Select = forwardRef<HTMLSelectElement, SelectProps>(function Select({
  size = 'md',
  variant = 'field',
  mono,
  invalid,
  field,
  className,
  id,
  ...props
}, ref) {
  const aria = controlAria({
    field,
    invalid,
    id,
    ariaInvalid: props['aria-invalid'],
    ariaDescribedBy: props['aria-describedby'],
  });
  return (
    <select
      ref={ref}
      {...props}
      id={aria.id}
      aria-describedby={aria['aria-describedby']}
      aria-invalid={aria['aria-invalid']}
      className={cn(controlClasses({ size, variant, mono, invalid: aria.invalid }), className)}
    />
  );
});
