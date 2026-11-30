import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { useVaultManager } from '../hooks/useVaultManager';
import { useVaultStore } from '../stores/useVaultStore';
import { AuthError, HTTPError, type Variable } from '../lib/api';

vi.mock('../lib/api', async () => {
  const actual = await vi.importActual<typeof import('../lib/api')>('../lib/api');
  return {
    ...actual,
    fetchVariables: vi.fn().mockResolvedValue([]),
    fetchVariableSets: vi.fn().mockResolvedValue([]),
    fetchVariableUsage: vi.fn().mockResolvedValue({}),
    fetchVariableDrift: vi.fn().mockResolvedValue([]),
    fetchVariableStoreStatus: vi.fn().mockResolvedValue({ locked: false, encrypted: false }),
    getVariable: vi.fn().mockResolvedValue({ value: 'plain' }),
    updateVariable: vi.fn().mockResolvedValue(undefined),
    assignVariableToSet: vi.fn().mockResolvedValue(undefined),
    deleteVariable: vi.fn().mockResolvedValue(undefined),
    createVariable: vi.fn().mockResolvedValue(undefined),
    importVariables: vi.fn().mockResolvedValue({ imported: 1 }),
  };
});

import * as api from '../lib/api';

const plain: Variable = {
  key: 'PLAIN',
  type: 'string',
  is_secret: false,
  last_rotated: '2026-11-01T00:00:00Z',
};
const secret: Variable = {
  key: 'SECRET',
  type: 'string',
  is_secret: true,
  last_rotated: '2026-11-01T00:00:00Z',
};

function unlocked(variables: Variable[] = [plain, secret]) {
  vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({ locked: false, encrypted: false });
  vi.mocked(api.fetchVariables).mockResolvedValue(variables);
}

beforeEach(() => {
  vi.clearAllMocks();
  unlocked();
  vi.mocked(api.getVariable).mockResolvedValue({ ...plain, value: 'plain-value' });
  useVaultStore.setState({
    variables: null,
    sets: null,
    usage: {},
    usageLoaded: false,
    drift: [],
    recentlyEdited: {},
    loading: false,
    error: null,
    locked: false,
    encrypted: false,
    unlockSource: null,
  });
});

describe('useVaultManager plaintext cache', () => {
  it('fetches a plaintext value only when the stamp is missing or changed', async () => {
    const onPlaintextLoaded = vi.fn();
    const { result } = renderHook(() => useVaultManager({ onPlaintextLoaded }));
    await act(async () => {
      await result.current.refresh();
    });
    expect(api.getVariable).toHaveBeenCalledTimes(1);
    expect(api.getVariable).toHaveBeenCalledWith('PLAIN');
    expect(onPlaintextLoaded).toHaveBeenCalledWith({ PLAIN: 'plain-value' });

    vi.mocked(api.getVariable).mockClear();
    onPlaintextLoaded.mockClear();
    await act(async () => {
      await result.current.assignToSet('SECRET', 'prod');
    });
    expect(api.getVariable).not.toHaveBeenCalled();
    expect(onPlaintextLoaded).not.toHaveBeenCalled();
    expect(api.fetchVariables).toHaveBeenCalledTimes(2);

    vi.mocked(api.getVariable).mockClear();
    await act(async () => {
      await result.current.updateVar('PLAIN', { value: 'next' });
    });
    expect(api.getVariable).toHaveBeenCalledTimes(1);
    expect(api.getVariable).toHaveBeenCalledWith('PLAIN');

    vi.mocked(api.getVariable).mockClear();
    await act(async () => {
      await result.current.updateVar('PLAIN', { description: 'note' });
    });
    expect(api.getVariable).not.toHaveBeenCalled();

    vi.mocked(api.getVariable).mockClear();
    await act(async () => {
      await result.current.refresh({ force: true });
    });
    expect(api.getVariable).toHaveBeenCalledTimes(1);
    expect(api.getVariable).toHaveBeenCalledWith('PLAIN');
  });

  it('retries a failed plaintext fetch and does not report an empty value', async () => {
    const onPlaintextLoaded = vi.fn();
    vi.mocked(api.getVariable).mockRejectedValueOnce(new Error('boom'));
    const { result } = renderHook(() => useVaultManager({ onPlaintextLoaded }));
    await act(async () => {
      await result.current.refresh();
    });
    expect(onPlaintextLoaded).not.toHaveBeenCalled();

    vi.mocked(api.getVariable).mockResolvedValueOnce({ ...plain, value: 'recovered' });
    await act(async () => {
      await result.current.refresh();
    });
    expect(api.getVariable).toHaveBeenCalledTimes(2);
    expect(onPlaintextLoaded).toHaveBeenCalledWith({ PLAIN: 'recovered' });
    expect(onPlaintextLoaded).not.toHaveBeenCalledWith({ PLAIN: '' });
  });

  it('keeps a displayed value when a later fetch fails', async () => {
    const onPlaintextLoaded = vi.fn();
    const { result } = renderHook(() => useVaultManager({ onPlaintextLoaded }));
    await act(async () => {
      await result.current.refresh();
    });
    onPlaintextLoaded.mockClear();
    vi.mocked(api.getVariable).mockRejectedValueOnce(new Error('boom'));
    await act(async () => {
      await result.current.refresh({ force: true });
    });
    expect(onPlaintextLoaded).not.toHaveBeenCalled();
    vi.mocked(api.getVariable).mockClear();
    await act(async () => {
      await result.current.refresh();
    });
    expect(api.getVariable).toHaveBeenCalledWith('PLAIN');
  });

  it('evicts a key that is gone, now secret, or locked', async () => {
    const onPlaintextEvicted = vi.fn();
    const { result } = renderHook(() => useVaultManager({ onPlaintextEvicted }));
    await act(async () => {
      await result.current.refresh();
    });

    vi.mocked(api.fetchVariables).mockResolvedValueOnce([{ ...plain, is_secret: true }]);
    await act(async () => {
      await result.current.refresh();
    });
    expect(onPlaintextEvicted).toHaveBeenCalledWith(['PLAIN']);

    onPlaintextEvicted.mockClear();
    vi.mocked(api.fetchVariables).mockResolvedValue([plain]);
    await act(async () => {
      await result.current.refresh();
    });
    vi.mocked(api.fetchVariables).mockResolvedValueOnce([]);
    await act(async () => {
      await result.current.refresh();
    });
    expect(onPlaintextEvicted).toHaveBeenCalledWith(['PLAIN']);

    onPlaintextEvicted.mockClear();
    vi.mocked(api.fetchVariables).mockResolvedValue([plain, secret]);
    await act(async () => {
      await result.current.refresh();
    });
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValueOnce({ locked: true, encrypted: true });
    await act(async () => {
      await result.current.refresh();
    });
    expect(onPlaintextEvicted).toHaveBeenCalledWith(['PLAIN']);
    vi.mocked(api.getVariable).mockClear();
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({ locked: false, encrypted: true });
    vi.mocked(api.fetchVariables).mockResolvedValue([plain]);
    await act(async () => {
      await result.current.refresh();
    });
    expect(api.getVariable).toHaveBeenCalledWith('PLAIN');
  });
});

describe('useVaultManager bulk actions', () => {
  it('moves with one refresh and does not refetch unchanged plaintext', async () => {
    const { result } = renderHook(() => useVaultManager());
    await act(async () => {
      await result.current.refresh();
    });
    vi.mocked(api.getVariable).mockClear();
    vi.mocked(api.fetchVariables).mockClear();
    await act(async () => {
      await result.current.bulkAssignToSet(['PLAIN', 'SECRET'], 'prod');
    });
    expect(api.assignVariableToSet).toHaveBeenCalledTimes(2);
    expect(api.assignVariableToSet).toHaveBeenNthCalledWith(1, 'PLAIN', 'prod');
    expect(api.assignVariableToSet).toHaveBeenNthCalledWith(2, 'SECRET', 'prod');
    expect(api.fetchVariables).toHaveBeenCalledTimes(1);
    expect(api.getVariable).not.toHaveBeenCalled();
    expect(useVaultStore.getState().recentlyEdited.PLAIN).toEqual(expect.any(Number));
  });

  it('sends only is_secret, and no request for a key the list no longer has', async () => {
    const { result } = renderHook(() => useVaultManager());
    await act(async () => {
      await result.current.refresh();
    });
    useVaultStore.setState({ variables: [secret] });
    await act(async () => {
      await result.current.bulkSetVisibility(['PLAIN', 'SECRET', 'GONE'], false);
    });
    expect(api.updateVariable).toHaveBeenCalledTimes(1);
    expect(api.updateVariable).toHaveBeenCalledWith('SECRET', { isSecret: false });
    expect(api.updateVariable).not.toHaveBeenCalledWith('PLAIN', expect.anything());
    expect(api.updateVariable).not.toHaveBeenCalledWith('GONE', expect.anything());

    vi.mocked(api.updateVariable).mockClear();
    useVaultStore.setState({ variables: [plain, secret] });
    await act(async () => {
      await result.current.bulkSetVisibility(['PLAIN'], true);
    });
    expect(api.updateVariable).toHaveBeenCalledTimes(1);
    expect(api.updateVariable).toHaveBeenCalledWith('PLAIN', { isSecret: true });
  });

  it('continues after an HTTPError and stops on 423 or AuthError', async () => {
    const keys = ['a', 'b', 'c', 'd', 'e'];
    const variables = keys.map((key) => ({ key, type: 'string' as const, is_secret: true }));
    unlocked(variables);
    const { result } = renderHook(() => useVaultManager());
    await act(async () => {
      await result.current.refresh();
    });

    let calls = 0;
    vi.mocked(api.deleteVariable).mockImplementation(async () => {
      calls += 1;
      if (calls === 3) throw new HTTPError(500, 'store busy');
    });
    let outcome: Awaited<ReturnType<typeof result.current.bulkDelete>> | undefined;
    await act(async () => {
      outcome = await result.current.bulkDelete(keys);
    });
    expect(api.deleteVariable).toHaveBeenCalledTimes(5);
    expect(outcome?.succeeded).toEqual(['a', 'b', 'd', 'e']);
    expect(outcome?.failed.map((item) => item.key)).toEqual(['c']);
    expect(vi.mocked(api.fetchVariables).mock.calls.length).toBeGreaterThan(1);

    vi.mocked(api.deleteVariable).mockReset();
    calls = 0;
    vi.mocked(api.deleteVariable).mockImplementation(async () => {
      calls += 1;
      if (calls === 2) throw new HTTPError(423, 'locked');
    });
    await act(async () => {
      outcome = await result.current.bulkDelete(keys);
    });
    expect(api.deleteVariable).toHaveBeenCalledTimes(2);
    expect(outcome?.notAttempted).toEqual(['c', 'd', 'e']);

    vi.mocked(api.deleteVariable).mockReset();
    vi.mocked(api.deleteVariable).mockRejectedValueOnce(new AuthError('no'));
    await act(async () => {
      outcome = await result.current.bulkDelete(keys);
    });
    expect(api.deleteVariable).toHaveBeenCalledTimes(1);
    expect(outcome?.notAttempted).toEqual(['b', 'c', 'd', 'e']);
    expect(useVaultStore.getState().recentlyEdited).toEqual({});
  });

  it('reports succeeded secret keys so the list can drop their values', async () => {
    const onPlaintextEvicted = vi.fn();
    const { result } = renderHook(() => useVaultManager({ onPlaintextEvicted }));
    await act(async () => {
      await result.current.refresh();
    });
    onPlaintextEvicted.mockClear();
    vi.mocked(api.fetchVariables).mockResolvedValue([{ ...plain, is_secret: true }, secret]);
    await act(async () => {
      await result.current.bulkSetVisibility(['PLAIN'], true);
    });
    expect(onPlaintextEvicted).toHaveBeenCalledWith(['PLAIN']);
  });
});
