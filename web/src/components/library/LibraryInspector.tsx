import type { ComponentType, ReactNode } from 'react';
import type { LucideIcon } from 'lucide-react';
import { InspectorHeader, PaneAnchor } from '../inspector';

type Accent = 'primary' | 'secondary' | 'tertiary' | 'violet' | 'muted' | 'neutral';

interface LibraryInspectorHeader {
  title: string;
  subtitle?: ReactNode;
  icon?: ComponentType<{ size?: number; className?: string }>;
  accent?: Accent;
  actions?: ReactNode;
  onClose: () => void;
}

interface LibraryInspectorProps {
  /** Complementary landmark name, as in "Agent details". */
  label: string;
  emptyIcon: LucideIcon;
  emptyText: string;
  /** Set when something is selected. Omit for the shared no-selection state. */
  header?: LibraryInspectorHeader;
  children?: ReactNode;
}

/**
 * The Library inspector pane. One labelled complementary landmark in both
 * states, with the shared header and close control when a selection is set.
 * Callers keep everything below the header as children.
 */
export function LibraryInspector({ label, emptyIcon: Icon, emptyText, header, children }: LibraryInspectorProps) {
  return (
    <aside
      aria-label={label}
      className="relative h-full flex flex-col bg-surface-elevated border-l border-border overflow-hidden"
    >
      {header ? (
        <>
          <PaneAnchor />
          <InspectorHeader
            title={header.title}
            subtitle={header.subtitle}
            icon={header.icon}
            accent={header.accent}
            actions={header.actions}
            onClose={header.onClose}
          />
          <div className="flex-1 min-h-0 flex flex-col overflow-hidden">{children}</div>
        </>
      ) : (
        <div className="h-full flex flex-col items-center justify-center gap-2 text-text-muted p-6 text-center">
          <Icon size={24} className="text-text-muted" aria-hidden="true" />
          <p className="text-sm">{emptyText}</p>
        </div>
      )}
    </aside>
  );
}
