import { describe, expect, it, beforeEach, vi } from 'vitest';
import '@testing-library/jest-dom';
import { render, screen, fireEvent, act, within } from '@testing-library/react';
import { PreferencesDialog } from '../components/shell/PreferencesDialog';
import { ShortcutsPanel } from '../components/shell/ShortcutsPanel';
import { useTextZoom } from '../hooks/useTextZoom';
import { prefKey, removePref, writePref } from '../lib/preferences';
import { LIBRARY_TEXT_ZOOM, TEXT_ZOOM_ROWS } from '../lib/textZoomDefaults';
import { UI_SCALE } from '../lib/uiScale';
import { COMPACT_MODE_DEFAULTS, useUIStore } from '../stores/useUIStore';
import { WORKSPACE_CONFIG } from '../types/workspace';
import { useKeyboardShortcuts } from '../hooks/useKeyboardShortcuts';

function ZoomConsumer() {
  const { fontSize } = useTextZoom({
    storageKey: LIBRARY_TEXT_ZOOM.name,
    defaultSize: LIBRARY_TEXT_ZOOM.defaultSize,
    minSize: LIBRARY_TEXT_ZOOM.minSize,
    maxSize: LIBRARY_TEXT_ZOOM.maxSize,
  });
  return <span data-testid="library-zoom">{fontSize}</span>;
}

function ShortcutHarness() {
  const setShortcutsOpen = useUIStore((s) => s.setShortcutsOpen);
  useKeyboardShortcuts({ onOpenShortcuts: () => setShortcutsOpen(true) });
  return (
    <>
      <ShortcutsPanel />
      <input aria-label="Search field" />
      <div role="dialog">
        <button type="button">Inside dialog</button>
      </div>
    </>
  );
}

describe('PreferencesDialog', () => {
  beforeEach(() => {
    localStorage.clear();
    document.documentElement.style.fontSize = '';
    removePref(UI_SCALE.name);
    for (const spec of TEXT_ZOOM_ROWS) removePref(spec.name);
    useUIStore.setState({
      preferencesOpen: true,
      shortcutsOpen: false,
      compactMode: { ...COMPACT_MODE_DEFAULTS },
      themeMode: 'system',
    });
  });

  it('offers compact switches only for workspaces that read the flag', () => {
    render(<PreferencesDialog />);
    const shown = ['Library', 'Variables', 'Tools', 'Metrics', 'Pins', 'Logs', 'Traces'];
    for (const label of shown) {
      expect(screen.getByRole('switch', { name: `${label} compact mode` })).toBeInTheDocument();
    }
    expect(screen.queryByRole('switch', { name: 'Stack compact mode' })).not.toBeInTheDocument();
    expect(screen.queryByRole('switch', { name: 'Connections compact mode' })).not.toBeInTheDocument();
    expect(screen.getAllByRole('switch')).toHaveLength(7);
  });

  it('toggles compact mode and updates a mounted text-size consumer', () => {
    render(
      <>
        <ZoomConsumer />
        <PreferencesDialog />
      </>,
    );
    expect(screen.getByTestId('library-zoom')).toHaveTextContent('13');
    fireEvent.click(screen.getByRole('switch', { name: 'Library compact mode' }));
    expect(useUIStore.getState().compactMode.library).toBe(true);
    expect(useUIStore.getState().compactMode.tools).toBe(false);

    fireEvent.click(screen.getByRole('button', { name: 'Increase Library text size' }));
    expect(screen.getByTestId('library-zoom')).toHaveTextContent('14');
    expect(screen.getByText('14px')).toBeInTheDocument();
  });

  it('lists Interface, Library, Logs, Tools, Traces, and Inspector in that order', () => {
    render(<PreferencesDialog />);
    const section = screen.getByRole('heading', { name: 'Text size' }).closest('section');
    expect(section).not.toBeNull();
    const labels = within(section!).getAllByText(/^(Interface|Library|Logs|Tools|Traces|Inspector)$/);
    expect(labels.map((el) => el.textContent)).toEqual([
      'Interface',
      'Library',
      'Logs',
      'Tools',
      'Traces',
      'Inspector',
    ]);
    expect(screen.queryByText('Log font size')).not.toBeInTheDocument();
    expect(screen.getByText('Interface scales text and spacing everywhere. Pane sizes are measured at 100%.')).toBeInTheDocument();
    expect(screen.getByText(/^Ctrl\+\\ toggles compact mode/)).toBeInTheDocument();
  });

  it('steps the interface size and stores a percentage', () => {
    render(<PreferencesDialog />);
    expect(screen.getByText('100%')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Reset interface text size' })).toBeDisabled();
    expect(document.documentElement.style.fontSize).toBe('');

    fireEvent.click(screen.getByRole('button', { name: 'Increase interface text size' }));
    expect(screen.getByText('112.5%')).toBeInTheDocument();
    expect(document.documentElement.style.fontSize).toBe('112.5%');
    expect(localStorage.getItem(prefKey(UI_SCALE.name))).toBe('112.5');

    act(() => writePref(UI_SCALE.name, '87.5'));
    expect(screen.getByRole('button', { name: 'Decrease interface text size' })).toBeDisabled();
    act(() => writePref(UI_SCALE.name, '150'));
    expect(screen.getByRole('button', { name: 'Increase interface text size' })).toBeDisabled();
  });

  it('keeps Reset all disabled when only a hidden compact flag is set', () => {
    useUIStore.setState({
      compactMode: { ...COMPACT_MODE_DEFAULTS, stack: true, connections: true },
    });
    render(<PreferencesDialog />);
    expect(screen.getByRole('button', { name: 'Reset all' })).toBeDisabled();
  });

  it('treats a stored default pane size as already reset', () => {
    writePref(LIBRARY_TEXT_ZOOM.name, String(LIBRARY_TEXT_ZOOM.defaultSize));
    render(<PreferencesDialog />);
    expect(screen.getByRole('button', { name: 'Reset all' })).toBeDisabled();
  });

  it('resets theme, compact mode, interface size, and pane sizes without touching other state', () => {
    useUIStore.setState({
      themeMode: 'light',
      compactMode: { ...COMPACT_MODE_DEFAULTS, library: true, stack: true },
      compactCards: false,
    });
    writePref(UI_SCALE.name, '125');
    writePref(LIBRARY_TEXT_ZOOM.name, '16');
    writePref('last-workspace', 'tools');
    writePref('palette-frecency', '{"a":1}');
    document.documentElement.style.fontSize = '125%';
    render(<PreferencesDialog />);

    const resetAll = screen.getByRole('button', { name: 'Reset all' });
    expect(resetAll).toBeEnabled();
    fireEvent.click(resetAll);

    expect(useUIStore.getState().themeMode).toBe('system');
    expect(useUIStore.getState().compactMode).toEqual(COMPACT_MODE_DEFAULTS);
    expect(useUIStore.getState().compactCards).toBe(false);
    expect(useUIStore.getState().preferencesOpen).toBe(true);
    expect(document.documentElement.style.fontSize).toBe('');
    expect(localStorage.getItem(prefKey(UI_SCALE.name))).toBeNull();
    for (const spec of TEXT_ZOOM_ROWS) {
      expect(localStorage.getItem(prefKey(spec.name))).toBeNull();
    }
    expect(localStorage.getItem(prefKey('last-workspace'))).toBe('tools');
    expect(localStorage.getItem(prefKey('palette-frecency'))).toBe('{"a":1}');
    expect(resetAll).toBeDisabled();
  });

  it('enables Reset all when any pane row leaves its default', () => {
    render(<PreferencesDialog />);
    expect(screen.getByRole('button', { name: 'Reset all' })).toBeDisabled();
    for (const spec of TEXT_ZOOM_ROWS) {
      fireEvent.click(screen.getByRole('button', { name: `Increase ${spec.label} text size` }));
      expect(screen.getByRole('button', { name: 'Reset all' })).toBeEnabled();
      fireEvent.click(screen.getByRole('button', { name: 'Reset all' }));
      expect(screen.getByRole('button', { name: 'Reset all' })).toBeDisabled();
    }
  });

  it('moves theme focus and selection together on arrow keys', () => {
    useUIStore.setState({ themeMode: 'light' });
    render(<PreferencesDialog />);
    const group = screen.getByRole('radiogroup', { name: 'Theme' });
    within(group).getByRole('radio', { name: 'Light' }).focus();
    fireEvent.keyDown(document.activeElement!, { key: 'ArrowRight' });
    fireEvent.keyDown(document.activeElement!, { key: 'ArrowRight' });
    expect(useUIStore.getState().themeMode).toBe('system');
    const system = within(group).getByRole('radio', { name: 'System' });
    expect(system).toHaveAttribute('aria-checked', 'true');
    expect(system).toHaveAttribute('tabindex', '0');
    expect(system).toHaveFocus();
  });

  it('shows the Mac compact-mode chord on macOS', () => {
    const spy = vi.spyOn(window.navigator, 'platform', 'get').mockReturnValue('MacIntel');
    try {
      render(<PreferencesDialog />);
      expect(screen.getByText(/^⌘\\ toggles compact mode/)).toBeInTheDocument();
    } finally {
      spy.mockRestore();
    }
  });
});

describe('ShortcutsPanel', () => {
  beforeEach(() => {
    useUIStore.setState({ shortcutsOpen: true, preferencesOpen: false });
  });

  it('lists the required chords once, with Global scope on the shell chords', () => {
    render(<ShortcutsPanel />);
    const required = ['f', '[', ']', 'n', 'e', 'd', 'j', 'k', '/', 'Enter', 'Escape', 'Ctrl', '?', 'Shift'];
    for (const key of required) {
      expect(screen.getAllByText(key).length).toBeGreaterThan(0);
    }
    for (const workspace of WORKSPACE_CONFIG) {
      expect(screen.getAllByText(workspace.label).length).toBeGreaterThan(0);
    }
    expect(screen.getAllByText('Global').length).toBeGreaterThan(0);
    expect(screen.queryByText('⌘')).not.toBeInTheDocument();
    expect(screen.queryByText('⇧')).not.toBeInTheDocument();
  });

  it('shows Mac key symbols on macOS', () => {
    const spy = vi.spyOn(window.navigator, 'platform', 'get').mockReturnValue('MacIntel');
    try {
      render(<ShortcutsPanel />);
      expect(screen.getAllByText('⌘').length).toBeGreaterThan(0);
      expect(screen.getAllByText('⇧').length).toBeGreaterThan(0);
      expect(screen.queryByText('Ctrl')).not.toBeInTheDocument();
    } finally {
      spy.mockRestore();
    }
  });

  it('groups fit and zoom under Stack, not Global', () => {
    render(<ShortcutsPanel />);
    const stack = screen.getByRole('region', { name: 'Stack' });
    expect(within(stack).getAllByText('Fit view')).toHaveLength(2);
    expect(within(stack).getByText('Zoom in')).toBeInTheDocument();
    expect(within(stack).getByText('Zoom out')).toBeInTheDocument();
    const global = screen.getByRole('region', { name: 'Global' });
    expect(within(global).queryByText('Fit view')).not.toBeInTheDocument();
    expect(within(global).queryByText('Zoom in')).not.toBeInTheDocument();
    expect(within(global).queryByText('Zoom out')).not.toBeInTheDocument();
  });
});

describe('shortcut discovery', () => {
  beforeEach(() => {
    useUIStore.setState({ shortcutsOpen: false });
  });

  it('opens the panel on ? and ignores the key inside a field or dialog', () => {
    render(<ShortcutHarness />);
    fireEvent.keyDown(window, { key: '?' });
    expect(screen.getByRole('dialog', { name: 'Keyboard shortcuts' })).toBeInTheDocument();

    act(() => {
      useUIStore.setState({ shortcutsOpen: false });
    });
    expect(screen.queryByRole('dialog', { name: 'Keyboard shortcuts' })).not.toBeInTheDocument();

    fireEvent.keyDown(screen.getByRole('textbox', { name: 'Search field' }), { key: '?' });
    expect(screen.queryByRole('dialog', { name: 'Keyboard shortcuts' })).not.toBeInTheDocument();

    fireEvent.keyDown(screen.getByRole('button', { name: 'Inside dialog' }), { key: '?' });
    expect(screen.queryByRole('dialog', { name: 'Keyboard shortcuts' })).not.toBeInTheDocument();
  });
});
