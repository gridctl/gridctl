import { useEffect, useId, useRef, useState } from 'react';
import { Loader2 } from 'lucide-react';
import { syncGlobalContext, type ContextSyncResponse, type ContextSyncResult } from '../../lib/api';
import { describeError } from '../../lib/describeError';
import { escapeNonPrintable } from '../../lib/nonPrintable';
import { syncActionText } from './connectionsModel';
import { UnifiedConfigDiff } from './ConfigDiff';
import { Modal } from '../ui/Modal';

function SyncRow({ row }: { row: ContextSyncResult }) {
  const action = syncActionText(row.action, row.error);
  return (
    <div className="rounded-lg border border-border-subtle bg-surface p-3 space-y-1">
      <div className="flex items-center gap-2 min-w-0">
        <span className="font-mono text-3xs text-text-muted truncate">
          {escapeNonPrintable(row.target_path)}
        </span>
        {row.fragment && (
          <span className="font-mono text-3xs text-text-secondary truncate">
            {escapeNonPrintable(row.fragment)}
          </span>
        )}
      </div>
      <p className={row.action === 'error' ? 'text-xs text-status-error' : 'text-xs text-text-secondary'}>
        {escapeNonPrintable(action)}
      </p>
      {row.detail && (
        <p className="text-xs text-text-muted">{escapeNonPrintable(row.detail)}</p>
      )}
      {row.diff && <UnifiedConfigDiff diff={row.diff} label={`${row.target_path} diff`} />}
    </div>
  );
}

/**
 * Dry-run preview for syncing global context to one client. The write runs
 * only after Sync is confirmed, and Sync stays disabled until the dry run
 * resolves or the caller acknowledges a failed preview.
 */
export function SyncPreviewDialog({
  slug,
  clientName,
  onConfirm,
  onClose,
}: {
  slug: string;
  clientName: string;
  onConfirm: () => void;
  onClose: () => void;
}) {
  const reasonId = useId();
  const [attempt, setAttempt] = useState(0);
  const [status, setStatus] = useState<'loading' | 'ready' | 'failed'>('loading');
  const [result, setResult] = useState<ContextSyncResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [acked, setAcked] = useState(false);
  const request = useRef(0);

  useEffect(() => {
    const id = ++request.current;
    let cancelled = false;
    syncGlobalContext({ clients: [slug], dryRun: true })
      .then((resp) => {
        if (cancelled || request.current !== id) return;
        setResult(resp);
        setError(null);
        setStatus('ready');
      })
      .catch((err) => {
        if (cancelled || request.current !== id) return;
        setResult(null);
        setError(describeError(err, 'Preview').text);
        setStatus('failed');
      });
    return () => {
      cancelled = true;
    };
  }, [slug, attempt]);

  const loading = status === 'loading';
  const failed = status === 'failed';
  const rows = result?.results ?? [];
  const allUnchanged = status === 'ready' && rows.length > 0 && rows.every((r) => r.action === 'unchanged');
  const canSync = !loading && (!failed || acked);
  const describedBy = loading || (failed && !acked) ? reasonId : undefined;

  return (
    <Modal isOpen onClose={onClose} title={`Sync context to ${clientName}`}>
      <div className="flex flex-col gap-3 max-h-[60vh] overflow-y-auto pr-1">
        {loading && (
          <p id={reasonId} className="text-xs text-text-muted flex items-center gap-1.5">
            <Loader2 size={11} className="animate-spin" aria-hidden="true" /> Computing preview…
          </p>
        )}
        {failed && (
          <div className="space-y-2">
            <p className="text-xs text-status-error">
              Preview unavailable: {escapeNonPrintable(error ?? 'Preview failed')}
            </p>
            <button
              type="button"
              onClick={() => {
                setAcked(false);
                setStatus('loading');
                setAttempt((n) => n + 1);
              }}
              className="px-2 py-0.5 rounded-md text-2xs font-medium border border-border/40 text-text-secondary hover:bg-surface-highlight"
            >
              Retry
            </button>
          </div>
        )}
        {status === 'ready' && allUnchanged && (
          <p className="text-xs text-text-secondary">{clientName} is already up to date.</p>
        )}
        {status === 'ready' && rows.map((row, i) => (
          <SyncRow key={`${row.target_path}:${row.fragment ?? ''}:${i}`} row={row} />
        ))}
        {status === 'ready' && rows.length === 0 && (
          <p className="text-xs text-text-secondary">{clientName} is already up to date.</p>
        )}
      </div>
      <div className="flex items-center justify-end gap-2 pt-4">
        {failed && (
          <label id={reasonId} className="mr-auto flex items-center gap-2 text-xs text-text-secondary">
            <input
              type="checkbox"
              checked={acked}
              onChange={(e) => setAcked(e.target.checked)}
            />
            Sync without a preview
          </label>
        )}
        <button
          type="button"
          onClick={onClose}
          className="px-3 py-1.5 text-xs rounded-lg text-text-secondary hover:bg-surface-highlight/50"
        >
          Cancel
        </button>
        <button
          type="button"
          onClick={() => {
            if (!canSync) return;
            onConfirm();
          }}
          disabled={!canSync}
          aria-describedby={describedBy}
          className="px-3 py-1.5 text-xs rounded-lg bg-primary/10 text-primary border border-primary/30 hover:bg-primary/20 disabled:opacity-50"
        >
          Sync
        </button>
      </div>
    </Modal>
  );
}
