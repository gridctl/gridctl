import { useId, type ReactNode, type Ref } from 'react';
import type { LucideIcon } from 'lucide-react';
import { Search } from 'lucide-react';
import { WORKSPACE_LABELS } from '../../types/workspace';
import { useUIStore } from '../../stores/useUIStore';
import type { RegistryKind } from '../../lib/registryKind';
import { WorkspaceShell } from '../layout/WorkspaceShell';
import { WorkspaceHeader } from '../ui/WorkspaceHeader';
import { EmptyState, FailedState, FailureBanner } from '../ui/EmptyState';
import { LibraryKindSwitch } from '../registry/LibraryKindSwitch';
import { LibrarySearchField } from './LibrarySearchField';

interface LibrarySearchConfig {
  /** Plural noun used in the field's accessible name, as in "skills". */
  plural: string;
  value: string;
  onChange: (value: string) => void;
  inputRef?: Ref<HTMLInputElement>;
}

interface LibraryCatalogState {
  /** Capitalized plural for the failed title, as in "Skills". */
  label: string;
  /** Plural noun for loading and no-match copy, as in "skills". */
  plural: string;
  /** True once a list has loaded, including an empty one. */
  loaded: boolean;
  /** Unfiltered count. An empty collection is first-use, not a miss. */
  total: number;
  /** Count after search and the segment's own filters. */
  visibleCount: number;
  error?: string | null;
  onRetry?: () => void;
  /** Replaces the default "Loading <plural>…" line. Skills passes its skeleton grid. */
  loadingFallback?: ReactNode;
  empty: {
    icon: LucideIcon;
    title: string;
    description?: ReactNode;
    action?: ReactNode;
  };
  /** Used when nothing is visible and the query is blank (a filter miss). */
  noMatch?: {
    title: string;
    action?: ReactNode;
  };
}

interface LibrarySegmentShellProps {
  kind: RegistryKind;
  onKindChange: (kind: RegistryKind) => void;
  pendingProposals?: number;
  summary?: ReactNode;
  headerActions?: ReactNode;
  /** Rows under the title row. KPI strips land here. */
  headerBelow?: ReactNode;
  /** Forwarded to the title row so a caller can measure it. */
  headerRowRef?: Ref<HTMLDivElement>;
  /**
   * Omit on a frame-only segment (Global Context). Catalog segments always
   * pass it so the field is the same in every list.
   */
  search?: LibrarySearchConfig;
  /** Under the search field, inside the search row. */
  toolbar?: ReactNode;
  /** Between the search row and the scrolling body. Skills passes the bulk bar. */
  banner?: ReactNode;
  /** Inside the body, above the state or the list. Proposals passes its skipped note. */
  note?: ReactNode;
  /**
   * Omit to render children directly (Global Context owns its own states).
   * Catalog segments pass this so the shell picks exactly one body state.
   */
  catalog?: LibraryCatalogState;
  inspector?: ReactNode;
  rightKey?: string | null;
  defaultRightPct?: number;
  minRightPx?: number;
  /** Dialogs and editors, rendered beside the shell so they are not clipped. */
  overlay?: ReactNode;
  children?: ReactNode;
}

function clearSearchButton(onClear: () => void): ReactNode {
  return (
    <button
      type="button"
      onClick={onClear}
      className="text-xs text-primary hover:text-primary-light transition-colors underline underline-offset-2"
    >
      Clear search
    </button>
  );
}

/**
 * The page frame every Library segment shares: header, kind switch, search,
 * and one body state. Segments keep their own fetching, sorting, and items.
 * A segment that is not a catalog (Global Context) omits `search` and
 * `catalog` and supplies its own body.
 */
export function LibrarySegmentShell({
  kind,
  onKindChange,
  pendingProposals,
  summary,
  headerActions,
  headerBelow,
  headerRowRef,
  search,
  toolbar,
  banner,
  note,
  catalog,
  inspector,
  rightKey,
  defaultRightPct,
  minRightPx,
  overlay,
  children,
}: LibrarySegmentShellProps) {
  const headingId = useId();
  const compact = useUIStore((s) => s.compactMode.library);
  const query = search?.value ?? '';
  const hasQuery = query.trim().length > 0;

  let body: ReactNode = children;
  let staleError = false;
  if (catalog) {
    const failed = Boolean(catalog.error) && !catalog.loaded;
    const loading = !catalog.loaded && !catalog.error;
    staleError = Boolean(catalog.error) && catalog.loaded;
    if (failed) {
      body = (
        <FailedState
          feature={catalog.label}
          message={catalog.error ?? undefined}
          onRetry={catalog.onRetry}
          className="flex-1"
        />
      );
    } else if (loading) {
      body = catalog.loadingFallback ?? (
        <div role="status" className="px-6 py-4 text-xs text-text-muted">
          Loading {catalog.plural}…
        </div>
      );
    } else if (catalog.total === 0) {
      body = (
        <EmptyState
          icon={catalog.empty.icon}
          title={catalog.empty.title}
          description={catalog.empty.description}
          action={catalog.empty.action}
          className="flex-1"
        />
      );
    } else if (catalog.visibleCount === 0) {
      body = (
        <EmptyState
          icon={Search}
          title={
            hasQuery
              ? `No ${catalog.plural} match "${query}"`
              : (catalog.noMatch?.title ?? `No ${catalog.plural} match this filter`)
          }
          action={hasQuery ? clearSearchButton(() => search?.onChange('')) : catalog.noMatch?.action}
          className="flex-1"
        />
      );
    }
  }

  return (
    <div className="absolute inset-0 flex flex-col bg-background text-text-primary overflow-hidden">
      <WorkspaceShell
        workspace="library"
        defaultRightPct={defaultRightPct}
        minRightPx={minRightPx}
        right={inspector}
        rightKey={rightKey}
      >
        <section aria-labelledby={headingId} className="flex flex-col h-full overflow-hidden">
          <WorkspaceHeader
            title={WORKSPACE_LABELS.library}
            headingId={headingId}
            compact={compact}
            className="relative z-raised"
            rowRef={headerRowRef}
            switcher={
              <LibraryKindSwitch
                kind={kind}
                onChange={onKindChange}
                pendingProposals={pendingProposals}
              />
            }
            summary={summary}
            actions={headerActions}
          >
            {headerBelow}
          </WorkspaceHeader>

          {(search || toolbar) && (
            <div className="px-4 pt-3 pb-2.5 bg-surface/60 backdrop-blur-sm border-b border-border/40 flex flex-col gap-2 flex-shrink-0">
              {search && (
                <LibrarySearchField
                  plural={search.plural}
                  value={search.value}
                  onChange={search.onChange}
                  inputRef={search.inputRef}
                />
              )}
              {toolbar}
            </div>
          )}

          {banner}

          <div
            className={
              catalog
                ? 'flex-1 min-h-0 overflow-y-auto scrollbar-dark flex flex-col'
                : 'flex-1 min-h-0 flex flex-col overflow-hidden'
            }
          >
            {staleError && catalog?.error && (
              <FailureBanner message={catalog.error} onRetry={catalog.onRetry} />
            )}
            {note}
            {body}
          </div>
        </section>
      </WorkspaceShell>
      {overlay}
    </div>
  );
}
