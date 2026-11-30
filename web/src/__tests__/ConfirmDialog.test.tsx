import { describe, it, expect, beforeEach, vi } from 'vitest';
import '@testing-library/jest-dom';
import { useState } from 'react';
import { render, screen, cleanup, fireEvent, act } from '@testing-library/react';
import { ConfirmDialog } from '../components/ui/ConfirmDialog';
import { Modal } from '../components/ui/Modal';

beforeEach(() => {
  cleanup();
  Object.defineProperty(HTMLElement.prototype, 'offsetParent', {
    configurable: true,
    get() {
      return this.parentNode;
    },
  });
});

function nextFrame(): Promise<void> {
  return new Promise((resolve) => requestAnimationFrame(() => resolve()));
}

function Harness({
  onConfirm,
  onClose,
  variant = 'danger',
}: {
  onConfirm?: () => void;
  onClose?: () => void;
  variant?: 'default' | 'danger';
}) {
  const [open, setOpen] = useState(true);
  return (
    <ConfirmDialog
      isOpen={open}
      onClose={() => {
        setOpen(false);
        onClose?.();
      }}
      onConfirm={() => {
        onConfirm?.();
        setOpen(false);
      }}
      title="Delete skill"
      message={
        <p>
          Delete <span data-testid="name">my-skill</span>?
        </p>
      }
      confirmLabel={`Delete "my-skill"`}
      variant={variant}
    />
  );
}

describe('ConfirmDialog', () => {
  it('renders with alertdialog semantics and autofocuses Cancel', async () => {
    render(<Harness />);
    await act(async () => {
      await nextFrame();
    });

    const dialog = screen.getByRole('alertdialog');
    expect(dialog).toHaveAttribute('aria-modal', 'true');
    expect(dialog).toHaveAttribute('aria-labelledby');
    expect(dialog).toHaveAttribute('aria-describedby');
    expect(screen.getByText('Cancel')).toHaveFocus();
  });

  it('closes on Escape', async () => {
    const onClose = vi.fn();
    render(<Harness onClose={onClose} />);
    await act(async () => {
      await nextFrame();
    });

    fireEvent.keyDown(document, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('calls onConfirm when the destructive button is activated', async () => {
    const onConfirm = vi.fn();
    render(<Harness onConfirm={onConfirm} />);
    await act(async () => {
      await nextFrame();
    });

    fireEvent.click(screen.getByText(/Delete "my-skill"/));
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it('renders the destructive label with the echoed name', async () => {
    render(<Harness />);
    await act(async () => {
      await nextFrame();
    });
    expect(screen.getByText(/Delete "my-skill"/)).toBeInTheDocument();
  });

  it('closes only itself when nested in a Modal', () => {
    const modalClose = vi.fn();
    const confirmClose = vi.fn();
    render(
      <Modal isOpen onClose={modalClose} title="Host">
        <ConfirmDialog
          isOpen
          onClose={confirmClose}
          onConfirm={() => {}}
          title="Delete file"
          message="Delete it?"
          confirmLabel="Delete"
        />
      </Modal>,
    );

    fireEvent.keyDown(document, { key: 'Escape' });
    expect(confirmClose).toHaveBeenCalledTimes(1);
    expect(modalClose).not.toHaveBeenCalled();
  });

  it('returns null when closed', () => {
    function ClosedHarness() {
      return (
        <ConfirmDialog
          isOpen={false}
          onClose={() => {}}
          onConfirm={() => {}}
          title="x"
          message="x"
          confirmLabel="x"
        />
      );
    }
    const { container } = render(<ClosedHarness />);
    expect(container.firstChild).toBeNull();
  });

  it('renders cancel and a non-danger confirm as flat shared buttons', () => {
    render(<Harness variant="default" />);
    const cancel = screen.getByRole('button', { name: 'Cancel' });
    const confirm = screen.getByRole('button', { name: 'Delete "my-skill"' });
    expect(cancel).toHaveAttribute('type', 'button');
    expect(confirm).toHaveAttribute('type', 'button');
    expect(cancel).toHaveClass('px-3', 'py-1.5', 'text-xs', 'bg-surface-elevated');
    expect(cancel.className).not.toMatch(/translate-y/);
    expect(confirm).toHaveClass('bg-primary', 'text-background', 'hover:bg-primary-light');
    expect(confirm.className).not.toMatch(/bg-gradient|translate-y/);
  });

  it('fills the danger confirm with the flat danger token', () => {
    render(<Harness />);
    const confirm = screen.getByRole('button', { name: 'Delete "my-skill"' });
    expect(confirm).toHaveClass('bg-danger', 'text-white', 'hover:bg-danger-hover');
    expect(confirm.className).not.toMatch(/\bbg-status-error\b|bg-gradient|bg-danger\/\d+/);
  });
});
