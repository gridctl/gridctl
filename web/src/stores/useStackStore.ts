import { create } from 'zustand';
import { subscribeWithSelector } from 'zustand/middleware';
import type { Node, Edge, NodeChange } from '@xyflow/react';
import type {
  GatewayStatus,
  ServerInfo,
  MCPServerStatus,
  ResourceStatus,
  ClientStatus,
  SessionEntry,
  Tool,
  TokenUsage,
  FeatureDetail,
  ConnectionStatus,
  AutoscaleDecisionKind,
} from '../types';
import { transformToNodesAndEdges } from '../lib/transform';
import { showToast } from '../components/ui/Toast';
import { appendToolFanout } from '../lib/graph/toolFanout';
import { orderServersByAttention } from '../lib/graph/serverOrder';
import { withHeldServers } from '../lib/graph/nodes';
import { reuseGraphIdentities, structurallyEqual } from '../lib/graph/identity';
import { useRegistryStore } from './useRegistryStore';
import { useUIStore } from './useUIStore';
import { usePinsStore } from './usePinsStore';
import { requestInspectorLeave } from './useInspectorToolsGuardStore';
import { useShellNavStore } from './useShellNavStore';
import { subscribePref } from '../lib/preferences';
import { readUiScale, UI_SCALE } from '../lib/uiScale';
import {
  clearStackPositions,
  loadStackPositions,
  saveStackPositions,
} from '../lib/stackPositions';

// Per-server autoscale sample. Populated every poll cycle; capped at
// AUTOSCALE_HISTORY_CAP entries so the ring buffer stays O(1) in memory.
export interface AutoscaleSample {
  t: number;              // ms since epoch (client-local)
  current: number;
  target: number;
  medianInFlight: number;
}

// Client-derived scale event. The backend exposes only the last-decision
// snapshot (lastScaleUpAt/lastScaleDownAt), not an event stream, so we
// diff consecutive polls. Two scale events within one polling window
// (3s) can be coalesced — that's a known limitation, not a bug.
export interface AutoscaleDecision {
  t: number;              // ms since epoch (client-local observation time)
  kind: Exclude<AutoscaleDecisionKind, 'noop'>;
  from: number;
  to: number;
  reason: string;
}

export const AUTOSCALE_HISTORY_CAP = 120; // 6 minutes at 3s polling
export const AUTOSCALE_DECISIONS_CAP = 10;

// How long a selected node may be absent from the graph before the selection
// is dropped. A restarting server leaves /api/status until it re-initializes,
// so a single absent poll is not proof that it was removed.
export const SELECTION_MISSING_GRACE_MS = 20_000;

export interface MissingSelection {
  id: string;
  name?: string;
  since: number;  // ms since epoch when the selected node was first absent
}

interface StackState {
  // === Raw API Data ===
  gatewayInfo: ServerInfo | null;
  mcpServers: MCPServerStatus[];
  resources: ResourceStatus[];
  clients: ClientStatus[];  // Detected/linked LLM clients
  tools: Tool[];
  // Full downstream tool inventory (raw descriptions + schemas) from
  // /api/tools/catalog. Unlike `tools` (the MCP-facing aggregated list, which
  // is just the meta-tools in code mode), this always carries per-tool detail,
  // so the Tools workspace sources descriptions/schemas/search from it.
  toolCatalog: Tool[];
  sessions: number;
  // Session entries from /api/sessions, polled while Connections is open.
  // null = not fetched. StatusBar prefers this over the status-poll count
  // when present, so the two surfaces read one array and cannot diverge.
  sessionEntries: SessionEntry[] | null;
  codeMode: string | null;  // Gateway code mode status ("on" when active)
  toolDiscovery: string | null; // "deferred" when deferred discovery is active
  tokenUsage: TokenUsage | null; // Token usage metrics from status response
  stackName: string;        // Active stack name; empty string in stackless mode
  features: Record<string, boolean>;  // Enabled experimental flags, name -> true
  featureDetails: FeatureDetail[];    // Display metadata for the same flags (read-only)

  // === React Flow State ===
  nodes: Node[];
  edges: Edge[];
  draggedPositions: Map<string, { x: number; y: number }>;  // User-dragged node positions
  // Stack name draggedPositions was last loaded from storage for; null before
  // the first status (the empty string is the stackless stack name).
  positionsHydratedFor: string | null;
  // Card mode draggedPositions belongs to; null before the first hydration.
  positionsCompact: boolean | null;
  // Interface scale those positions belong to; null before the first hydration.
  positionsScale: number | null;

  // === Autoscale observability (client-derived from polling) ===
  autoscaleHistory: Record<string, AutoscaleSample[]>;
  autoscaleDecisions: Record<string, AutoscaleDecision[]>;
  // Last-seen raw timestamps, used to diff polls and detect new scale events.
  autoscaleLastSeen: Record<string, { upAt?: string; downAt?: string }>;
  // Servers whose token total rose since the previous poll. The canvas animates
  // those gateway edges, capped, instead of every live edge.
  activeServers: Set<string>;
  tokenTotalsLastSeen: Record<string, number>;

  // === UI State ===
  selectedNodeId: string | null;
  // Set while the selected node is absent from the graph; null otherwise.
  missingSelection: MissingSelection | null;
  // Server node ids (e.g. "mcp-github") whose tools are fanned out on the
  // canvas. Independent per server and preserved across polling refreshes so
  // an expanded server stays expanded when the graph data refetches.
  expandedServers: Set<string>;
  // Only a chevron opening requests a one-shot fit after a manual move.
  chevronOpen: { id: string } | null;
  // Bumped whenever resetLayout recomputes positions from scratch (reset
  // button, compact-cards toggle) so the canvas can refit even though the
  // node id set is unchanged.
  layoutEpoch: number;
  connectionStatus: ConnectionStatus;
  lastUpdated: Date | null;
  isLoading: boolean;
  error: string | null;

  // === Actions ===
  setGatewayStatus: (status: GatewayStatus) => void;
  setClients: (clients: ClientStatus[]) => void;
  setSessionEntries: (entries: SessionEntry[] | null) => void;
  setTools: (tools: Tool[]) => void;
  setToolCatalog: (toolCatalog: Tool[]) => void;
  setError: (error: string | null) => void;
  setLoading: (loading: boolean) => void;
  setConnectionStatus: (status: ConnectionStatus) => void;
  selectNode: (nodeId: string | null) => void;
  toggleServerExpanded: (serverId: string) => void;
  expandServer: (serverId: string) => void;
  collapseServer: (serverId: string) => void;
  refreshNodesAndEdges: () => void;
  resetLayout: () => void;

  setNodes: (nodes: Node[]) => void;
  setEdges: (edges: Edge[]) => void;
  // A position change with dragging === false and a position records the drag.
  recordDraggedPositions: (changes: NodeChange[]) => void;
}

// layoutStackGraph is the one backbone layout both refreshNodesAndEdges and
// resetLayout run, so the two cannot diverge: servers in attention order and
// pin state on server nodes before the layout sizes the cards.
function layoutStackGraph(
  state: StackState,
  gatewayInfo: ServerInfo,
  draggedPositions: Map<string, { x: number; y: number }> | undefined,
  compact: boolean,
): { nodes: Node[]; edges: Edge[] } {
  const { mcpServers, resources, clients, sessions, codeMode, toolDiscovery } = state;
  const pins = withHeldServers(mcpServers, usePinsStore.getState().pins);
  return transformToNodesAndEdges(
    gatewayInfo,
    orderServersByAttention(mcpServers, pins),
    resources,
    draggedPositions,
    sessions,
    clients,
    useRegistryStore.getState().status,
    codeMode,
    toolDiscovery,
    compact,
    pins,
  );
}

export const useStackStore = create<StackState>()(
  subscribeWithSelector((set, get) => ({
    // Initial state
    gatewayInfo: null,
    mcpServers: [],
    resources: [],
    clients: [],
    tools: [],
    toolCatalog: [],
    sessions: 0,
    sessionEntries: null,
    codeMode: null,
    toolDiscovery: null,
    tokenUsage: null,
    stackName: '',
    features: {},
    featureDetails: [],
    nodes: [],
    edges: [],
    draggedPositions: new Map(),
    positionsHydratedFor: null,
    positionsCompact: null,
    positionsScale: null,
    autoscaleHistory: {},
    autoscaleDecisions: {},
    autoscaleLastSeen: {},
    activeServers: new Set<string>(),
    tokenTotalsLastSeen: {},
    selectedNodeId: null,
    missingSelection: null,
    expandedServers: new Set<string>(),
    chevronOpen: null,
    layoutEpoch: 0,
    connectionStatus: 'connecting',
    lastUpdated: null,
    isLoading: true,
    error: null,

    // Actions
    setGatewayStatus: (status) => {
      const mcpServers = status['mcp-servers'] || [];
      const { autoscaleHistory, autoscaleDecisions, autoscaleLastSeen } = get();

      // Toast once per transition INTO needs_auth. First sight establishes a
      // baseline only (a page load over an already-pending server must not
      // toast), and a server staying pending must not re-toast every poll.
      const prevAuth = new Map(get().mcpServers.map((s) => [s.name, s.authStatus]));
      for (const s of mcpServers) {
        if (
          s.authStatus === 'needs_auth' &&
          prevAuth.has(s.name) &&
          prevAuth.get(s.name) !== 'needs_auth'
        ) {
          showToast('warning', `${s.name} requires authorization`, {
            action: {
              label: 'Authorize',
              onClick: () => {
                openServerInspector(s.name);
              },
            },
          });
        }
      }
      const folded = updateAutoscaleObservability(
        mcpServers,
        autoscaleHistory,
        autoscaleDecisions,
        autoscaleLastSeen,
      );
      const tokens = observeTokenTotals(
        status.token_usage,
        get().tokenTotalsLastSeen,
        get().activeServers,
      );
      // Load saved positions once per stack, before the first layout uses them.
      const stackName = status.stack_name || '';
      const hydrateCompact = useUIStore.getState().compactCards;
      const hydrateScale = readUiScale();
      const hydrate =
        get().positionsHydratedFor !== stackName
          ? {
              draggedPositions: loadStackPositions(stackName, hydrateCompact, hydrateScale),
              positionsHydratedFor: stackName,
              positionsCompact: hydrateCompact,
              positionsScale: hydrateScale,
            }
          : {};
      set({
        ...hydrate,
        gatewayInfo: status.gateway,
        mcpServers,
        resources: status.resources || [],
        sessions: status.sessions ?? 0,
        codeMode: status.code_mode || null,
        toolDiscovery: status.tool_discovery || null,
        tokenUsage: status.token_usage ?? null,
        stackName,
        features: status.features ?? {},
        featureDetails: status.feature_details ?? [],
        autoscaleHistory: folded.history,
        autoscaleDecisions: folded.decisions,
        autoscaleLastSeen: folded.lastSeen,
        activeServers: tokens.activeServers,
        tokenTotalsLastSeen: tokens.tokenTotalsLastSeen,
        lastUpdated: new Date(),
        isLoading: false,
        error: null,
        connectionStatus: 'connected',
      });
      get().refreshNodesAndEdges();
    },

    setSessionEntries: (entries) => set({ sessionEntries: entries }),
    setClients: (clients) => {
      // The poll applies status before clients. Skip a no-op write, and
      // refresh when the list changed so a link, unlink, or scope edit paints
      // in the same cycle instead of waiting for the next status poll.
      if (structurallyEqual(get().clients, clients)) return;
      set({ clients });
      if (get().gatewayInfo) get().refreshNodesAndEdges();
    },

    setTools: (tools) => set({ tools }),

    setToolCatalog: (toolCatalog) => set({ toolCatalog }),

    setError: (error) => set({
      error,
      isLoading: false,
      connectionStatus: error ? 'error' : get().connectionStatus,
    }),

    setLoading: (isLoading) => set({ isLoading }),

    setConnectionStatus: (connectionStatus) => set({ connectionStatus }),

    // React Flow draws the selection ring from each node's selected flag, which
    // is carried across polls, so the store selection owns that flag: exactly
    // the selected node carries it (none for null). Escape, the inspector
    // close, and programmatic selection (palette, toasts, links) run outside
    // React Flow's own click handling. The nodes array is rewritten only when
    // a flag actually changes, so a canvas click that React Flow already
    // flagged writes nothing extra.
    selectNode: (nodeId) => {
      const missing =
        nodeId !== get().selectedNodeId && get().missingSelection !== null
          ? { missingSelection: null }
          : {};
      const nodes = get().nodes;
      const flagged = (node: Node) => node.selected === true;
      if (nodes.some((node) => flagged(node) !== (node.id === nodeId))) {
        set({
          nodes: nodes.map((node) => {
            const want = node.id === nodeId;
            return flagged(node) === want ? node : { ...node, selected: want };
          }),
          selectedNodeId: nodeId,
          ...missing,
        });
        return;
      }
      set({ selectedNodeId: nodeId, ...missing });
    },

    toggleServerExpanded: (serverId) => {
      const next = new Set(get().expandedServers);
      if (next.has(serverId)) {
        next.delete(serverId);
      } else {
        next.add(serverId);
      }
      set({ expandedServers: next, chevronOpen: next.has(serverId) ? { id: serverId } : null });
      get().refreshNodesAndEdges();
    },

    expandServer: (serverId) => {
      if (get().expandedServers.has(serverId)) return;
      const next = new Set(get().expandedServers);
      next.add(serverId);
      set({ expandedServers: next });
      get().refreshNodesAndEdges();
    },

    collapseServer: (serverId) => {
      if (!get().expandedServers.has(serverId)) return;
      const next = new Set(get().expandedServers);
      next.delete(serverId);
      set({ expandedServers: next });
      get().refreshNodesAndEdges();
    },

    refreshNodesAndEdges: () => {
      const { gatewayInfo } = get();
      if (!gatewayInfo) return;

      const isCompact = useUIStore.getState().compactCards;
      const scale = readUiScale();
      // A scale change the store did not see (no subscriber notification)
      // must not keep coordinates from the previous factor.
      let draggedPositions = get().draggedPositions;
      if (get().positionsScale !== null && get().positionsScale !== scale) {
        draggedPositions = new Map();
        clearStackPositions(get().stackName);
        set({ draggedPositions, positionsScale: scale });
      }

      // Only preserve positions for nodes the user has explicitly dragged
      const { nodes, edges } = layoutStackGraph(
        get(),
        gatewayInfo,
        draggedPositions.size > 0 ? draggedPositions : undefined,
        isCompact,
      );

      // Append tools after layout so expansion never reflows the backbone.
      const fanned = appendToolFanout(nodes, edges, get().expandedServers, {
        compact: isCompact,
        draggedPositions: draggedPositions.size > 0 ? draggedPositions : undefined,
      });

      // Reuse after fan-out so a reused node cannot keep a stale pinStatus.
      // Skip the write when both arrays are unchanged.
      const previousNodes = get().nodes;
      const previousEdges = get().edges;
      const reused = reuseGraphIdentities(
        previousNodes,
        fanned.nodes,
        previousEdges,
        fanned.edges,
      );
      const selectedNodeId = get().selectedNodeId;
      const missingSelection = get().missingSelection;
      const selection = reconcileSelection(
        selectedNodeId,
        missingSelection,
        reused.nodes,
        previousNodes,
      );
      // A node rebuilt after an absence has no carried React Flow `selected`
      // flag, so restore it for the returning selection to keep its ring.
      const nextNodes =
        missingSelection && missingSelection.id === selectedNodeId
          ? reused.nodes.map((n) =>
              n.id === selectedNodeId && !n.selected ? { ...n, selected: true } : n,
            )
          : reused.nodes;
      if (reused.nodes === previousNodes && reused.edges === previousEdges) {
        if (selection.update) set(selection.update);
      } else {
        set({ nodes: nextNodes, edges: reused.edges, ...selection.update });
      }
      if (selection.dropped) {
        useUIStore.getState().setSidebarOpen(false);
        if (selection.dropped.name) {
          showToast('warning', `${selection.dropped.name} is no longer in the stack`);
        }
      }
    },

    resetLayout: () => {
      const { gatewayInfo } = get();
      if (!gatewayInfo) return;

      const isCompact = useUIStore.getState().compactCards;

      // Clear dragged positions and recalculate from scratch
      const { nodes, edges } = layoutStackGraph(get(), gatewayInfo, undefined, isCompact);
      // Re-derive tool fan-out from scratch too (positions are local to the
      // freshly-laid-out servers; no dragged positions survive a reset).
      const fanned = appendToolFanout(nodes, edges, get().expandedServers, {
        compact: isCompact,
      });
      set({
        nodes: fanned.nodes,
        edges: fanned.edges,
        draggedPositions: new Map(),
        positionsCompact: isCompact,
        positionsScale: readUiScale(),
        layoutEpoch: get().layoutEpoch + 1,
      });
      clearStackPositions(get().stackName);
    },

    setNodes: (nodes) => set({ nodes }),

    setEdges: (edges) => set({ edges }),

    recordDraggedPositions: (changes) => {
      // The card toggle and the interface scale clear positions through the
      // canvas, which is unmounted in the table view and on other workspaces.
      // Positions from the other mode or scale are dropped here instead, so
      // they are never saved under the new one.
      const compact = useUIStore.getState().compactCards;
      const scale = readUiScale();
      const { positionsCompact, positionsScale } = get();
      const modeChanged = positionsCompact !== null && positionsCompact !== compact;
      const scaleChanged = positionsScale !== null && positionsScale !== scale;
      const draggedPositions = modeChanged || scaleChanged ? new Map() : new Map(get().draggedPositions);
      let changed = false;
      for (const change of changes) {
        if (change.type === 'position' && change.dragging === false && change.position) {
          // Delete first so a re-dragged node moves to the newest end.
          draggedPositions.delete(change.id);
          draggedPositions.set(change.id, change.position);
          changed = true;
        }
      }
      if (!changed) return;
      set({ draggedPositions, positionsCompact: compact, positionsScale: scale });
      saveStackPositions(get().stackName, compact, scale, draggedPositions);
    },
  }))
);

// Preferences opens from every workspace, and the canvas effect only runs
// while the graph is mounted. A scale change has to discard dragged positions
// and lay the graph out again here, or old coordinates survive into the new scale.
subscribePref(UI_SCALE.name, () => {
  const scale = readUiScale();
  const state = useStackStore.getState();
  if (!state.gatewayInfo) {
    clearStackPositions(state.stackName);
    useStackStore.setState({
      draggedPositions: new Map(),
      positionsScale: scale,
    });
    return;
  }
  state.resetLayout();
});

// openServerInspector selects a server, opens the inspector, and moves to
// Stack, which is the only workspace that renders it. A stale toast can name
// a server that has since left the stack; that selects nothing.
export function openServerInspector(name: string): void {
  if (!useStackStore.getState().mcpServers.some((s) => s.name === name)) {
    showToast('warning', `${name} is no longer in the stack`);
    return;
  }
  requestInspectorLeave(
    () => {
      useStackStore.getState().selectNode(`mcp-${name}`);
      useUIStore.getState().setSidebarOpen(true);
      useShellNavStore.getState().goToStack();
    },
    { targetServer: name },
  );
}

type SelectionUpdate = Pick<StackState, 'selectedNodeId' | 'missingSelection'>;

// Reconciles the selection with a new node list. A selected node that is
// absent is recorded first and dropped only after SELECTION_MISSING_GRACE_MS,
// so a server that comes back from a restart keeps its selection. `update` is
// null when nothing changes, so an unchanged poll writes nothing.
function reconcileSelection(
  selectedNodeId: string | null,
  missingSelection: MissingSelection | null,
  nodes: Node[],
  previousNodes: Node[],
): { update: Partial<SelectionUpdate> | null; dropped: MissingSelection | null } {
  if (!selectedNodeId || nodes.some((n) => n.id === selectedNodeId)) {
    return { update: missingSelection ? { missingSelection: null } : null, dropped: null };
  }
  const now = Date.now();
  if (!missingSelection || missingSelection.id !== selectedNodeId) {
    const previous = previousNodes.find((n) => n.id === selectedNodeId);
    const name = (previous?.data as Record<string, unknown> | undefined)?.name;
    return {
      update: {
        missingSelection: {
          id: selectedNodeId,
          name: typeof name === 'string' ? name : undefined,
          since: now,
        },
      },
      dropped: null,
    };
  }
  if (now - missingSelection.since >= SELECTION_MISSING_GRACE_MS) {
    return {
      update: { selectedNodeId: null, missingSelection: null },
      dropped: missingSelection,
    };
  }
  return { update: null, dropped: null };
}

// Selectors
export const useSelectedNode = () => {
  const selectedNodeId = useStackStore((s) => s.selectedNodeId);
  const nodes = useStackStore((s) => s.nodes);
  return nodes.find((n) => n.id === selectedNodeId);
};

export const useSelectedNodeData = () => {
  const node = useSelectedNode();
  return node?.data as Record<string, unknown> | undefined;
};

function sameMembers(a: Set<string>, b: Set<string>): boolean {
  if (a.size !== b.size) return false;
  for (const item of a) {
    if (!b.has(item)) return false;
  }
  return true;
}

// Servers whose token total rose since the previous poll. First sight is a
// baseline only, matching the autoscale decision feed. The previous active set
// is reused when membership is unchanged so the canvas does not re-render.
function observeTokenTotals(
  usage: TokenUsage | null | undefined,
  prevTotals: Record<string, number>,
  prevActive: Set<string>,
): { activeServers: Set<string>; tokenTotalsLastSeen: Record<string, number> } {
  const tokenTotalsLastSeen: Record<string, number> = {};
  const nextActive = new Set<string>();
  for (const [name, counts] of Object.entries(usage?.per_server ?? {})) {
    const total = counts.total_tokens ?? 0;
    tokenTotalsLastSeen[name] = total;
    const seen = prevTotals[name];
    if (seen !== undefined && total > seen) nextActive.add(name);
  }
  return {
    activeServers: sameMembers(nextActive, prevActive) ? prevActive : nextActive,
    tokenTotalsLastSeen,
  };
}

// Fold the latest poll into the autoscale ring buffer and derived decision
// feed. Exported for unit-testing; not intended for direct use from components.
export function updateAutoscaleObservability(
  mcpServers: MCPServerStatus[],
  prevHistory: Record<string, AutoscaleSample[]>,
  prevDecisions: Record<string, AutoscaleDecision[]>,
  prevLastSeen: Record<string, { upAt?: string; downAt?: string }>,
): {
  history: Record<string, AutoscaleSample[]>;
  decisions: Record<string, AutoscaleDecision[]>;
  lastSeen: Record<string, { upAt?: string; downAt?: string }>;
} {
  const now = Date.now();
  const history: Record<string, AutoscaleSample[]> = { ...prevHistory };
  const decisions: Record<string, AutoscaleDecision[]> = { ...prevDecisions };
  const lastSeen: Record<string, { upAt?: string; downAt?: string }> = { ...prevLastSeen };

  for (const server of mcpServers) {
    const as = server.autoscale;
    if (!as) continue;

    const prevSamples = history[server.name] ?? [];
    const lastSample = prevSamples[prevSamples.length - 1];
    const nextSample: AutoscaleSample = {
      t: now,
      current: as.current,
      target: as.target,
      medianInFlight: as.medianInFlight,
    };
    const nextSamples =
      prevSamples.length >= AUTOSCALE_HISTORY_CAP
        ? [...prevSamples.slice(prevSamples.length - AUTOSCALE_HISTORY_CAP + 1), nextSample]
        : [...prevSamples, nextSample];
    history[server.name] = nextSamples;

    // Derive a decision entry when lastScaleUpAt/lastScaleDownAt advances vs.
    // the last observation. First-sight values establish a baseline only —
    // recording them would flood the feed with stale events on a page refresh.
    // Two scale events inside one 3s polling window can coalesce — accepted
    // limitation of snapshot-diff observation.
    const seenBefore = server.name in prevLastSeen;
    const seen = prevLastSeen[server.name] ?? {};
    const newDecisions: AutoscaleDecision[] = [];
    if (seenBefore && as.lastScaleUpAt && as.lastScaleUpAt !== seen.upAt) {
      newDecisions.push({
        t: Date.parse(as.lastScaleUpAt) || now,
        kind: 'up',
        from: lastSample?.current ?? as.current,
        to: as.current,
        reason: `median in-flight ${as.medianInFlight} ≥ target ${as.targetInFlight}`,
      });
    }
    if (seenBefore && as.lastScaleDownAt && as.lastScaleDownAt !== seen.downAt) {
      newDecisions.push({
        t: Date.parse(as.lastScaleDownAt) || now,
        kind: 'down',
        from: lastSample?.current ?? as.current,
        to: as.current,
        reason: `median in-flight ${as.medianInFlight} below target ${as.targetInFlight}`,
      });
    }
    if (newDecisions.length > 0) {
      const prevServerDecisions = prevDecisions[server.name] ?? [];
      // Newest first within this tick; then prepend to prior feed; cap.
      newDecisions.sort((a, b) => b.t - a.t);
      decisions[server.name] = [...newDecisions, ...prevServerDecisions].slice(0, AUTOSCALE_DECISIONS_CAP);
    }
    lastSeen[server.name] = {
      upAt: as.lastScaleUpAt,
      downAt: as.lastScaleDownAt,
    };
  }

  return { history, decisions, lastSeen };
}
