import { describe, it, expect, beforeEach, vi } from 'vitest';
import '@testing-library/jest-dom';
import { render, screen, cleanup, fireEvent, act } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { AccessLens } from '../components/stack/AccessLens';
import { AccessLensEditorBody } from '../components/stack/AccessLensEditorBody';
import { Modal } from '../components/ui/Modal';
import { useStackStore } from '../stores/useStackStore';
import { useAccessLensStore } from '../stores/useAccessLensStore';
import type { ClientStatus, MCPServerStatus } from '../types';

const SERVERS: MCPServerStatus[] = [
  { name: 'github', transport: 'http', initialized: true, toolCount: 2, tools: ['search', 'create'] },
  { name: 'gitlab', transport: 'http', initialized: true, toolCount: 1, tools: ['list'] },
];

const CURSOR: ClientStatus = {
  name: 'Cursor',
  slug: 'cursor',
  detected: true,
  linked: true,
  transport: 'native HTTP',
  effectiveScope: { configured: true, unscoped: false, servers: ['github'], tools: ['github__search', 'github__create'] },
};

function renderLens() {
  return render(
    <MemoryRouter>
      <AccessLens servers={SERVERS} />
    </MemoryRouter>,
  );
}

beforeEach(() => {
  cleanup();
  useAccessLensStore.getState().clearDraft();
  useAccessLensStore.setState({ enabled: false, isSaving: false });
  useStackStore.setState({ clients: [CURSOR], selectedNodeId: null });
});

describe('AccessLensEditorBody', () => {
  it('names MCP servers in the hint, count, and empty-list warning', () => {
    useAccessLensStore.setState({
      clientName: 'Cursor',
      clientSlug: 'cursor',
      draft: [],
    });
    render(<AccessLensEditorBody servers={SERVERS} />);
    expect(screen.getByText(/narrow a granted MCP server to specific tools/)).toBeInTheDocument();
    expect(document.body.textContent).toMatch(/0\s+of\s+2\s+MCP servers/);
    const warning = screen.getByText(/Select at least one MCP server to save/);
    expect(warning.textContent).toContain('all MCP servers');
    expect(warning.textContent).toContain('deny');
    expect(warning.textContent).not.toContain('all servers');
  });
});

describe('AccessLens', () => {
  it('exposes the header toggle with aria-pressed reflecting mode', () => {
    renderLens();
    const toggle = screen.getByRole('button', { name: 'Toggle Access Lens' });
    expect(toggle).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(toggle);
    expect(screen.getByRole('button', { name: 'Toggle Access Lens' })).toHaveAttribute('aria-pressed', 'true');
  });

  it('hints to select a client when none is selected', () => {
    renderLens();
    fireEvent.click(screen.getByRole('button', { name: 'Toggle Access Lens' }));
    expect(screen.getByText(/Select a client to shape its access/i)).toBeInTheDocument();
  });

  it('seeds a draft and shows the action bar once dirty', () => {
    renderLens();
    fireEvent.click(screen.getByRole('button', { name: 'Toggle Access Lens' }));

    // Select the client; the seeding effect mirrors its saved scope as baseline.
    act(() => {
      useStackStore.setState({ selectedNodeId: 'client-cursor' });
    });
    expect(screen.getByText('Cursor')).toBeInTheDocument();
    expect(screen.getByText(/click MCP servers to grant or revoke/)).toBeInTheDocument();
    // Clean draft → no action bar yet.
    expect(screen.queryByRole('button', { name: 'Save access scope' })).not.toBeInTheDocument();

    // Grant gitlab in the draft → dirty → action bar appears with live impact.
    act(() => {
      useAccessLensStore.getState().toggleServer('gitlab');
    });
    expect(screen.getByRole('button', { name: 'Save access scope' })).toBeInTheDocument();
    // Live impact text spans multiple nodes; assert on the combined content.
    expect(document.body.textContent).toMatch(/2\s*MCP servers granted/);
    expect(document.body.textContent).not.toMatch(/2\s*servers granted/);
  });

  it('names an initializing granted MCP server', () => {
    render(
      <MemoryRouter>
        <AccessLens servers={[{ ...SERVERS[0], initialized: false }, SERVERS[1]]} />
      </MemoryRouter>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Toggle Access Lens' }));
    act(() => {
      useStackStore.setState({ selectedNodeId: 'client-cursor' });
    });
    act(() => {
      useAccessLensStore.getState().setServerToolMode('github', 'custom');
      useAccessLensStore.getState().toggleTool('github', 'search');
    });
    expect(screen.getByText(/A granted MCP server is still initializing/)).toBeInTheDocument();
  });

  it('uses the singular MCP server label for one grant', () => {
    useStackStore.setState({
      clients: [{
        ...CURSOR,
        effectiveScope: { configured: true, unscoped: false, servers: ['github', 'gitlab'], tools: [] },
      }],
      selectedNodeId: 'client-cursor',
    });
    useAccessLensStore.setState({ enabled: true });
    renderLens();
    act(() => {
      useAccessLensStore.getState().toggleServer('gitlab');
    });
    expect(document.body.textContent).toMatch(/1\s*MCP server granted/);
    expect(document.body.textContent).not.toMatch(/1\s*MCP servers granted/);
  });

  it('reverts the draft when Discard is clicked', () => {
    renderLens();
    fireEvent.click(screen.getByRole('button', { name: 'Toggle Access Lens' }));
    act(() => {
      useStackStore.setState({ selectedNodeId: 'client-cursor' });
    });
    act(() => {
      useAccessLensStore.getState().toggleServer('gitlab');
    });
    fireEvent.click(screen.getByRole('button', { name: /Discard/ }));
    expect(useAccessLensStore.getState().draft).toEqual(['github']);
  });

  it('prompts discard-with-confirm when turning the mode off while dirty', () => {
    renderLens();
    fireEvent.click(screen.getByRole('button', { name: 'Toggle Access Lens' }));
    act(() => {
      useStackStore.setState({ selectedNodeId: 'client-cursor' });
    });
    act(() => {
      useAccessLensStore.getState().toggleServer('gitlab');
    });
    // Click the toggle to turn off → confirm appears, mode still on until resolved.
    fireEvent.click(screen.getByRole('button', { name: 'Toggle Access Lens' }));
    expect(screen.getByText(/discard unsaved access changes/i)).toBeInTheDocument();
    expect(useAccessLensStore.getState().enabled).toBe(true);

    // Discard → mode off, draft cleared.
    fireEvent.click(screen.getByRole('button', { name: 'Discard changes' }));
    expect(useAccessLensStore.getState().enabled).toBe(false);
    expect(useAccessLensStore.getState().clientSlug).toBeNull();
  });

  it('lets an unrelated modal close on Escape and stays enabled', () => {
    const onClose = vi.fn();
    render(
      <MemoryRouter>
        <AccessLens servers={SERVERS} />
        <Modal isOpen onClose={onClose} title="Preferences">
          <button type="button">Theme</button>
        </Modal>
      </MemoryRouter>,
    );
    act(() => {
      useAccessLensStore.setState({ enabled: true });
    });
    fireEvent.keyDown(screen.getByRole('button', { name: 'Theme' }), { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(useAccessLensStore.getState().enabled).toBe(true);
  });

  it('still exits on Escape when no modal is open', () => {
    renderLens();
    fireEvent.click(screen.getByRole('button', { name: 'Toggle Access Lens' }));
    expect(useAccessLensStore.getState().enabled).toBe(true);
    fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(useAccessLensStore.getState().enabled).toBe(false);
  });
});
