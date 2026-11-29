import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import {
  ArrowUpRight,
  Copy,
  Eye,
  EyeOff,
  Lock,
  Pencil,
  RefreshCw,
  Trash2,
} from 'lucide-react';
import { cn } from '../../lib/cn';
import { Button } from '../ui/Button';
import { CodeViewer } from '../ui/CodeViewer';
import { ConfirmDialog } from '../ui/ConfirmDialog';
import { IconButton } from '../ui/IconButton';
import { copySecretWithToast, showToast } from '../ui/Toast';
import { describeError, isCancellation } from '../../lib/describeError';
import { InspectorHeader, PaneAnchor } from '../inspector';
import { generateSecret } from '../../lib/generateSecret';
import { useRevealedValues } from '../../hooks/useRevealedValues';
import { useNavigationGuard } from '../../hooks/useNavigationGuard';
import { ConsumerList } from './ConsumerList';
import { formatStampOrUnknown } from '../../lib/time';
import { isNavigable } from './consumerHelpers';
import { SecretGenerator } from './SecretGenerator';
import { SECRET_PREVIEW } from './VariableRow';
import { VariableSecretToggle } from './VariableSecretToggle';
import { VariableTypeBadge } from './VariableTypeBadge';
import { VariableTypeSelector } from './VariableTypeSelector';
import { VariableValueInput } from './VariableValueInput';
import { parseBool, validateVariableInput } from './variableTypeHelpers';
import type {
  Consumer,
  UpdateVariableInput,
  Variable,
  VariableType,
} from '../../lib/api';

// Sentinel option value for "remove from set" in the move select. Not a real
// set name (mirrors the workspace's __all__/__none__ URL sentinels).
const UNASSIGN_OPTION = '__unassign__';

function toastFailure(err: unknown, context: string) {
  if (isCancellation(err)) return;
  const described = describeError(err, context);
  showToast(
    'error',
    described.text,
    described.fullDetail ? { detail: described.fullDetail } : undefined,
  );
}

// Rotated secrets use the generator's defaults: 24 chars, all classes.
const ROTATE_OPTIONS = {
  length: 24,
  upper: true,
  lower: true,
  digits: true,
  symbols: true,
} as const;

// Converts a stored (normalized) value back into the human form
// VariableValueInput expects: list values are stored as JSON arrays but edited
// comma-separated; bool tokens collapse to "true"/"false".
function toInputForm(type: VariableType, raw: string): string {
  if (type === 'list') {
    try {
      const parsed: unknown = JSON.parse(raw);
      if (Array.isArray(parsed)) return parsed.join(', ');
    } catch {
      // Fall through to the raw value.
    }
    return raw;
  }
  if (type === 'bool') {
    return parseBool(raw) ? 'true' : 'false';
  }
  return raw;
}

// Splits a stored list value into its items for the chip read view.
function parseListItems(raw: string): string[] {
  try {
    const parsed: unknown = JSON.parse(raw);
    if (Array.isArray(parsed)) return parsed.map(String);
  } catch {
    // Fall through to comma splitting.
  }
  return raw
    .split(',')
    .map((p) => p.trim())
    .filter((p) => p !== '');
}

export interface VariableInspectorProps {
  // The selected variable, or null for the overview state.
  variable: Variable | null;
  consumers: Consumer[];
  // Full variable list + usage index, for the overview stats. Null while the
  // store hasn't loaded (or the vault is locked).
  allVariables: Variable[] | null;
  usage: Record<string, Consumer[]>;
  // All set names, regardless of the active list filter.
  setNames: string[];
  locked: boolean;
  // False when the usage index could not be fetched this session — the
  // overview then shows "unknown" instead of counting everything as
  // unreferenced, and the orphan callout is suppressed.
  usageLoaded?: boolean;
  compact?: boolean;
  // Increment to request edit mode for the selected variable (keyboard 'e' /
  // Enter from the list). Ignored when nothing is selected.
  editSignal?: number;
  getValue: (key: string) => Promise<{ value: string }>;
  onUpdate: (key: string, input: UpdateVariableInput) => Promise<void>;
  onAssignSet: (key: string, set: string) => void;
  onDelete: (key: string) => void;
  onConsumerClick?: (consumer: Consumer) => void;
  onClose: () => void;
  // Reports whether the inline edit form holds changes, so the workspace can
  // confirm before a selection change discards them. Reports false on unmount.
  onEditDirtyChange?: (dirty: boolean) => void;
}

/**
 * VariableInspector fills the Variables workspace right rail with the
 * selected variable's stack usage, typed value, and properties — selection
 * lives in the workspace (URL ?selected=). With no selection it renders a
 * workspace overview instead of dead space. It owns its own reveal map so
 * secret auto-hide never bleeds into the list's plaintext previews.
 */
export function VariableInspector({
  variable,
  consumers,
  allVariables,
  usage,
  setNames,
  locked,
  usageLoaded = true,
  compact,
  editSignal = 0,
  getValue,
  onUpdate,
  onAssignSet,
  onDelete,
  onConsumerClick,
  onClose,
  onEditDirtyChange,
}: VariableInspectorProps) {
  const { revealed, reveal, hide } = useRevealedValues();
  const [editing, setEditing] = useState(false);
  // Set when edit opens and cleared on a type change. The value editor
  // remounts when the type changes, and autoFocus on that remount would take
  // the arrow key's focus off the newly checked type radio.
  const [autofocusEditor, setAutofocusEditor] = useState(false);
  const [editValue, setEditValue] = useState('');
  const [editType, setEditType] = useState<VariableType>('string');
  const [editIsSecret, setEditIsSecret] = useState(true);
  const [editValid, setEditValid] = useState(true);
  const [showEditValue, setShowEditValue] = useState(false);
  const [confirmRotate, setConfirmRotate] = useState(false);
  const [confirmUnassign, setConfirmUnassign] = useState(false);
  // The generated value lives only here, and only until dismiss, selection
  // change, edit, or unmount. It is never toasted, logged, or stored.
  const [generated, setGenerated] = useState<{ key: string; value: string } | null>(null);
  // Bumped when that value must be dropped so an in-flight rotate cannot
  // publish it afterward.
  const rotateHoldEpoch = useRef(0);

  const key = variable?.key;
  const value = key !== undefined ? revealed[key] : undefined;
  const isRevealed = value !== undefined;

  // Tracks the currently inspected key so async work started for one variable
  // can detect that the selection moved on and drop its result.
  const currentKeyRef = useRef(key);
  useEffect(() => {
    currentKeyRef.current = key;
  }, [key]);

  // The original seeded input, so a type round-trip (string → bool → string)
  // can restore it instead of leaving a silently-blanked value that a Save
  // would persist.
  const [seededInput, setSeededInput] = useState<{
    type: VariableType;
    value: string;
  } | null>(null);

  // Entering edit mode always seeds the form with the actual stored value —
  // fetched when not already revealed — so saving without touching the input
  // is a no-op, never a silent wipe. The fetch stays off-screen: secrets keep
  // showEditValue=false, so the input masks while editing.
  const startEdit = useCallback(async () => {
    if (!variable) return;
    rotateHoldEpoch.current += 1;
    setGenerated(null);
    const forKey = variable.key;
    setEditType(variable.type);
    setEditIsSecret(variable.is_secret);
    setShowEditValue(!variable.is_secret);
    const current = revealed[forKey];
    if (current !== undefined) {
      const seeded = toInputForm(variable.type, current);
      setSeededInput({ type: variable.type, value: seeded });
      setEditValue(seeded);
      setAutofocusEditor(true);
      setEditing(true);
      return;
    }
    try {
      const detail = await getValue(forKey);
      // The selection may have moved while the value was in flight — opening
      // the form now would seed another variable's edit with this value.
      if (currentKeyRef.current !== forKey) return;
      const seeded = toInputForm(variable.type, detail.value);
      setSeededInput({ type: variable.type, value: seeded });
      setEditValue(seeded);
      setAutofocusEditor(true);
      setEditing(true);
    } catch (err) {
      if (currentKeyRef.current !== forKey) return;
      toastFailure(err, 'Load value for editing');
    }
  }, [variable, revealed, getValue]);

  // Reset transient state when the selection changes, so switching variables
  // never strands an edit form or a confirm dialog on the previous key.
  // Adjusting state during render (vs. an effect) avoids a cascading
  // re-render — same pattern as SkillDetailPanel.
  const [prevKey, setPrevKey] = useState(key);
  if (key !== prevKey) {
    setPrevKey(key);
    setEditing(false);
    setAutofocusEditor(false);
    setEditValue('');
    setShowEditValue(false);
    setConfirmRotate(false);
    setConfirmUnassign(false);
    setGenerated(null);
  }

  if (generated && generated.key !== key) {
    setGenerated(null);
  }

  useEffect(() => {
    return () => {
      rotateHoldEpoch.current += 1;
    };
  }, []);

  // Keyboard 'e' / Enter from the list requests edit mode via a counter prop.
  // Handled in an effect (not during render) because startEdit may fetch the
  // current value before the form opens; the last-handled signal lives in a
  // ref since it drives no rendering.
  const lastEditSignal = useRef(editSignal);
  useEffect(() => {
    if (editSignal === lastEditSignal.current) return;
    lastEditSignal.current = editSignal;
    if (!variable || editing) return;
    // Deferred a microtask so the effect body itself schedules no state
    // updates; startEdit seeds the form (and may fetch) on its own turn.
    void Promise.resolve().then(startEdit);
  }, [editSignal, variable, editing, startEdit]);

  // Re-mask when selection moves away: drop the previous key's revealed value
  // so coming back always starts masked (plaintext is simply refetched).
  useEffect(() => {
    if (key === undefined) return;
    return () => hide(key);
  }, [key, hide]);

  // Plaintext values display without a Reveal click — fetch eagerly (sticky,
  // no auto-hide) once the selection lands on a plaintext variable.
  useEffect(() => {
    if (!variable || variable.is_secret) return;
    if (revealed[variable.key] !== undefined) return;
    void reveal(
      variable.key,
      async () => (await getValue(variable.key)).value,
      false,
    ).catch(() => {
      // Read view falls back to the placeholder; no toast for a passive load.
    });
  }, [variable, revealed, reveal, getValue]);

  const handleReveal = useCallback(() => {
    if (!variable) return;
    void reveal(
      variable.key,
      async () => (await getValue(variable.key)).value,
      true,
    ).catch((err) => toastFailure(err, 'Reveal'));
  }, [variable, reveal, getValue]);

  // Copy-without-reveal: fetches the value and puts it on the clipboard while
  // the on-screen mask stays in place. The fetch-before-write order is a known
  // Safari limitation and is left as is.
  const handleCopy = useCallback(async () => {
    if (!variable) return;
    try {
      const detail = await getValue(variable.key);
      if (variable.is_secret) {
        await copySecretWithToast(detail.value);
        return;
      }
      await navigator.clipboard.writeText(detail.value);
      showToast('success', 'Copied');
    } catch (err) {
      toastFailure(err, 'Copy value');
    }
  }, [variable, getValue]);

  const handleCopyGenerated = useCallback(() => {
    if (!generated) return;
    void copySecretWithToast(generated.value);
  }, [generated]);

  const cancelEdit = useCallback(() => {
    setEditing(false);
    setAutofocusEditor(false);
    setEditValue('');
    setShowEditValue(false);
  }, []);

  const handleSave = useCallback(async () => {
    if (!variable) return;
    // Validate against the selected (possibly changed) type. Empty values are
    // allowed where the validator allows them (string only).
    const validation = validateVariableInput(editType, editValue);
    if (!validation.ok) {
      showToast('error', validation.error);
      return;
    }
    try {
      await onUpdate(variable.key, {
        value: validation.normalized,
        type: editType,
        isSecret: editIsSecret,
      });
      setEditing(false);
      setEditValue('');
      setShowEditValue(false);
      // Drop the stale revealed value: secrets re-mask, plaintext refetches.
      hide(variable.key);
      showToast('success', `Variable "${variable.key}" updated`);
    } catch (err) {
      toastFailure(err, 'Update variable');
    }
  }, [variable, editValue, editType, editIsSecret, onUpdate, hide]);

  // Switching into/out of bool clears the value (the toggle auto-seeds); other
  // type switches keep the text for reinterpreting — same policy as the
  // quick-add form. Returning to the originally seeded type restores the
  // seeded value, so a bool round-trip can't leave a blank that Save would
  // persist as an empty value.
  const handleEditTypeChange = useCallback(
    (next: VariableType) => {
      setAutofocusEditor(false);
      if (editType === 'bool' || next === 'bool') {
        setEditValue(
          seededInput && seededInput.type === next ? seededInput.value : '',
        );
      }
      setEditType(next);
    },
    [editType, seededInput],
  );

  const editDirty =
    editing &&
    variable !== null &&
    (editValue !== seededInput?.value ||
      editType !== variable.type ||
      editIsSecret !== variable.is_secret);

  const onEditDirtyChangeRef = useRef(onEditDirtyChange);
  useLayoutEffect(() => {
    onEditDirtyChangeRef.current = onEditDirtyChange;
  });
  useEffect(() => {
    if (!editDirty) return;
    onEditDirtyChangeRef.current?.(true);
    return () => onEditDirtyChangeRef.current?.(false);
  }, [editDirty]);

  useNavigationGuard({
    dirty: editDirty,
    label: `edit to ${key ?? ''}`,
    onDiscard: cancelEdit,
  });

  const handleRotate = useCallback(async () => {
    if (!variable) return;
    const forKey = variable.key;
    const epoch = rotateHoldEpoch.current;
    const value = generateSecret(ROTATE_OPTIONS);
    try {
      await onUpdate(forKey, {
        value,
        type: 'string',
        isSecret: true,
      });
      hide(forKey);
      if (rotateHoldEpoch.current === epoch && currentKeyRef.current === forKey) {
        setGenerated({ key: forKey, value });
      }
      showToast('success', `Generated a new value for "${forKey}"`);
    } catch (err) {
      // The action is labeled Generate new value; keep that name in the toast.
      toastFailure(err, 'Generate new value');
    } finally {
      setConfirmRotate(false);
    }
  }, [variable, onUpdate, hide]);

  if (!variable) {
    return (
      <aside
        aria-label="Variable inspector"
        className="relative h-full flex flex-col bg-surface-elevated border-l border-border"
      >
        <InspectorOverview
          variables={allVariables}
          usage={usage}
          usageLoaded={usageLoaded}
          locked={locked}
          compact={compact}
        />
      </aside>
    );
  }

  const canRotate = variable.type === 'string' && variable.is_secret;
  const navigableConsumer = consumers.find(isNavigable);
  // True when the variable's own set is actively injected by the stack's
  // secrets.sets block — leaving that set stops the bulk injection.
  const injectedViaSet =
    variable.set !== undefined &&
    consumers.some((c) => c.kind === 'secrets-set' && c.name === variable.set);

  return (
    <aside
      aria-label="Variable inspector"
      className="relative h-full flex flex-col bg-surface-elevated border-l border-border"
    >
      <PaneAnchor />
      <InspectorHeader
        title={variable.key}
        icon={variable.is_secret ? Lock : Eye}
        accent="primary"
        onClose={onClose}
        subtitle={
          <div className="flex items-center gap-1.5 flex-wrap mt-0.5">
            <span className="inline-flex items-center text-3xs font-medium uppercase tracking-wider px-1.5 py-0.5 rounded-full border border-border/40 bg-surface-elevated text-text-muted">
              {variable.is_secret ? 'Secret' : 'Plaintext'}
            </span>
            {variable.type === 'string' ? (
              <span className="text-3xs font-mono text-text-muted">
                string
              </span>
            ) : (
              <VariableTypeBadge type={variable.type} />
            )}
            {variable.set && (
              <span className="inline-flex items-center text-3xs font-mono px-1.5 py-0.5 rounded bg-surface-elevated text-text-secondary">
                {variable.set}
              </span>
            )}
          </div>
        }
        actions={
          <div className="flex items-center gap-0.5">
            <IconButton
              icon={Pencil}
              size="sm"
              variant="ghost"
              onClick={() => void startEdit()}
              tooltip="Edit variable"
            />
            <IconButton
              icon={Trash2}
              size="sm"
              variant="ghost"
              onClick={() => onDelete(variable.key)}
              tooltip="Delete variable"
              className="hover:text-status-error"
            />
          </div>
        }
      />

      <div
        className={cn(
          'flex-1 min-h-0 overflow-y-auto scrollbar-dark',
          compact ? 'px-3 py-3 space-y-4' : 'px-4 py-4 space-y-5',
        )}
      >
        {/* Usage leads: the consumer index is what no external secret store
            can show, so it gets the top slot. */}
        <Section title="Referenced in stack">
          {consumers.length > 0 ? (
            <div className="space-y-1">
              <p className="text-2xs text-text-secondary">
                Used by {consumers.length}{' '}
                {consumers.length === 1 ? 'site' : 'sites'}
              </p>
              <ConsumerList
                consumers={consumers}
                previewLimit={null}
                onConsumerClick={onConsumerClick}
                className="-mx-2 space-y-0.5"
              />
            </div>
          ) : usageLoaded ? (
            <div className="rounded-lg border border-border/30 bg-background/40 p-2.5 space-y-1.5">
              <p className="text-2xs text-text-secondary leading-relaxed">
                Not referenced by{' '}
                <code className="font-mono text-text-primary">
                  {'${var:…}'}
                </code>{' '}
                in the current stack.yaml, and not injected via{' '}
                <code>secrets.sets</code>.
              </p>
              <p className="text-3xs text-text-muted leading-relaxed">
                Only variable references are indexed; plain env strings are not.
              </p>
              <button
                type="button"
                onClick={() => onDelete(variable.key)}
                className="text-3xs text-status-error hover:text-status-error/80 underline underline-offset-2 transition-colors"
              >
                Delete this variable
              </button>
            </div>
          ) : (
            <p className="text-2xs text-text-muted leading-relaxed">
              Usage unknown — the reference index could not be loaded, so this
              variable may still be in use.
            </p>
          )}
        </Section>

        <Section title="Value">
          {editing ? (
            <div className="space-y-2">
              <VariableValueInput
                type={editType}
                value={editValue}
                onChange={setEditValue}
                isSecret={editIsSecret}
                revealed={showEditValue}
                onToggleReveal={() => setShowEditValue((v) => !v)}
                onValidityChange={setEditValid}
                onRequestSubmit={handleSave}
                onRequestCancel={cancelEdit}
                compact={compact}
                autoFocus={autofocusEditor}
              />
              <div className="flex flex-wrap items-center gap-2">
                <VariableTypeSelector
                  value={editType}
                  onChange={handleEditTypeChange}
                />
                <VariableSecretToggle
                  isSecret={editIsSecret}
                  onChange={setEditIsSecret}
                />
                {editType === 'string' && (
                  <SecretGenerator
                    onGenerate={setEditValue}
                    onReveal={() => setShowEditValue(true)}
                  />
                )}
              </div>
              {variable.is_secret && !editIsSecret && (
                <p className="text-3xs text-status-pending leading-relaxed">
                  Switching to plaintext displays this value in the variable
                  list and makes it visible in logs.
                </p>
              )}
              <div className="flex justify-end gap-1.5">
                <button
                  type="button"
                  onClick={cancelEdit}
                  className="px-2 py-1 text-3xs text-text-secondary hover:text-text-primary rounded transition-colors"
                >
                  Cancel
                </button>
                <Button
                  variant="primary"
                  size="sm"
                  onClick={handleSave}
                  disabled={!editValid}
                >
                  Save
                </Button>
              </div>
            </div>
          ) : (
            <div className="space-y-2">
              {isRevealed ? (
                <ValueReadView type={variable.type} value={value} />
              ) : (
                <div
                  className="text-xs font-mono text-text-muted bg-background/60 px-2 py-1.5 rounded select-none"
                  aria-label={
                    variable.is_secret ? 'Value hidden' : 'Value loading'
                  }
                >
                  {variable.is_secret ? SECRET_PREVIEW : '•••'}
                </div>
              )}
              {generated && generated.key === variable.key && (
                <div
                  role="status"
                  className="rounded-lg border border-border/30 bg-background/40 p-2.5 space-y-1.5"
                >
                  <p className="text-2xs text-text-secondary">New value generated.</p>
                  <div className="flex items-center gap-3">
                    <button
                      type="button"
                      onClick={handleCopyGenerated}
                      className="text-3xs text-primary hover:text-primary-light underline underline-offset-2 transition-colors"
                    >
                      Copy new value
                    </button>
                    <button
                      type="button"
                      onClick={() => setGenerated(null)}
                      className="text-3xs text-text-secondary hover:text-text-primary underline underline-offset-2 transition-colors"
                    >
                      Dismiss
                    </button>
                  </div>
                </div>
              )}
              <div className="flex items-center flex-wrap gap-1.5">
                <Button variant="primary" size="sm" onClick={handleCopy}>
                  <span className="inline-flex items-center gap-1">
                    <Copy size={10} /> Copy value
                  </span>
                </Button>
                {variable.is_secret && (
                  <Button type="button" variant="ghost" size="sm" onClick={handleReveal}>
                    {isRevealed ? <EyeOff size={10} /> : <Eye size={10} />} {isRevealed ? 'Hide' : 'Reveal'}
                  </Button>
                )}
                <Button type="button" variant="ghost" size="sm" onClick={() => void startEdit()}>
                  <Pencil size={10} /> Edit value
                </Button>
              </div>
            </div>
          )}
        </Section>

        <Section title="Properties">
          <dl className="space-y-1.5">
            <MetaRow label="Type" value={variable.type} mono />
            <MetaRow
              label="Visibility"
              value={variable.is_secret ? 'Secret' : 'Plaintext'}
            />
            <MetaRow
              label="Set"
              value={variable.set ?? 'Unassigned'}
              mono={Boolean(variable.set)}
            />
            {/* Absence means unknown, not never: variables untouched since
                this field shipped carry no stamp. */}
            <MetaRow
              label="Last changed"
              value={formatStampOrUnknown(variable.last_rotated)}
            />
          </dl>
          {(variable.set !== undefined ||
            setNames.filter((n) => n !== variable.set).length > 0) && (
            <select
              value=""
              onChange={(e) => {
                const next = e.target.value;
                if (!next) return;
                if (next === UNASSIGN_OPTION) {
                  // Removing a variable from a set the stack injects via
                  // secrets.sets is a behavior change — confirm it.
                  if (injectedViaSet) setConfirmUnassign(true);
                  else onAssignSet(variable.key, '');
                  return;
                }
                onAssignSet(variable.key, next);
              }}
              aria-label="Move to set"
              className="mt-2 w-full bg-surface border border-border rounded-lg px-2 py-1 text-3xs text-text-muted transition-colors"
            >
              <option value="">Move to set…</option>
              {setNames
                .filter((n) => n !== variable.set)
                .map((name) => (
                  <option key={name} value={name}>
                    {name}
                  </option>
                ))}
              {variable.set !== undefined && (
                <option value={UNASSIGN_OPTION}>
                  Unassigned (remove from set)
                </option>
              )}
            </select>
          )}
        </Section>
      </div>

      {(canRotate || navigableConsumer) && (
        <div
          className={cn(
            'flex-shrink-0 border-t border-border-subtle flex items-center flex-wrap gap-1.5',
            compact ? 'px-3 py-2' : 'px-4 py-3',
          )}
        >
          {canRotate && (
            <Button type="button" variant="ghost" size="sm" onClick={() => setConfirmRotate(true)}>
              <RefreshCw size={10} /> Generate new value
            </Button>
          )}
          {navigableConsumer && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={() => onConsumerClick?.(navigableConsumer)}
            >
              <ArrowUpRight size={10} /> Jump to Stack
            </Button>
          )}
        </div>
      )}

      <ConfirmDialog
        isOpen={confirmUnassign}
        onClose={() => setConfirmUnassign(false)}
        onConfirm={() => {
          onAssignSet(variable.key, '');
          setConfirmUnassign(false);
        }}
        title="Remove from set"
        message={
          <>
            <p>
              Remove <span className="font-mono text-primary">{variable.key}</span>{' '}
              from set{' '}
              <span className="font-mono text-primary">{variable.set}</span>?
            </p>
            <p>
              The active stack injects this set into every server env via{' '}
              <code className="font-mono">secrets.sets</code>. Removing the
              variable stops that injection on the next apply or reload.
            </p>
          </>
        }
        confirmLabel="Remove from set"
        variant="danger"
      />

      <ConfirmDialog
        isOpen={confirmRotate}
        onClose={() => setConfirmRotate(false)}
        onConfirm={handleRotate}
        title="Generate new value"
        message={
          <GenerateValueMessage
            variableKey={variable.key}
            consumers={consumers}
            usageLoaded={usageLoaded}
          />
        }
        confirmLabel="Generate and replace"
        variant="danger"
      />
    </aside>
  );
}

function GenerateValueMessage({
  variableKey,
  consumers,
  usageLoaded,
}: {
  variableKey: string;
  consumers: Consumer[];
  usageLoaded: boolean;
}) {
  return (
    <>
      <p>
        A random 24-character value replaces the current value of{' '}
        <span className="font-mono text-primary">{variableKey}</span>, and the current value
        cannot be recovered.
      </p>
      <p>
        If this value was issued by a provider (an API key or token), the generated value will
        not work with that provider. Change it at the provider and use Edit value to store it
        instead.
      </p>
      {consumers.length > 0 ? (
        <>
          <p>
            Used by {consumers.length} {consumers.length === 1 ? 'site' : 'sites'} in the current
            stack.
          </p>
          <div
            tabIndex={0}
            role="region"
            aria-label="Sites using this variable"
            className="max-h-40 overflow-y-auto scrollbar-dark focus-visible:-outline-offset-2"
          >
            <ConsumerList consumers={consumers} previewLimit={null} />
          </div>
          <p>Running servers keep the old value until the next apply or reload.</p>
        </>
      ) : usageLoaded ? (
        <p>Not referenced in the current stack.</p>
      ) : (
        <p>
          Usage unknown. The reference index could not be loaded, so this variable may still be
          in use.
        </p>
      )}
    </>
  );
}

// Type-aware read view for a revealed (or plaintext) value.
function ValueReadView({ type, value }: { type: VariableType; value: string }) {
  if (type === 'json') {
    let pretty = value;
    try {
      pretty = JSON.stringify(JSON.parse(value), null, 2);
    } catch {
      // Show the raw value when it isn't parseable.
    }
    return (
      <CodeViewer
        language="json"
        content={pretty}
        wrap
        ariaLabel="Variable value"
        className="rounded-md border border-border/30 bg-background/60 max-h-[40vh]"
      />
    );
  }
  if (type === 'list') {
    return (
      <div className="flex flex-wrap gap-1">
        {parseListItems(value).map((item, i) => (
          <span
            key={`${item}-${i}`}
            className="text-3xs font-mono px-1.5 py-0.5 rounded bg-surface-elevated text-text-secondary border border-border/30"
          >
            {item}
          </span>
        ))}
      </div>
    );
  }
  if (type === 'bool') {
    const truthy = parseBool(value);
    return (
      <div
        className={cn(
          'text-sm font-mono font-semibold',
          truthy ? 'text-status-running' : 'text-text-muted',
        )}
      >
        {truthy ? 'true' : 'false'}
      </div>
    );
  }
  if (type === 'number') {
    return (
      <div className="text-sm font-mono font-semibold text-status-running">
        {value}
      </div>
    );
  }
  return (
    <div className="text-xs font-mono text-text-secondary bg-background/60 px-2 py-1.5 rounded break-all">
      {value}
    </div>
  );
}

// Overview shown when nothing is selected: a left-aligned block (not a
// centered hero) with at-a-glance stats and teaching tips, so the rail earns
// its space even before the first click.
function InspectorOverview({
  variables,
  usage,
  usageLoaded,
  locked,
  compact,
}: {
  variables: Variable[] | null;
  usage: Record<string, Consumer[]>;
  usageLoaded: boolean;
  locked: boolean;
  compact?: boolean;
}) {
  const list = variables ?? [];
  const secretCount = list.filter((v) => v.is_secret).length;
  const unreferencedCount = list.filter(
    (v) => (usage[v.key] ?? []).length === 0,
  ).length;
  const typeCounts = new Map<VariableType, number>();
  for (const v of list) {
    typeCounts.set(v.type, (typeCounts.get(v.type) ?? 0) + 1);
  }

  return (
    <div
      className={cn(
        'flex-1 min-h-0 overflow-y-auto scrollbar-dark',
        compact ? 'px-3 py-4 space-y-5' : 'px-4 py-5 space-y-6',
      )}
    >
      <div className="space-y-1">
        <h2 className="text-sm font-semibold text-text-primary">
          Variables overview
        </h2>
        <p className="text-2xs text-text-muted leading-relaxed">
          Select a variable to inspect its value, properties, and stack usage.
        </p>
      </div>

      {locked ? (
        <p className="text-2xs text-text-muted leading-relaxed">
          The variable store is locked. Unlock it to browse variables and values.
        </p>
      ) : (
        variables !== null && (
          <Section title="At a glance">
            <dl className="space-y-1.5">
              <MetaRow label="Variables" value={String(list.length)} mono />
              <MetaRow label="Secrets" value={String(secretCount)} mono />
              <MetaRow
                label="Plaintext"
                value={String(list.length - secretCount)}
                mono
              />
              {/* An unloaded usage index would count everything as
                  unreferenced — show "unknown" instead of a wrong number. */}
              <MetaRow
                label="Unreferenced"
                value={usageLoaded ? String(unreferencedCount) : '—'}
                mono
              />
              {[...typeCounts.entries()].map(([type, count]) => (
                <MetaRow
                  key={type}
                  label={`Type: ${type}`}
                  value={String(count)}
                  mono
                />
              ))}
            </dl>
          </Section>
        )
      )}

      <Section title="Tips">
        <ul className="space-y-2">
          <Tip>
            Secrets auto-hide 10 seconds after reveal; plaintext values stay
            visible.
          </Tip>
          <Tip>
            Group variables into sets and inject them in bulk with{' '}
            <code className="font-mono text-text-secondary">secrets.sets</code>{' '}
            in stack.yaml.
          </Tip>
          <Tip>Drop a .env or .json file anywhere on this page to import.</Tip>
        </ul>
      </Section>
    </div>
  );
}

function Tip({ children }: { children: ReactNode }) {
  return (
    <li className="text-2xs text-text-muted leading-relaxed pl-3 relative before:content-['·'] before:absolute before:left-0">
      {children}
    </li>
  );
}

function MetaRow({
  label,
  value,
  mono,
}: {
  label: string;
  value: string;
  mono?: boolean;
}) {
  return (
    <div className="flex items-start justify-between gap-3">
      <dt className="text-2xs text-text-muted flex-shrink-0">{label}</dt>
      <dd
        className={cn(
          'text-2xs text-text-secondary text-right break-words',
          mono && 'font-mono',
        )}
      >
        {value}
      </dd>
    </div>
  );
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-2">
      <h3 className="text-3xs uppercase tracking-[0.18em] text-text-muted">
        {title}
      </h3>
      {children}
    </section>
  );
}
