import { createElement, useId } from 'react';
import { CheckCircle2, ChevronDown, ChevronRight, ShieldAlert } from 'lucide-react';
import { cn } from '../../lib/cn';
import { getClientIcon } from '../../lib/clientIcons';
import type { ClientStatus } from '../../types';
import { Badge } from '../ui/Badge';
import { Switch } from '../ui/Switch';
import { listNavProps, listNavRowProps } from '../../hooks/useListNav';
import {
  clientBadges,
  isConnected,
  pendingOf,
  type ClientHealth,
  type PendingAction,
  type StagedChanges,
} from './connectionsModel';

// ClientBrandIcon resolves the brand mark per render via createElement so no
// component value is created during render (react-hooks/static-components).
export function ClientBrandIcon({ slug, size }: { slug: string; size?: number }) {
  return createElement(getClientIcon(slug), { size });
}

export function ClientBadgeList({
  client,
  pending,
}: {
  client: ClientStatus;
  pending?: PendingAction | null;
}) {
  return (
    <span className="flex items-center gap-1">
      {clientBadges(client, pending).map((badge) => (
        <Badge key={badge.label} tone={badge.tone} className={badge.className}>
          {badge.label}
        </Badge>
      ))}
    </span>
  );
}

/** The inline connect toggle, unchanged from the single-column page:
 *  toggling connectivity is the one action users take without opening
 *  detail, and the switch is muscle memory. */
export function ConnectToggle({
  client,
  desired,
  onToggle,
  describedBy,
}: {
  client: ClientStatus;
  desired: boolean;
  onToggle: () => void;
  describedBy?: string;
}) {
  const canLink = client.detected;
  const staged = desired !== isConnected(client);
  const disabled = !canLink && !desired && !staged;
  return (
    <Switch
      checked={desired}
      onChange={() => onToggle()}
      label={`Link ${client.name}`}
      disabled={disabled}
      disabledReason={!canLink && !desired ? 'Client not detected on this machine' : undefined}
      describedBy={disabled ? describedBy : undefined}
      onClick={(e) => e.stopPropagation()}
    />
  );
}

interface ConnectionsRailProps {
  /** Attention-filtered clients that stay above the undetected group. */
  leading: ClientStatus[];
  /** Attention-filtered clients collapsed under the undetected heading. */
  undetected: ClientStatus[];
  undetectedOpen: boolean;
  onToggleUndetected: () => void;
  staged?: StagedChanges;
  totalCount: number;
  activeSlug: string | null;
  onSelect: (slug: string) => void;
  healthOf: (slug: string) => ClientHealth;
  hasLiveActivity: (slug: string) => boolean;
  desiredOf: (client: ClientStatus) => boolean;
  onToggle: (client: ClientStatus) => void;
  attentionOnly: boolean;
  onToggleAttention: () => void;
}

const UNDETECTED_REASON =
  'gridctl did not find these clients on this machine. Install a client and refresh this page to link it.';

/**
 * Left rail of the Connections hub: one row per client with brand icon,
 * link badges, an ownership attention glyph, a quiet live-activity dot,
 * and the inline connect toggle. Attention filter mirrors PinsRail.
 * Undetected clients that are not linked, declared, drifting, or staged
 * sit under a disclosure so the lead rows stay the ones you can act on.
 */
export function ConnectionsRail({
  leading,
  undetected,
  undetectedOpen,
  onToggleUndetected,
  staged = {},
  totalCount,
  activeSlug,
  onSelect,
  healthOf,
  hasLiveActivity,
  desiredOf,
  onToggle,
  attentionOnly,
  onToggleAttention,
}: ConnectionsRailProps) {
  const groupId = useId();
  const reasonId = useId();
  const rowProps = {
    activeSlug,
    onSelect,
    healthOf,
    hasLiveActivity,
    desiredOf,
    onToggle,
    staged,
  };

  return (
    <aside aria-label="Connections rail" className="h-full flex flex-col bg-surface border-r border-border-subtle">
      <div className="flex-shrink-0 px-3 py-3 border-b border-border-subtle/60 flex items-center justify-between gap-2">
        <span className="text-3xs font-medium uppercase tracking-[0.3em] text-text-muted">
          Clients
        </span>
        <button
          onClick={onToggleAttention}
          aria-pressed={attentionOnly}
          title={
            attentionOnly
              ? 'Show all clients'
              : 'Show only clients with wiring, context, or agent drift'
          }
          className={cn(
            'h-6 px-2 text-3xs font-medium rounded border transition-colors flex items-center gap-1 flex-shrink-0',
            attentionOnly
              ? 'bg-status-pending/15 text-status-pending border-status-pending/30'
              : 'bg-background/60 text-text-muted border-border/40 hover:text-text-secondary hover:border-border/60',
          )}
        >
          <ShieldAlert size={9} />
          Attention
        </button>
      </div>

      <div className="flex-1 min-h-0 overflow-y-auto scrollbar-dark px-2 py-2 space-y-0.5" {...listNavProps}>
        {leading.map((c) => (
          <ClientRow key={c.slug} client={c} {...rowProps} />
        ))}

        {undetected.length > 0 && (
          <>
            <button
              type="button"
              onClick={onToggleUndetected}
              aria-expanded={undetectedOpen}
              aria-controls={undetectedOpen ? groupId : undefined}
              className="w-full flex items-center gap-1.5 px-2.5 py-1.5 mt-1 rounded-md text-left text-2xs text-text-muted hover:bg-surface-highlight/40 hover:text-text-secondary focus-visible:-outline-offset-2"
            >
              {undetectedOpen ? (
                <ChevronDown size={12} className="flex-shrink-0" aria-hidden="true" />
              ) : (
                <ChevronRight size={12} className="flex-shrink-0" aria-hidden="true" />
              )}
              <span>Not detected on this machine ({undetected.length})</span>
            </button>
            {undetectedOpen && (
              <div id={groupId}>
                <p id={reasonId} className="px-2.5 py-1 text-2xs text-text-muted leading-relaxed">
                  {UNDETECTED_REASON}
                </p>
                {undetected.map((c) => (
                  <ClientRow key={c.slug} client={c} describedBy={reasonId} {...rowProps} />
                ))}
              </div>
            )}
          </>
        )}

        {attentionOnly && leading.length === 0 && undetected.length === 0 && (
          <div className="px-3 py-6 text-center space-y-2">
            <CheckCircle2 size={16} className="mx-auto text-status-running/70" />
            <p className="text-2xs text-text-muted">All clear: no wiring, context, or agent drift.</p>
            <button onClick={onToggleAttention} className="text-2xs text-primary hover:underline">
              Show all {totalCount} {totalCount === 1 ? 'client' : 'clients'}
            </button>
          </div>
        )}
      </div>
    </aside>
  );
}

function ClientRow({
  client,
  activeSlug,
  onSelect,
  healthOf,
  hasLiveActivity,
  desiredOf,
  onToggle,
  staged,
  describedBy,
}: {
  client: ClientStatus;
  activeSlug: string | null;
  onSelect: (slug: string) => void;
  healthOf: (slug: string) => ClientHealth;
  hasLiveActivity: (slug: string) => boolean;
  desiredOf: (client: ClientStatus) => boolean;
  onToggle: (client: ClientStatus) => void;
  staged: StagedChanges;
  describedBy?: string;
}) {
  const health = healthOf(client.slug);
  const pending = pendingOf(client, staged);
  const accessibleName = pending
    ? `Inspect ${client.name}, pending ${pending}`
    : `Inspect ${client.name}`;
  return (
    // A div with button semantics rather than a <button>: the row
    // contains the connect toggle, and nested interactive controls
    // inside a native button are invalid HTML with broken keyboard
    // and AT behavior (same pattern as the Library's AgentCard).
    <div
      role="button"
      tabIndex={0}
      onClick={() => onSelect(client.slug)}
      {...listNavRowProps}
      onKeyDown={(e) => {
        // Keys from the nested connect switch are its own.
        if (e.target !== e.currentTarget) return;
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          onSelect(client.slug);
        }
      }}
      aria-label={accessibleName}
      aria-current={client.slug === activeSlug}
      className={cn(
        'w-full flex items-center gap-2.5 px-2.5 py-2 rounded-md text-left transition-colors cursor-pointer focus-visible:-outline-offset-2',
        client.slug === activeSlug
          ? 'bg-primary/10'
          : 'hover:bg-surface-highlight/50',
      )}
    >
      <span className="relative w-7 h-7 rounded-lg bg-surface-elevated border border-border-subtle flex items-center justify-center text-text-secondary flex-shrink-0">
        <ClientBrandIcon slug={client.slug} size={14} />
        {hasLiveActivity(client.slug) && (
          <span
            title="Live session activity"
            className="absolute -top-0.5 -right-0.5 w-1.5 h-1.5 rounded-full bg-secondary"
          >
            <span className="sr-only">Live session activity</span>
          </span>
        )}
      </span>
      <span className="flex-1 min-w-0">
        <span className="flex items-center gap-1.5">
          <span
            className={cn(
              'text-xs font-medium truncate',
              client.slug === activeSlug ? 'text-primary' : 'text-text-primary',
              !client.detected && 'text-text-muted',
            )}
          >
            {client.name}
          </span>
          {health.attention && (
            <span
              className="flex-shrink-0 text-status-pending"
              title={health.reasons.join(' · ')}
              aria-label={`Needs attention: ${health.reasons.join(', ')}`}
            >
              <ShieldAlert size={10} />
            </span>
          )}
        </span>
        <span className="block mt-0.5">
          <ClientBadgeList client={client} pending={pending} />
        </span>
      </span>
      <ConnectToggle
        client={client}
        desired={desiredOf(client)}
        onToggle={() => onToggle(client)}
        describedBy={describedBy}
      />
    </div>
  );
}
