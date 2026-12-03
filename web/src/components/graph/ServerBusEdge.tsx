import { BaseEdge, type EdgeProps } from '@xyflow/react';
import { serverBusPath, type ServerEdgeRoute } from '../../lib/graph/serverEdgeRoute';

function routeOf(data: EdgeProps['data']): ServerEdgeRoute | null {
  const route = data && typeof data === 'object' ? (data as { route?: ServerEdgeRoute }).route : undefined;
  if (!route || typeof route.trunkX !== 'number' || typeof route.busY !== 'number' || typeof route.gutterX !== 'number') {
    return null;
  }
  return route;
}

// Orthogonal bus for a gateway-to-server edge whose target is in column 1
// or later. BaseEdge keeps markerEnd, style, and className working.
export default function ServerBusEdge({
  sourceX,
  sourceY,
  targetX,
  targetY,
  data,
  markerEnd,
  markerStart,
  style,
  interactionWidth,
}: EdgeProps) {
  const route = routeOf(data);
  const path = route
    ? serverBusPath(sourceX, sourceY, targetX, targetY, route)
    : `M ${sourceX} ${sourceY} L ${targetX} ${targetY}`;
  return (
    <BaseEdge
      path={path}
      markerEnd={markerEnd}
      markerStart={markerStart}
      style={style}
      interactionWidth={interactionWidth}
    />
  );
}
