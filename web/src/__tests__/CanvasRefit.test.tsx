import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, act, fireEvent } from '@testing-library/react';
import type { ReactNode } from 'react';

type Vp = { x: number; y: number; zoom: number };
type MoveHandler = (event: MouseEvent | TouchEvent | null, viewport: Vp) => void;

// The viewport spies must be hoisted so the module mock below can close over
// them. paneClick and move capture the ReactFlow props so tests can click
// blank canvas and drive pan/zoom callbacks; viewport and flowSize are what
// the imperative reads return.
const { fitView, zoomIn, zoomOut, setViewport, getNode, paneClick, move, viewport, flowSize } =
  vi.hoisted(() => ({
    fitView: vi.fn(),
    zoomIn: vi.fn(),
    zoomOut: vi.fn(),
    setViewport: vi.fn(),
    getNode: vi.fn(),
    paneClick: { current: undefined as (() => void) | undefined },
    move: {
      start: undefined as MoveHandler | undefined,
      move: undefined as MoveHandler | undefined,
    },
    viewport: { current: { x: 0, y: 0, zoom: 1 } as Vp },
    flowSize: { current: { width: 1200, height: 800 } },
  }));

// Mock React Flow for every consumer in Canvas's module graph: CanvasBase
// (ReactFlow, Background, BackgroundVariant), Canvas (useReactFlow,
// useStoreApi, useViewport, Panel, applyNodeChanges, applyEdgeChanges), and
// the node components (Handle, Position).
vi.mock('@xyflow/react', async (importOriginal) => {
  const { getViewportForBounds } = await importOriginal<typeof import('@xyflow/react')>();
  const store = { getState: () => flowSize.current };
  const getViewport = () => viewport.current;
  return {
  getViewportForBounds: (...args: Parameters<typeof getViewportForBounds>) => {
    fitView({ bounds: args[0], maxZoom: args[4], padding: args[5] });
    return getViewportForBounds(...args);
  },
  ReactFlow: ({
    nodes,
    children,
    onPaneClick,
    onMoveStart,
    onMove,
  }: {
    nodes: { id: string }[];
    children?: ReactNode;
    onPaneClick?: () => void;
    onMoveStart?: MoveHandler;
    onMove?: MoveHandler;
  }) => {
    paneClick.current = onPaneClick;
    move.start = onMoveStart;
    move.move = onMove;
    return <div data-testid="react-flow">{nodes.map(n => (
      <div key={n.id} data-id={n.id} className="react-flow__node" ref={el => {
        if (!el) return;
        Object.defineProperties(el, {
          offsetWidth: { configurable: true, get: () => placer(n.id)?.width ?? 200 },
          offsetHeight: { configurable: true, get: () => placer(n.id)?.height ?? 60 },
        });
        el.getAnimations = () => [];
      }} />
    ))}{children}</div>;
  },
  Background: () => null,
  BackgroundVariant: { Dots: 'dots', Lines: 'lines', Cross: 'cross' },
  Panel: ({ children }: { children?: ReactNode }) => <div>{children}</div>,
  Handle: () => null,
  Position: { Left: 'left', Right: 'right', Top: 'top', Bottom: 'bottom' },
  useReactFlow: () => ({
    zoomIn,
    zoomOut,
    setViewport,
    getNode,
    getViewport,
  }),
  useStoreApi: () => store,
  useViewport: () => ({ zoom: 1 }),
  applyNodeChanges: (_changes: unknown, nodes: unknown) => nodes,
  applyEdgeChanges: (_changes: unknown, edges: unknown) => edges,
  };
});

import { Canvas } from '../components/graph/Canvas';
import * as geometry from '../lib/graph/fitBounds';
import { unionRect } from '../lib/graph/viewport';
import { useCanvasActionsStore } from '../stores/useCanvasActionsStore';
import { useStackStore } from '../stores/useStackStore';
import { useAccessLensStore } from '../stores/useAccessLensStore';
import { useUIStore } from '../stores/useUIStore';
import { usePinsStore } from '../stores/usePinsStore';
import type { ClientStatus, GatewayStatus, MCPServerStatus } from '../types';

// The refit defers one frame before fitting; run frames synchronously so
// every fit lands inside act(), including the unmount cleanups React runs
// after each test, which is why this cannot be a per-test stub.
globalThis.requestAnimationFrame = ((cb: FrameRequestCallback) => {
  cb(0);
  return 0;
}) as typeof requestAnimationFrame;
globalThis.cancelAnimationFrame = () => {};

// The setup-file ResizeObserver polyfill, restored after tests that install a
// callback-capturing stand-in.
const SetupResizeObserver = globalThis.ResizeObserver;

// Installs a ResizeObserver stand-in whose callback is fired by hand with a
// given content width, and fakes only the debounce timer: faking rAF too
// would defer the fit-key refits into runAllTimers and pollute the resize
// assertions. The afterEach below restores both.
function installCapturingResizeObserver() {
  let cb: ResizeObserverCallback | undefined;
  class CapturingResizeObserver {
    constructor(callback: ResizeObserverCallback) {
      cb = callback;
    }
    observe() {}
    unobserve() {}
    disconnect() {}
  }
  globalThis.ResizeObserver = CapturingResizeObserver as unknown as typeof ResizeObserver;
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  return {
    fire: (width: number) => {
      flowSize.current.width = width;
      cb?.([{ contentRect: { width } } as ResizeObserverEntry], {} as ResizeObserver);
    },
  };
}

function makeServer(name: string, toolCount: number): MCPServerStatus {
  return {
    name,
    transport: 'http',
    initialized: true,
    toolCount,
    tools: Array.from({ length: toolCount }, (_, i) => `${name}-tool-${i}`),
  };
}

function status(servers: MCPServerStatus[]): GatewayStatus {
  return {
    gateway: { name: 'gw', version: '0.0.0' },
    'mcp-servers': servers,
  };
}

const client: ClientStatus = {
  name: 'Claude',
  slug: 'claude',
  detected: true,
  linked: true,
  transport: 'http',
};

type Rect = { x: number; y: number; width: number; height: number };

// Per-test node placement for getNode. A rect without width/height is an
// unmeasured node at that position. Unplaced nodes report their layout
// position with a nominal measurement.
let placer: (id: string) => Partial<Rect> | undefined = () => undefined;

function lookupNode(id: string) {
  const node = useStackStore.getState().nodes.find((n) => n.id === id);
  if (!node) return undefined;
  const rect = placer(id);
  if (!rect) return { ...node, measured: node.measured ?? { width: 200, height: 60 } };
  const measured =
    rect.width !== undefined && rect.height !== undefined
      ? { width: rect.width, height: rect.height }
      : undefined;
  return {
    ...node,
    position: { x: rect.x ?? node.position.x, y: rect.y ?? node.position.y },
    measured,
  };
}

const toolId = (i: number) => `tool-mcp-github-github-tool-${i}`;

// A pane drag: a mousedown records the start viewport, then a mousemove
// shifts it well past click jitter.
function userMove() {
  act(() => {
    move.start?.(new MouseEvent('mousedown'), { x: 0, y: 0, zoom: 1 });
    move.move?.(new MouseEvent('mousemove'), { x: 40, y: 0, zoom: 1 });
  });
}

function deferFrames() {
  const callbacks: FrameRequestCallback[] = [];
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => callbacks.push(callback));
  // Deliver even canceled callbacks to exercise the generation guard.
  const cancel = vi.fn();
  vi.stubGlobal('cancelAnimationFrame', cancel);
  return { cancel, flush: () => act(() => callbacks.splice(0).forEach(cb => cb(0))) };
}

function stubReducedMotion(matches: boolean) {
  window.matchMedia = ((query: string) => ({
    matches: matches && query === '(prefers-reduced-motion: reduce)',
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
  })) as unknown as typeof window.matchMedia;
}

function fittedIds(): string[] {
  return [...(vi.mocked(geometry.measuredBounds).mock.calls.at(-1)?.[3] ?? [])];
}

describe('Canvas auto-refit on tool fan-out', () => {
  beforeEach(() => {
    vi.spyOn(geometry, 'measuredBounds');
    setViewport.mockImplementation(() => ({ then: (done: () => void) => done() }));
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(() => flowSize.current.width);
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockImplementation(() => flowSize.current.height);
    for (const spy of [fitView, zoomIn, zoomOut, setViewport]) spy.mockClear();
    getNode.mockReset();
    getNode.mockImplementation(lookupNode);
    placer = () => undefined;
    viewport.current = { x: 0, y: 0, zoom: 1 };
    flowSize.current = { width: 1200, height: 800 };
    useAccessLensStore.setState({ enabled: false, clientSlug: null });
    useUIStore.setState({ sidebarOpen: false, compactCards: true });
    usePinsStore.setState({ pins: null });
    useStackStore.setState({
      expandedServers: new Set(),
      selectedNodeId: null,
      draggedPositions: new Map(),
      clients: [],
      nodes: [],
      edges: [],
    });
    useStackStore.getState().setGatewayStatus(status([makeServer('github', 3)]));
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    globalThis.ResizeObserver = SetupResizeObserver;
    vi.useRealTimers();
    delete (window as { matchMedia?: unknown }).matchMedia;
  });

  it('registers canvas actions on mount and clears them on unmount', () => {
    const view = render(<Canvas />);
    fitView.mockClear();
    act(() => useCanvasActionsStore.getState().fitView({ padding: 0.2, duration: 300 }));
    expect(fitView).toHaveBeenCalledTimes(1);
    act(() => useCanvasActionsStore.getState().zoomIn({ duration: 200 }));
    expect(zoomIn).toHaveBeenCalledTimes(1);
    act(() => useCanvasActionsStore.getState().zoomOut({ duration: 200 }));
    expect(zoomOut).toHaveBeenCalledTimes(1);

    view.unmount();
    const calls = fitView.mock.calls.length;
    useCanvasActionsStore.getState().fitView();
    useCanvasActionsStore.getState().zoomIn();
    expect(fitView).toHaveBeenCalledTimes(calls);
    expect(zoomIn).toHaveBeenCalledTimes(1);
  });

  it('refits with the fan-out node ids when a server expands with nothing selected', () => {
    render(<Canvas />);
    fitView.mockClear();

    act(() => {
      useStackStore.getState().toggleServerExpanded('mcp-github');
    });

    expect(fitView).toHaveBeenCalled();
    const toolIds = useStackStore
      .getState()
      .nodes.filter((n) => (n.data as { type?: string }).type === 'tool')
      .map((n) => n.id);
    expect(toolIds.length).toBe(3);
    const ids = fittedIds();
    for (const toolId of toolIds) {
      expect(ids).toContain(toolId);
    }
  });

  it('does not refit on a polling refresh with an unchanged node set', () => {
    render(<Canvas />);
    act(() => {
      useStackStore.getState().toggleServerExpanded('mcp-github');
    });
    act(() => {
      useStackStore.getState().selectNode('mcp-github');
    });
    fitView.mockClear();
    setViewport.mockClear();
    const nodesBefore = useStackStore.getState().nodes;

    act(() => {
      useStackStore.getState().setGatewayStatus(status([makeServer('github', 3)]));
    });

    expect(fitView).not.toHaveBeenCalled();
    expect(setViewport).not.toHaveBeenCalled();
    expect(useStackStore.getState().nodes).toBe(nodesBefore);
  });

  it('refits after resetLayout even though the node id set is unchanged', () => {
    render(<Canvas />);
    fitView.mockClear();

    // The reset button and the compact-cards toggle both recompute every
    // position through resetLayout without adding or removing nodes.
    act(() => {
      useStackStore.getState().resetLayout();
    });

    expect(fitView).toHaveBeenCalled();
  });

  it('waits for transition, position, and measured height and coalesces inspector resize', async () => {
    const { fire } = installCapturingResizeObserver();
    const { container } = render(<Canvas />);
    act(() => fire(1200));
    const frames = deferFrames();
    setViewport.mockClear();
    act(() => useUIStore.getState().toggleCompactCards());
    const el = container.querySelector<HTMLElement>('[data-id="mcp-github"]')!;
    el.getAnimations = () => [{ transitionProperty: 'max-height' } as CSSTransition];
    frames.flush();
    expect(setViewport).not.toHaveBeenCalled();
    el.getAnimations = () => [];
    Object.defineProperty(el, 'offsetHeight', { configurable: true, value: 260 });
    act(() => { fire(880); vi.runAllTimers(); });
    frames.flush();
    expect(setViewport).not.toHaveBeenCalled();
    placer = id => id === 'mcp-github' ? { x: 999, width: 200, height: 260 } : undefined;
    frames.flush();
    expect(setViewport).not.toHaveBeenCalled();
    placer = id => id === 'mcp-github' ? { width: 200, height: 260 } : undefined;
    frames.flush();
    act(() => vi.runAllTimers());
    const { getViewportForBounds } = await vi.importActual<typeof import('@xyflow/react')>('@xyflow/react');
    const rects = useStackStore.getState().nodes.map(n => ({
      ...n.position, width: 200, height: n.id === 'mcp-github' ? 260 : 60,
    }));
    expect(setViewport).toHaveBeenCalledTimes(1);
    expect(setViewport.mock.calls[0][0]).toEqual(getViewportForBounds(unionRect(rects)!, 880, 800, 0.1, 1.5, 0.25));
  });

  it('stops polling a mismatched wrapper and permits a later resize fit', () => {
    const { fire } = installCapturingResizeObserver();
    const { container } = render(<Canvas />);
    act(() => fire(1200));
    const frames = deferFrames();
    const debug = vi.spyOn(console, 'debug').mockImplementation(() => {});
    setViewport.mockClear();
    act(() => useStackStore.getState().resetLayout());
    const el = container.querySelector<HTMLElement>('[data-id="mcp-github"]')!;
    Object.defineProperty(el, 'offsetHeight', { configurable: true, value: 260 });
    frames.flush();
    vi.spyOn(performance, 'now').mockReturnValue(performance.now() + 10_000);
    frames.flush();
    const checks = vi.mocked(geometry.measuredBounds).mock.calls.length;
    frames.flush();
    expect(geometry.measuredBounds).toHaveBeenCalledTimes(checks);
    expect(debug).toHaveBeenCalledWith(expect.stringContaining('mcp-github'));
    expect(setViewport).not.toHaveBeenCalled();
    Object.defineProperty(el, 'offsetHeight', { configurable: true, value: 60 });
    act(() => { fire(880); vi.runAllTimers(); });
    frames.flush();
    expect(setViewport).toHaveBeenCalledTimes(1);
  });

  it('applies only the latest mode after rapid reversal without waiting for a resize event', () => {
    render(<Canvas />);
    const frames = deferFrames();
    setViewport.mockClear();
    act(() => useUIStore.getState().toggleCompactCards());
    act(() => useUIStore.getState().toggleCompactCards());
    frames.flush();
    expect(frames.cancel).toHaveBeenCalled();
    expect(setViewport).toHaveBeenCalledTimes(1);
  });

  it('includes a hot-added server in a pending manual expansion exactly once', () => {
    render(<Canvas />);
    userMove();
    const frames = deferFrames();
    setViewport.mockClear();
    act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
    act(() => useStackStore.getState().setGatewayStatus(status([makeServer('github', 3), makeServer('files', 2)])));
    frames.flush();
    expect(setViewport).toHaveBeenCalledTimes(1);
    expect(fittedIds()).toContain('mcp-files');
    expect(fittedIds()).toContain(toolId(0));
    act(() => useStackStore.getState().setGatewayStatus(status([makeServer('github', 3)])));
    frames.flush();
    expect(setViewport).toHaveBeenCalledTimes(1);
  });

  it.each(['collapse', 'pan', 'unmount'])('cancels pending manual expansion on %s', action => {
    const view = render(<Canvas />);
    userMove();
    const frames = deferFrames();
    setViewport.mockClear();
    act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
    if (action === 'collapse') act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
    if (action === 'pan') userMove();
    if (action === 'unmount') view.unmount();
    frames.flush();
    expect(frames.cancel).toHaveBeenCalled();
    expect(setViewport).not.toHaveBeenCalled();
  });

  it('does not mistake restored expansion or changed same-ID status for a chevron', () => {
    render(<Canvas />);
    setViewport.mockClear();
    act(() => useStackStore.getState().setGatewayStatus(status([{ ...makeServer('github', 3), healthy: false }])));
    act(() => {
      usePinsStore.getState().setPins({ github: {
        server_hash: 'h', pinned_at: '', last_verified_at: '', tool_count: 3, tools: {}, status: 'drift',
      } });
      useStackStore.getState().refreshNodesAndEdges();
    });
    expect(useStackStore.getState().nodes.find(n => n.id === 'mcp-github')?.data.pinStatus).toBe('drift');
    userMove();
    act(() => useStackStore.getState().expandServer('mcp-github'));
    expect(setViewport).not.toHaveBeenCalled();
  });

  it('includes earlier bands, overflow, and the lower route in a manual one-shot fit', () => {
    useStackStore.getState().setGatewayStatus({
      ...status([makeServer('github', 12), makeServer('files', 2)]),
      resources: [{ name: 'db', image: 'postgres', status: 'running' }],
    });
    render(<Canvas />);
    act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
    userMove();
    setViewport.mockClear();
    act(() => useStackStore.getState().toggleServerExpanded('mcp-files'));
    expect(setViewport).toHaveBeenCalledTimes(1);
    expect(fittedIds()).toEqual(expect.arrayContaining(['resource-db', 'tool-overflow-mcp-github', 'tool-mcp-files-files-tool-0']));
    const { bounds } = fitView.mock.calls.at(-1)![0];
    for (const edge of useStackStore.getState().edges) {
      const route = edge.data?.route as { busY: number } | undefined;
      if (route) expect(bounds.y + bounds.height).toBeGreaterThanOrEqual(route.busY + 8);
    }
  });

  it('refits on expansion during Access Lens editing, but not on scope toggles', () => {
    useStackStore.setState({ selectedNodeId: 'client-claude' });
    useAccessLensStore.setState({ enabled: true, clientSlug: 'claude' });
    try {
      render(<Canvas />);
      fitView.mockClear();

      // A draft grant/revoke changes highlighting only; the canvas holds still.
      act(() => {
        useAccessLensStore.getState().toggleServer('github');
      });
      expect(fitView).not.toHaveBeenCalled();

      // Expanding a server changes the node set; the fan-out must come into frame.
      act(() => {
        useStackStore.getState().toggleServerExpanded('mcp-github');
      });
      expect(fitView).toHaveBeenCalled();
    } finally {
      useAccessLensStore.setState({ enabled: false, clientSlug: null });
    }
  });

  it('refits with the current fit set when the canvas width changes', () => {
    // The detail sidebar is a grid column: opening it narrows the canvas
    // without changing node ids, so the resize observer is the only trigger.
    const { fire } = installCapturingResizeObserver();

    render(<Canvas />);
    act(() => {
      useStackStore.getState().toggleServerExpanded('mcp-github');
    });
    fitView.mockClear();

    // The first callback after observe() reports the mount-time size; it must
    // not re-frame a canvas nobody resized.
    act(() => {
      fire(1200);
      vi.runAllTimers();
    });
    expect(fitView).not.toHaveBeenCalled();

    act(() => {
      fire(880);
      vi.runAllTimers();
    });
    expect(fitView).toHaveBeenCalledTimes(1);
    // The re-frame targets the current fit set, fan-out nodes included.
    expect(fittedIds().some((id) => id.includes('tool'))).toBe(true);
  });

  it('ignores height-only resizes and debounces width bursts into one refit', () => {
    const { fire } = installCapturingResizeObserver();

    render(<Canvas />);
    fitView.mockClear();

    // A repeat of the same width is a height-only change (window snapping,
    // devtools); the viewport must hold still.
    act(() => {
      fire(1200);
      fire(1200);
      vi.runAllTimers();
    });
    expect(fitView).not.toHaveBeenCalled();

    // Dragging the sidebar resize handle streams widths; only the settled
    // size re-frames.
    act(() => {
      for (const width of [1100, 1000, 940, 880]) fire(width);
      vi.runAllTimers();
    });
    expect(fitView).toHaveBeenCalledTimes(1);
  });

  it('deselects and closes the inspector on a pane click, keeping fan-outs and the viewport', () => {
    render(<Canvas />);
    act(() => {
      useStackStore.getState().toggleServerExpanded('mcp-github');
      useStackStore.getState().selectNode('mcp-github');
      useUIStore.getState().setSidebarOpen(true);
    });
    expect(useStackStore.getState().expandedServers.size).toBe(1);
    fitView.mockClear();
    setViewport.mockClear();

    act(() => {
      paneClick.current?.();
    });

    expect(useStackStore.getState().expandedServers.size).toBe(1);
    expect(
      useStackStore.getState().nodes.some((n) => (n.data as { type?: string }).type === 'tool'),
    ).toBe(true);
    expect(useStackStore.getState().selectedNodeId).toBeNull();
    expect(useUIStore.getState().sidebarOpen).toBe(false);
    expect(fitView).not.toHaveBeenCalled();
    expect(setViewport).not.toHaveBeenCalled();
  });

  it('refits without the tool ids after collapsing', () => {
    render(<Canvas />);
    act(() => {
      useStackStore.getState().toggleServerExpanded('mcp-github');
    });
    fitView.mockClear();

    act(() => {
      useStackStore.getState().toggleServerExpanded('mcp-github');
    });

    expect(fitView).toHaveBeenCalled();
    const ids = fittedIds();
    expect(ids.length).toBeGreaterThan(0);
    expect(ids.some((id) => id.includes('tool'))).toBe(false);
  });

  describe('after the user moves the viewport', () => {
    it('fits once on explicit expansion and guards subsequent passive changes', () => {
      const { fire } = installCapturingResizeObserver();
      useStackStore.getState().setClients([client]);
      render(<Canvas />);
      act(() => {
        fire(1200);
        vi.runAllTimers();
      });
      userMove();
      fitView.mockClear();

      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(fitView).toHaveBeenCalledTimes(1);
      expect(fittedIds()).toContain('client-claude');
      fitView.mockClear();
      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      act(() => {
        useStackStore
          .getState()
          .setGatewayStatus(status([makeServer('github', 3), makeServer('files', 2)]));
      });
      act(() => useStackStore.getState().selectNode('client-claude'));
      act(() => {
        fire(880);
        vi.runAllTimers();
      });

      expect(fitView).not.toHaveBeenCalled();
    });

    it('treats a zoom-only wheel change as a user move', () => {
      const { fire } = installCapturingResizeObserver();
      render(<Canvas />);
      act(() => fire(1200));
      act(() => {
        move.start?.(new WheelEvent('wheel'), { x: 0, y: 0, zoom: 1 });
        move.move?.(new WheelEvent('wheel'), { x: 0, y: 0, zoom: 1.4 });
      });
      fitView.mockClear();

      act(() => { fire(880); vi.runAllTimers(); });
      expect(fitView).not.toHaveBeenCalled();
    });

    it('checks the flag when the resize debounce fires, not only when it is scheduled', () => {
      const { fire } = installCapturingResizeObserver();
      render(<Canvas />);
      act(() => fire(1200));
      fitView.mockClear();

      act(() => fire(880));
      userMove();
      act(() => vi.runAllTimers());
      expect(fitView).not.toHaveBeenCalled();
    });

    it('counts the Zoom in and Zoom out actions as user moves', () => {
      const { fire } = installCapturingResizeObserver();
      const view = render(<Canvas />);
      act(() => fire(1200));
      act(() => useCanvasActionsStore.getState().zoomIn({ duration: 200 }));
      expect(zoomIn).toHaveBeenCalledTimes(1);
      fitView.mockClear();
      act(() => { fire(880); vi.runAllTimers(); });
      expect(fitView).not.toHaveBeenCalled();
      view.unmount();

      // A remount starts with automatic fits armed; the canvas button is a
      // user move too.
      const { getByRole } = render(<Canvas />);
      act(() => fire(880));
      fireEvent.click(getByRole('button', { name: 'Zoom out' }));
      expect(zoomOut).toHaveBeenCalledTimes(1);
      fitView.mockClear();
      act(() => { fire(1200); vi.runAllTimers(); });
      expect(fitView).not.toHaveBeenCalled();
    });

    it('re-arms automatic fits on an explicit fit', () => {
      render(<Canvas />);
      userMove();
      fitView.mockClear();

      act(() => useCanvasActionsStore.getState().fitView({ padding: 0.2, duration: 300 }));
      expect(fitView).toHaveBeenCalledTimes(1);
      expect(fitView.mock.calls[0][0]).toMatchObject({ padding: 0.2 });
      expect(fittedIds()).toEqual(['gateway', 'mcp-github']);

      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(fitView).toHaveBeenCalledTimes(2);
      expect(fittedIds()).toContain(toolId(0));
    });

    it('keeps a subset fit in place when the canvas width changes', () => {
      const { fire } = installCapturingResizeObserver();
      render(<Canvas />);
      act(() => fire(1200));
      fitView.mockClear();

      act(() => useCanvasActionsStore.getState().fitView({ nodes: [{ id: 'mcp-github' }], duration: 300 }));
      expect(fitView).toHaveBeenCalledTimes(1);

      // Opening the inspector narrows the canvas; the framed matches stay.
      act(() => {
        fire(880);
        vi.runAllTimers();
      });
      expect(fitView).toHaveBeenCalledTimes(1);
    });

    it('re-arms automatic fits from the Fit view button', () => {
      const { getByRole } = render(<Canvas />);
      userMove();
      fitView.mockClear();

      fireEvent.click(getByRole('button', { name: 'Fit view' }));
      expect(fitView).toHaveBeenCalledTimes(1);
      expect(fitView).toHaveBeenLastCalledWith(expect.objectContaining({ maxZoom: 2, padding: 0.2 }));
      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(fitView).toHaveBeenCalledTimes(2);
      expect(fitView).toHaveBeenLastCalledWith(expect.objectContaining({ maxZoom: 1.5, padding: 0.25 }));
    });

    it('re-arms automatic fits on resetLayout', () => {
      render(<Canvas />);
      userMove();
      fitView.mockClear();

      act(() => useStackStore.getState().resetLayout());
      expect(fitView).toHaveBeenCalledTimes(1);

      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(fitView).toHaveBeenCalledTimes(2);
      expect(fittedIds()).toContain(toolId(0));
    });

    it.each([400, 1100, 1700])('fits the complete graph for a manual viewport with tools at %i', async x => {
      const { getViewportForBounds } = await vi.importActual<typeof import('@xyflow/react')>('@xyflow/react');
      useStackStore.setState({ draggedPositions: new Map([0, 1, 2].map(i => [toolId(i), { x, y: 100 + i * 60 }])) });
      useStackStore.getState().setClients([client]);
      render(<Canvas />);
      userMove();
      setViewport.mockClear();
      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      const nodes = useStackStore.getState().nodes;
      expect(fittedIds().sort()).toEqual(nodes.map(n => n.id).sort());
      const bounds = unionRect(nodes.map(n => ({ ...n.position, width: 200, height: 60 })))!;
      expect(setViewport).toHaveBeenCalledTimes(1);
      expect(setViewport.mock.calls[0][0]).toEqual(getViewportForBounds(bounds, 1200, 800, 0.1, 1.5, 0.25));
    });

    it('keeps a visible band still after Enter, then releases subset intent on pan', () => {
      useStackStore.setState({ draggedPositions: new Map([0, 1, 2].map(i => [toolId(i), { x: 400, y: 100 + i * 60 }])) });
      render(<Canvas />);
      act(() => useCanvasActionsStore.getState().fitView({ nodes: [{ id: 'mcp-github' }] }));
      fitView.mockClear();
      setViewport.mockClear();

      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(fitView).not.toHaveBeenCalled();
      expect(setViewport).not.toHaveBeenCalled();
      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      placer = () => undefined;
      userMove();
      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(fittedIds()).toContain('gateway');
      expect(setViewport).toHaveBeenCalledTimes(1);
    });

    it('waits for measurements before panning to reveal a protected band', () => {
      const draggedPositions = new Map([0, 1, 2].map(i => [toolId(i), { x: 1100, y: 100 + i * 60 }]));
      draggedPositions.set('mcp-github', { x: 700, y: 100 });
      useStackStore.setState({ draggedPositions });
      render(<Canvas />);
      act(() => useCanvasActionsStore.getState().fitView({ nodes: [{ id: 'mcp-github' }] }));
      const frames = deferFrames();
      // Tools are unmeasured on the frame they mount; their right edge at
      // x = 1100 + TOOL_WIDTH crosses the 1200 px canvas.
      placer = (id) => {
        if (id === 'mcp-github') return { x: 700, y: 100, width: 200, height: 60 };
        if (id.startsWith('tool-')) return { x: 1100, y: 100 + 40 * Number(id.at(-1)) };
        return undefined;
      };
      fitView.mockClear();
      setViewport.mockClear();

      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      frames.flush();
      expect(setViewport).not.toHaveBeenCalled();
      placer = () => undefined;
      frames.flush();
      expect(fitView).not.toHaveBeenCalled();
      expect(setViewport).toHaveBeenCalledTimes(1);
      const [next] = setViewport.mock.calls[0] as [Vp];
      expect(next.zoom).toBe(1);
      expect(next.x).toBe(-124);
      expect(next.y).toBe(0);

      // Collapsing moves nothing.
      setViewport.mockClear();
      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(setViewport).not.toHaveBeenCalled();
      expect(fitView).not.toHaveBeenCalled();
    });

    it('frames only the server band, capped at the current zoom, when it cannot fit', () => {
      viewport.current = { x: 0, y: 0, zoom: 1.2 };
      useStackStore.setState({ draggedPositions: new Map([[toolId(2), { x: 2400, y: 100 }]]) });
      render(<Canvas />);
      act(() => useCanvasActionsStore.getState().fitView({ nodes: [{ id: 'mcp-github' }] }));
      fitView.mockClear();
      setViewport.mockClear();

      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(setViewport).toHaveBeenCalledTimes(1);
      expect(fitView).toHaveBeenCalledTimes(1);
      expect(fitView.mock.calls[0][0]).toMatchObject({ maxZoom: 1.2 });
      expect(fittedIds().sort()).toEqual(['mcp-github', toolId(0), toolId(1), toolId(2)].sort());
    });
  });

  describe('motions that are not user moves', () => {
    it('keeps automatic fits armed after a blank-pane click', () => {
      const { fire } = installCapturingResizeObserver();
      render(<Canvas />);
      act(() => fire(1200));
      fitView.mockClear();

      act(() => {
        move.start?.(new MouseEvent('mousedown'), { x: 0, y: 0, zoom: 1 });
        paneClick.current?.();
      });
      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(fittedIds()).toContain(toolId(0));

      fitView.mockClear();
      act(() => {
        useStackStore
          .getState()
          .setGatewayStatus(status([makeServer('github', 3), makeServer('files', 2)]));
      });
      expect(fittedIds()).toContain('mcp-files');

      fitView.mockClear();
      act(() => {
        fire(880);
        vi.runAllTimers();
      });
      expect(fitView).toHaveBeenCalledTimes(1);
    });

    it('tolerates 1 px of click jitter', () => {
      render(<Canvas />);
      act(() => {
        move.start?.(new MouseEvent('mousedown'), { x: 0, y: 0, zoom: 1 });
        move.move?.(new MouseEvent('mousemove'), { x: 1, y: 0, zoom: 1 });
        paneClick.current?.();
      });
      fitView.mockClear();

      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(fittedIds()).toContain(toolId(0));
    });

    it('ignores programmatic moves reported with a null event', () => {
      render(<Canvas />);
      act(() => {
        move.start?.(null, { x: 0, y: 0, zoom: 1 });
        move.move?.(null, { x: 200, y: 0, zoom: 0.5 });
      });
      fitView.mockClear();
      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(fittedIds()).toContain(toolId(0));
    });

    it('ignores a null-event move after a blank click started a gesture', () => {
      render(<Canvas />);
      act(() => {
        move.start?.(new MouseEvent('mousedown'), { x: 0, y: 0, zoom: 1 });
        move.move?.(null, { x: 300, y: 50, zoom: 0.6 });
      });
      fitView.mockClear();
      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(fittedIds()).toContain(toolId(0));
    });

    it('drops the recorded start when a programmatic move begins', () => {
      render(<Canvas />);
      act(() => {
        move.start?.(new MouseEvent('mousedown'), { x: 0, y: 0, zoom: 1 });
        move.start?.(null, { x: 0, y: 0, zoom: 1 });
        move.move?.(new MouseEvent('mousemove'), { x: 300, y: 0, zoom: 1 });
      });
      fitView.mockClear();
      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(fittedIds()).toContain(toolId(0));
    });
  });

  describe('selection reveal', () => {
    it('pans an off-screen selected node into view at the current zoom', () => {
      render(<Canvas />);
      placer = (id) => (id === 'mcp-github' ? { x: 1500, y: 300, width: 200, height: 60 } : undefined);
      setViewport.mockClear();
      fitView.mockClear();

      act(() => useStackStore.getState().selectNode('mcp-github'));
      expect(fitView).not.toHaveBeenCalled();
      expect(setViewport).toHaveBeenCalledTimes(1);
      const [next] = setViewport.mock.calls[0] as [Vp];
      expect(next.zoom).toBe(1);
      expect(next.x).toBe(1200 - 24 - 1700);
      expect(next.y).toBe(0);
    });

    it('measures the laid-out canvas, not the stale stored width, when the inspector opens', () => {
      // React Flow's store still reports the pre-inspector 1200 px while the
      // wrapper has already narrowed to 880 px in the selecting commit.
      const width = vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(
        function (this: HTMLElement) {
          return this.classList.contains('canvas-wrapper') ? 880 : 0;
        },
      );
      const height = vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockImplementation(
        function (this: HTMLElement) {
          return this.classList.contains('canvas-wrapper') ? 800 : 0;
        },
      );
      try {
        flowSize.current.width = 880;
        render(<Canvas />);
        flowSize.current.width = 1200;
        placer = (id) => (id === 'mcp-github' ? { x: 900, y: 300, width: 200, height: 60 } : undefined);
        setViewport.mockClear();
        userMove();
        fitView.mockClear();

        act(() => {
          useStackStore.getState().selectNode('mcp-github');
          useUIStore.setState({ sidebarOpen: true });
        });
        expect(fitView).not.toHaveBeenCalled();
        expect(setViewport).toHaveBeenCalledTimes(1);
        const [next] = setViewport.mock.calls[0] as [Vp];
        expect(next).toEqual({ x: 880 - 24 - 1100, y: 0, zoom: 1 });
      } finally {
        width.mockRestore();
        height.mockRestore();
      }
    });

    it('leaves a fully visible selected node alone', () => {
      render(<Canvas />);
      placer = (id) => (id === 'mcp-github' ? { x: 300, y: 300, width: 200, height: 60 } : undefined);
      setViewport.mockClear();
      fitView.mockClear();

      act(() => useStackStore.getState().selectNode('mcp-github'));
      expect(setViewport).not.toHaveBeenCalled();
      expect(fitView).not.toHaveBeenCalled();
    });

    it('yields to the subgraph fit when a client selection re-keys it', () => {
      // A resource sits outside the client's reach, so its subgraph differs
      // from the whole graph and the selection re-keys the fit.
      useStackStore.getState().setGatewayStatus({
        ...status([makeServer('github', 3)]),
        resources: [{ name: 'db', image: 'postgres', status: 'running' }],
      });
      useStackStore.getState().setClients([client]);
      render(<Canvas />);
      setViewport.mockClear();
      fitView.mockClear();

      act(() => useStackStore.getState().selectNode('client-claude'));
      expect(setViewport).toHaveBeenCalledTimes(1);
      expect(fitView).toHaveBeenCalledTimes(1);
      expect(fittedIds()).toContain('client-claude');
      expect(fittedIds()).not.toContain('resource-db');
      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(fittedIds()).toContain(toolId(0));
      expect(fittedIds()).not.toContain('resource-db');
    });

    it('reveals a client selection after a user move instead of fitting', () => {
      useStackStore.getState().setClients([client]);
      render(<Canvas />);
      placer = (id) => (id === 'client-claude' ? { x: -900, y: 300, width: 200, height: 60 } : undefined);
      setViewport.mockClear();
      userMove();
      fitView.mockClear();

      act(() => useStackStore.getState().selectNode('client-claude'));
      expect(fitView).not.toHaveBeenCalled();
      expect(setViewport).toHaveBeenCalledTimes(1);
      const [next] = setViewport.mock.calls[0] as [Vp];
      expect(next).toEqual({ x: 924, y: 0, zoom: 1 });
    });
  });

  describe('reduced motion', () => {
    it('passes duration 0 to every canvas viewport call', () => {
      stubReducedMotion(true);
      render(<Canvas />);
      fitView.mockClear();

      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(setViewport.mock.calls.at(-1)?.[1]).toEqual({ duration: 0 });
      // Shell shortcuts and the palette pass these option objects. These
      // wrappers are the reduced-motion gate for both.
      act(() => useCanvasActionsStore.getState().fitView({ padding: 0.2, duration: 300 }));
      expect(setViewport.mock.calls.at(-1)?.[1]).toEqual({ duration: 0 });
      act(() => useCanvasActionsStore.getState().zoomIn({ duration: 200 }));
      expect(zoomIn).toHaveBeenLastCalledWith({ duration: 0 });
      act(() => useCanvasActionsStore.getState().zoomOut({ duration: 200 }));
      expect(zoomOut).toHaveBeenLastCalledWith({ duration: 0 });
      placer = (id) => (id === 'mcp-github' ? { x: 1500, y: 300, width: 200, height: 60 } : undefined);
      act(() => useStackStore.getState().selectNode('mcp-github'));
      expect(setViewport.mock.calls.at(-1)?.[1]).toEqual({ duration: 0 });
    });

    it('keeps the current durations without the preference', () => {
      stubReducedMotion(false);
      render(<Canvas />);
      fitView.mockClear();

      act(() => useStackStore.getState().toggleServerExpanded('mcp-github'));
      expect(setViewport.mock.calls.at(-1)?.[1]).toEqual({ duration: 400 });
      act(() => useCanvasActionsStore.getState().fitView({ padding: 0.2, duration: 300 }));
      expect(setViewport.mock.calls.at(-1)?.[1]).toEqual({ duration: 300 });
      act(() => useCanvasActionsStore.getState().zoomIn({ duration: 200 }));
      expect(zoomIn).toHaveBeenLastCalledWith({ duration: 200 });
      act(() => useCanvasActionsStore.getState().zoomOut({ duration: 200 }));
      expect(zoomOut).toHaveBeenLastCalledWith({ duration: 200 });
    });
  });
});
