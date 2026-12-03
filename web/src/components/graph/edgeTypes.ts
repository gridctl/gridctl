import type { EdgeTypes } from '@xyflow/react';
import ServerBusEdge from './ServerBusEdge';
import { SERVER_BUS_EDGE } from '../../lib/graph/serverEdgeRoute';

export const edgeTypes: EdgeTypes = {
  [SERVER_BUS_EDGE]: ServerBusEdge,
};
