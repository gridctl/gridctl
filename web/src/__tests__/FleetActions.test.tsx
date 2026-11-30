import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, screen, fireEvent, waitFor, act } from '@testing-library/react';
import '@testing-library/jest-dom';
import { FleetActions } from '../components/workspaces/FleetActions';
import * as api from '../lib/api';
import { showToast } from '../components/ui/Toast';
import { useStackStore } from '../stores/useStackStore';
import type { MCPServerStatus, ToolUsageResponse } from '../types';

vi.mock('../components/ui/Toast', () => ({ showToast: vi.fn() }));

function server(name: string, tools: string[], toolWhitelist?: string[]): MCPServerStatus {
  return { name, transport: 'stdio', initialized: true, toolCount: tools.length, tools, toolWhitelist, healthy: true } as unknown as MCPServerStatus;
}

const servers = [
  server('github', ['create_issue', 'delete_issue', 'delete_repo']), // expose-all
  server('atlassian', ['get_page']),
];

beforeEach(() => {
  vi.mocked(showToast).mockClear();
  vi.spyOn(api, 'fetchStatus').mockResolvedValue({
    gateway: { name: 'g', version: '1' },
    'mcp-servers': [],
  } as unknown as Awaited<ReturnType<typeof api.fetchStatus>>);
  vi.spyOn(api, 'fetchTools').mockResolvedValue({ tools: [] });
  vi.spyOn(api, 'fetchToolCatalog').mockResolvedValue({ tools: [] });
});

afterEach(() => {
  vi.restoreAllMocks();
});

const WINDOW_MS = 7 * 24 * 60 * 60 * 1000;
const NOW = Date.parse('2026-07-26T12:00:00Z');

// github: create_issue used recently, delete_issue/delete_repo unused;
// atlassian: get_page unused (its only exposed tool → blocked for
// disable-unused).
const usage: ToolUsageResponse = {
  observedSince: '2026-07-01T00:00:00Z',
  servers: {
    github: { create_issue: { calls: 5, lastCalledAt: '2026-07-26T10:00:00Z' } },
  },
};

function renderPanel(overrides: Partial<React.ComponentProps<typeof FleetActions>> = {}) {
  return render(
    <FleetActions
      isOpen
      onClose={vi.fn()}
      servers={servers}
      activeServerName="github"
      usage={usage}
      windowMs={WINDOW_MS}
      windowLabel="7 days"
      fetchedAt={NOW}
      {...overrides}
    />,
  );
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function chooseHidePattern(value = 'delete_*') {
  fireEvent.click(screen.getByRole('button', { name: /hide matching pattern/i }));
  fireEvent.change(screen.getByLabelText(/glob pattern/i), { target: { value } });
}

function reviewAndApply() {
  fireEvent.click(screen.getByRole('button', { name: /review & apply/i }));
  fireEvent.click(screen.getByRole('button', { name: /apply & reload/i }));
}

function panelClose(): HTMLElement {
  const button = screen
    .getAllByRole('button', { name: 'Close' })
    .find((el) => el.textContent?.trim() === 'Close');
  if (!button) throw new Error('panel Close button not found');
  return button;
}

function renderClosable(overrides: Partial<React.ComponentProps<typeof FleetActions>> = {}) {
  const props: Omit<React.ComponentProps<typeof FleetActions>, 'isOpen' | 'onClose'> = {
    servers,
    activeServerName: 'github',
    usage,
    windowMs: WINDOW_MS,
    windowLabel: '7 days',
    fetchedAt: NOW,
    ...overrides,
  };
  const onClose = vi.fn();
  const view = render(<FleetActions isOpen onClose={onClose} {...props} />);
  return {
    ...view,
    onClose,
    setOpen(open: boolean, next: Partial<React.ComponentProps<typeof FleetActions>> = {}) {
      Object.assign(props, next);
      view.rerender(<FleetActions isOpen={open} onClose={onClose} {...props} />);
    },
  };
}

describe('FleetActions', () => {
  it('echoes the resolved match count for a hide pattern', () => {
    renderPanel();
    fireEvent.click(screen.getByRole('button', { name: /hide matching pattern/i }));
    fireEvent.change(screen.getByLabelText(/glob pattern/i), { target: { value: 'delete_*' } });

    // delete_issue + delete_repo on github → 2 tools across 1 server.
    expect(screen.getByText(/Matches/)).toHaveTextContent('Matches 2 tools across 1 server');
    expect(screen.getByRole('button', { name: /review & apply \(1\)/i })).toBeEnabled();
  });

  it('requires a consequence-stating confirmation, then applies via the batch endpoint', async () => {
    const batchSpy = vi
      .spyOn(api, 'setServerToolsBatch')
      .mockResolvedValue({ servers: [{ server: 'github', tools: ['create_issue'] }], reloaded: true });

    renderPanel();
    fireEvent.click(screen.getByRole('button', { name: /hide matching pattern/i }));
    fireEvent.change(screen.getByLabelText(/glob pattern/i), { target: { value: 'delete_*' } });
    fireEvent.click(screen.getByRole('button', { name: /review & apply/i }));

    // The confirmation states the single-reload consequence.
    expect(screen.getByText(/single reload/i)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /apply & reload/i }));

    // Batch payload keeps the non-matching tool as an explicit whitelist.
    await waitFor(() =>
      expect(batchSpy).toHaveBeenCalledWith([{ name: 'github', tools: ['create_issue'] }]),
    );
    // Per-server result summary.
    expect(await screen.findByText(/Updated 1 server/)).toBeInTheDocument();
    expect(screen.getByText('✓ github')).toBeInTheDocument();
  });

  it('disables apply when an expose-all action would change nothing', () => {
    // No server restricts tools → expose-all is a no-op.
    renderPanel(); // default action is expose-all
    expect(screen.getByText(/already exposes all/i)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /review & apply \(0\)/i })).toBeDisabled();
  });

  it('plans disable-unused with a blocked server and the observedSince caveat', () => {
    renderPanel();
    fireEvent.click(screen.getByRole('button', { name: /disable unused/i }));

    // github keeps create_issue (used) and drops the two unused; atlassian's
    // only exposed tool is unused → blocked, never emptied to expose-all.
    // The count covers only servers that actually change (blocked servers'
    // tools are excluded so the copy never overstates the apply).
    expect(screen.getByText(/Disables/)).toHaveTextContent(
      'Disables 2 tools with no recorded calls in the last 7 days across 1 server',
    );
    expect(screen.getByText(/1 server skipped/)).toHaveTextContent(/every exposed tool is unused/);
    expect(screen.getByText(/Tracking since/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /review & apply \(1\)/i })).toBeEnabled();
  });

  it('applies disable-unused through the batch endpoint with the kept whitelist', async () => {
    const batchSpy = vi
      .spyOn(api, 'setServerToolsBatch')
      .mockResolvedValue({ servers: [{ server: 'github', tools: ['create_issue'] }], reloaded: true });

    renderPanel();
    fireEvent.click(screen.getByRole('button', { name: /disable unused/i }));
    fireEvent.click(screen.getByRole('button', { name: /review & apply/i }));

    // The confirm phase lists the affected tools per server.
    expect(screen.getByRole('heading', { name: 'Tools that will be hidden' })).toBeInTheDocument();
    expect(screen.getByText(/delete_issue, delete_repo/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /apply & reload/i }));

    await waitFor(() =>
      expect(batchSpy).toHaveBeenCalledWith([{ name: 'github', tools: ['create_issue'] }]),
    );
  });

  it('disables the disable-unused action until a usage snapshot has loaded', () => {
    renderPanel({ usage: null, fetchedAt: null });
    expect(screen.getByRole('button', { name: /disable unused/i })).toBeDisabled();
    expect(screen.getByText(/needs the usage snapshot/i)).toBeInTheDocument();
  });

  it('scopes an action to a hand-picked subset of servers', () => {
    renderPanel();
    fireEvent.click(screen.getByRole('button', { name: /selected servers…/i }));
    fireEvent.click(screen.getByRole('button', { name: /disable unused/i }));

    // Nothing picked yet → empty plan.
    expect(screen.getByText(/No exposed tools are unused/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('checkbox', { name: 'github' }));
    expect(screen.getByText(/Disables/)).toHaveTextContent('across 1 server');
  });

  it('surfaces a batch error in the summary', async () => {
    vi.spyOn(api, 'setServerToolsBatch').mockRejectedValue(
      new api.SetServerToolsError('stack_modified', 'File changed', 'Reload and retry.', 409),
    );
    renderPanel();
    fireEvent.click(screen.getByRole('button', { name: /hide matching pattern/i }));
    fireEvent.change(screen.getByLabelText(/glob pattern/i), { target: { value: 'delete_*' } });
    fireEvent.click(screen.getByRole('button', { name: /review & apply/i }));
    fireEvent.click(screen.getByRole('button', { name: /apply & reload/i }));

    expect(await screen.findByRole('alert')).toHaveTextContent(/File changed/);
    expect(showToast).not.toHaveBeenCalled();
  });

  it('keeps the pattern and custom selection when Back is clicked after an error', async () => {
    vi.spyOn(api, 'setServerToolsBatch').mockRejectedValue(
      new api.SetServerToolsError('hidden_tool_reference', 'Hidden by this change', 'Keep it exposed.', 400),
    );
    renderPanel();
    fireEvent.click(screen.getByRole('button', { name: /selected servers…/i }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'github' }));
    chooseHidePattern();
    reviewAndApply();

    expect(await screen.findByRole('alert')).toHaveTextContent('Hidden by this change');
    expect(screen.getByRole('button', { name: 'Back' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled();
    expect(panelClose()).toBeEnabled();

    fireEvent.click(screen.getByRole('button', { name: 'Back' }));

    expect(screen.getByLabelText(/glob pattern/i)).toHaveValue('delete_*');
    expect(screen.getByRole('button', { name: /hide matching pattern/i })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: /selected servers…/i })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('checkbox', { name: 'github' })).toBeChecked();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('retries a failed apply with the current plan', async () => {
    const second = deferred<Awaited<ReturnType<typeof api.setServerToolsBatch>>>();
    const batchSpy = vi
      .spyOn(api, 'setServerToolsBatch')
      .mockRejectedValueOnce(new api.SetServerToolsError('stack_modified', 'File changed', 'Reload and retry.', 409))
      .mockReturnValueOnce(second.promise);

    renderPanel();
    chooseHidePattern();
    reviewAndApply();
    expect(await screen.findByRole('alert')).toHaveTextContent('File changed');

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Back' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Retry' }).querySelector('.animate-spin')).not.toBeNull();

    await act(async () => {
      second.resolve({ servers: [{ server: 'github', tools: ['create_issue'] }], reloaded: true });
    });

    expect(await screen.findByText(/Updated 1 server/)).toBeInTheDocument();
    expect(batchSpy).toHaveBeenCalledTimes(2);
    expect(batchSpy).toHaveBeenNthCalledWith(1, [{ name: 'github', tools: ['create_issue'] }]);
    expect(batchSpy).toHaveBeenNthCalledWith(2, [{ name: 'github', tools: ['create_issue'] }]);
    expect(showToast).toHaveBeenCalledWith('success', 'Updated 1 server');
    expect(showToast).not.toHaveBeenCalledWith(
      'warning',
      'Stack updated. Run "gridctl reload" or restart with --watch to apply.',
    );
  });

  it('shows the new error after Retry fails', async () => {
    vi.spyOn(api, 'setServerToolsBatch')
      .mockRejectedValueOnce(new api.SetServerToolsError('stack_modified', 'File changed', 'Reload and retry.', 409))
      .mockRejectedValueOnce(new api.SetServerToolsError('unknown_tool', 'Unknown tool', undefined, 400));

    renderPanel();
    chooseHidePattern();
    reviewAndApply();
    expect(await screen.findByRole('alert')).toHaveTextContent('File changed');

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('Unknown tool');
    expect(screen.queryByText(/File changed/)).not.toBeInTheDocument();
    expect(showToast).not.toHaveBeenCalled();
  });

  it('disables Retry when the current plan has no entries', async () => {
    const batchSpy = vi.spyOn(api, 'setServerToolsBatch').mockRejectedValue(
      new api.SetServerToolsError('stack_modified', 'File changed', 'Reload and retry.', 409),
    );
    const { rerender } = renderPanel();
    chooseHidePattern();
    reviewAndApply();
    expect(await screen.findByRole('alert')).toBeInTheDocument();

    rerender(
      <FleetActions
        isOpen
        onClose={vi.fn()}
        servers={[server('github', ['create_issue'])]}
        activeServerName="github"
        usage={usage}
        windowMs={WINDOW_MS}
        windowLabel="7 days"
        fetchedAt={NOW}
      />,
    );

    expect(screen.getByRole('button', { name: 'Retry' })).toBeDisabled();
    expect(screen.getByText(/nothing left to change/i)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(batchSpy).toHaveBeenCalledTimes(1);
  });

  it('hides the empty-plan line while Retry is still running', async () => {
    const second = deferred<Awaited<ReturnType<typeof api.setServerToolsBatch>>>();
    vi.spyOn(api, 'setServerToolsBatch')
      .mockRejectedValueOnce(new api.SetServerToolsError('stack_modified', 'File changed', 'Reload and retry.', 409))
      .mockReturnValueOnce(second.promise);

    const view = renderClosable();
    chooseHidePattern();
    reviewAndApply();
    expect(await screen.findByRole('alert')).toHaveTextContent('File changed');

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    view.setOpen(true, { servers: [server('github', ['create_issue'])] });

    expect(screen.queryByText(/nothing left to change/i)).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Retry' }).querySelector('.animate-spin')).not.toBeNull();

    await act(async () => {
      second.resolve({ servers: [{ server: 'github', tools: ['create_issue'] }], reloaded: true });
    });
    expect(await screen.findByText(/Updated 1 server/)).toBeInTheDocument();
  });

  it('ignores a late success in the dialog and still refreshes the store', async () => {
    const pending = deferred<Awaited<ReturnType<typeof api.setServerToolsBatch>>>();
    vi.spyOn(api, 'setServerToolsBatch').mockReturnValue(pending.promise);
    const setGatewayStatus = vi.spyOn(useStackStore.getState(), 'setGatewayStatus').mockImplementation(() => {});
    const setTools = vi.spyOn(useStackStore.getState(), 'setTools').mockImplementation(() => {});
    const setToolCatalog = vi.spyOn(useStackStore.getState(), 'setToolCatalog').mockImplementation(() => {});

    const view = renderClosable();
    chooseHidePattern();
    reviewAndApply();
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(view.onClose).toHaveBeenCalled();
    view.setOpen(false);
    view.setOpen(true);

    await act(async () => {
      pending.resolve({ servers: [{ server: 'github', tools: ['create_issue'] }], reloaded: false });
    });

    await waitFor(() => expect(showToast).toHaveBeenCalledWith('success', 'Updated 1 server'));
    expect(showToast).toHaveBeenCalledWith(
      'warning',
      'Stack updated. Run "gridctl reload" or restart with --watch to apply.',
    );
    expect(screen.getByRole('button', { name: /review & apply/i })).toBeInTheDocument();
    expect(screen.queryByText(/Updated/)).not.toBeInTheDocument();
    expect(api.fetchStatus).toHaveBeenCalled();
    expect(api.fetchTools).toHaveBeenCalled();
    expect(api.fetchToolCatalog).toHaveBeenCalled();
    expect(setGatewayStatus).toHaveBeenCalled();
    expect(setTools).toHaveBeenCalledWith([]);
    expect(setToolCatalog).toHaveBeenCalledWith([]);
  });

  it('ignores a success that arrives after close during the store refresh', async () => {
    const pending = deferred<Awaited<ReturnType<typeof api.setServerToolsBatch>>>();
    const statusPending = deferred<Awaited<ReturnType<typeof api.fetchStatus>>>();
    vi.spyOn(api, 'setServerToolsBatch').mockReturnValue(pending.promise);
    vi.spyOn(api, 'fetchStatus').mockReturnValue(statusPending.promise);
    const setGatewayStatus = vi.spyOn(useStackStore.getState(), 'setGatewayStatus').mockImplementation(() => {});

    const view = renderClosable();
    chooseHidePattern();
    reviewAndApply();

    await act(async () => {
      pending.resolve({ servers: [{ server: 'github', tools: ['create_issue'] }], reloaded: true });
    });
    await waitFor(() => expect(api.fetchStatus).toHaveBeenCalled());
    // The refresh is still held, so this is not the already-covered close-before-write path.
    expect(showToast).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: /applying/i })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(view.onClose).toHaveBeenCalled();
    view.setOpen(false);
    view.setOpen(true);
    expect(showToast).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: /review & apply/i })).toBeInTheDocument();

    await act(async () => {
      statusPending.resolve({
        gateway: { name: 'g', version: '1' },
        'mcp-servers': [],
      } as unknown as Awaited<ReturnType<typeof api.fetchStatus>>);
    });

    await waitFor(() => expect(showToast).toHaveBeenCalledWith('success', 'Updated 1 server'));
    expect(setGatewayStatus).toHaveBeenCalled();
    expect(screen.getByRole('button', { name: /review & apply/i })).toBeInTheDocument();
    expect(screen.queryByText(/Updated/)).not.toBeInTheDocument();
  });

  it('ignores a late failure in the dialog and reports it by toast', async () => {
    const pending = deferred<Awaited<ReturnType<typeof api.setServerToolsBatch>>>();
    vi.spyOn(api, 'setServerToolsBatch').mockReturnValue(pending.promise);
    const view = renderClosable();
    chooseHidePattern();
    reviewAndApply();
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(view.onClose).toHaveBeenCalled();
    view.setOpen(false);
    view.setOpen(true);

    await act(async () => {
      pending.reject(new api.SetServerToolsError('hidden_tool_reference', 'Hidden by this change', 'Keep it exposed.', 400));
    });

    await waitFor(() =>
      expect(showToast).toHaveBeenCalledWith('error', 'Hidden by this change — Keep it exposed.'),
    );
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /review & apply/i })).toBeInTheDocument();
    expect(api.fetchStatus).not.toHaveBeenCalled();
    expect(api.fetchTools).not.toHaveBeenCalled();
    expect(api.fetchToolCatalog).not.toHaveBeenCalled();
  });

  it('does not start a second apply while one is still running', async () => {
    const pending = deferred<Awaited<ReturnType<typeof api.setServerToolsBatch>>>();
    const batchSpy = vi.spyOn(api, 'setServerToolsBatch').mockReturnValue(pending.promise);
    const view = renderClosable();
    chooseHidePattern();
    reviewAndApply();
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    view.setOpen(false);
    view.setOpen(true);

    fireEvent.change(screen.getByLabelText(/glob pattern/i), { target: { value: 'delete_*' } });
    expect(screen.getByRole('button', { name: /review & apply \(1\)/i })).toBeDisabled();
    expect(screen.getByText(/a previous fleet action is still applying/i)).toBeInTheDocument();
    expect(batchSpy).toHaveBeenCalledTimes(1);

    await act(async () => {
      pending.resolve({ servers: [{ server: 'github', tools: ['create_issue'] }], reloaded: true });
    });
    await waitFor(() => expect(showToast).toHaveBeenCalledWith('success', 'Updated 1 server'));
    expect(screen.getByRole('button', { name: /review & apply \(1\)/i })).toBeEnabled();
    expect(screen.queryByText(/still applying/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Updated/)).not.toBeInTheDocument();
  });

  it('lists hidden tools per server for a hide pattern', () => {
    renderPanel();
    chooseHidePattern();
    fireEvent.click(screen.getByRole('button', { name: /review & apply/i }));

    expect(screen.getByRole('heading', { name: 'Tools that will be hidden' })).toBeInTheDocument();
    const row = screen.getByText(/delete_issue, delete_repo/).closest('div');
    expect(row).toHaveTextContent('github');
  });

  it('lists newly exposed tools per server for expose-all', () => {
    renderPanel({ servers: [server('github', ['a', 'b', 'c'], ['a'])] });
    fireEvent.click(screen.getByRole('button', { name: /review & apply/i }));

    expect(screen.getByRole('heading', { name: 'Tools that will be exposed' })).toBeInTheDocument();
    const row = screen.getByText(/b, c/).closest('div');
    expect(row).toHaveTextContent('github');
  });

  it('notes an expose-all server whose whitelist already covers every advertised tool', () => {
    renderPanel({ servers: [server('github', ['a', 'b'], ['a', 'b'])] });
    fireEvent.click(screen.getByRole('button', { name: /review & apply/i }));

    expect(screen.getByRole('heading', { name: 'Tools that will be exposed' })).toBeInTheDocument();
    const note = screen.getByText(/the whitelist is cleared and no additional tools are exposed/i);
    expect(note.closest('div')).toHaveTextContent('github');
    expect(screen.queryByText(/\(0 tools\)/)).not.toBeInTheDocument();
  });

  it('counts only listed hide-pattern tools when a server is blocked', () => {
    renderPanel({
      servers: [
        server('github', ['create_issue', 'delete_issue', 'delete_repo']),
        server('s', ['delete_a']),
      ],
    });
    chooseHidePattern();

    expect(screen.getByText(/Matches/)).toHaveTextContent('Matches 2 tools across 1 server');
    expect(screen.getByText(/1 server skipped/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /review & apply/i }));
    expect(screen.getByRole('status')).toHaveTextContent(/hiding 2 tools/i);
    const row = screen.getByText(/delete_issue, delete_repo/).closest('div');
    expect(row).toHaveTextContent('github');
    expect(screen.queryByText(/delete_a/)).not.toBeInTheDocument();
  });

  it('disables Apply & reload when the plan has no entries', () => {
    const { rerender } = renderPanel();
    chooseHidePattern();
    fireEvent.click(screen.getByRole('button', { name: /review & apply/i }));
    expect(screen.getByRole('button', { name: /apply & reload/i })).toBeEnabled();

    rerender(
      <FleetActions
        isOpen
        onClose={vi.fn()}
        servers={[server('github', ['create_issue'])]}
        activeServerName="github"
        usage={usage}
        windowMs={WINDOW_MS}
        windowLabel="7 days"
        fetchedAt={NOW}
      />,
    );

    expect(screen.getByRole('button', { name: /apply & reload/i })).toBeDisabled();
  });

  it('sends an unchanged expose-all batch body', async () => {
    const batchSpy = vi.spyOn(api, 'setServerToolsBatch').mockResolvedValue({
      servers: [{ server: 'github', tools: [] }],
      reloaded: true,
    });
    renderPanel({ servers: [server('github', ['a', 'b', 'c'], ['a'])] });
    fireEvent.click(screen.getByRole('button', { name: /review & apply/i }));
    fireEvent.click(screen.getByRole('button', { name: /apply & reload/i }));

    await waitFor(() => expect(batchSpy).toHaveBeenCalledWith([{ name: 'github', tools: [] }]));
  });

  it('resets the pattern and custom selection on Close after an error', async () => {
    vi.spyOn(api, 'setServerToolsBatch').mockRejectedValue(
      new api.SetServerToolsError('stack_modified', 'File changed', 'Reload and retry.', 409),
    );
    const view = renderClosable();
    fireEvent.click(screen.getByRole('button', { name: /selected servers…/i }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'github' }));
    chooseHidePattern();
    reviewAndApply();
    expect(await screen.findByRole('alert')).toBeInTheDocument();

    fireEvent.click(panelClose());
    expect(view.onClose).toHaveBeenCalled();
    view.setOpen(false);
    view.setOpen(true);

    expect(screen.getByLabelText(/glob pattern/i)).toHaveValue('');
    expect(screen.getByRole('checkbox', { name: 'github' })).not.toBeChecked();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });
});
