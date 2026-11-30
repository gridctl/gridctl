import { describe, it, expect, vi } from 'vitest';
import '@testing-library/jest-dom';
import { render, screen, fireEvent } from '@testing-library/react';
import { ZoomControls } from '../components/ui/ZoomControls';

function setup(overrides = {}) {
  const props = {
    fontSize: 13,
    onZoomIn: vi.fn(),
    onZoomOut: vi.fn(),
    onReset: vi.fn(),
    isMin: false,
    isMax: false,
    isDefault: false,
    ...overrides,
  };
  render(<ZoomControls {...props} />);
  return props;
}

describe('ZoomControls', () => {
  it('shows the current font size in px', () => {
    setup({ fontSize: 16 });
    expect(screen.getByText('16px')).toBeInTheDocument();
  });

  it('calls the handlers for decrease, reset, and increase', () => {
    const props = setup();
    fireEvent.click(screen.getByTitle(/decrease font size/i));
    fireEvent.click(screen.getByTitle(/reset font size/i));
    fireEvent.click(screen.getByTitle(/increase font size/i));
    expect(props.onZoomOut).toHaveBeenCalledTimes(1);
    expect(props.onReset).toHaveBeenCalledTimes(1);
    expect(props.onZoomIn).toHaveBeenCalledTimes(1);
  });

  it('disables decrease at min and increase at max', () => {
    setup({ isMin: true, isMax: true });
    expect(screen.getByTitle(/decrease font size/i)).toBeDisabled();
    expect(screen.getByTitle(/increase font size/i)).toBeDisabled();
  });

  it('disables reset when already at the default size', () => {
    setup({ isDefault: true });
    expect(screen.getByTitle(/reset font size/i)).toBeDisabled();
  });

  it('names the reset button and keeps the default readout from reacting to hover', () => {
    setup({ fontSize: 13, isDefault: true });
    const reset = screen.getByRole('button', { name: 'Reset font size, currently 13px' });
    expect(reset).toHaveAttribute('type', 'button');
    expect(reset).toHaveAttribute('title', 'Reset font size');
    expect(reset).toBeDisabled();
    expect(reset).toHaveClass('disabled:opacity-100', 'rounded-none');
    expect(reset.className).toContain('hover:bg-transparent');
    expect(reset.className).not.toContain('hover:bg-surface-highlight');
    expect(reset.className).not.toContain('hover:text-text-primary');
  });

  it('keeps the highlight and pointer on a reset readout that is not the default', () => {
    setup({ fontSize: 13, isDefault: false });
    const reset = screen.getByRole('button', { name: 'Reset font size, currently 13px' });
    expect(reset).toBeEnabled();
    expect(reset.className).toContain('hover:bg-surface-highlight');
    expect(reset.className).toContain('cursor-pointer');
    expect(reset).toHaveClass('rounded-none', 'text-3xs', 'text-primary');
  });

  it('renders decrease and increase as named icon buttons', () => {
    setup();
    const decrease = screen.getByRole('button', { name: 'Decrease font size' });
    const increase = screen.getByRole('button', { name: 'Increase font size' });
    expect(decrease).toHaveAttribute('type', 'button');
    expect(increase).toHaveAttribute('type', 'button');
    expect(decrease).toHaveAttribute('title', 'Decrease font size (Ctrl+Scroll down)');
    expect(increase).toHaveAttribute('title', 'Increase font size (Ctrl+Scroll up)');
    expect(decrease).toHaveClass('size-6', 'rounded-none');
    expect(increase).toHaveClass('size-6', 'rounded-none');
  });

  it('insets keyboard focus so the wrapper does not clip the outline', () => {
    setup();
    for (const name of ['Decrease font size', 'Reset font size, currently 13px', 'Increase font size']) {
      expect(screen.getByRole('button', { name })).toHaveClass('focus-visible:-outline-offset-2');
    }
  });
});
