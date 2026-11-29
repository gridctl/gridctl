import { Lock, Eye } from 'lucide-react';
import { cn } from '../../lib/cn';

// VariableSecretToggle is a two-position segmented control for choosing
// whether a variable is stored as a Secret (default; redacted in logs) or
// Plaintext (visible in logs). Default is Secret per Article XII.
export function VariableSecretToggle({
  isSecret,
  onChange,
  className,
  label = 'Variable visibility',
}: {
  isSecret: boolean;
  onChange: (next: boolean) => void;
  className?: string;
  // Names the group when more than one toggle is on screen, such as a row key.
  label?: string;
}) {
  return (
    <div
      role="group"
      aria-label={label}
      className={cn(
        'inline-flex items-center rounded-md border border-border/40 bg-background/60 p-px',
        className,
      )}
    >
      <button
        type="button"
        aria-pressed={isSecret}
        onClick={() => onChange(true)}
        className={cn(
          'inline-flex items-center gap-1 rounded px-2 py-1 text-3xs font-medium transition-colors',
          isSecret
            ? 'bg-surface-highlight text-text-primary'
            : 'text-text-muted hover:text-text-primary hover:bg-surface-overlay-2',
        )}
        title="Secret — redacted in logs"
      >
        <Lock size={10} /> Secret
      </button>
      <button
        type="button"
        aria-pressed={!isSecret}
        onClick={() => onChange(false)}
        className={cn(
          'inline-flex items-center gap-1 rounded px-2 py-1 text-3xs font-medium transition-colors',
          !isSecret
            ? 'bg-surface-highlight text-text-primary'
            : 'text-text-muted hover:text-text-primary hover:bg-surface-overlay-2',
        )}
        title="Plaintext — visible in logs"
      >
        <Eye size={10} /> Plaintext
      </button>
    </div>
  );
}
