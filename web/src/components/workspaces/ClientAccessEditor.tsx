import { useCallback, useEffect, useMemo, useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { AlertCircle, Check, Loader2, RefreshCw, Save, ShieldCheck, Users } from 'lucide-react';
import { cn } from '../../lib/cn';
import { useStackStore } from '../../stores/useStackStore';
import { useClientScopeEditor } from '../../hooks/useClientScopeEditor';
import { useBeforeUnloadGuard } from '../../hooks/useBeforeUnloadGuard';
import { fetchClients, fetchStatus } from '../../lib/api';
import { Modal } from '../ui/Modal';
import { Button } from '../ui/Button';
import { ConfirmDialog } from '../ui/ConfirmDialog';
import { ServerToolScopeGroup, type ScopeTool } from '../stack/ServerToolScopeGroup';
import { TOOL_NAME_DELIMITER } from '../../lib/constants';
import { effectiveEnabledTools } from '../../lib/toolAudit';
import type { ClientStatus, MCPServerStatus } from '../../types';

interface ClientAccessEditorProps {
  isOpen: boolean;
  onClose: () => void;
  servers: MCPServerStatus[];
  // Optional client slug to focus when the editor opens (e.g. from the
  // Connections "Edit in Tools" deep link). When omitted, the first linked
  // client is shown. A slug that is not linked shows a not-linked message
  // until the operator picks a row.
  initialSlug?: string | null;
}

// ClientAccessEditor is the per-client access surface for the Tools workspace.
// It lists linked clients, and for the selected client edits which MCP servers
// and tools that client may reach, persisting a profile to the stack `clients:`
// block.
export function ClientAccessEditor({ isOpen, onClose, servers, initialSlug }: ClientAccessEditorProps) {
  const clients = useStackStore((s) => s.clients);
  const linked = useMemo(
    () => clients.filter((c) => c.linked).sort((a, b) => a.name.localeCompare(b.name)),
    [clients],
  );

  // The component stays mounted across close. Reset during render (not in an
  // effect) so the next open does not inherit the last pick, a leftover
  // confirm, or a dirty flag from the pane that unmounted with the modal.
  const [activeSlug, setActiveSlug] = useState<string | null>(initialSlug ?? null);
  const [picked, setPicked] = useState(false);
  const [paneDirty, setPaneDirty] = useState(false);
  const [paneSaving, setPaneSaving] = useState(false);
  const [pendingSlug, setPendingSlug] = useState<string | null>(null);
  const [closePrompt, setClosePrompt] = useState(false);
  const [wasOpen, setWasOpen] = useState(isOpen);
  if (wasOpen !== isOpen) {
    setWasOpen(isOpen);
    if (!isOpen) {
      setPaneDirty(false);
      setPaneSaving(false);
      setPendingSlug(null);
      setClosePrompt(false);
      setActiveSlug(initialSlug ?? null);
      setPicked(false);
    }
  }
  // A confirm describes a dirty draft. A save that lands while it is open
  // reseeds the pane clean. Drop the prompt in that render so it cannot
  // outlive the draft, and so the next edit does not reopen it.
  if (!paneDirty && (closePrompt || pendingSlug !== null)) {
    setClosePrompt(false);
    setPendingSlug(null);
  }

  // Derived, not latched: a deep link that arrives before the client list
  // polls in shows not-linked, then corrects itself when the client appears.
  const unresolved =
    !picked && !!initialSlug && !linked.some((c) => c.slug === initialSlug);
  const activeClient = unresolved
    ? null
    : (linked.find((c) => c.slug === activeSlug) ?? linked[0] ?? null);
  const requested = clients.find((c) => c.slug === initialSlug);

  const reportPane = useCallback((dirty: boolean, saving: boolean) => {
    setPaneDirty(dirty);
    setPaneSaving(saving);
  }, []);

  useBeforeUnloadGuard(isOpen && paneDirty);

  const requestSelect = useCallback(
    (slug: string) => {
      if (paneSaving || pendingSlug || closePrompt) return;
      if (!unresolved && slug === activeClient?.slug) return;
      if (paneDirty) {
        setPendingSlug(slug);
        return;
      }
      setPicked(true);
      setActiveSlug(slug);
    },
    [paneSaving, pendingSlug, closePrompt, unresolved, activeClient?.slug, paneDirty],
  );

  // No-op while a confirm is already open, so a second confirm never stacks
  // on the first. ConfirmDialog claims Escape itself while it is open.
  const requestClose = useCallback(() => {
    if (pendingSlug || closePrompt) return;
    if (paneDirty) {
      setClosePrompt(true);
      return;
    }
    onClose();
  }, [pendingSlug, closePrompt, paneDirty, onClose]);

  const confirmSwitch = useCallback(() => {
    if (!pendingSlug || paneSaving) return;
    setPicked(true);
    setActiveSlug(pendingSlug);
    setPendingSlug(null);
  }, [pendingSlug, paneSaving]);

  const confirmClose = useCallback(() => {
    if (paneSaving) return;
    setClosePrompt(false);
    onClose();
  }, [paneSaving, onClose]);

  const discardName = activeClient?.name ?? 'this client';

  return (
    <Modal isOpen={isOpen} onClose={requestClose} title="Client access" size="wide">
      <div className="flex h-[60vh] min-h-[360px]">
        <ClientList
          clients={linked}
          activeSlug={unresolved ? null : (activeClient?.slug ?? null)}
          dirty={paneDirty}
          disabled={paneSaving}
          onSelect={requestSelect}
        />
        <div className="flex-1 min-w-0 overflow-y-auto scrollbar-dark">
          {unresolved && initialSlug ? (
            <NotLinkedPane slug={initialSlug} name={requested?.name || initialSlug} />
          ) : activeClient ? (
            <ClientScopePane
              key={activeClient.slug}
              client={activeClient}
              servers={servers}
              onStateChange={reportPane}
            />
          ) : (
            <EmptyClients />
          )}
        </div>
      </div>

      <ConfirmDialog
        isOpen={pendingSlug !== null && paneDirty}
        onClose={() => setPendingSlug(null)}
        onConfirm={confirmSwitch}
        title="Discard unsaved changes"
        message={
          <p>
            Discard unsaved access changes to{' '}
            <span className="font-medium text-text-primary">{discardName}</span>?
          </p>
        }
        confirmLabel="Discard"
        cancelLabel="Cancel"
        variant="danger"
        busy={paneSaving}
      />
      <ConfirmDialog
        isOpen={closePrompt && paneDirty}
        onClose={() => setClosePrompt(false)}
        onConfirm={confirmClose}
        title="Discard unsaved changes"
        message={
          <p>
            Discard unsaved access changes to{' '}
            <span className="font-medium text-text-primary">{discardName}</span> and close?
          </p>
        }
        confirmLabel="Discard"
        cancelLabel="Cancel"
        variant="danger"
        busy={paneSaving}
      />
    </Modal>
  );
}

function ClientList({
  clients,
  activeSlug,
  dirty,
  disabled,
  onSelect,
}: {
  clients: ClientStatus[];
  activeSlug: string | null;
  dirty: boolean;
  disabled: boolean;
  onSelect: (slug: string) => void;
}) {
  return (
    <aside aria-label="Client list" className="w-56 flex-shrink-0 border-r border-border-subtle overflow-y-auto scrollbar-dark py-2 pr-2">
      <div className="px-3 pb-2 text-3xs font-medium text-text-muted uppercase tracking-[0.3em]">
        clients
      </div>
      {clients.map((c) => {
        const scoped = c.effectiveScope?.configured && !c.effectiveScope.unscoped;
        const current = c.slug === activeSlug;
        return (
          <button
            key={c.slug}
            type="button"
            onClick={() => onSelect(c.slug)}
            disabled={disabled}
            aria-current={current}
            className={cn(
              'w-full flex items-center gap-2 px-3 py-1.5 rounded-md text-left transition-colors',
              'disabled:opacity-60 disabled:cursor-not-allowed',
              current
                ? 'bg-primary/10 text-primary'
                : 'text-text-secondary hover:bg-surface-highlight/50 hover:text-text-primary',
            )}
          >
            <span className="flex-1 min-w-0 text-xs truncate">{c.name}</span>
            {dirty && current && (
              <span className="flex-shrink-0 text-3xs text-status-pending">unsaved</span>
            )}
            <span
              className={cn(
                'flex-shrink-0 text-3xs font-mono px-1.5 py-0.5 rounded',
                scoped ? 'bg-primary/15 text-primary' : 'bg-surface-elevated text-text-muted',
              )}
              title={scoped ? 'Scoped to specific servers' : 'Reaches all servers'}
            >
              {scoped ? `${c.effectiveScope?.servers.length ?? 0}` : 'all'}
            </span>
          </button>
        );
      })}
    </aside>
  );
}

function ClientScopePane({
  client,
  servers,
  onStateChange,
}: {
  client: ClientStatus;
  servers: MCPServerStatus[];
  onStateChange: (dirty: boolean, saving: boolean) => void;
}) {
  const serverNames = useMemo(() => servers.map((s) => s.name), [servers]);
  const toolCatalog = useStackStore((s) => s.toolCatalog);
  const storeClients = useStackStore((s) => s.clients);
  // Linked clients other than the one being edited. Saving the first clients
  // block denies every unlisted identifier; this list is only the linked ones.
  const affected = useMemo(
    () =>
      storeClients
        .filter((c) => c.linked && c.slug !== client.slug)
        .sort((a, b) => a.name.localeCompare(b.name)),
    [storeClients, client.slug],
  );
  // Resets with the pane, so a client switch restores the default (checked).
  const [keepAccess, setKeepAccess] = useState(true);
  // Live tool universe (server -> unprefixed names) for the tool axis. Uses
  // the whitelist-FILTERED set: scope validation checks submitted names
  // against the filtered catalog, so enumerating whitelist-disabled tools
  // would make every save fail, and effectiveScope.tools (the seed) is
  // filtered too.
  const serverToolsMap = useMemo(() => {
    const out: Record<string, string[]> = {};
    for (const s of servers) out[s.name] = [...effectiveEnabledTools(s)].sort();
    return out;
  }, [servers]);
  // Servers that have not reported tools yet; a tool-axis save while one is
  // granted would silently hide it, so the hook blocks that case.
  const pendingInitServers = useMemo(
    () => servers.filter((s) => !s.initialized).map((s) => s.name),
    [servers],
  );
  // Descriptions from the catalog (keyed by prefixed name), best-effort.
  const scopeToolsFor = useMemo(() => {
    const descriptions = new Map<string, string | undefined>();
    for (const t of toolCatalog ?? []) descriptions.set(t.name, t.description);
    return (server: string): ScopeTool[] =>
      (serverToolsMap[server] ?? []).map((name) => ({
        name,
        description: descriptions.get(`${server}${TOOL_NAME_DELIMITER}${name}`),
      }));
  }, [toolCatalog, serverToolsMap]);

  const {
    selected,
    toggle,
    selectAll,
    clearAll,
    dirty,
    canSave,
    isSaving,
    conflict,
    createsBlock,
    save,
    toolMode,
    customSel,
    emptyCustomGrant,
    toolAxisBlocked,
    setServerToolMode,
    toggleTool,
    selectAllTools,
    clearTools,
  } = useClientScopeEditor(client, serverNames, serverToolsMap, pendingInitServers);

  useEffect(() => {
    onStateChange(dirty, isSaving);
    return () => onStateChange(false, false);
  }, [dirty, isSaving, onStateChange]);

  const noneSelected = selected.size === 0;
  const saveText = isSaving
    ? 'Saving…'
    : canSave
      ? 'Save access & Reload'
      : dirty
        ? 'Fix issues to save'
        : 'No changes';
  const saveAria = canSave && !isSaving ? 'Save client access and reload' : saveText;

  async function handleReloadFromDisk() {
    try {
      const [nextClients, status] = await Promise.all([fetchClients(), fetchStatus()]);
      useStackStore.getState().setClients(nextClients);
      useStackStore.getState().setGatewayStatus(status);
    } catch {
      /* polling will catch up */
    }
  }

  async function handleSave() {
    const keep =
      createsBlock && keepAccess
        ? affected.map((c) => ({ slug: c.slug, name: c.name }))
        : [];
    await save(keep.length > 0 ? { keepAccessFor: keep } : undefined);
  }

  return (
    <div className="px-5 py-4 space-y-3" aria-busy={isSaving}>
      <div className="flex items-center gap-2">
        <ShieldCheck size={14} className="text-primary" aria-hidden="true" />
        <h3 className="text-sm font-medium text-text-primary">{client.name}</h3>
        <span className="font-mono text-3xs text-text-muted">{client.slug}</span>
        {dirty && (
          <span className="text-3xs text-status-pending" role="status">
            Unsaved changes
          </span>
        )}
      </div>
      <p className="text-2xs text-text-muted leading-relaxed">
        Choose which MCP servers <span className="text-text-secondary">{client.name}</span> can
        reach, and optionally narrow a granted server to specific tools. To deny a client
        entirely, leave it unlisted under a deny default rather than clearing every server here.
      </p>

      {createsBlock && (
        <div className="flex items-start gap-2 rounded-md border border-status-pending/30 bg-status-pending/[0.06] px-3 py-2">
          <AlertCircle size={12} className="text-status-pending flex-shrink-0 mt-0.5" aria-hidden="true" />
          {affected.length > 0 ? (
            <div className="space-y-2">
              <p className="text-2xs text-text-secondary leading-relaxed">
                No <span className="font-mono text-status-pending">clients</span> block exists yet.
                Saving creates one and denies the linked {affected.length === 1 ? 'client' : 'clients'}{' '}
                {formatNameList(affected.map((c) => c.name))}. Any other unlisted client is denied as
                well, including one configured by hand.
              </p>
              <label className="flex items-start gap-2 text-2xs text-text-secondary">
                <input
                  type="checkbox"
                  className="mt-0.5"
                  checked={keepAccess}
                  disabled={isSaving}
                  onChange={(e) => setKeepAccess(e.target.checked)}
                />
                <span>Keep their access (add each with full access)</span>
              </label>
            </div>
          ) : (
            <p className="text-2xs text-text-secondary leading-relaxed">
              No <span className="font-mono text-status-pending">clients</span> block exists yet.
              Saving creates one; clients you have not listed will then be{' '}
              <span className="font-medium">denied by default</span>.
            </p>
          )}
        </div>
      )}

      <div className="flex items-center gap-2 text-2xs text-text-muted">
        <span>
          <span className="text-text-secondary font-medium">{selected.size}</span> of{' '}
          <span className="text-text-secondary font-medium">{serverNames.length}</span> servers
        </span>
        <div className="ml-auto flex items-center gap-2">
          <button
            type="button"
            onClick={selectAll}
            disabled={isSaving}
            className="text-3xs text-secondary hover:text-secondary-light transition-colors disabled:opacity-50"
          >
            All
          </button>
          <span className="text-border" aria-hidden="true">·</span>
          <button
            type="button"
            onClick={clearAll}
            disabled={isSaving}
            className="text-3xs text-secondary hover:text-secondary-light transition-colors disabled:opacity-50"
          >
            None
          </button>
        </div>
      </div>

      <div className="rounded-lg border border-border/40 bg-background/60 divide-y divide-border/20">
        {serverNames.length === 0 && (
          <p className="px-3 py-4 text-2xs text-text-muted italic text-center">
            No MCP servers in the active stack.
          </p>
        )}
        {serverNames.map((name) => {
          const isOn = selected.has(name);
          return (
            <div key={name}>
              <button
                type="button"
                role="checkbox"
                aria-checked={isOn}
                onClick={() => toggle(name)}
                disabled={isSaving}
                className="w-full flex items-center gap-2.5 px-3 py-2 text-left hover:bg-surface-highlight/40 transition-colors disabled:opacity-60"
              >
                <span
                  className={cn(
                    'w-3.5 h-3.5 rounded border flex items-center justify-center flex-shrink-0 transition-colors',
                    isOn ? 'bg-primary/20 border-primary/60' : 'border-border/60 bg-background/50',
                  )}
                >
                  {isOn && <Check size={10} className="text-primary" aria-hidden="true" />}
                </span>
                <span
                  className={cn(
                    'text-xs font-mono truncate',
                    isOn ? 'text-text-primary' : 'text-text-secondary',
                  )}
                >
                  {name}
                </span>
              </button>
              {/* Tool axis for a granted server: the store-agnostic All/Custom
                  checklist the Access Lens uses, wired to this editor's
                  controller so both surfaces share one state model. */}
              {isOn && (
                <ServerToolScopeGroup
                  serverName={name}
                  availableTools={scopeToolsFor(name)}
                  mode={toolMode[name] ?? 'all'}
                  selected={new Set(customSel[name] ?? [])}
                  onModeChange={(mode) => setServerToolMode(name, mode)}
                  onToggleTool={(tool) => toggleTool(name, tool)}
                  onSelectAll={(visible) => selectAllTools(name, visible)}
                  onClear={(visible) => clearTools(name, visible)}
                  disabled={isSaving}
                />
              )}
            </div>
          );
        })}
      </div>

      {noneSelected && (
        <p className="text-3xs text-status-pending" role="status">
          Select at least one server to save.
        </p>
      )}

      {emptyCustomGrant && (
        <p className="text-3xs text-status-pending" role="status">
          A granted server has a Custom tool selection with nothing picked. Select at least one
          tool, or switch it back to All.
        </p>
      )}

      {toolAxisBlocked && (
        <p className="text-3xs text-status-pending" role="status">
          A granted server has not reported its tools yet. Saving tool changes now would hide
          that server for this client; wait for it to initialize or discard the tool edits.
        </p>
      )}

      {conflict && (
        <div
          role="alert"
          className="flex items-start gap-2 rounded-md border border-status-pending/40 bg-status-pending/[0.05] px-3 py-2"
        >
          <AlertCircle size={12} className="text-status-pending flex-shrink-0 mt-0.5" />
          <div className="flex-1 min-w-0 space-y-1">
            <p className="text-2xs text-status-pending font-medium">
              The stack file was modified outside the canvas.
            </p>
            <p className="text-3xs text-text-muted">{conflict}</p>
            <button
              type="button"
              onClick={handleReloadFromDisk}
              className="inline-flex items-center gap-1 text-3xs text-secondary hover:text-secondary-light transition-colors"
            >
              <RefreshCw size={10} />
              Reload file
            </button>
          </div>
        </div>
      )}

      <button
        type="button"
        onClick={handleSave}
        disabled={!canSave || isSaving}
        aria-label={saveAria}
        className={cn(
          'w-full inline-flex items-center justify-center gap-1.5 rounded-md px-3 py-2 text-2xs font-medium transition-colors',
          canSave && !isSaving
            ? 'bg-primary/20 text-primary border border-primary/30 hover:bg-primary/30'
            : 'bg-surface-highlight/50 text-text-muted border border-border/30 cursor-not-allowed',
        )}
      >
        {isSaving ? (
          <>
            <Loader2 size={11} className="animate-spin" />
            Saving…
          </>
        ) : (
          <>
            <Save size={11} />
            {saveText}
          </>
        )}
      </button>
    </div>
  );
}

function formatNameList(names: string[]): string {
  if (names.length <= 1) return names[0] ?? '';
  if (names.length === 2) return `${names[0]} and ${names[1]}`;
  return `${names.slice(0, -1).join(', ')}, and ${names[names.length - 1]}`;
}

function NotLinkedPane({ slug, name }: { slug: string; name: string }) {
  return (
    <div className="h-full flex items-center justify-center px-6 py-12">
      <div className="max-w-sm text-center space-y-3">
        <p className="text-sm font-medium text-text-primary">{name}</p>
        <p className="text-xs text-text-muted leading-relaxed">
          {name} is not linked. Access can be set once it is linked.
        </p>
        <Link
          to={`/connections?client=${encodeURIComponent(slug)}`}
          className="inline-flex text-2xs text-secondary hover:text-secondary-light transition-colors"
        >
          Open in Connections
        </Link>
      </div>
    </div>
  );
}

function EmptyClients() {
  const navigate = useNavigate();
  return (
    <div className="h-full flex items-center justify-center px-6 py-12">
      <div className="max-w-xs text-center space-y-3">
        <div className="mx-auto w-12 h-12 rounded-2xl bg-primary/10 border border-primary/20 flex items-center justify-center">
          <Users size={22} className="text-primary" />
        </div>
        <Button variant="primary" size="sm" onClick={() => navigate('/connections?spotlight=unlinked')}>
          Open Connections
        </Button>
        <p className="text-xs text-text-muted leading-relaxed">
          Run <span className="font-mono text-text-secondary">gridctl link</span> to connect a client, then set its access here.
        </p>
      </div>
    </div>
  );
}

export default ClientAccessEditor;
