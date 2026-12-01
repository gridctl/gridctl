/// <reference types="node" />
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

const srcRoot = join(dirname(fileURLToPath(import.meta.url)), '..');

const SKIP_FILE = 'components/registry/RegistrySidebar.tsx';

/**
 * Not undersized icon buttons. Nothing here is under traces/, pins/, or vault/.
 * IconButton's size class is chosen in script; the smallest square is 24px.
 * Switch is a track with a thumb, not an icon button.
 */
const ALLOWLIST: Record<string, string> = {
  'components/ui/IconButton.tsx': 'Fixed squares chosen in script. The smallest size is size-6 (24px).',
  'components/ui/Switch.tsx': 'A switch track with a thumb, not an icon button.',
};

export interface ButtonHit {
  line: number;
  opening: string;
  inner: string;
  iconOnly: boolean;
  width: number | null;
  height: number | null;
  pass: boolean;
}

function walkTsx(dir: string, out: string[] = []): string[] {
  for (const name of readdirSync(dir)) {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) {
      if (name === '__tests__' || name === 'test') continue;
      walkTsx(path, out);
      continue;
    }
    if (!name.endsWith('.tsx') || name.endsWith('.test.tsx')) continue;
    out.push(path);
  }
  return out;
}

function lineOf(source: string, index: number): number {
  let line = 1;
  for (let i = 0; i < index && i < source.length; i += 1) {
    if (source[i] === '\n') line += 1;
  }
  return line;
}

/** Advance past a quoted string or template. `i` points at the opening quote. */
function skipString(source: string, i: number): number {
  const quote = source[i];
  i += 1;
  if (quote === '`') {
    while (i < source.length) {
      if (source[i] === '\\') {
        i += 2;
        continue;
      }
      if (source[i] === '`') return i + 1;
      if (source[i] === '$' && source[i + 1] === '{') {
        i = skipBalanced(source, i + 1, '{', '}');
        continue;
      }
      i += 1;
    }
    return i;
  }
  while (i < source.length) {
    if (source[i] === '\\') {
      i += 2;
      continue;
    }
    if (source[i] === quote) return i + 1;
    i += 1;
  }
  return i;
}

function skipBalanced(source: string, i: number, open: string, close: string): number {
  let depth = 0;
  while (i < source.length) {
    const c = source[i];
    if (c === '"' || c === "'" || c === '`') {
      i = skipString(source, i);
      continue;
    }
    if (c === '/' && source[i + 1] === '/') {
      i = source.indexOf('\n', i);
      if (i === -1) return source.length;
      continue;
    }
    if (c === '/' && source[i + 1] === '*') {
      const end = source.indexOf('*/', i + 2);
      i = end === -1 ? source.length : end + 2;
      continue;
    }
    if (c === open) depth += 1;
    else if (c === close) {
      depth -= 1;
      if (depth === 0) return i + 1;
    }
    i += 1;
  }
  return i;
}

function skipJsxComment(source: string, i: number): number | null {
  if (source.startsWith('{/*', i)) {
    const end = source.indexOf('*/}', i + 3);
    return end === -1 ? source.length : end + 3;
  }
  return null;
}

function isIdentChar(c: string | undefined): boolean {
  return c !== undefined && /[A-Za-z0-9_$]/.test(c);
}

function isTagStart(source: string, i: number, name: string): boolean {
  if (!source.startsWith(`<${name}`, i)) return false;
  if (isIdentChar(source[i - 1])) return false;
  const after = source[i + 1 + name.length];
  return after === undefined || /[\s>/]/.test(after);
}

interface TagEnd {
  end: number;
  selfClosing: boolean;
}

/** `i` points at `<`. Returns the index just after the opening tag's `>`. */
function readTagEnd(source: string, i: number): TagEnd | null {
  let brace = 0;
  i += 1;
  while (i < source.length) {
    const c = source[i];
    if (c === '"' || c === "'" || c === '`') {
      i = skipString(source, i);
      continue;
    }
    if (c === '{') {
      brace += 1;
      i += 1;
      continue;
    }
    if (c === '}') {
      if (brace > 0) brace -= 1;
      i += 1;
      continue;
    }
    if (c === '>' && brace === 0) {
      return { end: i + 1, selfClosing: source[i - 1] === '/' };
    }
    i += 1;
  }
  return null;
}

function findButtonClose(source: string, from: number): number | null {
  let depth = 1;
  let brace = 0;
  let i = from;
  while (i < source.length) {
    const c = source[i];
    if (brace > 0 && (c === '"' || c === "'" || c === '`')) {
      i = skipString(source, i);
      continue;
    }
    const comment = skipJsxComment(source, i);
    if (comment !== null) {
      i = comment;
      continue;
    }
    if (brace > 0 && c === '/' && source[i + 1] === '/' && source[i - 1] !== ':') {
      const nl = source.indexOf('\n', i);
      i = nl === -1 ? source.length : nl + 1;
      continue;
    }
    if (brace > 0 && c === '/' && source[i + 1] === '*') {
      const end = source.indexOf('*/', i + 2);
      i = end === -1 ? source.length : end + 2;
      continue;
    }
    if (c === '{') brace += 1;
    else if (c === '}' && brace > 0) brace -= 1;
    if (isTagStart(source, i, 'button')) {
      const tag = readTagEnd(source, i);
      if (!tag) return null;
      if (!tag.selfClosing) depth += 1;
      i = tag.end;
      continue;
    }
    if (source.startsWith('</button>', i)) {
      depth -= 1;
      if (depth === 0) return i;
      i += '</button>'.length;
      continue;
    }
    i += 1;
  }
  return null;
}

function prevNonSpace(source: string, i: number): string {
  for (let j = i - 1; j >= 0; j -= 1) {
    if (!/\s/.test(source[j])) return source[j];
  }
  return '';
}

/** A quote in JSX text (`client's`) is not a JS string. A quote after a word (`from 'react'`) is. */
function quoteStartsString(source: string, i: number): boolean {
  const quote = source[i];
  if (quote !== '"' && quote !== "'" && quote !== '`') return false;
  if (quote !== "'") return true;
  return !/[A-Za-z0-9_]/.test(prevNonSpace(source, i));
}

function collectButtons(source: string): Array<{ line: number; opening: string; inner: string }> {
  const found: Array<{ line: number; opening: string; inner: string }> = [];
  let i = 0;
  while (i < source.length) {
    const c = source[i];
    if (quoteStartsString(source, i)) {
      i = skipString(source, i);
      continue;
    }
    const comment = skipJsxComment(source, i);
    if (comment !== null) {
      i = comment;
      continue;
    }
    // `https://` is text. A line comment is not preceded by `:`.
    if (c === '/' && source[i + 1] === '/' && source[i - 1] !== ':') {
      const nl = source.indexOf('\n', i);
      i = nl === -1 ? source.length : nl + 1;
      continue;
    }
    if (c === '/' && source[i + 1] === '*') {
      const end = source.indexOf('*/', i + 2);
      i = end === -1 ? source.length : end + 2;
      continue;
    }
    if (isTagStart(source, i, 'button')) {
      const tag = readTagEnd(source, i);
      if (!tag) break;
      if (!tag.selfClosing) {
        const close = findButtonClose(source, tag.end);
        if (close === null) break;
        found.push({
          line: lineOf(source, i),
          opening: source.slice(i, tag.end),
          inner: source.slice(tag.end, close),
        });
        i = close + '</button>'.length;
        continue;
      }
    }
    i += 1;
  }
  return found;
}

function stripOuterParens(value: string): string {
  let s = value.trim();
  while (s.startsWith('(') && s.endsWith(')')) {
    let depth = 0;
    let wraps = true;
    for (let i = 0; i < s.length; i += 1) {
      const c = s[i];
      if (c === '"' || c === "'" || c === '`') {
        i = skipString(s, i) - 1;
        continue;
      }
      if (c === '(') depth += 1;
      else if (c === ')') {
        depth -= 1;
        if (depth === 0 && i !== s.length - 1) {
          wraps = false;
          break;
        }
      }
    }
    if (!wraps || depth !== 0) break;
    s = s.slice(1, -1).trim();
  }
  return s;
}

function splitTop(source: string, op: string): string[] | null {
  const parts: string[] = [];
  let start = 0;
  let depth = 0;
  let qDepth = 0;
  for (let i = 0; i < source.length; i += 1) {
    const c = source[i];
    if (c === '"' || c === "'" || c === '`') {
      i = skipString(source, i) - 1;
      continue;
    }
    if (c === '(' || c === '{' || c === '[') depth += 1;
    else if (c === ')' || c === '}' || c === ']') depth -= 1;
    else if (depth === 0 && c === '?') qDepth += 1;
    else if (depth === 0 && c === ':') qDepth -= 1;
    else if (depth === 0 && qDepth === 0 && source.startsWith(op, i)) {
      const before = source[i - 1];
      const after = source[i + op.length];
      if (op === '&&' || op === '||') {
        if (before === op[0] || after === op[0]) continue;
      }
      parts.push(source.slice(start, i));
      start = i + op.length;
      i += op.length - 1;
    }
  }
  if (parts.length === 0) return null;
  parts.push(source.slice(start));
  return parts;
}

function splitTernary(source: string): { consequent: string; alternate: string } | null {
  let depth = 0;
  let qDepth = 0;
  let question = -1;
  for (let i = 0; i < source.length; i += 1) {
    const c = source[i];
    if (c === '"' || c === "'" || c === '`') {
      i = skipString(source, i) - 1;
      continue;
    }
    if (c === '(' || c === '{' || c === '[') depth += 1;
    else if (c === ')' || c === '}' || c === ']') depth -= 1;
    else if (depth === 0 && c === '?') {
      // `?.` optional chain and `??` are not ternaries.
      if (source[i + 1] === '.' || source[i + 1] === '?') continue;
      if (qDepth === 0) question = i;
      qDepth += 1;
    } else if (depth === 0 && c === ':') {
      if (qDepth === 0) continue;
      qDepth -= 1;
      if (qDepth === 0 && question !== -1) {
        return {
          consequent: source.slice(question + 1, i),
          alternate: source.slice(i + 1),
        };
      }
    }
  }
  return null;
}

function elementName(source: string): string | null {
  const nameMatch = /^<([A-Za-z][\w.]*)/.exec(source.trim());
  return nameMatch ? nameMatch[1] : null;
}

function isChildlessElement(source: string): boolean {
  const s = source.trim();
  if (!s.startsWith('<') || s.startsWith('</')) return false;
  const tag = readTagEnd(s, 0);
  if (!tag) return false;
  if (tag.selfClosing) return tag.end === s.length;
  const name = elementName(s);
  if (!name) return false;
  const close = `</${name}>`;
  if (!s.endsWith(close)) return false;
  const inner = s.slice(tag.end, s.length - close.length);
  return inner.trim() === '';
}

/**
 * Childless components that render text, not an icon. A button whose only
 * child is one of these stays out of the scan. Every other childless element
 * is an icon, including a Lucide icon sized only by class.
 */
const TEXT_COMPONENTS: Record<string, string> = {
  FindingsSummaryBadge: 'Renders a count and the word finding, not an icon.',
};

function componentLeaf(name: string): string {
  const dot = name.lastIndexOf('.');
  return dot === -1 ? name : name.slice(dot + 1);
}

function isIconElement(source: string): boolean {
  if (!isChildlessElement(source)) return false;
  const name = elementName(source);
  if (!name) return false;
  return !(componentLeaf(name) in TEXT_COMPONENTS);
}

const NOTHING = /^(?:null|false|undefined|void 0)$/;

function isIconExpression(source: string): boolean {
  const s = stripOuterParens(source);
  if (s === '' || NOTHING.test(s)) return true;
  if (isIconElement(s)) return true;
  const tern = splitTernary(s);
  if (tern) return isIconExpression(tern.consequent) && isIconExpression(tern.alternate);
  const ors = splitTop(s, '||');
  if (ors) return ors.every((part) => isIconExpression(part));
  const ands = splitTop(s, '&&');
  if (ands) {
    const last = ands[ands.length - 1];
    if (!isIconExpression(last)) return false;
    return ands.slice(0, -1).every((part) => {
      const cond = part.trim();
      if (cond === '' || /^['"`]/.test(cond)) return false;
      return !cond.includes('<');
    });
  }
  return false;
}

interface Child {
  kind: 'element' | 'expr' | 'text';
  source: string;
  childless?: boolean;
}

function tokenizeChildren(inner: string): Child[] {
  const children: Child[] = [];
  let i = 0;
  while (i < inner.length) {
    const c = inner[i];
    if (/\s/.test(c)) {
      i += 1;
      continue;
    }
    const comment = skipJsxComment(inner, i);
    if (comment !== null) {
      i = comment;
      continue;
    }
    if (c === '{') {
      const end = skipBalanced(inner, i, '{', '}');
      const expr = inner.slice(i + 1, end - 1);
      children.push({ kind: 'expr', source: expr });
      i = end;
      continue;
    }
    if (c === '<') {
      const tag = readTagEnd(inner, i);
      if (!tag) {
        children.push({ kind: 'text', source: inner.slice(i) });
        break;
      }
      if (tag.selfClosing || inner.startsWith('<>', i) || inner.startsWith('<React.Fragment', i)) {
        if (tag.selfClosing) {
          children.push({ kind: 'element', source: inner.slice(i, tag.end), childless: true });
          i = tag.end;
          continue;
        }
      }
      const nameMatch = /^<([A-Za-z][\w.]*)/.exec(inner.slice(i));
      if (!nameMatch) {
        children.push({ kind: 'text', source: inner.slice(i) });
        break;
      }
      const closeAt = findMatchingClose(inner, tag.end, nameMatch[1]);
      if (closeAt === null) {
        children.push({ kind: 'text', source: inner.slice(i) });
        break;
      }
      const close = `</${nameMatch[1]}>`;
      const body = inner.slice(tag.end, closeAt);
      const childless = tokenizeChildren(body).length === 0;
      children.push({
        kind: 'element',
        source: inner.slice(i, closeAt + close.length),
        childless,
      });
      i = closeAt + close.length;
      continue;
    }
    children.push({ kind: 'text', source: c });
    break;
  }
  return children;
}

function findMatchingClose(source: string, from: number, name: string): number | null {
  let depth = 1;
  let i = from;
  const close = `</${name}>`;
  while (i < source.length) {
    const c = source[i];
    if (c === '"' || c === "'" || c === '`') {
      i = skipString(source, i);
      continue;
    }
    const comment = skipJsxComment(source, i);
    if (comment !== null) {
      i = comment;
      continue;
    }
    if (isTagStart(source, i, name)) {
      const tag = readTagEnd(source, i);
      if (!tag) return null;
      if (!tag.selfClosing) depth += 1;
      i = tag.end;
      continue;
    }
    if (source.startsWith(close, i)) {
      depth -= 1;
      if (depth === 0) return i;
      i += close.length;
      continue;
    }
    i += 1;
  }
  return null;
}

export function isIconOnly(inner: string): boolean {
  const children = tokenizeChildren(inner);
  if (children.length === 0) return false;
  return children.every((child) => {
    if (child.kind === 'element') return isIconElement(child.source);
    if (child.kind === 'expr') return isIconExpression(child.source);
    return false;
  });
}

function spacingPx(token: string): number | null {
  if (token === 'px') return 1;
  const n = Number(token);
  if (!Number.isFinite(n)) return null;
  return n * 4;
}

function utilityName(token: string): string {
  let rest = token.trim();
  if (rest.startsWith('!')) rest = rest.slice(1);
  while (rest.includes(':')) {
    const bracket = rest.indexOf('[');
    const colon = rest.indexOf(':');
    if (bracket !== -1 && colon > bracket) break;
    rest = rest.slice(colon + 1);
    if (rest.startsWith('!')) rest = rest.slice(1);
  }
  return rest;
}

function classTokens(opening: string): string[] {
  const tokens: string[] = [];
  let i = 0;
  while (i < opening.length) {
    const c = opening[i];
    if (c === '"' || c === "'" || c === '`') {
      const end = skipString(opening, i);
      const raw = opening.slice(i + 1, end - 1);
      const staticText = c === '`' ? raw.replace(/\$\{[^}]*\}/g, ' ') : raw;
      for (const token of staticText.split(/\s+/)) {
        if (token) tokens.push(utilityName(token));
      }
      i = end;
      continue;
    }
    i += 1;
  }
  return tokens;
}

function numericUtilities(tokens: string[], prefix: string): number[] {
  const values: number[] = [];
  const re = new RegExp(`^${prefix}-(?:(\\d+(?:\\.\\d+)?)|px|\\[(\\d+(?:\\.\\d+)?)px\\])$`);
  for (const token of tokens) {
    const match = re.exec(token);
    if (!match) continue;
    if (match[2] !== undefined) values.push(Number(match[2]));
    else {
      const px = spacingPx(match[1] ?? 'px');
      if (px !== null) values.push(px);
    }
  }
  return values;
}

function smallest(values: number[]): number | null {
  if (values.length === 0) return null;
  return Math.min(...values);
}

function axisSize(tokens: string[], axis: 'w' | 'h', icon: number | null, border: number): number | null {
  const fixed = [
    ...numericUtilities(tokens, 'size'),
    ...numericUtilities(tokens, axis),
  ];
  const fixedSize = smallest(fixed);
  if (fixedSize !== null) return fixedSize;
  const padPrefix = axis === 'w' ? 'px' : 'py';
  const axisPad = smallest(numericUtilities(tokens, padPrefix));
  const allPad = smallest(numericUtilities(tokens, 'p'));
  const pad = axisPad ?? allPad ?? 0;
  const minPrefix = axis === 'w' ? 'min-w' : 'min-h';
  const minSize = smallest(numericUtilities(tokens, minPrefix));
  if (icon === null) {
    if (minSize !== null && minSize >= 24) return minSize;
    return null;
  }
  const content = icon + pad * 2 + border;
  return minSize === null ? content : Math.max(content, minSize);
}

function largestIcon(inner: string): number | null {
  const sizes: number[] = [];
  const re = /size=\{\s*(\d+)\s*\}/g;
  for (const match of inner.matchAll(re)) sizes.push(Number(match[1]));
  if (sizes.length === 0) return null;
  return Math.max(...sizes);
}

export function boxSize(opening: string, inner: string): { width: number | null; height: number | null } {
  const tokens = classTokens(opening);
  const icon = largestIcon(inner);
  const border = tokens.includes('border') ? 2 : 0;
  return {
    width: axisSize(tokens, 'w', icon, border),
    height: axisSize(tokens, 'h', icon, border),
  };
}

function qualifies(opening: string): boolean {
  return /(?:^|[\s"'`])(?:icon-target|hit-target|control-button)(?:$|[\s"'`])/.test(opening);
}

export function analyzeSource(source: string): ButtonHit[] {
  return collectButtons(source).map((button) => {
    const iconOnly = isIconOnly(button.inner);
    const box = boxSize(button.opening, button.inner);
    const sized = box.width !== null && box.height !== null && box.width >= 24 && box.height >= 24;
    return {
      ...button,
      iconOnly,
      width: box.width,
      height: box.height,
      pass: !iconOnly || qualifies(button.opening) || sized,
    };
  });
}

export function iconButtonFailures(source: string): string[] {
  return analyzeSource(source)
    .filter((hit) => hit.iconOnly && !hit.pass)
    .map((hit) => String(hit.line));
}

function treeFailures(): string[] {
  const failures: string[] = [];
  let iconOnlyCount = 0;
  for (const path of walkTsx(srcRoot)) {
    const rel = relative(srcRoot, path);
    if (rel === SKIP_FILE || rel in ALLOWLIST) continue;
    const hits = analyzeSource(readFileSync(path, 'utf8'));
    for (const hit of hits) {
      if (!hit.iconOnly) continue;
      iconOnlyCount += 1;
      if (!hit.pass) failures.push(`${rel}:${hit.line}`);
    }
  }
  return failures.sort((a, b) => a.localeCompare(b, 'en')).concat([`__count__:${iconOnlyCount}`]);
}

describe('icon button target size', () => {
  it('declares icon-target and hit-target at a literal 24px', () => {
    const css = readFileSync(join(srcRoot, 'index.css'), 'utf8');
    expect(css).toMatch(/@utility icon-target\s*\{[^}]*min-width:\s*24px;[^}]*min-height:\s*24px;/s);
    expect(css).toMatch(/@utility hit-target\s*\{[^}]*width:\s*max\(100%,\s*24px\);[^}]*height:\s*max\(100%,\s*24px\);/s);
  });

  it('does not treat a text expression as icon-only', () => {
    const snippets = [
      `<button className="p-1"><item.icon size={10} /> {item.label}</button>`,
      `<button className="flex items-center gap-1 px-2 py-0.5"><meta.icon size={10} />{meta.label}</button>`,
      `<button className="py-1.5"><Icon size={14} />{label}</button>`,
      `<button className="px-1"><span className="text-xs">Valid</span></button>`,
      `<button className="px-2 py-1 border"><Icon size={12} /> {label}</button>`,
      `<button className="px-2 py-1">{open ? <ChevronDown size={11} /> : <ChevronRight size={11} />} {label}</button>`,
      `<button className="p-1">{count}</button>`,
      `<button className="p-1">{copied ? 'Copied' : <Check size={11} />}</button>`,
    ];
    for (const snippet of snippets) {
      const [hit] = analyzeSource(snippet);
      expect(hit?.iconOnly, snippet).toBe(false);
    }
  });

  it('passes compliant icon-only buttons on computed size', () => {
    const snippets = [
      `<button className="p-1.5 rounded-lg"><X size={14} /></button>`,
      `<button onClick={onClose} aria-label="Close" className="p-1.5 rounded-lg hover:bg-surface-highlight transition-colors text-text-muted hover:text-text-primary"><X size={16} /></button>`,
      `<button type="button" aria-label="Copy the HTTPS URL" className="p-1.5 rounded-md text-text-muted hover:text-primary"><Copy size={12} /></button>`,
      `<button type="button" className="rounded-lg p-2 bg-surface-elevated/60 border border-border/50"><TriggerIcon size={16} aria-hidden="true" /></button>`,
      `<button type="button" aria-label="Copy authorization URL" className="p-1.5 rounded-md border border-border/50 text-text-muted">{copied ? <Check size={11} className="text-status-running" /> : <Copy size={11} />}</button>`,
    ];
    const expected = [
      { width: 26, height: 26 },
      { width: 28, height: 28 },
      { width: 24, height: 24 },
      { width: 34, height: 34 },
      { width: 25, height: 25 },
    ];
    snippets.forEach((snippet, index) => {
      const [hit] = analyzeSource(snippet);
      expect(hit?.iconOnly, snippet).toBe(true);
      expect(hit?.width, snippet).toBe(expected[index].width);
      expect(hit?.height, snippet).toBe(expected[index].height);
      expect(hit?.pass, snippet).toBe(true);
      expect(qualifies(hit.opening)).toBe(false);
    });
  });

  it('fails icon-only buttons under 24px and honors the qualifying classes', () => {
    const failing = [
      `<button className="p-1 rounded"><Copy size={11} /></button>`,
      `<button className="rounded"><X size={10} /></button>`,
      `<button className="w-4 h-4 rounded border flex items-center justify-center"><Check size={11} /></button>`,
      `<button className="min-w-0 p-1"><Copy size={11} /></button>`,
    ];
    for (const snippet of failing) {
      const [hit] = analyzeSource(snippet);
      expect(hit?.iconOnly, snippet).toBe(true);
      expect(hit?.pass, snippet).toBe(false);
    }
    expect(analyzeSource(failing[0])[0]).toMatchObject({ width: 19, height: 19 });
    expect(analyzeSource(failing[1])[0]).toMatchObject({ width: 10, height: 10 });
    expect(analyzeSource(failing[2])[0]).toMatchObject({ width: 16, height: 16 });

    const qualified = [
      `<button className="p-1 icon-target"><Copy size={11} /></button>`,
      `<button className="w-4 h-4 hit-target"><Check size={11} /></button>`,
      `<button className="control-button"><Plus size={14} /></button>`,
    ];
    for (const snippet of qualified) {
      const [hit] = analyzeSource(snippet);
      expect(hit?.iconOnly, snippet).toBe(true);
      expect(hit?.pass, snippet).toBe(true);
    }
  });

  it('classifies a checkbox ternary and a stopPropagation handler as icon-only', () => {
    const checkbox = `<button
      type="button"
      role="checkbox"
      onClick={() => onSelectAll()}
      className={cn('w-4 h-4 rounded border flex items-center justify-center', on && 'bg-primary/20')}
    >
      {allSelected ? (
        <Check size={11} />
      ) : someSelected ? (
        <span aria-hidden="true" className="w-2 h-px bg-primary" />
      ) : null}
    </button>`;
    const copy = `<button
      onClick={(e) => {
        e.stopPropagation();
        copyWithToast(trace.traceId, 'Trace ID');
      }}
      className="p-1 rounded"
    >
      <Copy size={11} />
    </button>`;
    expect(analyzeSource(checkbox)[0]).toMatchObject({ iconOnly: true, width: 16, height: 16, pass: false });
    expect(analyzeSource(copy)[0]).toMatchObject({ iconOnly: true, width: 19, height: 19, pass: false });
  });

  it('still finds an icon button after an apostrophe in JSX text', () => {
    const snippet = `<p>Syncing copies this agent into each detected client's agents directory</p>
      <button className="p-0.5 rounded"><Cable size={12} /></button>`;
    const [hit] = analyzeSource(snippet);
    expect(hit?.iconOnly).toBe(true);
    expect(hit?.pass).toBe(false);
    expect(hit?.width).toBe(16);
  });

  it('does not treat a named text component as an icon', () => {
    for (const [name, reason] of Object.entries(TEXT_COMPONENTS)) {
      expect(name.endsWith('Icon'), name).toBe(false);
      expect(reason.length, name).toBeGreaterThan(10);
    }
    const snippet = `<button className="flex-shrink-0"><FindingsSummaryBadge findings={rec.findings} /></button>`;
    expect(analyzeSource(snippet)[0]?.iconOnly).toBe(false);
    const icon = `<button className="inline-flex"><SeverityIcon severity={severity} /></button>`;
    expect(analyzeSource(icon)[0]?.iconOnly).toBe(true);
    expect(analyzeSource(icon)[0]?.pass).toBe(false);
  });

  it('fails a class-sized icon with no literal size and no fixed box', () => {
    const snippet = `<button className="p-0.5"><X className="w-3 h-3" /></button>`;
    const [hit] = analyzeSource(snippet);
    expect(hit?.iconOnly).toBe(true);
    expect(hit?.width).toBeNull();
    expect(hit?.height).toBeNull();
    expect(hit?.pass).toBe(false);

    const qualified = `<button className="control-button"><Plus className="w-4 h-4" /></button>`;
    expect(analyzeSource(qualified)[0]).toMatchObject({ iconOnly: true, pass: true });
  });

  it('skips a button with no children', () => {
    const [hit] = analyzeSource(`<button className="p-1"></button>`);
    expect(hit?.iconOnly).toBe(false);
  });

  it('keeps the allowlist out of traces, pins, and vault', () => {
    for (const [file, reason] of Object.entries(ALLOWLIST)) {
      expect(file, reason).not.toMatch(/^components\/(traces|pins|vault)\//);
      expect(reason.length).toBeGreaterThan(10);
    }
  });

  it('finds no icon-only button under 24px, and classifies at least 30', () => {
    const report = treeFailures();
    const count = Number(report.find((row) => row.startsWith('__count__:'))?.slice('__count__:'.length));
    const failures = report.filter((row) => !row.startsWith('__count__:'));
    expect(count).toBeGreaterThanOrEqual(30);
    expect(failures).toEqual([]);
  });
});
