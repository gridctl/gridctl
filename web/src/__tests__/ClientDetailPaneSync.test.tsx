import { describe, it, expect, beforeEach, vi } from 'vitest';
import '@testing-library/jest-dom';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { ClientDetailPane } from '../components/connections/ClientDetailPane';
import { syncGlobalContext, unsyncGlobalContext, type ContextClientStatus, type ContextSyncResponse } from '../lib/api';
import type { ClientStatus } from '../types';

vi.mock('../lib/api', async () => {
  const actual = await vi.importActual<typeof import('../lib/api')>('../lib/api');
  return {
    ...actual,
    syncGlobalContext: vi.fn(),
    unsyncGlobalContext: vi.fn(),
  };
});

const client: ClientStatus = {
  name: 'Claude Code',
  slug: 'claude-code',
  detected: true,
  linked: true,
  transport: 'native HTTP',
};

function context(overrides: Partial<ContextClientStatus> = {}): ContextClientStatus {
  return {
    slug: 'claude-code',
    name: 'Claude Code',
    supported: true,
    available: true,
    strategy: 'dedicated-file',
    mode: 'single-file',
    target_path: '/home/u/.claude/CLAUDE.md',
    state: 'in-sync',
    ...overrides,
  };
}

function renderPane(contextClient: ContextClientStatus) {
  return render(
    <MemoryRouter>
      <ClientDetailPane
        client={client}
        health={{ attention: contextClient.state === 'drifted' || contextClient.state === 'stale', reasons: [] }}
        wiringRows={[]}
        contextClient={contextClient}
        agentRows={[]}
        sessions={[]}
        onRefresh={() => {}}
        onReviewContext={() => {}}
      />
    </MemoryRouter>,
  );
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((res) => { resolve = res; });
  return { promise, resolve };
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(unsyncGlobalContext).mockResolvedValue(undefined);
  vi.mocked(syncGlobalContext).mockResolvedValue({ dry_run: false, has_failures: false, results: [] });
});

describe('ClientDetailPane unsync confirmation', () => {
  it('names the path and does not unsync until confirmed', async () => {
    renderPane(context());
    fireEvent.click(screen.getByRole('button', { name: /Context/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Unsync' }));
    const dialog = screen.getByRole('alertdialog', { name: 'Unsync context' });
    expect(within(dialog).getByText('/home/u/.claude/CLAUDE.md')).toBeInTheDocument();
    expect(within(dialog).getByText(/deletes this file/)).toBeInTheDocument();
    expect(unsyncGlobalContext).not.toHaveBeenCalled();
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(unsyncGlobalContext).not.toHaveBeenCalled();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Unsync' }));
    fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Unsync' }));
    await waitFor(() => expect(unsyncGlobalContext).toHaveBeenCalledWith('claude-code'));
  });

  it('warns that drifted edits are removed with a dedicated file', () => {
    renderPane(context({ state: 'drifted' }));
    fireEvent.click(screen.getByRole('button', { name: 'Unsync' }));
    const dialog = screen.getByRole('alertdialog', { name: 'Unsync context' });
    expect(within(dialog).getByText(/deletes this file/)).toBeInTheDocument();
    expect(within(dialog).getByText(/edited after gridctl wrote it/)).toBeInTheDocument();
    expect(unsyncGlobalContext).not.toHaveBeenCalled();
  });
});

describe('ClientDetailPane sync preview', () => {
  it('dry-runs first and syncs only after confirmation', async () => {
    const dry = deferred<ContextSyncResponse>();
    vi.mocked(syncGlobalContext).mockReturnValue(dry.promise);
    renderPane(context({ state: 'stale' }));
    fireEvent.click(screen.getByRole('button', { name: 'Sync' }));
    const dialog = await screen.findByRole('dialog', { name: 'Sync context to Claude Code' });
    const confirm = within(dialog).getByRole('button', { name: 'Sync' });
    expect(confirm).toBeDisabled();
    expect(syncGlobalContext).toHaveBeenCalledTimes(1);
    expect(syncGlobalContext).toHaveBeenCalledWith({ clients: ['claude-code'], dryRun: true });
    fireEvent.click(confirm);
    expect(syncGlobalContext).toHaveBeenCalledTimes(1);

    await act(async () => {
      dry.resolve({
        dry_run: true,
        has_failures: false,
        results: [{
          slug: 'claude-code',
          name: 'Claude Code',
          strategy: 'dedicated-file',
          target_path: '/home/u/.claude/CLAUDE.md',
          action: 'would-update',
          diff: '@@ -1 +1 @@\n-old\n+new',
        }],
      });
    });
    await waitFor(() => expect(confirm).toBeEnabled());
    expect(within(dialog).getByText('will be updated')).toBeInTheDocument();
    expect(within(dialog).getByText('/home/u/.claude/CLAUDE.md')).toBeInTheDocument();
    vi.mocked(syncGlobalContext).mockResolvedValue({ dry_run: false, has_failures: false, results: [] });
    fireEvent.click(confirm);
    await waitFor(() => expect(syncGlobalContext).toHaveBeenCalledWith({ clients: ['claude-code'] }));
  });

  it('leaves Sync disabled until a failed dry run is acknowledged', async () => {
    vi.mocked(syncGlobalContext).mockRejectedValueOnce(new Error('preview down'));
    renderPane(context({ state: 'stale' }));
    fireEvent.click(screen.getByRole('button', { name: 'Sync' }));
    const dialog = await screen.findByRole('dialog', { name: 'Sync context to Claude Code' });
    expect(await within(dialog).findByText(/Preview unavailable/)).toBeInTheDocument();
    const confirm = within(dialog).getByRole('button', { name: 'Sync' });
    expect(confirm).toBeDisabled();
    fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Sync without a preview' }));
    expect(confirm).toBeEnabled();
  });
});
