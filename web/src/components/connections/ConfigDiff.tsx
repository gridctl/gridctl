import { Fragment } from 'react';
import { cn } from '../../lib/cn';
import { diffHunks, diffLines, MAX_DIFF_LINES, type DiffToken } from '../../lib/diff';
import { escapeNonPrintable } from '../../lib/nonPrintable';
import { classifyUnifiedDiff, type UnifiedLine } from '../../lib/unifiedDiff';

function DiffLine({ token }: { token: DiffToken }) {
  const prefix = token.kind === 'added' ? '+ ' : token.kind === 'removed' ? '- ' : '  ';
  return (
    <span
      className={cn(
        'block px-1',
        token.kind === 'added' && 'bg-status-running/10 text-status-running',
        token.kind === 'removed' && 'bg-status-error/10 text-status-error',
        token.kind === 'same' && 'text-text-secondary',
      )}
    >
      {prefix}
      {escapeNonPrintable(token.text)}
    </span>
  );
}

function visibleHunks(hunks: DiffToken[][]): { shown: DiffToken[][]; hidden: number } {
  let budget = MAX_DIFF_LINES;
  const shown: DiffToken[][] = [];
  let hidden = 0;
  for (const hunk of hunks) {
    if (budget <= 0) {
      hidden += hunk.length;
      continue;
    }
    if (hunk.length <= budget) {
      shown.push(hunk);
      budget -= hunk.length;
      continue;
    }
    shown.push(hunk.slice(0, budget));
    hidden += hunk.length - budget;
    budget = 0;
  }
  return { shown, hidden };
}

// ConfigDiff renders a before/after pair as hunks: changed lines with three
// lines of context, a prefix on every line, and a summary of the counts.
export function ConfigDiff({
  before,
  after,
  label,
}: {
  before: string;
  after: string;
  label: string;
}) {
  if (before === after) {
    return <p className="text-xs text-text-muted">No change to this file</p>;
  }
  const tokens = diffLines(before, after);
  const added = tokens.filter((t) => t.kind === 'added').length;
  const removed = tokens.filter((t) => t.kind === 'removed').length;
  const { shown, hidden } = visibleHunks(diffHunks(tokens, 3));
  return (
    <div className="space-y-1">
      <p className="text-xs text-text-secondary">
        {added} added, {removed} removed
      </p>
      <div
        role="region"
        aria-label={label}
        tabIndex={0}
        className="max-h-72 overflow-y-auto overflow-x-auto rounded border border-border/40 bg-background/60 scrollbar-dark"
      >
        <pre className="text-2xs font-mono leading-relaxed p-2 whitespace-pre-wrap break-words">
          {shown.map((hunk, h) => (
            <Fragment key={h}>
              {h > 0 && <span className="block px-1 text-text-muted">...</span>}
              {hunk.map((token, i) => (
                <DiffLine key={i} token={token} />
              ))}
            </Fragment>
          ))}
        </pre>
      </div>
      {hidden > 0 && (
        <p className="text-3xs text-text-muted">Diff truncated at {MAX_DIFF_LINES} lines.</p>
      )}
    </div>
  );
}

function UnifiedLineView({ line }: { line: UnifiedLine }) {
  return (
    <span
      data-kind={line.kind}
      className={cn(
        'block px-1',
        line.kind === 'added' && 'bg-status-running/10 text-status-running',
        line.kind === 'removed' && 'bg-status-error/10 text-status-error',
        line.kind === 'context' && 'text-text-secondary',
        line.kind === 'hunk' && 'text-primary',
        (line.kind === 'header' || line.kind === 'note') && 'text-text-muted',
      )}
    >
      {escapeNonPrintable(line.text) || ' '}
    </span>
  );
}

// UnifiedConfigDiff renders a unified diff string with the same line styling
// as ConfigDiff. An empty string renders nothing.
export function UnifiedConfigDiff({ diff, label }: { diff: string; label: string }) {
  if (!diff) return null;
  const lines = classifyUnifiedDiff(diff);
  const visible = lines.slice(0, MAX_DIFF_LINES);
  const hidden = lines.length - visible.length;
  const caption = escapeNonPrintable(label);
  return (
    <div className="space-y-1">
      <p className="text-3xs uppercase tracking-wide text-text-muted">{caption}</p>
      <div
        role="region"
        aria-label={caption}
        tabIndex={0}
        className="max-h-72 overflow-y-auto overflow-x-auto rounded border border-border/40 bg-background/60 scrollbar-dark"
      >
        <pre className="text-2xs font-mono leading-relaxed p-2 whitespace-pre-wrap break-words">
          {visible.map((line, i) => (
            <UnifiedLineView key={i} line={line} />
          ))}
        </pre>
      </div>
      {hidden > 0 && (
        <p className="text-3xs text-text-muted">Diff truncated at {MAX_DIFF_LINES} lines.</p>
      )}
    </div>
  );
}
