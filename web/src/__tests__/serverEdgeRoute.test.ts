import { describe, expect, it } from 'vitest';
import type { Edge, Node } from '@xyflow/react';

import { chooseServerColumns, createButterflyEngine } from '../lib/graph/butterfly';
import { LAYOUT } from '../lib/constants';
import {
  annotateServerBusEdges,
  serverBusPath,
  routeBounds,
  serverColumnRoute,
  SERVER_BUS_EDGE,
  type ServerGridGeometry,
} from '../lib/graph/serverEdgeRoute';

function serverNode(id: string): Node {
  return { id, type: 'mcpServer', position: { x: 0, y: 0 }, data: { type: 'mcp-server', name: id } };
}

function clientNode(id: string): Node {
  return { id, type: 'client', position: { x: 0, y: 0 }, data: { type: 'client', name: id } };
}

describe('chooseServerColumns wrap premise', () => {
  it('wraps four full servers and four clients only when there is no resource', () => {
    const shared = { serverCount: 4, clientCount: 4, compact: false };
    expect(chooseServerColumns({ ...shared, resourceCount: 0 })).toBe(2);
    expect(chooseServerColumns({ ...shared, resourceCount: 1 })).toBe(1);
  });
});

describe('serverColumnRoute', () => {
  const geometry = (factor: number): ServerGridGeometry => ({
    left: 400 * factor,
    top: -80 * factor,
    pitch: (LAYOUT.NODE_WIDTH + LAYOUT.SERVER_COLUMN_GAP) * factor,
    factor,
  });

  it('returns no route for column 0 or a dragged target', () => {
    expect(serverColumnRoute(0, geometry(1))).toBeNull();
    expect(serverColumnRoute(2, geometry(1), true)).toBeNull();
  });

  it('keeps the bus and gutter outside every slot and scales with the factor', () => {
    for (const factor of [1, 1.25]) {
      const grid = geometry(factor);
      const route = serverColumnRoute(1, grid);
      expect(route).not.toBeNull();
      const width = LAYOUT.NODE_WIDTH * factor;
      const height = 120 * factor;
      for (let column = 0; column < 3; column++) {
        const slot = {
          left: grid.left + column * grid.pitch,
          right: grid.left + column * grid.pitch + width,
          top: grid.top,
          bottom: grid.top + height,
        };
        expect(route!.gutterX <= slot.left || route!.gutterX >= slot.right).toBe(true);
        expect(route!.busY < slot.top).toBe(true);
        expect(route!.trunkX < slot.left).toBe(true);
      }
    }
    const base = serverColumnRoute(1, geometry(1))!;
    const scaled = serverColumnRoute(1, geometry(1.25))!;
    expect(scaled.busY).toBeCloseTo(base.busY * 1.25);
    expect(scaled.gutterX).toBeCloseTo(base.gutterX * 1.25);
    expect(scaled.trunkX).toBeCloseTo(base.trunkX * 1.25);
  });
});

describe('layout server bus annotation', () => {
  it('annotates only gateway edges to column 1 or later', () => {
    const servers = ['a', 'b', 'c', 'd'].map((id) => serverNode(`mcp-${id}`));
    const clients = ['c0', 'c1', 'c2', 'c3'].map(clientNode);
    const gateway: Node = { id: 'gateway', type: 'gateway', position: { x: 0, y: 0 }, data: { type: 'gateway' } };
    const edges: Edge[] = servers.map((node) => ({
      id: `edge-gateway-${node.id}`,
      source: 'gateway',
      target: node.id,
      data: { relationType: 'gateway-to-server' },
    }));
    edges.push({ id: 'edge-client', source: 'c0', target: 'gateway' });
    const laid = createButterflyEngine().layout({
      nodes: [gateway, ...clients, ...servers],
      edges,
    });
    const routed = laid.edges.filter((edge) => edge.type === SERVER_BUS_EDGE);
    expect(routed.map((edge) => edge.target).sort()).toEqual(['mcp-c', 'mcp-d']);
    expect(laid.edges.find((edge) => edge.id === 'edge-client')?.type).toBeUndefined();
    expect(laid.edges.find((edge) => edge.target === 'mcp-a')?.type).toBeUndefined();
    const dragged = createButterflyEngine().layout(
      { nodes: [gateway, ...clients, ...servers], edges },
      { preservedPositions: new Map([['mcp-c', { x: 10, y: 10 }]]) },
    );
    expect(dragged.edges.find((edge) => edge.target === 'mcp-c')?.type).toBeUndefined();
    expect(dragged.edges.find((edge) => edge.target === 'mcp-d')?.type).toBe(SERVER_BUS_EDGE);
  });

  it('leaves an edge untouched when annotate is given no geometry', () => {
    const edges: Edge[] = [{ id: 'e', source: 'gateway', target: 'mcp-a' }];
    expect(annotateServerBusEdges(edges, new Map([['mcp-a', 1]]), null)).toEqual(edges);
  });
});

describe('serverBusPath', () => {
  it('includes both turns and marker clearance in the route envelope', () => {
    expect(routeBounds({ trunkX: 100, busY: -40, gutterX: 360 })).toEqual({
      x: 92, y: -48, width: 276, height: 16,
    });
  });
  it('draws through the trunk, bus, and gutter', () => {
    const route = { trunkX: 100, busY: -40, gutterX: 360 };
    const path = serverBusPath(20, 10, 420, 80, route);
    expect(path.startsWith('M 20 10')).toBe(true);
    expect(path).toContain('100');
    expect(path).toContain('-40');
    expect(path).toContain('360');
    expect(path.endsWith('L 420 80')).toBe(true);
  });
});
