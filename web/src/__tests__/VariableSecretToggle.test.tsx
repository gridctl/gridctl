import { useState } from 'react';
import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent, within } from '@testing-library/react';
import '@testing-library/jest-dom';
import { VariableSecretToggle } from '../components/vault/VariableSecretToggle';

function Stateful({ initial = true }) {
  const [secret, setSecret] = useState(initial);
  return <VariableSecretToggle isSecret={secret} onChange={setSecret} />;
}

describe('VariableSecretToggle', () => {
  it('exposes the checked visibility as one tab stop', () => {
    render(<VariableSecretToggle isSecret onChange={vi.fn()} />);
    const group = screen.getByRole('radiogroup', { name: 'Variable visibility' });
    const secret = within(group).getByRole('radio', { name: 'Secret' });
    const plaintext = within(group).getByRole('radio', { name: 'Plaintext' });
    expect(secret).toHaveAttribute('aria-checked', 'true');
    expect(secret).toHaveAttribute('tabindex', '0');
    expect(secret).toHaveAttribute('title', 'Secret — redacted in logs');
    expect(plaintext).toHaveAttribute('aria-checked', 'false');
    expect(plaintext).toHaveAttribute('tabindex', '-1');
    expect(plaintext).toHaveAttribute('title', 'Plaintext — visible in logs');
    expect(secret.querySelector('svg')).toHaveAttribute('aria-hidden', 'true');
    expect(plaintext.querySelector('svg')).toHaveAttribute('aria-hidden', 'true');
  });

  it('wraps from Plaintext to Secret and stops the arrow', () => {
    const seen: string[] = [];
    const listener = (event: KeyboardEvent) => seen.push(event.key);
    document.addEventListener('keydown', listener);
    render(<Stateful initial={false} />);

    const plaintext = screen.getByRole('radio', { name: 'Plaintext' });
    expect(plaintext).toHaveAttribute('aria-checked', 'true');
    fireEvent.keyDown(plaintext, { key: 'ArrowRight' });

    const secret = screen.getByRole('radio', { name: 'Secret' });
    expect(secret).toHaveAttribute('aria-checked', 'true');
    expect(secret).toHaveFocus();
    expect(seen).not.toContain('ArrowRight');

    fireEvent.keyDown(secret, { key: 'ArrowLeft', metaKey: true });
    expect(secret).toHaveAttribute('aria-checked', 'true');
    expect(seen).toContain('ArrowLeft');
    document.removeEventListener('keydown', listener);
  });
});
