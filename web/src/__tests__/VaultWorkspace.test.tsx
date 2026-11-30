import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, fireEvent, act, waitFor, within } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router';
import '@testing-library/jest-dom';
import { VaultWorkspace } from '../components/workspaces/VaultWorkspace';
import { ToastContainer } from '../components/ui/Toast';
import { useVaultStore } from '../stores/useVaultStore';
import { useStackStore } from '../stores/useStackStore';
import { NavigationGuardDialog } from '../components/shell/NavigationGuardDialog';
import * as api from '../lib/api';

// Resolve every vault API call to a benign no-op so the workspace renders
// without ever hitting the network.
vi.mock('../lib/api', async () => {
  const actual = await vi.importActual<typeof import('../lib/api')>('../lib/api');
  return {
    ...actual,
    fetchVariables: vi.fn().mockResolvedValue([]),
    fetchVariableSets: vi.fn().mockResolvedValue([]),
    fetchVariableUsage: vi.fn().mockResolvedValue({}),
    fetchVariableDrift: vi.fn().mockResolvedValue([]),
    createVariable: vi.fn().mockResolvedValue(undefined),
    getVariable: vi.fn().mockResolvedValue({ value: '' }),
    updateVariable: vi.fn().mockResolvedValue(undefined),
    deleteVariable: vi.fn().mockResolvedValue(undefined),
    createVariableSet: vi.fn().mockResolvedValue(undefined),
    deleteVariableSet: vi.fn().mockResolvedValue(undefined),
    assignVariableToSet: vi.fn().mockResolvedValue(undefined),
    fetchVariableStoreStatus: vi
      .fn()
      .mockResolvedValue({ locked: false, encrypted: false }),
    unlockVariableStore: vi.fn().mockResolvedValue(undefined),
    lockVariableStore: vi.fn().mockResolvedValue(undefined),
    relockVariableStore: vi.fn().mockResolvedValue({ status: 'locked' }),
    importVariables: vi.fn().mockResolvedValue({ imported: 0 }),
  };
});

afterEach(() => {
  // Lock confirmation toasts live in module state even when this render has
  // no container. Clear them so a later container does not see a stale one.
  act(() => {
    const view = screen.queryByRole('region', { name: 'Notifications' })
      ? null
      : render(<ToastContainer />);
    screen.queryAllByRole('button', { name: 'Dismiss' }).forEach((button) => {
      fireEvent.click(button);
    });
    view?.unmount();
  });
});

function renderWorkspace() {
  return render(
    <MemoryRouter initialEntries={['/vault']}>
      <VaultWorkspace />
    </MemoryRouter>,
  );
}

// Renders the workspace alongside a ToastContainer so drop-validation toasts
// (normally mounted by AppShell) are assertable in isolation.
function renderWithToasts() {
  return render(
    <MemoryRouter initialEntries={['/vault']}>
      <VaultWorkspace />
      <ToastContainer />
    </MemoryRouter>,
  );
}

// Duck-typed File — the drop path only reads name/type/text().
function fakeFile(name: string, content: string, type = ''): File {
  return { name, type, text: () => Promise.resolve(content) } as unknown as File;
}

function dispatchDrag(type: string, files: unknown[] = []) {
  const event = new Event(type, { bubbles: true, cancelable: true });
  Object.assign(event, { dataTransfer: { types: ['Files'], files } });
  act(() => {
    window.dispatchEvent(event);
  });
}

const OVERLAY_COPY = /drop a \.env or \.json file to import/i;

describe('VaultWorkspace fetch failures', () => {
  beforeEach(() => {
    useVaultStore.setState({
      variables: null,
      sets: null,
      loading: false,
      error: null,
      locked: false,
      encrypted: false,
    });
    vi.mocked(api.fetchVariableStoreStatus).mockReset();
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({ locked: false, encrypted: false });
  });

  it('renders a failed state when the store status request fails', async () => {
    vi.mocked(api.fetchVariableStoreStatus).mockRejectedValueOnce(new Error('store down'));
    renderWorkspace();
    expect(await screen.findByText('Variables unavailable')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /import from \.env/i })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(api.fetchVariableStoreStatus).toHaveBeenCalledTimes(2));
  });

  it('renders the teaching empty state when the store is not configured', async () => {
    vi.mocked(api.fetchVariableStoreStatus).mockRejectedValueOnce(
      new api.HTTPError(503, 'API error: 503 Service Unavailable'),
    );
    renderWorkspace();
    expect(await screen.findByRole('button', { name: /import from \.env/i })).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.queryByText('Variables unavailable')).not.toBeInTheDocument();
  });
});

describe('VaultWorkspace — empty state', () => {
  beforeEach(() => {
    useVaultStore.setState({
      variables: [],
      sets: [],
      loading: false,
      error: null,
      locked: false,
      encrypted: false,
    });
  });

  it('renders the workspace header label', async () => {
    renderWorkspace();
    expect(await screen.findByRole('heading', { level: 1, name: 'Variables' })).toBeInTheDocument();
  });

  it('shows list keyboard hints for the bindings the list actually wires', async () => {
    renderWorkspace();
    expect(await screen.findByText(/navigate/)).toBeInTheDocument();
    expect(screen.getByText(/first and last/)).toBeInTheDocument();
    expect(screen.getByText(/↵/)).toBeInTheDocument();
    const keys = screen.getAllByText(/^(j|k|Home|End|e|↵)$/);
    expect(keys.every((node) => node.tagName === 'KBD')).toBe(true);
    expect(screen.queryByText((_, node) => node?.tagName === 'KBD' && node.textContent === '/')).not.toBeInTheDocument();
  });

  it('renders an Import .env button in the header', async () => {
    renderWorkspace();
    expect(
      await screen.findByRole('button', { name: /^import \.env$/i }),
    ).toBeInTheDocument();
  });

  it('shows Import from .env as the primary empty-state CTA', async () => {
    renderWorkspace();
    expect(
      await screen.findByRole('button', { name: /import from \.env/i }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: /add one manually/i }),
    ).toBeInTheDocument();
  });

  it('opens the import modal when the header CTA is clicked', async () => {
    renderWorkspace();
    const cta = await screen.findByRole('button', { name: /^import \.env$/i });
    fireEvent.click(cta);
    expect(
      await screen.findByRole('dialog', { name: /import variables/i }),
    ).toBeInTheDocument();
  });

  it('renders an "All variables" pill in the left rail', async () => {
    renderWorkspace();
    expect(
      await screen.findByRole('button', { name: /all variables/i }),
    ).toBeInTheDocument();
  });
});

describe('VaultWorkspace — server filter', () => {
  const testVariables = [
    { key: 'POSTGRES_URL', type: 'string' as const, is_secret: true },
    { key: 'POSTGRES_PASSWORD', type: 'string' as const, is_secret: true },
    { key: 'REDIS_URL', type: 'string' as const, is_secret: false },
  ];

  // Exact usage index: which server/resource references each variable. The
  // filter now matches this (not a key substring), so POSTGRES_PASSWORD counts
  // for `postgres` even though its key shares no substring with another server.
  const testUsage = {
    POSTGRES_URL: [
      { kind: 'mcp-server' as const, name: 'postgres', field: 'env.POSTGRES_URL' },
    ],
    POSTGRES_PASSWORD: [
      { kind: 'resource' as const, name: 'postgres', field: 'env.POSTGRES_PASSWORD' },
    ],
    REDIS_URL: [
      { kind: 'mcp-server' as const, name: 'redis', field: 'env.REDIS_URL' },
    ],
  };

  beforeEach(() => {
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: false,
      encrypted: false,
    });
    vi.mocked(api.fetchVariables).mockResolvedValue(testVariables);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue(testUsage);
    useVaultStore.setState({
      variables: testVariables,
      sets: [],
      usage: testUsage,
      loading: false,
      error: null,
      locked: false,
      encrypted: false,
    });
  });

  it('filters to the exact consumers of the deep-linked server', async () => {
    render(
      <MemoryRouter initialEntries={['/vault?filter=server:postgres']}>
        <VaultWorkspace />
      </MemoryRouter>,
    );
    expect(await screen.findByText('POSTGRES_URL')).toBeInTheDocument();
    expect(screen.getByText('POSTGRES_PASSWORD')).toBeInTheDocument();
    expect(screen.queryByText('REDIS_URL')).not.toBeInTheDocument();
    // Exact-match banner — no "approximate" disclaimer.
    expect(screen.getByText(/variables used by/i)).toBeInTheDocument();
    expect(screen.getByText('postgres')).toBeInTheDocument();
    expect(screen.queryByText(/approximate/i)).not.toBeInTheDocument();
  });

  it('excludes a variable whose key contains the server name but is not referenced by it', async () => {
    // REDIS_URL's key has no "postgres" substring, and POSTGRES_* are only kept
    // because the usage index — not the key text — links them to postgres.
    render(
      <MemoryRouter initialEntries={['/vault?filter=server:redis']}>
        <VaultWorkspace />
      </MemoryRouter>,
    );
    expect(await screen.findByText('REDIS_URL')).toBeInTheDocument();
    expect(screen.queryByText('POSTGRES_URL')).not.toBeInTheDocument();
  });

  it('clears the banner and removes the filter when Clear is clicked', async () => {
    render(
      <MemoryRouter initialEntries={['/vault?filter=server:postgres']}>
        <VaultWorkspace />
      </MemoryRouter>,
    );
    const clearBtn = await screen.findByRole('button', {
      name: /clear server filter/i,
    });
    fireEvent.click(clearBtn);
    expect(await screen.findByText('REDIS_URL')).toBeInTheDocument();
    expect(screen.queryByText(/variables used by/i)).not.toBeInTheDocument();
  });

  it('warns about consumers in the delete confirmation', async () => {
    render(
      <MemoryRouter initialEntries={['/vault']}>
        <VaultWorkspace />
      </MemoryRouter>,
    );
    // Select the POSTGRES_URL row, then delete from the inspector header.
    const row = await screen.findByRole('option', { name: /POSTGRES_URL/i });
    fireEvent.click(row);
    fireEvent.click(
      await screen.findByRole('button', { name: /delete variable/i }),
    );

    expect(await screen.findByText(/used by 1 consumer/i)).toBeInTheDocument();
    expect(screen.getByText(/may break it/i)).toBeInTheDocument();
  });

  it('warns about set injection when deleting a set-injected variable', async () => {
    const injectedUsage = {
      POSTGRES_URL: [
        {
          kind: 'secrets-set' as const,
          name: 'dev',
          field: 'secrets.sets',
        },
      ],
    };
    vi.mocked(api.fetchVariableUsage).mockResolvedValue(injectedUsage);
    useVaultStore.setState({ usage: injectedUsage, usageLoaded: true });

    render(
      <MemoryRouter initialEntries={['/vault']}>
        <VaultWorkspace />
      </MemoryRouter>,
    );
    const row = await screen.findByRole('option', { name: /POSTGRES_URL/i });
    fireEvent.click(row);
    fireEvent.click(
      await screen.findByRole('button', { name: /delete variable/i }),
    );

    // The generic consumer warning fires (count > 0) plus the injection note.
    expect(await screen.findByText(/used by 1 consumer/i)).toBeInTheDocument();
    expect(
      screen.getByText(/injected into every server env/i),
    ).toBeInTheDocument();
  });

  it('finds variables by consumer server name in search', async () => {
    // "postgres" appears in POSTGRES_URL's consumers, not only its key; the
    // decisive case is REDIS_URL staying hidden while a usage-only match
    // (consumer name) keeps a variable visible.
    render(
      <MemoryRouter initialEntries={['/vault?q=postgres']}>
        <VaultWorkspace />
      </MemoryRouter>,
    );
    expect(await screen.findByText('POSTGRES_URL')).toBeInTheDocument();
    expect(screen.getByText('POSTGRES_PASSWORD')).toBeInTheDocument();
    expect(screen.queryByText('REDIS_URL')).not.toBeInTheDocument();
  });

  it('matches a variable whose key shares nothing with the query via usage', async () => {
    const vars = [
      { key: 'DB_TOKEN', type: 'string' as const, is_secret: true },
      { key: 'OTHER', type: 'string' as const, is_secret: true },
    ];
    const usageByName = {
      DB_TOKEN: [
        { kind: 'mcp-server' as const, name: 'zapier', field: 'command[4]' },
      ],
    };
    vi.mocked(api.fetchVariables).mockResolvedValue(vars);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue(usageByName);
    useVaultStore.setState({ variables: vars, usage: usageByName });

    render(
      <MemoryRouter initialEntries={['/vault?q=zapier']}>
        <VaultWorkspace />
      </MemoryRouter>,
    );
    expect(await screen.findByText('DB_TOKEN')).toBeInTheDocument();
    expect(screen.queryByText('OTHER')).not.toBeInTheDocument();
  });

  it('jumps to Stack when a consumer is clicked', async () => {
    render(
      <MemoryRouter initialEntries={['/vault']}>
        <Routes>
          <Route path="/vault" element={<VaultWorkspace />} />
          <Route path="/stack" element={<div>STACK PAGE</div>} />
        </Routes>
      </MemoryRouter>,
    );
    const row = await screen.findByRole('option', { name: /POSTGRES_URL/i });
    fireEvent.click(row);
    fireEvent.click(
      await screen.findByRole('button', { name: /go to postgres/i }),
    );
    expect(await screen.findByText('STACK PAGE')).toBeInTheDocument();
  });
});

describe('VaultWorkspace — inspector selection', () => {
  const testVariables = [
    { key: 'POSTGRES_URL', type: 'string' as const, is_secret: true },
    { key: 'REDIS_URL', type: 'string' as const, is_secret: true },
  ];
  const testUsage = {
    POSTGRES_URL: [
      { kind: 'mcp-server' as const, name: 'postgres', field: 'env.POSTGRES_URL' },
    ],
  };

  beforeEach(() => {
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: false,
      encrypted: false,
    });
    vi.mocked(api.fetchVariables).mockResolvedValue(testVariables);
    vi.mocked(api.fetchVariableSets).mockResolvedValue([]);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue(testUsage);
    vi.mocked(api.deleteVariable).mockResolvedValue(undefined);
    useVaultStore.setState({
      variables: testVariables,
      sets: [],
      usage: testUsage,
      recentlyEdited: {},
      loading: false,
      error: null,
      locked: false,
      encrypted: false,
    });
  });

  it('shows the overview pane while nothing is selected', async () => {
    renderWorkspace();
    expect(await screen.findByText('Variables overview')).toBeInTheDocument();
    expect(
      screen.queryByRole('heading', { name: 'POSTGRES_URL' }),
    ).not.toBeInTheDocument();
  });

  it('selects a row on click and shows its detail with usage first', async () => {
    renderWorkspace();
    const row = await screen.findByRole('option', { name: /POSTGRES_URL/i });
    fireEvent.click(row);

    expect(
      await screen.findByRole('option', { name: /POSTGRES_URL/i, selected: true }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('heading', { name: 'POSTGRES_URL' }),
    ).toBeInTheDocument();
    expect(screen.getByText('Referenced in stack')).toBeInTheDocument();
    expect(screen.getByText(/used by 1 site/i)).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: /go to postgres/i }),
    ).toBeInTheDocument();
  });

  it('restores the selection from a ?selected= deep link', async () => {
    render(
      <MemoryRouter initialEntries={['/vault?selected=POSTGRES_URL']}>
        <VaultWorkspace />
      </MemoryRouter>,
    );
    expect(
      await screen.findByRole('option', { name: /POSTGRES_URL/i, selected: true }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('heading', { name: 'POSTGRES_URL' }),
    ).toBeInTheDocument();
  });

  it('shows the orphan callout for a variable with no consumers', async () => {
    renderWorkspace();
    const row = await screen.findByRole('option', { name: /REDIS_URL/i });
    fireEvent.click(row);
    expect(
      await screen.findByText(/not referenced by/i),
    ).toBeInTheDocument();
  });

  it('falls back to the overview when the selection is filtered out', async () => {
    // The search query keeps REDIS_URL only, so the selected POSTGRES_URL is
    // filtered out of the list and the pane shows the overview instead.
    render(
      <MemoryRouter initialEntries={['/vault?selected=POSTGRES_URL&q=REDIS']}>
        <VaultWorkspace />
      </MemoryRouter>,
    );
    expect(await screen.findByText('Variables overview')).toBeInTheDocument();
    expect(
      screen.queryByRole('option', { name: /POSTGRES_URL/i }),
    ).not.toBeInTheDocument();
    const visible = screen.getByRole('option', { name: /REDIS_URL/i });
    expect(visible).toHaveAttribute('tabindex', '0');
  });

  it('clears the selection after deleting the inspected variable', async () => {
    renderWorkspace();
    const row = await screen.findByRole('option', { name: /POSTGRES_URL/i });
    fireEvent.click(row);
    fireEvent.click(
      await screen.findByRole('button', { name: /delete variable/i }),
    );
    fireEvent.click(
      await screen.findByRole('button', { name: /delete "POSTGRES_URL"/i }),
    );

    expect(await screen.findByText('Variables overview')).toBeInTheDocument();
    expect(vi.mocked(api.deleteVariable)).toHaveBeenCalledWith('POSTGRES_URL');
  });

  it('closes the inspector via its close button', async () => {
    renderWorkspace();
    fireEvent.click(
      await screen.findByRole('option', { name: /POSTGRES_URL/i }),
    );
    await screen.findByRole('heading', { name: 'POSTGRES_URL' });
    fireEvent.click(screen.getByRole('button', { name: /close inspector/i }));
    expect(await screen.findByText('Variables overview')).toBeInTheDocument();
  });

  it('keeps exactly one row in the tab order', async () => {
    renderWorkspace();
    const list = await screen.findByRole('listbox', { name: 'Variables' });
    const before = within(list).getAllByRole('option');
    expect(before.filter((option) => option.tabIndex === 0)).toEqual([before[0]]);
    expect(before[0]).toHaveAccessibleName(/POSTGRES_URL/i);
    expect(within(list).queryByText('used by')).not.toBeInTheDocument();
    const usedBy = screen.getByRole('button', { name: 'Sort by used by' });
    expect(usedBy).toHaveClass('whitespace-nowrap');
    expect(usedBy.parentElement).toHaveClass('grid-cols-[minmax(0,1.6fr)_4rem_minmax(0,0.8fr)_minmax(0,1.2fr)_6rem_4.5rem]');

    fireEvent.click(before[1]);
    const after = within(list).getAllByRole('option');
    expect(after.filter((option) => option.tabIndex === 0)).toEqual([after[1]]);
    expect(after[1]).toHaveAccessibleName(/REDIS_URL/i);
  });

  it('moves focus with selection when a row is focused', async () => {
    renderWorkspace();
    const postgres = await screen.findByRole('option', { name: /POSTGRES_URL/i });
    fireEvent.click(postgres);
    postgres.focus();
    fireEvent.keyDown(postgres, { key: 'ArrowDown' });
    const redis = await screen.findByRole('option', { name: /REDIS_URL/i, selected: true });
    expect(redis).toBe(document.activeElement);
  });

  it('moves focus when a click selects another row in the focused list', async () => {
    renderWorkspace();
    const postgres = await screen.findByRole('option', { name: /POSTGRES_URL/i });
    postgres.focus();
    fireEvent.click(screen.getByRole('option', { name: /REDIS_URL/i }));
    const redis = await screen.findByRole('option', { name: /REDIS_URL/i, selected: true });
    expect(redis).toBe(document.activeElement);
  });

  it('moves selection without taking focus from the search field', async () => {
    renderWorkspace();
    await screen.findByRole('option', { name: /POSTGRES_URL/i });
    const search = screen.getByRole('textbox', { name: 'Filter variables' });
    search.focus();
    fireEvent.keyDown(document.body, { key: 'ArrowDown' });
    expect(
      await screen.findByRole('option', { name: /POSTGRES_URL/i, selected: true }),
    ).toBeInTheDocument();
    expect(document.activeElement).toBe(search);
  });

  it('moves the selection with arrow keys', async () => {
    renderWorkspace();
    await screen.findByRole('option', { name: /POSTGRES_URL/i });

    fireEvent.keyDown(document.body, { key: 'ArrowDown' });
    expect(
      await screen.findByRole('option', { name: /POSTGRES_URL/i, selected: true }),
    ).toBeInTheDocument();

    fireEvent.keyDown(document.body, { key: 'ArrowDown' });
    expect(
      await screen.findByRole('option', { name: /REDIS_URL/i, selected: true }),
    ).toBeInTheDocument();
  });

  it('selects the last row on ArrowUp with nothing selected', async () => {
    renderWorkspace();
    await screen.findByRole('option', { name: /POSTGRES_URL/i });

    fireEvent.keyDown(document.body, { key: 'ArrowUp' });
    expect(
      await screen.findByRole('option', { name: /REDIS_URL/i, selected: true }),
    ).toBeInTheDocument();
  });

  it('edits the highlighted row after a click and an arrow move', async () => {
    vi.mocked(api.getVariable).mockClear();
    renderWorkspace();
    const postgres = await screen.findByRole('option', { name: /POSTGRES_URL/i });
    fireEvent.click(postgres);
    postgres.focus();

    fireEvent.keyDown(postgres, { key: 'ArrowDown' });
    const redis = await screen.findByRole('option', { name: /REDIS_URL/i, selected: true });
    expect(redis).toHaveFocus();

    expect(fireEvent.keyDown(document.activeElement!, { key: 'Enter' })).toBe(false);
    expect(await screen.findByRole('button', { name: 'Save' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'REDIS_URL' })).toBeInTheDocument();
    expect(api.getVariable).toHaveBeenCalledWith('REDIS_URL');
    expect(api.getVariable).not.toHaveBeenCalledWith('POSTGRES_URL');
  });

  it('selects and edits a focused row that was not selected', async () => {
    vi.mocked(api.getVariable).mockClear();
    renderWorkspace();
    const redis = await screen.findByRole('option', { name: /REDIS_URL/i });
    redis.focus();

    expect(fireEvent.keyDown(redis, { key: 'Enter' })).toBe(false);
    expect(
      await screen.findByRole('option', { name: /REDIS_URL/i, selected: true }),
    ).toBeInTheDocument();
    expect(await screen.findByRole('button', { name: 'Save' })).toBeInTheDocument();
    expect(api.getVariable).toHaveBeenCalledWith('REDIS_URL');
    expect(api.getVariable).toHaveBeenCalledTimes(1);
  });

  it('edits a focused row, not the previously selected one', async () => {
    vi.mocked(api.getVariable).mockClear();
    renderWorkspace();
    fireEvent.click(await screen.findByRole('option', { name: /POSTGRES_URL/i }));
    await screen.findByRole('heading', { name: 'POSTGRES_URL' });

    const redis = screen.getByRole('option', { name: /REDIS_URL/i });
    redis.focus();
    fireEvent.keyDown(redis, { key: 'Enter' });

    expect(await screen.findByRole('button', { name: 'Save' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'REDIS_URL' })).toBeInTheDocument();
    expect(api.getVariable).toHaveBeenCalledWith('REDIS_URL');
    expect(api.getVariable).not.toHaveBeenCalledWith('POSTGRES_URL');
  });

  it('leaves Enter on a toolbar button to the button', async () => {
    vi.mocked(api.getVariable).mockClear();
    renderWorkspace();
    const postgres = await screen.findByRole('option', { name: /POSTGRES_URL/i });
    fireEvent.click(postgres);
    await screen.findByRole('heading', { name: 'POSTGRES_URL' });

    const importButton = screen.getAllByRole('button', { name: /import \.env/i })[0];
    importButton.focus();
    expect(fireEvent.keyDown(importButton, { key: 'Enter' })).toBe(true);
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument();
    expect(api.getVariable).not.toHaveBeenCalled();
  });
});

describe('VaultWorkspace — mutation errors', () => {
  const variables = [
    { key: 'POSTGRES_URL', type: 'string' as const, is_secret: true },
  ];
  const sets = [{ name: 'prod', count: 1 }];

  beforeEach(() => {
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: false,
      encrypted: true,
      unlock_source: 'api',
    });
    vi.mocked(api.fetchVariables).mockResolvedValue(variables);
    vi.mocked(api.fetchVariableSets).mockResolvedValue(sets);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue({});
    useVaultStore.setState({
      variables,
      sets,
      usage: {},
      usageLoaded: true,
      recentlyEdited: {},
      loading: false,
      error: null,
      locked: false,
      encrypted: true,
      unlockSource: 'api',
    });
  });

  function dismissToasts() {
    const region = screen.getByRole('region', { name: 'Notifications' });
    within(region).queryAllByRole('button', { name: 'Dismiss' }).forEach((button) => {
      fireEvent.click(button);
    });
  }

  async function openDelete() {
    fireEvent.click(await screen.findByRole('option', { name: /POSTGRES_URL/i }));
    fireEvent.click(await screen.findByRole('button', { name: /delete variable/i }));
    fireEvent.click(await screen.findByRole('button', { name: /delete "POSTGRES_URL"/i }));
  }

  it('shows the server message when a delete fails, and nothing when cancelled', async () => {
    vi.mocked(api.deleteVariable).mockRejectedValueOnce(
      new api.HTTPError(409, 'variable is referenced by set prod'),
    );
    renderWithToasts();
    await openDelete();
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Delete variable failed: variable is referenced by set prod',
    );

    dismissToasts();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    vi.mocked(api.deleteVariable).mockRejectedValueOnce(new DOMException('x', 'AbortError'));
    await openDelete();
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('pauses a delete when the credential is rejected', async () => {
    vi.mocked(api.deleteVariable).mockRejectedValueOnce(new api.AuthError());
    renderWithToasts();
    await openDelete();
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Delete variable paused. Verify your gateway credential to resume.',
    );
  });

  it('shows the server message, an auth pause, and no toast for lock', async () => {
    vi.mocked(api.relockVariableStore).mockRejectedValueOnce(
      new api.HTTPError(409, 'store is in use'),
    );
    renderWithToasts();
    await act(async () => {
      fireEvent.click(await screen.findByRole('button', { name: 'Lock variables' }));
    });
    expect(await screen.findByRole('alert')).toHaveTextContent('Lock failed: store is in use');

    dismissToasts();
    vi.mocked(api.relockVariableStore).mockRejectedValueOnce(new api.AuthError());
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Lock variables' }));
    });
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Lock paused. Verify your gateway credential to resume.',
    );

    dismissToasts();
    vi.mocked(api.relockVariableStore).mockRejectedValueOnce(new DOMException('x', 'AbortError'));
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Lock variables' }));
      await Promise.resolve();
    });
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  async function saveSet(name: string) {
    fireEvent.click(await screen.findByRole('button', { name: /new set/i }));
    fireEvent.change(screen.getByLabelText('New set name'), { target: { value: name } });
    fireEvent.click(screen.getByRole('button', { name: 'Save set' }));
  }

  it('shows the server message, an auth pause, and no toast for create set', async () => {
    vi.mocked(api.createVariableSet).mockRejectedValueOnce(
      new api.HTTPError(400, 'set name is reserved'),
    );
    renderWithToasts();
    await saveSet('staging');
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Create set failed: set name is reserved',
    );

    dismissToasts();
    vi.mocked(api.createVariableSet).mockRejectedValueOnce(new api.AuthError());
    fireEvent.click(screen.getByRole('button', { name: 'Save set' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Create set paused. Verify your gateway credential to resume.',
    );

    dismissToasts();
    vi.mocked(api.createVariableSet).mockRejectedValueOnce(new DOMException('x', 'AbortError'));
    fireEvent.click(screen.getByRole('button', { name: 'Save set' }));
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  async function confirmDeleteSet() {
    fireEvent.click(await screen.findByRole('button', { name: 'Delete set prod' }));
    fireEvent.click(await screen.findByRole('button', { name: /delete "prod"/i }));
  }

  it('shows the server message, an auth pause, and no toast for delete set', async () => {
    vi.mocked(api.deleteVariableSet).mockRejectedValueOnce(
      new api.HTTPError(409, 'set is injected'),
    );
    renderWithToasts();
    await confirmDeleteSet();
    expect(await screen.findByRole('alert')).toHaveTextContent('Delete set failed: set is injected');

    dismissToasts();
    vi.mocked(api.deleteVariableSet).mockRejectedValueOnce(new api.AuthError());
    await confirmDeleteSet();
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Delete set paused. Verify your gateway credential to resume.',
    );

    dismissToasts();
    vi.mocked(api.deleteVariableSet).mockRejectedValueOnce(new DOMException('x', 'AbortError'));
    await confirmDeleteSet();
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  async function moveToProd() {
    fireEvent.click(await screen.findByRole('option', { name: /POSTGRES_URL/i }));
    fireEvent.change(await screen.findByLabelText('Move to set'), { target: { value: 'prod' } });
  }

  it('shows the server message, an auth pause, and no toast for move to set', async () => {
    vi.mocked(api.assignVariableToSet).mockRejectedValueOnce(
      new api.HTTPError(400, 'unknown set'),
    );
    renderWithToasts();
    await moveToProd();
    expect(await screen.findByRole('alert')).toHaveTextContent('Move to set failed: unknown set');

    dismissToasts();
    vi.mocked(api.assignVariableToSet).mockRejectedValueOnce(new api.AuthError());
    fireEvent.change(screen.getByLabelText('Move to set'), { target: { value: 'prod' } });
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Move to set paused. Verify your gateway credential to resume.',
    );

    dismissToasts();
    vi.mocked(api.assignVariableToSet).mockRejectedValueOnce(new DOMException('x', 'AbortError'));
    fireEvent.change(screen.getByLabelText('Move to set'), { target: { value: 'prod' } });
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });
});

describe('VaultWorkspace — unassigned filter', () => {
  const variables = [
    { key: 'API_KEY', type: 'string' as const, is_secret: true, set: 'dev' },
    { key: 'LOOSE_VAR', type: 'string' as const, is_secret: false },
  ];
  const sets = [{ name: 'dev', count: 1 }];

  beforeEach(() => {
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: false,
      encrypted: true,
    });
    vi.mocked(api.fetchVariables).mockResolvedValue(variables);
    vi.mocked(api.fetchVariableSets).mockResolvedValue(sets);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue({});
    useVaultStore.setState({
      variables,
      sets,
      usage: {},
      usageLoaded: true,
      recentlyEdited: {},
      loading: false,
      error: null,
      locked: false,
      encrypted: true,
    });
  });

  it('renders an Unassigned pill and filters to variables without a set', async () => {
    renderWorkspace();
    const pill = await screen.findByRole('button', { name: /unassigned/i });
    fireEvent.click(pill);

    expect(await screen.findByText('LOOSE_VAR')).toBeInTheDocument();
    expect(screen.queryByText('API_KEY')).not.toBeInTheDocument();
  });

  it('restores the unassigned filter from ?set=__none__', async () => {
    render(
      <MemoryRouter initialEntries={['/vault?set=__none__']}>
        <VaultWorkspace />
      </MemoryRouter>,
    );
    expect(await screen.findByText('LOOSE_VAR')).toBeInTheDocument();
    expect(screen.queryByText('API_KEY')).not.toBeInTheDocument();
  });
});

describe('VaultWorkspace — unencrypted secrets banner', () => {
  const variables = [
    { key: 'API_KEY', type: 'string' as const, is_secret: true },
  ];

  beforeEach(() => {
    sessionStorage.clear();
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: false,
      encrypted: false,
    });
    vi.mocked(api.fetchVariables).mockResolvedValue(variables);
    vi.mocked(api.fetchVariableSets).mockResolvedValue([]);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue({});
    useVaultStore.setState({
      variables,
      sets: [],
      usage: {},
      usageLoaded: true,
      recentlyEdited: {},
      loading: false,
      error: null,
      locked: false,
      encrypted: false,
    });
  });

  it('nudges to encrypt and opens the encrypt drawer', async () => {
    renderWorkspace();
    expect(
      await screen.findByText(/secret values are stored unencrypted/i),
    ).toBeInTheDocument();

    // The banner's Encrypt action opens the passphrase drawer in encrypt mode.
    const banner = screen
      .getByText(/secret values are stored unencrypted/i)
      .closest('div')?.parentElement;
    const encryptBtn = Array.from(
      banner?.querySelectorAll('button') ?? [],
    ).find((b) => b.textContent?.match(/encrypt/i));
    expect(encryptBtn).toBeTruthy();
    fireEvent.click(encryptBtn!);
    expect(
      await screen.findByPlaceholderText('New passphrase'),
    ).toBeInTheDocument();
  });

  it('dismisses for the session', async () => {
    renderWorkspace();
    fireEvent.click(
      await screen.findByRole('button', {
        name: /dismiss unencrypted secrets warning/i,
      }),
    );
    expect(
      screen.queryByText(/secret values are stored unencrypted/i),
    ).not.toBeInTheDocument();
  });
});

describe('VaultWorkspace — Lock action', () => {
  const variables = [{ key: 'API_KEY', type: 'string' as const, is_secret: true }];

  function seed(encrypted: boolean, unlockSource: string | null = null) {
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: false,
      encrypted,
      ...(unlockSource ? { unlock_source: unlockSource } : {}),
    });
    vi.mocked(api.fetchVariables).mockResolvedValue(variables);
    vi.mocked(api.fetchVariableSets).mockResolvedValue([]);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue({});
    vi.mocked(api.lockVariableStore).mockClear();
    vi.mocked(api.relockVariableStore).mockClear();
    useVaultStore.setState({
      variables,
      sets: [],
      usage: {},
      usageLoaded: true,
      recentlyEdited: {},
      loading: false,
      error: null,
      locked: false,
      encrypted,
      unlockSource,
    });
  }

  beforeEach(() => {
    sessionStorage.clear();
  });

  it('relocks an encrypted store directly without opening a passphrase form', async () => {
    seed(true, 'api');
    renderWithToasts();
    const lockBtn = await screen.findByRole('button', { name: 'Lock variables' });
    // After relock the gateway reports the store locked.
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({ locked: true, encrypted: true });
    await act(async () => {
      fireEvent.click(lockBtn);
    });
    expect(api.relockVariableStore).toHaveBeenCalledTimes(1);
    expect(api.lockVariableStore).not.toHaveBeenCalled();
    expect(screen.queryByPlaceholderText('New passphrase')).not.toBeInTheDocument();
    expect(screen.queryByPlaceholderText('Confirm passphrase')).not.toBeInTheDocument();
    expect(await screen.findByPlaceholderText('Enter passphrase')).toBeInTheDocument();
    const notifications = screen.getByRole('region', { name: 'Notifications' });
    const toast = within(notifications).getByText('Variables locked');
    // Toasts are module-global; dismiss so later tests start clean.
    fireEvent.click(within(toast.closest('[role="status"]') as HTMLElement).getByRole('button', { name: 'Dismiss' }));
    await waitFor(() =>
      expect(within(notifications).queryByText('Variables locked')).not.toBeInTheDocument(),
    );
  });

  it('does not report locked when the gateway was already locked', async () => {
    seed(true, 'api');
    vi.mocked(api.relockVariableStore).mockResolvedValueOnce({ status: 'already_locked' });
    renderWithToasts();
    const lockBtn = await screen.findByRole('button', { name: 'Lock variables' });
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({ locked: true, encrypted: true });
    await act(async () => {
      fireEvent.click(lockBtn);
    });
    await screen.findByPlaceholderText('Enter passphrase');
    expect(api.relockVariableStore).toHaveBeenCalledTimes(1);
    const notifications = screen.getByRole('region', { name: 'Notifications' });
    expect(within(notifications).queryByText('Variables locked')).not.toBeInTheDocument();
  });

  it('opens the encrypt form on a plaintext store and posts /api/var/lock', async () => {
    seed(false);
    renderWorkspace();
    const header = (await screen.findByRole('heading', { level: 1, name: 'Variables' })).closest('header')!;
    const encryptBtn = within(header).getByRole('button', { name: /^encrypt$/i });
    fireEvent.click(encryptBtn);
    fireEvent.change(await screen.findByPlaceholderText('New passphrase'), {
      target: { value: 'long-enough-passphrase' },
    });
    fireEvent.change(screen.getByPlaceholderText('Confirm passphrase'), {
      target: { value: 'long-enough-passphrase' },
    });
    expect(screen.getByText(/set a passphrase to encrypt/i)).toBeInTheDocument();
    expect(screen.queryByText(/re-enter passphrase to lock/i)).not.toBeInTheDocument();
    const submit = screen
      .getAllByRole('button', { name: /^encrypt$/i })
      .find((b) => !header.contains(b))!;
    await act(async () => {
      fireEvent.click(submit);
    });
    expect(api.lockVariableStore).toHaveBeenCalledWith('long-enough-passphrase');
    expect(api.relockVariableStore).not.toHaveBeenCalled();
  });

  it.each([
    ['stdin', 'Unlocked by prompt'],
    ['environment', 'Unlocked by environment'],
    ['passphrase_file', 'Unlocked by passphrase file'],
    ['api', 'Unlocked through the API'],
    ['cli', 'Unlocked by gridctl var unlock'],
  ])('shows the unlock source %s in the header', async (source, label) => {
    seed(true, source);
    renderWorkspace();
    expect(await screen.findByText(label)).toBeInTheDocument();
  });

  it.each([
    ['stdin', /passed on standard input/i],
    ['environment', /unlocked from the daemon's environment/i],
    ['passphrase_file', /unlocked from a passphrase file/i],
    ['cli', /unlocked by gridctl var unlock/i],
    [null, /how the store was unlocked is not recorded/i],
    ['mystery', /how the store was unlocked is not recorded/i],
  ] as const)('asks before locking when the unlock source is %s', async (source, sourceLine) => {
    seed(true, source);
    renderWorkspace();
    fireEvent.click(await screen.findByRole('button', { name: 'Lock variables' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Lock variables' });
    expect(api.relockVariableStore).not.toHaveBeenCalled();
    expect(dialog).toHaveTextContent(/drops the passphrase and variable values from memory/i);
    expect(dialog).toHaveTextContent(/stored file is unchanged/i);
    expect(dialog).toHaveTextContent(/cannot resolve/i);
    expect(dialog).toHaveTextContent(sourceLine);
    expect(dialog).toHaveTextContent(/to unlock again/i);
    expect(dialog).toHaveTextContent(/you need the passphrase/i);
    expect(dialog).toHaveTextContent('gridctl var unlock');
    expect(within(dialog).getByRole('button', { name: 'Lock variables' })).not.toHaveClass('bg-danger');
    if (source === 'stdin') {
      expect(dialog.textContent).not.toMatch(/prompt was shown/i);
      expect(dialog.textContent).not.toMatch(/you were prompted/i);
    }

    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(api.relockVariableStore).not.toHaveBeenCalled();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Lock variables' }));
    await screen.findByRole('alertdialog', { name: 'Lock variables' });
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(api.relockVariableStore).not.toHaveBeenCalled();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Lock variables' }));
    const again = await screen.findByRole('alertdialog', { name: 'Lock variables' });
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({ locked: true, encrypted: true });
    await act(async () => {
      fireEvent.click(within(again).getByRole('button', { name: 'Lock variables' }));
    });
    expect(api.relockVariableStore).toHaveBeenCalledTimes(1);
    expect(api.lockVariableStore).not.toHaveBeenCalled();
  });

  it('locks immediately when the store was unlocked through the API', async () => {
    seed(true, 'api');
    renderWorkspace();
    await act(async () => {
      fireEvent.click(await screen.findByRole('button', { name: 'Lock variables' }));
    });
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    expect(api.relockVariableStore).toHaveBeenCalledTimes(1);
  });

  it('shows no unlock source when none is recorded', async () => {
    seed(true);
    renderWorkspace();
    await screen.findByRole('button', { name: 'Lock variables' });
    expect(screen.queryByText(/^Unlocked /)).not.toBeInTheDocument();
  });
});

describe('VaultWorkspace — locked state', () => {
  beforeEach(() => {
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: true,
      encrypted: true,
    });
    useVaultStore.setState({
      variables: null,
      sets: null,
      loading: false,
      error: null,
      locked: true,
      encrypted: true,
    });
  });

  it('renders the unlock prompt and no header actions', async () => {
    renderWorkspace();
    // Wait for the workspace shell to settle so the lock prompt has rendered.
    await screen.findByRole('heading', { level: 1, name: 'Variables' });
    await screen.findByText('Variables locked');
    const passphraseInput = document.querySelector('input[type="password"]');
    expect(passphraseInput).not.toBeNull();
    // Header Import/Encrypt actions should not be present when locked.
    expect(
      screen.queryByRole('button', { name: /^import \.env$/i }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /^encrypt$/i }),
    ).not.toBeInTheDocument();
  });
});

describe('VaultWorkspace — recently edited indicator', () => {
  const variables = [
    { key: 'API_KEY', type: 'string' as const, is_secret: true, set: 'dev' },
    { key: 'DB_URL', type: 'string' as const, is_secret: true, set: 'prod' },
  ];
  const sets = [
    { name: 'dev', count: 1 },
    { name: 'prod', count: 1 },
  ];

  beforeEach(() => {
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: false,
      encrypted: false,
    });
    vi.mocked(api.fetchVariables).mockResolvedValue(variables);
    vi.mocked(api.fetchVariableSets).mockResolvedValue(sets);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue({});
  });

  it('marks only the set whose member was edited this session', async () => {
    useVaultStore.setState({
      variables,
      sets,
      usage: {},
      recentlyEdited: { API_KEY: Date.now() },
      loading: false,
      error: null,
      locked: false,
      encrypted: false,
    });
    renderWorkspace();
    // API_KEY belongs to "dev", so exactly one set pill carries the dot.
    const dots = await screen.findAllByTitle('Recently edited');
    expect(dots).toHaveLength(1);
    expect(dots[0]).toHaveAttribute('aria-label', 'Recently edited');
  });

  it('shows no indicator when nothing was edited this session', async () => {
    useVaultStore.setState({
      variables,
      sets,
      usage: {},
      recentlyEdited: {},
      loading: false,
      error: null,
      locked: false,
      encrypted: false,
    });
    renderWorkspace();
    await screen.findByRole('button', { name: /all variables/i });
    expect(screen.queryByTitle('Recently edited')).not.toBeInTheDocument();
  });
});

describe('VaultWorkspace — drag-and-drop import', () => {
  beforeEach(() => {
    // Reset fetch mocks so a prior block's variables don't leak in and create
    // duplicate-key matches between the list and the modal preview.
    vi.mocked(api.fetchVariables).mockResolvedValue([]);
    vi.mocked(api.fetchVariableSets).mockResolvedValue([]);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue({});
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: false,
      encrypted: false,
    });
    useVaultStore.setState({
      variables: [],
      sets: [],
      usage: {},
      recentlyEdited: {},
      loading: false,
      error: null,
      locked: false,
      encrypted: false,
    });
  });

  it('shows the dropzone overlay while a file is dragged over the page', async () => {
    renderWithToasts();
    await screen.findByRole('heading', { level: 1, name: 'Variables' });
    dispatchDrag('dragenter');
    expect(await screen.findByText(OVERLAY_COPY)).toBeInTheDocument();
  });

  it('opens the import modal pre-populated when a .env file is dropped', async () => {
    renderWithToasts();
    await screen.findByRole('heading', { level: 1, name: 'Variables' });
    dispatchDrag('drop', [fakeFile('app.env', 'FOO=bar')]);
    expect(
      await screen.findByRole('dialog', { name: /import variables/i }),
    ).toBeInTheDocument();
    expect(await screen.findByText('FOO')).toBeInTheDocument();
  });

  it('parses a dropped .json file into the preview', async () => {
    renderWithToasts();
    await screen.findByRole('heading', { level: 1, name: 'Variables' });
    dispatchDrag('drop', [
      fakeFile('vars.json', '{"variables":[{"key":"API_KEY","value":"sk"}]}'),
    ]);
    expect(
      await screen.findByRole('dialog', { name: /import variables/i }),
    ).toBeInTheDocument();
    expect(await screen.findByText('API_KEY')).toBeInTheDocument();
  });

  it('rejects an unsupported file type with a toast and no modal', async () => {
    renderWithToasts();
    await screen.findByRole('heading', { level: 1, name: 'Variables' });
    dispatchDrag('drop', [fakeFile('photo.png', 'binary', 'image/png')]);
    expect(
      await screen.findByText(/only \.env and \.json files/i),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('dialog', { name: /import variables/i }),
    ).not.toBeInTheDocument();
  });

  it('warns and skips an empty file', async () => {
    renderWithToasts();
    await screen.findByRole('heading', { level: 1, name: 'Variables' });
    dispatchDrag('drop', [fakeFile('empty.env', '   ')]);
    expect(await screen.findByText(/file looks empty/i)).toBeInTheDocument();
    expect(
      screen.queryByRole('dialog', { name: /import variables/i }),
    ).not.toBeInTheDocument();
  });

  it('imports the first of multiple dropped files and warns', async () => {
    renderWithToasts();
    await screen.findByRole('heading', { level: 1, name: 'Variables' });
    dispatchDrag('drop', [
      fakeFile('a.env', 'FOO=bar'),
      fakeFile('b.env', 'BAZ=qux'),
    ]);
    expect(await screen.findByText(/multiple files/i)).toBeInTheDocument();
    expect(
      await screen.findByRole('dialog', { name: /import variables/i }),
    ).toBeInTheDocument();
    expect(await screen.findByText('FOO')).toBeInTheDocument();
    expect(screen.queryByText('BAZ')).not.toBeInTheDocument();
  });

  it('suppresses the overlay while the import modal is already open', async () => {
    renderWithToasts();
    const cta = await screen.findByRole('button', { name: /^import \.env$/i });
    fireEvent.click(cta);
    await screen.findByRole('dialog', { name: /import variables/i });
    dispatchDrag('dragenter');
    expect(screen.queryByText(OVERLAY_COPY)).not.toBeInTheDocument();
  });
});

describe('VaultWorkspace — drag-and-drop while locked', () => {
  beforeEach(() => {
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: true,
      encrypted: true,
    });
    useVaultStore.setState({
      variables: null,
      sets: null,
      loading: false,
      error: null,
      locked: true,
      encrypted: true,
    });
  });

  it('does not show the overlay or open the modal when locked', async () => {
    renderWithToasts();
    await screen.findByText('Variables locked');
    dispatchDrag('dragenter');
    expect(screen.queryByText(OVERLAY_COPY)).not.toBeInTheDocument();
    dispatchDrag('drop', [fakeFile('a.env', 'FOO=bar')]);
    expect(
      screen.queryByRole('dialog', { name: /import variables/i }),
    ).not.toBeInTheDocument();
  });
});

// ---------------------------------------------------------------------------
// Drift banner + consumption chips
// ---------------------------------------------------------------------------

const driftVariables: api.Variable[] = [
  { key: 'PRESENT', type: 'string', is_secret: true },
];

function renderVault() {
  return render(
    <MemoryRouter initialEntries={['/vault']}>
      <VaultWorkspace />
    </MemoryRouter>,
  );
}

describe('VaultWorkspace — missing variable drift', () => {
  beforeEach(() => {
    sessionStorage.clear();
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: false,
      encrypted: true,
    });
    vi.mocked(api.fetchVariables).mockResolvedValue(driftVariables);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue({});
    vi.mocked(api.fetchVariableDrift).mockResolvedValue([]);
    useVaultStore.setState({
      variables: driftVariables,
      sets: [],
      usage: {},
      usageLoaded: true,
      drift: [],
      loading: false,
      error: null,
      locked: false,
      encrypted: true,
    });
  });

  it('warns when the stack references a key with no stored value', async () => {
    const drift = [
      {
        key: 'MISSING_KEY',
        consumers: [
          { kind: 'mcp-server' as const, name: 'github', field: 'auth.token' },
        ],
      },
    ];
    vi.mocked(api.fetchVariableDrift).mockResolvedValue(drift);
    useVaultStore.setState({ drift });

    renderVault();

    expect(await screen.findByText(/MISSING_KEY/)).toBeInTheDocument();
    expect(screen.getByText(/Applying will fail/i)).toBeInTheDocument();
  });

  it('stays silent when nothing is missing', async () => {
    renderVault();
    await screen.findByPlaceholderText(/search all variables/i);
    expect(screen.queryByText(/Applying will fail/i)).not.toBeInTheDocument();
  });

  it('stays silent while the usage index is unknown', async () => {
    // A failed usage fetch leaves membership unknowable, so the banner must
    // not assert drift it cannot confirm.
    vi.mocked(api.fetchVariableUsage).mockRejectedValue(new Error('boom'));
    vi.mocked(api.fetchVariableDrift).mockResolvedValue([
      { key: 'MISSING_KEY', consumers: [] },
    ]);
    useVaultStore.setState({
      usageLoaded: false,
      drift: [{ key: 'MISSING_KEY', consumers: [] }],
    });

    renderVault();
    await screen.findByPlaceholderText(/search all variables/i);
    // A locked or unknown index cannot answer membership, so asserting drift
    // would be a guess.
    expect(screen.queryByText(/Applying will fail/i)).not.toBeInTheDocument();
  });

  it('dismisses for the session', async () => {
    vi.mocked(api.fetchVariableDrift).mockResolvedValue([
      { key: 'MISSING_KEY', consumers: [] },
    ]);
    useVaultStore.setState({
      drift: [{ key: 'MISSING_KEY', consumers: [] }],
    });

    renderVault();
    const dismiss = await screen.findByLabelText(
      /dismiss missing variables warning/i,
    );
    fireEvent.click(dismiss);

    expect(screen.queryByText(/Applying will fail/i)).not.toBeInTheDocument();
  });

  it('seeds the import modal with the missing keys', async () => {
    const drift = [
      { key: 'MISSING_ONE', consumers: [] },
      { key: 'MISSING_TWO', consumers: [] },
    ];
    vi.mocked(api.fetchVariableDrift).mockResolvedValue(drift);
    useVaultStore.setState({ drift });

    renderVault();
    fireEvent.click(await screen.findByRole('button', { name: /create/i }));

    const textarea = await screen.findByDisplayValue(/MISSING_ONE=/);
    expect((textarea as HTMLTextAreaElement).value).toContain('MISSING_TWO=');
  });
});

describe('VaultWorkspace — consumption chips', () => {
  const chipVariables: api.Variable[] = [
    { key: 'EXPLICIT', type: 'string', is_secret: true },
    { key: 'INJECTED', type: 'string', is_secret: true },
    { key: 'UNUSED', type: 'string', is_secret: true },
  ];
  const chipUsage: Record<string, api.Consumer[]> = {
    EXPLICIT: [{ kind: 'mcp-server', name: 'github', field: 'env.EXPLICIT' }],
    INJECTED: [{ kind: 'secrets-set', name: 'dev', field: 'secrets.sets' }],
  };

  beforeEach(() => {
    sessionStorage.clear();
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: false,
      encrypted: true,
    });
    vi.mocked(api.fetchVariables).mockResolvedValue(chipVariables);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue(chipUsage);
    vi.mocked(api.fetchVariableDrift).mockResolvedValue([]);
    useVaultStore.setState({
      variables: chipVariables,
      sets: [],
      usage: chipUsage,
      usageLoaded: true,
      drift: [],
      loading: false,
      error: null,
      locked: false,
      encrypted: true,
    });
  });

  it('narrows the list to explicitly referenced variables', async () => {
    renderVault();
    fireEvent.click(await screen.findByRole('button', { name: /explicit refs/i }));

    expect(screen.getByText('EXPLICIT')).toBeInTheDocument();
    expect(screen.queryByText('INJECTED')).not.toBeInTheDocument();
    expect(screen.queryByText('UNUSED')).not.toBeInTheDocument();
  });

  it('narrows the list to set-injected variables', async () => {
    renderVault();
    fireEvent.click(await screen.findByRole('button', { name: /set-injected/i }));

    expect(screen.getByText('INJECTED')).toBeInTheDocument();
    expect(screen.queryByText('EXPLICIT')).not.toBeInTheDocument();
  });

  it('narrows the list to unreferenced variables', async () => {
    renderVault();
    fireEvent.click(await screen.findByRole('button', { name: /not referenced/i }));

    expect(screen.getByText('UNUSED')).toBeInTheDocument();
    expect(screen.queryByText('EXPLICIT')).not.toBeInTheDocument();
  });

  it('disables the chips when the usage index is unknown', async () => {
    vi.mocked(api.fetchVariableUsage).mockRejectedValue(new Error('boom'));
    useVaultStore.setState({ usage: {}, usageLoaded: false });
    renderVault();

    const chip = await screen.findByRole('button', { name: /not referenced/i });
    expect(chip).toBeDisabled();
    // Every variable stays visible rather than reading as unreferenced.
    expect(screen.getByText('EXPLICIT')).toBeInTheDocument();
    expect(screen.getByText('INJECTED')).toBeInTheDocument();
  });
});

describe('VaultWorkspace — drift create requires real values', () => {
  beforeEach(() => {
    sessionStorage.clear();
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: false,
      encrypted: true,
    });
    vi.mocked(api.fetchVariables).mockResolvedValue([]);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue({});
    vi.mocked(api.fetchVariableDrift).mockResolvedValue([
      { key: 'MISSING_KEY', consumers: [] },
    ]);
    useVaultStore.setState({
      variables: [],
      sets: [],
      usage: {},
      usageLoaded: true,
      drift: [{ key: 'MISSING_KEY', consumers: [] }],
      loading: false,
      error: null,
      locked: false,
      encrypted: true,
    });
  });

  it('refuses to import a blank value from the drift path', async () => {
    // Storing an empty value would clear the warning while leaving the deploy
    // just as broken, so the path whose purpose is supplying values must not
    // accept none.
    renderVault();
    fireEvent.click(await screen.findByRole('button', { name: /create/i }));
    await screen.findByDisplayValue(/MISSING_KEY=/);

    const dialog = screen.getByRole('dialog');
    const submit = within(dialog)
      .getAllByRole('button')
      .find((b) => /^import\b/i.test(b.textContent ?? ''));
    fireEvent.click(submit!);

    expect(await screen.findByText(/an empty value would hide the warning/i))
      .toBeInTheDocument();
    expect(api.importVariables).not.toHaveBeenCalled();
  });
});

describe('VaultWorkspace — server deep link with scoped sets', () => {
  const vars: api.Variable[] = [
    { key: 'SCOPED_TO_GITHUB', type: 'string', is_secret: true },
    { key: 'SCOPED_ELSEWHERE', type: 'string', is_secret: true },
    { key: 'FANNED_OUT', type: 'string', is_secret: true },
    { key: 'UNRELATED', type: 'string', is_secret: true },
  ];
  const usage: Record<string, api.Consumer[]> = {
    SCOPED_TO_GITHUB: [
      {
        kind: 'secrets-set',
        name: 'dev',
        field: 'secrets.sets',
        target: 'github',
        targetKind: 'mcp-server',
      },
    ],
    SCOPED_ELSEWHERE: [
      {
        kind: 'secrets-set',
        name: 'dev',
        field: 'secrets.sets',
        target: 'playwright',
        targetKind: 'mcp-server',
      },
    ],
    // An unscoped set genuinely reaches every workload, github included.
    FANNED_OUT: [{ kind: 'secrets-set', name: 'shared', field: 'secrets.sets' }],
  };

  beforeEach(() => {
    sessionStorage.clear();
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: false,
      encrypted: true,
    });
    vi.mocked(api.fetchVariables).mockResolvedValue(vars);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue(usage);
    vi.mocked(api.fetchVariableDrift).mockResolvedValue([]);
    useVaultStore.setState({
      variables: vars,
      sets: [],
      usage,
      usageLoaded: true,
      drift: [],
      loading: false,
      error: null,
      locked: false,
      encrypted: true,
    });
  });

  function renderFiltered() {
    return render(
      <MemoryRouter initialEntries={['/vault?filter=server:github']}>
        <VaultWorkspace />
      </MemoryRouter>,
    );
  }

  it('includes a variable a scoped set injects into that server', async () => {
    renderFiltered();
    expect(await screen.findByText('SCOPED_TO_GITHUB')).toBeInTheDocument();
  });

  it('includes a variable an unscoped set fans out to every server', async () => {
    renderFiltered();
    expect(await screen.findByText('FANNED_OUT')).toBeInTheDocument();
  });

  it('excludes a set scoped to a different workload', async () => {
    renderFiltered();
    await screen.findByText('SCOPED_TO_GITHUB');
    expect(screen.queryByText('SCOPED_ELSEWHERE')).not.toBeInTheDocument();
  });

  it('excludes a variable nothing consumes', async () => {
    renderFiltered();
    await screen.findByText('SCOPED_TO_GITHUB');
    expect(screen.queryByText('UNRELATED')).not.toBeInTheDocument();
  });

  it('finds a scoped variable by searching the workload it reaches', async () => {
    render(
      <MemoryRouter initialEntries={['/vault?q=playwright']}>
        <VaultWorkspace />
      </MemoryRouter>,
    );
    expect(await screen.findByText('SCOPED_ELSEWHERE')).toBeInTheDocument();
    expect(screen.queryByText('SCOPED_TO_GITHUB')).not.toBeInTheDocument();
  });
});

describe('VaultWorkspace — Add one on an existing key', () => {
  const dbUrl = { key: 'DB_URL', type: 'string' as const, is_secret: true };
  const apiKey = { key: 'API_KEY', type: 'json' as const, is_secret: true, set: 'prod' };

  beforeEach(() => {
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({ locked: false, encrypted: false });
    vi.mocked(api.fetchVariableSets).mockResolvedValue([{ name: 'prod', count: 1 }]);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue({});
    vi.mocked(api.createVariable).mockReset();
    vi.mocked(api.createVariable).mockResolvedValue(undefined);
    vi.mocked(api.updateVariable).mockReset();
    vi.mocked(api.updateVariable).mockResolvedValue(undefined);
    useVaultStore.setState({
      variables: null,
      sets: null,
      usage: {},
      recentlyEdited: {},
      loading: false,
      error: null,
      locked: false,
      encrypted: false,
    });
  });

  async function openAddOne() {
    renderWithToasts();
    fireEvent.click(await screen.findByRole('button', { name: 'Add one' }));
    const keyInput = screen.getByLabelText('Variable key');
    const form = keyInput.closest('form')!;
    return { keyInput, form };
  }

  it('refreshes a stale list on 409 and offers Replace… without writing', async () => {
    vi.mocked(api.fetchVariables).mockResolvedValue([dbUrl]);
    const { keyInput, form } = await openAddOne();
    await screen.findByText('DB_URL');

    vi.mocked(api.createVariable).mockRejectedValueOnce(
      new api.HTTPError(409, 'variable "API_KEY" already exists'),
    );
    vi.mocked(api.fetchVariables).mockResolvedValue([apiKey, dbUrl]);

    fireEvent.change(keyInput, { target: { value: 'API_KEY' } });
    fireEvent.change(within(form).getByPlaceholderText('secret value'), {
      target: { value: 'new-value' },
    });
    fireEvent.click(within(form).getByRole('button', { name: 'Add' }));

    await waitFor(() =>
      expect(within(form).getByRole('status')).toHaveTextContent('API_KEY already exists.'),
    );
    expect(within(form).getByRole('status')).not.toHaveTextContent('Refresh the list');
    expect(within(form).getByRole('button', { name: 'Replace…' })).toBeEnabled();
    expect(api.createVariable).toHaveBeenCalledWith(
      expect.objectContaining({ key: 'API_KEY', createOnly: true }),
    );
    expect(vi.mocked(api.createVariable).mock.calls[0][0]).not.toHaveProperty('replace');
    expect(screen.getByLabelText('Variable key')).toHaveValue('API_KEY');
    expect(screen.queryByText(/created/)).not.toBeInTheDocument();
    expect(api.updateVariable).not.toHaveBeenCalled();
  });

  it('replaces through a partial update that keeps the stored set', async () => {
    vi.mocked(api.fetchVariables).mockResolvedValue([apiKey, dbUrl]);
    const { keyInput, form } = await openAddOne();
    await screen.findByText('DB_URL');

    fireEvent.change(keyInput, { target: { value: 'API_KEY' } });
    fireEvent.change(within(form).getByPlaceholderText('secret value'), {
      target: { value: 'new-value' },
    });
    expect(within(form).getByRole('button', { name: 'Add' })).toBeDisabled();
    fireEvent.click(within(form).getByRole('button', { name: 'Replace…' }));
    fireEvent.click(within(form).getByRole('button', { name: 'Replace API_KEY' }));

    await waitFor(() => expect(api.updateVariable).toHaveBeenCalledTimes(1));
    expect(api.updateVariable).toHaveBeenCalledWith('API_KEY', {
      value: 'new-value',
      type: 'string',
      isSecret: true,
    });
    expect(api.createVariable).not.toHaveBeenCalled();
    expect(await screen.findByText('Variable "API_KEY" replaced')).toBeInTheDocument();
  });
});

describe('VaultWorkspace — unsaved inline edit', () => {
  const testVariables = [
    { key: 'POSTGRES_URL', type: 'string' as const, is_secret: true },
    { key: 'REDIS_URL', type: 'string' as const, is_secret: true },
  ];
  const testUsage = {
    POSTGRES_URL: [
      { kind: 'mcp-server' as const, name: 'postgres', field: 'env.POSTGRES_URL' },
    ],
  };

  beforeEach(() => {
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({
      locked: false,
      encrypted: false,
    });
    vi.mocked(api.fetchVariables).mockResolvedValue(testVariables);
    vi.mocked(api.fetchVariableSets).mockResolvedValue([]);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue(testUsage);
    vi.mocked(api.getVariable).mockResolvedValue({ value: 'seed' } as never);
    vi.mocked(api.updateVariable).mockClear();
    useStackStore.setState({ selectedNodeId: null });
    useVaultStore.setState({
      variables: testVariables,
      sets: [],
      usage: testUsage,
      recentlyEdited: {},
      loading: false,
      error: null,
      locked: false,
      encrypted: false,
    });
  });

  function LocationProbe() {
    const location = useLocation();
    return <div data-testid="location">{location.pathname + location.search}</div>;
  }

  function renderGuarded() {
    return render(
      <MemoryRouter initialEntries={['/vault']}>
        <Routes>
          <Route path="/vault" element={<VaultWorkspace />} />
          <Route path="/stack" element={<div>STACK PAGE</div>} />
        </Routes>
        <NavigationGuardDialog />
        <LocationProbe />
      </MemoryRouter>,
    );
  }

  async function openEdit(change = true) {
    fireEvent.click(await screen.findByRole('option', { name: /POSTGRES_URL/i }));
    await screen.findByRole('heading', { name: 'POSTGRES_URL' });
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    const input = await screen.findByPlaceholderText<HTMLInputElement>('secret value');
    if (change) fireEvent.change(input, { target: { value: 'typed' } });
    return input;
  }

  it('confirms a row click away from a changed edit; Cancel keeps it', async () => {
    renderWorkspace();
    await openEdit();
    fireEvent.click(screen.getByRole('option', { name: /REDIS_URL/i }));

    const dialog = await screen.findByRole('alertdialog', { name: 'Discard changes' });
    expect(dialog).toHaveTextContent('POSTGRES_URL has unsaved edits');
    expect(screen.getByRole('heading', { name: 'POSTGRES_URL' })).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(screen.getByRole('heading', { name: 'POSTGRES_URL' })).toBeInTheDocument();
    expect(screen.getByPlaceholderText<HTMLInputElement>('secret value').value).toBe('typed');
  });

  it('moves the selection and saves nothing on confirm', async () => {
    renderWorkspace();
    await openEdit();
    fireEvent.click(screen.getByRole('option', { name: /REDIS_URL/i }));
    fireEvent.click(await screen.findByRole('button', { name: 'Discard' }));

    expect(await screen.findByRole('heading', { name: 'REDIS_URL' })).toBeInTheDocument();
    expect(screen.queryByPlaceholderText('secret value')).toBeNull();
    expect(api.updateVariable).not.toHaveBeenCalled();
  });

  it('confirms closing the inspector, then shows the overview', async () => {
    renderWorkspace();
    await openEdit();
    fireEvent.click(screen.getByRole('button', { name: /close inspector/i }));
    expect(await screen.findByRole('alertdialog')).toHaveTextContent('POSTGRES_URL');
    expect(screen.queryByText('Variables overview')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(await screen.findByText('Variables overview')).toBeInTheDocument();
  });

  it('switches with no confirm when the edit form is unchanged', async () => {
    renderWorkspace();
    await openEdit(false);
    fireEvent.click(screen.getByRole('option', { name: /REDIS_URL/i }));
    expect(await screen.findByRole('heading', { name: 'REDIS_URL' })).toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('confirms a list key move from the focused Save button', async () => {
    renderWorkspace();
    await openEdit();
    const save = screen.getByRole('button', { name: 'Save' });
    save.focus();
    fireEvent.keyDown(save, { key: 'j' });
    expect(await screen.findByRole('alertdialog')).toHaveTextContent('POSTGRES_URL');
    expect(screen.getByRole('heading', { name: 'POSTGRES_URL' })).toBeInTheDocument();
  });

  it('confirms Enter on another row, then opens that row for editing', async () => {
    renderWorkspace();
    await openEdit();
    const redis = screen.getByRole('option', { name: /REDIS_URL/i });
    redis.focus();
    fireEvent.keyDown(redis, { key: 'Enter' });

    expect(await screen.findByRole('alertdialog', { name: 'Discard changes' })).toHaveTextContent(
      'POSTGRES_URL has unsaved edits',
    );
    expect(screen.getByRole('heading', { name: 'POSTGRES_URL' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(await screen.findByRole('heading', { name: 'REDIS_URL' })).toBeInTheDocument();
    const input = await screen.findByPlaceholderText<HTMLInputElement>('secret value');
    await waitFor(() => expect(input.value).toBe('seed'));
    expect(api.updateVariable).not.toHaveBeenCalled();
  });

  it('drops the confirm when the edited key disappears underneath it', async () => {
    renderWorkspace();
    await openEdit();
    fireEvent.click(screen.getByRole('option', { name: /REDIS_URL/i }));
    await screen.findByRole('alertdialog', { name: 'Discard changes' });

    act(() => {
      useVaultStore.setState({ variables: [testVariables[1]] });
    });
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(screen.queryByRole('heading', { name: 'REDIS_URL' })).toBeNull();
  });

  it('holds a consumer jump to Stack behind the shared confirm', async () => {
    renderGuarded();
    await openEdit();
    fireEvent.click(screen.getByRole('button', { name: /go to postgres/i }));

    expect(
      await screen.findByRole('alertdialog', { name: 'Discard unsaved changes' }),
    ).toHaveTextContent('edit to POSTGRES_URL');
    expect(screen.getByTestId('location')).toHaveTextContent(/^\/vault/);
    expect(useStackStore.getState().selectedNodeId).toBeNull();

    fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(screen.getByTestId('location')).toHaveTextContent(/^\/vault/);
    expect(screen.getByPlaceholderText<HTMLInputElement>('secret value').value).toBe('typed');
    expect(useStackStore.getState().selectedNodeId).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: /go to postgres/i }));
    fireEvent.click(await screen.findByRole('button', { name: 'Discard & leave' }));
    expect(await screen.findByText('STACK PAGE')).toBeInTheDocument();
    expect(screen.getByTestId('location')).toHaveTextContent('/stack');
    expect(useStackStore.getState().selectedNodeId).toBe('mcp-postgres');
  });

  it('jumps to Stack at once with the guard host mounted and no edit open', async () => {
    renderGuarded();
    fireEvent.click(await screen.findByRole('option', { name: /POSTGRES_URL/i }));
    fireEvent.click(await screen.findByRole('button', { name: /go to postgres/i }));
    expect(await screen.findByText('STACK PAGE')).toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });
});
