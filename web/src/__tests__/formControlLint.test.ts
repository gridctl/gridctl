import { readdirSync, readFileSync, statSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';
import { ESLint } from 'eslint';
import { beforeAll, describe, expect, it } from 'vitest';

const webRoot = join(dirname(fileURLToPath(import.meta.url)), '..', '..');
const contextDir = join(webRoot, 'src', 'components', 'context');

const FIXTURE = `
export function Fixture() {
  return (
    <div>
      <input type="text" />
      <input />
      <input type="checkbox" />
      <input type="radio" />
      <input type="file" />
      <input type="hidden" />
      <input type="range" />
      <input type="color" />
      <input type={"checkbox"} />
      <input type={'radio'} />
      <input type={\`file\`} />
      <select><option>A</option></select>
      <textarea />
    </div>
  );
}
`;

const EXPRESSION = `
export function Fixture({ show, kind }: { show: boolean; kind: string }) {
  return (
    <div>
      <input type={show ? 'text' : 'password'} />
      <input type={kind} />
      <input type={\`hidden\${''}\`} />
    </div>
  );
}
`;

let eslint: ESLint;

beforeAll(() => {
  eslint = new ESLint({ cwd: webRoot });
}, 30_000);

async function reports(code: string, filePath: string) {
  const [result] = await eslint.lintText(code, { filePath });
  return result.messages.filter((message) => message.ruleId === 'gridctl/no-raw-form-control');
}

describe('raw form control lint rule', () => {
  it('warns in an unmigrated directory and errors in context', async () => {
    const warned = await reports(FIXTURE, 'src/components/vault/Fixture.tsx');
    expect(warned).toHaveLength(4);
    expect(warned.every((message) => message.severity === 1)).toBe(true);
    expect(warned.map((message) => message.message)).toEqual([
      'Raw <input>. Use Input from components/ui (web/src/components/README.md).',
      'Raw <input>. Use Input from components/ui (web/src/components/README.md).',
      'Raw <select>. Use Select from components/ui (web/src/components/README.md).',
      'Raw <textarea>. Use Textarea from components/ui (web/src/components/README.md).',
    ]);

    const errored = await reports(FIXTURE, 'src/components/context/Fixture.tsx');
    expect(errored).toHaveLength(4);
    expect(errored.every((message) => message.severity === 2)).toBe(true);
  }, 30_000);

  it('ignores the primitives, tests, and non-text input types', async () => {
    expect(await reports(FIXTURE, 'src/components/ui/Fixture.tsx')).toEqual([]);
    expect(await reports(FIXTURE, 'src/__tests__/Fixture.test.tsx')).toEqual([]);
    expect(await reports(FIXTURE, 'src/components/context/Fixture.test.tsx')).toEqual([]);
    expect(await reports(FIXTURE, 'src/components/context/__tests__/Fixture.test.tsx')).toEqual([]);
    const expression = await reports(EXPRESSION, 'src/components/vault/Expression.tsx');
    expect(expression).toHaveLength(3);
    expect(expression.every((message) => message.severity === 1)).toBe(true);
    expect(expression.every((message) => message.message.includes('Raw <input>'))).toBe(true);
    const contextExpression = await reports(EXPRESSION, 'src/components/context/Expression.tsx');
    expect(contextExpression).toHaveLength(3);
    expect(contextExpression.every((message) => message.severity === 2)).toBe(true);
  }, 30_000);

  it('leaves only the radio input raw under components/context', () => {
    const hits: string[] = [];
    for (const path of walk(contextDir)) {
      const text = readFileSync(path, 'utf8');
      for (const match of text.matchAll(/<(input|select|textarea)\b([^>]*)>/g)) {
        const [, name, attrs] = match;
        if (name === 'input' && /\btype="radio"/.test(attrs)) continue;
        hits.push(`${relative(contextDir, path)}: <${name}`);
      }
    }
    expect(hits).toEqual([]);
  });
});

function walk(dir: string, out: string[] = []): string[] {
  for (const name of readdirSync(dir)) {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) {
      walk(path, out);
      continue;
    }
    if (name.endsWith('.tsx')) out.push(path);
  }
  return out;
}
