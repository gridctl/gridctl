import { useCallback, useEffect, useMemo, useRef, useState, createElement } from 'react';
import { useNavigate, useSearchParams } from 'react-router';
import { List, Package, RefreshCw, Bot, FileDiff, Globe, Webhook } from 'lucide-react';
import { cn } from '../../../lib/cn';
import { IconButton } from '../../ui/IconButton';
import { useCommandRegistry } from '../../../hooks/useCommandRegistry';
import { useFuzzySearch } from '../../../hooks/useFuzzySearch';
import { LibrarySegmentShell } from '../../library/LibrarySegmentShell';
import { useInspectorEscape } from '../../library/useInspectorEscape';
import { useLibraryListKeys } from '../../library/useLibraryListKeys';
import { useSelectionDeepLink } from '../../library/useSelectionDeepLink';
import { listNavProps } from '../../../hooks/useListNav';
import type { RegistryKind } from '../../../lib/registryKind';
import { HookCard } from './HookCard';
import { HookDetailPanel } from './HookDetailPanel';
import { hookSourceKey, statusesByHook } from './hookModel';
import { fetchHookProjectionStatus, fetchRegistryHooks } from '../../../lib/api';
import type { PaletteCommand } from '../../../types/palette';
import type { HookProjectionStatus, HookUnsupportedClient, RegistryHook } from '../../../types';
import { describeError, isCancellation } from '../../../lib/describeError';
import { hookPinsUrl } from '../../../lib/hookGovernance';
import { usePinsStore } from '../../../stores/usePinsStore';

interface HooksWorkspaceProps {
  onKindChange: (kind: RegistryKind) => void;
}

export function HooksWorkspace({ onKindChange }: HooksWorkspaceProps) {
  const [searchParams, setSearchParams] = useSearchParams();
  const navigate = useNavigate();
  const hookPins = usePinsStore((s) => s.hookPins);
  const [hooks, setHooks] = useState<RegistryHook[] | null>(null);
  const [statuses, setStatuses] = useState<HookProjectionStatus[] | null>(null);
  const [unsupported, setUnsupported] = useState<HookUnsupportedClient[]>([]);
  const [loadError, setLoadError] = useState<string | null>(null);
  const searchQuery = searchParams.get('q') ?? '';
  const selectedName = searchParams.get('selected');

  const setSearchQuery = useCallback((value: string) => {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      if (value.trim()) next.set('q', value);
      else next.delete('q');
      return next;
    }, { replace: true });
  }, [setSearchParams]);

  const setSelectedName = useCallback((name: string | null) => {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      if (name) next.set('selected', name);
      else next.delete('selected');
      return next;
    }, { replace: true });
  }, [setSearchParams]);

  const refresh = useCallback(async () => {
    try {
      const [list, rows] = await Promise.all([
        fetchRegistryHooks(),
        fetchHookProjectionStatus(),
      ]);
      setHooks(list.hooks ?? []);
      setUnsupported(list.unsupported_clients ?? []);
      setStatuses(rows ?? []);
      setLoadError(null);
    } catch (err) {
      if (!isCancellation(err)) setLoadError(describeError(err, 'Load hooks').text);
    }
  }, []);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- async callback; state is set only after await, not synchronously
    void refresh();
  }, [refresh]);

  const { registerCommands, unregisterCommands } = useCommandRegistry();
  useEffect(() => {
    const commands: PaletteCommand[] = [
      {
        id: 'library:hooks-refresh',
        label: 'Library: Refresh Hooks',
        section: 'registry',
        workspaces: ['library'],
        icon: createElement(RefreshCw, { size: 14 }),
        keywords: ['reload', 'refresh', 'hooks', 'hook'],
        onSelect: () => void refresh(),
      },
      {
        id: 'library:view-skills',
        label: 'Library: View Skills',
        section: 'registry',
        workspaces: ['library'],
        icon: createElement(List, { size: 14 }),
        keywords: ['skills', 'segment', 'switch', 'kind'],
        onSelect: () => onKindChange('skill'),
      },
      {
        id: 'library:view-agents',
        label: 'Library: View Agents',
        section: 'registry',
        workspaces: ['library'],
        icon: createElement(Bot, { size: 14 }),
        keywords: ['agents', 'segment', 'switch', 'kind'],
        onSelect: () => onKindChange('agent'),
      },
      {
        id: 'library:view-packs',
        label: 'Library: View Packs',
        section: 'registry',
        workspaces: ['library'],
        icon: createElement(Package, { size: 14 }),
        keywords: ['packs', 'segment', 'switch', 'kind'],
        onSelect: () => onKindChange('pack'),
      },
      {
        id: 'library:view-context',
        label: 'Library: View Context',
        section: 'registry',
        workspaces: ['library'],
        icon: createElement(Globe, { size: 14 }),
        keywords: ['context', 'global', 'agents.md', 'rules', 'segment', 'switch', 'kind'],
        onSelect: () => onKindChange('context'),
      },
      {
        id: 'library:view-proposals',
        label: 'Library: View Proposals',
        section: 'registry',
        workspaces: ['library'],
        icon: createElement(FileDiff, { size: 14 }),
        keywords: ['proposals', 'proposal', 'review', 'staged', 'segment', 'switch', 'kind'],
        onSelect: () => onKindChange('proposal'),
      },
    ];
    registerCommands('library-hooks', commands);
    return () => unregisterCommands('library-hooks');
  }, [registerCommands, unregisterCommands, refresh, onKindChange]);

  const statusMap = useMemo(() => statusesByHook(statuses), [statuses]);
  const visible = useFuzzySearch(hooks ?? [], searchQuery);

  const clearSelected = useCallback(() => setSelectedName(null), [setSelectedName]);
  useInspectorEscape(selectedName !== null, clearSelected);
  const searchRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  useSelectionDeepLink({
    selected: selectedName,
    loaded: hooks !== null,
    exists: selectedName !== null && (hooks ?? []).some((h) => h.name === selectedName),
    kindLabel: 'Hook',
    onClear: clearSelected,
  });

  const retry = useCallback(() => {
    setLoadError(null);
    void refresh();
  }, [refresh]);

  const groups = useMemo(() => {
    const bySource = new Map<string, RegistryHook[]>();
    for (const hook of visible) {
      const key = hookSourceKey(hook);
      const group = bySource.get(key);
      if (group) group.push(hook);
      else bySource.set(key, [hook]);
    }
    return [...bySource.entries()]
      .map(([source, members]) => ({
        source,
        members: [...members].sort((a, b) => a.name.localeCompare(b.name)),
      }))
      .sort((a, b) => a.source.localeCompare(b.source));
  }, [visible]);

  const listNames = useMemo(
    () => groups.flatMap((group) => group.members.map((hook) => hook.name)),
    [groups],
  );
  useLibraryListKeys({
    names: listNames,
    selected: selectedName,
    onSelect: (name) => setSelectedName(name),
    containerRef: listRef,
    searchRef,
  });

  const selected = useMemo(
    () => (selectedName ? (hooks ?? []).find((h) => h.name === selectedName) ?? null : null),
    [selectedName, hooks],
  );

  return (
    <LibrarySegmentShell
      kind="hook"
      onKindChange={onKindChange}
      summary={hooks === null ? undefined : (
        <span className="font-mono">
          {hooks.length} {hooks.length === 1 ? 'hook' : 'hooks'}
        </span>
      )}
      headerActions={<IconButton icon={RefreshCw} onClick={() => void refresh()} tooltip="Refresh" size="sm" variant="ghost" />}
      search={{ plural: 'hooks', value: searchQuery, onChange: setSearchQuery, inputRef: searchRef }}
      catalog={{
        label: 'Hooks',
        plural: 'hooks',
        loaded: hooks !== null,
        total: (hooks ?? []).length,
        visibleCount: visible.length,
        error: loadError,
        onRetry: retry,
        empty: {
          icon: Webhook,
          title: 'No hooks imported',
          description: 'Hooks enter through a pack.',
        },
      }}
      defaultRightPct={30}
      minRightPx={300}
      rightKey={selected?.name ?? null}
      inspector={(
        <HookDetailPanel
          key={selected?.name ?? 'none'}
          hook={selected}
          statuses={selected ? statusMap.get(selected.name) ?? [] : []}
          unsupported={unsupported}
          onClose={clearSelected}
          onRefresh={refresh}
        />
      )}
    >
      <div ref={listRef} {...listNavProps} className="px-6 pb-6 pt-4 flex flex-col gap-4">
        {groups.map((group) => (
          <section key={group.source} aria-label={`Hooks from ${group.source}`}>
            <h2 className="text-3xs uppercase tracking-wider text-text-muted mb-2">{group.source}</h2>
            <div className={cn('grid gap-2', 'grid-cols-1 sm:grid-cols-2')}>
              {group.members.map((hook) => (
                <HookCard
                  key={hook.name}
                  hook={hook}
                  statuses={statusMap.get(hook.name) ?? []}
                  isActive={hook.name === selectedName}
                  onSelect={(h) => setSelectedName(h.name)}
                  pinDrift={(hookPins?.[hook.name]?.status ?? hook.pin_status) === 'drift'}
                  onOpenPinDrift={(name) => navigate(hookPinsUrl(name, 'drift'))}
                />
              ))}
            </div>
          </section>
        ))}
      </div>
    </LibrarySegmentShell>
  );
}
