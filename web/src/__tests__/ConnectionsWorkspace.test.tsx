import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { act, cleanup, render, screen, fireEvent, waitFor, within } from '@testing-library/react';
import '@testing-library/jest-dom';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router';
import ConnectionsWorkspace from '../components/workspaces/ConnectionsWorkspace';
import { useStackStore } from '../stores/useStackStore';
import { useContextStore } from '../stores/useContextStore';
import { useRegistryStore } from '../stores/useRegistryStore';
import { useAuthStore } from '../stores/useAuthStore';
import { useUIStore } from '../stores/useUIStore';
import { NavigationGuardDialog } from '../components/shell/NavigationGuardDialog';
import { POLLING } from '../lib/constants';
import * as api from '../lib/api';
import type { ClientStatus } from '../types';
import { WORKSPACE_LABELS } from '../types/workspace';
import { showToast } from '../components/ui/Toast';
import { copyTextToClipboard } from '../lib/clipboard';
import connectionsSource from '../components/workspaces/ConnectionsWorkspace.tsx?raw';

vi.mock('../components/ui/Toast', () => ({ showToast: vi.fn() }));
vi.mock('../lib/clipboard', () => ({
  copyTextToClipboard: vi.fn().mockResolvedValue(true),
}));

function client(overrides: Partial<ClientStatus> & { slug: string }): ClientStatus {
  return {
    name: overrides.slug,
    detected: false,
    linked: false,
    transport: 'native HTTP',
    ...overrides,
  };
}

const clients: ClientStatus[] = [
  client({
    slug: 'claude',
    name: 'Claude Desktop',
    detected: true,
    linked: true,
    declared: true,
    configPath: '/home/u/claude.json',
  }),
  client({
    slug: 'cursor',
    name: 'Cursor',
    detected: true,
    linked: true,
    declared: true,
    linkEntry: { group: 'dev' },
    configPath: '/home/u/.cursor/mcp.json',
  }),
  client({ slug: 'grok', name: 'Grok Build', detected: true, configPath: '/home/u/.grok/config.toml' }),
  client({ slug: 'zed', name: 'Zed' }),
];

function renderWorkspace(initialEntry = '/connections') {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <ConnectionsWorkspace />
    </MemoryRouter>,
  );
}

function expandUndetected() {
  const heading = screen.queryByRole('button', { name: /Not detected on this machine/ });
  if (heading && heading.getAttribute('aria-expanded') === 'false') {
    fireEvent.click(heading);
  }
}

beforeEach(() => {
  useStackStore.setState({ clients, sessionEntries: null });
  useContextStore.setState({ doc: null, loading: false, error: null });
  useRegistryStore.setState({ agentStatuses: null });
  useAuthStore.setState({ authRequired: false, generation: Symbol() });
  vi.spyOn(api, 'fetchClients').mockResolvedValue(clients);
  vi.spyOn(api, 'fetchWiringStatus').mockResolvedValue([]);
  vi.spyOn(api, 'fetchAgentProjectionStatus').mockResolvedValue([]);
  vi.spyOn(api, 'fetchGlobalContext').mockResolvedValue({
    canonical: { path: '/fixture/context/AGENTS.md', exists: false, content: '' },
    needs_sync: false,
    clients: [],
  });
  vi.spyOn(api, 'fetchSessions').mockResolvedValue({ count: 0, sessions: [], entries: [] });
  vi.spyOn(api, 'previewClientLink').mockResolvedValue({
    client: 'grok', serverName: 'gridctl', configPath: '/fixture/client.json', before: '{}', after: '{}', stackDiff: '',
  });
  vi.spyOn(api, 'previewClientUnlink').mockResolvedValue({
    client: 'claude',
    serverName: 'gridctl',
    detected: true,
    configPath: '/home/u/claude.json',
    declared: true,
    action: 'would-remove',
    before: '{\n  "mcpServers": {\n    "gridctl": {}\n  }\n}',
    after: '{\n  "mcpServers": {}\n}',
    stackDiff: '@@ -1 +0,0 @@\n-  - claude',
  });
});

async function clickApplyWhenReady() {
  const button = await screen.findByRole('button', { name: 'Apply changes' });
  await waitFor(() => expect(button).toBeEnabled());
  fireEvent.click(button);
}

afterEach(() => {
  cleanup();
  useStackStore.setState({ clients: [] });
  vi.restoreAllMocks();
  vi.useRealTimers();
});

function expectOneConnectionsHeading() {
  expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1);
  const h1 = screen.getByRole('heading', { level: 1, name: WORKSPACE_LABELS.connections });
  expect(h1.className).not.toMatch(/sr-only|uppercase|tracking-/);
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: Error) => void;
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

describe('ConnectionsWorkspace', () => {
  it('does not mount a Global Context dialog on arrival', async () => {
    // Global Context is a Library route. A static dialog or markdown import
    // would load that stack before anyone opens it.
    expect(connectionsSource).not.toMatch(/GlobalContextDialog|MarkdownPreview/);
    expect(connectionsSource).not.toMatch(/from ['"]marked['"]|from ['"]dompurify['"]|from ['"]prismjs['"]/);
    renderWorkspace();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(await screen.findByRole('heading', { level: 1, name: WORKSPACE_LABELS.connections })).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('renders one Connections heading while loaded, loading, empty, and failed', async () => {
    renderWorkspace();
    expectOneConnectionsHeading();
    cleanup();

    useStackStore.setState({ clients: [] });
    const clientsFetch = deferred<ClientStatus[]>();
    vi.mocked(api.fetchClients).mockReturnValue(clientsFetch.promise);
    renderWorkspace();
    expect(screen.getByText('Loading connections…')).toBeInTheDocument();
    expectOneConnectionsHeading();

    await act(async () => { clientsFetch.resolve([]); });
    expect(await screen.findByText('No clients available')).toBeInTheDocument();
    expectOneConnectionsHeading();
    cleanup();

    useStackStore.setState({ clients: [] });
    vi.mocked(api.fetchClients).mockRejectedValue(new Error('clients down'));
    renderWorkspace();
    expect(await screen.findByText('Connections unavailable')).toBeInTheDocument();
    expectOneConnectionsHeading();
  });

  it.each(['initial', 'post-apply'] as const)('ignores late %s health results after unmount', async (phase) => {
    const wiring = deferred<Awaited<ReturnType<typeof api.fetchWiringStatus>>>();
    if (phase === 'initial') vi.mocked(api.fetchWiringStatus).mockReturnValueOnce(wiring.promise);
    const view = renderWorkspace();
    if (phase === 'post-apply') {
      await act(async () => {});
      vi.mocked(api.fetchWiringStatus).mockReturnValueOnce(wiring.promise);
      vi.spyOn(api, 'unlinkClient').mockResolvedValue({ client: 'claude', serverName: 'gridctl', linked: false, declared: false });
      fireEvent.click(screen.getByRole('switch', { name: 'Link Claude Desktop' }));
      fireEvent.click(screen.getByText('Review & Apply'));
      await clickApplyWhenReady();
      await waitFor(() => expect(api.fetchWiringStatus).toHaveBeenCalledTimes(2));
    }
    view.unmount();
    useStackStore.setState({ clients: [] });
    useRegistryStore.setState({ agentStatuses: null });
    await act(async () => { wiring.reject(new Error('Wiring unavailable')); });
    expect(useStackStore.getState().clients).toEqual([]);
    expect(useRegistryStore.getState().agentStatuses).toBeNull();
  });

  it('does not start a health refresh when a mutation settles after unmount', async () => {
    const unlink = deferred<Awaited<ReturnType<typeof api.unlinkClient>>>();
    vi.spyOn(api, 'unlinkClient').mockReturnValue(unlink.promise);
    const view = renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Claude Desktop' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    await clickApplyWhenReady();
    await waitFor(() => expect(api.unlinkClient).toHaveBeenCalledOnce());
    view.unmount();
    await act(async () => { unlink.resolve({ client: 'claude', serverName: 'gridctl', linked: false, declared: false }); });
    expect(api.fetchWiringStatus).toHaveBeenCalledOnce();
  });

  it('stops an in-flight apply batch on credential rejection without replaying it', async () => {
    const unlink = deferred<Awaited<ReturnType<typeof api.unlinkClient>>>();
    vi.spyOn(api, 'unlinkClient').mockReturnValue(unlink.promise);
    const link = vi.spyOn(api, 'linkClient');
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Claude Desktop' }));
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    await clickApplyWhenReady();
    await waitFor(() => expect(api.unlinkClient).toHaveBeenCalledOnce());
    act(() => useAuthStore.getState().rejectGeneration(useAuthStore.getState().generation));
    await act(async () => { unlink.reject(new api.AuthError()); });
    expect(link).not.toHaveBeenCalled();
    expect(api.fetchWiringStatus).toHaveBeenCalledOnce();
    await act(async () => useAuthStore.setState({ authRequired: false, generation: Symbol() }));
    expect(api.fetchWiringStatus).toHaveBeenCalledTimes(2);
    expect(api.unlinkClient).toHaveBeenCalledOnce();
    expect(link).not.toHaveBeenCalled();
    expect(screen.getByText('Apply changes')).toBeEnabled();
  });

  it('keeps newer health data when a superseded request succeeds late', async () => {
    const oldClients = deferred<ClientStatus[]>();
    vi.mocked(api.fetchClients).mockReturnValueOnce(oldClients.promise);
    renderWorkspace();
    await act(async () => useAuthStore.setState({ generation: Symbol() }));
    expect(api.fetchClients).toHaveBeenCalledTimes(2);
    await act(async () => { oldClients.resolve([client({ slug: 'stale-client' })]); });
    expect(useStackStore.getState().clients).toEqual(clients);
    expect(screen.queryByText('stale-client')).not.toBeInTheDocument();
  });

  it('discards old health results and resumes reads after credential verification', async () => {
    const wiring = deferred<Awaited<ReturnType<typeof api.fetchWiringStatus>>>();
    const context = deferred<Awaited<ReturnType<typeof api.fetchGlobalContext>>>();
    vi.mocked(api.fetchWiringStatus).mockReturnValueOnce(wiring.promise);
    vi.mocked(api.fetchGlobalContext).mockReturnValueOnce(context.promise);
    renderWorkspace();
    act(() => useAuthStore.getState().rejectGeneration(useAuthStore.getState().generation));
    await act(async () => {
      context.resolve({ canonical: { path: '/old', exists: false, content: '' }, needs_sync: false, clients: [] });
      wiring.reject(new Error('Old request failed'));
    });
    expect(useContextStore.getState().doc).toBeNull();
    expect(useRegistryStore.getState().agentStatuses).toBeNull();
    expect(api.fetchWiringStatus).toHaveBeenCalledOnce();
    await act(async () => useAuthStore.setState({ authRequired: false, generation: Symbol() }));
    expect(api.fetchWiringStatus).toHaveBeenCalledTimes(2);
    expect(useContextStore.getState().doc?.canonical.path).toBe('/fixture/context/AGENTS.md');
  });

  it('pauses session polling and ignores its in-flight result during re-entry', async () => {
    vi.useFakeTimers();
    const sessions = deferred<Awaited<ReturnType<typeof api.fetchSessions>>>();
    vi.mocked(api.fetchSessions).mockReturnValueOnce(sessions.promise);
    renderWorkspace();
    act(() => useAuthStore.getState().rejectGeneration(useAuthStore.getState().generation));
    await act(async () => {
      sessions.resolve({ count: 1, sessions: ['old-session'], entries: [{ id: 'old-session', generation: 'handshake' }] });
      await vi.advanceTimersByTimeAsync(POLLING.SESSIONS * 2);
    });
    expect(useStackStore.getState().sessionEntries).toBeNull();
    expect(api.fetchSessions).toHaveBeenCalledOnce();
    await act(async () => useAuthStore.setState({ authRequired: false, generation: Symbol() }));
    expect(api.fetchSessions).toHaveBeenCalledTimes(2);
    expect(useStackStore.getState().sessionEntries).toEqual([]);
  });

  it('renders every client with status badges', () => {
    renderWorkspace();
    // The name renders in the rail row, and again in the detail pane when
    // the client is the default selection.
    expect(screen.getAllByText('Claude Desktop').length).toBeGreaterThan(0);
    expect(screen.getAllByText('Linked').length).toBeGreaterThanOrEqual(2);
    expect(screen.getAllByText('Declared').length).toBeGreaterThanOrEqual(2);
    // Detected-but-unlinked badge for grok.
    expect(screen.getByText('Detected')).toBeInTheDocument();
    // Undetected clients sit behind the disclosure when a leading client exists.
    expandUndetected();
    expect(screen.getByText('Zed')).toBeInTheDocument();
  });

  it('moves focus with the selection and keeps it on a focused connect switch', async () => {
    renderWorkspace();
    const rows = () => screen.getAllByRole('button', { name: /^Inspect / });
    fireEvent.click(rows()[0]);
    rows()[0].focus();
    await waitFor(() => expect(rows()[0]).toHaveAttribute('aria-current', 'true'));

    fireEvent.keyDown(rows()[0], { key: 'ArrowDown' });
    await waitFor(() => expect(rows()[1]).toHaveAttribute('aria-current', 'true'));
    expect(rows()[1]).toHaveFocus();
    expect(fireEvent.keyDown(rows()[1], { key: 'Enter' })).toBe(false);
    expect(rows()[1]).toHaveAttribute('aria-current', 'true');

    const toggle = within(rows()[1]).getByRole('switch');
    toggle.focus();
    fireEvent.keyDown(toggle, { key: 'j' });
    await waitFor(() => expect(rows()[2]).toHaveAttribute('aria-current', 'true'));
    expect(toggle).toHaveFocus();
  });

  it('disables the toggle for undetected clients', () => {
    renderWorkspace();
    expandUndetected();
    const undetected = screen.getByRole('switch', { name: 'Link Zed' });
    expect(undetected).toHaveAttribute('aria-disabled', 'true');
    expect(undetected).not.toHaveAttribute('title');
    expect(undetected).toHaveAccessibleDescription(/Client not detected on this machine/);
    fireEvent.click(undetected);
    expect(undetected).not.toBeChecked();
    expect(screen.getByRole('switch', { name: 'Link Grok Build' })).toBeEnabled();
  });

  it('reflects connected state: linked clients on, others off', () => {
    renderWorkspace();
    // Linked (and declared) clients start on; toggle = connected, so an
    // imperatively linked client without a link: entry also reads on.
    expect(screen.getByRole('switch', { name: 'Link Claude Desktop' })).toBeChecked();
    expect(screen.getByRole('switch', { name: 'Link Cursor' })).toBeChecked();
    expect(screen.getByRole('switch', { name: 'Link Grok Build' })).not.toBeChecked();
    expandUndetected();
    expect(screen.getByRole('switch', { name: 'Link Zed' })).not.toBeChecked();
  });

  it('stages a link, previews the diff, and applies it', async () => {
    const preview = vi.spyOn(api, 'previewClientLink').mockResolvedValue({
      client: 'grok',
      serverName: 'gridctl',
      configPath: '/home/u/.grok/config.toml',
      before: '{}',
      after: '{ "mcp_servers": { "gridctl": {} } }',
      stackDiff: '+  - grok',
    });
    const link = vi.spyOn(api, 'linkClient').mockResolvedValue({
      client: 'grok',
      serverName: 'gridctl',
      linked: true,
      declared: true,
    });
    vi.spyOn(api, 'fetchClients').mockResolvedValue(clients);

    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    expect(screen.getByRole('status')).toHaveTextContent('1 pending change: link Grok Build');

    fireEvent.click(screen.getByText('Review & Apply'));
    await waitFor(() => expect(preview).toHaveBeenCalledWith('grok'));
    expect(await screen.findByText(/mcp_servers/)).toBeInTheDocument();
    expect(screen.getByText(/\+\s+- grok/)).toBeInTheDocument();
    expect(screen.queryByText('Current')).not.toBeInTheDocument();
    expect(screen.queryByText('After')).not.toBeInTheDocument();
    const configDiff = screen.getByRole('region', { name: 'Grok Build config diff' });
    expect(configDiff.textContent).toMatch(/\+ /);
    expect(configDiff.textContent).toMatch(/- /);

    await clickApplyWhenReady();
    await waitFor(() => expect(link).toHaveBeenCalledWith('grok'));
    await waitFor(() =>
      expect(screen.queryByText('Review connection changes')).not.toBeInTheDocument(),
    );
  });

  it('stages an unlink and calls the delete endpoint', async () => {
    const unlink = vi.spyOn(api, 'unlinkClient').mockResolvedValue({
      client: 'claude',
      serverName: 'gridctl',
      linked: false,
      declared: false,
    });
    vi.spyOn(api, 'fetchClients').mockResolvedValue(clients);

    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Claude Desktop' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    expect(screen.getByText('Unlink Claude Desktop')).toBeInTheDocument();
    expect(await screen.findByRole('region', { name: 'Claude Desktop config diff' })).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'stack.yaml' })).toBeInTheDocument();
    expect(api.previewClientUnlink).toHaveBeenCalledWith('claude');

    await clickApplyWhenReady();
    await waitFor(() => expect(unlink).toHaveBeenCalledWith('claude'));
  });

  it('keeps failed changes staged for retry', async () => {
    vi.spyOn(api, 'linkClient').mockRejectedValue(
      new api.ClientLinkError('link_conflict', 'conflict', undefined, 409),
    );
    vi.spyOn(api, 'fetchClients').mockResolvedValue(clients);

    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    await clickApplyWhenReady();

    await waitFor(() =>
      expect(screen.queryByText('Review connection changes')).not.toBeInTheDocument(),
    );
    expect(screen.getByRole('status')).toHaveTextContent('1 pending change: link Grok Build');
  });

  it('discard clears staged changes', () => {
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    fireEvent.click(screen.getByText('Discard'));
    expect(screen.queryByText(/pending change/)).not.toBeInTheDocument();
  });

  it('shows wiring as unavailable and retries the failed fetch', async () => {
    vi.mocked(api.fetchWiringStatus).mockRejectedValue(new Error('Wiring unavailable'));
    renderWorkspace();
    await waitFor(() => {
      expect(screen.getByText('Ownership').parentElement).toHaveTextContent('unavailable');
    });
    expect(screen.getByText('Ownership').parentElement).not.toHaveTextContent('loading');
    expect(screen.getByText('Wiring status could not be loaded.')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(api.fetchWiringStatus).toHaveBeenCalledTimes(2));
  });

  it('renders a failed state when clients cannot be loaded', async () => {
    useStackStore.setState({ clients: [] });
    vi.mocked(api.fetchClients).mockRejectedValue(new Error('clients down'));
    renderWorkspace();
    expect(await screen.findByText('Connections unavailable')).toBeInTheDocument();
    expect(screen.queryByText('No clients available')).not.toBeInTheDocument();
  });

  it('renders the teaching empty state when no clients are detected', async () => {
    useStackStore.setState({ clients: [] });
    vi.mocked(api.fetchClients).mockResolvedValue([]);
    renderWorkspace();
    await waitFor(() => expect(api.fetchClients).toHaveBeenCalled());
    await act(async () => {});
    expect(screen.getByText('No clients available')).toBeInTheDocument();
    expect(screen.queryByText(/gridctl apply/)).not.toBeInTheDocument();
    expect(screen.queryByText('Connections unavailable')).not.toBeInTheDocument();
  });

  it('shows loading, not the teaching empty state, until the health fetch settles', async () => {
    useStackStore.setState({ clients: [] });
    const clientsFetch = deferred<ClientStatus[]>();
    vi.mocked(api.fetchClients).mockReturnValue(clientsFetch.promise);
    renderWorkspace();
    expect(screen.getByText('Loading connections…')).toBeInTheDocument();
    expect(screen.queryByText('No clients available')).not.toBeInTheDocument();
    expect(screen.queryByText('Connections unavailable')).not.toBeInTheDocument();

    await act(async () => { clientsFetch.resolve([]); });
    expect(await screen.findByText('No clients available')).toBeInTheDocument();
    expect(screen.queryByText('Loading connections…')).not.toBeInTheDocument();
    expect(screen.queryByText('Connections unavailable')).not.toBeInTheDocument();
  });

  it('keeps the failed state while a client retry is in flight', async () => {
    useStackStore.setState({ clients: [] });
    vi.mocked(api.fetchClients).mockRejectedValue(new Error('clients down'));
    renderWorkspace();
    expect(await screen.findByText('Connections unavailable')).toBeInTheDocument();

    const retry = deferred<ClientStatus[]>();
    vi.mocked(api.fetchClients).mockReturnValue(retry.promise);
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(screen.getByText('Connections unavailable')).toBeInTheDocument();
    expect(screen.queryByText('No clients available')).not.toBeInTheDocument();
    expect(screen.queryByText('Loading connections…')).not.toBeInTheDocument();

    await act(async () => { retry.reject(new Error('clients down')); });
    await waitFor(() => expect(api.fetchClients).toHaveBeenCalledTimes(2));
    expect(screen.getByText('Connections unavailable')).toBeInTheDocument();
    expect(screen.queryByText('No clients available')).not.toBeInTheDocument();
  });

  it('does not apply while a preview is still loading', async () => {
    const pending = deferred<Awaited<ReturnType<typeof api.previewClientLink>>>();
    vi.mocked(api.previewClientLink).mockReturnValue(pending.promise);
    const link = vi.spyOn(api, 'linkClient');
    const unlink = vi.spyOn(api, 'unlinkClient');
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    const apply = await screen.findByRole('button', { name: 'Apply changes' });
    expect(apply).toBeDisabled();
    expect(screen.getByText('Loading previews…')).toBeInTheDocument();
    expect(apply).toHaveAttribute('aria-describedby');
    fireEvent.click(apply);
    expect(link).not.toHaveBeenCalled();
    expect(unlink).not.toHaveBeenCalled();
    await act(async () => {
      pending.resolve({
        client: 'grok', serverName: 'gridctl', configPath: '/fixture/client.json', before: '{}', after: '{}\n', stackDiff: '',
      });
    });
    await waitFor(() => expect(apply).toBeEnabled());
  });

  it('keeps Apply disabled until a failed preview is retried or acknowledged', async () => {
    const retry = deferred<Awaited<ReturnType<typeof api.previewClientLink>>>();
    vi.mocked(api.previewClientLink)
      .mockRejectedValueOnce(new Error('preview down'))
      .mockReturnValueOnce(retry.promise);
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    expect(await screen.findByText(/Preview unavailable/)).toBeInTheDocument();
    const apply = screen.getByRole('button', { name: 'Apply changes' });
    expect(apply).toBeDisabled();
    const ack = screen.getByRole('checkbox', { name: 'Apply without a preview for Grok Build' });
    expect(ack).not.toBeChecked();
    fireEvent.click(ack);
    expect(apply).toBeEnabled();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(apply).toBeDisabled();
    expect(screen.queryByRole('checkbox', { name: /Apply without a preview/ })).not.toBeInTheDocument();
    await act(async () => {
      retry.resolve({
        client: 'grok', serverName: 'gridctl', configPath: '/fixture/client.json', before: '{}', after: '{ "added": true }', stackDiff: '',
      });
    });
    await waitFor(() => expect(apply).toBeEnabled());
    expect(screen.queryByRole('checkbox', { name: /Apply without a preview/ })).not.toBeInTheDocument();
  });

  it('shows the already-gone sentence when an unlink would remove nothing from the file', async () => {
    vi.mocked(api.previewClientUnlink).mockResolvedValue({
      client: 'claude',
      serverName: 'gridctl',
      detected: true,
      configPath: '/home/u/claude.json',
      declared: true,
      action: 'would-remove',
      before: '{}',
      after: '{}',
      stackDiff: '@@ -1 +0,0 @@\n-  - claude',
    });
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Claude Desktop' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    expect(await screen.findByText(/The entry is already gone from this client's config/)).toBeInTheDocument();
    expect(screen.getByText(/Only the ownership record and the link: declaration are removed/)).toBeInTheDocument();
  });

  it('warns when an unlink is neither linked nor declared', async () => {
    vi.mocked(api.previewClientUnlink).mockResolvedValue({
      client: 'claude',
      serverName: 'gridctl',
      detected: true,
      declared: false,
      action: 'not-linked',
      before: '{}',
      after: '{}',
    });
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Claude Desktop' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    expect(await screen.findByText('This client is neither linked nor declared. Apply will report an error for it.')).toBeInTheDocument();
  });

  it('shows a refused unlink detail before Apply', async () => {
    vi.mocked(api.previewClientUnlink).mockResolvedValue({
      client: 'claude',
      serverName: 'gridctl',
      detected: true,
      configPath: '/home/u/claude.json',
      declared: true,
      action: 'skipped-foreign',
      detail: 'an entry named gridctl exists but was not recorded by gridctl',
      remediation: "adopt it first with 'gridctl project adopt'",
      before: '{}',
      after: '{}',
      stackDiff: '',
    });
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Claude Desktop' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    expect(await screen.findByText('This unlink will be refused.')).toBeInTheDocument();
    expect(screen.getByText('an entry named gridctl exists but was not recorded by gridctl')).toBeInTheDocument();
    expect(screen.getByText("adopt it first with 'gridctl project adopt'")).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Apply changes' })).toBeEnabled();
  });

  it('retries one failed preview and does not refetch the other', async () => {
    const retry = deferred<Awaited<ReturnType<typeof api.previewClientUnlink>>>();
    let claudeCalls = 0;
    vi.mocked(api.previewClientUnlink).mockImplementation((slug) => {
      if (slug === 'claude') {
        claudeCalls += 1;
        if (claudeCalls === 1) return Promise.reject(new Error('claude down'));
        return retry.promise;
      }
      return Promise.reject(new Error('cursor down'));
    });
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Claude Desktop' }));
    fireEvent.click(screen.getByRole('switch', { name: 'Link Cursor' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    await waitFor(() => expect(screen.getAllByText(/Preview unavailable/)).toHaveLength(2));
    const ack = screen.getByRole('checkbox', { name: 'Apply without a preview for Claude Desktop and Cursor' });
    fireEvent.click(ack);
    expect(screen.getByRole('button', { name: 'Apply changes' })).toBeEnabled();

    const claudeCard = screen.getByText('Unlink Claude Desktop').closest('div.rounded-lg');
    expect(claudeCard).not.toBeNull();
    fireEvent.click(within(claudeCard as HTMLElement).getByRole('button', { name: 'Retry' }));
    await act(async () => {
      retry.resolve({
        client: 'claude',
        serverName: 'gridctl',
        detected: true,
        declared: true,
        action: 'would-remove',
        before: '{}',
        after: '{}',
      });
    });
    const next = await screen.findByRole('checkbox', { name: 'Apply without a preview for Cursor' });
    expect(next).not.toBeChecked();
    expect(screen.getByRole('button', { name: 'Apply changes' })).toBeDisabled();
    expect(vi.mocked(api.previewClientUnlink).mock.calls.filter((c) => c[0] === 'cursor')).toHaveLength(1);
    expect(vi.mocked(api.previewClientUnlink).mock.calls.filter((c) => c[0] === 'claude')).toHaveLength(2);
    expect(vi.mocked(api.previewClientLink)).not.toHaveBeenCalled();
  });

  it('shows an unlink engine error without a config diff when the file could not be read', async () => {
    vi.mocked(api.previewClientUnlink).mockResolvedValue({
      client: 'claude',
      serverName: 'gridctl',
      detected: true,
      configPath: '/home/u/claude.json',
      declared: true,
      action: 'error',
      detail: 'bad\u200bfile',
    });
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Claude Desktop' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    expect(await screen.findByText('bad\\u200bfile')).toBeInTheDocument();
    expect(screen.queryByText('No change to this file')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Apply changes' })).toBeEnabled();
  });

  it('does not refetch previews when clients are replaced', async () => {
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Apply changes' })).toBeEnabled());
    const linkCalls = vi.mocked(api.previewClientLink).mock.calls.length;
    const unlinkCalls = vi.mocked(api.previewClientUnlink).mock.calls.length;
    act(() => {
      useStackStore.setState({ clients: clients.map((c) => ({ ...c })) });
    });
    await act(async () => {});
    expect(vi.mocked(api.previewClientLink).mock.calls.length).toBe(linkCalls);
    expect(vi.mocked(api.previewClientUnlink).mock.calls.length).toBe(unlinkCalls);
    expect(screen.getByRole('button', { name: 'Apply changes' })).toBeEnabled();
  });

  it('names the succeeded client when another change fails', async () => {
    vi.mocked(showToast).mockClear();
    vi.spyOn(api, 'unlinkClient').mockRejectedValue(new Error('unlink failed'));
    vi.spyOn(api, 'linkClient').mockResolvedValue({
      client: 'grok', serverName: 'gridctl', linked: true, declared: true,
    });
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Claude Desktop' }));
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    await clickApplyWhenReady();
    await waitFor(() => expect(showToast).toHaveBeenCalledWith('success', 'Linked Grok Build'));
    expect(showToast).toHaveBeenCalledWith('error', expect.stringContaining('Claude Desktop'));
    expect(screen.getByRole('status')).toHaveTextContent('1 pending change: unlink Claude Desktop');
    expect(screen.getByRole('button', { name: 'Inspect Claude Desktop, pending unlink' })).toBeInTheDocument();
  });

  it('names every succeeded client instead of only a count', async () => {
    vi.mocked(showToast).mockClear();
    vi.spyOn(api, 'unlinkClient').mockResolvedValue({
      client: 'claude', serverName: 'gridctl', linked: false, declared: false,
    });
    vi.spyOn(api, 'linkClient').mockResolvedValue({
      client: 'grok', serverName: 'gridctl', linked: true, declared: true,
    });
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Claude Desktop' }));
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    await clickApplyWhenReady();
    await waitFor(() =>
      expect(showToast).toHaveBeenCalledWith('success', 'Unlinked Claude Desktop, linked Grok Build'),
    );
    expect(showToast).not.toHaveBeenCalledWith('success', expect.stringMatching(/^Applied /));
  });
});

describe('ConnectionsWorkspace — pending, undetected, and vocabulary', () => {
  afterEach(() => {
    useUIStore.setState({ resetDialogOpen: false });
  });

  const STATUS_TERMS = [
    'Linked',
    'Declared',
    'Detected',
    'Not detected',
    'Drifted',
    'Pending link',
    'Pending unlink',
    'in-sync',
    'stale',
    'drifted',
    'target-missing',
    'foreign',
    'missing',
    'Adopt',
    'Re-link',
    'Overwrite',
  ];

  it('shows pending link and unlink badges until discard', () => {
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    expect(screen.getByRole('button', { name: 'Inspect Grok Build, pending link' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Inspect Grok Build, pending link' }));
    expect(screen.getAllByText('Pending link').length).toBeGreaterThanOrEqual(2);

    fireEvent.click(screen.getByRole('switch', { name: 'Link Claude Desktop' }));
    expect(screen.getByRole('button', { name: 'Inspect Claude Desktop, pending unlink' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Inspect Claude Desktop, pending unlink' }));
    expect(screen.getAllByText('Pending unlink').length).toBeGreaterThanOrEqual(2);

    fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(screen.queryByText('Pending link')).not.toBeInTheDocument();
    expect(screen.queryByText('Pending unlink')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Inspect Grok Build' })).toBeInTheDocument();
  });

  it('names staged changes in rail order and keeps registry order for review', async () => {
    const ordered = [
      client({ slug: 'grok', name: 'Grok Build', detected: true, configPath: '/home/u/.grok/config.toml' }),
      client({ slug: 'claude', name: 'Claude Desktop', detected: true, linked: true, declared: true, configPath: '/home/u/claude.json' }),
    ];
    useStackStore.setState({ clients: ordered });
    vi.mocked(api.fetchClients).mockResolvedValue(ordered);
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Claude Desktop' }));
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    expect(screen.getByRole('status')).toHaveTextContent(
      '2 pending changes: unlink Claude Desktop, link Grok Build',
    );

    fireEvent.click(screen.getByText('Review & Apply'));
    const dialog = await screen.findByRole('dialog', { name: 'Review connection changes' });
    const text = dialog.textContent ?? '';
    expect(text.indexOf('Link Grok Build')).toBeGreaterThanOrEqual(0);
    expect(text.indexOf('Link Grok Build')).toBeLessThan(text.indexOf('Unlink Claude Desktop'));
  });

  it('keeps a failed apply pending on the row and in the bar', async () => {
    vi.spyOn(api, 'linkClient').mockRejectedValue(new Error('link failed'));
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    await clickApplyWhenReady();
    await waitFor(() =>
      expect(screen.queryByText('Review connection changes')).not.toBeInTheDocument(),
    );
    expect(screen.getByRole('button', { name: 'Inspect Grok Build, pending link' })).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent('1 pending change: link Grok Build');
  });

  it('collapses undetected clients until the heading is opened', () => {
    renderWorkspace();
    const heading = screen.getByRole('button', { name: 'Not detected on this machine (1)' });
    expect(heading).toHaveAttribute('aria-expanded', 'false');
    expect(heading).not.toHaveAttribute('aria-controls');
    expect(screen.queryByRole('button', { name: 'Inspect Zed' })).not.toBeInTheDocument();
    expect(screen.queryByRole('switch', { name: 'Link Zed' })).not.toBeInTheDocument();

    fireEvent.click(heading);
    expect(heading).toHaveAttribute('aria-expanded', 'true');
    const controls = heading.getAttribute('aria-controls');
    expect(controls).toBeTruthy();
    const group = document.getElementById(controls!);
    expect(group).not.toBeNull();
    const reason = within(group!).getByText(/did not find these clients on this machine/);
    const toggle = within(group!).getByRole('switch', { name: 'Link Zed' });
    expect(toggle).toHaveAttribute('aria-disabled', 'true');
    expect(toggle).not.toHaveAttribute('title');
    expect(toggle.getAttribute('aria-describedby') ?? '').toContain(reason.id);
    expect(toggle).toHaveAccessibleDescription(/Client not detected on this machine/);
    expect(within(group!).getByText('Not detected')).toBeInTheDocument();
    expect(within(group!).getAllByRole('button', { name: /^Inspect / })).toHaveLength(1);
  });

  it('expands the undetected group when there are no leading clients', () => {
    const ghosts = [
      client({ slug: 'zed', name: 'Zed' }),
      client({ slug: 'windsurf', name: 'Windsurf' }),
    ];
    useStackStore.setState({ clients: ghosts });
    vi.mocked(api.fetchClients).mockResolvedValue(ghosts);
    renderWorkspace();
    const heading = screen.getByRole('button', { name: 'Not detected on this machine (2)' });
    expect(heading).toHaveAttribute('aria-expanded', 'true');
    expect(heading).toHaveAttribute('aria-controls');
    const undetected = screen.getByRole('switch', { name: 'Link Zed' });
    expect(undetected).toHaveAttribute('aria-disabled', 'true');
    expect(undetected).not.toHaveAttribute('title');
    expect(undetected).toHaveAccessibleDescription(/Client not detected on this machine/);
    fireEvent.click(undetected);
    expect(undetected).not.toBeChecked();
    expect(screen.getByText('Select a client to inspect it')).toBeInTheDocument();
  });

  it('opens a deep-linked undetected client and keeps the group open afterward', () => {
    renderWorkspace('/connections?client=zed');
    const heading = screen.getByRole('button', { name: 'Not detected on this machine (1)' });
    expect(heading).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('button', { name: 'Inspect Zed' })).toHaveAttribute('aria-current', 'true');

    fireEvent.click(screen.getByRole('button', { name: 'Inspect Claude Desktop' }));
    expect(heading).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('button', { name: 'Inspect Zed' })).toBeInTheDocument();
  });

  it('keeps the group open after a keyboard move away from a deep-linked client', () => {
    renderWorkspace('/connections?client=zed');
    const heading = screen.getByRole('button', { name: 'Not detected on this machine (1)' });
    const zed = screen.getByRole('button', { name: 'Inspect Zed' });
    zed.focus();
    fireEvent.keyDown(zed, { key: 'ArrowUp' });
    expect(screen.getByRole('button', { name: 'Inspect Grok Build' })).toHaveAttribute('aria-current', 'true');
    expect(heading).toHaveAttribute('aria-expanded', 'true');
  });

  it('hides the undetected heading when the attention filter leaves no grouped client', () => {
    renderWorkspace('/connections?attention=1');
    expect(screen.queryByRole('button', { name: /Not detected on this machine/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Inspect Zed' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Inspect Claude Desktop' })).toBeInTheDocument();
    expect(screen.queryByText(/All clear/)).not.toBeInTheDocument();
  });

  it('keeps the undetected group open when the selected grouped client survives the attention filter', () => {
    renderWorkspace('/connections?attention=1&client=zed');
    const heading = screen.getByRole('button', { name: 'Not detected on this machine (1)' });
    expect(heading).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('button', { name: 'Inspect Zed' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Inspect Claude Desktop' })).not.toBeInTheDocument();
  });

  it('keeps a declared undetected client in the leading rows with an enabled switch', () => {
    const listed = [
      client({ slug: 'claude', name: 'Claude Desktop', detected: true, linked: true }),
      client({ slug: 'zed', name: 'Zed', declared: true }),
    ];
    useStackStore.setState({ clients: listed });
    vi.mocked(api.fetchClients).mockResolvedValue(listed);
    renderWorkspace();
    expect(screen.queryByRole('button', { name: /Not detected on this machine/ })).not.toBeInTheDocument();
    const row = screen.getByRole('button', { name: 'Inspect Zed' });
    expect(within(row).getByText('Declared')).toBeInTheDocument();
    expect(within(row).getByText('Not detected')).toBeInTheDocument();
    expect(within(row).getByRole('switch', { name: 'Link Zed' })).toBeEnabled();
  });

  it('wraps arrow keys around leading rows and enters the group only while it is open', () => {
    renderWorkspace();
    const grok = screen.getByRole('button', { name: 'Inspect Grok Build' });
    fireEvent.click(grok);
    grok.focus();
    fireEvent.keyDown(grok, { key: 'ArrowDown' });
    expect(screen.getByRole('button', { name: 'Inspect Claude Desktop' })).toHaveAttribute('aria-current', 'true');
    expect(screen.queryByRole('switch', { name: 'Link Zed' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Not detected on this machine (1)' }));
    const grokAgain = screen.getByRole('button', { name: 'Inspect Grok Build' });
    fireEvent.click(grokAgain);
    grokAgain.focus();
    fireEvent.keyDown(grokAgain, { key: 'ArrowDown' });
    expect(screen.getByRole('button', { name: 'Inspect Zed' })).toHaveAttribute('aria-current', 'true');

    const zed = screen.getByRole('button', { name: 'Inspect Zed' });
    zed.focus();
    fireEvent.keyDown(zed, { key: 'End' });
    expect(zed).toHaveAttribute('aria-current', 'true');
    fireEvent.keyDown(zed, { key: 'Home' });
    expect(screen.getByRole('button', { name: 'Inspect Claude Desktop' })).toHaveAttribute('aria-current', 'true');
  });

  it('selects the first visible row when a grouped selection is hidden', () => {
    renderWorkspace('/connections?client=zed');
    fireEvent.click(screen.getByRole('button', { name: 'Not detected on this machine (1)' }));
    expect(screen.queryByRole('button', { name: 'Inspect Zed' })).not.toBeInTheDocument();
    const claude = screen.getByRole('button', { name: 'Inspect Claude Desktop' });
    claude.focus();
    fireEvent.keyDown(claude, { key: 'ArrowDown' });
    expect(claude).toHaveAttribute('aria-current', 'true');
  });

  it('selects the last visible row on ArrowUp when a grouped selection is hidden', () => {
    renderWorkspace('/connections?client=zed');
    fireEvent.click(screen.getByRole('button', { name: 'Not detected on this machine (1)' }));
    const claude = screen.getByRole('button', { name: 'Inspect Claude Desktop' });
    claude.focus();
    fireEvent.keyDown(claude, { key: 'ArrowUp' });
    expect(screen.getByRole('button', { name: 'Inspect Grok Build' })).toHaveAttribute('aria-current', 'true');
  });

  it('selects the visible ends with j and k when a grouped selection is hidden', () => {
    renderWorkspace('/connections?client=zed');
    fireEvent.click(screen.getByRole('button', { name: 'Not detected on this machine (1)' }));
    fireEvent.keyDown(document.body, { key: 'j' });
    expect(screen.getByRole('button', { name: 'Inspect Claude Desktop' })).toHaveAttribute('aria-current', 'true');
    cleanup();
    renderWorkspace('/connections?client=zed');
    fireEvent.click(screen.getByRole('button', { name: 'Not detected on this machine (1)' }));
    fireEvent.keyDown(document.body, { key: 'k' });
    expect(screen.getByRole('button', { name: 'Inspect Grok Build' })).toHaveAttribute('aria-current', 'true');
  });

  it('opens the status key and returns focus on Escape', () => {
    renderWorkspace();
    const button = screen.getByRole('button', { name: 'Status key' });
    expect(button.closest('header')).toHaveClass('relative', 'z-raised');
    fireEvent.click(button);
    const dialog = screen.getByRole('dialog', { name: 'Status key' });
    for (const term of STATUS_TERMS) {
      expect(within(dialog).getByText(term)).toBeInTheDocument();
    }
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByRole('dialog', { name: 'Status key' })).not.toBeInTheDocument();
    expect(button).toHaveFocus();
  });

  it('links Tools in the header to the Tools workspace', async () => {
    function LocationProbe() {
      const location = useLocation();
      return <div data-testid="location">{location.pathname + location.search}</div>;
    }
    render(
      <MemoryRouter initialEntries={['/connections']}>
        <Routes>
          <Route path="/connections" element={<ConnectionsWorkspace />} />
          <Route path="/tools" element={<div>TOOLS PAGE</div>} />
        </Routes>
        <LocationProbe />
      </MemoryRouter>,
    );
    fireEvent.click(screen.getByRole('link', { name: 'Tools' }));
    expect(await screen.findByText('TOOLS PAGE')).toBeInTheDocument();
    expect(screen.getByTestId('location')).toHaveTextContent('/tools');
  });

  it('opens the reset dialog from the danger zone and not the header', () => {
    renderWorkspace();
    const zone = screen.getByRole('region', { name: 'Danger zone' });
    expect(zone.className).toContain('border');
    expect(zone.className).toContain('status-error');
    expect(within(zone).getByText('Danger zone')).toBeInTheDocument();
    expect(within(zone).getByText('Remove everything gridctl placed on this machine.')).toBeInTheDocument();
    const header = screen.getByRole('banner');
    expect(within(header).queryByRole('button', { name: 'Reset gridctl…' })).not.toBeInTheDocument();
    fireEvent.click(within(zone).getByRole('button', { name: 'Reset gridctl…' }));
    expect(screen.getByRole('dialog', { name: 'Reset gridctl' })).toBeInTheDocument();
  });

  it('retries a health fetch from the empty client list', async () => {
    useStackStore.setState({ clients: [] });
    vi.mocked(api.fetchClients).mockResolvedValue([]);
    renderWorkspace();
    expect(await screen.findByText('No clients available')).toBeInTheDocument();
    expect(screen.queryByText(/gridctl apply/)).not.toBeInTheDocument();
    const calls = vi.mocked(api.fetchClients).mock.calls.length;
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(api.fetchClients).toHaveBeenCalledTimes(calls + 1));
  });

  it('toasts the config path only when the copy succeeds', async () => {
    vi.mocked(copyTextToClipboard).mockResolvedValue(true);
    vi.mocked(showToast).mockClear();
    renderWorkspace();
    fireEvent.click(screen.getByTitle('Copy config path'));
    await waitFor(() => expect(showToast).toHaveBeenCalledWith('success', 'Config path copied'));

    vi.mocked(copyTextToClipboard).mockResolvedValue(false);
    vi.mocked(showToast).mockClear();
    fireEvent.click(screen.getByTitle('Copy config path'));
    await waitFor(() =>
      expect(showToast).toHaveBeenCalledWith(
        'error',
        expect.stringContaining('/home/u/claude.json'),
      ),
    );
    expect(showToast).not.toHaveBeenCalledWith('success', 'Config path copied');
  });
});

describe('ConnectionsWorkspace — staged change guard', () => {
  function LocationProbe() {
    const location = useLocation();
    return <div data-testid="location">{location.pathname + location.search}</div>;
  }

  function renderGuarded() {
    return render(
      <MemoryRouter initialEntries={['/connections?client=grok']}>
        <Routes>
          <Route path="/connections" element={<ConnectionsWorkspace />} />
          <Route path="/tools" element={<div>TOOLS PAGE</div>} />
          <Route path="/library" element={<div>LIBRARY PAGE</div>} />
        </Routes>
        <NavigationGuardDialog />
        <LocationProbe />
      </MemoryRouter>,
    );
  }

  afterEach(() => {
    useUIStore.setState({ resetDialogOpen: false });
  });

  function beforeUnloadPrevented() {
    const e = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(e);
    return e.defaultPrevented;
  }

  it('warns on reload while changes are staged and not after Discard', () => {
    renderWorkspace();
    expect(beforeUnloadPrevented()).toBe(false);
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    expect(beforeUnloadPrevented()).toBe(true);
    fireEvent.click(screen.getByText('Discard'));
    expect(beforeUnloadPrevented()).toBe(false);
  });

  it('does not warn on reload after a full apply', async () => {
    vi.spyOn(api, 'linkClient').mockResolvedValue({
      client: 'grok', serverName: 'gridctl', linked: true, declared: true,
    });
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    fireEvent.click(screen.getByText('Review & Apply'));
    await clickApplyWhenReady();
    await waitFor(() => expect(screen.queryByText(/pending change/)).not.toBeInTheDocument());
    // The bar can leave the DOM before the passive beforeunload effect drops
    // its listener. Assert inside waitFor so that gap is not a failure.
    await waitFor(() => expect(beforeUnloadPrevented()).toBe(false));
  });

  it('does not warn while the reset dialog is open', () => {
    renderWorkspace();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    act(() => useUIStore.setState({ resetDialogOpen: true }));
    expect(beforeUnloadPrevented()).toBe(false);
  });

  it('holds Edit in Tools behind the shared confirm while changes are staged', async () => {
    renderGuarded();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    fireEvent.click(screen.getByRole('button', { name: /access scope/i }));
    fireEvent.click(screen.getByRole('button', { name: 'Edit in Tools' }));

    expect(
      await screen.findByRole('alertdialog', { name: 'Discard unsaved changes' }),
    ).toHaveTextContent('1 staged connection change');
    expect(screen.getByTestId('location')).toHaveTextContent('/connections?client=grok');

    fireEvent.click(screen.getByRole('button', { name: 'Discard & leave' }));
    expect(await screen.findByText('TOOLS PAGE')).toBeInTheDocument();
    expect(screen.getByTestId('location')).toHaveTextContent('/tools?client=grok');
  });

  it('holds the header Tools link behind the shared confirm while changes are staged', async () => {
    renderGuarded();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    fireEvent.click(screen.getByRole('link', { name: 'Tools' }));
    expect(
      await screen.findByRole('alertdialog', { name: 'Discard unsaved changes' }),
    ).toBeInTheDocument();
    expect(screen.getByTestId('location')).toHaveTextContent('/connections?client=grok');
  });

  it('navigates to Tools at once with nothing staged', async () => {
    renderGuarded();
    fireEvent.click(screen.getByRole('button', { name: /access scope/i }));
    fireEvent.click(screen.getByRole('button', { name: 'Edit in Tools' }));
    expect(await screen.findByText('TOOLS PAGE')).toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('does not prompt when selecting another client in the rail', async () => {
    renderGuarded();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    fireEvent.click(screen.getByRole('button', { name: 'Inspect Cursor' }));
    await waitFor(() =>
      expect(screen.getByTestId('location')).toHaveTextContent('/connections?client=cursor'),
    );
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(screen.getByRole('status')).toHaveTextContent('1 pending change: link Grok Build');
  });

  it('navigates Review in Global Context to /library?kind=context&client=<slug> without a dialog', async () => {
    vi.mocked(api.fetchGlobalContext).mockResolvedValue({
      canonical: { path: '/fixture/context/AGENTS.md', exists: true, content: '# Rules\n' },
      needs_sync: true,
      clients: [
        {
          slug: 'grok',
          name: 'Grok Build',
          supported: true,
          available: true,
          strategy: 'block',
          target_path: '/home/u/.grok/AGENTS.md',
          state: 'drifted',
        },
      ],
    });
    renderGuarded();
    const review = await screen.findByRole('button', { name: 'Review' });
    fireEvent.click(review);
    expect(await screen.findByText('LIBRARY PAGE')).toBeInTheDocument();
    expect(screen.getByTestId('location')).toHaveTextContent('/library?kind=context&client=grok');
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('guards Review in Global Context when connection changes are staged', async () => {
    vi.mocked(api.fetchGlobalContext).mockResolvedValue({
      canonical: { path: '/fixture/context/AGENTS.md', exists: true, content: '# Rules\n' },
      needs_sync: true,
      clients: [
        {
          slug: 'grok',
          name: 'Grok Build',
          supported: true,
          available: true,
          strategy: 'block',
          target_path: '/home/u/.grok/AGENTS.md',
          state: 'drifted',
        },
      ],
    });
    renderGuarded();
    fireEvent.click(screen.getByRole('switch', { name: 'Link Grok Build' }));
    const review = await screen.findByRole('button', { name: 'Review' });
    fireEvent.click(review);
    expect(
      await screen.findByRole('alertdialog', { name: 'Discard unsaved changes' }),
    ).toHaveTextContent('1 staged connection change');
    fireEvent.click(screen.getByRole('button', { name: 'Discard & leave' }));
    expect(await screen.findByText('LIBRARY PAGE')).toBeInTheDocument();
    expect(screen.getByTestId('location')).toHaveTextContent('/library?kind=context&client=grok');
  });
});
