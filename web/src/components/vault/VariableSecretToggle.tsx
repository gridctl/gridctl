import type { KeyboardEvent } from 'react';
import { Lock, Eye } from 'lucide-react';
import { cn } from '../../lib/cn';
import { stepRadio } from './segmentedRadio';

const OPTIONS = [
  { secret: true, label: 'Secret', title: 'Secret — redacted in logs', icon: Lock },
  { secret: false, label: 'Plaintext', title: 'Plaintext — visible in logs', icon: Eye },
] as const;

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
  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    const next = stepRadio(event, index, OPTIONS.length, true);
    if (next === null) return;
    onChange(OPTIONS[next].secret);
  };

  return (
    <div
      role="radiogroup"
      aria-label={label}
      className={cn(
        'inline-flex items-center rounded-md border border-border/40 bg-background/60 p-px',
        className,
      )}
    >
      {OPTIONS.map((option, index) => {
        const checked = isSecret === option.secret;
        const Icon = option.icon;
        return (
          <button
            key={option.label}
            type="button"
            role="radio"
            aria-checked={checked}
            tabIndex={checked ? 0 : -1}
            onClick={() => onChange(option.secret)}
            onKeyDown={(event) => onKeyDown(event, index)}
            className={cn(
              'inline-flex items-center gap-1 rounded px-2 py-1 text-3xs font-medium transition-colors',
              checked
                ? 'bg-surface-highlight text-text-primary'
                : 'text-text-muted hover:text-text-primary hover:bg-surface-overlay-2',
            )}
            title={option.title}
          >
            <Icon size={10} aria-hidden="true" /> {option.label}
          </button>
        );
      })}
    </div>
  );
}
