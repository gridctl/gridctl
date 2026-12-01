import { forwardRef, type InputHTMLAttributes } from 'react';
import { cn } from '../../lib/cn';
import { controlAria, controlClasses, type ControlProps } from './formControl';

type InputProps = Omit<InputHTMLAttributes<HTMLInputElement>, 'size'> & ControlProps;

export const Input = forwardRef<HTMLInputElement, InputProps>(function Input({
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
    <input
      ref={ref}
      {...props}
      id={aria.id}
      aria-describedby={aria['aria-describedby']}
      aria-invalid={aria['aria-invalid']}
      className={cn(controlClasses({ size, variant, mono, invalid: aria.invalid }), className)}
    />
  );
});
