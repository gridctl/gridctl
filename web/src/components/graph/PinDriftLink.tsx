import { useGuardedNavigate } from '../../hooks/useGuardedNavigate';
import { COMPACT_GLYPH_ICONS, COMPACT_GLYPH_COLORS } from './compactGlyphs';
import { ROW_PIN_LABELS } from '../../lib/stackRows';
import type { MouseEvent } from 'react';

// Only cards and rows with a review action need router context.
function usePinReview(serverName: string) {
  const navigate = useGuardedNavigate();
  return (e: MouseEvent) => {
    e.stopPropagation();
    navigate(`/pins?server=${encodeURIComponent(serverName)}&view=drift`);
  };
}

export function HeldPinCell({ serverName, active }: { serverName: string; active: boolean }) {
  const onClick = usePinReview(serverName);
  return (
    <button
      type="button"
      aria-label={`Held, review ${serverName} in Pins`}
      tabIndex={active ? 0 : -1}
      onClick={onClick}
      className="text-status-error underline cursor-pointer"
    >
      {ROW_PIN_LABELS.blocked}
    </button>
  );
}

export function PinDriftLink({ serverName, compact = false, held = false }: {
  serverName: string;
  compact?: boolean;
  held?: boolean;
}) {
  const onClick = usePinReview(serverName);
  const kind = held ? 'blocked' : 'drift';
  const Icon = COMPACT_GLYPH_ICONS[kind];
  const title = held
    ? `Held until schema approval. Review in Pins or run gridctl pins approve ${serverName}`
    : 'Review the drift diff in the Pins workspace';
  if (compact) {
    return (
      <button
        type="button"
        onClick={onClick}
        title={title}
        aria-label={held ? 'Held, review in Pins' : 'Schema drift detected, review in Pins'}
        data-glyph={kind}
        className={`hit-target nodrag flex-shrink-0 flex items-center justify-center w-5 h-5 rounded-md transition-colors cursor-pointer ${COMPACT_GLYPH_COLORS[kind]} ${held ? 'hover:bg-status-error/10' : 'hover:bg-status-pending/10'}`}
      >
        <Icon size={12} aria-hidden="true" />
      </button>
    );
  }
  return (
    <button
      type="button"
      onClick={onClick}
      title={title}
      className={`nodrag w-full flex items-center gap-1.5 px-2 py-1.5 rounded-md border transition-colors cursor-pointer text-left ${
        held
          ? 'bg-status-error/5 border-status-error/15 hover:bg-status-error/10 hover:border-status-error/30'
          : 'bg-status-pending/5 border-status-pending/15 hover:bg-status-pending/10 hover:border-status-pending/30'
      }`}
    >
      <Icon size={11} className={`${COMPACT_GLYPH_COLORS[kind]} flex-shrink-0`} />
      <span className={`text-xs font-mono truncate ${held ? 'text-status-error/80' : 'text-status-pending/80'}`}>
        {held ? 'Held: approve in Pins' : 'Schema drift detected'}
      </span>
    </button>
  );
}
