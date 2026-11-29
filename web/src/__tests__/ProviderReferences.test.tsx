import { describe, it, expect } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import '@testing-library/jest-dom';
import { ProviderReferenceSection } from '../components/vault/ProviderReferences';
import type { SecretReferenceInfo } from '../lib/api';

function ref(status: SecretReferenceInfo['status'], error: string | null = null): SecretReferenceInfo {
  return {
    key: 'secret:op/a/b',
    provider: 'op',
    path: 'a/b',
    consumers: [{ kind: 'mcp-server', name: 'netbox', field: 'env.TOKEN' }],
    status,
    error,
    last_resolved: status === 'resolved' ? '2026-10-19T12:00:00Z' : null,
  };
}

describe('ProviderReferenceSection', () => {
  it.each(['resolved', 'error', 'pending'] as const)('renders a %s chip and no value control', (status) => {
    render(
      <ProviderReferenceSection
        references={[ref(status, status === 'error' ? 'secret op/a/b: provider exited 1' : null)]}
      />,
    );
    expect(screen.getByText(status)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /reveal|copy|edit|delete|mask/i })).toBeNull();
    expect(screen.queryByDisplayValue(/secret/i)).toBeNull();
  });

  it('opens the inspector without a value', () => {
    render(
      <ProviderReferenceSection references={[ref('error', 'secret op/a/b: provider exited 1')]} />,
    );
    fireEvent.click(screen.getByRole('option'));
    expect(screen.getByLabelText('Provider reference inspector')).toHaveTextContent('provider exited 1');
    expect(screen.getByLabelText('Provider reference inspector')).toHaveTextContent('a/b');
    expect(screen.queryByText(/super-secret/)).toBeNull();
  });

  it('shows a formatted last-resolved time after selection', () => {
    render(<ProviderReferenceSection references={[ref('resolved')]} />);
    fireEvent.click(screen.getByRole('option'));
    const time = screen.getByLabelText('Provider reference inspector').querySelector('time');
    expect(time).not.toBeNull();
    expect(time).toHaveAttribute('datetime', '2026-10-19T12:00:00Z');
    expect(time?.textContent).not.toBe('2026-10-19T12:00:00Z');
    expect(time).toHaveAttribute('title', new Date('2026-10-19T12:00:00Z').toLocaleString());
  });

  it('shows a reference error in the row before selection', () => {
    render(
      <ProviderReferenceSection references={[ref('error', 'secret op/a/b: provider exited 1')]} />,
    );
    const option = screen.getByRole('option');
    expect(option).toHaveTextContent(/provider exited 1/);
    expect(option.querySelector('.text-status-error')).toHaveAttribute(
      'title',
      'secret op/a/b: provider exited 1',
    );
    expect(screen.getByText('error')).toBeInTheDocument();
  });

  it('keeps one tab stop and moves selection with arrows, Home, and End', () => {
    const second = ref('pending');
    second.key = 'secret:op/c/d';
    render(<ProviderReferenceSection references={[ref('resolved'), second]} />);
    const [first, next] = screen.getAllByRole('option');
    expect(first).toHaveAttribute('tabindex', '0');
    expect(next).toHaveAttribute('tabindex', '-1');
    expect(screen.getAllByRole('option').filter((option) => option.tabIndex === 0)).toHaveLength(1);

    const seen: string[] = [];
    const listener = (event: KeyboardEvent) => seen.push(event.key);
    document.addEventListener('keydown', listener);

    first.focus();
    fireEvent.keyDown(first, { key: 'ArrowDown' });
    expect(next).toHaveAttribute('aria-selected', 'true');
    expect(next).toHaveFocus();
    expect(seen).not.toContain('ArrowDown');

    fireEvent.keyDown(next, { key: 'ArrowDown' });
    expect(first).toHaveAttribute('aria-selected', 'true');
    expect(first).toHaveFocus();

    fireEvent.keyDown(first, { key: 'ArrowUp' });
    expect(next).toHaveFocus();
    expect(next).toHaveAttribute('aria-selected', 'true');

    fireEvent.keyDown(next, { key: 'Home' });
    expect(first).toHaveFocus();
    expect(first).toHaveAttribute('aria-selected', 'true');

    fireEvent.keyDown(first, { key: 'End' });
    expect(next).toHaveFocus();
    expect(next).toHaveAttribute('aria-selected', 'true');

    fireEvent.keyDown(next, { key: 'j' });
    expect(seen).toContain('j');
    expect(next).toHaveAttribute('aria-selected', 'true');
    document.removeEventListener('keydown', listener);
  });
});
