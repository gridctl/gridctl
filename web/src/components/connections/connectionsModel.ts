import type {
  AgentProjectionStatus,
  ClientStatus,
  SessionEntry,
  WiringRow,
} from '../../types';
import type { ClientUnlinkPreview, ContextClientStatus } from '../../lib/api';
import type { BadgeTone } from '../ui/Badge';

// Desired connection state per slug, staged locally until Apply. Only
// slugs whose desired state differs from the current state are present.
export type StagedChanges = Record<string, boolean>;

// The toggle reflects "connected in any sense": linked (an entry exists in
// the client config, however it got there) or declared in the stack's
// link: block. Toggling ON an already-linked client adopts it into link:;
// the Declared badge still distinguishes declared from merely linked.
export function isConnected(c: ClientStatus): boolean {
  return c.linked || Boolean(c.declared);
}

export type PendingAction = 'link' | 'unlink';

export interface ClientBadge {
  label: string;
  tone: BadgeTone;
  className?: string;
}

// A staged desired state that differs from the current one. Absent, or equal
// to the current state, is not pending.
export function pendingOf(client: ClientStatus, staged: StagedChanges): PendingAction | null {
  if (!(client.slug in staged) || staged[client.slug] === isConnected(client)) return null;
  return staged[client.slug] ? 'link' : 'unlink';
}

const PENDING_BADGE_CLASS = 'border border-dashed border-primary/60';

export function clientBadges(
  client: ClientStatus,
  pending?: PendingAction | null,
): ClientBadge[] {
  const badges: ClientBadge[] = [];
  if (client.linked) badges.push({ label: 'Linked', tone: 'success' });
  if (client.declared) badges.push({ label: 'Declared', tone: 'primary' });
  if (client.drifted) badges.push({ label: 'Drifted', tone: 'warning' });
  if (client.detected && !client.linked) badges.push({ label: 'Detected', tone: 'neutral' });
  if (!client.detected) badges.push({ label: 'Not detected', tone: 'neutral' });
  if (pending === 'link' || pending === 'unlink') {
    badges.push({
      label: pending === 'link' ? 'Pending link' : 'Pending unlink',
      tone: 'neutral',
      className: PENDING_BADGE_CLASS,
    });
  }
  return badges;
}

// Wiring states that need a human decision. `missing` is excluded: a
// detected-but-never-linked client is an opportunity, not a problem.
export const WIRING_ATTENTION = new Set(['stale', 'drifted', 'target-missing', 'foreign']);
const CONTEXT_ATTENTION = new Set(['stale', 'drifted', 'target-missing']);
const AGENT_ATTENTION = new Set(['stale', 'drifted', 'target-missing']);

/** One client's joined ownership health across the projection domains.
 *  Ownership only — live connectivity is a separate axis and must never
 *  fold into this. */
export interface ClientHealth {
  attention: boolean;
  /** Human-readable reasons, one per drifting domain, in display order. */
  reasons: string[];
}

/**
 * clientHealth joins wiring rows, context client states, and agent
 * projection rows for one slug. The sources use different keys
 * (wiring/context by provisioner slug; agent targets have one documented
 * non-provisioner exception, copilot), so the join is by string slug and
 * rows that fail to join for OTHER slugs are the caller's concern
 * (surfaced via unjoinedAgentSlugs), never silently dropped.
 */
export function clientHealth(
  slug: string,
  wiring: WiringRow[] | null,
  contextClients: ContextClientStatus[] | null,
  agentStatuses: AgentProjectionStatus[] | null,
): ClientHealth {
  const reasons: string[] = [];

  const wiringHits = (wiring ?? []).filter(
    (r) => r.client === slug && WIRING_ATTENTION.has(r.state),
  );
  if (wiringHits.length > 0) {
    reasons.push(`wiring ${wiringHits[0].state}`);
  }

  const ctx = (contextClients ?? []).find((c) => c.slug === slug);
  if (ctx && CONTEXT_ATTENTION.has(ctx.state)) {
    reasons.push(`context ${ctx.state}`);
  }

  const agentHits = (agentStatuses ?? []).filter(
    (s) => s.client === slug && AGENT_ATTENTION.has(s.state),
  );
  if (agentHits.length > 0) {
    reasons.push(
      `${agentHits.length} agent projection${agentHits.length === 1 ? '' : 's'} ${agentHits[0].state}`,
    );
  }

  return { attention: reasons.length > 0, reasons };
}

/** Agent-status slugs that join no known client slug. The copilot target
 *  is a documented non-provisioner surface and lands here by design;
 *  anything else appearing is vocabulary drift worth surfacing. */
export function unjoinedAgentSlugs(
  agentStatuses: AgentProjectionStatus[] | null,
  clientSlugs: Set<string>,
): string[] {
  const out = new Set<string>();
  for (const s of agentStatuses ?? []) {
    if (!clientSlugs.has(s.client)) out.add(s.client);
  }
  return [...out].sort();
}

/** Rail ordering: attention first, then connected, then detected, then
 *  the rest; name-alphabetical within each tier. */
export function sortClients(
  clients: ClientStatus[],
  healthOf: (slug: string) => ClientHealth,
): ClientStatus[] {
  const tier = (c: ClientStatus) => {
    if (healthOf(c.slug).attention) return 0;
    if (isConnected(c)) return 1;
    if (c.detected) return 2;
    return 3;
  };
  return [...clients].sort(
    (a, b) => tier(a) - tier(b) || a.name.localeCompare(b.name),
  );
}

// A client is grouped only when it is undetected, unconnected, quiet, and
// unstaged. Order within each part is the order sortClients already produced.
export function partitionClients(
  sorted: ClientStatus[],
  healthOf: (slug: string) => ClientHealth,
  staged: StagedChanges,
): { leading: ClientStatus[]; undetected: ClientStatus[] } {
  const leading: ClientStatus[] = [];
  const undetected: ClientStatus[] = [];
  for (const client of sorted) {
    const grouped =
      !client.detected &&
      !isConnected(client) &&
      !healthOf(client.slug).attention &&
      pendingOf(client, staged) === null;
    if (grouped) undetected.push(client);
    else leading.push(client);
  }
  return { leading, undetected };
}

// Rail-ordered pending bar. count is changes.length (registry order); the
// names follow sorted, which is the order the rail shows.
export function pendingSummary(
  sorted: ClientStatus[],
  staged: StagedChanges,
  count: number,
): string {
  const parts: string[] = [];
  for (const client of sorted) {
    const action = pendingOf(client, staged);
    if (action) parts.push(`${action} ${client.name}`);
  }
  const noun = count === 1 ? 'change' : 'changes';
  return `${count} pending ${noun}: ${parts.join(', ')}`;
}

export interface StatusGlossaryEntry {
  term: string;
  definition: string;
}

export interface StatusGlossaryGroup {
  heading: string;
  entries: StatusGlossaryEntry[];
}

// One line each. Badge terms match clientBadges; wiring terms match
// `gridctl project status --kind wiring` and the confirm-dialog copy.
export const STATUS_GLOSSARY: StatusGlossaryGroup[] = [
  {
    heading: 'Client badges',
    entries: [
      { term: 'Linked', definition: "this client's config has a gridctl gateway entry." },
      { term: 'Declared', definition: "the stack's link: block lists this client." },
      { term: 'Detected', definition: 'the client is installed here but has no gateway entry.' },
      { term: 'Not detected', definition: 'gridctl found no installation of this client on this machine.' },
      { term: 'Drifted', definition: 'the gateway entry was edited after gridctl wrote it.' },
      { term: 'Pending link', definition: 'staged here and not written until you review and apply.' },
      { term: 'Pending unlink', definition: 'staged here and not written until you review and apply.' },
    ],
  },
  {
    heading: 'Wiring states',
    entries: [
      { term: 'in-sync', definition: 'the entry matches what gridctl recorded and would write.' },
      { term: 'stale', definition: 'the entry differs from what gridctl would write now.' },
      { term: 'drifted', definition: 'the entry was edited since gridctl wrote it.' },
      { term: 'target-missing', definition: 'the entry or the whole config file is gone.' },
      {
        term: 'foreign',
        definition:
          'a gridctl-named entry that gridctl never recorded, such as a link made before ownership tracking.',
      },
      { term: 'missing', definition: 'the client is detected but not linked.' },
    ],
  },
  {
    heading: 'Actions',
    entries: [
      { term: 'Adopt', definition: 'record the entry as it stands as gridctl-owned; the file is not changed.' },
      { term: 'Re-link', definition: 'rewrite the entry from the gateway.' },
      { term: 'Overwrite', definition: 'replace an edited or foreign entry after backing it up.' },
    ],
  },
];

export interface AttributedSessions {
  /** Sessions per client slug, joined on the normalized accessId. */
  bySlug: Map<string, SessionEntry[]>;
  /** Sessions whose identity matches no known client slug. Presented as
   *  their own bucket, never force-matched to a guess. */
  unattributed: SessionEntry[];
}

/** attributeSessions joins live session entries to client slugs by the
 *  backend-normalized accessId. */
export function attributeSessions(
  entries: SessionEntry[] | null,
  clientSlugs: Set<string>,
): AttributedSessions {
  const bySlug = new Map<string, SessionEntry[]>();
  const unattributed: SessionEntry[] = [];
  for (const e of entries ?? []) {
    if (e.accessId && clientSlugs.has(e.accessId)) {
      const list = bySlug.get(e.accessId);
      if (list) list.push(e);
      else bySlug.set(e.accessId, [e]);
    } else {
      unattributed.push(e);
    }
  }
  return { bySlug, unattributed };
}

/** Synthesized display identity for a session the UI cannot attribute:
 *  clientInfo when the client supplied one, else generation plus a short
 *  ID — never a bare "unknown". */
export function sessionIdentity(e: SessionEntry): string {
  if (e.clientName) {
    return e.clientVersion ? `${e.clientName} ${e.clientVersion}` : e.clientName;
  }
  return `${e.generation} · ${e.id.slice(0, 8)}`;
}

export interface UnlinkPreviewNote {
  tone: 'info' | 'warning' | 'error';
  text: string;
  detail?: string;
  remediation?: string;
}

// unlinkPreviewNote is the extra line an unlink card shows when the diff
// alone would misstate what Apply does. A real config change needs nothing
// extra. The link: declaration is mentioned only when it is declared.
export function unlinkPreviewNote(preview: ClientUnlinkPreview): UnlinkPreviewNote | null {
  const declared = preview.declared;
  switch (preview.action) {
    case 'would-remove':
      if ((preview.before ?? '') !== (preview.after ?? '')) return null;
      return {
        tone: 'info',
        text: declared
          ? "The entry is already gone from this client's config. Only the ownership record and the link: declaration are removed."
          : "The entry is already gone from this client's config. Only the ownership record is removed.",
      };
    case 'not-linked':
      if (declared) {
        return {
          tone: 'info',
          text: "No gateway entry in this client's config. Only the link: declaration is removed.",
        };
      }
      return {
        tone: 'warning',
        text: 'This client is neither linked nor declared. Apply will report an error for it.',
      };
    case 'not-detected':
      return {
        tone: declared ? 'info' : 'warning',
        text: declared
          ? 'This client is not installed here. Any ownership record gridctl holds for it and the link: declaration are removed.'
          : 'This client is not installed here. Any ownership record gridctl holds for it is removed. Apply reports an error if gridctl holds no record.',
      };
    case 'skipped-foreign':
    case 'skipped-drift':
      return {
        tone: 'warning',
        text: 'This unlink will be refused.',
        detail: preview.detail,
        remediation: preview.remediation,
      };
    case 'error':
      return { tone: 'error', text: preview.detail || 'Unlink preview failed.' };
    default:
      return null;
  }
}

// unsyncConsequence describes what Unsync does to this client's projected
// context. Multi-file mode deletes each projected rule file, not one path.
export function unsyncConsequence(client: ContextClientStatus): string {
  if (client.mode === 'multi-file') {
    return 'gridctl deletes each rule file it projected for this client. Files it did not write are left alone. Backups go under ~/.gridctl/project-backups/context/.';
  }
  switch (client.strategy) {
    case 'dedicated-file':
      return 'gridctl deletes this file. A timestamped backup is written beside it first.';
    case 'import-shim':
    case 'block':
      return 'gridctl removes its managed section and leaves the rest of the file. If gridctl created the file and nothing else remains, the file is deleted. A timestamped backup is written beside it first.';
    default:
      return 'gridctl removes what it manages in this file after a backup.';
  }
}

export function unsyncDriftWarning(): string {
  return 'The content was edited after gridctl wrote it, and those edits are removed with it and kept only in the backup.';
}

export function syncActionText(action: string, error?: string): string {
  switch (action) {
    case 'would-create':
      return 'will be created';
    case 'would-update':
      return 'will be updated';
    case 'would-remove':
      return 'will be removed';
    case 'unchanged':
      return 'already up to date';
    case 'skipped-drift':
      return 'skipped: edited since last sync';
    case 'error':
      return error || 'error';
    default:
      return action;
  }
}

// appliedChangesSummary names succeeded Apply actions. The first verb is
// capitalized; at most four clients are listed, then "and N more".
export function appliedChangesSummary(items: { name: string; enable: boolean }[]): string {
  const phrases = items.map((item, index) => {
    const verb = item.enable ? 'linked' : 'unlinked';
    const word = index === 0 ? verb.charAt(0).toUpperCase() + verb.slice(1) : verb;
    return `${word} ${item.name}`;
  });
  if (phrases.length <= 4) return phrases.join(', ');
  const extra = phrases.length - 4;
  return `${phrases.slice(0, 4).join(', ')}, and ${extra} more`;
}
