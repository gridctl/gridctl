import { useState, useCallback, useId } from 'react';
import { Lock, AlertCircle, Eye, EyeOff } from 'lucide-react';
import { cn } from '../../lib/cn';
import { Button } from '../ui/Button';
import type { UnlockResult } from '../../hooks/useVaultManager';

interface VaultLockPromptProps {
  onUnlock: (passphrase: string) => Promise<UnlockResult>;
}

export function VaultLockPrompt({ onUnlock }: VaultLockPromptProps) {
  const [passphrase, setPassphrase] = useState('');
  const [showPassphrase, setShowPassphrase] = useState(false);
  const [isUnlocking, setIsUnlocking] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const errorId = useId();

  const handleSubmit = useCallback(async (e: React.FormEvent) => {
    e.preventDefault();
    if (passphrase.length === 0) return;

    setIsUnlocking(true);
    setError(null);

    try {
      const result = await onUnlock(passphrase);
      if (result.ok) {
        setPassphrase('');
      } else {
        // Surface the specific failure (wrong passphrase vs. transport error)
        // rather than blaming every failure on the passphrase. The whitespace
        // hint is only for a rejected passphrase whose raw text has edge
        // space; earlier UI builds removed that space before encrypting.
        let message = result.error ?? 'Wrong passphrase. The variable store could not be decrypted.';
        if (result.reason === 'wrong-passphrase' && passphrase !== passphrase.trim()) {
          message += ' The passphrase you entered starts or ends with a space; earlier versions of this form removed it, so try again without it.';
        }
        setError(message);
      }
    } catch (err) {
      setError(
        err instanceof Error && err.message
          ? `Unlock failed: ${err.message}`
          : 'Unlock failed: could not reach the gateway',
      );
    } finally {
      setIsUnlocking(false);
    }
  }, [passphrase, onUnlock]);

  return (
    <div className="flex-1 flex items-center justify-center p-6">
      <div className="w-full max-w-xs animate-fade-in-scale">
        {/* Lock icon */}
        <div className="relative mx-auto w-14 h-14 mb-5">
          <div className="absolute inset-0 bg-primary/20 rounded-2xl blur-xl" />
          <div className="relative w-full h-full bg-primary/10 rounded-2xl border border-primary/20 flex items-center justify-center">
            <Lock size={24} className="text-primary" />
          </div>
        </div>

        <h3 className="text-sm font-semibold text-text-primary text-center mb-1.5">
          Variables locked
        </h3>
        <p className="text-xs text-text-muted text-center mb-5">
          Enter your passphrase to unlock the variable store.
        </p>

        <form onSubmit={handleSubmit} className="space-y-3">
          <div className="relative">
            <input
              type={showPassphrase ? 'text' : 'password'}
              value={passphrase}
              onChange={(e) => setPassphrase(e.target.value)}
              placeholder="Enter passphrase"
              aria-label="Passphrase"
              aria-invalid={error ? true : undefined}
              aria-describedby={error ? errorId : undefined}
              autoFocus
              className={cn(
                'w-full bg-surface border rounded-lg px-3 py-2.5 pr-10',
                'text-sm font-mono text-text-primary',
                'placeholder:text-text-muted',
                'transition-colors',
                error ? 'border-status-error/50' : 'border-border'
              )}
            />
            <button
              type="button"
              onClick={() => setShowPassphrase(!showPassphrase)}
              aria-label={showPassphrase ? 'Hide passphrase' : 'Show passphrase'}
              aria-pressed={showPassphrase}
              className="icon-target absolute right-2.5 top-1/2 -translate-y-1/2 rounded text-text-muted hover:text-text-primary transition-colors"
            >
              {showPassphrase ? <EyeOff size={14} /> : <Eye size={14} />}
            </button>
          </div>

          {error && (
            <div id={errorId} role="alert" className="flex items-center gap-2 text-xs text-status-error">
              <AlertCircle size={12} className="flex-shrink-0" />
              <span>{error}</span>
            </div>
          )}

          <Button
            type="submit"
            variant="primary"
            disabled={passphrase.length === 0 || isUnlocking}
            className="w-full"
          >
            {isUnlocking ? 'Unlocking...' : 'Unlock variables'}
          </Button>
        </form>
      </div>
    </div>
  );
}
