import type { ComponentType } from 'react';
import { Monitor } from 'lucide-react';
// Deep mono path. Each icon's index attaches Color, Text, Combine, and
// Avatar, so a named barrel import does not tree-shake to the mono mark.
import Claude from '@lobehub/icons/es/Claude/components/Mono.js';
import Cursor from '@lobehub/icons/es/Cursor/components/Mono.js';
import Windsurf from '@lobehub/icons/es/Windsurf/components/Mono.js';
import Gemini from '@lobehub/icons/es/Gemini/components/Mono.js';
import Antigravity from '@lobehub/icons/es/Antigravity/components/Mono.js';
import OpenCode from '@lobehub/icons/es/OpenCode/components/Mono.js';
import Grok from '@lobehub/icons/es/Grok/components/Mono.js';
import Cline from '@lobehub/icons/es/Cline/components/Mono.js';
import RooCode from '@lobehub/icons/es/RooCode/components/Mono.js';
import Goose from '@lobehub/icons/es/Goose/components/Mono.js';
import Codex from '@lobehub/icons/es/Codex/components/Mono.js';
import LmStudio from '@lobehub/icons/es/LmStudio/components/Mono.js';

/**
 * Common surface shared by the lobehub mono icons and the lucide fallback.
 * Both accept a numeric `size` and a `className` (color is driven via
 * `currentColor`, so the parent's text color decides the glyph color).
 */
export interface ClientIconProps {
  size?: number;
  className?: string;
}

/**
 * Maps a client `slug` (see pkg/provisioner/provisioner.go) to its brand icon,
 * rendered in lobehub's monochrome variant. Claude Desktop and Claude Code
 * intentionally share the Claude mark; their node labels disambiguate them.
 *
 * Slugs without an entry fall back to the generic Monitor glyph (see
 * getClientIcon). lobehub 5.x does not ship marks for vscode, continue,
 * anythingllm, or zed, so those currently render the fallback.
 *
 * `codex` is pre-wired for a future OpenAI/Codex client; no such provisioner
 * slug is emitted today, so it stays dormant.
 */
const CLIENT_ICONS: Record<string, ComponentType<ClientIconProps>> = {
  claude: Claude,
  'claude-code': Claude,
  cursor: Cursor,
  windsurf: Windsurf,
  gemini: Gemini,
  antigravity: Antigravity,
  opencode: OpenCode,
  grok: Grok,
  cline: Cline,
  roo: RooCode,
  goose: Goose,
  codex: Codex,
  lmstudio: LmStudio,
};

/**
 * Returns the brand icon component for a client slug, or the Monitor fallback
 * when the slug is unmapped. Always returns a renderable component, so a node
 * never appears blank.
 */
export function getClientIcon(slug: string): ComponentType<ClientIconProps> {
  return CLIENT_ICONS[slug] ?? Monitor;
}
