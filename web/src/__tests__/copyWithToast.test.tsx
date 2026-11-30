import { afterEach, describe, expect, it, vi } from 'vitest';
import '@testing-library/jest-dom';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { ToastContainer, copyWithToast } from '../components/ui/Toast';

const { copyTextToClipboard } = vi.hoisted(() => ({
  copyTextToClipboard: vi.fn(),
}));

vi.mock('../lib/clipboard', () => ({
  copyTextToClipboard,
  clearClipboard: vi.fn(),
}));

describe('copyWithToast', () => {
  afterEach(() => {
    screen.queryAllByRole('button', { name: 'Dismiss' }).forEach((button) => {
      fireEvent.click(button);
    });
    cleanup();
    copyTextToClipboard.mockReset();
  });

  it('toasts the label when the helper resolves true', async () => {
    copyTextToClipboard.mockResolvedValue(true);
    render(<ToastContainer />);
    await act(async () => {
      await copyWithToast('abc', 'Trace ID');
    });
    expect(copyTextToClipboard).toHaveBeenCalledWith('abc');
    expect(screen.getByRole('status')).toHaveTextContent('Trace ID copied');
    expect(screen.queryByText('Copy failed')).not.toBeInTheDocument();
  });

  it('toasts Copy failed when the helper resolves false', async () => {
    copyTextToClipboard.mockResolvedValue(false);
    render(<ToastContainer />);
    await act(async () => {
      await copyWithToast('abc', 'Trace ID');
    });
    expect(screen.getByRole('alert')).toHaveTextContent('Copy failed');
    expect(screen.queryByText('Trace ID copied')).not.toBeInTheDocument();
  });

  it('treats a resolved undefined as a failed copy', async () => {
    copyTextToClipboard.mockResolvedValue(undefined);
    render(<ToastContainer />);
    await act(async () => {
      await copyWithToast('abc', 'Message');
    });
    expect(screen.getByRole('alert')).toHaveTextContent('Copy failed');
    expect(screen.queryByText('Message copied')).not.toBeInTheDocument();
  });
});
