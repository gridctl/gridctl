import { useState } from 'react';
import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent, within } from '@testing-library/react';
import '@testing-library/jest-dom';
import { VariableTypeSelector } from '../components/vault/VariableTypeSelector';
import type { VariableType } from '../lib/api';

function Stateful({ initial = 'string' as VariableType }) {
  const [value, setValue] = useState(initial);
  return <VariableTypeSelector value={value} onChange={setValue} />;
}

function radios() {
  return within(screen.getByRole('radiogroup', { name: 'Variable type' })).getAllByRole('radio');
}

describe('VariableTypeSelector', () => {
  it('exposes one checked tab stop in a radiogroup', () => {
    render(<VariableTypeSelector value="json" onChange={vi.fn()} />);
    const group = screen.getByRole('radiogroup', { name: 'Variable type' });
    const options = within(group).getAllByRole('radio');
    expect(options.map((option) => option.textContent)).toEqual([
      'string',
      'json',
      'list',
      'number',
      'bool',
    ]);
    expect(within(group).getByRole('radio', { name: 'json' })).toHaveAttribute('aria-checked', 'true');
    expect(within(group).getByRole('radio', { name: 'json' })).toHaveAttribute('tabindex', '0');
    for (const name of ['string', 'list', 'number', 'bool']) {
      const option = within(group).getByRole('radio', { name });
      expect(option).toHaveAttribute('aria-checked', 'false');
      expect(option).toHaveAttribute('tabindex', '-1');
    }
    expect(options.filter((option) => option.tabIndex === 0)).toHaveLength(1);
  });

  it('checks the next type and moves focus without wrapping', () => {
    const onChange = vi.fn();
    const seen: string[] = [];
    const listener = (event: KeyboardEvent) => seen.push(event.key);
    document.addEventListener('keydown', listener);
    render(<VariableTypeSelector value="string" onChange={onChange} />);

    fireEvent.keyDown(screen.getByRole('radio', { name: 'string' }), { key: 'ArrowRight' });
    expect(onChange).toHaveBeenCalledWith('json');
    expect(seen).not.toContain('ArrowRight');

    onChange.mockClear();
    fireEvent.keyDown(screen.getByRole('radio', { name: 'string' }), { key: 'ArrowLeft' });
    expect(onChange).not.toHaveBeenCalled();
    expect(seen).not.toContain('ArrowLeft');

    onChange.mockClear();
    fireEvent.keyDown(screen.getByRole('radio', { name: 'string' }), { key: 'ArrowRight', ctrlKey: true });
    expect(onChange).not.toHaveBeenCalled();
    expect(seen).toContain('ArrowRight');

    fireEvent.keyDown(screen.getByRole('radio', { name: 'string' }), { key: 'Home' });
    expect(seen).toContain('Home');
    document.removeEventListener('keydown', listener);
  });

  it('does not wrap from bool and leaves focus on the checked radio', () => {
    const onChange = vi.fn();
    render(<VariableTypeSelector value="bool" onChange={onChange} />);
    const bool = screen.getByRole('radio', { name: 'bool' });
    bool.focus();
    fireEvent.keyDown(bool, { key: 'ArrowRight' });
    fireEvent.keyDown(bool, { key: 'ArrowDown' });
    expect(onChange).not.toHaveBeenCalled();
    expect(bool).toHaveFocus();
  });

  it('moves focus onto the newly checked radio', () => {
    render(<Stateful />);
    fireEvent.keyDown(screen.getByRole('radio', { name: 'string' }), { key: 'ArrowRight' });
    const json = screen.getByRole('radio', { name: 'json' });
    expect(json).toHaveAttribute('aria-checked', 'true');
    expect(json).toHaveFocus();
    expect(radios().filter((option) => option.tabIndex === 0)).toEqual([json]);
  });
});
