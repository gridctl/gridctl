import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useNavigate, useSearchParams } from 'react-router';
import {
  AlertCircle,
  FileUp,
  Filter,
  KeyRound,
  Lock,
  LockOpen,
  Plus,
  RefreshCw,
  Search,
  ShieldAlert,
  Trash2,
  Upload,
  X,
} from 'lucide-react';
import { cn } from '../../lib/cn';
import { IconButton } from '../ui/IconButton';
import { WorkspaceHeader } from '../ui/WorkspaceHeader';
import { ConfirmDialog } from '../ui/ConfirmDialog';
import { showToast } from '../ui/Toast';
import { WorkspaceShell } from '../layout/WorkspaceShell';
import { EmptyState, FailedState, FailureBanner } from '../ui/EmptyState';
import { NewSetForm } from '../vault/NewSetForm';
import { VariableInspector } from '../vault/VariableInspector';
import { VariableQuickAddForm, type QuickAddInput } from '../vault/VariableQuickAddForm';
import { SECRET_PREVIEW, VariableRow, VARIABLE_ROW_GRID } from '../vault/VariableRow';
import { ProviderReferences } from '../vault/ProviderReferences';
import { VaultEncryptForm } from '../vault/VaultEncryptForm';
import { VaultLockPrompt } from '../vault/VaultLockPrompt';
import { EnvImportModal } from '../vault/EnvImportModal';
import { WORKSPACE_LABELS } from '../../types/workspace';
import { useUIStore } from '../../stores/useUIStore';
import { useStackStore } from '../../stores/useStackStore';
import { useNavigationGuardStore } from '../../stores/useNavigationGuardStore';
import { useVaultManager } from '../../hooks/useVaultManager';
import { listNavProps, useListNav } from '../../hooks/useListNav';
import { useRevealedValues } from '../../hooks/useRevealedValues';
import { usePageFileDrop } from '../../hooks/usePageFileDrop';
import { isImportableFile } from '../../lib/parseFile';
import {
  consumerCount,
  consumerReachesWorkload,
  consumerSearchText,
  describeSetInjection,
  navigationTarget,
} from '../vault/consumerHelpers';
import {
  countByRefFilter,
  filterVariablesByRef,
  isRefFilter,
  REF_FILTERS,
  type RefFilter,
} from '../../lib/varFilter';
import { HTTPError, type Consumer, type Variable } from '../../lib/api';
import { describeError, isCancellation } from '../../lib/describeError';

const ALL_SETS_KEY = '__all__';
// URL sentinel for the "Unassigned" rail filter (?set=__none__). Like
// __all__, it is reserved: a real set with this name would shadow the filter.
const UNASSIGNED_SET_KEY = '__none__';

// Dismissal of the unencrypted-secrets banner is session-scoped
// (sessionStorage survives route changes and reloads within the tab, but not
// a new session) — deliberately not persisted, so the nudge returns.
const UNENCRYPTED_BANNER_DISMISSED_KEY = 'gridctl-vault-unencrypted-dismissed';
// The drift banner's dismissal is keyed to the exact set of missing keys, not
// to the banner itself: a later, different missing key is new information and
// has to surface again. The unencrypted banner it borrows from is a binary
// condition, so one flag is enough there.
const DRIFT_BANNER_DISMISSED_KEY = 'gridctl-vault-drift-dismissed';

function toastFailure(err: unknown, context: string) {
  if (isCancellation(err)) return;
  const described = describeError(err, context);
  showToast(
    'error',
    described.text,
    described.fullDetail ? { detail: described.fullDetail } : undefined,
  );
}

function isBannerDismissed(storageKey: string): boolean {
  try {
    return sessionStorage.getItem(storageKey) === '1';
  } catch {
    return false;
  }
}

function markBannerDismissed(storageKey: string): void {
  try {
    sessionStorage.setItem(storageKey, '1');
  } catch {
    // sessionStorage may be unavailable; the banner just returns next mount.
  }
}

// VaultWorkspace is the top-level Variables surface, sibling to Stack
// and Library. It owns the set-navigator, the variable table, the
// lock/encrypt controls, and the bulk `.env` import flow that the sidebar
// deliberately doesn't host.
export function VaultWorkspace() {
  const headingId = useId();
  const [searchParams, setSearchParams] = useSearchParams();
  const navigate = useNavigate();
  const compact = useUIStore((s) => s.compactMode.vault);
  const setSidebarOpen = useUIStore((s) => s.setSidebarOpen);

  const selectNode = useStackStore((s) => s.selectNode);
  const revealedState = useRevealedValues();
  const vault = useVaultManager({ onPlaintextLoaded: revealedState.bulkSet });
  const {
    variables: vaultVariables,
    sets: vaultSets,
    usage,
    usageLoaded,
    drift,
    recentlyEdited,
    loading,
    error,
    locked,
    encrypted,
    unlockSource,
    refresh,
    unlock,
    lock,
    relock,
    createVar,
    updateVar,
    deleteVar,
    getVar,
    createSet,
    deleteSet,
    assignToSet,
    importVars,
  } = vault;

  useEffect(() => {
    refresh();
  }, [refresh]);

  // ---- URL state ----------------------------------------------------------
  const activeSet = searchParams.get('set') ?? ALL_SETS_KEY;
  const searchQuery = searchParams.get('q') ?? '';
  // ?filter=server:<name> deep-links from Stack's server inspector. The
  // server name is matched against variable keys as a substring — see
  // filteredByServer below for the documented limitation.
  const filterParam = searchParams.get('filter') ?? '';
  const serverFilter = filterParam.startsWith('server:')
    ? filterParam.slice('server:'.length)
    : '';

  const setActiveSet = useCallback(
    (name: string) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          if (name === ALL_SETS_KEY) next.delete('set');
          else next.set('set', name);
          return next;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const setSearchQuery = useCallback(
    (q: string) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          if (q.trim()) next.set('q', q);
          else next.delete('q');
          return next;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  // Consumption filter chips (?ref=). Validated through a type guard so a
  // hand-edited URL falls back to "all" rather than filtering everything out.
  const refParam = searchParams.get('ref');
  const refFilter: RefFilter = isRefFilter(refParam) ? refParam : 'all';
  const setRefFilter = useCallback(
    (next: RefFilter) => {
      setSearchParams(
        (prev) => {
          const params = new URLSearchParams(prev);
          if (next === 'all') params.delete('ref');
          else params.set('ref', next);
          return params;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const clearServerFilter = useCallback(() => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.delete('filter');
        return next;
      },
      { replace: true },
    );
  }, [setSearchParams]);

  // Inspector selection — the variable shown in the right-rail inspector.
  // URL-synced as ?selected=<key> (replace history) so reload and deep-links
  // restore it, mirroring the Library workspace.
  const selectedKey = searchParams.get('selected');
  // setSearchParams is recreated whenever the query string changes. Selecting
  // a row writes ?selected=, so a dependency here would redraw every row.
  // The ref is updated in an effect, not during render.
  const setSearchParamsRef = useRef(setSearchParams);
  useEffect(() => {
    setSearchParamsRef.current = setSearchParams;
  }, [setSearchParams]);
  const setSelectedKey = useCallback((key: string | null) => {
    setSearchParamsRef.current(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (key) next.set('selected', key);
        else next.delete('selected');
        return next;
      },
      { replace: true },
    );
  }, []);

  // ---- Local UI state -----------------------------------------------------
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null);
  const [confirmDeleteSet, setConfirmDeleteSet] = useState<string | null>(null);
  const [confirmLock, setConfirmLock] = useState(false);

  const [encryptOpen, setEncryptOpen] = useState(false);
  const [showUnencryptedBanner, setShowUnencryptedBanner] = useState(
    () => !isBannerDismissed(UNENCRYPTED_BANNER_DISMISSED_KEY),
  );
  const [dismissedDriftKeys, setDismissedDriftKeys] = useState(() => {
    try {
      return sessionStorage.getItem(DRIFT_BANNER_DISMISSED_KEY) ?? '';
    } catch {
      return '';
    }
  });
  const [importOpen, setImportOpen] = useState(false);
  // Set only for the drift "Create" path, which must not accept blank values.
  const [requireImportValues, setRequireImportValues] = useState(false);
  // Content seeded into the import modal when it's opened by a file drop.
  const [droppedText, setDroppedText] = useState('');
  const [addOneOpen, setAddOneOpen] = useState(false);
  const [newSetOpen, setNewSetOpen] = useState(false);
  const [newSetName, setNewSetName] = useState('');

  // ---- Derived state ------------------------------------------------------
  const allVariables = useMemo(
    () => vaultVariables ?? [],
    [vaultVariables],
  );
  const allSets = useMemo(() => vaultSets ?? [], [vaultSets]);
  const setNames = useMemo(() => allSets.map((s) => s.name), [allSets]);
  // Set names whose members include a variable edited this session — drives the
  // left-rail "recently edited" dot.
  const recentlyEditedSets = useMemo(() => {
    const names = new Set<string>();
    for (const v of allVariables) {
      if (v.set && v.key in recentlyEdited) names.add(v.set);
    }
    return names;
  }, [allVariables, recentlyEdited]);
  const isEmpty = allVariables.length === 0 && allSets.length === 0;

  // Exact consumption filter: keep variables the named workload actually
  // receives, using the backend usage index (GET /api/var/usage). Set
  // injection counts, whether scoped to this workload or fanned out to every
  // one, so the answer to "what does this server use" is not silently
  // restricted to explicitly written references.
  const filteredByServer = useMemo(() => {
    if (!serverFilter) return allVariables;
    return allVariables.filter((v) =>
      (usage[v.key] ?? []).some((c) =>
        consumerReachesWorkload(c, serverFilter),
      ),
    );
  }, [allVariables, serverFilter, usage]);

  const filteredBySet = useMemo(() => {
    if (activeSet === ALL_SETS_KEY) return filteredByServer;
    if (activeSet === UNASSIGNED_SET_KEY) {
      return filteredByServer.filter((v) => !v.set);
    }
    return filteredByServer.filter((v) => v.set === activeSet);
  }, [filteredByServer, activeSet]);

  // Stable signature of the current missing-key set, compared against what the
  // operator already dismissed this session.
  const driftSignature = useMemo(
    () => drift.map((d) => d.key).sort().join(','),
    [drift],
  );

  // Consumption class (explicit / set-injected / unreferenced). Inert while
  // the usage index is unknown, so a failed fetch never reads as "nothing is
  // referenced". The chips disable in the same condition.
  const filteredByRef = useMemo(
    () => filterVariablesByRef(filteredBySet, refFilter, usage, usageLoaded),
    [filteredBySet, refFilter, usage, usageLoaded],
  );

  // Counts span every variable, not the narrowed list, so the chips summarize
  // the vault rather than the current query.
  const refCounts = useMemo(
    () => countByRefFilter(allVariables, usage, usageLoaded),
    [allVariables, usage, usageLoaded],
  );

  // Search matches keys and set names, plus consumer server names and field
  // paths from the usage index — so "zapier" finds ZAPIER_MCP_TOKEN even when
  // the key alone wouldn't match.
  const filteredBySearch = useMemo(() => {
    if (!searchQuery) return filteredByRef;
    const lower = searchQuery.toLowerCase();
    return filteredByRef.filter(
      (v) =>
        v.key.toLowerCase().includes(lower) ||
        (v.set ?? '').toLowerCase().includes(lower) ||
        (usage[v.key] ?? []).some((c) =>
          consumerSearchText(c).includes(lower),
        ),
    );
  }, [filteredByRef, searchQuery, usage]);

  // The inspector shows the selection only while it survives the active
  // filters; a filtered-out key keeps its URL param (the pane falls back to
  // the overview) so clearing the filter restores the selection.
  const selectedVariable = useMemo(
    () => filteredBySearch.find((v) => v.key === selectedKey) ?? null,
    [filteredBySearch, selectedKey],
  );

  // A key that no longer exists at all (deleted, vault locked) clears the
  // param. Guarded on a loaded list so initial load never wipes a deep link.
  useEffect(() => {
    if (!selectedKey) return;
    if (locked) {
      setSelectedKey(null);
      return;
    }
    if (vaultVariables && !vaultVariables.some((v) => v.key === selectedKey)) {
      setSelectedKey(null);
    }
  }, [selectedKey, locked, vaultVariables, setSelectedKey]);

  // ---- Handlers -----------------------------------------------------------
  const handleUnlock = useCallback(
    async (passphrase: string) => {
      const result = await unlock(passphrase);
      if (result.ok) showToast('success', 'Variables unlocked');
      return result;
    },
    [unlock],
  );

  // Encrypts a plaintext store with a new passphrase. An encrypted store
  // never goes through here: re-encrypting it with an unchecked passphrase
  // would silently rotate it.
  const handleEncrypt = useCallback(
    async (passphrase: string) => {
      await lock(passphrase);
      setEncryptOpen(false);
      showToast('success', 'Variable store encrypted');
    },
    [lock],
  );

  // Ends the gateway's unlocked session on an encrypted store. Body-less;
  // no passphrase form.
  const handleRelock = useCallback(async () => {
    try {
      const status = await relock();
      if (status === 'locked') showToast('success', 'Variables locked');
    } catch (err) {
      toastFailure(err, 'Lock');
    }
  }, [relock]);

  // An API unlock can be repeated from this page. Every other source, including
  // an unrecorded one, confirms first because the daemon will not unlock itself.
  const requestRelock = useCallback(() => {
    if (unlockSource === 'api') {
      void handleRelock();
      return;
    }
    setConfirmLock(true);
  }, [unlockSource, handleRelock]);

  const handleCreate = useCallback(
    async ({ replace, ...input }: QuickAddInput) => {
      if (replace) {
        // PUT, not the POST upsert: a partial update keeps the description,
        // docs, example, deprecation note, and (when no set is chosen) the set.
        await updateVar(input.key, {
          value: input.value,
          type: input.type,
          isSecret: input.isSecret,
          ...(input.set ? { set: input.set } : {}),
        });
        showToast('success', `Variable "${input.key}" replaced`);
        setAddOneOpen(false);
        return;
      }
      try {
        await createVar({ ...input, createOnly: true });
      } catch (err) {
        // createVar throws before its own refresh. Reload so the form finds
        // the entry it collided with and can offer Replace from it.
        if (err instanceof HTTPError && err.status === 409) await refresh();
        throw err;
      }
      showToast('success', `Variable "${input.key}" created`);
      setAddOneOpen(false);
    },
    [createVar, updateVar, refresh],
  );

  const handleDeleteConfirm = useCallback(async () => {
    if (!confirmDelete) return;
    try {
      await deleteVar(confirmDelete);
      setConfirmDelete(null);
      // The inspector falls back to its overview once its subject is gone.
      if (confirmDelete === selectedKey) setSelectedKey(null);
      showToast('success', `Variable "${confirmDelete}" deleted`);
    } catch (err) {
      toastFailure(err, 'Delete variable');
    }
  }, [confirmDelete, deleteVar, selectedKey, setSelectedKey]);

  const handleCreateSet = useCallback(async () => {
    const name = newSetName.trim();
    if (!name) return;
    try {
      await createSet(name);
      setNewSetName('');
      setNewSetOpen(false);
      setActiveSet(name);
      showToast('success', `Set "${name}" created`);
    } catch (err) {
      toastFailure(err, 'Create set');
    }
  }, [newSetName, createSet, setActiveSet]);

  const handleDeleteSet = useCallback(async () => {
    if (!confirmDeleteSet) return;
    try {
      await deleteSet(confirmDeleteSet);
      if (activeSet === confirmDeleteSet) setActiveSet(ALL_SETS_KEY);
      showToast('success', `Set "${confirmDeleteSet}" deleted`);
    } catch (err) {
      toastFailure(err, 'Delete set');
    } finally {
      setConfirmDeleteSet(null);
    }
  }, [confirmDeleteSet, deleteSet, activeSet, setActiveSet]);

  const handleAssignSet = useCallback(
    async (key: string, name: string) => {
      try {
        await assignToSet(key, name);
      } catch (err) {
        toastFailure(err, 'Move to set');
      }
    },
    [assignToSet],
  );

  const handleImport = useCallback(
    async (vars: Parameters<typeof importVars>[0]) => {
      const result = await importVars(vars);
      showToast(
        'success',
        `Imported ${result.imported} variable${result.imported === 1 ? '' : 's'}`,
      );
      return result;
    },
    [importVars],
  );

  // Page-level file drop: dragging a .env/.json file anywhere over the
  // workspace opens the import modal pre-seeded with the file's contents.
  // Validation happens here, before the modal opens, so failures surface as a
  // toast rather than an empty modal.
  const handleDroppedFiles = useCallback(async (files: FileList) => {
    if (files.length > 1) {
      showToast('warning', 'Dropped multiple files — importing the first only');
    }
    const file = files[0];
    if (!isImportableFile(file)) {
      showToast('error', 'Only .env and .json files can be imported');
      return;
    }
    let content: string;
    try {
      content = await file.text();
    } catch {
      showToast('error', 'Could not read that file');
      return;
    }
    if (!content.trim()) {
      showToast('warning', 'That file looks empty');
      return;
    }
    setDroppedText(content);
    setImportOpen(true);
  }, []);

  // Overlay is suppressed while the modal is open (its textarea has its own
  // dropzone for mid-edit drops) and while the vault is locked.
  const { isDragging } = usePageFileDrop({
    enabled: !importOpen && !locked,
    onFiles: handleDroppedFiles,
  });

  // ---- Keyboard navigation ------------------------------------------------
  // Bumping the counter asks the inspector to enter edit mode for the current
  // selection ('e' / Enter from the list). The inspector ignores it when
  // nothing is selected.
  const [editSignal, setEditSignal] = useState(0);
  const requestInspectorEdit = useCallback(() => {
    setEditSignal((s) => s + 1);
  }, []);

  // Enter on a focused row selects it and opens it for editing. The selection
  // lives in the URL, and router navigations commit in a transition, so the
  // edit request waits for that row to become the selection; requesting it
  // in the same handler would edit the previously selected variable. A
  // selection that moves elsewhere first drops the request.
  const selectedKeyRef = useRef(selectedKey);
  useLayoutEffect(() => {
    selectedKeyRef.current = selectedKey;
  }, [selectedKey]);
  const [pendingEdit, setPendingEdit] = useState<{ key: string; from: string | null } | null>(null);
  if (pendingEdit !== null) {
    if (pendingEdit.key === selectedKey) {
      setPendingEdit(null);
      setEditSignal((s) => s + 1);
    } else if (pendingEdit.from !== selectedKey) {
      setPendingEdit(null);
    }
  }
  // User-driven selection changes confirm first while the inspector holds a
  // changed inline edit. The dirty flag and the current key are read through
  // refs so the wrapper keeps one identity and VariableList rows stay memoized.
  // Programmatic clears (deleted or locked key) call setSelectedKey directly.
  const editDirtyRef = useRef(false);
  const handleEditDirtyChange = useCallback((dirty: boolean) => {
    editDirtyRef.current = dirty;
  }, []);
  const [pendingSelect, setPendingSelect] = useState<{
    key: string | null;
    from: string | null;
    activate: boolean;
  } | null>(null);
  // A selection cleared underneath the confirm (deleted key, locked store)
  // already took the edit with it, so the prompt no longer describes anything.
  if (pendingSelect !== null && pendingSelect.from !== selectedKey) {
    setPendingSelect(null);
  }
  const requestSelect = useCallback((key: string | null) => {
    if (editDirtyRef.current && key !== selectedKeyRef.current) {
      setPendingSelect({ key, from: selectedKeyRef.current, activate: false });
      return;
    }
    setSelectedKey(key);
  }, [setSelectedKey]);

  const activateVariable = useCallback((key: string) => {
    if (editDirtyRef.current && key !== selectedKeyRef.current) {
      setPendingSelect({ key, from: selectedKeyRef.current, activate: true });
      return;
    }
    setPendingEdit({ key, from: selectedKeyRef.current });
    setSelectedKey(key);
  }, [setSelectedKey]);

  const confirmPendingSelect = useCallback(() => {
    if (!pendingSelect) return;
    setPendingSelect(null);
    if (pendingSelect.activate && pendingSelect.key !== null) {
      setPendingEdit({ key: pendingSelect.key, from: selectedKeyRef.current });
    }
    setSelectedKey(pendingSelect.key);
  }, [pendingSelect, setSelectedKey]);

  const selectedIndex = useMemo(
    () => filteredBySearch.findIndex((v) => v.key === selectedKey),
    [filteredBySearch, selectedKey],
  );

  useListNav({
    itemCount: filteredBySearch.length,
    selectedIndex,
    setSelectedIndex: (i) => {
      const next = filteredBySearch[i];
      if (next) requestSelect(next.key);
    },
    onEnter: requestInspectorEdit,
    onEdit: requestInspectorEdit,
    enabled: !locked && !importOpen,
  });

  const closeImport = useCallback(() => {
    setImportOpen(false);
    setDroppedText('');
    setRequireImportValues(false);
  }, []);

  // Selecting a consumer jumps to Stack with its canvas node selected and the
  // sidebar open (ids are mcp-<name> / resource-<name>) — same idiom as the
  // global command palette's navigate-then-set-store actions.
  const handleConsumerClick = useCallback(
    (consumer: Consumer) => {
      // navigationTarget resolves both explicit sites and the per-workload
      // targets of a scoped secrets.sets entry.
      const target = navigationTarget(consumer);
      if (!target) return;
      const nodeId =
        target.kind === 'mcp-server'
          ? `mcp-${target.name}`
          : `resource-${target.name}`;
      // A dirty inline edit blocks the jump; the Stack selection is written
      // only once the navigation proceeds.
      useNavigationGuardStore.getState().guard('/stack', () => {
        selectNode(nodeId);
        setSidebarOpen(true);
        void navigate('/stack');
      });
    },
    [selectNode, setSidebarOpen, navigate],
  );

  // Opening the import modal seeded with the drift keys reuses the bulk path
  // (preview, per-row type/set/secret, per-row skip) instead of adding a
  // second create-many flow. Values are left blank for the operator to fill.
  const handleCreateMissing = useCallback(() => {
    setDroppedText(drift.map((d) => `${d.key}=`).join('\n'));
    setRequireImportValues(true);
    setImportOpen(true);
  }, [drift]);

  // ---- Rendering ----------------------------------------------------------
  const leftRail = (
    <VaultLeftRail
      compact={compact}
      sets={allSets}
      activeSet={activeSet}
      onSelectSet={setActiveSet}
      totalCount={allVariables.length}
      unassignedCount={allVariables.filter((v) => !v.set).length}
      recentlyEditedSets={recentlyEditedSets}
      newSetOpen={newSetOpen}
      onNewSetOpen={setNewSetOpen}
      newSetName={newSetName}
      onNewSetNameChange={setNewSetName}
      onNewSetSave={handleCreateSet}
      onDeleteSet={(name) => setConfirmDeleteSet(name)}
      locked={locked}
    />
  );

  const inspector = (
    <VariableInspector
      variable={selectedVariable}
      consumers={selectedVariable ? (usage[selectedVariable.key] ?? []) : []}
      allVariables={vaultVariables}
      usage={usage}
      usageLoaded={usageLoaded}
      setNames={setNames}
      locked={locked}
      compact={compact}
      editSignal={editSignal}
      getValue={getVar}
      onUpdate={updateVar}
      onAssignSet={handleAssignSet}
      onDelete={(key) => setConfirmDelete(key)}
      onConsumerClick={handleConsumerClick}
      onClose={() => requestSelect(null)}
      onEditDirtyChange={handleEditDirtyChange}
    />
  );

  return (
    <div className="absolute inset-0 flex flex-col bg-background text-text-primary overflow-hidden">
      <WorkspaceShell
        workspace="vault"
        defaultLeftPct={20}
        defaultRightPct={30}
        left={leftRail}
        right={inspector}
        leftKey={activeSet}
        rightKey={selectedVariable?.key ?? null}
        minLeftPx={200}
        minRightPx={300}
      >
        <section aria-labelledby={headingId} className="flex flex-col h-full overflow-hidden">
          <VaultHeader
            headingId={headingId}
            compact={compact}
            totalVariables={allVariables.length}
            totalSets={allSets.length}
            locked={locked}
            encrypted={encrypted}
            unlockSource={unlockSource}
            onRefresh={refresh}
            onOpenEncrypt={() => setEncryptOpen(true)}
            onRelock={requestRelock}
            onOpenImport={() => setImportOpen(true)}
          />

          {/* Inline encrypt drawer slides in below the header when invoked. */}
          {encryptOpen && !locked && !encrypted && (
            <div className="flex-shrink-0 px-6 py-3 border-b border-border-subtle bg-surface-elevated/40">
              <div className="max-w-md">
                <p className="text-3xs uppercase tracking-[0.18em] text-text-muted mb-2">
                  set a passphrase to encrypt
                </p>
                <VaultEncryptForm
                  onLock={handleEncrypt}
                  onCancel={() => setEncryptOpen(false)}
                />
              </div>
            </div>
          )}

          {locked ? (
            <div className="flex-1 min-h-0 flex items-center justify-center">
              <VaultLockPrompt onUnlock={handleUnlock} />
            </div>
          ) : (
            <>
              {!encrypted &&
                showUnencryptedBanner &&
                allVariables.some((v) => v.is_secret) && (
                  <UnencryptedSecretsBanner
                    onEncrypt={() => setEncryptOpen(true)}
                    onDismiss={() => {
                      markBannerDismissed(UNENCRYPTED_BANNER_DISMISSED_KEY);
                      setShowUnencryptedBanner(false);
                    }}
                  />
                )}
              {/* Drift: the stack references keys the store has no entry for.
                  Gated on a loaded usage index because a locked or unknown
                  vault cannot answer membership. */}
              {usageLoaded &&
                drift.length > 0 &&
                dismissedDriftKeys !== driftSignature && (
                <MissingVariablesBanner
                  keys={drift.map((d) => d.key)}
                  onCreate={handleCreateMissing}
                  onDismiss={() => {
                    try {
                      sessionStorage.setItem(
                        DRIFT_BANNER_DISMISSED_KEY,
                        driftSignature,
                      );
                    } catch {
                      // sessionStorage may be unavailable; the banner returns.
                    }
                    setDismissedDriftKeys(driftSignature);
                  }}
                />
                )}
              {serverFilter && (
                <ServerFilterBanner
                  serverName={serverFilter}
                  matchCount={filteredByServer.length}
                  onClear={clearServerFilter}
                />
              )}

              {/* Search + add-one strip */}
              <div className="flex-shrink-0 px-6 py-3 border-b border-border-subtle bg-surface/30 flex flex-col gap-2">
                <div className="flex items-center gap-2">
                  <div className="relative flex-1">
                    <Search
                      size={13}
                      className="absolute left-3 top-1/2 -translate-y-1/2 text-text-muted pointer-events-none"
                    />
                    <input
                      value={searchQuery}
                      onChange={(e) => setSearchQuery(e.target.value)}
                      placeholder={
                        activeSet === ALL_SETS_KEY
                          ? 'Search all variables…'
                          : activeSet === UNASSIGNED_SET_KEY
                            ? 'Search unassigned…'
                            : `Search ${activeSet}…`
                      }
                      aria-label="Filter variables"
                      className="w-full bg-background/60 border border-border/40 rounded-lg pl-9 pr-8 py-2 text-sm text-text-primary placeholder:text-text-muted transition-colors"
                    />
                    {searchQuery && (
                      <button
                        onClick={() => setSearchQuery('')}
                        aria-label="Clear search"
                        className="absolute right-2.5 top-1/2 -translate-y-1/2 p-0.5 rounded hover:bg-surface-highlight transition-colors"
                      >
                        <X size={13} className="text-text-muted" />
                      </button>
                    )}
                  </div>
                  <button
                    onClick={() => setAddOneOpen((v) => !v)}
                    className={cn(
                      'flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium rounded-lg border transition-colors',
                      addOneOpen
                        ? 'text-primary bg-primary/15 border-primary/30'
                        : 'text-text-secondary hover:text-text-primary bg-surface-elevated border-border/40 hover:border-border',
                    )}
                  >
                    <Plus size={12} /> Add one
                  </button>
                </div>
                {/* Consumption chips live inside this strip rather than as
                    their own band (the header already carries up to five). */}
                <RefFilterChips
                  active={refFilter}
                  counts={refCounts}
                  onSelect={setRefFilter}
                />
                {addOneOpen && (
                  <div className="pt-2 border-t border-border-subtle/40">
                    <VariableQuickAddForm
                      setNames={setNames}
                      existingVariables={allVariables}
                      onSubmit={handleCreate}
                      onCancel={() => setAddOneOpen(false)}
                      className="max-w-2xl"
                    />
                  </div>
                )}
              </div>

              {/* Body */}
              <div className="flex-1 min-h-0 overflow-y-auto scrollbar-dark flex flex-col">
                {error && !loading && vaultVariables === null && (
                  <FailedState
                    feature="Variables"
                    message={error}
                    onRetry={() => void refresh()}
                    className="flex-1"
                  />
                )}

                {error && vaultVariables !== null && (
                  <FailureBanner message={error} onRetry={() => void refresh()} />
                )}

                {loading && !vaultVariables && !error && (
                  <div className="p-6 space-y-3">
                    {[1, 2, 3, 4].map((i) => (
                      <div
                        key={i}
                        className="h-12 rounded-lg bg-surface-elevated animate-pulse"
                      />
                    ))}
                  </div>
                )}

                {!loading && isEmpty && !error && (
                  <VaultEmptyState
                    onImport={() => setImportOpen(true)}
                    onAddOne={() => setAddOneOpen(true)}
                  />
                )}

                {!loading && !isEmpty && filteredBySearch.length === 0 && (
                  <NoMatchesState
                    activeSet={activeSet}
                    searchQuery={searchQuery}
                    refFilter={refFilter}
                    onClear={() => setSearchQuery('')}
                    onClearRefFilter={() => setRefFilter('all')}
                    onImport={() => setImportOpen(true)}
                  />
                )}

                {!loading && filteredBySearch.length > 0 && (
                  <VariableList
                    variables={filteredBySearch}
                    revealed={revealedState.revealed}
                    usage={usage}
                    selectedKey={selectedKey}
                    onSelect={requestSelect}
                    onActivate={activateVariable}
                    compact={compact}
                  />
                )}
                <ProviderReferences />
              </div>
              {/* Keyboard hint strip. Nowrap so the wider 10 px labels scroll
                  sideways instead of wrapping inside h-5. A visible scrollbar
                  would cover that line, so the bar is hidden. */}
              <div className="flex items-center gap-2 px-3 h-5 min-w-0 flex-shrink-0 border-t border-border/20 text-3xs text-text-muted select-none overflow-x-auto whitespace-nowrap [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
                <span><kbd className="font-mono">j</kbd>/<kbd className="font-mono">k</kbd> navigate</span>
                <span><kbd className="font-mono">Home</kbd>/<kbd className="font-mono">End</kbd> first and last</span>
                <span><kbd className="font-mono">↵</kbd> open</span>
                <span><kbd className="font-mono">e</kbd> edit</span>
              </div>
            </>
          )}
        </section>
      </WorkspaceShell>

      <ConfirmDialog
        isOpen={confirmLock}
        onClose={() => setConfirmLock(false)}
        onConfirm={() => {
          setConfirmLock(false);
          void handleRelock();
        }}
        title="Lock variables"
        message={<LockConfirmMessage source={unlockSource} />}
        confirmLabel="Lock variables"
      />

      <ConfirmDialog
        isOpen={confirmDelete !== null}
        onClose={() => setConfirmDelete(null)}
        onConfirm={handleDeleteConfirm}
        title="Delete variable"
        message={
          <>
            <p>
              Delete <span className="font-mono text-primary">{confirmDelete}</span>?
            </p>
            {confirmDelete && consumerCount(usage[confirmDelete]) > 0 && (
              <p className="mt-2 px-2.5 py-2 rounded-md bg-status-error/10 border border-status-error/20 text-2xs text-status-error">
                Used by {consumerCount(usage[confirmDelete])}{' '}
                {consumerCount(usage[confirmDelete]) === 1
                  ? 'consumer'
                  : 'consumers'}{' '}
                in the active stack. Deleting it may break{' '}
                {consumerCount(usage[confirmDelete]) === 1 ? 'it' : 'them'}.
                {describeSetInjection(usage[confirmDelete]) && (
                  <>
                    {' '}
                    {describeSetInjection(usage[confirmDelete])} via{' '}
                    <code className="font-mono">secrets.sets</code>.
                  </>
                )}
              </p>
            )}
            <p>This action cannot be undone.</p>
          </>
        }
        confirmLabel={
          <span>
            Delete <span className="font-mono">"{confirmDelete}"</span>
          </span>
        }
        variant="danger"
      />

      <ConfirmDialog
        isOpen={confirmDeleteSet !== null}
        onClose={() => setConfirmDeleteSet(null)}
        onConfirm={handleDeleteSet}
        title="Delete variable set"
        message={
          <>
            <p>
              Delete the set{' '}
              <span className="font-mono text-primary">{confirmDeleteSet}</span>?
            </p>
            <p>
              Variables in this set keep their values but become unassigned.
            </p>
          </>
        }
        confirmLabel={
          <span>
            Delete <span className="font-mono">"{confirmDeleteSet}"</span>
          </span>
        }
        variant="danger"
      />

      <ConfirmDialog
        isOpen={pendingSelect !== null}
        onClose={() => setPendingSelect(null)}
        onConfirm={confirmPendingSelect}
        title="Discard changes"
        message={
          <p>
            <span className="font-mono text-primary">{pendingSelect?.from}</span> has unsaved
            edits. Discard them?
          </p>
        }
        confirmLabel="Discard"
        variant="danger"
      />

      {importOpen && (
        <EnvImportModal
          onClose={closeImport}
          onImport={handleImport}
          existingVariables={allVariables}
          sets={allSets}
          defaultSet={
            activeSet === ALL_SETS_KEY || activeSet === UNASSIGNED_SET_KEY
              ? ''
              : activeSet
          }
          initialText={droppedText}
          requireValues={requireImportValues}
        />
      )}

      {/* Drag-activated dropzone overlay. Decorative — the window-level
          listeners (usePageFileDrop) own the drop; the existing modal file
          picker remains the keyboard/screen-reader path. */}
      {isDragging && (
        <div
          aria-hidden="true"
          className={cn(
            'absolute inset-0 z-overlay pointer-events-none p-6',
            'flex items-center justify-center',
            'bg-background/80 backdrop-blur-sm animate-fade-in-scale',
          )}
        >
          <div className="flex flex-col items-center justify-center gap-3 w-full max-w-2xl px-10 py-16 rounded-2xl border-2 border-dashed border-primary/50 bg-primary/5 text-primary">
            <Upload size={28} />
            <p className="text-sm font-medium">
              Drop a .env or .json file to import
            </p>
            <p className="text-2xs text-text-muted">
              You'll review the parsed variables before anything is saved
            </p>
          </div>
        </div>
      )}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Header
// ---------------------------------------------------------------------------

interface VaultHeaderProps {
  compact: boolean;
  totalVariables: number;
  totalSets: number;
  locked: boolean;
  encrypted: boolean;
  unlockSource: string | null;
  headingId: string;
  onRefresh: () => void;
  onOpenEncrypt: () => void;
  onRelock: () => void;
  onOpenImport: () => void;
}

// Header text for each recorded unlock source. An unknown or empty source
// shows nothing extra. Lock-confirm lines sit beside this map so the two stay
// in step. `api` has no confirm line: that source locks without a dialog.
// `stdin` is recorded for both the terminal prompt and the --passphrase-stdin
// handoff, so the line must not claim a prompt was shown.
const UNLOCK_SOURCE_LABELS: Record<string, string> = {
  stdin: 'Unlocked by prompt',
  environment: 'Unlocked by environment',
  passphrase_file: 'Unlocked by passphrase file',
  api: 'Unlocked through the API',
  cli: 'Unlocked by gridctl var unlock',
};

const LOCK_SOURCE_LINES: Record<string, string> = {
  stdin:
    'When the daemon started, the passphrase was entered at a terminal prompt or passed on standard input.',
  environment:
    'The store was unlocked from the daemon\'s environment. The daemon does not read it again until it restarts.',
  passphrase_file:
    'The store was unlocked from a passphrase file. The daemon does not read it again until it restarts.',
  cli: 'The store was unlocked by gridctl var unlock.',
};

const LOCK_SOURCE_UNKNOWN = 'How the store was unlocked is not recorded.';

function LockConfirmMessage({ source }: { source: string | null }) {
  const sourceLine = (source && LOCK_SOURCE_LINES[source]) || LOCK_SOURCE_UNKNOWN;
  return (
    <>
      <p>
        The gateway drops the passphrase and variable values from memory. The stored file is
        unchanged.
      </p>
      <p>
        While locked, apply and reload cannot resolve{' '}
        <code className="font-mono">{'${var:…}'}</code> references.
      </p>
      <p>{sourceLine}</p>
      <p>
        To unlock again, enter the passphrase here, or run{' '}
        <code className="font-mono">gridctl var unlock</code>. You need the passphrase.
      </p>
    </>
  );
}

function VaultHeader({
  headingId,
  compact,
  totalVariables,
  totalSets,
  locked,
  encrypted,
  unlockSource,
  onRefresh,
  onOpenEncrypt,
  onRelock,
  onOpenImport,
}: VaultHeaderProps) {
  const unlockLabel =
    encrypted && !locked && unlockSource ? UNLOCK_SOURCE_LABELS[unlockSource] : undefined;
  return (
    <WorkspaceHeader
      title={WORKSPACE_LABELS.vault}
      headingId={headingId}
      compact={compact}
      summary={(
        <span className="flex items-center gap-3 min-w-0">
          <span className="font-mono flex-shrink-0 whitespace-nowrap">
            {totalVariables} {totalVariables === 1 ? 'variable' : 'variables'}
          </span>
          {totalSets > 0 && (
            <span className="font-mono text-secondary flex-shrink-0 whitespace-nowrap">
              · {totalSets} {totalSets === 1 ? 'set' : 'sets'}
            </span>
          )}
          {encrypted && !locked && (
            <span className="text-3xs font-mono px-1.5 py-0.5 rounded bg-status-running/10 text-status-running flex items-center gap-1 flex-shrink-0 whitespace-nowrap">
              <LockOpen size={9} />
              encrypted
            </span>
          )}
          {unlockLabel && (
            <span className="font-mono truncate">{unlockLabel}</span>
          )}
          {locked && (
            <span className="text-3xs font-mono px-1.5 py-0.5 rounded bg-primary/10 text-primary flex items-center gap-1 flex-shrink-0 whitespace-nowrap">
              <Lock size={9} />
              locked
            </span>
          )}
        </span>
      )}
      actions={locked ? undefined : (
        <>
          <button
            onClick={onOpenImport}
            className="flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium text-primary bg-primary/10 hover:bg-primary/15 border border-primary/20 rounded-lg transition-colors"
          >
            <FileUp size={12} /> Import .env
          </button>
          {encrypted ? (
            <IconButton
              icon={Lock}
              onClick={onRelock}
              tooltip="Lock variables"
              size="sm"
              variant="ghost"
            />
          ) : (
            totalVariables > 0 && (
              <button
                onClick={onOpenEncrypt}
                className="flex items-center gap-1.5 px-2.5 py-1.5 text-2xs font-medium text-text-secondary hover:text-text-primary border border-border/40 hover:border-border rounded-lg transition-colors"
              >
                <Lock size={11} /> Encrypt
              </button>
            )
          )}
          <IconButton
            icon={RefreshCw}
            onClick={onRefresh}
            tooltip="Refresh"
            size="sm"
            variant="ghost"
          />
        </>
      )}
    />
  );
}

// ---------------------------------------------------------------------------
// Left rail
// ---------------------------------------------------------------------------

interface VaultLeftRailProps {
  compact: boolean;
  sets: { name: string; count: number }[];
  activeSet: string;
  onSelectSet: (name: string) => void;
  totalCount: number;
  unassignedCount: number;
  recentlyEditedSets: Set<string>;
  newSetOpen: boolean;
  onNewSetOpen: (open: boolean) => void;
  newSetName: string;
  onNewSetNameChange: (value: string) => void;
  onNewSetSave: () => void;
  onDeleteSet: (name: string) => void;
  locked: boolean;
}

function VaultLeftRail({
  compact,
  sets,
  activeSet,
  onSelectSet,
  totalCount,
  unassignedCount,
  recentlyEditedSets,
  newSetOpen,
  onNewSetOpen,
  newSetName,
  onNewSetNameChange,
  onNewSetSave,
  onDeleteSet,
  locked,
}: VaultLeftRailProps) {
  return (
    <aside aria-label="Variable sets" className="h-full flex flex-col bg-surface border-r border-border-subtle">
      <div
        className={cn(
          'flex-shrink-0 px-3 border-b border-border-subtle/60',
          compact ? 'py-2' : 'py-3',
        )}
      >
        <div className="text-3xs font-medium text-text-muted uppercase tracking-[0.3em]">
          sets
        </div>
      </div>

      <div className="flex-1 min-h-0 overflow-y-auto scrollbar-dark px-2 py-2 space-y-0.5">
        <SetPill
          label="All variables"
          count={totalCount}
          active={activeSet === ALL_SETS_KEY}
          onClick={() => onSelectSet(ALL_SETS_KEY)}
        />
        {(unassignedCount > 0 || activeSet === UNASSIGNED_SET_KEY) && (
          <SetPill
            label="Unassigned"
            count={unassignedCount}
            active={activeSet === UNASSIGNED_SET_KEY}
            onClick={() => onSelectSet(UNASSIGNED_SET_KEY)}
          />
        )}
        {unassignedCount > 0 && (
          <p className="px-3 pt-2 pb-1 text-3xs uppercase tracking-[0.24em] text-text-muted">
            grouped
          </p>
        )}
        {sets.map((set) => (
          <SetPill
            key={set.name}
            label={set.name}
            count={set.count}
            mono
            active={activeSet === set.name}
            recentlyEdited={recentlyEditedSets.has(set.name)}
            onClick={() => onSelectSet(set.name)}
            onDelete={locked ? undefined : () => onDeleteSet(set.name)}
          />
        ))}
        {sets.length === 0 && (
          <p className="px-3 py-2 text-3xs text-text-muted leading-relaxed">
            No sets yet. Groups appear here as you assign variables.
          </p>
        )}
      </div>

      <div className="flex-shrink-0 px-2 py-2 border-t border-border-subtle/60">
        {newSetOpen ? (
          <NewSetForm
            show
            value={newSetName}
            onChange={onNewSetNameChange}
            onSave={onNewSetSave}
            onCancel={() => {
              onNewSetOpen(false);
              onNewSetNameChange('');
            }}
            className="px-1"
          />
        ) : (
          <button
            onClick={() => onNewSetOpen(true)}
            disabled={locked}
            className="w-full flex items-center justify-center gap-1.5 px-2 py-1.5 text-3xs uppercase tracking-[0.18em] text-text-muted hover:text-text-primary hover:bg-surface-highlight rounded transition-colors disabled:opacity-40 disabled:hover:bg-transparent disabled:hover:text-text-muted"
          >
            <Plus size={11} /> new set
          </button>
        )}
      </div>
    </aside>
  );
}

interface SetPillProps {
  label: string;
  count: number;
  active: boolean;
  onClick: () => void;
  mono?: boolean;
  onDelete?: () => void;
  // When true, a dot marks the set as containing a variable edited this
  // session. Absence is the signal — nothing renders when false/omitted.
  recentlyEdited?: boolean;
}

function SetPill({
  label,
  count,
  active,
  onClick,
  mono,
  onDelete,
  recentlyEdited,
}: SetPillProps) {
  return (
    <div
      className={cn(
        'group flex items-center gap-1.5 rounded-md transition-colors',
        active
          ? 'bg-primary/10 text-primary'
          : 'text-text-secondary hover:bg-surface-highlight/50 hover:text-text-primary',
      )}
    >
      <button
        onClick={onClick}
        className="flex-1 min-w-0 flex items-center justify-between gap-2 px-3 py-1.5 text-left"
      >
        <span
          className={cn(
            'text-xs truncate',
            mono ? 'font-mono' : 'font-medium',
            active && 'text-primary',
          )}
        >
          {label}
        </span>
        <span className="flex-shrink-0 flex items-center gap-1.5">
          {recentlyEdited && (
            <span
              className="h-1.5 w-1.5 rounded-full bg-secondary/70 flex-shrink-0"
              title="Recently edited"
              aria-label="Recently edited"
            />
          )}
          <span
            className={cn(
              'text-3xs font-mono px-1.5 py-0.5 rounded',
              active
                ? 'bg-primary/15 text-primary'
                : 'bg-surface-elevated text-text-muted',
            )}
          >
            {count}
          </span>
        </span>
      </button>
      {onDelete && (
        <button
          onClick={onDelete}
          className="flex-shrink-0 p-1 mr-1.5 rounded hover:bg-status-error/10 transition-colors opacity-0 group-hover:opacity-100 group-focus-within:opacity-100 hover-none:opacity-100 focus:opacity-100"
          title={`Delete ${label}`}
          aria-label={`Delete set ${label}`}
        >
          <Trash2 size={10} className="text-text-muted hover:text-status-error" />
        </button>
      )}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Body states
// ---------------------------------------------------------------------------

interface VariableListProps {
  variables: Variable[];
  revealed: Record<string, string>;
  usage: Record<string, Consumer[]>;
  selectedKey: string | null;
  onSelect: (key: string) => void;
  onActivate: (key: string) => void;
  compact: boolean;
}

// Table-like list: aligned columns under a sticky header row, with all depth
// (value, consumers, actions) living in the right-rail inspector. Rows select;
// they no longer expand or edit inline.
function VariableList({
  variables,
  revealed,
  usage,
  selectedKey,
  onSelect,
  onActivate,
  compact,
}: VariableListProps) {
  const headerLabel =
    'text-3xs uppercase tracking-[0.24em] text-text-muted';
  const tabStopKey = variables.some((variable) => variable.key === selectedKey)
    ? selectedKey
    : variables[0]?.key;
  return (
    <div role="listbox" aria-label="Variables" className="pb-4" {...listNavProps}>
      <div
        aria-hidden="true"
        className={cn(
          'sticky top-0 z-sticky px-6 border-l-2 border-l-transparent border-b border-border-subtle bg-background/95 backdrop-blur-sm',
          VARIABLE_ROW_GRID,
          compact ? 'py-1' : 'py-1.5',
        )}
      >
        <span className={headerLabel}>key</span>
        <span className={headerLabel}>type</span>
        <span className={headerLabel}>set</span>
        <span className={headerLabel}>value</span>
        <span className={cn(headerLabel, 'text-right whitespace-nowrap')}>used by</span>
      </div>
      {variables.map((variable) => (
        <VariableRow
          key={variable.key}
          variable={variable}
          selected={variable.key === selectedKey}
          tabStop={variable.key === tabStopKey}
          onSelect={onSelect}
          onActivate={onActivate}
          preview={
            variable.is_secret
              ? SECRET_PREVIEW
              : (revealed[variable.key] ?? '•••')
          }
          consumerCount={consumerCount(usage[variable.key])}
          compact={compact}
        />
      ))}
    </div>
  );
}

interface ServerFilterBannerProps {
  serverName: string;
  matchCount: number;
  onClear: () => void;
}

// Inline banner shown when the workspace is deep-linked from a Stack
// server node. Backed by the exact usage index (GET /api/var/usage): the filter
// shows the variables that server actually references.
function ServerFilterBanner({
  serverName,
  matchCount,
  onClear,
}: ServerFilterBannerProps) {
  return (
    <div className="flex-shrink-0 px-6 py-2 border-b border-border-subtle bg-primary/[0.04] flex items-center gap-2">
      <Filter size={12} className="text-primary flex-shrink-0" />
      <div className="flex-1 min-w-0 text-2xs text-text-secondary">
        Variables used by{' '}
        <span className="font-mono text-primary">{serverName}</span>
        <span className="text-text-muted ml-2">
          · {matchCount} {matchCount === 1 ? 'variable' : 'variables'}
        </span>
      </div>
      <button
        onClick={onClear}
        aria-label="Clear server filter"
        className="flex items-center gap-1 px-2 py-0.5 text-3xs text-text-muted hover:text-text-primary hover:bg-surface-highlight rounded transition-colors"
      >
        <X size={11} /> Clear
      </button>
    </div>
  );
}

interface RefFilterChipsProps {
  active: RefFilter;
  // null when the usage index is unknown: the chips go inert rather than
  // asserting counts they cannot know.
  counts: Record<RefFilter, number> | null;
  onSelect: (filter: RefFilter) => void;
}

// Single-select consumption chips. Single-select because the classes overlap
// (a key can be both explicitly referenced and set-injected), so AND-combining
// them would silently yield empty results.
function RefFilterChips({ active, counts, onSelect }: RefFilterChipsProps) {
  const disabled = counts === null;
  return (
    <div
      role="group"
      aria-label="Filter by consumption"
      className="flex items-center gap-1.5 flex-wrap"
    >
      {REF_FILTERS.map((f) => {
        const isActive = active === f.id;
        return (
          <button
            key={f.id}
            onClick={() => onSelect(f.id)}
            disabled={disabled}
            aria-pressed={isActive}
            className={cn(
              'flex items-center gap-1.5 px-2 py-0.5 text-3xs font-medium rounded-full border transition-colors',
              'disabled:opacity-40 disabled:cursor-not-allowed',
              isActive
                ? 'text-primary bg-primary/15 border-primary/30'
                : 'text-text-muted hover:text-text-primary bg-surface-elevated border-border/40 hover:border-border',
            )}
          >
            {f.label}
            {counts && (
              <span
                className={cn(
                  'font-mono',
                  isActive ? 'text-primary' : 'text-text-muted',
                )}
              >
                {counts[f.id]}
              </span>
            )}
          </button>
        );
      })}
      {disabled && (
        <span className="text-3xs text-text-muted">
          usage unavailable
        </span>
      )}
    </div>
  );
}

interface MissingVariablesBannerProps {
  keys: string[];
  onCreate: () => void;
  onDismiss: () => void;
}

// Drift nudge: the stack references variables the store does not hold, which
// today only surfaces when a deploy fails. Naming the first couple of keys
// makes it actionable without turning the banner into a list.
function MissingVariablesBanner({
  keys,
  onCreate,
  onDismiss,
}: MissingVariablesBannerProps) {
  const preview = keys.slice(0, 2).join(', ');
  const rest = keys.length - Math.min(keys.length, 2);
  return (
    <div className="flex-shrink-0 px-6 py-2 border-b border-status-error/20 bg-status-error/[0.06] flex items-center gap-2">
      <AlertCircle size={12} className="text-status-error/80 flex-shrink-0" />
      <div className="flex-1 min-w-0 text-2xs text-text-secondary">
        The stack references{' '}
        {keys.length === 1 ? 'a variable' : `${keys.length} variables`} with no
        value here: <span className="font-mono text-status-error">{preview}</span>
        {rest > 0 && (
          <span className="text-text-muted"> and {rest} more</span>
        )}
        . Applying will fail until{' '}
        {keys.length === 1 ? 'it exists' : 'they exist'}.
      </div>
      <button
        onClick={onCreate}
        className="flex items-center gap-1 px-2 py-0.5 text-3xs font-medium text-status-error hover:text-status-error/80 border border-status-error/30 hover:border-status-error/50 rounded transition-colors"
      >
        <Plus size={10} /> Create
      </button>
      <button
        onClick={onDismiss}
        aria-label="Dismiss missing variables warning"
        className="p-0.5 rounded text-text-muted hover:text-text-primary hover:bg-surface-highlight transition-colors"
      >
        <X size={11} />
      </button>
    </div>
  );
}

interface UnencryptedSecretsBannerProps {
  onEncrypt: () => void;
  onDismiss: () => void;
}

// Security-hygiene nudge shown while secrets sit unencrypted on disk. A
// banner, not a gate — dismissable for the session, back next session.
function UnencryptedSecretsBanner({
  onEncrypt,
  onDismiss,
}: UnencryptedSecretsBannerProps) {
  return (
    <div className="flex-shrink-0 px-6 py-2 border-b border-status-pending/20 bg-status-pending/[0.06] flex items-center gap-2">
      <ShieldAlert size={12} className="text-status-pending flex-shrink-0" />
      <div className="flex-1 min-w-0 text-2xs text-text-secondary">
        Secret values are stored unencrypted on disk. Encrypt the variable store with a
        passphrase.
      </div>
      <button
        onClick={onEncrypt}
        className="flex items-center gap-1 px-2 py-0.5 text-3xs font-medium text-status-pending hover:text-status-pending/80 border border-status-pending/30 hover:border-status-pending/50 rounded transition-colors"
      >
        <Lock size={10} /> Encrypt
      </button>
      <button
        onClick={onDismiss}
        aria-label="Dismiss unencrypted secrets warning"
        className="p-0.5 rounded text-text-muted hover:text-text-primary hover:bg-surface-highlight transition-colors"
      >
        <X size={11} />
      </button>
    </div>
  );
}

interface VaultEmptyStateProps {
  onImport: () => void;
  onAddOne: () => void;
}

function VaultEmptyState({ onImport, onAddOne }: VaultEmptyStateProps) {
  return (
    <EmptyState
      icon={KeyRound}
      tone="primary"
      title="Your variables home"
      className="flex-1"
      description={
        <>
          Bring a <code className="font-mono text-text-secondary">.env</code> file
          over, or add a key by hand. Secrets stay encrypted at rest when you
          set a passphrase.
          <span className="block mt-2 text-3xs text-text-muted">
            Tip: drop a <code className="font-mono text-text-secondary">.env</code> or{' '}
            <code className="font-mono text-text-secondary">.json</code> file
            anywhere on this page.
          </span>
          <span className="block text-3xs text-text-muted">
            Or use the CLI:
            <code className="ml-1 font-mono text-text-secondary">
              gridctl var import .env
            </code>
          </span>
        </>
      }
      action={
        <div className="flex items-center justify-center gap-2">
          <button
            onClick={onImport}
            className="flex items-center gap-1.5 px-4 py-2 text-xs font-semibold rounded-lg bg-gradient-to-r from-primary to-primary-dark text-background shadow-[0_1px_12px_--alpha(var(--color-primary)/30%)] hover:shadow-[0_2px_18px_--alpha(var(--color-primary)/40%)] hover:-translate-y-0.5 active:translate-y-0 transition-all duration-200"
          >
            <FileUp size={13} /> Import from .env
          </button>
          <button
            onClick={onAddOne}
            className="flex items-center gap-1.5 px-3 py-2 text-xs font-medium text-text-secondary hover:text-text-primary border border-border/40 hover:border-border rounded-lg transition-colors"
          >
            <Plus size={12} /> Add one manually
          </button>
        </div>
      }
    />
  );
}

interface NoMatchesProps {
  activeSet: string;
  searchQuery: string;
  refFilter: RefFilter;
  onClear: () => void;
  onClearRefFilter: () => void;
  onImport: () => void;
}

function NoMatchesState({
  activeSet,
  searchQuery,
  refFilter,
  onClear,
  onClearRefFilter,
  onImport,
}: NoMatchesProps) {
  const isRealSet =
    activeSet !== ALL_SETS_KEY && activeSet !== UNASSIGNED_SET_KEY;
  const scopeLabel = isRealSet
    ? `the ${activeSet} set`
    : activeSet === UNASSIGNED_SET_KEY
      ? 'the unassigned group'
      : 'this view';
  const refLabel = REF_FILTERS.find((f) => f.id === refFilter)?.label;

  const title = searchQuery
    ? `No variables match "${searchQuery}" in ${scopeLabel}.`
    : refFilter !== 'all'
      ? `No ${refLabel?.toLowerCase()} variables in ${scopeLabel}.`
      : `No variables in ${scopeLabel} yet.`;
  const showImportHint = isRealSet && !searchQuery && refFilter === 'all';

  return (
    <EmptyState
      inline
      icon={Search}
      title={title}
      description={
        showImportHint ? (
          <>
            Importing from here lands keys in{' '}
            <span className="font-mono text-text-secondary">{activeSet}</span> by
            default.
          </>
        ) : undefined
      }
      action={
        showImportHint || searchQuery || refFilter !== 'all' ? (
          <span className="flex flex-col items-center gap-2">
            {showImportHint && (
              <button
                onClick={onImport}
                className="text-2xs text-primary hover:text-primary-light underline underline-offset-2 transition-colors"
              >
                Import .env
              </button>
            )}
            {searchQuery && (
              <button
                onClick={onClear}
                className="text-2xs text-primary hover:text-primary-light underline underline-offset-2 transition-colors"
              >
                Clear search
              </button>
            )}
            {!searchQuery && refFilter !== 'all' && (
              <button
                onClick={onClearRefFilter}
                className="text-2xs text-primary hover:text-primary-light underline underline-offset-2 transition-colors"
              >
                Show all variables
              </button>
            )}
          </span>
        ) : undefined
      }
    />
  );
}

export default VaultWorkspace;
