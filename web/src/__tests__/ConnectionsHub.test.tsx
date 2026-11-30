import { describe, it, expect, beforeEach, vi } from 'vitest';
import '@testing-library/jest-dom';
import { render, screen, cleanup, fireEvent, waitFor, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import ConnectionsWorkspace from '../components/workspaces/ConnectionsWorkspace';
import {
  clientBadges,
  clientHealth,
  partitionClients,
  pendingOf,
  pendingSummary,
  sortClients,
  STATUS_GLOSSARY,
  unjoinedAgentSlugs,
  WIRING_ATTENTION,
} from '../components/connections/connectionsModel';
import { useStackStore } from '../stores/useStackStore';
import { useContextStore } from '../stores/useContextStore';
import { useRegistryStore } from '../stores/useRegistryStore';
import type { ClientStatus, WiringRow } from '../types';
import type { ContextDoc } from '../lib/api';

vi.mock('../components/ui/Toast', async () => {
  const actual = await vi.importActual<typeof import('../components/ui/Toast')>('../components/ui/Toast');
  return { ...actual, showToast: vi.fn() };
});

vi.mock('../lib/api', async () => {
  const actual = await vi.importActual<typeof import('../lib/api')>('../lib/api');
  return {
    ...actual,
    fetchClients: vi.fn(),
    fetchSessions: vi.fn(),
    fetchWiringStatus: vi.fn(),
    adoptWiringEntry: vi.fn(),
    fetchAgentProjectionStatus: vi.fn(),
    fetchGlobalContext: vi.fn(),
    linkClient: vi.fn(),
    unlinkClient: vi.fn(),
    previewClientLink: vi.fn(),
    syncGlobalContext: vi.fn(),
    unsyncGlobalContext: vi.fn(),
  };
});

import { showToast } from '../components/ui/Toast';
import {
  adoptWiringEntry,
  fetchClients,
  linkClient,
  fetchAgentProjectionStatus,
  fetchGlobalContext,
  fetchSessions,
  fetchWiringStatus,
} from '../lib/api';

function client(overrides: Partial<ClientStatus> & { slug: string; name: string }): ClientStatus {
  return {
    detected: true,
    linked: false,
    transport: 'http',
    ...overrides,
  } as ClientStatus;
}

const claude = client({ slug: 'claude', name: 'Claude Desktop', linked: true, configPath: '/home/u/.claude.json' });
const cursor = client({ slug: 'cursor', name: 'Cursor' });
const ghost = client({ slug: 'zed', name: 'Zed', detected: false });

const foreignRow: WiringRow = {
  client: 'claude',
  name: 'gridctl',
  channel: 'config-entry',
  target: '/home/u/.claude.json',
  state: 'foreign',
  detail: 'entry was not recorded by gridctl',
  remediation: 'adopt to take ownership',
};

const emptyContextDoc: ContextDoc = {
  canonical: { path: '/home/u/.gridctl/context/AGENTS.md', exists: false, content: '' },
  needs_sync: false,
  clients: [],
};

function renderHub(initialEntry = '/connections') {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <ConnectionsWorkspace />
    </MemoryRouter>,
  );
}

beforeEach(() => {
  cleanup();
  vi.clearAllMocks();
  useStackStore.setState({ clients: [claude, cursor, ghost], sessionEntries: null });
  useContextStore.setState({ doc: null, loading: false, error: null });
  useRegistryStore.setState({ agentStatuses: null });
  vi.mocked(fetchClients).mockResolvedValue([claude, cursor, ghost]);
  vi.mocked(fetchWiringStatus).mockResolvedValue([foreignRow]);
  vi.mocked(fetchAgentProjectionStatus).mockResolvedValue([]);
  vi.mocked(fetchGlobalContext).mockResolvedValue(emptyContextDoc);
  vi.mocked(fetchSessions).mockResolvedValue({ count: 0, sessions: [], entries: [] });
});

describe('clientHealth', () => {
  it('joins wiring, context, and agent drift per slug', () => {
    const health = clientHealth(
      'claude',
      [foreignRow],
      [
        {
          slug: 'claude',
          name: 'Claude Desktop',
          supported: true,
          available: true,
          state: 'drifted',
        },
      ],
      [
        {
          agent: 'reviewer',
          client: 'claude',
          channel: 'copy',
          target: '/x',
          render: 'identity',
          state: 'stale',
        },
      ],
    );
    expect(health.attention).toBe(true);
    expect(health.reasons).toEqual([
      'wiring foreign',
      'context drifted',
      '1 agent projection stale',
    ]);
  });

  it('treats missing wiring as an opportunity, not attention', () => {
    const health = clientHealth(
      'cursor',
      [{ ...foreignRow, client: 'cursor', state: 'missing' }],
      null,
      null,
    );
    expect(health.attention).toBe(false);
  });

  it('surfaces agent slugs that join no client instead of dropping them', () => {
    const slugs = unjoinedAgentSlugs(
      [
        { agent: 'a', client: 'copilot', channel: 'copy', target: '/x', render: 'lossy', state: 'in-sync' },
        { agent: 'a', client: 'claude', channel: 'copy', target: '/y', render: 'identity', state: 'in-sync' },
      ],
      new Set(['claude']),
    );
    // copilot is the documented non-provisioner agent target; it must
    // surface here rather than vanish in the join.
    expect(slugs).toEqual(['copilot']);
  });
});

describe('sortClients', () => {
  it('orders attention, connected, detected, rest', () => {
    const order = sortClients([ghost, cursor, claude], (slug) =>
      slug === 'cursor' ? { attention: true, reasons: ['wiring drifted'] } : { attention: false, reasons: [] },
    ).map((c) => c.slug);
    expect(order).toEqual(['cursor', 'claude', 'zed']);
  });
});

describe('pending and undetected grouping', () => {
  const quiet = () => ({ attention: false, reasons: [] });

  it('reports a pending link or unlink only when the staged state differs', () => {
    expect(pendingOf(cursor, {})).toBeNull();
    expect(pendingOf(cursor, { cursor: false })).toBeNull();
    expect(pendingOf(cursor, { cursor: true })).toBe('link');
    expect(pendingOf(claude, { claude: false })).toBe('unlink');
    expect(pendingOf(claude, { claude: true })).toBeNull();
  });

  it('keeps declared, drifting, and staged clients out of the undetected group', () => {
    const declared = client({ slug: 'zed', name: 'Zed', detected: false, declared: true });
    const drifting = client({ slug: 'windsurf', name: 'Windsurf', detected: false });
    const staged = client({ slug: 'vscode', name: 'VS Code', detected: false });
    const quietGhost = client({ slug: 'roo', name: 'Roo', detected: false });
    const sorted = [claude, declared, drifting, staged, quietGhost, cursor];
    const parts = partitionClients(sorted, (slug) =>
      slug === 'windsurf' ? { attention: true, reasons: ['wiring stale'] } : quiet(),
    { vscode: true });
    expect(parts.leading.map((c) => c.slug)).toEqual(['claude', 'zed', 'windsurf', 'vscode', 'cursor']);
    expect(parts.undetected.map((c) => c.slug)).toEqual(['roo']);
  });

  it('names pending changes in the given order', () => {
    const text = pendingSummary(
      [claude, cursor],
      { claude: false, cursor: true },
      2,
    );
    expect(text).toBe('2 pending changes: unlink Claude Desktop, link Cursor');
  });
});

describe('status glossary coverage', () => {
  it('defines every badge label, pending label, and wiring attention state', () => {
    const defined = new Set(STATUS_GLOSSARY.flatMap((group) => group.entries.map((entry) => entry.term)));
    const emitted = new Set<string>();
    for (const linked of [false, true]) {
      for (const declared of [false, true]) {
        for (const drifted of [false, true]) {
          for (const detected of [false, true]) {
            for (const pending of [null, 'link', 'unlink'] as const) {
              for (const badge of clientBadges(
                client({
                  slug: 'sample',
                  name: 'Sample',
                  linked,
                  declared,
                  drifted,
                  detected,
                }),
                pending,
              )) {
                emitted.add(badge.label);
              }
            }
          }
        }
      }
    }
    expect(emitted.size).toBeGreaterThan(0);
    for (const label of emitted) {
      expect(defined.has(label), label).toBe(true);
    }
    expect(defined.has('Pending link')).toBe(true);
    expect(defined.has('Pending unlink')).toBe(true);
    for (const state of WIRING_ATTENTION) {
      expect(defined.has(state), state).toBe(true);
    }
    expect(defined.has('in-sync')).toBe(true);
    expect(defined.has('missing')).toBe(true);
  });
});

describe('ConnectionsWorkspace hub', () => {
  it('renders the rail and a detail pane with the two axes separately labeled', async () => {
    renderHub();
    // Default selection prefers the attention client (claude has a
    // foreign wiring row).
    await waitFor(() => {
      expect(screen.getByText('Ownership')).toBeInTheDocument();
    });
    expect(screen.getByText('Activity')).toBeInTheDocument();
    // The wiring section auto-expands on attention and speaks the state
    // vocabulary verbatim.
    expect(await screen.findByText('foreign')).toBeInTheDocument();
    expect(screen.getByText('entry was not recorded by gridctl')).toBeInTheDocument();
  });

  it('adopts a foreign wiring entry through the confirm dialog', async () => {
    vi.mocked(adoptWiringEntry).mockResolvedValue({
      client: 'claude',
      name: 'gridctl',
      action: 'adopted',
    });
    renderHub();
    const adopt = await screen.findByRole('button', { name: 'Adopt' });
    fireEvent.click(adopt);
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText(/Record ownership/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole('button', { name: 'Adopt' }));
    await waitFor(() => {
      expect(adoptWiringEntry).toHaveBeenCalledWith('claude', 'gridctl');
    });
  });

  it('shows the explicit non-target copy for clients outside the agent projection table', async () => {
    renderHub('/connections?client=claude');
    // The section is collapsed when quiet; expand it. claude (the
    // desktop slug) is not an agentsync target; the section must say so
    // instead of rendering blank space.
    fireEvent.click(await screen.findByRole('button', { name: /^Agents/ }));
    expect(await screen.findByTestId('not-agent-target')).toHaveTextContent(
      /Not an agent projection target/,
    );
  });

  it('never renders "0 sessions": the sessionless copy explains the absence', async () => {
    renderHub('/connections?client=claude');
    fireEvent.click(await screen.findByRole('button', { name: /^Sessions/ }));
    expect(await screen.findByTestId('sessionless-copy')).toHaveTextContent(/sessionless by design/);
  });

  it('buckets unattributable sessions honestly instead of guessing', async () => {
    vi.mocked(fetchSessions).mockResolvedValue({
      count: 2,
      sessions: ['s-1', 's-2'],
      entries: [
        { id: 's-1', generation: 'handshake', protocolVersion: '2025-11-25', accessId: 'claude' },
        { id: 's-2', generation: 'handshake', clientName: 'mystery-client' },
      ],
    });
    renderHub('/connections?client=claude');
    expect(
      await screen.findByText('1 session not matched to a linked client'),
    ).toBeInTheDocument();
    // The attributed one lands on claude's detail pane.
    expect(await screen.findByText(/1 active session/)).toBeInTheDocument();
  });

  it('spotlights the first detected-unlinked client from the wizard route', async () => {
    renderHub('/connections?spotlight=unlinked');
    // cursor is detected and unlinked; the detail pane should land on it.
    await waitFor(() => {
      const pane = screen.getAllByText('Cursor');
      expect(pane.length).toBeGreaterThan(0);
    });
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Cursor' })).toBeInTheDocument();
    });
  });

  it('does not claim ownership health while wiring status is still loading', async () => {
    // A never-resolving wiring fetch: the Ownership axis must say
    // loading, not "in sync".
    vi.mocked(fetchWiringStatus).mockReturnValue(new Promise(() => {}));
    renderHub('/connections?client=claude');
    await screen.findByText('Ownership');
    const strip = screen.getByText('Ownership').parentElement!;
    expect(within(strip).getByText('loading')).toBeInTheDocument();
    expect(screen.queryByText(/is in sync/)).not.toBeInTheDocument();
  });

  it('offers Overwrite (not plain Re-link) on drifted and foreign wiring rows', async () => {
    renderHub('/connections?client=claude');
    // The foreign row gets Adopt + Overwrite; a plain Re-link would
    // systematically 409 without force.
    expect(await screen.findByRole('button', { name: 'Adopt' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Overwrite' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Re-link' })).not.toBeInTheDocument();
    // The engine's remediation renders inline rather than surfacing only
    // on failure.
    expect(screen.getByText('adopt to take ownership')).toBeInTheDocument();
  });

  it('force-links through the Overwrite confirm dialog', async () => {
    vi.mocked(linkClient).mockResolvedValue({
      client: 'claude',
      serverName: 'gridctl',
      linked: true,
      declared: true,
    });
    renderHub('/connections?client=claude');
    fireEvent.click(await screen.findByRole('button', { name: 'Overwrite' }));
    const dialog = await screen.findByRole('alertdialog');
    fireEvent.click(within(dialog).getByRole('button', { name: 'Overwrite' }));
    await waitFor(() => {
      expect(linkClient).toHaveBeenCalledWith('claude', { force: true });
    });
  });

  it('reports a failed sessions fetch as unavailable, never permanent loading', async () => {
    vi.mocked(fetchSessions).mockRejectedValue(new Error('boom'));
    renderHub('/connections?client=claude');
    fireEvent.click(await screen.findByRole('button', { name: /^Sessions/ }));
    expect(await screen.findByText(/Session state is unavailable/)).toBeInTheDocument();
  });

  it('toasts and clears an unknown ?client deep link once loaded', async () => {
    renderHub('/connections?client=nope');
    await waitFor(() => {
      expect(showToast).toHaveBeenCalledWith('error', 'Client "nope" not found');
    });
    // Selection falls back to the default (the attention client).
    expect(await screen.findByRole('heading', { name: 'Claude Desktop' })).toBeInTheDocument();
  });
});
