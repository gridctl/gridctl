import { forwardRef, type TextareaHTMLAttributes } from 'react';
import { cn } from '../../lib/cn';
import { controlAria, controlClasses, type ControlProps } from './formControl';

type TextareaProps = TextareaHTMLAttributes<HTMLTextAreaElement> & ControlProps;

export const Textarea = forwardRef<HTMLTextAreaElement, TextareaProps>(function Textarea({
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
    <textarea
      ref={ref}
      {...props}
      id={aria.id}
      aria-describedby={aria['aria-describedby']}
      aria-invalid={aria['aria-invalid']}
      className={cn(controlClasses({ size, variant, mono, invalid: aria.invalid }), className)}
    />
  );
});
