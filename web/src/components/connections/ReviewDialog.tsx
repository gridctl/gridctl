import { useEffect, useId, useMemo, useRef, useState } from 'react';
import { Loader2, Plug } from 'lucide-react';
import { cn } from '../../lib/cn';
import { escapeNonPrintable } from '../../lib/nonPrintable';
import {
  previewClientLink,
  previewClientUnlink,
  type ClientLinkPreview,
  type ClientUnlinkPreview,
} from '../../lib/api';
import { describeError } from '../../lib/describeError';
import type { ClientStatus } from '../../types';
import { Modal } from '../ui/Modal';
import { ConfigDiff, UnifiedConfigDiff } from './ConfigDiff';
import { unlinkPreviewNote, type UnlinkPreviewNote } from './connectionsModel';

type Change = { client: ClientStatus; enable: boolean };

type Slot =
  | { status: 'ready'; link?: ClientLinkPreview; unlink?: ClientUnlinkPreview }
  | { status: 'failed'; error: string };

function changeSignature(changes: Change[]): string {
  return changes
    .map((c) => `${c.client.slug}:${c.enable ? '1' : '0'}`)
    .sort()
    .join('\n');
}

function joinNames(names: string[]): string {
  if (names.length <= 1) return names[0] ?? '';
  if (names.length === 2) return `${names[0]} and ${names[1]}`;
  return `${names.slice(0, -1).join(', ')}, and ${names[names.length - 1]}`;
}

// useChangePreviews fetches each pending change once, keyed on the sorted
// slug:enable signature so a health refresh that replaces clients does not
// refetch and disable Apply. A response that arrives after close, or after
// a newer request for the same client, is ignored.
function loadPreview(change: Change): Promise<Slot> {
  const run = change.enable
    ? previewClientLink(change.client.slug).then((link) => ({ status: 'ready' as const, link }))
    : previewClientUnlink(change.client.slug).then((unlink) => ({ status: 'ready' as const, unlink }));
  return run.catch((err) => ({ status: 'failed' as const, error: describeError(err, 'Preview').text }));
}

function useChangePreviews(changes: Change[]) {
  const [bySlug, setBySlug] = useState<Record<string, Slot>>({});
  const gen = useRef<Record<string, number>>({});
  const signature = useMemo(() => changeSignature(changes), [changes]);

  useEffect(() => {
    let cancelled = false;
    const pending = changes.filter((change) => !bySlug[change.client.slug]);
    for (const change of pending) {
      const slug = change.client.slug;
      const id = (gen.current[slug] ?? 0) + 1;
      gen.current[slug] = id;
      void loadPreview(change).then((slot) => {
        if (cancelled || gen.current[slug] !== id) return;
        setBySlug((prev) => ({ ...prev, [slug]: slot }));
      });
    }
    return () => {
      cancelled = true;
    };
    // Keyed on the signature so a new clients array with the same staged
    // pairs does not refetch. bySlug is read to skip slots already loaded.
    // eslint-disable-next-line react-hooks/exhaustive-deps -- signature is the fetch key; bySlug would refetch on every result
  }, [signature]);

  const retry = (slug: string) => {
    const change = changes.find((c) => c.client.slug === slug);
    if (!change) return;
    const id = (gen.current[slug] ?? 0) + 1;
    gen.current[slug] = id;
    setBySlug((prev) => {
      const next = { ...prev };
      delete next[slug];
      return next;
    });
    void loadPreview(change).then((slot) => {
      if (gen.current[slug] !== id) return;
      setBySlug((prev) => ({ ...prev, [slug]: slot }));
    });
  };

  return { bySlug, retry };
}

function noteClass(tone: UnlinkPreviewNote['tone']): string {
  if (tone === 'error') return 'text-xs text-status-error';
  if (tone === 'warning') return 'text-xs text-status-pending';
  return 'text-xs text-text-secondary';
}

function ChangeCard({
  change,
  slot,
  onRetry,
}: {
  change: Change;
  slot: Slot | undefined;
  onRetry: () => void;
}) {
  const { client, enable } = change;
  const title = `${enable ? 'Link' : 'Unlink'} ${client.name}`;
  const link = slot?.status === 'ready' ? slot.link : undefined;
  const unlink = slot?.status === 'ready' ? slot.unlink : undefined;
  const configPath = link?.configPath ?? unlink?.configPath;
  const before = link?.before ?? unlink?.before ?? '';
  const after = link?.after ?? unlink?.after ?? '';
  const stackDiff = link?.stackDiff ?? unlink?.stackDiff ?? '';
  const note = unlink ? unlinkPreviewNote(unlink) : null;
  // An error with no before/after means the file could not be read. "No
  // change" would claim a diff that was not computed.
  const configOmitted = unlink?.action === 'error' && unlink.before == null && unlink.after == null;
  const showConfig = (Boolean(link) || Boolean(unlink?.detected)) && !configOmitted;

  return (
    <div className="rounded-lg border border-border-subtle bg-surface p-3">
      <div className="flex items-center gap-2 mb-1 min-w-0">
        {enable && <Plug size={12} className="text-primary flex-shrink-0" aria-hidden="true" />}
        <span className="text-sm text-text-primary">{title}</span>
        {configPath && (
          <span className="font-mono text-3xs text-text-muted truncate">{escapeNonPrintable(configPath)}</span>
        )}
      </div>
      {!slot && (
        <div className="text-xs text-text-muted flex items-center gap-1.5">
          <Loader2 size={11} className="animate-spin" aria-hidden="true" /> Computing diff…
        </div>
      )}
      {slot?.status === 'failed' && (
        <div className="space-y-2">
          <p className="text-xs text-status-error">Preview unavailable: {escapeNonPrintable(slot.error)}</p>
          <button
            type="button"
            onClick={onRetry}
            className="px-2 py-0.5 rounded-md text-2xs font-medium border border-border/40 text-text-secondary hover:bg-surface-highlight"
          >
            Retry
          </button>
        </div>
      )}
      {slot?.status === 'ready' && (
        <div className="space-y-2 mt-2">
          {note && (
            <div className="space-y-1">
              <p className={noteClass(note.tone)}>{escapeNonPrintable(note.text)}</p>
              {note.detail && <p className="text-xs text-text-secondary">{escapeNonPrintable(note.detail)}</p>}
              {note.remediation && (
                <p className="text-xs text-text-secondary">{escapeNonPrintable(note.remediation)}</p>
              )}
            </div>
          )}
          {showConfig && <ConfigDiff before={before} after={after} label={`${client.name} config diff`} />}
          {stackDiff && <UnifiedConfigDiff diff={stackDiff} label="stack.yaml" />}
        </div>
      )}
    </div>
  );
}

/**
 * Review & Apply dialog for staged connection changes. Previews are owned
 * here so the footer can keep Apply disabled until every one has settled.
 */
export function ReviewDialog({
  changes,
  applying,
  onApply,
  onClose,
}: {
  changes: Change[];
  applying: boolean;
  onApply: () => void;
  onClose: () => void;
}) {
  const reasonId = useId();
  const { bySlug, retry } = useChangePreviews(changes);
  const loading = changes.some((c) => !bySlug[c.client.slug]);
  const failed = changes.filter((c) => bySlug[c.client.slug]?.status === 'failed');
  const failedKey = failed.map((c) => c.client.slug).join('\n');
  const failedNames = failed.map((c) => c.client.name);
  const [ackKey, setAckKey] = useState(failedKey);
  const [acked, setAcked] = useState(false);
  if (ackKey !== failedKey) {
    setAckKey(failedKey);
    setAcked(false);
  }
  const acknowledged = acked && failedKey !== '' && ackKey === failedKey;
  const gateOpen = !loading && (failed.length === 0 || acknowledged);
  const disabled = !gateOpen || applying;
  const describedBy = loading || (failed.length > 0 && !acknowledged) ? reasonId : undefined;

  return (
    <Modal isOpen onClose={onClose} title="Review connection changes" size="wide">
      <div className="flex flex-col gap-4 max-h-[60vh] overflow-y-auto pr-1">
        {changes.map((change) => (
          <ChangeCard
            key={change.client.slug}
            change={change}
            slot={bySlug[change.client.slug]}
            onRetry={() => retry(change.client.slug)}
          />
        ))}
      </div>
      <div className="flex items-center justify-end gap-2 pt-4">
        {loading && (
          <p id={reasonId} className="mr-auto text-xs text-text-muted">
            Loading previews…
          </p>
        )}
        {!loading && failed.length > 0 && (
          <label id={reasonId} className="mr-auto flex items-center gap-2 text-xs text-text-secondary">
            <input
              type="checkbox"
              checked={acknowledged}
              onChange={(e) => setAcked(e.target.checked)}
            />
            Apply without a preview for {joinNames(failedNames)}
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
            if (!gateOpen || applying) return;
            onApply();
          }}
          disabled={disabled}
          aria-describedby={describedBy}
          className={cn(
            'px-3 py-1.5 text-xs rounded-lg bg-primary/10 text-primary border border-primary/30 hover:bg-primary/20 disabled:opacity-50 flex items-center gap-1.5',
          )}
        >
          {applying && <Loader2 size={12} className="animate-spin" aria-hidden="true" />}
          Apply changes
        </button>
      </div>
    </Modal>
  );
}
