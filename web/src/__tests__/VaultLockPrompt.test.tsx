import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import '@testing-library/jest-dom';
import { VaultLockPrompt } from '../components/vault/VaultLockPrompt';

describe('VaultLockPrompt', () => {
  it('names the passphrase field and toggles its visibility', async () => {
    const onUnlock = vi.fn().mockResolvedValue({ ok: false, error: 'Wrong passphrase' });
    render(<VaultLockPrompt onUnlock={onUnlock} />);

    const input = screen.getByLabelText('Passphrase');
    expect(input).toHaveAttribute('type', 'password');

    fireEvent.click(screen.getByRole('button', { name: 'Show passphrase' }));
    expect(input).toHaveAttribute('type', 'text');
    expect(screen.getByRole('button', { name: 'Hide passphrase' })).toBeInTheDocument();

    fireEvent.change(input, { target: { value: 'secret' } });
    fireEvent.submit(input.closest('form')!);

    expect(await screen.findByRole('alert')).toHaveTextContent('Wrong passphrase');
    expect(input).toHaveAttribute('aria-invalid', 'true');
    const described = document.getElementById(input.getAttribute('aria-describedby') ?? '');
    expect(described).toHaveTextContent('Wrong passphrase');
  });

  it('submits the passphrase exactly as typed and enables a space-only value', async () => {
    const onUnlock = vi.fn().mockResolvedValue({ ok: true });
    render(<VaultLockPrompt onUnlock={onUnlock} />);
    const input = screen.getByLabelText('Passphrase');
    const submit = screen.getByRole('button', { name: /unlock variables/i });
    expect(submit).toBeDisabled();
    fireEvent.change(input, { target: { value: ' ' } });
    expect(submit).toBeEnabled();
    fireEvent.change(input, { target: { value: 'secret ' } });
    fireEvent.submit(input.closest('form')!);
    expect(onUnlock).toHaveBeenCalledWith('secret ');
  });

  it('appends the whitespace hint only for a wrong passphrase with edge space', async () => {
    const wrong = vi.fn().mockResolvedValue({
      ok: false,
      reason: 'wrong-passphrase',
      error: 'Wrong passphrase. The variable store could not be decrypted.',
    });
    const { rerender } = render(<VaultLockPrompt onUnlock={wrong} />);
    const input = screen.getByLabelText('Passphrase');
    fireEvent.change(input, { target: { value: 'secret ' } });
    fireEvent.submit(input.closest('form')!);
    expect(await screen.findByText(/earlier versions of this form removed it/i)).toBeInTheDocument();
    expect(wrong).toHaveBeenCalledTimes(1);

    rerender(<VaultLockPrompt onUnlock={wrong} />);
    const again = screen.getByLabelText('Passphrase');
    fireEvent.change(again, { target: { value: 'secret' } });
    fireEvent.submit(again.closest('form')!);
    expect(await screen.findByText(/^Wrong passphrase\. The variable store could not be decrypted\.$/)).toBeInTheDocument();
    expect(screen.queryByText(/earlier versions of this form removed it/i)).not.toBeInTheDocument();

    const transport = vi.fn().mockResolvedValue({
      ok: false,
      reason: 'error',
      error: 'Unlock failed: gateway is down',
    });
    rerender(<VaultLockPrompt onUnlock={transport} />);
    const padded = screen.getByLabelText('Passphrase');
    fireEvent.change(padded, { target: { value: 'secret ' } });
    fireEvent.submit(padded.closest('form')!);
    expect(await screen.findByText('Unlock failed: gateway is down')).toBeInTheDocument();
    expect(screen.queryByText(/earlier versions of this form removed it/i)).not.toBeInTheDocument();

    const thrown = vi.fn().mockRejectedValue(new Error('could not reach the gateway'));
    rerender(<VaultLockPrompt onUnlock={thrown} />);
    const failing = screen.getByLabelText('Passphrase');
    fireEvent.change(failing, { target: { value: 'secret ' } });
    fireEvent.submit(failing.closest('form')!);
    expect(await screen.findByText('Unlock failed: could not reach the gateway')).toBeInTheDocument();
    expect(screen.queryByText(/earlier versions of this form removed it/i)).not.toBeInTheDocument();
  });
});
