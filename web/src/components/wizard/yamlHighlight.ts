import type { HighlightedToken } from '../ui/tokenize';

const QUOTED = /"(?:[^"\\]|\\.)*"/;
// Canonical ${var:KEY} plus the deprecated ${vault:KEY} alias.
const REFERENCE = /\$\{(?:vault|var):[^}]+\}/;
const SCALAR = /:\s+(\d+|true|false)$/;

const COMMENT = 'text-text-muted italic';
const STRING = 'text-status-running';
const REF = 'text-tertiary font-medium';
const NUMBER = 'text-primary-light';

// A # starts a comment only outside a double-quoted string and at the start
// of the line or after whitespace, as in YAML.
function commentStart(line: string, from: number): number {
  let inQuote = false;
  for (let i = from; i < line.length; i++) {
    const c = line[i];
    if (inQuote) {
      if (c === '\\') i++;
      else if (c === '"') inQuote = false;
      continue;
    }
    if (c === '"') inQuote = true;
    else if (c === '#' && (i === 0 || /\s/.test(line[i - 1]))) return i;
  }
  return line.length;
}

/**
 * Split one YAML line into colored tokens whose texts concatenate to exactly
 * the line. The preview renders them as text nodes, never as HTML.
 */
export function highlightYAMLLine(line: string): HighlightedToken[] {
  const tokens: HighlightedToken[] = [];
  const push = (text: string, className = '') => {
    if (!text) return;
    const last = tokens[tokens.length - 1];
    if (last && last.className === className) last.text += text;
    else tokens.push({ text, className });
  };

  let pos = line.length - line.trimStart().length;
  push(line.slice(0, pos));

  const dash = /^-(?=\s)/.exec(line.slice(pos));
  const key = dash ? null : /^([\w][\w.-]*)(:)/.exec(line.slice(pos));
  if (dash) {
    tokens.push({ text: '-', className: 'text-primary' });
    pos += 1;
  } else if (key) {
    tokens.push({ text: key[1], className: 'text-secondary' });
    tokens.push({ text: ':', className: 'text-text-muted' });
    pos += key[0].length;
  }

  const end = commentStart(line, pos);
  const body = line.slice(pos, end);

  // Ranges in line offsets; a reference inside a quoted string wins over it.
  const ranges: Array<{ start: number; stop: number; className: string }> = [];
  const quote = QUOTED.exec(body);
  if (quote) ranges.push({ start: pos + quote.index, stop: pos + quote.index + quote[0].length, className: STRING });
  const ref = REFERENCE.exec(body);
  if (ref) ranges.push({ start: pos + ref.index, stop: pos + ref.index + ref[0].length, className: REF });
  if (end === line.length) {
    const scalar = SCALAR.exec(line);
    if (scalar && line.length - scalar[1].length >= pos) {
      ranges.push({ start: line.length - scalar[1].length, stop: line.length, className: NUMBER });
    }
  }

  const classAt = (i: number) => {
    let className = '';
    for (const r of ranges) {
      if (i >= r.start && i < r.stop && (className === '' || r.className === REF)) className = r.className;
    }
    return className;
  };
  let runStart = pos;
  for (let i = pos + 1; i <= end; i++) {
    if (i === end || classAt(i) !== classAt(runStart)) {
      push(line.slice(runStart, i), classAt(runStart));
      runStart = i;
    }
  }

  push(line.slice(end), COMMENT);
  return tokens;
}
