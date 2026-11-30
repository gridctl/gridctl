import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import '@testing-library/jest-dom';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { Modal } from '../Modal';
import { Tooltip } from '../Tooltip';

function renderTip(content?: React.ReactNode) {
  return render(
    <Tooltip content={content}>
      <button type="button">Go</button>
    </Tooltip>,
  );
}

function focusTrigger(trigger: HTMLElement) {
  act(() => {
    trigger.focus();
    fireEvent.focus(trigger);
  });
}

describe('Tooltip', () => {
  afterEach(() => {
    cleanup();
    vi.useRealTimers();
  });

  it('opens on focus and closes on blur without moving focus', () => {
    renderTip('Reason');
    const trigger = screen.getByRole('button', { name: 'Go' });
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveAttribute('hidden');
    expect(trigger).toHaveAccessibleDescription('Reason');

    focusTrigger(trigger);
    const tip = screen.getByRole('tooltip');
    expect(tip).not.toHaveAttribute('hidden');
    expect(tip).toHaveTextContent('Reason');
    expect(tip.style.top).not.toBe('');
    expect(tip.style.left).not.toBe('');
    expect(trigger).toHaveFocus();

    fireEvent.blur(trigger);
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveAttribute('hidden');
  });

  it('opens on hover after the delay and closes after pointer leave', () => {
    vi.useFakeTimers();
    renderTip('Reason');
    const trigger = screen.getByRole('button', { name: 'Go' });
    fireEvent.mouseEnter(trigger);
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveAttribute('hidden');
    act(() => {
      vi.advanceTimersByTime(299);
    });
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveAttribute('hidden');
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(screen.getByRole('tooltip')).not.toHaveAttribute('hidden');

    // A timer must not close the tooltip while the pointer is still on the trigger.
    act(() => {
      vi.advanceTimersByTime(5000);
    });
    expect(screen.getByRole('tooltip')).not.toHaveAttribute('hidden');

    fireEvent.mouseLeave(trigger);
    act(() => {
      vi.advanceTimersByTime(99);
    });
    expect(screen.getByRole('tooltip')).not.toHaveAttribute('hidden');
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveAttribute('hidden');
  });

  it('stays open when the pointer moves onto the bubble', () => {
    vi.useFakeTimers();
    renderTip('Reason');
    const trigger = screen.getByRole('button', { name: 'Go' });
    fireEvent.mouseEnter(trigger);
    act(() => {
      vi.advanceTimersByTime(300);
    });
    const tip = screen.getByRole('tooltip');
    fireEvent.mouseLeave(trigger);
    fireEvent.mouseEnter(tip);
    act(() => {
      vi.advanceTimersByTime(200);
    });
    expect(tip).not.toHaveAttribute('hidden');

    fireEvent.mouseLeave(tip);
    act(() => {
      vi.advanceTimersByTime(100);
    });
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveAttribute('hidden');
  });

  it('closes on Escape without closing an enclosing modal, and stays closed until re-entry', () => {
    function Harness() {
      const [open, setOpen] = useState(true);
      return (
        <Modal isOpen={open} onClose={() => setOpen(false)} title="Keep me">
          <Tooltip content="Reason">
            <button type="button">Trigger</button>
          </Tooltip>
        </Modal>
      );
    }
    render(<Harness />);
    const trigger = screen.getByRole('button', { name: 'Trigger' });
    focusTrigger(trigger);
    expect(screen.getByRole('tooltip')).toBeInTheDocument();

    fireEvent.keyDown(trigger, { key: 'Escape' });
    expect(screen.getByRole('dialog', { name: 'Keep me' })).toBeInTheDocument();
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveAttribute('hidden');
    expect(trigger).toHaveFocus();

    // Still focused, so it must not reopen until focus leaves and returns.
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveAttribute('hidden');
    fireEvent.blur(trigger);
    fireEvent.focus(trigger);
    expect(screen.getByRole('tooltip')).not.toHaveAttribute('hidden');
  });

  it('does not swallow Escape while the tooltip is closed', () => {
    function Harness() {
      const [open, setOpen] = useState(true);
      return (
        <Modal isOpen={open} onClose={() => setOpen(false)} title="Keep me">
          <Tooltip content="Reason">
            <button type="button">Trigger</button>
          </Tooltip>
        </Modal>
      );
    }
    render(<Harness />);
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByRole('dialog', { name: 'Keep me' })).not.toBeInTheDocument();
  });

  it('closes on scroll and on window resize', () => {
    renderTip('Reason');
    const trigger = screen.getByRole('button', { name: 'Go' });
    focusTrigger(trigger);
    expect(screen.getByRole('tooltip')).not.toHaveAttribute('hidden');
    fireEvent.scroll(document);
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveAttribute('hidden');

    focusTrigger(trigger);
    fireEvent.resize(window);
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveAttribute('hidden');
  });

  it('preserves an existing description and the child handlers', () => {
    const onFocus = vi.fn();
    const onMouseEnter = vi.fn();
    render(
      <>
        <span id="extra">Extra</span>
        <Tooltip content="Reason">
          <button type="button" aria-describedby="extra" onFocus={onFocus} onMouseEnter={onMouseEnter}>
            Go
          </button>
        </Tooltip>
      </>,
    );
    const trigger = screen.getByRole('button', { name: 'Go' });
    const describedBy = trigger.getAttribute('aria-describedby') ?? '';
    expect(describedBy.split(' ')).toContain('extra');
    expect(describedBy.split(' ').length).toBeGreaterThan(1);
    expect(trigger).toHaveAccessibleDescription('Extra Reason');

    focusTrigger(trigger);
    expect(onFocus).toHaveBeenCalled();
    fireEvent.mouseEnter(trigger);
    expect(onMouseEnter).toHaveBeenCalledTimes(1);
  });

  it.each([null, undefined, false, ''])('renders empty content (%s) with no tooltip and no added attributes', (content) => {
    renderTip(content);
    const trigger = screen.getByRole('button', { name: 'Go' });
    expect(screen.queryByRole('tooltip', { hidden: true })).not.toBeInTheDocument();
    expect(trigger).not.toHaveAttribute('aria-describedby');
    expect(trigger).not.toHaveAttribute('aria-describedby', '');
  });

  it('stays closed after Escape until the pointer leaves and returns', () => {
    vi.useFakeTimers();
    renderTip('Reason');
    const trigger = screen.getByRole('button', { name: 'Go' });
    fireEvent.mouseEnter(trigger);
    act(() => {
      vi.advanceTimersByTime(300);
    });
    fireEvent.keyDown(trigger, { key: 'Escape' });
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveAttribute('hidden');
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveAttribute('hidden');

    fireEvent.mouseLeave(trigger);
    fireEvent.mouseEnter(trigger);
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(screen.getByRole('tooltip')).not.toHaveAttribute('hidden');
  });

  it('closes on pointer leave after content was empty while the trigger was focused', () => {
    vi.useFakeTimers();
    const view = renderTip('Reason');
    focusTrigger(screen.getByRole('button', { name: 'Go' }));
    expect(screen.getByRole('tooltip')).not.toHaveAttribute('hidden');

    view.rerender(
      <Tooltip content={null}>
        <button type="button">Go</button>
      </Tooltip>,
    );
    expect(screen.queryByRole('tooltip', { hidden: true })).not.toBeInTheDocument();
    fireEvent.blur(screen.getByRole('button', { name: 'Go' }));

    view.rerender(
      <Tooltip content="Reason">
        <button type="button">Go</button>
      </Tooltip>,
    );
    const restored = screen.getByRole('button', { name: 'Go' });
    fireEvent.mouseEnter(restored);
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(screen.getByRole('tooltip')).not.toHaveAttribute('hidden');
    fireEvent.mouseLeave(restored);
    act(() => {
      vi.advanceTimersByTime(100);
    });
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveAttribute('hidden');
  });
});
