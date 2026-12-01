import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import { ButterflyZone } from '../lib/graph/types';

const srcRoot = join(dirname(fileURLToPath(import.meta.url)), '..');
const webRoot = join(srcRoot, '..');

function filesUnder(dir: string, out: string[] = []): string[] {
  for (const name of readdirSync(dir)) {
    if (name === 'node_modules' || name === 'dist' || name === 'coverage') continue;
    const path = join(dir, name);
    if (statSync(path).isDirectory()) {
      filesUnder(path, out);
      continue;
    }
    out.push(path);
  }
  return out;
}

function sourcesContaining(needle: string): string[] {
  const hits: string[] = [];
  for (const path of filesUnder(srcRoot)) {
    if (!/\.(tsx?|css|md)$/.test(path)) continue;
    if (readFileSync(path, 'utf8').includes(needle)) hits.push(relative(srcRoot, path));
  }
  return hits;
}

describe('removed UI surface', () => {
  it('has no recipe picker, library sidebar, or unloaded Tailwind config', () => {
    expect(existsSync(join(webRoot, 'tailwind.config.js'))).toBe(false);
    expect(existsSync(join(srcRoot, 'components/graph', 'Skill' + 'Node.tsx'))).toBe(false);
    expect(existsSync(join(srcRoot, 'components/graph', 'Skill' + 'GroupNode.tsx'))).toBe(false);
    expect(existsSync(join(srcRoot, 'components/wizard', 'Recipe' + 'Picker.tsx'))).toBe(false);
    for (const needle of [
      'Registry' + 'Sidebar',
      'Recipe' + 'Picker',
      'fetch' + 'Stack' + 'Recipes',
      'Stack' + 'Recipe',
    ]) {
      expect(sourcesContaining(needle), needle).toEqual([]);
    }
  });

  it('has no unused component CSS selectors', () => {
    const names = [
      'btn-' + 'primary',
      'btn-' + 'secondary',
      'btn-' + 'ghost',
      'btn-' + 'danger',
      'status-' + 'indicator',
      'detached-' + 'indicator',
      'detached-' + 'pulse',
      'truncate-' + '2',
      'glow-' + 'pulse',
      'error-' + 'blink',
      'pending-' + 'pulse',
      'status-' + 'pulse',
    ];
    for (const name of names) {
      expect(sourcesContaining(name), name).toEqual([]);
    }
    for (let i = 1; i <= 5; i += 1) {
      expect(sourcesContaining('stagger-' + i), 'stagger-' + i).toEqual([]);
    }
  });

  it('has no canvas skill producers or relations', () => {
    const names = [
      'create' + 'SkillGroupNodes',
      'create' + 'GatewayToSkillGroupEdges',
      'Skill' + 'NodeData',
      'Skill' + 'GroupNodeData',
      'Skill' + 'TestStatus',
      'SKILL' + '_GROUP',
      'skill' + '-group',
      'gateway' + '-to-skill',
    ];
    for (const name of names) {
      expect(sourcesContaining(name), name).toEqual([]);
    }
  });

  it('keeps four butterfly zones in order', () => {
    expect(Object.keys(ButterflyZone)).toEqual(['CLIENTS', 'GATEWAY', 'SERVERS', 'RESOURCES']);
    expect(ButterflyZone).toEqual({ CLIENTS: 0, GATEWAY: 1, SERVERS: 2, RESOURCES: 3 });
  });

  it('has no retired visible labels', () => {
    const names = [
      'No secret ' + 'sets',
      'New ' + 'Stack',
      'Create New ' + 'Resource',
      'Reload ' + 'Config',
      'Command ' + 'Palette',
    ];
    for (const name of names) {
      expect(sourcesContaining(name), name).toEqual([]);
    }
  });

  it('does not announce the inline review blocks as dialogs', () => {
    const hooks = readFileSync(join(srcRoot, 'components/registry/hooks/HookDetailPanel.tsx'), 'utf8');
    const proposals = readFileSync(join(srcRoot, 'components/registry/proposals/ProposalDetailPanel.tsx'), 'utf8');
    expect(hooks).toContain('role="group"');
    expect(hooks).toContain('aria-label="Drift review"');
    expect(hooks).not.toContain('role="dialog"');
    expect(proposals).toContain('role="group"');
    expect(proposals).toContain('aria-label="Reject proposal"');
    expect(proposals).not.toContain('role="dialog"');
  });

  it('keeps the pulse-glow class on the server card', () => {
    const card = readFileSync(join(srcRoot, 'components/graph/CustomNode.tsx'), 'utf8');
    expect(card).toContain('animate-pulse-glow');
    const css = readFileSync(join(srcRoot, 'index.css'), 'utf8');
    expect(css.match(/--animate-pulse-glow:/g)).toHaveLength(1);
  });
});
