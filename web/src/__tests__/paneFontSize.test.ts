import { readdirSync, readFileSync, statSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import { EditorState } from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import { buildEditorTheme } from '../themes/codemirror';

const srcRoot = join(dirname(fileURLToPath(import.meta.url)), '..');

function walk(dir: string, out: string[] = []): string[] {
  for (const name of readdirSync(dir)) {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) {
      if (name === '__tests__' || name === 'test' || name === 'node_modules') continue;
      walk(path, out);
      continue;
    }
    if (/\.test\.tsx?$/.test(name)) continue;
    if (/\.(tsx?|css)$/.test(name)) out.push(path);
  }
  return out;
}

// Readouts stay in pixels. Depth indent and the heat bar are not font sizes.
// Virtualizer offsets, the stack pane width, and the heat-map glow are pixel
// positions or effects, not pane font sizes, and stay as they are.
const PX_TEMPLATE_ALLOW = new Set([
  'components/traces/TraceWaterfall.tsx',
  'components/traces/TraceRow.tsx',
  'components/ui/ZoomControls.tsx',
  'components/shell/PreferencesDialog.tsx',
  'components/log/LogStream.tsx',
  'components/workspaces/ToolRowList.tsx',
  'components/workspaces/StackWorkspace.tsx',
  'components/graph/CustomNode.tsx',
]);

describe('pane font sizes', () => {
  it('does not emit a pane size or set a font size in pixels', () => {
    const pxTemplates: string[] = [];
    const fontPx: string[] = [];
    for (const path of walk(srcRoot)) {
      const rel = relative(srcRoot, path);
      const text = readFileSync(path, 'utf8');
      if (text.includes('}px') && !PX_TEMPLATE_ALLOW.has(rel)) pxTemplates.push(rel);
      if (/font-size:\s*[0-9.]+px|fontSize:\s*'[0-9.]+px'|fontSize:\s*`\$\{[^}]+\}px`/.test(text)) {
        fontPx.push(rel);
      }
    }
    expect(pxTemplates).toEqual([]);
    expect(fontPx).toEqual([]);
    const css = readFileSync(join(srcRoot, 'index.css'), 'utf8');
    expect(css).toContain('font-size: var(--log-font-size, 0.6875rem)');
    expect(css).toContain('calc(var(--log-font-size, 0.6875rem) - 0.0625rem)');
    expect(css).toContain('font-size: var(--text-zoom-size, 0.75rem)');
    expect(css).toContain('font-size: var(--text-zoom-size, 0.8125rem)');
    expect(css).toMatch(/\.skill-md \.markdown-alert-title \{[^}]*font-size: 0\.923em/);
    expect(css).not.toContain('max-h-[1000px]');
    const sources = walk(srcRoot).map((path) => readFileSync(path, 'utf8')).join('\n');
    expect(sources).not.toContain('max-h-[1000px]');
    expect(sources).not.toContain('Log font size');
    expect(readFileSync(join(srcRoot, 'components/registry/SkillDetailPanel.tsx'), 'utf8')).toContain(
      "'--text-zoom-size': zoomSizeToRem(instrFontSize)",
    );
  });

  it('sets the editor font size to 0.75rem', () => {
    const parent = document.createElement('div');
    document.body.appendChild(parent);
    const view = new EditorView({
      state: EditorState.create({ extensions: [buildEditorTheme('dark')] }),
      parent,
    });
    try {
      expect(view.dom.style.fontSize || getComputedStyle(view.dom).fontSize).toMatch(/0\.75rem|12px/);
      const theme = readFileSync(join(srcRoot, 'themes', 'codemirror.ts'), 'utf8');
      expect(theme).toContain("fontSize: '0.75rem'");
      expect(theme).not.toMatch(/fontSize:\s*'[0-9.]+px'/);
    } finally {
      view.destroy();
      parent.remove();
    }
  });
});
