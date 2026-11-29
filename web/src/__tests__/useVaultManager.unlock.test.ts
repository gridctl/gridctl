import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { useVaultManager } from '../hooks/useVaultManager';
import { AuthError } from '../lib/api';

vi.mock('../lib/api', async (importActual) => {
  const actual = await importActual<typeof import('../lib/api')>();
  return {
    ...actual,
    unlockVariableStore: vi.fn(),
  };
});

import { unlockVariableStore } from '../lib/api';

beforeEach(() => {
  vi.mocked(unlockVariableStore).mockReset();
});

describe('useVaultManager unlock reason', () => {
  it('marks a rejected passphrase without trimming it', async () => {
    vi.mocked(unlockVariableStore).mockRejectedValue(new AuthError('nope'));
    const { result } = renderHook(() => useVaultManager());
    let outcome: Awaited<ReturnType<typeof result.current.unlock>> | undefined;
    await act(async () => {
      outcome = await result.current.unlock('secret ');
    });
    expect(unlockVariableStore).toHaveBeenCalledWith('secret ');
    expect(outcome).toEqual({
      ok: false,
      reason: 'wrong-passphrase',
      error: 'Wrong passphrase. The variable store could not be decrypted.',
    });
  });

  it('marks a transport or server failure as error', async () => {
    vi.mocked(unlockVariableStore).mockRejectedValue(new Error('gateway is down'));
    const { result } = renderHook(() => useVaultManager());
    let outcome: Awaited<ReturnType<typeof result.current.unlock>> | undefined;
    await act(async () => {
      outcome = await result.current.unlock('secret ');
    });
    expect(outcome).toEqual({
      ok: false,
      reason: 'error',
      error: 'Unlock failed: gateway is down',
    });
  });

  it('marks a non-Error failure as error', async () => {
    vi.mocked(unlockVariableStore).mockRejectedValue('offline');
    const { result } = renderHook(() => useVaultManager());
    let outcome: Awaited<ReturnType<typeof result.current.unlock>> | undefined;
    await act(async () => {
      outcome = await result.current.unlock('secret');
    });
    expect(outcome?.ok).toBe(false);
    expect(outcome?.reason).toBe('error');
    expect(outcome?.error).toBe('Unlock failed: could not reach the gateway');
  });
});
