import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { prefKey, writePref } from '../lib/preferences';
import {
  UI_SCALE,
  UI_SCALE_ALLOWED,
  applyUiScale,
  parseUiScale,
  readUiScale,
  uiScaleFactor,
  useUiScale,
  useUiScaleSync,
} from '../lib/uiScale';

const indexHtml = readFileSync(
  join(dirname(fileURLToPath(import.meta.url)), '../../index.html'),
  'utf8',
);
const routesSource = readFileSync(
  join(dirname(fileURLToPath(import.meta.url)), '../routes.tsx'),
  'utf8',
);

function scaleBootScript(): string {
  const blocks = [...indexHtml.matchAll(/<script>([\s\S]*?)<\/script>/g)].map((match) => match[1]);
  const found = blocks.find((block) => block.includes('gridctl-pref-ui-text-scale'));
  if (!found) throw new Error('missing interface-scale boot script');
  return found;
}

describe('parseUiScale', () => {
  it.each([
    [null, 100],
    ['', 100],
    ['abc', 100],
    ['999', 100],
    ['110', 100],
    ['87.4', 100],
    ['150.1', 100],
    ['100', 100],
    ['100.0', 100],
    ['87.5', 87.5],
    ['112.5', 112.5],
    ['112.50', 112.5],
    ['150', 150],
  ] as const)('reads %s as %s', (stored, expected) => {
    expect(parseUiScale(stored)).toBe(expected);
  });

  it('accepts only the six allowed steps', () => {
    expect(UI_SCALE_ALLOWED).toEqual([87.5, 100, 112.5, 125, 137.5, 150]);
    expect(UI_SCALE.step).toBe(12.5);
  });
});

describe('applyUiScale', () => {
  beforeEach(() => {
    localStorage.clear();
    document.documentElement.style.fontSize = '';
  });

  afterEach(() => {
    document.documentElement.style.fontSize = '';
  });

  it('leaves the root style empty at 100 and writes a percentage otherwise', () => {
    applyUiScale(100);
    expect(document.documentElement.style.fontSize).toBe('');
    applyUiScale(112.5);
    expect(document.documentElement.style.fontSize).toBe('112.5%');
    applyUiScale(150);
    expect(document.documentElement.style.fontSize).toBe('150%');
    expect(document.documentElement.style.fontSize).not.toMatch(/px/);
  });

  it('clears an out-of-range value instead of writing it', () => {
    document.documentElement.style.fontSize = '125%';
    applyUiScale(110);
    expect(document.documentElement.style.fontSize).toBe('');
  });
});

describe('useUiScale', () => {
  beforeEach(() => {
    localStorage.clear();
    document.documentElement.style.fontSize = '';
  });

  afterEach(() => {
    document.documentElement.style.fontSize = '';
  });

  it('starts at 100 with nothing stored and steps through the allowed set', () => {
    expect(readUiScale()).toBe(100);
    expect(uiScaleFactor()).toBe(1);
    const { result } = renderHook(() => useUiScale());
    expect(result.current.percent).toBe(100);
    expect(result.current.isDefault).toBe(true);
    expect(result.current.isMin).toBe(false);
    expect(result.current.isMax).toBe(false);

    act(() => result.current.increase());
    expect(result.current.percent).toBe(112.5);
    expect(localStorage.getItem(prefKey(UI_SCALE.name))).toBe('112.5');
    expect(document.documentElement.style.fontSize).toBe('112.5%');
    expect(uiScaleFactor()).toBe(1.125);

    act(() => result.current.reset());
    expect(result.current.percent).toBe(100);
    expect(result.current.isDefault).toBe(true);
    expect(localStorage.getItem(prefKey(UI_SCALE.name))).toBeNull();
    expect(document.documentElement.style.fontSize).toBe('');
  });

  it('disables the ends of the range', () => {
    localStorage.setItem(prefKey(UI_SCALE.name), '87.5');
    const { result } = renderHook(() => useUiScale());
    expect(result.current.isMin).toBe(true);
    act(() => result.current.decrease());
    expect(result.current.percent).toBe(87.5);

    act(() => writePref(UI_SCALE.name, '150'));
    expect(result.current.isMax).toBe(true);
    act(() => result.current.increase());
    expect(result.current.percent).toBe(150);
  });

  it('reads an invalid stored value as 100', () => {
    localStorage.setItem(prefKey(UI_SCALE.name), '999');
    expect(readUiScale()).toBe(100);
    expect(uiScaleFactor()).toBe(1);
  });
});

describe('useUiScaleSync', () => {
  beforeEach(() => {
    localStorage.clear();
    document.documentElement.style.fontSize = '';
  });

  afterEach(() => {
    document.documentElement.style.fontSize = '';
  });

  it('applies the stored scale on mount and follows a storage event', () => {
    localStorage.setItem(prefKey(UI_SCALE.name), '125');
    renderHook(() => useUiScaleSync());
    expect(document.documentElement.style.fontSize).toBe('125%');

    localStorage.setItem(prefKey(UI_SCALE.name), '150');
    act(() => {
      window.dispatchEvent(new StorageEvent('storage', {
        key: prefKey(UI_SCALE.name),
        newValue: '150',
        storageArea: localStorage,
      }));
    });
    expect(document.documentElement.style.fontSize).toBe('150%');

    localStorage.removeItem(prefKey(UI_SCALE.name));
    act(() => {
      window.dispatchEvent(new StorageEvent('storage', {
        key: prefKey(UI_SCALE.name),
        newValue: null,
        storageArea: localStorage,
      }));
    });
    expect(document.documentElement.style.fontSize).toBe('');
  });

  it('is mounted once beside useThemeSync', () => {
    const themeAt = routesSource.indexOf('useThemeSync()');
    const scaleAt = routesSource.indexOf('useUiScaleSync()');
    expect(themeAt).toBeGreaterThan(-1);
    expect(scaleAt).toBeGreaterThan(themeAt);
    expect(routesSource.match(/useUiScaleSync\(\)/g)).toHaveLength(1);
  });
});

describe('interface scale boot script', () => {
  beforeEach(() => {
    localStorage.clear();
    document.documentElement.style.fontSize = '';
  });

  afterEach(() => {
    document.documentElement.style.fontSize = '';
    vi.restoreAllMocks();
  });

  it('runs before the module script and mirrors the runtime allow-list', () => {
    const scaleAt = indexHtml.indexOf('gridctl-pref-ui-text-scale');
    const moduleAt = indexHtml.indexOf('<script type="module"');
    expect(scaleAt).toBeGreaterThan(-1);
    expect(scaleAt).toBeLessThan(moduleAt);
    expect(indexHtml).toContain('lib/uiScale.ts');
    const script = scaleBootScript();
    for (const value of UI_SCALE_ALLOWED) {
      expect(script).toContain(String(value));
    }
  });

  it.each([
    [null, ''],
    ['125', '125%'],
    ['100', ''],
    ['999', ''],
    ['abc', ''],
    ['110', ''],
  ] as const)('applies %s as %s before paint', (stored, expected) => {
    if (stored != null) localStorage.setItem('gridctl-pref-ui-text-scale', stored);
    expect(() => {
      // The boot script is the same function the browser runs before the bundle.
      eval(scaleBootScript());
    }).not.toThrow();
    expect(document.documentElement.style.fontSize).toBe(expected);
    expect(document.documentElement.style.fontSize).not.toMatch(/px/);
  });

  it('tolerates a localStorage exception', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('storage blocked');
    });
    expect(() => {
      eval(scaleBootScript());
    }).not.toThrow();
    expect(document.documentElement.style.fontSize).toBe('');
  });
});
