import type { Edge } from '@xyflow/react';
import { LAYOUT } from '../constants';
import type { FlowRect } from './viewport';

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
  resources: FlowRect[] = [],
): Edge[] {
  if (!geometry) return edges;
  const { left, top, factor, pitch } = geometry;
  const right = left + Math.max(0, ...columns.values()) * pitch + LAYOUT.NODE_WIDTH * factor;
  const resourceRoute = resources.length ? {
    trunkX: left - 40 * factor,
    busY: Math.min(top - LAYOUT.SERVER_ROW_GAP * factor / 2, ...resources.map(r => r.y)) - 20 * factor,
    gutterX: (right + Math.min(...resources.map(r => r.x))) / 2,
  } : null;
  return edges.map((edge) => {
    if (edge.source !== GATEWAY_NODE_ID || preserved?.has(edge.target)) return edge;
    const column = columns.get(edge.target);
    const route = edge.target.startsWith('resource-') ? resourceRoute
      : column == null ? null : serverColumnRoute(column, geometry);
    return route ? withRoute(edge, route) : edge;
  });
}

export function withRoute(edge: Edge, route: ServerEdgeRoute): Edge {
  return { ...edge, type: SERVER_BUS_EDGE, data: { ...edge.data, route } };
}

export function routeOf(data: Edge['data']): ServerEdgeRoute | null {
  const route = data?.route as ServerEdgeRoute | undefined;
  return route && [route.trunkX, route.busY, route.gutterX].every(Number.isFinite) ? route : null;
}

// Endpoint legs stay within the union of the cards and these two turns.
// Rounded corners lie inside their control polygon. Reserve half a marker.
export function routeBounds(route: ServerEdgeRoute): FlowRect {
  return {
    x: Math.min(route.trunkX, route.gutterX) - 8,
    y: route.busY - 8,
    width: Math.abs(route.gutterX - route.trunkX) + 16,
    height: 16,
  };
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
