/**
 * Shared utility functions for graph layout engines
 */

import type { Node } from '@xyflow/react';
import { LAYOUT } from '../constants';
import { uiScaleFactor } from '../uiScale';

// Full-card row heights in px, from the CustomNode class arithmetic and
// checked in the browser by web/stack-layout.browser.mjs.
const FULL_CARD = {
  BASE: 2 + 49 + 24, // border, header, body padding (p-3)
  ROW_GAP: 10,       // space-y-2.5
  ENDPOINT: 43,      // endpoint or container row
  IMAGE: 48,         // resource image row (its label is an inline span)
  NETWORK: 24,       // resource network chip
  BOX: 30,           // health error, needs authorization, drift, or blocked box
  HEALTHY: 16,       // "Healthy" line
  STATUS: 29,        // status badge row, including its pt-1
  STATUS_DISABLED: 32, // the disabled badge sits in a block wrapper
} as const;

function usable(value: unknown): boolean {
  return typeof value === 'string' && value !== '' && value !== 'unknown';
}

// At 100%, the 256 px card has 230 px inside its border and p-3 padding.
// Reserve 4 px because icons stay fixed as text shrinks. The dense browser
// fixture checks the same line plan at 100% and 125%.
const TRANSPORT_ROW_WIDTH = 226;
// Rendered widths of the uppercase text-3xs labels, rounded up. Other labels
// fall back to a per-character width above the widest measured letter.
const LABEL_WIDTH: Record<string, number> = {
  http: 30, stdio: 35, sse: 21, 'streamable-http': 105,
  toon: 33, csv: 23, text: 29,
  prompts: 52, resources: 64,
};
const labelWidth = (text: string) => LABEL_WIDTH[text] ?? text.length * 10;
const MONO_2XS = 6.6; // IBM Plex Mono advance at 11 px
const MONO_3XS = 6;   // and at 10 px
const ITEM_GAP = 6;   // gap-1.5

interface MetadataItem {
  kind: 'transport' | 'format' | 'whitelist' | 'count' | 'capability';
  text: string;
  title?: string;
}

// Plan in unscaled pixels. The fixed icons fit within the text line heights;
// getNodeDimensions applies the interface factor to the finished card once.
export function metadataLines(data: Record<string, unknown>) {
  const lines: { items: MetadataItem[]; height: number }[] = [];
  let used = 0;
  function add(item: MetadataItem, width: number, height: number) {
    if (!lines.length || used + ITEM_GAP + width > TRANSPORT_ROW_WIDTH) {
      lines.push({ items: [], height: 0 });
      used = 0;
    }
    const line = lines[lines.length - 1];
    used += (used ? ITEM_GAP : 0) + width;
    line.items.push(item);
    line.height = Math.max(line.height, height);
  }
  function count(text: string, title?: string) {
    add({ kind: 'count', text, title }, text.length * MONO_2XS, 17);
  }

  const transport = String(data.transport);
  const format = typeof data.outputFormat === 'string' && data.outputFormat !== 'json' ? data.outputFormat : '';
  add({ kind: 'transport', text: transport }, 33 + labelWidth(transport), 23);
  if (format) add({ kind: 'format', text: format }, 30 + labelWidth(format), 23);

  const toolCount = typeof data.toolCount === 'number' ? data.toolCount : null;
  const whitelist = Array.isArray(data.toolWhitelist) ? data.toolWhitelist.length : 0;
  if (whitelist > 0) {
    const text = `${whitelist}/${toolCount ?? 0}`;
    add({ kind: 'whitelist', text }, 25 + text.length * MONO_3XS, 19);
  }
  if (toolCount !== null) count(`${toolCount} tools`);
  const prompts = Number(data.promptCount ?? 0);
  if (prompts > 0) count(`${prompts} prompts`, 'Downstream prompts');
  const resources = Number(data.mcpResourceCount ?? 0);
  if (resources > 0) count(`${resources} MCP resources`, 'MCP resources, not stack infrastructure');
  const capabilities = (data.capabilities ?? {}) as Record<string, unknown>;
  for (const text of ['prompts', 'resources']) {
    if (capabilities[text]) add({ kind: 'capability', text }, labelWidth(text), 15);
  }
  return lines;
}

/**
 * Estimated rendered height of a full (non-compact) server or resource card.
 * Mirrors the body rows of components/graph/CustomNode.tsx and their
 * conditions; keep the two in step. Estimates err a few px high so layout
 * never lets cards touch. Nodes without card data get LAYOUT.NODE_HEIGHT.
 */
export function estimateFullCardHeight(node: Node): number {
  const data = (node.data ?? {}) as Record<string, unknown>;
  const rows: number[] = [];
  if (data.type === 'mcp-server') {
    const enabled = data.enabled !== false;
    if (usable(data.endpoint) || usable(data.containerId)) rows.push(FULL_CARD.ENDPOINT);
    if (data.transport) {
      // pt-1 before the first line, gap-1 before every subsequent line.
      rows.push(metadataLines(data).reduce((sum, line) => sum + 4 + line.height, 0));
    }
    if (enabled && data.healthy === false && data.authStatus !== 'needs_auth') rows.push(FULL_CARD.BOX);
    if (enabled && data.healthy === true) rows.push(FULL_CARD.HEALTHY);
    if (enabled && data.authStatus === 'needs_auth') rows.push(FULL_CARD.BOX);
    if (data.pinStatus === 'drift' || data.pinStatus === 'blocked') rows.push(FULL_CARD.BOX);
    rows.push(enabled ? FULL_CARD.STATUS : FULL_CARD.STATUS_DISABLED);
  } else if (data.type === 'resource') {
    if (data.image) rows.push(FULL_CARD.IMAGE);
    if (data.network) rows.push(FULL_CARD.NETWORK);
    rows.push(FULL_CARD.STATUS);
  } else {
    return LAYOUT.NODE_HEIGHT;
  }
  return FULL_CARD.BASE + rows.reduce((sum, row) => sum + row, 0) + (rows.length - 1) * FULL_CARD.ROW_GAP;
}

/**
 * Get node dimensions based on node type and compact state
 * Used by layout engines to calculate proper spacing
 */
function rawNodeDimensions(node: Node, compact: boolean): { width: number; height: number } {
  switch (node.type) {
    case 'gateway':
      return { width: LAYOUT.GATEWAY_WIDTH, height: LAYOUT.GATEWAY_HEIGHT };
    case 'mcpServer':
    case 'resource':
      return {
        width: LAYOUT.NODE_WIDTH,
        height: compact ? LAYOUT.NODE_HEIGHT_COMPACT : estimateFullCardHeight(node),
      };
    case 'client':
      return {
        width: compact ? LAYOUT.CLIENT_WIDTH : LAYOUT.CLIENT_WIDTH_FULL,
        height: compact ? LAYOUT.CLIENT_HEIGHT_COMPACT : LAYOUT.CLIENT_HEIGHT,
      };
    default:
      return { width: LAYOUT.NODE_WIDTH, height: LAYOUT.NODE_HEIGHT };
  }
}

// Layout coordinates are pixels. Multiply by the interface factor so a card
// rendered in rem occupies the same flow-space box the engine reserved.
// Read per call: a cache would go stale across the storage event.
export function getNodeDimensions(node: Node, compact = false): { width: number; height: number } {
  const raw = rawNodeDimensions(node, compact);
  const factor = uiScaleFactor();
  if (factor === 1) return raw;
  return { width: raw.width * factor, height: raw.height * factor };
}
