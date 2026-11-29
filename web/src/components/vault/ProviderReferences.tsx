import { useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { ConsumerList } from './ConsumerList';
import { consumerCount } from './consumerHelpers';
import { fetchSecrets, type SecretReferenceInfo, type SecretsResponse } from '../../lib/api';
import { cn } from '../../lib/cn';
import { formatStampOrUnknown } from '../../lib/time';

function statusClass(status: SecretReferenceInfo['status']): string {
  if (status === 'resolved') return 'text-status-running bg-status-running/10';
  if (status === 'error') return 'text-status-error bg-status-error/10';
  return 'text-text-muted bg-surface-elevated';
}

export function ProviderReferences() {
  const [data, setData] = useState<SecretsResponse | null>(null);
  useEffect(() => {
    let cancelled = false;
    fetchSecrets()
      .then((next) => {
        if (!cancelled) setData(next);
      })
      .catch(() => {
        if (!cancelled) setData({ providers: [], references: [] });
      });
    return () => {
      cancelled = true;
    };
  }, []);
  if (!data || data.providers.length === 0) return null;
  return <ProviderReferenceSection providers={data.providers} references={data.references} />;
}

export function ProviderReferenceSection({
  providers = [],
  references,
}: {
  providers?: { name: string; type: string }[];
  references: SecretReferenceInfo[];
}) {
  const [selected, setSelected] = useState<string | null>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const current = references.find((ref) => ref.key === selected) ?? null;
  const tabStopKey = references.some((ref) => ref.key === selected)
    ? selected
    : references[0]?.key;

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (
      event.key !== 'ArrowDown' &&
      event.key !== 'ArrowUp' &&
      event.key !== 'Home' &&
      event.key !== 'End'
    ) {
      return;
    }
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    const root = listRef.current;
    if (!root) return;
    const rows = Array.from(root.querySelectorAll<HTMLButtonElement>('[role="option"]'));
    if (rows.length === 0) return;

    // Step from the row that sent the key. selected starts null, so the
    // focused row must win over the selected index.
    const fromTarget = rows.findIndex(
      (row) => row === event.target || (event.target instanceof Node && row.contains(event.target)),
    );
    const focused = rows.findIndex((row) => row === document.activeElement);
    const selectedIndex = rows.findIndex((row) => row.getAttribute('aria-selected') === 'true');
    const index = fromTarget >= 0 ? fromTarget : focused >= 0 ? focused : Math.max(selectedIndex, 0);

    let next = index;
    if (event.key === 'ArrowDown') next = (index + 1) % rows.length;
    else if (event.key === 'ArrowUp') next = (index - 1 + rows.length) % rows.length;
    else if (event.key === 'Home') next = 0;
    else next = rows.length - 1;

    event.preventDefault();
    event.stopPropagation();
    const target = rows[next];
    if (!target) return;
    target.focus();
    const key = target.getAttribute('data-key');
    if (key) setSelected(key);
  };

  return (
    <section aria-label="Provider references" className="px-6 pb-6">
      <h2 className="text-3xs uppercase tracking-[0.24em] text-text-muted mb-2">
        Provider references
      </h2>
      <div
        ref={listRef}
        role="listbox"
        aria-label="Provider references"
        onKeyDown={onKeyDown}
      >
        {references.map((ref) => (
          <button
            key={ref.key}
            type="button"
            role="option"
            data-key={ref.key}
            aria-selected={ref.key === selected}
            tabIndex={ref.key === tabStopKey ? 0 : -1}
            onClick={() => setSelected(ref.key)}
            className="w-full text-left px-3 py-2 border-b border-border-subtle flex items-center gap-3"
          >
            <span className="min-w-0 flex flex-col">
              <span className="font-mono text-xs text-text-primary truncate">{ref.key}</span>
              {ref.error && (
                <span className="text-3xs text-status-error truncate" title={ref.error}>
                  {ref.error}
                </span>
              )}
            </span>
            <span className="text-3xs uppercase tracking-wider px-1.5 py-0.5 rounded bg-surface-elevated text-text-muted">
              {ref.provider}
            </span>
            <span className="text-3xs text-text-muted">{consumerCount(ref.consumers)}</span>
            <span
              className={cn('ml-auto text-3xs uppercase tracking-wider px-1.5 py-0.5 rounded', statusClass(ref.status))}
              title={ref.error ?? undefined}
            >
              {ref.status}
            </span>
          </button>
        ))}
      </div>
      {current && (
        <div aria-label="Provider reference inspector" className="mt-3 rounded-lg border border-border-subtle p-3 text-xs space-y-2">
          <p>Provider: {current.provider}</p>
          <p>Type: {providers.find((item) => item.name === current.provider)?.type ?? ''}</p>
          <p>Path: {current.path}</p>
          <p>Status: {current.status}</p>
          {current.error && <p>Error: {current.error}</p>}
          {current.last_resolved && (
            <p>
              Last resolved:{' '}
              <time
                dateTime={current.last_resolved}
                title={new Date(current.last_resolved).toLocaleString()}
              >
                {formatStampOrUnknown(current.last_resolved)}
              </time>
            </p>
          )}
          <ConsumerList consumers={current.consumers} previewLimit={null} />
        </div>
      )}
    </section>
  );
}
