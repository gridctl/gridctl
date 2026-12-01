import { useId, useState } from 'react';
import { Eye, EyeOff, Lock } from 'lucide-react';
import { cn } from '../../lib/cn';
import { Button } from '../ui/Button';

// First-time encryption enforces a minimum passphrase length and nudges
// toward a longer one. An already encrypted store is locked again through
// relock, which takes no passphrase, so this form only ever encrypts.
const MIN_PASSPHRASE_LENGTH = 8;
const RECOMMENDED_PASSPHRASE_LENGTH = 12;

export interface VaultEncryptFormProps {
  onLock: (passphrase: string) => Promise<void>;
  onCancel: () => void;
  className?: string;
}

function hasEdgeSpace(value: string): boolean {
  return value.length > 0 && value !== value.trim();
}

// Inline passphrase + confirm form used by both the sidebar and the
// detached page when the user clicks "Encrypt." Owns its own passphrase
// state so the parent doesn't have to thread it through.
export function VaultEncryptForm({
  onLock,
  onCancel,
  className,
}: VaultEncryptFormProps) {
  const [passphrase, setPassphrase] = useState('');
  const [confirm, setConfirm] = useState('');
  const [showPassphrase, setShowPassphrase] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [isLocking, setIsLocking] = useState(false);
  const notesId = useId();
  const edgeNoteId = useId();
  const errorId = useId();

  const tooShort = passphrase.length < MIN_PASSPHRASE_LENGTH;
  const edgeSpace = hasEdgeSpace(passphrase);
  const inputType = showPassphrase ? 'text' : 'password';

  const reset = () => {
    setPassphrase('');
    setConfirm('');
    setShowPassphrase(false);
    setError(null);
  };

  const handleSubmit = async () => {
    if (passphrase.length === 0 || confirm.length === 0 || tooShort) return;
    if (passphrase !== confirm) {
      setError('Passphrases do not match');
      return;
    }
    setIsLocking(true);
    setError(null);
    try {
      await onLock(passphrase);
      reset();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to encrypt variables');
    } finally {
      setIsLocking(false);
    }
  };

  const handleCancel = () => {
    reset();
    onCancel();
  };

  // Non-blocking strength guidance for first-time encryption: a hard floor at
  // 8 characters, a nudge up to 12. Length is the raw string, including spaces.
  const guidance =
    passphrase.length > 0
      ? tooShort
        ? `Passphrase must be at least ${MIN_PASSPHRASE_LENGTH} characters.`
        : passphrase.length < RECOMMENDED_PASSPHRASE_LENGTH
          ? 'Short passphrases are easy to brute-force; 12+ characters recommended.'
          : null
      : null;

  return (
    <div className={cn('space-y-2', className)}>
      <div className="text-xs text-text-secondary mb-2">
        Encrypt the variable store with a passphrase:
      </div>
      <div id={notesId} className="space-y-1 text-3xs text-text-muted leading-relaxed">
        <p>There is no recovery. If the passphrase is lost, the stored values cannot be decrypted.</p>
        <p>
          The store stays unlocked in this gateway until it is locked or the daemon stops. A
          restarted daemon loads it locked. Unlock it here, or run gridctl var unlock. To have the
          daemon unlock itself at start, set GRIDCTL_VAULT_PASSPHRASE or
          GRIDCTL_VAULT_PASSPHRASE_FILE in its environment, or start the stack with gridctl apply
          in a terminal.
        </p>
      </div>
      <div className="relative">
        <input
          type={inputType}
          value={passphrase}
          onChange={(e) => {
            setPassphrase(e.target.value);
            setError(null);
          }}
          placeholder="New passphrase"
          aria-label="New passphrase"
          aria-invalid={error ? true : undefined}
          aria-describedby={
            [notesId, edgeSpace ? edgeNoteId : null, error ? errorId : null]
              .filter(Boolean)
              .join(' ')
          }
          autoFocus
          className="w-full bg-surface border border-border rounded-lg px-3 py-2 pr-10 text-xs font-mono text-text-primary placeholder:text-text-muted transition-colors"
        />
        <button
          type="button"
          onClick={() => setShowPassphrase((shown) => !shown)}
          aria-label={showPassphrase ? 'Hide passphrase' : 'Show passphrase'}
          aria-pressed={showPassphrase}
          className="icon-target absolute right-2.5 top-1/2 -translate-y-1/2 rounded text-text-muted hover:text-text-primary transition-colors"
        >
          {showPassphrase ? <EyeOff size={14} /> : <Eye size={14} />}
        </button>
      </div>
      <input
        type={inputType}
        value={confirm}
        onChange={(e) => {
          setConfirm(e.target.value);
          setError(null);
        }}
        placeholder="Confirm passphrase"
        aria-label="Confirm passphrase"
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? errorId : undefined}
        className="w-full bg-surface border border-border rounded-lg px-3 py-2 text-xs font-mono text-text-primary placeholder:text-text-muted transition-colors"
        onKeyDown={(e) => {
          if (e.key === 'Enter') handleSubmit();
        }}
      />
      {edgeSpace && (
        <p id={edgeNoteId} className="text-3xs text-text-secondary leading-relaxed">
          The passphrase starts or ends with a space, and that space is part of the passphrase.
        </p>
      )}
      {guidance && (
        <p
          className={cn(
            'text-3xs',
            tooShort ? 'text-status-error' : 'text-status-pending',
          )}
        >
          {guidance}
        </p>
      )}
      {error && (
        <p id={errorId} role="alert" className="text-3xs text-status-error">
          {error}
        </p>
      )}
      <div className="flex justify-end gap-2">
        <button
          onClick={handleCancel}
          className="px-2 py-1 text-3xs text-text-secondary hover:text-text-primary rounded transition-colors"
        >
          Cancel
        </button>
        <Button
          variant="primary"
          size="sm"
          onClick={handleSubmit}
          disabled={
            passphrase.length === 0 || confirm.length === 0 || tooShort || isLocking
          }
        >
          <Lock size={12} />
          {isLocking ? 'Encrypting...' : 'Encrypt'}
        </Button>
      </div>
    </div>
  );
}
