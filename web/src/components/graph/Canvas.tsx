import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, type KeyboardEvent, type MouseEvent } from 'react';
import {
  Panel,
  BackgroundVariant,
  applyEdgeChanges,
  applyNodeChanges,
  getViewportForBounds,
  useReactFlow,
  useStoreApi,
  type EdgeChange,
  type NodeChange,
  type OnMove,
  type OnMoveStart,
  type Viewport,
} from '@xyflow/react';
import { RotateCcw, Spline, Minus, Plus, Maximize, Rows3, LayoutGrid } from 'lucide-react';

import { nodeTypes } from './nodeTypes';
import { edgeTypes } from './edgeTypes';
import { useStackStore } from '../../stores/useStackStore';
import {
  useCanvasActionsStore,
  type CanvasViewportOptions,
  type CanvasZoomOptions,
} from '../../stores/useCanvasActionsStore';
import { useUIStore } from '../../stores/useUIStore';
import { useAccessLensStore, buildDraftScope, flattenTools, isDirty } from '../../stores/useAccessLensStore';
import { useThemeColors } from '../../themes/useTheme';
import { usePathHighlight } from '../../hooks/usePathHighlight';
import { cn } from '../../lib/cn';
import { applyEdgeThemeColors } from '../../lib/graph/edges';
import { measuredBounds } from '../../lib/graph/fitBounds';
import { isRectVisible, revealViewport, unionRect, type FlowRect } from '../../lib/graph/viewport';
import { useUiScale } from '../../lib/uiScale';
import { motionDuration } from '../../lib/motion';
import { buildStackRows, isFilterActive, matchesFilter, type StackFilter } from '../../lib/stackRows';
import { CanvasBase } from '../canvas/CanvasBase';
import { SpecModeOverlay } from '../spec/SpecModeOverlay';
import { OverlaysMenu } from './OverlaysMenu';
import { CanvasLegend } from './CanvasLegend';
import { SubGrid } from './SubGrid';
import { StackEmptyState } from './StackEmptyState';
import { requestInspectorLeave } from '../../stores/useInspectorToolsGuardStore';

const MAX_ANIMATED_EDGES = 12;
const GATEWAY_MCP_EDGE_PREFIX = 'edge-gateway-mcp-';

function serverNameFromEdge(edgeId: string): string {
  return edgeId.startsWith(GATEWAY_MCP_EDGE_PREFIX)
    ? edgeId.slice(GATEWAY_MCP_EDGE_PREFIX.length)
    : '';
}

function gatedAnimatedIds(
  edges: Array<{ id: string }>,
  hasSelection: boolean,
  highlighted: Set<string>,
  activeServers: Set<string>,
): Set<string> {
  if (hasSelection) return highlighted;
  const ids = new Set<string>();
  for (const edge of edges) {
    if (ids.size >= MAX_ANIMATED_EDGES) break;
    const serverName = serverNameFromEdge(edge.id);
    if (serverName && activeServers.has(serverName)) ids.add(edge.id);
  }
  return ids;
}

// A user move translates by the pointer delta, and React Flow's default
// paneClickDistance lets a click jitter by 1 px; squared to skip the root.
const CLICK_TOLERANCE_SQ = 1;
const MAX_FIT_WAIT_MS = 5000;
const CANVAS_MAX_ZOOM = 2;

type ActivatableNode = {
  id: string;
  data?: { type?: string; name?: string };
};

interface CanvasProps {
  /** Stack toolbar filter. Non-matching nodes and their edges fade; none are removed. */
  filter?: StackFilter;
}

export function Canvas({ filter }: CanvasProps = {}) {
  const nodes = useStackStore((s) => s.nodes);
  const edges = useStackStore((s) => s.edges);
  const setNodes = useStackStore((s) => s.setNodes);
  const setEdges = useStackStore((s) => s.setEdges);
  const recordDraggedPositions = useStackStore((s) => s.recordDraggedPositions);
  const selectNode = useStackStore((s) => s.selectNode);
  const selectedNodeId = useStackStore((s) => s.selectedNodeId);
  const resetLayout = useStackStore((s) => s.resetLayout);
  const connectionStatus = useStackStore((s) => s.connectionStatus);
  const gatewayInfo = useStackStore((s) => s.gatewayInfo);
  const resources = useStackStore((s) => s.resources);
  const stackName = useStackStore((s) => s.stackName);
  const isLoading = useStackStore((s) => s.isLoading);
  const error = useStackStore((s) => s.error);
  const setSidebarOpen = useUIStore((s) => s.setSidebarOpen);
  const requestInspectorFocus = useUIStore((s) => s.requestInspectorFocus);
  const edgeStyle = useUIStore((s) => s.edgeStyle);
  const toggleEdgeStyle = useUIStore((s) => s.toggleEdgeStyle);
  const compactCards = useUIStore((s) => s.compactCards);
  const toggleCompactCards = useUIStore((s) => s.toggleCompactCards);
  // Read only for the overlay mount below; the toggles live in OverlaysMenu.
  const showSpecMode = useUIStore((s) => s.showSpecMode);

  // Access Lens: a draft per-client scope edited on the canvas. When active for
  // the selected client, the highlight previews the draft instead of the saved
  // scope, and clicking a server node grants/revokes it in the draft.
  const mcpServers = useStackStore((s) => s.mcpServers);
  const activeServers = useStackStore((s) => s.activeServers);
  const lensEnabled = useAccessLensStore((s) => s.enabled);
  const lensClientSlug = useAccessLensStore((s) => s.clientSlug);
  const lensDraft = useAccessLensStore((s) => s.draft);
  const lensToolMode = useAccessLensStore((s) => s.toolMode);
  const lensCustomSel = useAccessLensStore((s) => s.customSel);
  const lensSavedTools = useAccessLensStore((s) => s.savedTools);
  const lensBaselineTools = useAccessLensStore((s) => s.baselineTools);
  const lensToolsTouched = useAccessLensStore((s) => s.toolsTouched);
  const toggleDraftServer = useAccessLensStore((s) => s.toggleServer);

  // The lens edits exactly the selected client; a mismatch (or no client
  // selected) means the canvas behaves normally.
  const lensActive =
    lensEnabled && lensClientSlug != null && selectedNodeId === `client-${lensClientSlug}`;

  // Re-light the canvas against the live draft, including per-server tool
  // narrowing. Use the same tool list a commit would write: the flattened
  // All/Custom intent when the operator has touched a tool group, else the saved
  // list (an untouched commit omits the axis, so the backend keeps savedTools).
  const scopeOverride = useMemo(() => {
    if (!lensActive) return null;
    const serverTools = Object.fromEntries(mcpServers.map((s) => [s.name, s.tools ?? []]));
    const flat = flattenTools(lensDraft, serverTools, lensToolMode, lensCustomSel);
    const toolsDirty = lensToolsTouched && isDirty(flat, lensBaselineTools);
    const effective = toolsDirty ? flat : lensSavedTools;
    return buildDraftScope(lensDraft, mcpServers, effective);
  }, [
    lensActive,
    lensDraft,
    mcpServers,
    lensToolMode,
    lensCustomSel,
    lensToolsTouched,
    lensBaselineTools,
    lensSavedTools,
  ]);

  const { zoomIn, zoomOut, getViewport, setViewport, getNode } = useReactFlow();
  const flowStore = useStoreApi();
  const wrapperRef = useRef<HTMLDivElement>(null);
  const intent = useRef(0);
  const pending = useRef<{
    frame?: number;
    resume?: () => void;
    expansion?: string;
    ids: Set<string>;
  } | null>(null);
  const moving = useRef(false);
  const fittedWidth = useRef(0);
  const resizeTimer = useRef<number | undefined>(undefined);
  const cancel = useCallback((interrupt = true) => {
    intent.current++;
    if (pending.current?.frame !== undefined) cancelAnimationFrame(pending.current.frame);
    pending.current = null;
    window.clearTimeout(resizeTimer.current);
    // A real gesture interrupts React Flow's animation itself. For layout
    // reversals interrupt it at the current transform while new nodes settle.
    if (moving.current && interrupt) void setViewport(getViewport(), { duration: 0 });
    moving.current = false;
  }, [getViewport, setViewport]);
  useLayoutEffect(() => () => cancel(), [cancel]);

  const requestFit = useCallback((options: CanvasViewportOptions, revealBand = false, expansion?: string) => {
    cancel();
    const generation = intent.current;
    const ids = new Set((options.nodes ?? useStackStore.getState().nodes).map(n => n.id));
    if (!ids.size) return;
    const job: NonNullable<typeof pending.current> = { ids, expansion };
    const deadline = performance.now() + MAX_FIT_WAIT_MS;
    pending.current = job;
    const check = () => {
      const el = wrapperRef.current;
      if (!el || generation !== intent.current) return;
      if (!el.clientWidth || !el.clientHeight) {
        job.resume = check;
        return;
      }
      job.resume = undefined;
      const { width, height } = flowStore.getState();
      const { nodes, edges } = useStackStore.getState();
      const { ids } = job;
      const present = new Set(nodes.map(n => n.id));
      if ([...ids].some(id => !present.has(id))) {
        pending.current = null;
        return;
      }
      const measured = measuredBounds(el, nodes, edges, ids, getNode);
      if ('waitingFor' in measured || !width || !height || el.clientWidth !== width || el.clientHeight !== height) {
        // Release the viewport rather than fitting stale or estimated sizes.
        if (performance.now() >= deadline) {
          pending.current = null;
          console.debug(`Stack fit timed out waiting for ${'waitingFor' in measured ? measured.waitingFor : 'canvas size'}`);
          return;
        }
        job.frame = requestAnimationFrame(check);
        return;
      }
      pending.current = null;
      fittedWidth.current = width;
      const size = { width, height };
      const viewport = getViewport();
      let pan: Viewport | null = null;
      if (revealBand) {
        const pills = nodes.filter(n => ids.has(n.id) && n.data.serverNodeId);
        if (pills.every(n => isRectVisible(measured.cards.get(n.id)!, viewport, size))) return;
        pan = revealViewport(unionRect([...measured.cards.values()])!, viewport, size);
      }
      const next = pan ?? getViewportForBounds(measured.bounds, width, height, 0.1,
        options.maxZoom ?? 1.5, options.padding ?? 0.25);
      const duration = motionDuration(pan ? 300 : options.duration ?? 400);
      moving.current = duration > 0;
      void setViewport(next, { duration }).then(() => {
        if (intent.current === generation) moving.current = false;
      });
    };
    job.frame = requestAnimationFrame(check);
  }, [cancel, flowStore, getNode, getViewport, setViewport]);

  // Whether the user has moved the viewport since the last explicit fit.
  // While set, automatic fits are skipped so the chosen viewport survives.
  // React Flow reports programmatic moves (fits, setViewport, zoomIn/zoomOut)
  // with a null event, and a pane mousedown or tap starts a gesture with an
  // event before anything moves, so only a non-null onMove whose viewport
  // left the recorded start by more than click jitter counts. Refs only:
  // onMove runs on every frame of a drag and of every animated fit.
  const userMovedRef = useRef(false);
  const subset = useRef(false);
  const moveStartRef = useRef<Viewport | null>(null);
  const onMoveStart = useCallback<OnMoveStart>((event, viewport) => {
    moveStartRef.current = event ? viewport : null;
  }, []);
  const onMove = useCallback<OnMove>((event, viewport) => {
    const start = moveStartRef.current;
    if (!event || !start) return;
    const dx = viewport.x - start.x;
    const dy = viewport.y - start.y;
    if (viewport.zoom !== start.zoom || dx * dx + dy * dy > CLICK_TOLERANCE_SQ) {
      cancel(false);
      subset.current = false;
      userMovedRef.current = true;
    }
  }, [cancel]);

  // React Flow controls, wrapped so every caller (canvas buttons, shell
  // shortcuts, palette) shares the user-moved bookkeeping and reduced motion.
  // An explicit whole-graph fit re-arms automatic fits; framing a node subset
  // (the toolbar's Enter) and a zoom step are user moves, so a later resize
  // does not re-frame the whole graph over them.
  const fit = useCallback((options?: CanvasViewportOptions) => {
    subset.current = options?.nodes !== undefined;
    userMovedRef.current = subset.current;
    requestFit({ padding: 0.2, duration: 0, maxZoom: CANVAS_MAX_ZOOM, ...options });
  }, [requestFit]);
  const zoomInUser = useCallback((options?: CanvasZoomOptions) => {
    cancel();
    subset.current = false;
    userMovedRef.current = true;
    void zoomIn({ duration: motionDuration(options?.duration ?? 0) });
  }, [cancel, zoomIn]);
  const zoomOutUser = useCallback((options?: CanvasZoomOptions) => {
    cancel();
    subset.current = false;
    userMovedRef.current = true;
    void zoomOut({ duration: motionDuration(options?.duration ?? 0) });
  }, [cancel, zoomOut]);

  // Registered for shell shortcuts that live outside this tree.
  const registerCanvasActions = useCanvasActionsStore((s) => s.register);
  const clearCanvasActions = useCanvasActionsStore((s) => s.clear);
  useEffect(() => {
    registerCanvasActions({ fitView: fit, zoomIn: zoomInUser, zoomOut: zoomOutUser });
    return () => clearCanvasActions();
  }, [fit, zoomInUser, zoomOutUser, registerCanvasActions, clearCanvasActions]);

  // The canvas size as laid out now. A frame callback runs before
  // ResizeObserver notifications, so React Flow's stored size is still the
  // pre-inspector width when a selection opens the sidebar in the same
  // commit; reading the wrapper forces layout and is current. The store
  // covers an unlaid-out wrapper (jsdom).
  const canvasSize = useCallback(() => {
    const el = wrapperRef.current;
    if (el && el.clientWidth > 0 && el.clientHeight > 0) {
      return { width: el.clientWidth, height: el.clientHeight };
    }
    const { width, height } = flowStore.getState();
    return { width, height };
  }, [flowStore]);

  // Read the viewport and canvas size imperatively so selection reveal
  // never subscribes the canvas to pan events.
  const panToReveal = useCallback((rect: FlowRect) => {
    const { width, height } = canvasSize();
    if (!(width > 0 && height > 0)) return;
    const next = revealViewport(rect, getViewport(), { width, height });
    if (next) void setViewport(next, { duration: motionDuration(300) });
  }, [canvasSize, getViewport, setViewport]);

  // The canvas is read-only: the graph mirrors the running stack, so a
  // removal from React Flow would only hide an element until the next poll.
  const onNodesChange = useCallback((changes: NodeChange[]) => {
    const kept = changes.filter((change) => change.type !== 'remove');
    if (kept.length === 0) return;
    const store = useStackStore.getState();
    setNodes(applyNodeChanges(kept, store.nodes));
    recordDraggedPositions(kept);
  }, [setNodes, recordDraggedPositions]);

  const onEdgesChange = useCallback((changes: EdgeChange[]) => {
    const kept = changes.filter((change) => change.type !== 'remove');
    if (kept.length === 0) return;
    setEdges(applyEdgeChanges(kept, useStackStore.getState().edges));
  }, [setEdges]);
  // Live theme colors so JS-set edge/grid colors follow [data-theme].
  const colors = useThemeColors();

  // Reset layout when compact cards toggle changes
  const prevCompactRef = useRef(compactCards);
  useEffect(() => {
    if (prevCompactRef.current !== compactCards) {
      prevCompactRef.current = compactCards;
      resetLayout();
    }
  }, [compactCards, resetLayout]);

  // The store subscription relayouts when the scale changes, including while
  // this canvas is unmounted. If it already laid the graph out at this scale
  // and dropped dragged positions, skip the second reset so the view is not
  // fit twice. A change the store did not apply still resets here.
  const { percent: uiScalePercent } = useUiScale();
  const prevScaleRef = useRef(uiScalePercent);
  useEffect(() => {
    if (prevScaleRef.current === uiScalePercent) return;
    prevScaleRef.current = uiScalePercent;
    const { positionsScale, draggedPositions } = useStackStore.getState();
    if (positionsScale === uiScalePercent && draggedPositions.size === 0) return;
    resetLayout();
  }, [uiScalePercent, resetLayout]);

  // Path highlighting for selected agents. In Access Lens, the draft scope
  // override re-lights the canvas live against unsaved edits.
  const highlightState = usePathHighlight(nodes, edges, selectedNodeId, scopeOverride);

  // Key by membership, never by measurements or pin order. Lens grants can
  // reach outside the current scope, so its fit set includes every server.
  const layoutEpoch = useStackStore((s) => s.layoutEpoch);
  const chevronOpen = useStackStore((s) => s.chevronOpen);
  const previousOpen = useRef(chevronOpen);
  const clientSelected = nodes.some(n => n.id === selectedNodeId && n.data.type === 'client');
  const fitKey = useMemo(() => {
    const ids = clientSelected && !lensActive
      ? [...highlightState.highlightedNodeIds] : nodes.map(n => n.id);
    return JSON.stringify(ids.sort());
  }, [nodes, clientSelected, highlightState, lensActive]);
  const fitSetRef = useRef<{ id: string }[]>([]);
  const prevEpochRef = useRef(layoutEpoch);
  useLayoutEffect(() => {
    const opening = chevronOpen && previousOpen.current !== chevronOpen;
    previousOpen.current = chevronOpen;
    if (prevEpochRef.current !== layoutEpoch) {
      prevEpochRef.current = layoutEpoch;
      userMovedRef.current = false;
      subset.current = false;
    }
    const ids = (JSON.parse(fitKey) as string[]).map(id => ({ id }));
    fitSetRef.current = ids;
    if (userMovedRef.current) {
      if (!opening) {
        const job = pending.current;
        if (job?.expansion && !clientSelected && !lensActive && !subset.current &&
            useStackStore.getState().expandedServers.has(job.expansion) &&
            ids.some(n => n.id === job.expansion)) {
          // Retarget the same one-shot, preserving its deadline and manual intent.
          job.ids = new Set(ids.map(n => n.id));
          return;
        }
        return cancel();
      }
      // Protected views retain the minimal band reveal. Ordinary expansion
      // overrides manual framing once without rearming automatic fits.
      if (subset.current || clientSelected || lensActive) {
        const tools = useStackStore.getState().nodes.filter(n => n.data.serverNodeId === chevronOpen.id);
        if (!tools.length) return cancel();
        requestFit({ nodes: [chevronOpen, ...tools], padding: 0.1, maxZoom: getViewport().zoom }, true);
        return;
      }
      requestFit({ nodes: ids }, false, chevronOpen.id);
      return;
    }
    requestFit({ nodes: ids });
  }, [fitKey, layoutEpoch, chevronOpen, clientSelected, lensActive, requestFit, cancel, getViewport]);

  // Re-frame the current fit set when the canvas container's width changes.
  // The detail sidebar is a grid column, so opening, closing, or dragging it
  // resizes the canvas without touching the fit key (node ids and epoch;
  // under Access Lens the key is even byte-identical across client
  // selection), and React Flow never auto-fits on container resize. Gated on
  // width so height-only changes hold the viewport still, and debounced so
  // the sidebar resize handle re-frames once per gesture. The first
  // observation reports the mount-time size and must not re-frame a canvas
  // nobody resized. A user-moved viewport is kept; the flag is read when the
  // debounce fires, since the user may move during the wait.
  useEffect(() => {
    const el = wrapperRef.current;
    if (!el) return;
    let lastWidth = -1;
    const observer = new ResizeObserver((entries) => {
      pending.current?.resume?.();
      const width = entries[0]?.contentRect.width ?? el.clientWidth;
      if (width === lastWidth) return;
      const isInitial = lastWidth === -1;
      lastWidth = width;
      if (isInitial) return;
      window.clearTimeout(resizeTimer.current);
      if (pending.current !== null || fittedWidth.current === width || userMovedRef.current) return;
      resizeTimer.current = window.setTimeout(() => {
        const ids = fitSetRef.current;
        if (ids.length === 0 || userMovedRef.current) return;
        requestFit({ nodes: ids });
      }, 150);
    });
    observer.observe(el);
    return () => {
      window.clearTimeout(resizeTimer.current);
      observer.disconnect();
    };
  }, [requestFit]);

  // Bring a selected node into view at the current zoom. Selection often
  // comes from outside the canvas (palette, toasts, links) for a node the
  // user has panned away from. Deferred one frame so the inspector column has
  // laid out; panToReveal measures the wrapper, not React Flow's stored size,
  // which lags that frame. Before any user move, a selection that
  // also re-keys the fit (a client outside Access Lens) is framed by the
  // fit-key effect alone: two viewport calls in one frame interrupt each
  // other. Previous-value refs, not effect order, decide what changed.
  const prevSelectedRef = useRef(selectedNodeId);
  const prevFitKeyRef = useRef(fitKey);
  useEffect(() => {
    const selectionChanged = prevSelectedRef.current !== selectedNodeId;
    const fitKeyChanged = prevFitKeyRef.current !== fitKey;
    prevSelectedRef.current = selectedNodeId;
    prevFitKeyRef.current = fitKey;
    if (!selectionChanged || !selectedNodeId) return;
    if (!userMovedRef.current && fitKeyChanged) return;
    const id = selectedNodeId;
    const generation = intent.current;
    const raf = requestAnimationFrame(() => {
      if (generation !== intent.current || pending.current !== null) return;
      const node = getNode(id);
      if (!node?.measured?.width || !node.measured.height) return;
      panToReveal({ ...node.position, width: node.measured.width, height: node.measured.height });
    });
    return () => cancelAnimationFrame(raf);
  }, [selectedNodeId, fitKey, getNode, panToReveal]);

  // Dynamic edge options based on toggle
  const defaultEdgeOptions = useMemo(() => ({
    type: edgeStyle,
    style: {
      strokeWidth: 2,
      stroke: colors.border,
    },
  }), [edgeStyle, colors.border]);

  // Node ids the toolbar filter fades: non-matching servers, resources, and
  // clients, plus the tool fan-out of a faded server. Null while inactive so
  // the styling below returns today's arrays untouched.
  const filteredOut = useMemo(() => {
    if (!filter || !isFilterActive(filter)) return null;
    const out = new Set<string>();
    for (const row of buildStackRows(nodes ?? [])) {
      if (!matchesFilter(row, filter)) out.add(row.id);
    }
    for (const node of nodes ?? []) {
      const data = node.data as { type?: string; serverNodeId?: string } | undefined;
      if (
        (data?.type === 'tool' || data?.type === 'tool-overflow') &&
        data.serverNodeId !== undefined &&
        out.has(data.serverNodeId)
      ) {
        out.add(node.id);
      }
    }
    return out;
  }, [nodes, filter]);

  // Apply highlighting classes to nodes based on the selected agent's path.
  const styledNodes = useMemo(() => {
    const list = nodes ?? [];
    if (!highlightState.hasSelection && !filteredOut) return list;
    return list.map((node) => {
      const faded = filteredOut?.has(node.id) ?? false;
      if (!highlightState.hasSelection && !faded) return node;
      return {
        ...node,
        className: cn(
          node.className,
          highlightState.hasSelection &&
            (highlightState.highlightedNodeIds.has(node.id) ? 'highlighted' : 'dimmed'),
          faded && 'filtered-out',
        ),
      };
    });
  }, [nodes, highlightState, filteredOut]);

  // Apply highlighting classes to edges.
  // Uses edges (Agent → Server) are always hidden - we show the path through Gateway instead.
  // Animation is not a default: a selection animates the highlighted path, and
  // otherwise only gateway-to-server edges whose token total rose this poll,
  // capped so a busy fleet cannot march every edge.
  const styledEdges = useMemo(() => {
    const list = applyEdgeThemeColors(edges ?? [], colors);
    const animatedIds = gatedAnimatedIds(
      list,
      highlightState.hasSelection,
      highlightState.highlightedEdgeIds,
      activeServers,
    );
    const styled = list.map((edge) => {
      const edgeData = edge.data as { isUsesEdge?: boolean } | undefined;
      if (edgeData?.isUsesEdge) {
        return { ...edge, className: 'hidden' };
      }
      const isHighlighted = highlightState.hasSelection && highlightState.highlightedEdgeIds.has(edge.id);
      const animated = animatedIds.has(edge.id);
      if (!highlightState.hasSelection) {
        if ((edge.animated === true) === animated) return edge;
        return { ...edge, animated };
      }
      return {
        ...edge,
        animated,
        // Freeze the energy-flow animation while editing in Access Lens so the
        // canvas stays calm and the scope edits are the only thing moving.
        className: cn(
          edge.className,
          isHighlighted ? 'highlighted' : 'dimmed',
          lensActive && 'lens-frozen',
        ),
      };
    });
    if (!filteredOut) return styled;
    return styled.map((edge) =>
      filteredOut.has(edge.source) || filteredOut.has(edge.target)
        ? { ...edge, className: cn(edge.className, 'filtered-out') }
        : edge,
    );
  }, [edges, highlightState, lensActive, activeServers, colors, filteredOut]);

  // Handle node selection. Tool fan-out nodes own their own click handling:
  // each renders an anchored detail popover internally, so a canvas-level click
  // must not select them or open the sidebar. The node already stops
  // propagation; this early return is the belt-and-suspenders guard.
  // Returns whether the node was activated, so Space can preventDefault only then.
  // Keyboard activation asks the inspector to take focus; a mouse click and an
  // Access Lens draft toggle leave focus where it is.
  const activateNode = useCallback((node: ActivatableNode, fromKeyboard: boolean): boolean => {
    const nodeType = node.data?.type;
    if (nodeType === 'tool' || nodeType === 'tool-overflow') return false;
    // In Access Lens, a server-node click grants/revokes it in the draft instead
    // of selecting it. The draft mutates, never the stack (commit gate writes).
    if (lensActive && nodeType === 'mcp-server' && node.data?.name) {
      toggleDraftServer(node.data.name);
      return true;
    }
    // An unsaved inspector tool draft asks before the selection moves;
    // re-selecting the draft's own server passes straight through.
    requestInspectorLeave(
      () => {
        selectNode(node.id);
        setSidebarOpen(true);
        requestInspectorFocus(fromKeyboard ? node.id : null);
      },
      { targetServer: nodeType === 'mcp-server' ? node.data?.name : undefined },
    );
    return true;
  }, [selectNode, setSidebarOpen, requestInspectorFocus, lensActive, toggleDraftServer]);

  const onNodeClick = useCallback((_: MouseEvent, node: ActivatableNode) => {
    activateNode(node, false);
  }, [activateNode]);

  // React Flow's node wrapper handles Enter and Space itself and does not call
  // onNodeClick. Keydown does not reach the custom node component, so the
  // wrapper listener is the keyboard path. Inner buttons, links, and fields
  // keep their own activation. Enter is not preventDefault'd, so React Flow's
  // selection toggle still runs. Space is preventDefault'd only after a node
  // activates, and is not stopPropagation'd: React Flow's window listener still
  // arms pan-on-drag while Space is held.
  const onCanvasKeyDown = useCallback((event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key !== 'Enter' && event.key !== ' ') return;
    const target = event.target;
    if (!(target instanceof Element)) return;
    const wrapper = target.closest('.react-flow__node');
    if (!wrapper) return;
    if (
      target !== wrapper &&
      target.matches('button, a, input, select, textarea, [contenteditable]')
    ) {
      return;
    }
    const id = wrapper.getAttribute('data-id');
    if (!id) return;
    const node = nodes.find((item) => item.id === id);
    if (!node) return;
    const activated = activateNode(node, true);
    if (event.key === ' ' && activated) event.preventDefault();
  }, [nodes, activateNode]);

  // Handle pane click: deselect and close the sidebar. Tool fan-outs stay
  // expanded and the viewport stays where the user left it.
  const onPaneClick = useCallback(() => {
    requestInspectorLeave(() => {
      selectNode(null);
      setSidebarOpen(false);
    });
  }, [selectNode, setSidebarOpen]);

  // No-op connect handler. The canvas does not support drawing connections;
  // per-client access is edited through Access Lens, not by dragging edges.
  const onConnect = useCallback(() => {}, []);

  // Tested on servers and resources, not nodes: a connected gateway always
  // has its own node. setError keeps the last status, so error is checked too.
  const showEmptyState =
    connectionStatus === 'connected' &&
    gatewayInfo !== null &&
    !isLoading &&
    !error &&
    mcpServers.length === 0 &&
    resources.length === 0;
  const edgeStyleLabel = `Switch to ${edgeStyle === 'default' ? 'straight' : 'curved'} edges`;
  const cardStyleLabel = compactCards ? 'Switch to full cards' : 'Switch to compact cards';

  return (
    <div ref={wrapperRef} className="absolute inset-0 canvas-wrapper">
      {/* Film grain overlay */}
      <div className="film-grain" />
      <CanvasBase
        nodes={styledNodes}
        edges={styledEdges}
        nodeTypes={nodeTypes}
        edgeTypes={edgeTypes}
        nodesConnectable={false}
        edgesFocusable={false}
        deleteKeyCode={null}
        onNodesChange={onNodesChange}
        onEdgesChange={onEdgesChange}
        onNodeClick={onNodeClick}
        onKeyDown={onCanvasKeyDown}
        onConnect={onConnect}
        onPaneClick={onPaneClick}
        onMoveStart={onMoveStart}
        onMove={onMove}
        defaultEdgeOptions={defaultEdgeOptions}
        minZoom={0.1}
        maxZoom={CANVAS_MAX_ZOOM}
        backgrounds={[
          {
            variant: BackgroundVariant.Lines,
            gap: 100,
            color: colors.border,
          },
        ]}
      >
        {/* Sub-grid dots fade in above 0.8x. Isolated so this canvas does not
            subscribe to the viewport. */}
        <SubGrid />

        {showEmptyState && <StackEmptyState hasStack={stackName !== ''} />}

        {/* Controls */}
        <Panel position="bottom-left" className="flex gap-1">
          <button
            onClick={() => zoomInUser({ duration: 200 })}
            className="control-button"
            title="Zoom in"
            aria-label="Zoom in"
          >
            <Plus className="w-4 h-4" />
          </button>
          <button
            onClick={() => zoomOutUser({ duration: 200 })}
            className="control-button"
            title="Zoom out"
            aria-label="Zoom out"
          >
            <Minus className="w-4 h-4" />
          </button>
          <button
            onClick={() => fit({ padding: 0.2, duration: 300 })}
            className="control-button"
            title="Fit view"
            aria-label="Fit view"
          >
            <Maximize className="w-4 h-4" />
          </button>
          <button
            onClick={resetLayout}
            className="control-button"
            title="Reset layout"
            aria-label="Reset layout"
          >
            <RotateCcw className="w-4 h-4" />
          </button>
          <button
            onClick={toggleEdgeStyle}
            className="control-button"
            title={edgeStyleLabel}
            aria-label={edgeStyleLabel}
          >
            {edgeStyle === 'default' ? (
              <Minus className="w-4 h-4 rotate-45" />
            ) : (
              <Spline className="w-4 h-4" />
            )}
          </button>
          <button
            onClick={toggleCompactCards}
            className={cn(
              'control-button',
              compactCards && 'ring-1 ring-primary/30'
            )}
            title={cardStyleLabel}
            aria-label={cardStyleLabel}
          >
            {compactCards ? (
              <LayoutGrid className="w-4 h-4" />
            ) : (
              <Rows3 className="w-4 h-4" />
            )}
          </button>
          <OverlaysMenu />
          <CanvasLegend />
        </Panel>
      </CanvasBase>
      {showSpecMode && (
        <>
          <div className="absolute inset-0 pointer-events-none bg-secondary/[0.02] z-raised" />
          <SpecModeOverlay className="absolute inset-0 z-sticky" />
        </>
      )}
    </div>
  );
}
