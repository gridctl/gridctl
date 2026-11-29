import { useCallback } from 'react';
import { useVaultStore } from '../stores/useVaultStore';
import {
  AuthError,
  fetchVariables,
  fetchVariableSets,
  fetchVariableUsage,
  fetchVariableDrift,
  createVariable,
  getVariable,
  updateVariable,
  deleteVariable,
  createVariableSet,
  deleteVariableSet,
  assignVariableToSet,
  fetchVariableStoreStatus,
  isFeatureUnavailable,
  unlockVariableStore,
  lockVariableStore,
  relockVariableStore,
  importVariables,
} from '../lib/api';
import type {
  Consumer,
  DriftEntry,
  CreateVariableInput,
  ImportVariableInput,
  UpdateVariableInput,
  Variable,
  VariableSet,
} from '../lib/api';

export interface UseVaultManagerOptions {
  // Invoked after refresh() pre-fetches plaintext (non-secret) variable
  // values, so the consumer can hydrate its local revealed-values map and
  // render plaintext rows with content on first paint.
  onPlaintextLoaded?: (map: Record<string, string>) => void;
}

// UnlockResult reports whether unlocking succeeded and, when it did not, a
// human-readable reason that distinguishes a wrong passphrase from transport
// or server failures. `reason` is the discriminator; callers must not infer
// it from the message text.
export interface UnlockResult {
  ok: boolean;
  error?: string;
  reason?: 'wrong-passphrase' | 'error';
}

export interface UseVaultManagerResult {
  // Store state — re-rendered when useVaultStore changes
  variables: Variable[] | null;
  sets: VariableSet[] | null;
  usage: Record<string, Consumer[]>;
  // False until the usage index fetch has succeeded this session; consumers
  // must not present an unknown index as "nothing is referenced".
  usageLoaded: boolean;
  // drift lists stack references to variables that do not exist, so the
  // workspace can warn before a deploy fails. Empty when unknown.
  drift: DriftEntry[];
  // recentlyEdited maps variable key → epoch-ms of its last session mutation;
  // consumers derive the per-set "recently edited" dot from it.
  recentlyEdited: Record<string, number>;
  loading: boolean;
  error: string | null;
  locked: boolean;
  encrypted: boolean;
  unlockSource: string | null;

  // Actions
  refresh: () => Promise<void>;
  unlock: (passphrase: string) => Promise<UnlockResult>;
  // lock encrypts a plaintext store with a new passphrase.
  lock: (passphrase: string) => Promise<void>;
  // relock ends the unlocked session on an already encrypted store and
  // resolves to the gateway's status ("locked" or "already_locked").
  relock: () => Promise<string>;
  createVar: (input: CreateVariableInput) => Promise<void>;
  updateVar: (key: string, input: UpdateVariableInput) => Promise<void>;
  deleteVar: (key: string) => Promise<void>;
  markRecentlyEdited: (keys: string[]) => void;
  getVar: (key: string) => Promise<{ value: string }>;
  createSet: (name: string) => Promise<void>;
  deleteSet: (name: string) => Promise<void>;
  assignToSet: (key: string, set: string) => Promise<void>;
  importVars: (vars: ImportVariableInput[]) => Promise<{ imported: number }>;
}

// Single source of truth for vault data and IO actions, consumed by the
// Variables workspace and the detached page. Reads from useVaultStore;
// every action that mutates server state calls refresh() to re-sync the
// store. Per-row reveal state and form state stay local to consumers — this
// hook deliberately owns no UI state.
export function useVaultManager(
  options?: UseVaultManagerOptions,
): UseVaultManagerResult {
  const variables = useVaultStore((s) => s.variables);
  const sets = useVaultStore((s) => s.sets);
  const usage = useVaultStore((s) => s.usage);
  const usageLoaded = useVaultStore((s) => s.usageLoaded);
  const drift = useVaultStore((s) => s.drift);
  const recentlyEdited = useVaultStore((s) => s.recentlyEdited);
  const markRecentlyEdited = useVaultStore((s) => s.markRecentlyEdited);
  const loading = useVaultStore((s) => s.loading);
  const error = useVaultStore((s) => s.error);
  const locked = useVaultStore((s) => s.locked);
  const encrypted = useVaultStore((s) => s.encrypted);
  const unlockSource = useVaultStore((s) => s.unlockSource);

  const onPlaintextLoaded = options?.onPlaintextLoaded;

  const refresh = useCallback(async () => {
    useVaultStore.getState().setLoading(true);
    useVaultStore.getState().setError(null);
    try {
      const status = await fetchVariableStoreStatus();
      useVaultStore.getState().setLocked(status.locked);
      useVaultStore.getState().setEncrypted(status.encrypted);
      useVaultStore.getState().setUnlockSource(status.unlock_source || null);

      if (!status.locked) {
        // Usage is best-effort and parallel: a failure must not break the
        // variable list, so it resolves to {} — flagged as not-loaded so the
        // UI can render "unknown" rather than "unreferenced".
        const [variablesData, setsData, usageResult, driftData] =
          await Promise.all([
            fetchVariables(),
            fetchVariableSets(),
            fetchVariableUsage().then(
              (data) => ({ data, loaded: true }),
              () => ({ data: {} as Record<string, Consumer[]>, loaded: false }),
            ),
            // Drift is advisory: a failure must never break the list, and an
            // unknown result shows no warning rather than a false one.
            fetchVariableDrift().catch(() => [] as DriftEntry[]),
          ]);
        useVaultStore.getState().setVariables(variablesData);
        useVaultStore.getState().setSets(setsData);
        useVaultStore.getState().setUsage(usageResult.data, usageResult.loaded);
        useVaultStore.getState().setDrift(driftData);

        // Plaintext variables display their value inline by default
        // (no Reveal click needed). Eager-fetch them so the rows render
        // with values on first paint.
        const plaintext = variablesData.filter((v) => !v.is_secret);
        if (plaintext.length > 0 && onPlaintextLoaded) {
          const fetched = await Promise.all(
            plaintext.map((v) =>
              getVariable(v.key).then(
                (detail) => [v.key, detail.value] as const,
                () => [v.key, ''] as const,
              ),
            ),
          );
          const map: Record<string, string> = {};
          for (const [k, val] of fetched) map[k] = val;
          onPlaintextLoaded(map);
        }
      }
    } catch (err) {
      // An unconfigured store is a 503. That is the teaching empty state,
      // not a failure the operator can retry into existence.
      if (isFeatureUnavailable(err)) {
        useVaultStore.getState().setVariables([]);
        useVaultStore.getState().setError(null);
      } else {
        useVaultStore
          .getState()
          .setError(err instanceof Error ? err.message : 'Failed to load variables');
      }
    } finally {
      useVaultStore.getState().setLoading(false);
    }
  }, [onPlaintextLoaded]);

  const unlock = useCallback(
    async (passphrase: string): Promise<UnlockResult> => {
      try {
        await unlockVariableStore(passphrase);
        useVaultStore.getState().setLocked(false);
        await refresh();
        return { ok: true };
      } catch (err) {
        // The unlock endpoint answers a wrong passphrase with 401, which the
        // fetch layer surfaces as AuthError. Anything else is a transport or
        // server failure, not a credentials problem.
        if (err instanceof AuthError) {
          return {
            ok: false,
            reason: 'wrong-passphrase',
            error: 'Wrong passphrase. The variable store could not be decrypted.',
          };
        }
        return {
          ok: false,
          reason: 'error',
          error:
            err instanceof Error && err.message
              ? `Unlock failed: ${err.message}`
              : 'Unlock failed: could not reach the gateway',
        };
      }
    },
    [refresh],
  );

  const lock = useCallback(
    async (passphrase: string): Promise<void> => {
      await lockVariableStore(passphrase);
      await refresh();
    },
    [refresh],
  );

  const relock = useCallback(async (): Promise<string> => {
    const result = await relockVariableStore();
    await refresh();
    return result.status;
  }, [refresh]);

  const createVar = useCallback(
    async (input: CreateVariableInput) => {
      await createVariable(input);
      await refresh();
      useVaultStore.getState().markRecentlyEdited([input.key]);
    },
    [refresh],
  );

  const updateVar = useCallback(
    async (key: string, input: UpdateVariableInput) => {
      await updateVariable(key, input);
      await refresh();
      useVaultStore.getState().markRecentlyEdited([key]);
    },
    [refresh],
  );

  const deleteVar = useCallback(
    async (key: string) => {
      await deleteVariable(key);
      await refresh();
    },
    [refresh],
  );

  const getVar = useCallback(async (key: string) => {
    return getVariable(key);
  }, []);

  const createSet = useCallback(
    async (name: string) => {
      await createVariableSet(name);
      await refresh();
    },
    [refresh],
  );

  const deleteSet = useCallback(
    async (name: string) => {
      await deleteVariableSet(name);
      await refresh();
    },
    [refresh],
  );

  const assignToSet = useCallback(
    async (key: string, set: string) => {
      await assignVariableToSet(key, set);
      await refresh();
      // After refresh the variable's `.set` is the destination, so the dot
      // surfaces on the set it moved into (not the one it left).
      useVaultStore.getState().markRecentlyEdited([key]);
    },
    [refresh],
  );

  const importVars = useCallback(
    async (vars: ImportVariableInput[]) => {
      const result = await importVariables(vars);
      await refresh();
      useVaultStore.getState().markRecentlyEdited(vars.map((v) => v.key));
      return result;
    },
    [refresh],
  );

  return {
    variables,
    sets,
    usage,
    usageLoaded,
    drift,
    recentlyEdited,
    loading,
    error,
    locked,
    encrypted,
    unlockSource,
    refresh,
    unlock,
    lock,
    relock,
    createVar,
    updateVar,
    deleteVar,
    markRecentlyEdited,
    getVar,
    createSet,
    deleteSet,
    assignToSet,
    importVars,
  };
}
