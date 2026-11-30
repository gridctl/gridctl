import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { Link, useSearchParams } from 'react-router';
import { Bot, Loader2, Plug, Radio } from 'lucide-react';
import {
  fetchClients,
  fetchGlobalContext,
  fetchSessions,
  fetchWiringStatus,
  fetchAgentProjectionStatus,
  linkClient,
  unlinkClient,
} from '../../lib/api';
import { POLLING } from '../../lib/constants';
import { useContextStore } from '../../stores/useContextStore';
import { useRegistryStore } from '../../stores/useRegistryStore';
import { useStackStore } from '../../stores/useStackStore';
import { useAuthStore } from '../../stores/useAuthStore';
import { useListNav } from '../../hooks/useListNav';
import { useInterval } from '../../hooks/useInterval';
import { useGuardedLinkClick, useGuardedNavigate } from '../../hooks/useGuardedNavigate';
import { useNavigationGuard } from '../../hooks/useNavigationGuard';
import { leavesWorkspace } from '../../stores/useNavigationGuardStore';
import type { AgentProjectionStatus, ClientStatus, SessionEntry, WiringRow } from '../../types';
import { WORKSPACE_LABELS } from '../../types/workspace';
import { showToast } from '../ui/Toast';
import { Button } from '../ui/Button';
import { Popover } from '../ui/Popover';
import { describeError, isCancellation } from '../../lib/describeError';
import { EmptyState, FailedState } from '../ui/EmptyState';
import { WorkspaceHeader } from '../ui/WorkspaceHeader';
import { ResetDialog } from '../system/ResetDialog';
import { useUIStore } from '../../stores/useUIStore';
import { WorkspaceShell } from '../layout/WorkspaceShell';
import { ClientDetailPane } from '../connections/ClientDetailPane';
import { ConnectionsRail } from '../connections/ConnectionsRail';
import { ReviewDialog } from '../connections/ReviewDialog';
import {
  appliedChangesSummary,
  attributeSessions,
  clientHealth,
  isConnected,
  partitionClients,
  pendingOf,
  pendingSummary,
  sessionIdentity,
  sortClients,
  STATUS_GLOSSARY,
  unjoinedAgentSlugs,
  type StagedChanges,
} from '../connections/connectionsModel';
import { agentClientName, statusesByClient } from '../registry/agents/agentModel';

/**
 * Connections workspace: the per-client health hub. A resizable client
 * rail (attention-first) beside a selected-client detail pane answering
 * "what did gridctl configure on this client, and is it still true?" —
 * wiring ownership, context sync, agent projections, access scope, and
 * attributed live activity. Deliberately labeled Connections, not
 * Clients: per-client access scoping (the clients: block) lives in the
 * Tools workspace.
 *
 * Toggles stage changes locally; Apply opens a review dialog with a
 * per-client config diff (nothing is written until confirmed). The
 * staged bar spans the workspace because it batches changes across
 * clients, including unselected ones.
 */
export default function ConnectionsWorkspace() {
  const [searchParams, setSearchParams] = useSearchParams();
  const navigate = useGuardedNavigate();
  const clients = useStackStore((s) => s.clients);
  const sessionEntries = useStackStore((s) => s.sessionEntries);
  const contextDoc = useContextStore((s) => s.doc);
  const agentStatuses = useRegistryStore((s) => s.agentStatuses);

  const [wiringRows, setWiringRows] = useState<WiringRow[] | null>(null);
  const [healthError, setHealthError] = useState<string | null>(null);
  // clients defaults to [], which is also the loaded-empty value. This flag
  // starts true so the first paint is loading, not the teaching empty state,
  // and stays true until the in-flight health fetch settles.
  const [healthPending, setHealthPending] = useState(true);
  const [sessionsFailed, setSessionsFailed] = useState(false);
  const [staged, setStaged] = useState<StagedChanges>({});
  const [reviewing, setReviewing] = useState(false);
  const [applying, setApplying] = useState(false);
  // null means the user has not chosen. A click on the heading records the
  // choice for the life of this mount; it is not persisted.
  const [undetectedChoice, setUndetectedChoice] = useState<boolean | null>(null);
  const guardLink = useGuardedLinkClick();

  // ---- Data: wiring + agent projections + context, refreshed together. ----
  const resetDialogOpen = useUIStore((s) => s.resetDialogOpen);
  const authRequired = useAuthStore((s) => s.authRequired);
  const generation = useAuthStore((s) => s.generation);
  const lifetime = useRef<symbol | null>(null);
  const healthRequest = useRef<symbol | null>(null);

  useEffect(() => {
    lifetime.current = Symbol();
    return () => { lifetime.current = null; };
  }, []);

  const captureCurrent = useCallback(() => {
    const owner = lifetime.current;
    const credential = useAuthStore.getState().generation;
    return () => owner !== null && lifetime.current === owner &&
      useAuthStore.getState().generation === credential && !useAuthStore.getState().authRequired;
  }, []);

  const refreshHealth = useCallback(async () => {
    const current = captureCurrent();
    if (!current()) return;
    // Keep the previous healthError until these results land. Clearing it
    // here replaced a failed no-clients pane with the teaching empty state
    // for the whole retry, and flipped the Ownership badge back to "loading".
    setHealthPending(true);
    const request = Symbol();
    healthRequest.current = request;
    const results = await Promise.allSettled([
      fetchWiringStatus(),
      fetchAgentProjectionStatus(),
      fetchGlobalContext(),
      fetchClients(),
    ]);
    if (!current() || healthRequest.current !== request) return;
    setHealthError(firstHealthError(results));
    setHealthPending(false);
    if (results[0].status === 'fulfilled') setWiringRows(results[0].value);
    if (results[1].status === 'fulfilled') {
      useRegistryStore.getState().setAgentStatuses(results[1].value);
    }
    if (results[2].status === 'fulfilled') {
      useContextStore.getState().setDoc(results[2].value);
    } else {
      useContextStore.setState({ error: 'Failed to load context' });
    }
    if (results[3].status === 'fulfilled') {
      useStackStore.getState().setClients(results[3].value);
    }
  }, [captureCurrent]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- refreshHealth marks the fetch in flight before its first await; result writes happen after the fetches resolve
    void refreshHealth();
  }, [refreshHealth, authRequired, generation]);

  // Sessions poll into the shared store slice; StatusBar reads the same
  // array while it is loaded, so the two counts cannot diverge. Cleared
  // on unmount so the status bar falls back to the status-poll count
  // (the backend keeps the two equal by construction).
  const loadSessions = useCallback(async () => {
    const current = captureCurrent();
    if (!current()) return;
    try {
      const res = await fetchSessions();
      if (!current()) return;
      setSessionsFailed(false);
      useStackStore
        .getState()
        .setSessionEntries(
          res.entries ?? res.sessions?.map((id) => ({ id, generation: 'handshake' })) ?? [],
        );
    } catch {
      // A failed fetch is its own fact, distinct from "still loading":
      // the pane says unavailable, and the store slice stays null so
      // the status bar keeps its honest status-poll fallback.
      if (current()) setSessionsFailed(true);
    }
  }, [captureCurrent]);

  useInterval(loadSessions, POLLING.SESSIONS, { enabled: !authRequired });

  useEffect(() => {
    return () => {
      useStackStore.getState().setSessionEntries(null);
    };
  }, []);

  // ---- Health join + ordering. ----
  const contextClients = contextDoc?.clients ?? null;
  const healthOf = useCallback(
    (slug: string) => clientHealth(slug, wiringRows, contextClients, agentStatuses),
    [wiringRows, contextClients, agentStatuses],
  );
  const sorted = useMemo(() => sortClients(clients, healthOf), [clients, healthOf]);

  const attentionOnly = searchParams.get('attention') === '1';
  const setAttentionOnly = useCallback(
    (on: boolean) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          if (on) next.set('attention', '1');
          else next.delete('attention');
          return next;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  // ---- Selection URL state (?client=), with the shipped deep-link
  // contract: wait for the load, toast-and-clear on a miss. ----
  const selectedParam = searchParams.get('client');
  const setSelectedSlug = useCallback(
    (slug: string | null) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          if (slug) next.set('client', slug);
          else next.delete('client');
          return next;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const lastResolvedRef = useRef<string | null>(null);
  useEffect(() => {
    if (!selectedParam) {
      lastResolvedRef.current = null;
      return;
    }
    if (lastResolvedRef.current === selectedParam || clients.length === 0) return;
    lastResolvedRef.current = selectedParam;
    if (!clients.some((c) => c.slug === selectedParam)) {
      showToast('error', `Client "${selectedParam}" not found`);
      setSelectedSlug(null);
    }
  }, [selectedParam, clients, setSelectedSlug]);

  // ?spotlight=unlinked (the wizard's Client Link route): select the
  // first detected-but-unlinked client, then drop the param.
  useEffect(() => {
    if (searchParams.get('spotlight') !== 'unlinked' || clients.length === 0) return;
    const target = sorted.find((c) => c.detected && !isConnected(c));
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.delete('spotlight');
        if (target) next.set('client', target.slug);
        return next;
      },
      { replace: true },
    );
  }, [searchParams, clients, sorted, setSearchParams]);

  // Default selection when no param: first attention client, else first
  // connected, else first detected-unlinked.
  const selectedSlug = useMemo(() => {
    if (selectedParam && clients.some((c) => c.slug === selectedParam)) return selectedParam;
    const fallback =
      sorted.find((c) => healthOf(c.slug).attention) ??
      sorted.find((c) => isConnected(c)) ??
      sorted.find((c) => c.detected);
    return fallback?.slug ?? null;
  }, [selectedParam, clients, sorted, healthOf]);

  // Pin the resolved default into ?client= once per mount: the fallback
  // recomputes from health, so without pinning, an inline action that
  // clears a client's drift would silently switch the pane to a
  // different client while the user reads the result.
  const promotedDefaultRef = useRef(false);
  useEffect(() => {
    if (promotedDefaultRef.current || selectedParam || clients.length === 0) return;
    if (searchParams.get('spotlight')) return; // the spotlight effect owns selection
    if (!selectedSlug) return;
    promotedDefaultRef.current = true;
    setSelectedSlug(selectedSlug);
  }, [selectedParam, clients.length, searchParams, selectedSlug, setSelectedSlug]);

  // Attention filter first, then partition. A grouped client is not in the
  // navigation list while the group is collapsed, so arrow keys cannot land
  // on a row that is not rendered. selectedIndex stays -1 in that case:
  // useListNav sends ArrowDown to the first visible row and ArrowUp to the last.
  const filteredClients = useMemo(
    () =>
      attentionOnly
        ? sorted.filter((c) => healthOf(c.slug).attention || c.slug === selectedSlug)
        : sorted,
    [attentionOnly, sorted, healthOf, selectedSlug],
  );
  const { leading, undetected } = useMemo(
    () => partitionClients(filteredClients, healthOf, staged),
    [filteredClients, healthOf, staged],
  );
  const selectedIsUndetected = undetected.some((c) => c.slug === selectedSlug);
  const undetectedOpen = undetectedChoice ?? (leading.length === 0 || selectedIsUndetected);
  const navClients = undetectedOpen ? [...leading, ...undetected] : leading;

  // A user-driven selection change records "open" when the group is open by
  // default and the user has not chosen yet, so leaving a deep-linked grouped
  // client does not collapse the group. Default selection and spotlight keep
  // calling setSelectedSlug directly.
  const selectFromUser = useCallback(
    (slug: string | null) => {
      setUndetectedChoice((choice) => (choice === null && undetectedOpen ? true : choice));
      setSelectedSlug(slug);
    },
    [undetectedOpen, setSelectedSlug],
  );
  const toggleUndetected = useCallback(() => {
    setUndetectedChoice(!undetectedOpen);
  }, [undetectedOpen]);

  // ---- Keyboard: arrows/j/k through the rail, Esc clears selection.
  // useListNav already ignores keypresses inside dialogs and inputs. ----
  const selectedIndex = navClients.findIndex((c) => c.slug === selectedSlug);
  useListNav({
    itemCount: navClients.length,
    selectedIndex,
    setSelectedIndex: (i) => {
      const c = navClients[i];
      if (c) selectFromUser(c.slug);
    },
    onEscape: selectedParam ? () => selectFromUser(null) : undefined,
  });

  // ---- Staged connection changes (unchanged model). ----
  const changes = useMemo(
    () =>
      clients
        .filter((c) => c.slug in staged && staged[c.slug] !== isConnected(c))
        .map((c) => ({ client: c, enable: staged[c.slug] })),
    [clients, staged],
  );
  const pendingBar = pendingSummary(sorted, staged, changes.length);

  // A reset ends in a full reload, which must not raise the leave prompt.
  useNavigationGuard({
    dirty: changes.length > 0 && !resetDialogOpen,
    label: `${changes.length} staged connection change${changes.length === 1 ? '' : 's'}`,
    blocks: (to) => leavesWorkspace(to, 'connections'),
    onDiscard: () => setStaged({}),
  });

  const toggle = useCallback((c: ClientStatus) => {
    setStaged((prev) => {
      const current = isConnected(c);
      const desired = !(c.slug in prev ? prev[c.slug] : current);
      const next = { ...prev };
      if (desired === current) {
        delete next[c.slug];
      } else {
        next[c.slug] = desired;
      }
      return next;
    });
  }, []);

  const apply = useCallback(async () => {
    const current = captureCurrent();
    if (!current()) return;
    const owner = lifetime.current;
    setApplying(true);
    const failed = new Set<string>();
    const succeeded: { name: string; enable: boolean }[] = [];
    try {
      for (const { client, enable } of changes) {
        try {
          if (enable) {
            await linkClient(client.slug);
          } else {
            await unlinkClient(client.slug);
          }
          succeeded.push({ name: client.name, enable });
        } catch (err) {
          if (!current()) return;
          if (isCancellation(err)) return;
          failed.add(client.slug);
          showToast('error', `${client.name}: ${describeError(err, enable ? 'Link' : 'Unlink').text}`);
        }
        if (!current()) return;
      }
      if (succeeded.length > 0) {
        showToast('success', appliedChangesSummary(succeeded));
      }
      // Failed changes stay staged so they remain visible for retry; applied
      // ones clear (the refresh below picks up their new server state).
      setStaged((prev) =>
        Object.fromEntries(Object.entries(prev).filter(([slug]) => failed.has(slug))),
      );
      setReviewing(false);
      await refreshHealth();
    } finally {
      if (lifetime.current === owner) setApplying(false);
    }
  }, [changes, refreshHealth, captureCurrent]);

  // ---- Session attribution + agent-slug join accounting. ----
  const slugSet = useMemo(() => new Set(clients.map((c) => c.slug)), [clients]);
  const attributed = useMemo(
    () => attributeSessions(sessionEntries, slugSet),
    [sessionEntries, slugSet],
  );
  const agentsByClient = useMemo(() => statusesByClient(agentStatuses), [agentStatuses]);
  // Agent targets with no client row (copilot's global agents dir is the
  // documented case): surfaced as their own strip, never silently dropped.
  const unjoinedAgents = useMemo(
    () => unjoinedAgentSlugs(agentStatuses, slugSet),
    [agentStatuses, slugSet],
  );

  const selectedClient = useMemo(
    () => clients.find((c) => c.slug === selectedSlug) ?? null,
    [clients, selectedSlug],
  );

  const loadState = clients.length > 0
    ? 'loaded'
    : healthError
      ? 'failed'
      : healthPending
        ? 'loading'
        : 'empty';
  // backdrop-blur makes this header its own stacking context. Without a
  // z-index the Status key panel paints under the positioned body. z-raised
  // stays below the shell header, so that header's popover still wins.
  // isolate on the loaded body keeps a narrow-screen drawer (z-header) from
  // escaping that body and covering the panel.
  const header = (
    <WorkspaceHeader
      title={WORKSPACE_LABELS.connections}
      className="relative z-raised"
      summary={
        loadState === 'loaded' ? (
          <span className="font-mono">
            {clients.filter((c) => c.linked).length} linked · {clients.filter((c) => c.detected).length} detected · access scoping lives in{' '}
            <Link
              to="/tools"
              className="text-primary hover:underline"
              onClick={(event) => guardLink(event, '/tools')}
            >
              Tools
            </Link>
          </span>
        ) : loadState === 'empty' ? (
          <span className="font-mono">No clients reported</span>
        ) : undefined
      }
      actions={<StatusKeyButton />}
    />
  );

  if (loadState !== 'loaded') {
    return (
      <div className="absolute inset-0 flex flex-col bg-background text-text-primary overflow-hidden">
        {header}
        <div className="flex-1 min-h-0">
          {loadState === 'failed' ? (
            <FailedState
              feature="Connections"
              message={healthError ?? undefined}
              onRetry={() => void refreshHealth()}
            />
          ) : loadState === 'loading' ? (
            <EmptyState
              icon={Loader2}
              iconClassName="animate-spin"
              tone="primary"
              title="Loading connections…"
              description="Fetching client and wiring status from the gateway."
            />
          ) : (
            <EmptyState
              icon={Plug}
              tone="primary"
              title="No clients available"
              description="The gateway reported no clients."
              onRetry={() => void refreshHealth()}
            />
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="absolute inset-0 flex flex-col bg-background text-text-primary overflow-hidden">
      {header}

      <div className="flex-1 min-h-0 relative isolate">
        <WorkspaceShell
          workspace="connections"
          defaultLeftPct={26}
          minLeftPx={240}
          leftKey={selectedSlug}
          left={
            <ConnectionsRail
              leading={leading}
              undetected={undetected}
              undetectedOpen={undetectedOpen}
              onToggleUndetected={toggleUndetected}
              staged={staged}
              totalCount={clients.length}
              activeSlug={selectedSlug}
              onSelect={selectFromUser}
              healthOf={healthOf}
              hasLiveActivity={(slug) => (attributed.bySlug.get(slug)?.length ?? 0) > 0}
              desiredOf={(c) => (c.slug in staged ? staged[c.slug] : isConnected(c))}
              onToggle={toggle}
              attentionOnly={attentionOnly}
              onToggleAttention={() => setAttentionOnly(!attentionOnly)}
            />
          }
        >
          <div className="h-full flex flex-col overflow-hidden">
            <div className="flex-1 min-h-0 overflow-hidden">
              <ClientDetailPane
                client={selectedClient}
                pending={selectedClient ? pendingOf(selectedClient, staged) : null}
                health={selectedSlug ? healthOf(selectedSlug) : { attention: false, reasons: [] }}
                wiringRows={
                  wiringRows === null
                    ? null
                    : wiringRows.filter((r) => r.client === selectedSlug)
                }
                contextClient={
                  (contextClients ?? []).find((c) => c.slug === selectedSlug) ?? null
                }
                agentRows={selectedSlug ? agentsByClient.get(selectedSlug) ?? [] : []}
                sessions={
                  sessionEntries === null
                    ? null
                    : selectedSlug
                      ? attributed.bySlug.get(selectedSlug) ?? []
                      : []
                }
                sessionsFailed={sessionsFailed}
                healthFailed={healthError !== null}
                onRefresh={refreshHealth}
                onReviewContext={() => {
                  const target = selectedSlug
                    ? `/library?kind=context&client=${encodeURIComponent(selectedSlug)}`
                    : '/library?kind=context';
                  navigate(target);
                }}
              />
            </div>
            {unjoinedAgents.length > 0 && (
              <UnjoinedAgentsStrip
                slugs={unjoinedAgents}
                agentsByClient={agentsByClient}
              />
            )}
            {attributed.unattributed.length > 0 && (
              <UnattributedSessionsStrip sessions={attributed.unattributed} />
            )}
          </div>
        </WorkspaceShell>
      </div>

      <DangerZoneStrip onOpen={() => useUIStore.getState().setResetDialogOpen(true)} />

      {changes.length > 0 && (
        <div role="status" className="flex-shrink-0 border-t border-border-subtle bg-surface px-6 py-3">
          <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
            <p className="min-w-0 flex-1 text-xs text-text-secondary">
              {pendingBar}
            </p>
            <div className="ml-auto flex items-center gap-2">
              <button
                onClick={() => setStaged({})}
                className="px-3 py-1.5 text-xs rounded-lg text-text-secondary hover:bg-surface-highlight/50"
              >
                Discard
              </button>
              <button
                onClick={() => setReviewing(true)}
                className="px-3 py-1.5 text-xs rounded-lg bg-primary/10 text-primary border border-primary/30 hover:bg-primary/20"
              >
                Review &amp; Apply
              </button>
            </div>
          </div>
        </div>
      )}

      {reviewing && (
        <ReviewDialog
          changes={changes}
          applying={applying}
          onApply={apply}
          onClose={() => setReviewing(false)}
        />
      )}

      <ResetDialog
        isOpen={resetDialogOpen}
        onClose={() => useUIStore.getState().setResetDialogOpen(false)}
      />
    </div>
  );
}

/**
 * The quiet entry point for the machine-wide reset. It stays at the bottom
 * of the page, never in header chrome: the most destructive verb in the
 * product must be sought out, not stumbled into from ever-present chrome.
 */
function DangerZoneStrip({ onOpen }: { onOpen: () => void }) {
  return (
    <section
      aria-label="Danger zone"
      className="flex-shrink-0 mx-4 mb-2 mt-1 rounded-md border border-status-error/40 bg-surface px-3 py-1.5"
    >
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className="text-2xs font-medium text-status-error">Danger zone</span>
        <span className="text-2xs text-text-muted">
          Remove everything gridctl placed on this machine.
        </span>
        <Button variant="outline-danger" size="sm" className="ml-auto" onClick={onOpen}>
          Reset gridctl…
        </Button>
      </div>
    </section>
  );
}

function StatusKeyButton() {
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  return (
    <div className="relative">
      <button
        ref={triggerRef}
        type="button"
        onClick={() => setOpen((value) => !value)}
        aria-haspopup="dialog"
        aria-expanded={open}
        className="h-7 px-2.5 text-2xs font-medium rounded-md border border-border/50 text-text-secondary hover:text-text-primary hover:bg-surface-highlight/50 focus-visible:-outline-offset-2"
      >
        Status key
      </button>
      <Popover
        open={open}
        onClose={() => setOpen(false)}
        triggerRef={triggerRef}
        aria-label="Status key"
        className="absolute right-0 top-full mt-1 w-80 max-h-80 overflow-y-auto p-3"
      >
        {STATUS_GLOSSARY.map((group) => (
          <div key={group.heading} className="mb-3 last:mb-0">
            <p className="mb-1 text-3xs uppercase tracking-wider text-text-muted">{group.heading}</p>
            <dl className="space-y-1">
              {group.entries.map((entry) => (
                <div key={entry.term} className="text-2xs leading-snug">
                  <dt className="inline font-medium text-text-primary">{entry.term}</dt>
                  <dd className="inline text-text-secondary"> {entry.definition}</dd>
                </div>
              ))}
            </dl>
          </div>
        ))}
      </Popover>
    </div>
  );
}

function firstHealthError(
  results: Array<PromiseSettledResult<unknown>>,
): string | null {
  for (const index of [0, 1, 3]) {
    const result = results[index];
    if (!result || result.status !== 'rejected') continue;
    return result.reason instanceof Error ? result.reason.message : 'Request failed';
  }
  return null;
}

/**
 * Agent projections targeting surfaces that are not linkable clients
 * (copilot's global agents directory is the documented case). They have
 * no rail row to live under, so they get their own strip — never
 * silently dropped from the hub.
 */
function UnjoinedAgentsStrip({
  slugs,
  agentsByClient,
}: {
  slugs: string[];
  agentsByClient: Map<string, AgentProjectionStatus[]>;
}) {
  const navigate = useGuardedNavigate();
  const [expanded, setExpanded] = useState(false);
  const total = slugs.reduce((n, s) => n + (agentsByClient.get(s)?.length ?? 0), 0);
  return (
    <div className="flex-shrink-0 border-t border-border-subtle bg-surface/40">
      <button
        onClick={() => setExpanded((e) => !e)}
        aria-expanded={expanded}
        className="w-full flex items-center gap-2 px-5 py-2 text-left hover:bg-surface-highlight/40 transition-colors"
      >
        <Bot size={12} className="text-text-muted flex-shrink-0" aria-hidden="true" />
        <span className="text-2xs text-text-muted">
          {total} agent projection{total === 1 ? '' : 's'} on non-client targets (
          {slugs.map(agentClientName).join(', ')})
        </span>
      </button>
      {expanded && (
        <ul className="px-5 pb-2 max-h-40 overflow-y-auto scrollbar-dark">
          {slugs.flatMap((slug) =>
            (agentsByClient.get(slug) ?? []).map((row) => (
              <li key={`${slug}:${row.agent}`} className="flex items-center gap-2 py-0.5">
                <span className="text-3xs text-text-muted w-28 truncate flex-shrink-0">
                  {agentClientName(slug)}
                </span>
                <button
                  onClick={() =>
                    navigate(`/library?kind=agent&selected=${encodeURIComponent(row.agent)}`)
                  }
                  title={`Open ${row.agent} in the Library`}
                  className="text-xs font-mono text-text-secondary hover:text-primary transition-colors truncate"
                >
                  {row.agent}
                </button>
                <span className="text-3xs text-text-muted ml-auto">{row.state}</span>
              </li>
            )),
          )}
        </ul>
      )}
    </div>
  );
}

/**
 * Sessions the UI cannot attribute to a linked client, in their own
 * honest bucket with synthesized identities — never force-matched to a
 * guess, never silently dropped.
 */
function UnattributedSessionsStrip({ sessions }: { sessions: SessionEntry[] }) {
  const [expanded, setExpanded] = useState(false);
  return (
    <div className="flex-shrink-0 border-t border-border-subtle bg-surface/40">
      <button
        onClick={() => setExpanded((e) => !e)}
        aria-expanded={expanded}
        className="w-full flex items-center gap-2 px-5 py-2 text-left hover:bg-surface-highlight/40 transition-colors"
      >
        <Radio size={12} className="text-text-muted flex-shrink-0" aria-hidden="true" />
        <span className="text-2xs text-text-muted">
          {sessions.length} session{sessions.length === 1 ? '' : 's'} not matched to a linked client
        </span>
      </button>
      {expanded && (
        <ul className="px-5 pb-2 max-h-40 overflow-y-auto scrollbar-dark">
          {sessions.map((s) => (
            <li key={s.id} className="flex justify-between items-center py-0.5">
              <span className="text-xs font-mono text-text-secondary truncate max-w-[260px]" title={s.id}>
                {sessionIdentity(s)}
              </span>
              <span className="text-3xs px-2 py-0.5 rounded-md font-mono font-medium uppercase tracking-wider bg-secondary/10 text-secondary">
                {s.generation}
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
