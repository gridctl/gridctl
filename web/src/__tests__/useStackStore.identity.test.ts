import { describe, it, expect, beforeEach } from 'vitest';
import { useStackStore } from '../stores/useStackStore';
import { usePinsStore } from '../stores/usePinsStore';
import { useUIStore } from '../stores/useUIStore';
import type { ClientStatus, GatewayStatus, MCPServerStatus, TokenUsage } from '../types';
import type { ServerPins } from '../lib/api';

function makeServer(name: string, overrides: Partial<MCPServerStatus> = {}): MCPServerStatus {
  return {
    name,
    transport: 'http',
    initialized: true,
    healthy: true,
    toolCount: 1,
    tools: [`${name}-tool-0`],
    ...overrides,
  };
}

function status(servers: MCPServerStatus[], tokenUsage?: TokenUsage): GatewayStatus {
  return {
    gateway: { name: 'gw', version: '0.0.0' },
    'mcp-servers': servers,
    token_usage: tokenUsage,
  };
}

function usage(totals: Record<string, number>): TokenUsage {
  const per_server: TokenUsage['per_server'] = {};
  for (const [name, total] of Object.entries(totals)) {
    per_server[name] = { input_tokens: total, output_tokens: 0, total_tokens: total };
  }
  return {
    session: { input_tokens: 0, output_tokens: 0, total_tokens: 0 },
    per_server,
    format_savings: { original_tokens: 0, formatted_tokens: 0, saved_tokens: 0, savings_percent: 0 },
  };
}

function pin(pinStatus: ServerPins['status'], toolCount: number): ServerPins {
  return {
    server_hash: 'abc',
    pinned_at: '2026-01-01T00:00:00Z',
    last_verified_at: '2026-01-01T00:00:00Z',
    tool_count: toolCount,
    status: pinStatus,
    tools: {},
  };
}

const linked: ClientStatus = {
  name: 'Claude',
  slug: 'claude',
  detected: true,
  linked: true,
  transport: 'http',
};

describe('useStackStore graph identity', () => {
  beforeEach(() => {
    useStackStore.setState({
      nodes: [],
      edges: [],
      draggedPositions: new Map(),
      expandedServers: new Set(),
      clients: [],
      gatewayInfo: null,
      mcpServers: [],
      selectedNodeId: null,
      activeServers: new Set(),
      tokenTotalsLastSeen: {},
    });
    usePinsStore.setState({ pins: null });
  });

  it('keeps the drifted node across identical polls without a hold', () => {
    usePinsStore.setState({ pins: { github: pin('drift', 1) } });
    const payload = status([makeServer('github')]);
    useStackStore.getState().setGatewayStatus(payload);
    const first = useStackStore.getState().nodes.find((node) => node.id === 'mcp-github');
    expect(first?.data.pinStatus).toBe('drift');
    useStackStore.getState().setGatewayStatus(payload);
    expect(useStackStore.getState().nodes.find((node) => node.id === 'mcp-github')).toBe(first);
  });

  it('keeps node and edge references across an identical poll', () => {
    const payload = status([makeServer('github'), makeServer('jira')]);
    useStackStore.getState().setGatewayStatus(payload);
    const firstNodes = useStackStore.getState().nodes;
    const firstEdges = useStackStore.getState().edges;

    useStackStore.getState().setGatewayStatus(JSON.parse(JSON.stringify(payload)) as GatewayStatus);

    expect(useStackStore.getState().nodes).toBe(firstNodes);
    expect(useStackStore.getState().edges).toBe(firstEdges);
    for (const node of useStackStore.getState().nodes) {
      expect(node).toBe(firstNodes.find((item) => item.id === node.id));
    }
  });

  it('replaces only the server whose health changed', () => {
    useStackStore.getState().setGatewayStatus(status([makeServer('github'), makeServer('jira')]));
    const before = useStackStore.getState().nodes;

    useStackStore.getState().setGatewayStatus(status([
      makeServer('github', { healthy: false }),
      makeServer('jira'),
    ]));
    const after = useStackStore.getState().nodes;

    expect(after.find((node) => node.id === 'mcp-github')).not.toBe(before.find((node) => node.id === 'mcp-github'));
    expect(after.find((node) => node.id === 'mcp-jira')).toBe(before.find((node) => node.id === 'mcp-jira'));
    expect(after.find((node) => node.id === 'gateway')).toBe(before.find((node) => node.id === 'gateway'));
  });

  it('reuses expanded fan-out nodes across an identical poll', () => {
    const tools = Array.from({ length: 12 }, (_, index) => `github-tool-${index}`);
    const payload = status([makeServer('github', { toolCount: tools.length, tools })]);
    useStackStore.getState().setGatewayStatus(payload);
    useStackStore.getState().toggleServerExpanded('mcp-github');
    const firstNodes = useStackStore.getState().nodes;
    const firstEdges = useStackStore.getState().edges;
    const toolNodes = firstNodes.filter((node) => node.id.startsWith('tool-mcp-github'));
    expect(toolNodes.length).toBeGreaterThan(0);
    expect(firstNodes.some((node) => node.id === 'tool-overflow-mcp-github')).toBe(true);

    useStackStore.getState().setGatewayStatus(JSON.parse(JSON.stringify(payload)) as GatewayStatus);

    expect(useStackStore.getState().nodes).toBe(firstNodes);
    expect(useStackStore.getState().edges).toBe(firstEdges);
    for (const node of toolNodes) {
      expect(useStackStore.getState().nodes.find((item) => item.id === node.id)).toBe(node);
    }
  });

  it('clears React Flow selected flags when the store selection is cleared', () => {
    useStackStore.getState().setGatewayStatus(status([makeServer('github'), makeServer('jira')]));
    useStackStore.getState().setNodes(
      useStackStore.getState().nodes.map((node) => (
        node.id === 'mcp-github' ? { ...node, selected: true } : node
      )),
    );
    expect(useStackStore.getState().nodes.find((node) => node.id === 'mcp-github')?.selected).toBe(true);

    useStackStore.getState().selectNode(null);

    expect(useStackStore.getState().selectedNodeId).toBeNull();
    expect(useStackStore.getState().nodes.some((node) => node.selected)).toBe(false);
    expect(useStackStore.getState().nodes.find((node) => node.id === 'mcp-jira')?.selected).not.toBe(true);
  });

  it('moves the React Flow selected flag on a programmatic selection', () => {
    useStackStore.getState().setGatewayStatus(status([makeServer('a'), makeServer('b')]));
    useStackStore.getState().setNodes(
      useStackStore.getState().nodes.map((node) => (
        node.id === 'mcp-a' ? { ...node, selected: true } : node
      )),
    );
    const before = useStackStore.getState().nodes;

    useStackStore.getState().selectNode('mcp-b');

    const after = useStackStore.getState().nodes;
    expect(useStackStore.getState().selectedNodeId).toBe('mcp-b');
    expect(after.find((node) => node.id === 'mcp-b')?.selected).toBe(true);
    expect(after.find((node) => node.id === 'mcp-a')?.selected).toBe(false);
    expect(after.filter((node) => node.selected).map((node) => node.id)).toEqual(['mcp-b']);
    // Nodes whose flag did not change keep their identity.
    expect(after.find((node) => node.id === 'gateway')).toBe(before.find((node) => node.id === 'gateway'));
  });

  it('writes no new nodes array when the selected flags already match', () => {
    useStackStore.getState().setGatewayStatus(status([makeServer('a'), makeServer('b')]));
    useStackStore.getState().selectNode('mcp-b');
    const nodes = useStackStore.getState().nodes;

    useStackStore.getState().selectNode('mcp-b');
    expect(useStackStore.getState().nodes).toBe(nodes);

    // React Flow flagging the clicked node first leaves nothing for selectNode to write.
    useStackStore.getState().setNodes(
      useStackStore.getState().nodes.map((node) => (
        node.id === 'mcp-a' ? { ...node, selected: true } : node.id === 'mcp-b' ? { ...node, selected: false } : node
      )),
    );
    const flagged = useStackStore.getState().nodes;
    useStackStore.getState().selectNode('mcp-a');
    expect(useStackStore.getState().nodes).toBe(flagged);
    expect(useStackStore.getState().selectedNodeId).toBe('mcp-a');
  });

  it('clears other flags and records an id that matches no node', () => {
    useStackStore.getState().setGatewayStatus(status([makeServer('a')]));
    useStackStore.getState().selectNode('mcp-a');

    useStackStore.getState().selectNode('missing');

    expect(useStackStore.getState().selectedNodeId).toBe('missing');
    expect(useStackStore.getState().nodes.some((node) => node.selected)).toBe(false);
  });

  it('writes no new nodes array when clearing an unflagged selection', () => {
    useStackStore.getState().setGatewayStatus(status([makeServer('a')]));
    useStackStore.setState({ selectedNodeId: 'mcp-a' });
    const nodes = useStackStore.getState().nodes;

    useStackStore.getState().selectNode(null);

    expect(useStackStore.getState().selectedNodeId).toBeNull();
    expect(useStackStore.getState().nodes).toBe(nodes);
  });

  it('keeps sibling client slots after a drag on the next poll', () => {
    const clients: ClientStatus[] = [
      { ...linked, name: 'Alpha', slug: 'alpha' },
      { ...linked, name: 'Beta', slug: 'beta' },
      { ...linked, name: 'Gamma', slug: 'gamma' },
    ];
    useStackStore.getState().setGatewayStatus(status([makeServer('github')]));
    useStackStore.getState().setClients(clients);
    const before = useStackStore.getState().nodes;
    const first = before.find((node) => node.id === 'client-alpha');
    const middle = before.find((node) => node.id === 'client-beta');
    const third = before.find((node) => node.id === 'client-gamma');
    expect(first).toBeDefined();
    expect(middle).toBeDefined();
    expect(third).toBeDefined();

    const dragged = { x: middle!.position.x + 30, y: middle!.position.y + 40 };
    useStackStore.getState().setNodes(
      before.map((node) => (
        node.id === 'client-beta' ? { ...node, position: dragged } : node
      )),
    );
    useStackStore.getState().recordDraggedPositions([{
      id: 'client-beta',
      type: 'position',
      position: dragged,
      dragging: false,
    }]);
    useStackStore.getState().setGatewayStatus(status([makeServer('github')]));

    const after = useStackStore.getState().nodes;
    expect(after.find((node) => node.id === 'client-alpha')?.position).toEqual(first!.position);
    expect(after.find((node) => node.id === 'client-gamma')?.position).toEqual(third!.position);
    expect(after.find((node) => node.id === 'client-beta')?.position).toEqual(dragged);
  });

  it('keeps a dragged position across the next poll', () => {
    useStackStore.getState().setGatewayStatus(status([makeServer('github')]));
    useStackStore.getState().setNodes(
      useStackStore.getState().nodes.map((node) => (
        node.id === 'mcp-github' ? { ...node, position: { x: 400, y: 250 } } : node
      )),
    );
    useStackStore.getState().recordDraggedPositions([{
      id: 'mcp-github',
      type: 'position',
      position: { x: 400, y: 250 },
      dragging: false,
    }]);
    useStackStore.getState().setGatewayStatus(status([makeServer('github')]));

    const node = useStackStore.getState().nodes.find((item) => item.id === 'mcp-github');
    expect(node?.position).toEqual({ x: 400, y: 250 });
    expect(useStackStore.getState().draggedPositions.get('mcp-github')).toEqual({ x: 400, y: 250 });
  });

  it('does not replace references when refresh runs with no input change', () => {
    useStackStore.getState().setGatewayStatus(status([makeServer('github')]));
    const nodes = useStackStore.getState().nodes;
    const edges = useStackStore.getState().edges;
    useStackStore.getState().refreshNodesAndEdges();
    expect(useStackStore.getState().nodes).toBe(nodes);
    expect(useStackStore.getState().edges).toBe(edges);
  });

  it('paints a client added after status without another status call', () => {
    useStackStore.getState().setGatewayStatus(status([makeServer('github')]));
    expect(useStackStore.getState().nodes.some((node) => node.id.startsWith('client-'))).toBe(false);

    useStackStore.getState().setClients([linked]);
    expect(useStackStore.getState().nodes.some((node) => node.id === 'client-claude')).toBe(true);

    const nodes = useStackStore.getState().nodes;
    useStackStore.getState().setClients([{ ...linked }]);
    expect(useStackStore.getState().nodes).toBe(nodes);
  });

  it('replaces only the server whose pin status changed', () => {
    useStackStore.getState().setGatewayStatus(status([makeServer('github'), makeServer('jira')]));
    usePinsStore.setState({ pins: { github: pin('pinned', 3) } });
    useStackStore.getState().refreshNodesAndEdges();
    const before = useStackStore.getState().nodes;

    usePinsStore.setState({ pins: { github: pin('drift', 3) } });
    useStackStore.getState().refreshNodesAndEdges();
    const after = useStackStore.getState().nodes;

    const github = after.find((node) => node.id === 'mcp-github');
    expect(github).not.toBe(before.find((node) => node.id === 'mcp-github'));
    expect((github?.data as { pinStatus?: string }).pinStatus).toBe('drift');
    expect(after.find((node) => node.id === 'mcp-jira')).toBe(before.find((node) => node.id === 'mcp-jira'));
    expect(after.find((node) => node.id === 'gateway')).toBe(before.find((node) => node.id === 'gateway'));
  });

  it('marks a server active only after its token total increases', () => {
    useStackStore.getState().setGatewayStatus(status([makeServer('github')], usage({ github: 10 })));
    expect(useStackStore.getState().activeServers.has('github')).toBe(false);

    useStackStore.getState().setGatewayStatus(status([makeServer('github')], usage({ github: 12 })));
    expect([...useStackStore.getState().activeServers]).toEqual(['github']);

    useStackStore.getState().setGatewayStatus(status([makeServer('github')], usage({ github: 12 })));
    expect(useStackStore.getState().activeServers.size).toBe(0);
  });
  describe('attention order', () => {
    const serverIds = () => useStackStore.getState().nodes
      .filter((node) => node.type === 'mcpServer')
      .map((node) => node.id);

    it('moves a server that becomes unhealthy to the first server position', () => {
      useStackStore.getState().setGatewayStatus(status([makeServer('alpha'), makeServer('bravo'), makeServer('charlie')]));
      expect(serverIds()).toEqual(['mcp-alpha', 'mcp-bravo', 'mcp-charlie']);
      const before = useStackStore.getState().nodes;

      useStackStore.getState().setGatewayStatus(status([
        makeServer('alpha'),
        makeServer('bravo'),
        makeServer('charlie', { healthy: false }),
      ]));

      expect(serverIds()).toEqual(['mcp-charlie', 'mcp-alpha', 'mcp-bravo']);
      expect(useStackStore.getState().nodes.findIndex((node) => node.type === 'mcpServer'))
        .toBe(useStackStore.getState().nodes.findIndex((node) => node.id === 'mcp-charlie'));
      // The store keeps the API order for other consumers.
      expect(useStackStore.getState().mcpServers.map((s) => s.name)).toEqual(['alpha', 'bravo', 'charlie']);
      expect(useStackStore.getState().nodes.find((node) => node.id === 'gateway'))
        .toBe(before.find((node) => node.id === 'gateway'));
    });

    it('moves a server whose pin status becomes drift ahead of healthy servers', () => {
      useStackStore.getState().setGatewayStatus(status([makeServer('alpha'), makeServer('bravo'), makeServer('charlie')]));
      usePinsStore.setState({ pins: { bravo: pin('pinned', 2) } });
      useStackStore.getState().refreshNodesAndEdges();
      expect(serverIds()).toEqual(['mcp-alpha', 'mcp-bravo', 'mcp-charlie']);

      usePinsStore.setState({ pins: { bravo: pin('drift', 2) } });
      useStackStore.getState().refreshNodesAndEdges();

      expect(serverIds()).toEqual(['mcp-bravo', 'mcp-alpha', 'mcp-charlie']);
    });

    it('keeps references across an identical poll with a promoted server', () => {
      const payload = status([makeServer('alpha'), makeServer('bravo', { healthy: false })]);
      useStackStore.getState().setGatewayStatus(payload);
      const nodes = useStackStore.getState().nodes;
      const edges = useStackStore.getState().edges;

      useStackStore.getState().setGatewayStatus(JSON.parse(JSON.stringify(payload)) as GatewayStatus);

      expect(useStackStore.getState().nodes).toBe(nodes);
      expect(useStackStore.getState().edges).toBe(edges);
    });

    it('gives resetLayout the same order and pin state as a refresh', () => {
      useStackStore.getState().setGatewayStatus(status([
        makeServer('alpha'),
        makeServer('bravo'),
        makeServer('charlie', { authStatus: 'needs_auth' }),
        makeServer('delta', { healthy: false }),
      ]));
      usePinsStore.setState({ pins: { bravo: pin('drift', 4) } });
      useStackStore.getState().refreshNodesAndEdges();
      const refreshed = useStackStore.getState().nodes.map((node) => node.id);
      const refreshedEdges = useStackStore.getState().edges.map((edge) => edge.id);
      expect(serverIds()).toEqual(['mcp-delta', 'mcp-charlie', 'mcp-bravo', 'mcp-alpha']);

      useStackStore.getState().resetLayout();

      expect(useStackStore.getState().nodes.map((node) => node.id)).toEqual(refreshed);
      expect(useStackStore.getState().edges.map((edge) => edge.id)).toEqual(refreshedEdges);
      const data = (id: string) => useStackStore.getState().nodes.find((node) => node.id === id)?.data as Record<string, unknown>;
      expect(data('mcp-bravo').pinStatus).toBe('drift');
      expect(data('mcp-bravo').pinDriftCount).toBe(4);
      expect('pinStatus' in data('mcp-alpha')).toBe(false);
      expect('pinDriftCount' in data('mcp-alpha')).toBe(false);
    });

    it('keeps pin state on full cards after the compact toggle resets the layout', () => {
      useUIStore.setState({ compactCards: true });
      useStackStore.getState().setGatewayStatus(status([makeServer('alpha'), makeServer('bravo')]));
      usePinsStore.setState({ pins: { alpha: pin('drift', 1) } });
      useStackStore.getState().refreshNodesAndEdges();

      useUIStore.setState({ compactCards: false });
      useStackStore.getState().resetLayout();

      const alpha = useStackStore.getState().nodes.find((node) => node.id === 'mcp-alpha');
      expect((alpha?.data as { pinStatus?: string }).pinStatus).toBe('drift');
      useUIStore.setState({ compactCards: true });
    });
  });
});
