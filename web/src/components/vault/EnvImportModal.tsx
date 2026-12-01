import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type DragEvent,
} from 'react';
import {
  AlertTriangle,
  Eye,
  EyeOff,
  FileUp,
  Upload,
  X,
} from 'lucide-react';
import { cn } from '../../lib/cn';
import { Button } from '../ui/Button';
import { useFocusTrap } from '../../hooks/useFocusTrap';
import { useNavigationGuard } from '../../hooks/useNavigationGuard';
import { ConfirmDialog } from '../ui/ConfirmDialog';
import { SECRET_PREVIEW } from './VariableRow';
import { VariableSecretToggle } from './VariableSecretToggle';
import { VariableTypeSelector } from './VariableTypeSelector';
import { validateVariableInput } from './variableTypeHelpers';
import { parseImport } from '../../lib/parseFile';
import type { ParsedEnvEntry } from '../../lib/envParser';
import type {
  ImportVariableInput,
  Variable,
  VariableSet,
  VariableType,
} from '../../lib/api';

export interface EnvImportModalProps {
  onClose: () => void;
  onImport: (vars: ImportVariableInput[]) => Promise<{ imported: number }>;
  existingVariables: Variable[];
  sets: VariableSet[];
  // Optional initial set assignment for every parsed row. Used when the user
  // opens the modal while a set filter is active in the workspace.
  defaultSet?: string;
  // Optional content to pre-seed the input with — used when the modal is
  // opened by dropping a file onto the workspace. `.env` or JSON is auto-
  // detected by parseImport, so this is just the raw file text.
  initialText?: string;
  // Rejects blank values on submit. Set when the modal is opened to fix
  // missing variables: storing an empty value there would clear the drift
  // warning while leaving the deploy just as broken, so the one path whose
  // whole purpose is supplying values refuses to accept none. Ordinary
  // imports leave this off, since an intentionally empty value is valid.
  requireValues?: boolean;
}

interface RowOverride {
  type?: VariableType;
  set?: string;
  isSecret?: boolean;
  skipped?: boolean;
  revealed?: boolean;
}

interface RowState {
  // Stable client id; not sent to the server.
  id: string;
  key: string;
  value: string;
  type: VariableType;
  set: string; // '' = unassigned
  isSecret: boolean;
  skipped: boolean;
  revealed: boolean;
	metadata: ParsedEnvEntry['metadata'];
}

function rowFromParsed(
  entry: ParsedEnvEntry,
  defaultSet: string,
  index: number,
  exists: boolean,
  override?: RowOverride,
): RowState {
  return {
    id: `${entry.line}-${index}`,
    key: entry.key,
    value: entry.value,
    type: override?.type ?? entry.type,
    // Precedence: a per-row user tweak, then a value the source carried
    // explicitly (JSON v2), then the workspace/secure default.
    set: override?.set ?? entry.set ?? defaultSet,
    // Default new imports to "secret" per Article XII secure default — the
    // user can toggle to plaintext per row if needed.
    isSecret: override?.isSecret ?? entry.isSecret ?? true,
    // A key that already exists starts skipped: overwriting it destroys the
    // stored value, so it takes an explicit un-skip. The default is derived
    // here, never written into overrides, so a user's choice always wins.
    skipped: override?.skipped ?? exists,
    revealed: override?.revealed ?? false,
		metadata: entry.metadata,
  };
}

// Parent mounts this conditionally; unmount on close gives us free state
// reset and removes the need for an open/close-driven effect.
export function EnvImportModal({
  onClose,
  onImport,
  existingVariables,
  sets,
  defaultSet = '',
  initialText = '',
  requireValues = false,
}: EnvImportModalProps) {
  const titleId = useId();
  const closeRef = useRef<HTMLButtonElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const panelRef = useFocusTrap<HTMLDivElement>({
    active: true,
    initialFocusRef: textareaRef,
  });

  // Seeded once from initialText; the modal is mounted fresh on each open
  // (see the unmount-resets-state note above), so a plain initializer is
  // enough — no open/close effect needed.
  const [text, setText] = useState(initialText);
  // Per-key user overrides — survive re-parses so small textarea edits don't
  // wipe per-row tweaks. Keyed by variable key, not by parser line, since
  // line numbers shift as the user types.
  const [overrides, setOverrides] = useState<Record<string, RowOverride>>({});
  const [ignoredOpen, setIgnoredOpen] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [dragOver, setDragOver] = useState(false);
  const [confirmDiscard, setConfirmDiscard] = useState(false);

  const parsed = useMemo(() => parseImport(text), [text]);

  const setNames = useMemo(() => sets.map((s) => s.name), [sets]);

  // A stale ?set=<deleted-name> deep link would seed rows with a set that has
  // no matching <option>, which React renders as a blank select. Fall back to
  // unassigned rather than showing an empty control.
  const effectiveDefaultSet = useMemo(
    () => (defaultSet && setNames.includes(defaultSet) ? defaultSet : ''),
    [defaultSet, setNames],
  );

  const existingKeys = useMemo(
    () => new Set(existingVariables.map((v) => v.key)),
    [existingVariables],
  );

  const rows = useMemo<RowState[]>(
    () =>
      parsed.entries.map((entry, idx) =>
        rowFromParsed(
          entry,
          effectiveDefaultSet,
          idx,
          existingKeys.has(entry.key),
          overrides[entry.key],
        ),
      ),
    [parsed.entries, effectiveDefaultSet, existingKeys, overrides],
  );

  // Seeded text counts as pristine, and revealing a value is not a choice
  // the import would lose.
  const dirty =
    text !== initialText ||
    Object.values(overrides).some(
      (o) =>
        o.type !== undefined ||
        o.set !== undefined ||
        o.isSecret !== undefined ||
        o.skipped !== undefined,
    );

  // Escape, the backdrop, the X, and Cancel all land here: a dirty modal asks
  // before discarding. During an in-flight import the dismiss falls through.
  const requestClose = useCallback(() => {
    if (confirmDiscard) return;
    if (dirty && !submitting) {
      setConfirmDiscard(true);
      return;
    }
    onClose();
  }, [confirmDiscard, dirty, submitting, onClose]);

  useNavigationGuard({ dirty, label: 'variable import', onDiscard: onClose });

  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        requestClose();
      }
    };
    document.addEventListener('keydown', handler);
    return () => document.removeEventListener('keydown', handler);
  }, [requestClose]);

  const counts = useMemo(() => {
    let newCount = 0;
    let conflicts = 0;
    let skipped = 0;
    for (const r of rows) {
      const exists = existingKeys.has(r.key);
      if (r.skipped) {
        skipped++;
        continue;
      }
      if (exists) conflicts++;
      else newCount++;
    }
    return { newCount, conflicts, skipped };
  }, [rows, existingKeys]);

  // Per-row type validation, keyed by row id. Imports must not push values
  // that don't satisfy their declared type — the value is normalized (e.g.
  // `list` → JSON array) before submit, mirroring the manual add path.
  const validations = useMemo(() => {
    const m: Record<
      string,
      { ok: true; normalized: string } | { ok: false; error: string }
    > = {};
    for (const r of rows) {
      if (r.skipped) continue;
      m[r.id] = validateVariableInput(r.type, r.value);
    }
    return m;
  }, [rows]);

  const invalidCount = useMemo(
    () => Object.values(validations).filter((v) => !v.ok).length,
    [validations],
  );

  const handleFile = useCallback(async (file: File) => {
    const content = await file.text();
    setText((prev) => (prev ? prev + '\n' + content : content));
  }, []);

  const onDrop = useCallback(
    (e: DragEvent<HTMLDivElement>) => {
      e.preventDefault();
      setDragOver(false);
      const file = e.dataTransfer.files?.[0];
      if (file) handleFile(file);
    },
    [handleFile],
  );

  const onFilePicked = useCallback(
    (e: React.ChangeEvent<HTMLInputElement>) => {
      const file = e.target.files?.[0];
      if (file) handleFile(file);
      // Reset so the same file can be re-picked after editing.
      e.target.value = '';
    },
    [handleFile],
  );

  const updateRow = useCallback(
    (key: string, patch: RowOverride) => {
      setOverrides((prev) => ({
        ...prev,
        [key]: { ...(prev[key] ?? {}), ...patch },
      }));
    },
    [],
  );

  // Bulk skip for every row that would overwrite an existing variable. There
  // is no server-side history to undo an overwrite, so the cheap safety is
  // preventing it in one click rather than recovering afterward. Toggling off
  // only un-skips the conflicting rows, leaving individually skipped new rows
  // alone.
  const conflictKeys = useMemo(
    () => rows.filter((r) => existingKeys.has(r.key)).map((r) => r.key),
    [rows, existingKeys],
  );
  const allConflictsSkipped =
    conflictKeys.length > 0 &&
    conflictKeys.every((k) => rows.find((r) => r.key === k)?.skipped);

  const toggleSkipAllConflicts = useCallback(() => {
    const skipped = !allConflictsSkipped;
    setOverrides((prev) => {
      const next = { ...prev };
      for (const key of conflictKeys) {
        next[key] = { ...(next[key] ?? {}), skipped };
      }
      return next;
    });
  }, [allConflictsSkipped, conflictKeys]);

  // One write per distinct key. A later per-row change overwrites that key,
  // and a row parsed after this click keeps its source default.
  const setAllVisibility = useCallback((isSecret: boolean) => {
    const keys = [...new Set(rows.map((row) => row.key))];
    setOverrides((prev) => {
      const next = { ...prev };
      for (const key of keys) {
        next[key] = { ...(next[key] ?? {}), isSecret };
      }
      return next;
    });
  }, [rows]);

  const visibilityCounts = useMemo(() => {
    let secret = 0;
    let plaintext = 0;
    for (const row of rows) {
      if (row.skipped) continue;
      if (row.isSecret) secret++;
      else plaintext++;
    }
    return { secret, plaintext };
  }, [rows]);

  const handleImport = useCallback(async () => {
    const active = rows.filter((r) => !r.skipped);
    if (active.length === 0) {
      setSubmitError('Nothing to import — every row is skipped.');
      return;
    }
    if (requireValues) {
      const blank = active.filter((r) => r.value.trim() === '');
      if (blank.length > 0) {
        setSubmitError(
          `Give ${blank.length === 1 ? 'the variable' : `all ${blank.length} variables`} a value, or skip ${blank.length === 1 ? 'it' : 'them'}. An empty value would hide the warning without fixing the stack.`,
        );
        return;
      }
    }
    const invalid = active.filter((r) => !validations[r.id]?.ok);
    if (invalid.length > 0) {
      setSubmitError(
        `Fix ${invalid.length} value${invalid.length === 1 ? '' : 's'} that don't match their type before importing.`,
      );
      return;
    }
    const toSubmit = active.map<ImportVariableInput>((r) => {
      const v = validations[r.id];
      return {
        key: r.key,
        // v is guaranteed ok here (invalid rows blocked above).
        value: v && v.ok ? v.normalized : r.value,
        type: r.type,
        isSecret: r.isSecret,
        set: r.set || undefined,
		description: r.metadata?.description,
		docs: r.metadata?.docs,
		example: r.metadata?.example,
		deprecated: r.metadata?.deprecated,
      };
    });
    setSubmitting(true);
    setSubmitError(null);
    try {
      await onImport(toSubmit);
      onClose();
    } catch (err) {
      setSubmitError(
        err instanceof Error ? err.message : 'Import failed',
      );
    } finally {
      setSubmitting(false);
    }
  }, [rows, validations, requireValues, onImport, onClose]);

  return (
    <div
      className={cn(
        'fixed inset-0 z-modal animate-fade-in-scale',
        'bg-background/80 backdrop-blur-sm flex items-center justify-center',
      )}
    >
      <div className="absolute inset-0" onClick={requestClose} />

      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        className={cn(
          'relative glass-panel-elevated rounded-xl shadow-lg',
          'w-[min(1100px,calc(100vw-2rem))] max-h-[min(840px,calc(100vh-2rem))] flex flex-col',
        )}
      >
        {/* Header */}
        <header className="flex-shrink-0 flex items-center justify-between px-5 py-3 border-b border-border-subtle">
          <div className="flex items-center gap-3">
            <div className="p-1.5 rounded-lg bg-primary/10 border border-primary/20">
              <FileUp size={14} className="text-primary" />
            </div>
            <div>
              <h2
                id={titleId}
                className="text-sm font-semibold text-text-primary tracking-tight"
              >
                Import variables
              </h2>
              <p className="text-3xs text-text-muted uppercase tracking-[0.18em]">
                paste · drop · pick a .env or .json file
              </p>
            </div>
          </div>
          <button
            ref={closeRef}
            onClick={requestClose}
            className="p-1.5 rounded-lg hover:bg-surface-highlight transition-colors text-text-muted hover:text-text-primary"
            aria-label="Close import"
          >
            <X size={14} />
          </button>
        </header>

        {/* Body — two-column split on wide viewports, stacked otherwise */}
        <div className="flex-1 min-h-0 grid grid-cols-1 md:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)] overflow-hidden">
          {/* Left column: input */}
          <div className="flex flex-col min-h-0 border-r border-border-subtle">
            <div
              onDragOver={(e) => {
                e.preventDefault();
                setDragOver(true);
              }}
              onDragLeave={() => setDragOver(false)}
              onDrop={onDrop}
              className={cn(
                'flex-1 min-h-0 flex flex-col relative transition-colors',
                dragOver && 'bg-primary/5',
              )}
            >
              <textarea
                ref={textareaRef}
                value={text}
                onChange={(e) => setText(e.target.value)}
                aria-label="Environment file content"
                placeholder={`# Paste .env content or drop a file\nDATABASE_URL=postgres://localhost/app\nAPI_KEY="sk_live_..."`}
                spellCheck={false}
                className={cn(
                  'flex-1 min-h-0 w-full bg-transparent text-xs font-mono text-text-primary',
                  'placeholder:text-text-muted resize-none',
                  'px-4 py-4 leading-relaxed',
                )}
              />
              {dragOver && (
                <div className="pointer-events-none absolute inset-3 rounded-lg border-2 border-dashed border-primary/50 flex items-center justify-center bg-primary/5 text-primary text-xs">
                  <Upload size={14} className="mr-2" /> Drop the .env file
                </div>
              )}
            </div>

            <div className="flex-shrink-0 flex items-center justify-between gap-2 px-4 py-2 border-t border-border-subtle">
              {/* Native button so Tab, Enter, and Space open the file dialog.
                  The input stays hidden and out of the tab order. */}
              <button
                type="button"
                onClick={() => fileInputRef.current?.click()}
                className="flex items-center gap-1.5 text-3xs text-text-muted hover:text-text-primary cursor-pointer transition-colors rounded"
              >
                <Upload size={11} />
                Pick a file
              </button>
              <input
                ref={fileInputRef}
                type="file"
                accept=".env,.json,text/plain,application/json"
                onChange={onFilePicked}
                tabIndex={-1}
                aria-hidden="true"
                className="hidden"
              />
              <span className="text-3xs text-text-muted font-mono">
                {text.length} chars
              </span>
            </div>
          </div>

          {/* Right column: preview */}
          <div className="flex flex-col min-h-0">
            {rows.length === 0 && parsed.ignored.length === 0 && (
              <div className="flex-1 flex items-center justify-center px-8 py-12 text-center">
                <div className="space-y-3">
                  <div className="mx-auto w-12 h-12 rounded-xl bg-primary/5 border border-primary/15 flex items-center justify-center">
                    <FileUp size={18} className="text-primary" />
                  </div>
                  <p className="text-xs text-text-muted leading-relaxed max-w-xs">
                    Paste a few <code className="font-mono text-text-secondary">KEY=value</code>{' '}
                    pairs to preview what will be imported.
                  </p>
                </div>
              </div>
            )}

            {rows.length > 0 && (
              <div
                role="group"
                aria-label="Set visibility for all rows"
                className="flex-shrink-0 flex flex-wrap items-center gap-2 px-3 py-2 border-b border-border-subtle"
              >
                <button
                  type="button"
                  onClick={() => setAllVisibility(true)}
                  className="rounded-md border border-border/40 px-2 py-1 text-3xs text-text-secondary transition-colors hover:bg-surface-highlight hover:text-text-primary"
                >
                  All secret
                </button>
                <button
                  type="button"
                  onClick={() => setAllVisibility(false)}
                  className="rounded-md border border-border/40 px-2 py-1 text-3xs text-text-secondary transition-colors hover:bg-surface-highlight hover:text-text-primary"
                >
                  All plaintext
                </button>
                <span className="text-3xs font-mono text-text-muted">
                  {visibilityCounts.secret} secret · {visibilityCounts.plaintext} plaintext
                </span>
              </div>
            )}

            {rows.length > 0 && (
              <div className="flex-1 min-h-0 overflow-auto scrollbar-dark">
                {/* w-full only. min-width: max-content ignores break-all and
                    sizes the table to an unwrapped value, which scrolls the
                    controls out of view. Visibility stays nowrap; this
                    scroller still scrolls if the control columns do not fit. */}
                <table className="w-full text-left">
                  <thead className="sticky top-0 bg-surface-elevated/95 backdrop-blur-sm">
                    <tr className="text-3xs uppercase tracking-[0.18em] text-text-muted border-b border-border-subtle">
                      <th className="px-3 py-2 font-medium">Key</th>
                      <th className="px-2 py-2 font-medium">Value</th>
                      <th className="px-2 py-2 font-medium whitespace-nowrap">Visibility</th>
                      <th className="px-2 py-2 font-medium">Type</th>
                      <th className="px-2 py-2 font-medium">Set</th>
                      <th className="px-2 py-2 font-medium w-12 text-right">Skip</th>
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map((r) => {
                      const exists = existingKeys.has(r.key);
                      const v = validations[r.id];
                      const rowError = !r.skipped && v && !v.ok ? v.error : null;
                      return (
                        <tr
                          key={r.id}
                          className={cn(
                            'border-b border-border-subtle/60 transition-opacity',
                            r.skipped && 'opacity-40',
                            rowError && 'bg-status-error/5',
                          )}
                        >
                          <td className="px-3 py-2 align-top">
                            <div className="flex items-center gap-2">
                              <span
                                className={cn(
                                  'text-xs font-mono font-medium text-text-primary',
                                  r.skipped && 'line-through',
                                )}
                              >
                                {r.key}
                              </span>
                              {exists && (
                                <span
                                  className="text-3xs font-mono uppercase tracking-wider px-1.5 py-0.5 rounded bg-status-pending/15 text-status-pending"
                                  title={
                                    r.skipped
                                      ? 'A variable with this key already exists; this row is skipped and will not be written'
                                      : undefined
                                  }
                                >
                                  {r.skipped ? 'exists' : 'overwrites'}
                                </span>
                              )}
                            </div>
                          </td>
                          <td className="px-2 py-2 align-top">
                            <div className="flex items-center gap-1.5">
                              <code
                                className={cn(
                                  'text-2xs font-mono text-text-secondary break-all min-w-0',
                                  r.skipped && 'line-through',
                                )}
                                style={{ wordBreak: 'break-all' }}
                              >
                                {r.revealed ? r.value : r.value.length === 0 ? '' : SECRET_PREVIEW}
                              </code>
                              {r.value.length > 0 && (
                                <button
                                  type="button"
                                  onClick={() =>
                                    updateRow(r.key, { revealed: !r.revealed })
                                  }
                                  className="hit-target flex-shrink-0 p-0.5 rounded text-text-muted hover:text-text-primary transition-colors"
                                  title={r.revealed ? 'Hide value' : 'Reveal value'}
                                  aria-label={r.revealed ? 'Hide value' : 'Reveal value'}
                                >
                                  {r.revealed ? <EyeOff size={11} /> : <Eye size={11} />}
                                </button>
                              )}
                            </div>
                            {rowError && (
                              <p className="mt-1 text-3xs text-status-error">
                                {rowError}
                              </p>
                            )}
                          </td>
                          <td className="px-2 py-2 align-top whitespace-nowrap">
                            <VariableSecretToggle
                              isSecret={r.isSecret}
                              onChange={(next) => updateRow(r.key, { isSecret: next })}
                              label={`Visibility for ${r.key}`}
                            />
                          </td>
                          <td className="px-2 py-2 align-top">
                            <VariableTypeSelector
                              value={r.type}
                              onChange={(t) => updateRow(r.key, { type: t })}
                            />
                          </td>
                          <td className="px-2 py-2 align-top">
                            <select
                              value={r.set}
                              onChange={(e) =>
                                updateRow(r.key, { set: e.target.value })
                              }
                              aria-label="Variable set"
                              className="bg-surface border border-border rounded-md px-1.5 py-0.5 text-3xs text-text-secondary transition-colors"
                            >
                              <option value="">No set</option>
                              {setNames.map((name) => (
                                <option key={name} value={name}>
                                  {name}
                                </option>
                              ))}
                            </select>
                          </td>
                          <td className="px-2 py-2 align-top text-right">
                            <input
                              type="checkbox"
                              checked={r.skipped}
                              onChange={(e) =>
                                updateRow(r.key, { skipped: e.target.checked })
                              }
                              className="accent-status-error"
                              aria-label={`Skip ${r.key}`}
                            />
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}

            {parsed.ignored.length > 0 && (
              <div className="flex-shrink-0 border-t border-border-subtle">
                <button
                  onClick={() => setIgnoredOpen((v) => !v)}
                  className="w-full flex items-center gap-2 px-3 py-2 text-3xs uppercase tracking-[0.18em] text-status-pending hover:bg-surface-highlight/40 transition-colors"
                >
                  <AlertTriangle size={11} />
                  {parsed.ignored.length} line
                  {parsed.ignored.length === 1 ? '' : 's'} ignored
                  <span className="ml-auto text-text-muted normal-case tracking-normal">
                    {ignoredOpen ? 'hide' : 'show'}
                  </span>
                </button>
                {ignoredOpen && (
                  <ul className="max-h-32 overflow-y-auto scrollbar-dark px-3 pb-3 space-y-1 text-2xs font-mono">
                    {parsed.ignored.map((il) => (
                      <li
                        key={`${il.line}-${il.raw}`}
                        className="flex gap-2 text-text-muted"
                      >
                        <span className="flex-shrink-0 w-8 text-right text-status-error">
                          {il.line}
                        </span>
                        <code className="flex-1 break-all">{il.raw || '«empty»'}</code>
                        <span className="flex-shrink-0 text-text-muted italic">
                          {il.reason}
                        </span>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            )}
          </div>
        </div>

        {conflictKeys.length > 0 && (
          <p className="flex-shrink-0 px-5 pt-2 text-3xs text-status-pending">
            {conflictKeys.length === 1
              ? '1 key already exists.'
              : `${conflictKeys.length} keys already exist.`}{' '}
            Skipped rows are not written. Clear Skip on a row to overwrite it.
          </p>
        )}
        {counts.conflicts > 0 && (
          <p className="flex-shrink-0 px-5 pt-2 text-3xs text-status-pending">
            Rows marked overwrites replace the stored value for that key.
          </p>
        )}

        {/* Footer */}
        <footer className="flex-shrink-0 flex items-center justify-between gap-3 px-5 py-3 border-t border-border-subtle">
          <div className="flex items-center gap-3 text-2xs font-mono text-text-muted">
            <span>
              <span className="text-status-running font-semibold">{counts.newCount}</span>{' '}
              new
            </span>
            <span className="text-text-muted">·</span>
            <span>
              <span className="text-status-pending font-semibold">
                {counts.conflicts}
              </span>{' '}
              overwrite{counts.conflicts === 1 ? '' : 's'}
            </span>
            <span className="text-text-muted">·</span>
            <span>
              <span className="text-status-error font-semibold">{counts.skipped}</span>{' '}
              skipped
            </span>
            {conflictKeys.length > 0 && (
              <label className="flex items-center gap-1.5 cursor-pointer text-text-muted hover:text-text-secondary transition-colors normal-case">
                <input
                  type="checkbox"
                  checked={allConflictsSkipped}
                  onChange={toggleSkipAllConflicts}
                  className="accent-primary"
                />
                Skip all conflicts
              </label>
            )}
            {invalidCount > 0 && (
              <>
                <span className="text-text-muted">·</span>
                <span className="text-status-error">
                  <span className="font-semibold">{invalidCount}</span> invalid
                </span>
              </>
            )}
          </div>

          <div className="flex items-center gap-3">
            {submitError && (
              <span role="alert" className="text-3xs text-status-error">
                {submitError}
              </span>
            )}
            <button
              onClick={requestClose}
              className="px-3 py-1.5 text-xs text-text-secondary hover:text-text-primary rounded-lg transition-colors"
            >
              Cancel
            </button>
            <Button
              variant="primary"
              size="sm"
              onClick={handleImport}
              disabled={
                submitting ||
                counts.newCount + counts.conflicts === 0 ||
                invalidCount > 0
              }
            >
              <FileUp size={12} />
              {submitting ? 'Importing...' : importLabel(counts.newCount, counts.conflicts)}
            </Button>
          </div>
        </footer>

        {/* Inside the trapped panel so both focus traps agree on Tab. */}
        <ConfirmDialog
          isOpen={confirmDiscard}
          onClose={() => setConfirmDiscard(false)}
          onConfirm={() => {
            setConfirmDiscard(false);
            onClose();
          }}
          title="Discard import"
          message={
            <p>
              This import has content or row choices that have not been imported. Discard them?
            </p>
          }
          confirmLabel="Discard"
          cancelLabel="Keep editing"
          variant="danger"
        />
      </div>
    </div>
  );
}

// importLabel names new rows and overwrites separately so an overwrite is
// never hidden inside a single total. The two counts are disjoint.
function importLabel(newCount: number, conflicts: number): string {
  if (conflicts === 0) return newCount > 0 ? `Import ${newCount}` : 'Import';
  if (newCount === 0) return `Overwrite ${conflicts}`;
  return `Import ${newCount}, overwrite ${conflicts}`;
}
