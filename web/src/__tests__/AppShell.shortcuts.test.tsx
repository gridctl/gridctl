import { describe, it, expect, afterEach, vi } from 'vitest';
import { render, fireEvent } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router';
import { AppShell } from '../components/shell/AppShell';
import { useCanvasActionsStore } from '../stores/useCanvasActionsStore';

vi.mock('../components/layout/Header', () => ({ Header: () => null }));
vi.mock('../components/layout/StatusBar', () => ({ StatusBar: () => null }));
vi.mock('../components/palette/CommandPalette', () => ({ CommandPalette: () => null }));
vi.mock('../components/ui/Toast', () => ({ ToastContainer: () => null }));
vi.mock('../hooks/usePolling', () => ({ usePolling: () => ({ refresh: async () => {} }) }));
vi.mock('../hooks/useGlobalCommands', () => ({ useGlobalCommands: () => {} }));

// Fit and zoom durations are gated in the Canvas wrappers that these shortcuts
// call. This test locks the option objects those wrappers receive.
describe('AppShell canvas shortcuts', () => {
  afterEach(() => {
    useCanvasActionsStore.getState().clear();
  });

  function renderStack() {
    render(
      <MemoryRouter initialEntries={['/stack']}>
        <Routes>
          <Route path="*" element={<AppShell />} />
        </Routes>
      </MemoryRouter>,
    );
  }

  it('passes fit and zoom durations to the canvas action store', () => {
    const fitView = vi.fn();
    const zoomIn = vi.fn();
    const zoomOut = vi.fn();
    useCanvasActionsStore.getState().register({ fitView, zoomIn, zoomOut });
    renderStack();

    fireEvent.keyDown(window, { key: '0', metaKey: true });
    fireEvent.keyDown(window, { key: '+', metaKey: true });
    fireEvent.keyDown(window, { key: '-', metaKey: true });

    expect(fitView).toHaveBeenCalledWith({ padding: 0.2, duration: 300 });
    expect(zoomIn).toHaveBeenCalledWith({ duration: 200 });
    expect(zoomOut).toHaveBeenCalledWith({ duration: 200 });
  });

  it('accepts Ctrl as well as Cmd for the same durations', () => {
    const fitView = vi.fn();
    const zoomIn = vi.fn();
    const zoomOut = vi.fn();
    useCanvasActionsStore.getState().register({ fitView, zoomIn, zoomOut });
    renderStack();

    fireEvent.keyDown(window, { key: '0', ctrlKey: true });
    fireEvent.keyDown(window, { key: '=', ctrlKey: true });
    fireEvent.keyDown(window, { key: '-', ctrlKey: true });

    expect(fitView).toHaveBeenCalledWith({ padding: 0.2, duration: 300 });
    expect(zoomIn).toHaveBeenCalledWith({ duration: 200 });
    expect(zoomOut).toHaveBeenCalledWith({ duration: 200 });
  });
});
