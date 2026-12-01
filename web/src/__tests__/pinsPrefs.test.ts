import { describe, it, expect, beforeEach, vi } from 'vitest';

async function loadStore() {
  vi.resetModules();
  return import('../stores/useUIStore');
}

describe('pinsPrefs explainerDismissed', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('defaults to false and treats a missing or non-boolean value as false', async () => {
    const fresh = await loadStore();
    expect(fresh.useUIStore.getState().pinsPrefs.explainerDismissed).toBe(false);

    localStorage.setItem(
      'gridctl-ui-storage',
      JSON.stringify({ state: { pinsPrefs: { attentionOnly: true, findingsOnly: false } }, version: 1 }),
    );
    const missing = await loadStore();
    expect(missing.useUIStore.getState().pinsPrefs.explainerDismissed).toBe(false);
    expect(missing.useUIStore.getState().pinsPrefs.attentionOnly).toBe(true);

    localStorage.setItem(
      'gridctl-ui-storage',
      JSON.stringify({
        state: { pinsPrefs: { explainerDismissed: 'yes', findingsOnly: 1, attentionOnly: 'on' } },
        version: 1,
      }),
    );
    const bad = await loadStore();
    expect(bad.useUIStore.getState().pinsPrefs).toEqual({
      attentionOnly: null,
      findingsOnly: false,
      explainerDismissed: false,
    });
  });

  it('keeps an explicit dismissal across a reload of the store', async () => {
    localStorage.setItem(
      'gridctl-ui-storage',
      JSON.stringify({ state: { pinsPrefs: { explainerDismissed: true } }, version: 1 }),
    );
    const { useUIStore } = await loadStore();
    expect(useUIStore.getState().pinsPrefs.explainerDismissed).toBe(true);
    useUIStore.getState().setPinsPrefs({ explainerDismissed: false });
    const stored = JSON.parse(localStorage.getItem('gridctl-ui-storage') ?? '{}');
    expect(stored.state.pinsPrefs.explainerDismissed).toBe(false);
  });
});
