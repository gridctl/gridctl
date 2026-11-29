import type { ReactNode } from 'react';
import { RefreshCw } from 'lucide-react';
import type { RegistryKind } from '../../lib/registryKind';
import { IconButton } from '../ui/IconButton';
import { LibrarySegmentShell } from '../library/LibrarySegmentShell';

interface ContextFrameProps {
  onKindChange: (kind: RegistryKind) => void;
  onRefresh: () => void;
  inspector?: ReactNode;
  inspectorKey?: string | null;
  children: ReactNode;
}

/**
 * Shared Library segment frame for every state of Global Context (loading,
 * failed, setup, single-file, and fragments). Context is an editor, not a
 * catalog, so it mounts the shared shell without search or list states and
 * keeps its own body.
 */
export function ContextFrame({
  onKindChange,
  onRefresh,
  inspector,
  inspectorKey,
  children,
}: ContextFrameProps) {
  return (
    <LibrarySegmentShell
      kind="context"
      onKindChange={onKindChange}
      headerActions={
        <IconButton
          icon={RefreshCw}
          onClick={onRefresh}
          tooltip="Refresh"
          size="sm"
          variant="ghost"
        />
      }
      inspector={inspector}
      rightKey={inspectorKey}
      defaultRightPct={30}
      minRightPx={320}
    >
      {children}
    </LibrarySegmentShell>
  );
}
