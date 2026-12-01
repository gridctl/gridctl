import { afterEach, describe, expect, it } from 'vitest';
import type { Node } from '@xyflow/react';
import { createButterflyEngine } from '../lib/graph/butterfly';
import { appendToolFanout } from '../lib/graph/toolFanout';
import { getNodeDimensions } from '../lib/graph/utils';
import { LAYOUT } from '../lib/constants';
import { removePref, writePref } from '../lib/preferences';
import { UI_SCALE } from '../lib/uiScale';

afterEach(() => {
  removePref(UI_SCALE.name);
  document.documentElement.style.fontSize = '';
});

function gatewayNode(): Node {
  return {
    id: 'gateway',
    type: 'gateway',
    position: { x: 0, y: 0 },
    data: { type: 'gateway', name: 'gw' },
  };
}

function clientNode(id: string): Node {
  return {
    id,
    type: 'client',
    position: { x: 0, y: 0 },
    data: { type: 'client', name: id },
  };
}

function serverNode(id: string, tools: string[]): Node {
  return {
    id,
    type: 'mcpServer',
    position: { x: 0, y: 0 },
    data: { type: 'mcp-server', name: id, tools, enabled: true, healthy: true },
  };
}

function layoutWithFanout(compact: boolean) {
  const nodes = [
    gatewayNode(),
    clientNode('client-1'),
    serverNode('mcp-a', ['search', 'create']),
    serverNode('mcp-b', ['list', 'read', 'write']),
  ];
  const laid = createButterflyEngine().layout({ nodes, edges: [] }, { compact });
  return appendToolFanout(laid.nodes, laid.edges, new Set(['mcp-a', 'mcp-b']), { compact });
}

function overlaps(
  a: { x: number; y: number; width: number; height: number },
  b: { x: number; y: number; width: number; height: number },
): boolean {
  return a.x < b.x + b.width && a.x + a.width > b.x && a.y < b.y + b.height && a.y + a.height > b.y;
}

describe('interface scale layout', () => {
  it('returns baseline dimensions at 100% and 1.5 times those at 150%', () => {
    const node = serverNode('mcp-a', ['search']);
    const baseline = getNodeDimensions(node, false);
    expect(baseline.width).toBe(LAYOUT.NODE_WIDTH);
    writePref(UI_SCALE.name, '150');
    const scaled = getNodeDimensions(node, false);
    expect(scaled.width).toBe(baseline.width * 1.5);
    expect(scaled.height).toBe(baseline.height * 1.5);

    removePref(UI_SCALE.name);
    const client = getNodeDimensions(clientNode('client-1'), true);
    expect(client).toEqual({ width: LAYOUT.CLIENT_WIDTH, height: LAYOUT.CLIENT_HEIGHT_COMPACT });
    writePref(UI_SCALE.name, '150');
    expect(getNodeDimensions(clientNode('client-1'), true)).toEqual({
      width: client.width * 1.5,
      height: client.height * 1.5,
    });
  });

  it.each([false, true])('scales a butterfly fan-out uniformly (compact=%s)', (compact) => {
    const at100 = layoutWithFanout(compact);
    writePref(UI_SCALE.name, '150');
    const at150 = layoutWithFanout(compact);

    expect(at150.nodes.map((node) => node.id)).toEqual(at100.nodes.map((node) => node.id));
    for (const node of at100.nodes) {
      const scaled = at150.nodes.find((item) => item.id === node.id);
      expect(scaled).toBeDefined();
      expect(scaled!.position.x).toBeCloseTo(node.position.x * 1.5, 6);
      expect(scaled!.position.y).toBeCloseTo(node.position.y * 1.5, 6);
    }

    const servers = at150.nodes.filter((node) => (node.data as { type?: string }).type === 'mcp-server');
    const tools = at150.nodes.filter((node) => node.type === 'tool' || node.type === 'toolOverflow');
    expect(tools.length).toBeGreaterThan(0);
    for (const server of servers) {
      const box = {
        x: server.position.x,
        y: server.position.y,
        ...getNodeDimensions(server, compact),
      };
      for (const tool of tools) {
        const pill = {
          x: tool.position.x,
          y: tool.position.y,
          width: LAYOUT.TOOL_WIDTH * 1.5,
          height: LAYOUT.TOOL_HEIGHT * 1.5,
        };
        expect(overlaps(box, pill)).toBe(false);
        expect(pill.x).toBeGreaterThanOrEqual(box.x + box.width);
      }
    }
    for (let i = 0; i < tools.length; i++) {
      for (let j = i + 1; j < tools.length; j++) {
        const a = tools[i];
        const b = tools[j];
        expect(overlaps(
          { x: a.position.x, y: a.position.y, width: LAYOUT.TOOL_WIDTH * 1.5, height: LAYOUT.TOOL_HEIGHT * 1.5 },
          { x: b.position.x, y: b.position.y, width: LAYOUT.TOOL_WIDTH * 1.5, height: LAYOUT.TOOL_HEIGHT * 1.5 },
        )).toBe(false);
      }
    }
  });
});
