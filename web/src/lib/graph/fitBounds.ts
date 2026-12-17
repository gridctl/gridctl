import type { Edge, Node } from '@xyflow/react';
import { routeBounds, routeOf } from './serverEdgeRoute';
import { unionRect, type FlowRect } from './viewport';

// React Flow can retain a previous mode's nonzero measurements. Compare in
// flow units (offset dimensions ignore zoom), after forcing layout so that
// newly started CSS transitions are visible to getAnimations.
export function measuredBounds(
  wrapper: HTMLElement,
  nodes: Node[],
  edges: Edge[],
  ids: Set<string>,
  getNode: (id: string) => Node | undefined,
): { bounds: FlowRect; cards: Map<string, FlowRect> } | { waitingFor: string } {
  const elements = new Map(Array.from(wrapper.querySelectorAll<HTMLElement>('.react-flow__node'),
    el => [el.dataset.id, el]));
  const cards = new Map<string, FlowRect>();
  for (const { id, position } of nodes) {
    if (!ids.has(id)) continue;
    const el = elements.get(id);
    const node = getNode(id);
    const { width, height } = node?.measured ?? {};
    if (!el || !node || !width || !height ||
        node.position.x !== position.x || node.position.y !== position.y ||
        Math.abs(el.offsetWidth - width) > 0.5 || Math.abs(el.offsetHeight - height) > 0.5 ||
        el.getAnimations({ subtree: true }).some(a =>
          'transitionProperty' in a && a.transitionProperty === 'max-height')) return { waitingFor: id };
    // The lookup can advance before React commits the wrapper translation.
    if (el.style.transform) {
      const transform = new DOMMatrixReadOnly(el.style.transform);
      if (Math.abs(transform.e - position.x) > 0.5 || Math.abs(transform.f - position.y) > 0.5) {
        return { waitingFor: id };
      }
    }
    cards.set(id, { ...position, width, height });
  }
  if (cards.size !== ids.size || !cards.size) return { waitingFor: 'fit set' };
  const rects = [...cards.values()];
  for (const edge of edges) {
    if (!ids.has(edge.source) || !ids.has(edge.target)) continue;
    const route = routeOf(edge.data);
    if (route) rects.push(routeBounds(route));
  }
  return { bounds: unionRect(rects)!, cards };
}
