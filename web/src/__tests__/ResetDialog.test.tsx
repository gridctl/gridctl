import { describe, it, expect, beforeEach, vi } from 'vitest';
import '@testing-library/jest-dom';
import { render, screen, fireEvent, waitFor, act } from '@testing-library/react';
import { ResetDialog, pageReload } from '../components/system/ResetDialog';
import { fetchResetPreview, executeReset } from '../lib/api';
import type { ResetDoc, ResetPreviewResponse } from '../lib/api';

vi.mock('../lib/api', () => ({
  fetchResetPreview: vi.fn(),
  executeReset: vi.fn(),
}));

const GRIDCTL_DIR = '/Users/demo/.gridctl';
const DEFAULT_CONFIRM = `Reset (keep ${GRIDCTL_DIR})`;

function previewResponse(overrides?: Partial<ResetDoc>): ResetPreviewResponse {
  return {
    confirm_token: 'tok-1',
    confirm_phrase: GRIDCTL_DIR,
    doc: {
      schema_version: 1,
      home: '/Users/demo',
      purge: false,
      dry_run: true,
      failed: 0,
      rows: [
        { kind: 'skill', name: 'review-pr', client: 'claude-code', path: '/Users/demo/.claude/skills/review-pr', action: 'would-remove' },
        { kind: 'skill', name: 'edited-one', action: 'kept-drift', detail: 'hand-edited; kept' },
        { kind: 'wiring', name: 'gridctl', client: 'cursor', path: '/Users/demo/.cursor/mcp.json', action: 'would-remove' },
        { kind: 'daemon', name: 'devstack', action: 'would-stop', detail: 'pid 1, port 8180' },
      ],
      ...overrides,
    },
  };
}

// jsdom cannot navigate, so the dialog's hard-reload exit goes through
// the pageReload seam; each test observes it via this spy.
let reloadSpy: ReturnType<typeof vi.fn<() => void>>;

describe('ResetDialog', () => {
  beforeEach(() => {
    vi.mocked(fetchResetPreview).mockReset();
    vi.mocked(executeReset).mockReset();
    reloadSpy = vi.fn<() => void>();
    pageReload.current = reloadSpy;
  });

  it('opens on the server preview and groups rows by consequence class', async () => {
    vi.mocked(fetchResetPreview).mockResolvedValue(previewResponse());
    render(<ResetDialog isOpen onClose={() => {}} />);

    // Nothing actionable until the dry run resolves.
    expect(screen.getByRole('status')).toHaveTextContent(/blast radius/i);

    await waitFor(() => expect(screen.getByText(/will be removed/i)).toBeInTheDocument());
    // Drift-kept items render as a reassurance, never in the removal list.
    expect(screen.getByText(/your edits are safe/i)).toBeInTheDocument();
    expect(screen.getByText(/edited-one/)).toBeInTheDocument();
    // Per-client groups, not a flat list.
    expect(screen.getByRole('button', { name: /claude-code/i })).toBeInTheDocument();
    // The honest no-restore wording is present from the first screen.
    expect(screen.getAllByText(/no restore command/i).length).toBeGreaterThan(0);
  });

  it('lists a hook row under its client', async () => {
    vi.mocked(fetchResetPreview).mockResolvedValue(previewResponse({
      rows: [
        { kind: 'hook', name: 'block-force-push', client: 'claude-code', path: '/Users/demo/.claude/settings.json', action: 'would-remove' },
      ],
    }));
    render(<ResetDialog isOpen onClose={() => {}} />);
    const group = await screen.findByRole('button', { name: /claude-code/i });
    expect(group).toHaveTextContent(/1 hook/);
    fireEvent.click(group);
    expect(screen.getByText('hook')).toBeInTheDocument();
    expect(screen.getByText('/Users/demo/.claude/settings.json')).toBeInTheDocument();
  });

  it('refetches the preview when the tier changes (tokens are tier-bound)', async () => {
    vi.mocked(fetchResetPreview).mockResolvedValue(previewResponse());
    render(<ResetDialog isOpen onClose={() => {}} />);
    await waitFor(() => expect(fetchResetPreview).toHaveBeenCalledWith({ purge: false }));

    fireEvent.click(screen.getByRole('radio', { name: /reset and delete/i }));
    await waitFor(() => expect(fetchResetPreview).toHaveBeenCalledWith({ purge: true }));
  });

  it('disables the purge confirm until the RESOLVED path is typed exactly', async () => {
    vi.mocked(fetchResetPreview).mockResolvedValue(previewResponse());
    render(<ResetDialog isOpen onClose={() => {}} />);
    await waitFor(() => expect(screen.getByText(/will be removed/i)).toBeInTheDocument());

    fireEvent.click(screen.getByRole('radio', { name: /reset and delete/i }));
    await waitFor(() => expect(screen.getByText(/will be removed/i)).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /continue to confirm/i }));

    const confirm = screen.getByRole('button', { name: /reset and delete/i });
    expect(confirm).toBeDisabled();

    const input = screen.getByLabelText(/type .* to confirm/i);
    // The literal tilde form must not enable the button.
    fireEvent.change(input, { target: { value: '~/.gridctl' } });
    expect(confirm).toBeDisabled();

    fireEvent.change(input, { target: { value: GRIDCTL_DIR } });
    expect(confirm).toBeEnabled();
  });

  it('executes with the preview token and announces the result via role=alert', async () => {
    vi.mocked(fetchResetPreview).mockResolvedValue(previewResponse());
    vi.mocked(executeReset).mockResolvedValue({
      schema_version: 1,
      home: '/Users/demo',
      purge: false,
      dry_run: false,
      backup_path: '/Users/demo/.gridctl/backups/reset-x.tar.gz',
      failed: 1,
      rows: [
        { kind: 'skill', name: 'review-pr', action: 'removed' },
        { kind: 'containers', name: 'devstack', action: 'failed', error: 'docker unavailable' },
      ],
    });
    render(<ResetDialog isOpen onClose={() => {}} />);
    await waitFor(() => expect(screen.getByText(/will be removed/i)).toBeInTheDocument());

    fireEvent.click(screen.getByRole('button', { name: /continue to confirm/i }));
    // FR17: the confirm button names the resolved path, never an abstract noun.
    fireEvent.click(screen.getByRole('button', { name: DEFAULT_CONFIRM }));

    await waitFor(() => expect(screen.getByRole('alert')).toBeInTheDocument());
    expect(executeReset).toHaveBeenCalledWith({
      purge: false,
      confirm_token: 'tok-1',
      confirm_phrase: '',
    });
    // Partial failure is stated with the idempotent-retry remediation and
    // the failed row's server error verbatim.
    expect(screen.getByRole('alert')).toHaveTextContent(/1 removed · 1 failed/);
    expect(screen.getByText(/run it again to retry/i)).toBeInTheDocument();
    expect(screen.getByText(/docker unavailable/)).toBeInTheDocument();
    expect(screen.getByText(/backup saved/i)).toBeInTheDocument();
  });

  it('closes without reloading after a failed execute (nothing changed server-side)', async () => {
    const onClose = vi.fn();
    vi.mocked(fetchResetPreview).mockResolvedValue(previewResponse());
    vi.mocked(executeReset).mockRejectedValue(new Error('a reset is already running'));
    render(<ResetDialog isOpen onClose={onClose} />);
    await waitFor(() => expect(screen.getByText(/will be removed/i)).toBeInTheDocument());

    fireEvent.click(screen.getByRole('button', { name: /continue to confirm/i }));
    fireEvent.click(screen.getByRole('button', { name: DEFAULT_CONFIRM }));

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent(/already running/));
    // A 409/422 removed nothing: the exit is Close, never a page reload.
    expect(screen.queryByRole('button', { name: /done/i })).not.toBeInTheDocument();
    // The modal chrome control is also named Close. This clicks the failure-state exit.
    fireEvent.click(screen.getByText(/^Close$/));
    expect(onClose).toHaveBeenCalled();
    expect(reloadSpy).not.toHaveBeenCalled();
  });

  it('renders footer actions as shared buttons', async () => {
    vi.mocked(fetchResetPreview).mockResolvedValue(previewResponse());
    vi.mocked(executeReset).mockResolvedValue({
      schema_version: 1,
      home: '/Users/demo',
      purge: false,
      dry_run: false,
      failed: 0,
      rows: [{ kind: 'skill', name: 'review-pr', action: 'removed' }],
    });
    render(<ResetDialog isOpen onClose={() => {}} />);
    await waitFor(() => expect(screen.getByText(/will be removed/i)).toBeInTheDocument());

    const cancel = screen.getByRole('button', { name: 'Cancel' });
    expect(cancel).toHaveClass('bg-surface-elevated', 'border');
    expect(cancel.className).not.toMatch(/translate-y/);

    const cont = screen.getByRole('button', { name: 'Continue to confirm' });
    expect(cont).toHaveClass('text-status-error', 'border-status-error/25');

    fireEvent.click(cont);
    const confirm = screen.getByRole('button', { name: DEFAULT_CONFIRM });
    expect(confirm).toHaveClass('bg-danger', 'text-white', 'hover:bg-danger-hover');
    expect(confirm.className).not.toMatch(/bg-gradient|translate-y/);
    expect(screen.getByRole('button', { name: 'Back' })).toHaveClass('bg-surface-elevated');
    expect(screen.getByRole('button', { name: 'Cancel' })).toHaveFocus();

    fireEvent.click(confirm);
    const done = await screen.findByRole('button', { name: 'Done' });
    expect(done).toHaveClass('bg-primary/10', 'text-primary', 'border-primary/40');
  });

  it('reloads on Done after a successful reset', async () => {
    const onClose = vi.fn();
    vi.mocked(fetchResetPreview).mockResolvedValue(previewResponse());
    vi.mocked(executeReset).mockResolvedValue({
      schema_version: 1,
      home: '/Users/demo',
      purge: false,
      dry_run: false,
      failed: 0,
      rows: [{ kind: 'skill', name: 'review-pr', action: 'removed' }],
    });
    render(<ResetDialog isOpen onClose={onClose} />);
    await waitFor(() => expect(screen.getByText(/will be removed/i)).toBeInTheDocument());

    fireEvent.click(screen.getByRole('button', { name: /continue to confirm/i }));
    fireEvent.click(screen.getByRole('button', { name: DEFAULT_CONFIRM }));
    await waitFor(() => expect(screen.getByRole('alert')).toBeInTheDocument());

    fireEvent.click(screen.getByRole('button', { name: /done/i }));
    expect(reloadSpy).toHaveBeenCalled();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('reloads on Escape after a successful reset instead of stranding stale stores', async () => {
    const onClose = vi.fn();
    vi.mocked(fetchResetPreview).mockResolvedValue(previewResponse());
    vi.mocked(executeReset).mockResolvedValue({
      schema_version: 1,
      home: '/Users/demo',
      purge: false,
      dry_run: false,
      failed: 0,
      rows: [{ kind: 'skill', name: 'review-pr', action: 'removed' }],
    });
    render(<ResetDialog isOpen onClose={onClose} />);
    await waitFor(() => expect(screen.getByText(/will be removed/i)).toBeInTheDocument());

    fireEvent.click(screen.getByRole('button', { name: /continue to confirm/i }));
    fireEvent.click(screen.getByRole('button', { name: DEFAULT_CONFIRM }));
    await waitFor(() => expect(screen.getByRole('button', { name: /done/i })).toBeInTheDocument());
    // The result commit can be visible before Modal rebinds its document
    // listener. Flush that effect, then require Escape to reload.
    await act(async () => {});

    // Every exit from a successful result reloads; Done is not special.
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(reloadSpy).toHaveBeenCalled();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('reloads when the Escape listener bound before the result phase runs', async () => {
    const listeners: EventListener[] = [];
    const orig = document.addEventListener.bind(document);
    const spy = vi.spyOn(document, 'addEventListener').mockImplementation((type, listener, options) => {
      if (type === 'keydown' && typeof listener === 'function') listeners.push(listener);
      orig(type, listener, options);
    });
    try {
      const onClose = vi.fn();
      vi.mocked(fetchResetPreview).mockResolvedValue(previewResponse());
      vi.mocked(executeReset).mockResolvedValue({
        schema_version: 1,
        home: '/Users/demo',
        purge: false,
        dry_run: false,
        failed: 0,
        rows: [{ kind: 'skill', name: 'review-pr', action: 'removed' }],
      });
      render(<ResetDialog isOpen onClose={onClose} />);
      await waitFor(() => expect(screen.getByText(/will be removed/i)).toBeInTheDocument());
      const boundBeforeResult = listeners.slice();

      fireEvent.click(screen.getByRole('button', { name: /continue to confirm/i }));
      fireEvent.click(screen.getByRole('button', { name: DEFAULT_CONFIRM }));
      await waitFor(() => expect(screen.getByRole('button', { name: /done/i })).toBeInTheDocument());

      const event = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true });
      for (const listener of boundBeforeResult) listener(event);
      expect(reloadSpy).toHaveBeenCalled();
      expect(onClose).not.toHaveBeenCalled();
    } finally {
      spy.mockRestore();
    }
  });

  it('ignores Escape while the reset is running', async () => {
    const onClose = vi.fn();
    vi.mocked(fetchResetPreview).mockResolvedValue(previewResponse());
    vi.mocked(executeReset).mockReturnValue(new Promise(() => {}));
    render(<ResetDialog isOpen onClose={onClose} />);
    await waitFor(() => expect(screen.getByText(/will be removed/i)).toBeInTheDocument());

    fireEvent.click(screen.getByRole('button', { name: /continue to confirm/i }));
    fireEvent.click(screen.getByRole('button', { name: DEFAULT_CONFIRM }));
    await waitFor(() => expect(screen.getByText(/resetting/i)).toBeInTheDocument());

    fireEvent.keyDown(document, { key: 'Escape' });
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByText(/resetting/i)).toBeInTheDocument();
  });

  it('disables Continue when the default-tier preview is empty', async () => {
    vi.mocked(fetchResetPreview).mockResolvedValue(previewResponse({ rows: [] }));
    render(<ResetDialog isOpen onClose={() => {}} />);
    await waitFor(() => expect(screen.getByText(/nothing\. this machine has no gridctl-created artifacts/i)).toBeInTheDocument());
    expect(screen.getByRole('button', { name: /continue to confirm/i })).toBeDisabled();
  });

  it('keeps Continue enabled for an empty purge preview (deleting the state dir is still real)', async () => {
    vi.mocked(fetchResetPreview).mockResolvedValue(previewResponse({ rows: [], purge: true }));
    render(<ResetDialog isOpen onClose={() => {}} />);
    await waitFor(() => expect(screen.getByRole('button', { name: /continue to confirm/i })).toBeInTheDocument());

    fireEvent.click(screen.getByRole('radio', { name: /reset and delete/i }));
    await waitFor(() => expect(fetchResetPreview).toHaveBeenCalledWith({ purge: true }));
    expect(screen.getByRole('button', { name: /continue to confirm/i })).toBeEnabled();
  });

  it('surfaces a preview failure instead of a permanently empty dialog', async () => {
    vi.mocked(fetchResetPreview).mockRejectedValue(new Error('reset is only accepted from loopback connections'));
    render(<ResetDialog isOpen onClose={() => {}} />);
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent(/loopback/));
  });
});
