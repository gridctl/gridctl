import { describe, it, expect } from 'vitest';
import { COLORS } from '../lib/constants';
import {
  applyEdgeThemeColors,
  createAllEdges,
  type EnhancedEdge,
} from '../lib/graph/edges';
import type { ThemeColors } from '../themes/readThemeColors';
import type { ClientStatus, MCPServerStatus, ResourceStatus } from '../types';

describe('edge animation defaults', () => {
  it('does not animate edges from the live producers', () => {
    const servers: MCPServerStatus[] = [{
      name: 'github',
      transport: 'http',
      initialized: true,
      toolCount: 1,
      tools: ['search'],
    }];
    const resources: ResourceStatus[] = [{ name: 'db', image: 'postgres', status: 'running' }];
    const clients: ClientStatus[] = [{
      name: 'Claude',
      slug: 'claude',
      detected: true,
      linked: true,
      transport: 'http',
    }];
    for (const edge of createAllEdges(servers, resources, clients)) {
      expect(edge.animated).not.toBe(true);
    }
  });
});

describe('applyEdgeThemeColors', () => {
  it('rewrites marker colors by relation and leaves a markerless edge unchanged', () => {
    const colors = {
      ...COLORS,
      external: 'ext-color',
      secondary: 'sec-color',
      tertiary: 'ter-color',
      edgeDefault: 'edge-color',
    } satisfies ThemeColors;
    const marker = { type: 'arrowclosed' as const, width: 16, height: 16, color: 'stale' };
    const server: EnhancedEdge = {
      id: 'server',
      source: 'gateway',
      target: 'mcp',
      markerEnd: { ...marker },
      data: { relationType: 'gateway-to-server', isHighlightable: true },
    };
    const resource: EnhancedEdge = {
      id: 'resource',
      source: 'gateway',
      target: 'res',
      markerEnd: { ...marker },
      data: { relationType: 'gateway-to-resource', isHighlightable: false },
    };
    const other: EnhancedEdge = {
      id: 'tool',
      source: 'mcp',
      target: 'tool',
      markerEnd: { ...marker },
      data: { relationType: 'server-to-tool', isHighlightable: false },
    };
    const plain: EnhancedEdge = {
      id: 'client',
      source: 'client',
      target: 'gateway',
      data: { relationType: 'client-to-gateway', isHighlightable: true },
    };

    const [nextServer, nextResource, nextOther, nextPlain] = applyEdgeThemeColors(
      [server, resource, other, plain],
      colors,
    );

    expect(nextServer.markerEnd).toMatchObject({ color: 'ext-color' });
    expect(nextResource.markerEnd).toMatchObject({ color: 'sec-color' });
    expect(nextOther.markerEnd).toMatchObject({ color: 'edge-color' });
    expect(nextPlain).toBe(plain);
  });
});
