import { describe, expect, it, vi } from 'vitest';
import '@testing-library/jest-dom';
import { render, screen, fireEvent } from '@testing-library/react';
import { Switch } from '../components/ui/Switch';
import { Badge } from '../components/ui/Badge';

describe('Switch', () => {
  it('exposes a switch and reports the next value', () => {
    const onChange = vi.fn();
    render(<Switch checked={false} onChange={onChange} label="Library" />);
    const control = screen.getByRole('switch', { name: 'Library' });
    expect(control).toHaveAttribute('aria-checked', 'false');
    fireEvent.click(control);
    expect(onChange).toHaveBeenCalledWith(true);
  });

  it('uses a muted knob when off and a primary knob when on', () => {
    const { rerender } = render(<Switch checked={false} onChange={vi.fn()} label="Library" />);
    const off = screen.getByRole('switch', { name: 'Library' });
    expect(off).toHaveAttribute('aria-checked', 'false');
    expect(off.className).toContain('bg-surface-highlight');
    expect(off.className).toContain('border-border');
    const offKnob = off.querySelector('span');
    expect(offKnob?.className).toContain('bg-text-muted');
    expect(offKnob?.className).not.toContain('bg-primary');

    rerender(<Switch checked onChange={vi.fn()} label="Library" size="sm" />);
    const on = screen.getByRole('switch', { name: 'Library' });
    expect(on).toHaveAttribute('aria-checked', 'true');
    expect(on.className).toContain('bg-primary/30');
    expect(on.className).toContain('border-primary/50');
    expect(on.className).toContain('h-4');
    const onKnob = on.querySelector('span');
    expect(onKnob?.className).toContain('bg-primary');
    expect(onKnob?.className).toContain('h-3');
    expect(onKnob?.className).not.toContain('bg-text-muted');
  });

  it('does not toggle while disabled', () => {
    const onChange = vi.fn();
    render(<Switch checked={false} onChange={onChange} label="Library" disabled />);
    const control = screen.getByRole('switch', { name: 'Library' });
    expect(control).toBeDisabled();
    fireEvent.click(control);
    expect(onChange).not.toHaveBeenCalled();
  });

  it('keeps a reasoned disabled switch focusable and does not toggle it', () => {
    const onChange = vi.fn();
    render(
      <Switch
        checked={false}
        onChange={onChange}
        label="Library"
        disabled
        disabledReason="Client not detected on this machine"
      />,
    );
    const control = screen.getByRole('switch', { name: 'Library' });
    expect(control).toHaveAttribute('aria-disabled', 'true');
    expect(control).not.toHaveAttribute('disabled');
    expect(control).not.toHaveAttribute('title');
    expect(control).toHaveAccessibleDescription('Client not detected on this machine');
    control.focus();
    expect(control).toHaveFocus();
    fireEvent.click(control);
    fireEvent.keyDown(control, { key: 'Enter' });
    fireEvent.click(control);
    expect(onChange).not.toHaveBeenCalled();
  });
});

describe('Badge tones', () => {
  it('renders a dot-free warning pill with the pending token', () => {
    render(<Badge tone="warning">Drifted</Badge>);
    const pill = screen.getByText('Drifted');
    expect(pill.className).toContain('status-pending');
    expect(pill.querySelector('span')).toBeNull();
  });
});
