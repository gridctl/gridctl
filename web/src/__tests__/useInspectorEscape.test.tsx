import { describe, it, expect, vi, afterEach } from 'vitest';
import { fireEvent, render, cleanup } from '@testing-library/react';
import { useInspectorEscape } from '../components/library/useInspectorEscape';

function Harness({ active, onEscape }: { active: boolean; onEscape: () => void }) {
  useInspectorEscape(active, onEscape);
  return (
    <div>
      <input aria-label="Search skills" />
      <div role="dialog" aria-label="Drift review">
        <button type="button">Force sync</button>
      </div>
    </div>
  );
}

describe('useInspectorEscape', () => {
  afterEach(() => {
    cleanup();
    document.body.querySelectorAll('[data-test-modal]').forEach((node) => node.remove());
  });

  it('does nothing when inactive', () => {
    const onEscape = vi.fn();
    render(<Harness active={false} onEscape={onEscape} />);
    fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(onEscape).not.toHaveBeenCalled();
  });

  it('closes on Escape from the body', () => {
    const onEscape = vi.fn();
    render(<Harness active onEscape={onEscape} />);
    fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(onEscape).toHaveBeenCalledTimes(1);
  });

  it('ignores Escape from a text input', () => {
    const onEscape = vi.fn();
    const { getByLabelText } = render(<Harness active onEscape={onEscape} />);
    fireEvent.keyDown(getByLabelText('Search skills'), { key: 'Escape' });
    expect(onEscape).not.toHaveBeenCalled();
  });

  it('ignores Escape while a modal is open', () => {
    const onEscape = vi.fn();
    render(<Harness active onEscape={onEscape} />);
    const modal = document.createElement('div');
    modal.setAttribute('aria-modal', 'true');
    modal.setAttribute('data-test-modal', '1');
    document.body.appendChild(modal);
    fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(onEscape).not.toHaveBeenCalled();
  });

  it('ignores Escape from inside a non-modal dialog and still closes from outside it', () => {
    const onEscape = vi.fn();
    const { getByRole } = render(<Harness active onEscape={onEscape} />);
    fireEvent.keyDown(getByRole('button', { name: 'Force sync' }), { key: 'Escape' });
    expect(onEscape).not.toHaveBeenCalled();
    fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(onEscape).toHaveBeenCalledTimes(1);
  });

  it('ignores an Escape an earlier handler already claimed', () => {
    const onEscape = vi.fn();
    render(<Harness active onEscape={onEscape} />);
    const claim = (event: KeyboardEvent) => {
      if (event.key === 'Escape') event.preventDefault();
    };
    window.addEventListener('keydown', claim, { capture: true });
    try {
      fireEvent.keyDown(document.body, { key: 'Escape' });
      expect(onEscape).not.toHaveBeenCalled();
    } finally {
      window.removeEventListener('keydown', claim, { capture: true });
    }
  });
});
