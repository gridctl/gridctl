import { describe, expect, it, vi } from 'vitest';
import '@testing-library/jest-dom';
import { fireEvent, render, screen } from '@testing-library/react';
import { ClientBadgeList, ConnectionsRail } from '../components/connections/ConnectionsRail';
import type { ClientStatus } from '../types';

const drifted: ClientStatus = {
  name: 'Claude',
  slug: 'claude',
  detected: true,
  linked: true,
  transport: 'http',
  drifted: true,
};

describe('ConnectionsRail badges', () => {
  it('renders Drifted with the pending status token', () => {
    render(<ClientBadgeList client={drifted} />);
    expect(screen.getByText('Drifted').className).toContain('status-pending');
  });

  it('renders a pending link without the drifted status token', () => {
    const detected: ClientStatus = {
      name: 'Grok Build',
      slug: 'grok',
      detected: true,
      linked: false,
      transport: 'http',
    };
    render(<ClientBadgeList client={detected} pending="link" />);
    const badge = screen.getByText('Pending link');
    expect(badge.className).not.toContain('status-pending');
    expect(badge.className).toContain('border-dashed');
    expect(badge.className).toContain('border-primary/60');
  });
});

describe('ConnectionsRail connect toggle', () => {
  it('does not select the row when the toggle is clicked', () => {
    const onSelect = vi.fn();
    const onToggle = vi.fn();
    const client: ClientStatus = {
      name: 'Claude',
      slug: 'claude',
      detected: true,
      linked: false,
      transport: 'http',
    };
    render(
      <ConnectionsRail
        leading={[client]}
        undetected={[]}
        undetectedOpen={false}
        onToggleUndetected={() => {}}
        totalCount={1}
        activeSlug={null}
        onSelect={onSelect}
        healthOf={() => ({ attention: false, reasons: [] })}
        hasLiveActivity={() => false}
        desiredOf={() => false}
        onToggle={onToggle}
        attentionOnly={false}
        onToggleAttention={() => {}}
      />,
    );

    fireEvent.click(screen.getByRole('switch', { name: 'Link Claude' }));

    expect(onToggle).toHaveBeenCalledTimes(1);
    expect(onSelect).not.toHaveBeenCalled();
  });

  it('leaves Enter and Space on the toggle to the toggle', () => {
    const onSelect = vi.fn();
    const client: ClientStatus = {
      name: 'Claude',
      slug: 'claude',
      detected: true,
      linked: false,
      transport: 'http',
    };
    render(
      <ConnectionsRail
        leading={[client]}
        undetected={[]}
        undetectedOpen={false}
        onToggleUndetected={() => {}}
        totalCount={1}
        activeSlug={null}
        onSelect={onSelect}
        healthOf={() => ({ attention: false, reasons: [] })}
        hasLiveActivity={() => false}
        desiredOf={() => false}
        onToggle={() => {}}
        attentionOnly={false}
        onToggleAttention={() => {}}
      />,
    );

    const toggle = screen.getByRole('switch', { name: 'Link Claude' });
    toggle.focus();
    expect(fireEvent.keyDown(toggle, { key: 'Enter' })).toBe(true);
    expect(fireEvent.keyDown(toggle, { key: ' ' })).toBe(true);
    expect(onSelect).not.toHaveBeenCalled();

    const row = screen.getByRole('button', { name: 'Inspect Claude' });
    expect(fireEvent.keyDown(row, { key: 'Enter' })).toBe(false);
    expect(onSelect).toHaveBeenCalledWith('claude');
  });
});
