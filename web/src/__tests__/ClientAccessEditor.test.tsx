import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen, fireEvent, waitFor, within, act } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router';
import '@testing-library/jest-dom';
import { ClientAccessEditor } from '../components/workspaces/ClientAccessEditor';
import { useStackStore } from '../stores/useStackStore';
import { TOOL_NAME_DELIMITER } from '../lib/constants';
import * as api from '../lib/api';
import type { ClientStatus, MCPServerStatus, Tool } from '../types';

vi.mock('../components/ui/Toast', () => ({ showToast: vi.fn() }));

const D = TOOL_NAME_DELIMITER;

function server(name: string, tools: string[]): MCPServerStatus {
  return {
    name,
    transport: 'stdio',
    initialized: true,
    toolCount: tools.length,
    tools,
    healthy: true,
  } as unknown as MCPServerStatus;
}

function linkedClient(scope?: ClientStatus['effectiveScope']): ClientStatus {
  return {
    name: 'Cursor',
    slug: 'cursor',
    detected: true,
    linked: true,
    transport: 'native HTTP',
    effectiveScope: scope,
  };
}

const SERVERS = [server('github', ['a', 'b']), server('gitlab', ['x'])];

beforeEach(() => {
  // jsdom has no layout, so a focus trap sees no focusable elements unless
  // offsetParent is stubbed (same approach as ConfirmDialog.test.tsx).
  Object.defineProperty(HTMLElement.prototype, 'offsetParent', {
    configurable: true,
    get() {
      return this.parentNode;
    },
  });
  const catalog = [
    { name: `github${D}a`, description: 'Tool A', inputSchema: {} },
    { name: `github${D}b`, description: 'Tool B', inputSchema: {} },
    { name: `gitlab${D}x`, description: 'Tool X', inputSchema: {} },
  ] as Tool[];
  useStackStore.setState({
    clients: [
      linkedClient({
        configured: true,
        unscoped: false,
        servers: ['github', 'gitlab'],
        tools: [`github${D}a`, `github${D}b`, `gitlab${D}x`],
      }),
    ],
    toolCatalog: catalog,
  });
});

function renderEditor(
  props: Partial<{ isOpen: boolean; onClose: () => void; initialSlug: string | null }> = {},
) {
  const onClose = props.onClose ?? vi.fn();
  return render(
    <MemoryRouter>
      <ClientAccessEditor
        isOpen={props.isOpen ?? true}
        onClose={onClose}
        servers={SERVERS}
        initialSlug={props.initialSlug}
      />
    </MemoryRouter>,
  );
}

function nextFrame(): Promise<void> {
  return new Promise((resolve) => requestAnimationFrame(() => resolve()));
}

describe('ClientAccessEditor — tool axis', () => {
  it('renders an All/Custom tool group for each granted server', () => {
    renderEditor();
    // Both granted servers expose the All/Custom toggle; full-coverage saved
    // lists seed as All. (Three "All" buttons: two tool groups plus the
    // pane's select-all-servers action.)
    expect(screen.getAllByRole('button', { name: 'All' })).toHaveLength(3);
    expect(screen.getAllByRole('button', { name: 'Custom' })).toHaveLength(2);
    expect(screen.getByText(/All 2 tools of/)).toBeInTheDocument();
    // The "managed in stack.yaml" note must not render alongside the live
    // tool editor.
    expect(screen.queryByText(/managed in stack\.yaml/i)).not.toBeInTheDocument();
  });

  it('narrowing a server to Custom enables save and writes the flattened allow-list', async () => {
    const updateSpy = vi
      .spyOn(api, 'updateClientScope')
      .mockResolvedValue({
        client: 'cursor',
        profileKey: 'cursor',
        reloaded: true,
      } as unknown as Awaited<ReturnType<typeof api.updateClientScope>>);
    vi.spyOn(api, 'fetchClients').mockResolvedValue([]);
    vi.spyOn(api, 'fetchStatus').mockResolvedValue({
      gateway: { name: 'g', version: '1' },
      'mcp-servers': [],
    } as unknown as Awaited<ReturnType<typeof api.fetchStatus>>);

    renderEditor();
    // Switch github (the first group) to Custom; the seeded selection covers
    // the full set, so drop one tool to actually narrow it.
    fireEvent.click(screen.getAllByRole('button', { name: 'Custom' })[0]);
    fireEvent.click(screen.getByRole('checkbox', { name: /Tool A/ }));

    const save = screen.getByRole('button', { name: /save client access and reload/i });
    expect(save).toBeEnabled();
    fireEvent.click(save);

    await waitFor(() =>
      expect(updateSpy).toHaveBeenCalledWith('cursor', {
        servers: ['github', 'gitlab'],
        tools: [`github${D}b`, `gitlab${D}x`],
      }),
    );
  });

  it('blocks save with a visible warning when a Custom selection is empty', () => {
    renderEditor();
    fireEvent.click(screen.getAllByRole('button', { name: 'Custom' })[0]);
    // Clear both seeded tools via the tri-state parent ("Clear all").
    fireEvent.click(screen.getByRole('checkbox', { name: /clear all/i }));

    expect(screen.getByText(/custom tool selection with nothing picked/i)).toBeInTheDocument();
    const save = screen.getByRole('button', { name: 'Fix issues to save' });
    expect(save).toBeDisabled();
    expect(save).toHaveTextContent('Fix issues to save');
    expect(screen.queryByText('Saved')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Saved' })).not.toBeInTheDocument();
    expect(screen.getByText('Unsaved changes')).toBeInTheDocument();
  });
});

function namedClient(
  name: string,
  slug: string,
  linked = true,
  scope?: ClientStatus['effectiveScope'],
): ClientStatus {
  return {
    name,
    slug,
    detected: true,
    linked,
    transport: 'native HTTP',
    effectiveScope: scope,
  };
}

const configuredScope: ClientStatus['effectiveScope'] = {
  configured: true,
  unscoped: false,
  servers: ['github', 'gitlab'],
  tools: [`github${D}a`, `github${D}b`, `gitlab${D}x`],
};

function seedLinked(scope?: ClientStatus['effectiveScope']) {
  useStackStore.setState({
    clients: [
      namedClient('Cursor', 'cursor', true, scope),
      namedClient('Windsurf', 'windsurf', true, scope),
    ],
  });
}

function savedScope(slug: string) {
  return {
    client: slug,
    profileKey: slug,
    servers: [] as string[],
    tools: [] as string[],
    reloaded: true,
  } as unknown as Awaited<ReturnType<typeof api.updateClientScope>>;
}

describe('ClientAccessEditor — unsaved state', () => {
  it('names a clean save button No changes and shows no unsaved status', () => {
    renderEditor();
    const save = screen.getByRole('button', { name: 'No changes' });
    expect(save).toBeDisabled();
    expect(save).toHaveTextContent('No changes');
    expect(screen.queryByText('Unsaved changes')).not.toBeInTheDocument();
    expect(screen.queryByText('Saved')).not.toBeInTheDocument();
  });

  it('marks the active row unsaved and does nothing when that row is clicked again', () => {
    seedLinked(configuredScope);
    renderEditor();
    fireEvent.click(screen.getByRole('checkbox', { name: 'github' }));
    const list = screen.getByRole('complementary', { name: 'Client list' });
    expect(within(list).getByText('unsaved')).toBeInTheDocument();
    fireEvent.click(within(list).getByRole('button', { name: /Cursor/ }));
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Cursor' })).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'github' })).toHaveAttribute('aria-checked', 'false');
  });

  it('asks before switching away from a dirty client and keeps the draft on cancel', () => {
    seedLinked(configuredScope);
    renderEditor();
    fireEvent.click(screen.getByRole('checkbox', { name: 'github' }));
    const list = screen.getByRole('complementary', { name: 'Client list' });
    fireEvent.click(within(list).getByRole('button', { name: /Windsurf/ }));

    const dialog = screen.getByRole('alertdialog');
    expect(dialog).toHaveTextContent('Discard unsaved access changes to Cursor?');
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));

    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Cursor' })).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'github' })).toHaveAttribute('aria-checked', 'false');

    fireEvent.click(within(list).getByRole('button', { name: /Windsurf/ }));
    fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Discard' }));
    expect(screen.getByRole('heading', { name: 'Windsurf' })).toBeInTheDocument();
    expect(screen.queryByText('Unsaved changes')).not.toBeInTheDocument();
  });

  it('switches immediately when the pane is clean', () => {
    seedLinked(configuredScope);
    renderEditor();
    const list = screen.getByRole('complementary', { name: 'Client list' });
    fireEvent.click(within(list).getByRole('button', { name: /Windsurf/ }));
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Windsurf' })).toBeInTheDocument();
  });

  it('asks before closing a dirty pane and calls onClose only after confirm', () => {
    const onClose = vi.fn();
    renderEditor({ onClose });
    fireEvent.click(screen.getByRole('checkbox', { name: 'github' }));

    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(screen.getByRole('alertdialog')).toHaveTextContent(/and close/);
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('opens the close confirm from Escape and a second Escape closes only the confirm', () => {
    const onClose = vi.fn();
    renderEditor({ onClose });
    fireEvent.click(screen.getByRole('checkbox', { name: 'github' }));

    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.getByRole('alertdialog')).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole('heading', { name: 'Cursor' })).toBeInTheDocument();
  });

  it('opens the close confirm from the backdrop', () => {
    const onClose = vi.fn();
    renderEditor({ onClose });
    fireEvent.click(screen.getByRole('checkbox', { name: 'github' }));
    const backdrop = screen.getByRole('dialog').parentElement?.firstElementChild;
    expect(backdrop).toBeTruthy();
    fireEvent.click(backdrop!);
    expect(screen.getByRole('alertdialog')).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('keeps Tab inside the close confirm', async () => {
    renderEditor();
    fireEvent.click(screen.getByRole('checkbox', { name: 'github' }));
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    const dialog = screen.getByRole('alertdialog');
    await act(async () => {
      await nextFrame();
    });

    const discard = within(dialog).getByRole('button', { name: 'Discard' });
    const cancel = within(dialog).getByRole('button', { name: 'Cancel' });
    discard.focus();
    fireEvent.keyDown(document, { key: 'Tab' });
    expect(dialog.contains(document.activeElement)).toBe(true);

    cancel.focus();
    fireEvent.keyDown(document, { key: 'Tab', shiftKey: true });
    expect(dialog.contains(document.activeElement)).toBe(true);
  });

  it('closes immediately when the pane is clean', () => {
    const onClose = vi.fn();
    renderEditor({ onClose });
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('warns on page unload only while the open pane is dirty', () => {
    const add = vi.spyOn(window, 'addEventListener');
    renderEditor();
    expect(add).not.toHaveBeenCalledWith('beforeunload', expect.any(Function));
    fireEvent.click(screen.getByRole('checkbox', { name: 'github' }));
    expect(add).toHaveBeenCalledWith('beforeunload', expect.any(Function));
    add.mockRestore();
  });

  it('does not switch clients or confirm a discard while a save is in flight', async () => {
    seedLinked(configuredScope);
    let release: (value: Awaited<ReturnType<typeof api.updateClientScope>>) => void = () => {};
    vi.spyOn(api, 'updateClientScope').mockImplementation(
      () =>
        new Promise((resolve) => {
          release = resolve;
        }),
    );
    vi.spyOn(api, 'fetchClients').mockResolvedValue([
      namedClient('Cursor', 'cursor', true, {
        configured: true,
        unscoped: false,
        servers: ['gitlab'],
        tools: configuredScope.tools,
      }),
      namedClient('Windsurf', 'windsurf', true, configuredScope),
    ]);
    vi.spyOn(api, 'fetchStatus').mockResolvedValue({
      gateway: { name: 'g', version: '1' },
      'mcp-servers': [],
    } as unknown as Awaited<ReturnType<typeof api.fetchStatus>>);
    renderEditor();
    fireEvent.click(screen.getByRole('checkbox', { name: 'github' }));
    fireEvent.click(screen.getByRole('button', { name: /save client access and reload/i }));

    const list = screen.getByRole('complementary', { name: 'Client list' });
    expect(within(list).getByRole('button', { name: /Windsurf/ })).toBeDisabled();
    fireEvent.click(within(list).getByRole('button', { name: /Windsurf/ }));
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Cursor' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(screen.getByRole('button', { name: 'Discard' })).toBeDisabled();

    await act(async () => {
      release(savedScope('cursor'));
    });
    await waitFor(() => {
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    });
    expect(screen.getByRole('heading', { name: 'Cursor' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'No changes' })).toBeDisabled();
  });
});

describe('ClientAccessEditor — reset and not linked', () => {
  function mount(isOpen: boolean, onClose: () => void, initialSlug?: string) {
    return (
      <MemoryRouter>
        <ClientAccessEditor
          isOpen={isOpen}
          onClose={onClose}
          servers={SERVERS}
          initialSlug={initialSlug}
        />
      </MemoryRouter>
    );
  }

  it('returns to the first linked client after a clean close and reopen', () => {
    seedLinked(configuredScope);
    const onClose = vi.fn();
    const { rerender } = render(mount(true, onClose));
    fireEvent.click(
      within(screen.getByRole('complementary', { name: 'Client list' })).getByRole('button', {
        name: /Windsurf/,
      }),
    );
    expect(screen.getByRole('heading', { name: 'Windsurf' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    rerender(mount(false, onClose));
    rerender(mount(true, onClose));
    expect(screen.getByRole('heading', { name: 'Cursor' })).toBeInTheDocument();
  });

  it('returns to initialSlug after a clean close and reopen', () => {
    seedLinked(configuredScope);
    const onClose = vi.fn();
    const { rerender } = render(mount(true, onClose, 'windsurf'));
    expect(screen.getByRole('heading', { name: 'Windsurf' })).toBeInTheDocument();
    fireEvent.click(
      within(screen.getByRole('complementary', { name: 'Client list' })).getByRole('button', {
        name: /Cursor/,
      }),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    rerender(mount(false, onClose, 'windsurf'));
    rerender(mount(true, onClose, 'windsurf'));
    expect(screen.getByRole('heading', { name: 'Windsurf' })).toBeInTheDocument();
  });

  it('drops a discarded draft and the confirm when reopened', () => {
    const onClose = vi.fn();
    const { rerender } = render(mount(true, onClose));
    fireEvent.click(screen.getByRole('checkbox', { name: 'github' }));
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
    rerender(mount(false, onClose));
    rerender(mount(true, onClose));
    expect(screen.queryByText('Unsaved changes')).not.toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'github' })).toHaveAttribute('aria-checked', 'true');
  });

  it('shows a not-linked message for a known unlinked slug and leaves no row current', () => {
    useStackStore.setState({
      clients: [
        namedClient('Cursor', 'cursor', true, configuredScope),
        namedClient('Zed', 'zed', false),
      ],
    });
    renderEditor({ initialSlug: 'zed' });
    expect(screen.getByText(/Zed is not linked/)).toBeInTheDocument();
    expect(screen.getByText(/Access can be set once it is linked/)).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Cursor' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { current: true })).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Open in Connections' })).toHaveAttribute(
      'href',
      '/connections?client=zed',
    );

    fireEvent.click(screen.getByRole('button', { name: /Cursor/ }));
    expect(screen.getByRole('heading', { name: 'Cursor' })).toBeInTheDocument();
    expect(screen.queryByText(/is not linked/)).not.toBeInTheDocument();
  });

  it('names an unknown slug in the not-linked message', () => {
    renderEditor({ initialSlug: 'missing' });
    expect(screen.getByText(/missing is not linked/)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Open in Connections' })).toHaveAttribute(
      'href',
      '/connections?client=missing',
    );
    expect(screen.queryByRole('heading', { name: 'Cursor' })).not.toBeInTheDocument();
  });

  it('replaces the not-linked message when that client becomes linked', () => {
    useStackStore.setState({
      clients: [
        namedClient('Cursor', 'cursor', true, configuredScope),
        namedClient('Zed', 'zed', false),
      ],
    });
    renderEditor({ initialSlug: 'zed' });
    expect(screen.getByText(/is not linked/)).toBeInTheDocument();
    act(() => {
      useStackStore.setState({
        clients: [
          namedClient('Cursor', 'cursor', true, configuredScope),
          namedClient('Zed', 'zed', true, configuredScope),
        ],
      });
    });
    expect(screen.getByRole('heading', { name: 'Zed' })).toBeInTheDocument();
    expect(screen.queryByText(/is not linked/)).not.toBeInTheDocument();
  });
});

describe('ClientAccessEditor — first save', () => {
  function mockWrites() {
    const update = vi.spyOn(api, 'updateClientScope').mockResolvedValue(savedScope('cursor'));
    vi.spyOn(api, 'fetchClients').mockResolvedValue([
      namedClient('Cursor', 'cursor', true, {
        configured: true,
        unscoped: false,
        servers: ['github'],
        tools: [],
      }),
      namedClient('Windsurf', 'windsurf', true, {
        configured: true,
        unscoped: true,
        servers: [],
        tools: [],
      }),
    ]);
    vi.spyOn(api, 'fetchStatus').mockResolvedValue({
      gateway: { name: 'g', version: '1' },
      'mcp-servers': [],
    } as unknown as Awaited<ReturnType<typeof api.fetchStatus>>);
    return update;
  }

  it('names the other linked client and writes an empty profile when the box stays checked', async () => {
    seedLinked(undefined);
    const update = mockWrites();
    renderEditor();
    expect(screen.getByText(/linked client/i)).toHaveTextContent('Windsurf');
    expect(screen.getByText(/unlisted client is denied as well/i)).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: /keep their access/i })).toBeChecked();

    fireEvent.click(screen.getByRole('checkbox', { name: 'gitlab' }));
    fireEvent.click(screen.getByRole('button', { name: /save client access and reload/i }));
    await waitFor(() => expect(update).toHaveBeenCalledTimes(2));
    expect(update).toHaveBeenNthCalledWith(1, 'cursor', { servers: ['github'] });
    expect(update).toHaveBeenNthCalledWith(2, 'windsurf', { servers: [] });
  });

  it('writes only the edited client when the keep-access box is unchecked', async () => {
    seedLinked(undefined);
    const update = mockWrites();
    renderEditor();
    fireEvent.click(screen.getByRole('checkbox', { name: /keep their access/i }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'gitlab' }));
    fireEvent.click(screen.getByRole('button', { name: /save client access and reload/i }));
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
    expect(update).toHaveBeenCalledWith('cursor', { servers: ['github'] });
  });

  it('keeps the generic banner when no other linked client would lose access', () => {
    useStackStore.setState({
      clients: [namedClient('Cursor', 'cursor', true, undefined)],
    });
    renderEditor();
    expect(screen.getByText(/denied by default/i)).toBeInTheDocument();
    expect(screen.queryByRole('checkbox', { name: /keep their access/i })).not.toBeInTheDocument();
  });

  it('does not offer keep-access once a clients block exists', () => {
    seedLinked(configuredScope);
    renderEditor();
    expect(screen.queryByRole('checkbox', { name: /keep their access/i })).not.toBeInTheDocument();
    expect(screen.queryByText(/unlisted client is denied/i)).not.toBeInTheDocument();
  });
});

describe('ClientAccessEditor — empty clients', () => {
  function LocationProbe() {
    const location = useLocation();
    return <div data-testid="location">{location.pathname + location.search}</div>;
  }

  it('opens Connections and still mentions gridctl link', async () => {
    useStackStore.setState({ clients: [] });
    render(
      <MemoryRouter initialEntries={['/tools']}>
        <Routes>
          <Route
            path="/tools"
            element={<ClientAccessEditor isOpen onClose={vi.fn()} servers={SERVERS} />}
          />
          <Route path="/connections" element={<div>CONNECTIONS</div>} />
        </Routes>
        <LocationProbe />
      </MemoryRouter>,
    );
    expect(screen.getByText(/gridctl link/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Open Connections' }));
    expect(await screen.findByText('CONNECTIONS')).toBeInTheDocument();
    expect(screen.getByTestId('location')).toHaveTextContent('/connections?spotlight=unlinked');
    expect(screen.queryByRole('button', { name: 'Open Connections' })).not.toBeInTheDocument();
  });
});
