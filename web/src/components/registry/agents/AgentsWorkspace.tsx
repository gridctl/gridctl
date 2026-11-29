import { useCallback, useEffect, useMemo, useRef, useState, createElement } from 'react';
import { useSearchParams } from 'react-router';
import { Bot, Download, FileDiff, Globe, List, Package, RefreshCw, Webhook } from 'lucide-react';
import { cn } from '../../../lib/cn';
import { IconButton } from '../../ui/IconButton';
import { ConfirmDialog } from '../../ui/ConfirmDialog';
import { showToast } from '../../ui/Toast';
import { useCommandRegistry } from '../../../hooks/useCommandRegistry';
import { useFuzzySearch } from '../../../hooks/useFuzzySearch';
import { useRegistryStore } from '../../../stores/useRegistryStore';
import { useWizardStore } from '../../../stores/useWizardStore';
import { LibrarySegmentShell } from '../../library/LibrarySegmentShell';
import { useInspectorEscape } from '../../library/useInspectorEscape';
import { useLibraryListKeys } from '../../library/useLibraryListKeys';
import { useSelectionDeepLink } from '../../library/useSelectionDeepLink';
import { listNavProps } from '../../../hooks/useListNav';
import type { RegistryKind } from '../../../lib/registryKind';
import { AgentCard } from './AgentCard';
import { AgentDetailPanel } from './AgentDetailPanel';
import { AgentEditor } from './AgentEditor';
import { describeSyncResults, needsSync, statusesByAgent } from './agentModel';
import {
  deleteRegistryAgent,
  fetchAgentProjectionStatus,
  fetchRegistryAgents,
  syncAgentProjections,
} from '../../../lib/api';
import type { PaletteCommand } from '../../../types/palette';
import type { RegistryAgent } from '../../../types';
import { describeError, isCancellation } from '../../../lib/describeError';

interface AgentsWorkspaceProps {
  /** Switch the Library back to the Skills segment (updates ?kind). */
  onKindChange: (kind: RegistryKind) => void;
}

/**
 * The Agents segment of the Library workspace: a catalog of imported agent
 * definitions with per-client projection state. Agents are definitions
 * gridctl copies or renders into client directories — never executes — so
 * this surface is catalog plus projection, with no lifecycle states, no
 * usage KPIs, and no run chrome.
 */
export function AgentsWorkspace({ onKindChange }: AgentsWorkspaceProps) {
  const [searchParams, setSearchParams] = useSearchParams();
  const agents = useRegistryStore((s) => s.agents);
  const agentStatuses = useRegistryStore((s) => s.agentStatuses);
  const openWizard = useWizardStore((s) => s.open);
  const [loadError, setLoadError] = useState<string | null>(null);
  // The store can hold a list from before this segment mounted. Deep-link
  // checks wait for this fetch so a just-imported agent is not rejected.
  const [segmentLoaded, setSegmentLoaded] = useState(false);

  const isLoading = agents === null;

  // URL state, following the workspace's grammar: defaults omitted,
  // replace-history updates.
  const searchQuery = searchParams.get('q') ?? '';
  const selectedName = searchParams.get('selected');

  const setSearchQuery = useCallback((value: string) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (value.trim()) next.set('q', value);
        else next.delete('q');
        return next;
      },
      { replace: true },
    );
  }, [setSearchParams]);

  const setSelectedName = useCallback((name: string | null) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (name) next.set('selected', name);
        else next.delete('selected');
        return next;
      },
      { replace: true },
    );
  }, [setSearchParams]);

  const refresh = useCallback(async () => {
    try {
      const [list, statuses] = await Promise.all([
        fetchRegistryAgents(),
        fetchAgentProjectionStatus(),
      ]);
      useRegistryStore.getState().setAgents(list);
      useRegistryStore.getState().setAgentStatuses(statuses);
      setSegmentLoaded(true);
      setLoadError(null);
    } catch (err) {
      if (!isCancellation(err)) setLoadError(describeError(err, 'Load agents').text);
    }
  }, []);

  // Segment-entry fetch: agents are not on the global polling cycle, so an
  // agent imported via the CLI appears as soon as the segment mounts (or on
  // Refresh / after wizard import).
  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- async callback; state is set only after await, not synchronously
    void refresh();
  }, [refresh]);

  const clearSelected = useCallback(() => setSelectedName(null), [setSelectedName]);
  useInspectorEscape(selectedName !== null, clearSelected);
  const searchRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  useSelectionDeepLink({
    selected: selectedName,
    loaded: segmentLoaded,
    exists: (agents ?? []).some((a) => a.name === selectedName),
    kindLabel: 'Agent',
    onClear: clearSelected,
  });

  const retry = useCallback(() => {
    setLoadError(null);
    void refresh();
  }, [refresh]);

  const handleImport = useCallback(() => openWizard('skill'), [openWizard]);

  // Workspace commands for the Agents segment. Registered under a distinct
  // scope so the skills-segment commands (registered by LibraryWorkspace)
  // never collide.
  const { registerCommands, unregisterCommands } = useCommandRegistry();
  useEffect(() => {
    const commands: PaletteCommand[] = [
      {
        id: 'library:agents-refresh',
        label: 'Library: Refresh Agents',
        section: 'registry',
        workspaces: ['library'],
        icon: createElement(RefreshCw, { size: 14 }),
        keywords: ['reload', 'refresh', 'agents'],
        onSelect: () => void refresh(),
      },
      {
        id: 'library:agents-import',
        label: 'Library: Import from Git',
        section: 'registry',
        workspaces: ['library'],
        icon: createElement(Download, { size: 14 }),
        keywords: ['import', 'git', 'source', 'agent'],
        onSelect: handleImport,
      },
      {
        id: 'library:view-skills',
        label: 'Library: View Skills',
        section: 'registry',
        workspaces: ['library'],
        icon: createElement(List, { size: 14 }),
        keywords: ['skills', 'segment', 'switch', 'kind'],
        onSelect: () => onKindChange('skill'),
      },
      {
        id: 'library:view-hooks',
        label: 'Library: View Hooks',
        section: 'registry',
        workspaces: ['library'],
        icon: createElement(Webhook, { size: 14 }),
        keywords: ['hooks', 'hook', 'segment', 'switch', 'kind'],
        onSelect: () => onKindChange('hook'),
      },
      {
        id: 'library:view-packs',
        label: 'Library: View Packs',
        section: 'registry',
        workspaces: ['library'],
        icon: createElement(Package, { size: 14 }),
        keywords: ['packs', 'pack', 'segment', 'switch', 'kind'],
        onSelect: () => onKindChange('pack'),
      },
      {
        id: 'library:view-context',
        label: 'Library: View Context',
        section: 'registry',
        workspaces: ['library'],
        icon: createElement(Globe, { size: 14 }),
        keywords: ['context', 'global', 'agents.md', 'rules', 'segment', 'switch', 'kind'],
        onSelect: () => onKindChange('context'),
      },
      {
        id: 'library:view-proposals',
        label: 'Library: View Proposals',
        section: 'registry',
        workspaces: ['library'],
        icon: createElement(FileDiff, { size: 14 }),
        keywords: ['proposals', 'proposal', 'review', 'staged', 'segment', 'switch', 'kind'],
        onSelect: () => onKindChange('proposal'),
      },
    ];
    registerCommands('library-agents', commands);
    return () => unregisterCommands('library-agents');
  }, [registerCommands, unregisterCommands, refresh, handleImport, onKindChange]);

  const statusMap = useMemo(() => statusesByAgent(agentStatuses), [agentStatuses]);

  // KPI counts. Always rendered, zero included: the strip itself is the
  // signal that agents support exists on a fresh install. Projected means
  // "has any projection rows" (coverage), not "all in sync" (health —
  // that is what Drifted and the per-row states are for).
  const kpis = useMemo(() => {
    const total = (agents ?? []).length;
    let projected = 0;
    let drifted = 0;
    for (const a of agents ?? []) {
      const rows = statusMap.get(a.name) ?? [];
      if (rows.length > 0) projected++;
      if (rows.some((r) => r.state === 'drifted')) drifted++;
    }
    return { total, projected, drifted };
  }, [agents, statusMap]);

  // Agents with at least one stale or target-missing projection, for the
  // "Sync N stale agents" pill (SyncSourcesButton's proportionate sibling —
  // at 0-10 agents a checkbox bulk bar would be overkill). Restricted to
  // agents still in the catalog: an orphaned lock row (agent deleted out
  // from under its projections) would otherwise 404 the whole named sync.
  const staleAgents = useMemo(() => {
    const known = new Set((agents ?? []).map((a) => a.name));
    const names = new Set<string>();
    for (const s of agentStatuses ?? []) {
      if (needsSync(s) && known.has(s.agent)) names.add(s.agent);
    }
    return [...names].sort();
  }, [agents, agentStatuses]);

  const [syncingStale, setSyncingStale] = useState(false);
  const handleSyncStale = useCallback(async () => {
    if (syncingStale || staleAgents.length === 0) return;
    setSyncingStale(true);
    try {
      const results = await syncAgentProjections({ agents: staleAgents });
      const { kind, message } = describeSyncResults(results);
      showToast(kind, message);
      await refresh();
    } catch (err) {
      if (!isCancellation(err)) {
        const described = describeError(err, 'Sync');
        showToast('error', described.text, { detail: described.fullDetail });
      }
    } finally {
      setSyncingStale(false);
    }
  }, [syncingStale, staleAgents, refresh]);

  // Editor + delete state.
  const [editorAgent, setEditorAgent] = useState<RegistryAgent | null>(null);
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null);

  const handleDeleteConfirm = useCallback(async () => {
    if (!confirmDelete) return;
    try {
      await deleteRegistryAgent(confirmDelete);
      showToast('success', 'Agent deleted');
      if (confirmDelete === selectedName) setSelectedName(null);
      await refresh();
    } catch (err) {
      if (!isCancellation(err)) {
        const described = describeError(err, 'Delete');
        showToast('error', described.text, { detail: described.fullDetail });
      }
    } finally {
      setConfirmDelete(null);
    }
  }, [confirmDelete, selectedName, setSelectedName, refresh]);

  const visibleAgents = useFuzzySearch(agents ?? [], searchQuery);

  const groups = useMemo(() => {
    const bySource = new Map<string, RegistryAgent[]>();
    for (const a of visibleAgents) {
      const key = a.source ?? 'My Agents';
      const group = bySource.get(key);
      if (group) group.push(a);
      else bySource.set(key, [a]);
    }
    return [...bySource.entries()]
      .map(([source, members]) => ({
        source,
        members: [...members].sort((a, b) => a.name.localeCompare(b.name)),
      }))
      .sort((a, b) => a.source.localeCompare(b.source));
  }, [visibleAgents]);

  const listNames = useMemo(
    () => groups.flatMap((group) => group.members.map((agent) => agent.name)),
    [groups],
  );
  useLibraryListKeys({
    names: listNames,
    selected: selectedName,
    onSelect: (name) => setSelectedName(name),
    containerRef: listRef,
    searchRef,
  });

  const selectedAgent = useMemo(
    () => (selectedName ? (agents ?? []).find((a) => a.name === selectedName) ?? null : null),
    [selectedName, agents],
  );

  return (
    <LibrarySegmentShell
      kind="agent"
      onKindChange={onKindChange}
      summary={isLoading ? undefined : (
        <span className="font-mono">
          {agents.length} {agents.length === 1 ? 'agent' : 'agents'}
        </span>
      )}
      headerActions={(
        <>
          <button
            onClick={handleImport}
            className="flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium whitespace-nowrap text-secondary hover:text-secondary/80 border border-secondary/25 hover:bg-secondary/10 rounded-lg transition-colors"
            title="Import agents from a git repository (discovered from agents/*.md)"
          >
            <Download size={12} /> Import
          </button>
          {staleAgents.length > 0 && (
            <button
              type="button"
              onClick={() => void handleSyncStale()}
              disabled={syncingStale}
              aria-busy={syncingStale}
              className="inline-flex items-center gap-1.5 text-xs px-3 py-1.5 rounded-lg border border-primary/30 bg-primary/10 text-primary hover:bg-primary/20 transition-colors disabled:opacity-60"
            >
              <RefreshCw size={12} aria-hidden="true" className={syncingStale ? 'animate-spin' : undefined} />
              <span aria-live="polite">
                {syncingStale
                  ? 'Syncing…'
                  : `Sync ${staleAgents.length} stale agent${staleAgents.length === 1 ? '' : 's'}`}
              </span>
            </button>
          )}
          <IconButton icon={RefreshCw} onClick={() => void refresh()} tooltip="Refresh" size="sm" variant="ghost" />
        </>
      )}
      headerBelow={(
        <div className="flex items-center gap-1.5 flex-wrap" role="group" aria-label="Agent projection summary">
          <AgentKpi label="Total" value={isLoading ? null : kpis.total} />
          <AgentKpi
            label="Projected"
            value={isLoading ? null : kpis.projected}
            detail={isLoading ? undefined : `of ${kpis.total}`}
          />
          <AgentKpi label="Drifted" value={isLoading ? null : kpis.drifted} />
        </div>
      )}
      search={{ plural: 'agents', value: searchQuery, onChange: setSearchQuery, inputRef: searchRef }}
      catalog={{
        label: 'Agents',
        plural: 'agents',
        loaded: !isLoading,
        total: (agents ?? []).length,
        visibleCount: visibleAgents.length,
        error: loadError,
        onRetry: retry,
        empty: {
          icon: Bot,
          title: 'No agents imported',
          description: (
            <>
              Agents are discovered from <span className="font-mono">agents/*.md</span> in an
              imported repository, then projected into each client's agents directory.
            </>
          ),
          action: (
            <button
              onClick={handleImport}
              className="flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium text-primary bg-primary/10 hover:bg-primary/15 border border-primary/20 rounded-lg transition-colors"
            >
              <Download size={12} /> Import from git
            </button>
          ),
        },
      }}
      defaultRightPct={30}
      minRightPx={300}
      rightKey={selectedAgent?.name ?? null}
      inspector={(
        <AgentDetailPanel
          agent={selectedAgent}
          statuses={selectedAgent ? statusMap.get(selectedAgent.name) ?? [] : []}
          onClose={clearSelected}
          onEdit={setEditorAgent}
          onDelete={(a) => setConfirmDelete(a.name)}
          onRefresh={refresh}
        />
      )}
      overlay={(
        <>
          <ConfirmDialog
            isOpen={confirmDelete !== null}
            onClose={() => setConfirmDelete(null)}
            onConfirm={() => void handleDeleteConfirm()}
            title="Delete agent"
            message={
              <>
                <p>
                  Delete <span className="font-mono text-primary">{confirmDelete}</span> from the
                  canonical store?
                </p>
                <p>
                  Its projected copies in client directories are removed with it. This action cannot
                  be undone.
                </p>
              </>
            }
            confirmLabel={
              <span>
                Delete <span className="font-mono">"{confirmDelete}"</span>
              </span>
            }
            variant="danger"
          />

          <AgentEditor
            isOpen={editorAgent !== null}
            agent={editorAgent}
            onClose={() => setEditorAgent(null)}
            onSaved={refresh}
          />
        </>
      )}
    >
      <div ref={listRef} {...listNavProps} className="p-4 flex flex-col gap-5">
        {groups.map((group) => (
          <section key={group.source} aria-label={`Agents from ${group.source}`}>
            <div className="flex items-center gap-2 mb-2">
              <span className="text-3xs uppercase tracking-wider font-medium text-text-muted">
                {group.source}
              </span>
              <span className="text-3xs text-text-muted font-mono">{group.members.length}</span>
            </div>
            <div
              style={{
                display: 'grid',
                gridTemplateColumns: 'repeat(auto-fill, minmax(280px, 1fr))',
                gap: '12px',
              }}
            >
              {group.members.map((agent) => (
                <AgentCard
                  key={agent.name}
                  agent={agent}
                  statuses={statusMap.get(agent.name) ?? []}
                  isActive={agent.name === selectedName}
                  onSelect={(a) => setSelectedName(a.name)}
                  onEdit={setEditorAgent}
                  onDelete={(a) => setConfirmDelete(a.name)}
                />
              ))}
            </div>
          </section>
        ))}
      </div>
    </LibrarySegmentShell>
  );
}

/**
 * One agent KPI card. Read-only (agents have no state filter axis), styled
 * to match the Skills segment's KpiCard so the strip reads as the same
 * dashboard. A null value renders a dash while the list loads.
 */
function AgentKpi({ label, value, detail }: { label: string; value: number | null; detail?: string }) {
  return (
    <div className="flex flex-col items-start rounded-lg border bg-background/40 border-border/40 px-3 py-1.5 min-w-[60px]">
      <span className="text-3xs uppercase tracking-wider font-medium text-text-muted">{label}</span>
      <span className={cn('font-mono leading-none mt-0.5 text-sm text-text-secondary')}>
        {value === null ? '–' : detail ? `${value} ${detail}` : value}
      </span>
    </div>
  );
}
