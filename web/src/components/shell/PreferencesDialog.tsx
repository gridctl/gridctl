import { Button } from '../ui/Button';
import { Modal } from '../ui/Modal';
import { Switch } from '../ui/Switch';
import { useTextZoom } from '../../hooks/useTextZoom';
import { formatShortcut, MOD_KEY } from '../../lib/platform';
import { removePref, usePref } from '../../lib/preferences';
import {
  INSPECTOR_TEXT_ZOOM,
  LIBRARY_TEXT_ZOOM,
  LOG_TEXT_ZOOM,
  parseTextZoomSize,
  TEXT_ZOOM_ROWS,
  TOOLS_TEXT_ZOOM,
  TRACES_TEXT_ZOOM,
  type TextZoomSpec,
} from '../../lib/textZoomDefaults';
import { useUiScale } from '../../lib/uiScale';
import { COMPACT_MODE_DEFAULTS, COMPACT_MODE_WORKSPACES, useUIStore } from '../../stores/useUIStore';
import type { Workspace } from '../../types/workspace';
import { WORKSPACE_CONFIG } from '../../types/workspace';
import { ThemeModeRadioGroup } from './ThemeModeRadioGroup';

const WORKSPACE_LABEL = new Map(WORKSPACE_CONFIG.map((workspace) => [workspace.id, workspace.label]));

function TextSizeControls({
  label,
  name = label,
  readout,
  onDecrease,
  onIncrease,
  onReset,
  decreaseDisabled,
  increaseDisabled,
  resetDisabled,
}: {
  label: string;
  /** Accessible-name stem. Defaults to the visible label. */
  name?: string;
  readout: string;
  onDecrease: () => void;
  onIncrease: () => void;
  onReset: () => void;
  decreaseDisabled: boolean;
  increaseDisabled: boolean;
  resetDisabled: boolean;
}) {
  return (
    <div className="flex items-center justify-between gap-3 py-1.5">
      <span className="text-xs text-text-secondary">{label}</span>
      <div className="flex items-center gap-1">
        <span className="w-14 text-right font-mono text-xs text-text-primary">{readout}</span>
        <Button
          type="button"
          size="sm"
          variant="ghost"
          className="focus-visible:-outline-offset-2"
          onClick={onDecrease}
          disabled={decreaseDisabled}
          aria-label={`Decrease ${name} text size`}
        >
          −
        </Button>
        <Button
          type="button"
          size="sm"
          variant="ghost"
          className="focus-visible:-outline-offset-2"
          onClick={onIncrease}
          disabled={increaseDisabled}
          aria-label={`Increase ${name} text size`}
        >
          +
        </Button>
        <Button
          type="button"
          size="sm"
          variant="ghost"
          className="focus-visible:-outline-offset-2"
          onClick={onReset}
          disabled={resetDisabled}
          aria-label={`Reset ${name} text size`}
        >
          Reset
        </Button>
      </div>
    </div>
  );
}

function TextSizeRow({ spec }: { spec: TextZoomSpec }) {
  const { fontSize, zoomIn, zoomOut, resetZoom, isMin, isMax, isDefault } = useTextZoom({
    storageKey: spec.name,
    defaultSize: spec.defaultSize,
    minSize: spec.minSize,
    maxSize: spec.maxSize,
    step: spec.step,
  });

  return (
    <TextSizeControls
      label={spec.label}
      readout={`${fontSize}px`}
      onDecrease={zoomOut}
      onIncrease={zoomIn}
      onReset={resetZoom}
      decreaseDisabled={isMin}
      increaseDisabled={isMax}
      resetDisabled={isDefault}
    />
  );
}

function InterfaceSizeRow() {
  const { percent, increase, decrease, reset, isMin, isMax, isDefault } = useUiScale();
  return (
    <TextSizeControls
      label="Interface"
      name="interface"
      readout={`${percent}%`}
      onDecrease={decrease}
      onIncrease={increase}
      onReset={reset}
      decreaseDisabled={isMin}
      increaseDisabled={isMax}
      resetDisabled={isDefault}
    />
  );
}

// Every TEXT_ZOOM_ROWS name is subscribed here. A new row needs a usePref
// call, or Reset all will not see a change to that pane.
function usePanesAtDefault(): boolean {
  const library = usePref(LIBRARY_TEXT_ZOOM.name);
  const logs = usePref(LOG_TEXT_ZOOM.name);
  const tools = usePref(TOOLS_TEXT_ZOOM.name);
  const traces = usePref(TRACES_TEXT_ZOOM.name);
  const inspector = usePref(INSPECTOR_TEXT_ZOOM.name);
  const stored: Record<string, string | null> = {
    [LIBRARY_TEXT_ZOOM.name]: library,
    [LOG_TEXT_ZOOM.name]: logs,
    [TOOLS_TEXT_ZOOM.name]: tools,
    [TRACES_TEXT_ZOOM.name]: traces,
    [INSPECTOR_TEXT_ZOOM.name]: inspector,
  };
  return TEXT_ZOOM_ROWS.every(
    (spec) => parseTextZoomSize(stored[spec.name] ?? null, spec) === spec.defaultSize,
  );
}

// Only the switches this dialog shows. Stack and Connections have no row; a
// shortcut can set those flags, and that must not enable Reset all while every
// shown control is at its default. resetCompactMode still clears all nine.
function compactAtDefault(compactMode: Record<Workspace, boolean>): boolean {
  return COMPACT_MODE_WORKSPACES.every((id) => compactMode[id] === COMPACT_MODE_DEFAULTS[id]);
}

export function PreferencesDialog() {
  const open = useUIStore((s) => s.preferencesOpen);
  const setOpen = useUIStore((s) => s.setPreferencesOpen);
  const setShortcutsOpen = useUIStore((s) => s.setShortcutsOpen);
  const compactMode = useUIStore((s) => s.compactMode);
  const setCompactMode = useUIStore((s) => s.setCompactMode);
  const resetCompactMode = useUIStore((s) => s.resetCompactMode);
  const themeMode = useUIStore((s) => s.themeMode);
  const setThemeMode = useUIStore((s) => s.setThemeMode);
  const { isDefault: scaleDefault, reset: resetScale } = useUiScale();
  const panesDefault = usePanesAtDefault();
  const atDefaults = themeMode === 'system' && compactAtDefault(compactMode) && scaleDefault && panesDefault;

  const resetAll = () => {
    setThemeMode('system');
    resetCompactMode();
    resetScale();
    for (const spec of TEXT_ZOOM_ROWS) removePref(spec.name);
  };

  return (
    <Modal isOpen={open} onClose={() => setOpen(false)} title="Preferences">
      <div className="space-y-6">
        <section className="space-y-2">
          <h3 className="text-3xs uppercase tracking-[0.18em] text-text-muted">Appearance</h3>
          <ThemeModeRadioGroup />
        </section>

        <section className="space-y-2">
          <h3 className="text-3xs uppercase tracking-[0.18em] text-text-muted">Compact mode</h3>
          <p className="text-2xs text-text-muted">
            {formatShortcut([MOD_KEY, '\\'])} toggles compact mode for the current workspace.
          </p>
          <ul className="space-y-1">
            {COMPACT_MODE_WORKSPACES.map((id) => {
              const label = WORKSPACE_LABEL.get(id) ?? id;
              return (
                <li key={id} className="flex items-center justify-between gap-3 py-1">
                  <span className="text-xs text-text-secondary">{label}</span>
                  <Switch
                    checked={compactMode[id]}
                    onChange={(next) => setCompactMode(id, next)}
                    label={`${label} compact mode`}
                  />
                </li>
              );
            })}
          </ul>
        </section>

        <section className="space-y-1">
          <h3 className="text-3xs uppercase tracking-[0.18em] text-text-muted">Text size</h3>
          <p className="text-2xs text-text-muted">
            Interface scales text and spacing everywhere. Pane sizes are measured at 100%.
          </p>
          <InterfaceSizeRow />
          {TEXT_ZOOM_ROWS.map((spec) => (
            <TextSizeRow key={spec.name} spec={spec} />
          ))}
        </section>

        <div className="flex items-center justify-between gap-3">
          <button
            type="button"
            className="text-xs text-primary hover:underline"
            onClick={() => {
              setOpen(false);
              setShortcutsOpen(true);
            }}
          >
            Keyboard shortcuts
          </button>
          <Button type="button" size="sm" variant="secondary" onClick={resetAll} disabled={atDefaults}>
            Reset all
          </Button>
        </div>
      </div>
    </Modal>
  );
}
