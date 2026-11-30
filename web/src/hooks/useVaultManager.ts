import { useCallback, useEffect, useRef } from 'react';
import { useVaultStore } from '../stores/useVaultStore';
import { runSequential, type BulkProgress, type BulkResult } from '../lib/variableBulk';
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

export interface RefreshOptions {
  force?: boolean;
}

export interface UseVaultManagerOptions {
  // Invoked after refresh() pre-fetches plaintext (non-secret) variable
  // values, so the consumer can hydrate its local revealed-values map and
  // render plaintext rows with content on first paint. Called only with the
  // values fetched in that refresh, and only when at least one was fetched.
  onPlaintextLoaded?: (map: Record<string, string>) => void;
  // Keys whose cached plaintext value was dropped because the variable is
  // gone, no longer plaintext, or the store locked. Called only when at
  // least one key was removed.
  onPlaintextEvicted?: (keys: string[]) => void;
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
  refresh: (options?: RefreshOptions) => Promise<void>;
  bulkAssignToSet: (keys: string[], set: string, onProgress?: BulkProgress) => Promise<BulkResult>;
  bulkSetVisibility: (keys: string[], isSecret: boolean, onProgress?: BulkProgress) => Promise<BulkResult>;
  bulkDelete: (keys: string[], onProgress?: BulkProgress) => Promise<BulkResult>;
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
// Variables workspace. Reads from useVaultStore; every action that mutates
// server state calls refresh() to re-sync the store. Per-row reveal state
// and form state stay local to consumers — this hook deliberately owns no
// UI state. The plaintext cache is per hook instance so a value edit and a
// CLI edit are both noticed from the list's last_rotated stamp.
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

  // Held in refs so refresh keeps one identity. A changing identity would
  // re-run the workspace's mount effect in a loop.
  const onPlaintextLoadedRef = useRef(options?.onPlaintextLoaded);
  const onPlaintextEvictedRef = useRef(options?.onPlaintextEvicted);
  useEffect(() => {
    onPlaintextLoadedRef.current = options?.onPlaintextLoaded;
    onPlaintextEvictedRef.current = options?.onPlaintextEvicted;
  });

  // key -> last_rotated stamp (or '') the cached value was fetched under.
  // The stamp is the one from the list response fetched alongside the value.
  const plaintextCache = useRef(new Map<string, string>());

  const reportEvicted = useCallback((keys: string[]) => {
    if (keys.length === 0) return;
    onPlaintextEvictedRef.current?.(keys);
  }, []);

  const dropPlaintextCache = useCallback((keys: string[], notify: boolean) => {
    const removed: string[] = [];
    for (const key of keys) {
      if (plaintextCache.current.delete(key)) removed.push(key);
    }
    if (notify) reportEvicted(removed);
  }, [reportEvicted]);

  const refresh = useCallback(async (options?: RefreshOptions) => {
    const force = options?.force === true;
    useVaultStore.getState().setLoading(true);
    useVaultStore.getState().setError(null);
    try {
      const status = await fetchVariableStoreStatus();
      useVaultStore.getState().setLocked(status.locked);
      useVaultStore.getState().setEncrypted(status.encrypted);
      useVaultStore.getState().setUnlockSource(status.unlock_source || null);

      if (status.locked) {
        const evicted = [...plaintextCache.current.keys()];
        plaintextCache.current.clear();
        reportEvicted(evicted);
        return;
      }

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

      const plaintext = variablesData.filter((v) => !v.is_secret);
      const plaintextKeys = new Set(plaintext.map((v) => v.key));
      const evicted: string[] = [];
      for (const key of plaintextCache.current.keys()) {
        if (!plaintextKeys.has(key)) {
          plaintextCache.current.delete(key);
          evicted.push(key);
        }
      }
      reportEvicted(evicted);

      // Plaintext variables display their value inline. Fetch a value only
      // when this instance has none for the current stamp, unless forced.
      const toFetch = force
        ? plaintext
        : plaintext.filter((v) => {
            const cached = plaintextCache.current.get(v.key);
            if (cached === undefined) return true;
            return cached !== (v.last_rotated ?? '');
          });
      if (toFetch.length === 0) return;

      const fetched = await Promise.all(
        toFetch.map(async (v) => {
          try {
            const detail = await getVariable(v.key);
            return {
              key: v.key,
              stamp: v.last_rotated ?? '',
              value: detail.value,
              ok: true as const,
            };
          } catch {
            return { key: v.key, ok: false as const };
          }
        }),
      );
      const map: Record<string, string> = {};
      for (const item of fetched) {
        if (!item.ok) {
          // No cache entry, and no empty string, so the next refresh retries
          // and a value already on screen is left alone.
          plaintextCache.current.delete(item.key);
          continue;
        }
        plaintextCache.current.set(item.key, item.stamp);
        map[item.key] = item.value;
      }
      if (Object.keys(map).length > 0) onPlaintextLoadedRef.current?.(map);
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
  }, [reportEvicted]);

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
      // Two value writes in the same second share a stamp, so drop the cache
      // entry before refresh or the new value would be treated as current.
      dropPlaintextCache([input.key], false);
      await refresh();
      useVaultStore.getState().markRecentlyEdited([input.key]);
    },
    [refresh, dropPlaintextCache],
  );

  const updateVar = useCallback(
    async (key: string, input: UpdateVariableInput) => {
      await updateVariable(key, input);
      if (input.value !== undefined) dropPlaintextCache([key], false);
      await refresh();
      useVaultStore.getState().markRecentlyEdited([key]);
    },
    [refresh, dropPlaintextCache],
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
      dropPlaintextCache(vars.map((v) => v.key), false);
      await refresh();
      useVaultStore.getState().markRecentlyEdited(vars.map((v) => v.key));
      return result;
    },
    [refresh, dropPlaintextCache],
  );

  const bulkAssignToSet = useCallback(
    async (keys: string[], set: string, onProgress?: BulkProgress) => {
      const result = await runSequential(
        keys,
        (key) => assignVariableToSet(key, set),
        onProgress,
      );
      await refresh();
      if (result.succeeded.length > 0) {
        useVaultStore.getState().markRecentlyEdited(result.succeeded);
      }
      return result;
    },
    [refresh],
  );

  const bulkSetVisibility = useCallback(
    async (keys: string[], isSecret: boolean, onProgress?: BulkProgress) => {
      // Narrows the window only: a key deleted through the CLI after the last refresh is still recreated, because PUT creates a missing key. Closing that needs a server change, which is out of scope.
      const present = new Set(
        (useVaultStore.getState().variables ?? []).map((variable) => variable.key),
      );
      const live = keys.filter((key) => present.has(key));
      const result = await runSequential(
        live,
        (key) => updateVariable(key, { isSecret }),
        onProgress,
      );
      if (isSecret && result.succeeded.length > 0) {
        for (const key of result.succeeded) plaintextCache.current.delete(key);
        // Includes keys that had no cache entry, so a shown value is dropped
        // even when this instance never stored a stamp for it.
        reportEvicted(result.succeeded);
      }
      await refresh();
      if (result.succeeded.length > 0) {
        useVaultStore.getState().markRecentlyEdited(result.succeeded);
      }
      return result;
    },
    [refresh, reportEvicted],
  );

  const bulkDelete = useCallback(
    async (keys: string[], onProgress?: BulkProgress) => {
      const result = await runSequential(
        keys,
        (key) => deleteVariable(key),
        onProgress,
      );
      await refresh();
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
    bulkAssignToSet,
    bulkSetVisibility,
    bulkDelete,
  };
}
