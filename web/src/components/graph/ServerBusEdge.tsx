import { BaseEdge, type EdgeProps } from '@xyflow/react';
import { routeOf, serverBusPath } from '../../lib/graph/serverEdgeRoute';

// Server and resource buses run above the grid, tool buses below it.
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
