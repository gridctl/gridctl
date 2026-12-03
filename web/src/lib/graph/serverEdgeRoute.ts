import type { Edge } from '@xyflow/react';
import { LAYOUT } from '../constants';

export const SERVER_BUS_EDGE = 'serverBus';
export const GATEWAY_NODE_ID = 'gateway';

export interface ServerEdgeRoute {
  trunkX: number;
  busY: number;
  gutterX: number;
}

export interface ServerGridGeometry {
  left: number;
  top: number;
  pitch: number;
  factor: number;
}

// Column 0 and a dragged target stay on the default edge. Later columns
// ride a bus above the grid and drop through the gutter left of the target.
export function serverColumnRoute(
  column: number,
  geometry: ServerGridGeometry,
  preserved = false,
): ServerEdgeRoute | null {
  if (column < 1 || preserved) return null;
  const gap = LAYOUT.SERVER_COLUMN_GAP * geometry.factor;
  return {
    trunkX: geometry.left - gap,
    busY: geometry.top - (LAYOUT.SERVER_ROW_GAP * geometry.factor) / 2,
    gutterX: geometry.left + column * geometry.pitch - gap / 2,
  };
}

export function annotateServerBusEdges(
  edges: Edge[],
  columns: Map<string, number>,
  geometry: ServerGridGeometry | null,
  preserved?: Map<string, { x: number; y: number }>,
): Edge[] {
  if (!geometry) return edges;
  return edges.map((edge) => {
    if (edge.source !== GATEWAY_NODE_ID || !edge.target.startsWith('mcp-')) return edge;
    const column = columns.get(edge.target);
    if (column == null) return edge;
    const route = serverColumnRoute(column, geometry, preserved?.has(edge.target) ?? false);
    if (!route) return edge;
    return {
      ...edge,
      type: SERVER_BUS_EDGE,
      data: { ...(edge.data ?? {}), route },
    };
  });
}

interface Point {
  x: number;
  y: number;
}

// Orthogonal polyline with rounded corners. Handle positions are already in
// flow coordinates and already include the scale factor.
export function serverBusPath(
  sourceX: number,
  sourceY: number,
  targetX: number,
  targetY: number,
  route: ServerEdgeRoute,
  radius = 8,
): string {
  return roundedPolyline([
    { x: sourceX, y: sourceY },
    { x: route.trunkX, y: sourceY },
    { x: route.trunkX, y: route.busY },
    { x: route.gutterX, y: route.busY },
    { x: route.gutterX, y: targetY },
    { x: targetX, y: targetY },
  ], radius);
}

function roundedPolyline(points: Point[], radius: number): string {
  if (points.length === 0) return '';
  if (points.length === 1) return `M ${points[0].x} ${points[0].y}`;
  let d = `M ${points[0].x} ${points[0].y}`;
  for (let i = 1; i < points.length - 1; i++) {
    const prev = points[i - 1];
    const curr = points[i];
    const next = points[i + 1];
    const inLen = Math.hypot(curr.x - prev.x, curr.y - prev.y);
    const outLen = Math.hypot(next.x - curr.x, next.y - curr.y);
    const r = Math.min(radius, inLen / 2, outLen / 2);
    if (r <= 0) {
      d += ` L ${curr.x} ${curr.y}`;
      continue;
    }
    const inX = curr.x - ((curr.x - prev.x) / inLen) * r;
    const inY = curr.y - ((curr.y - prev.y) / inLen) * r;
    const outX = curr.x + ((next.x - curr.x) / outLen) * r;
    const outY = curr.y + ((next.y - curr.y) / outLen) * r;
    d += ` L ${inX} ${inY} Q ${curr.x} ${curr.y} ${outX} ${outY}`;
  }
  const last = points[points.length - 1];
  d += ` L ${last.x} ${last.y}`;
  return d;
}
