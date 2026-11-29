import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent, act } from '@testing-library/react';
import '@testing-library/jest-dom';
import { VaultEncryptForm } from '../components/vault/VaultEncryptForm';
import { VaultLockPrompt } from '../components/vault/VaultLockPrompt';

function fillPassphrases(passphrase: string, confirm = passphrase) {
  fireEvent.change(screen.getByPlaceholderText('New passphrase'), {
    target: { value: passphrase },
  });
  fireEvent.change(screen.getByPlaceholderText('Confirm passphrase'), {
    target: { value: confirm },
  });
}

describe('VaultEncryptForm — encrypt mode', () => {
  it('shows first-encrypt copy by default', () => {
    render(<VaultEncryptForm onLock={vi.fn()} onCancel={vi.fn()} />);
    expect(
      screen.getByText(/encrypt the variable store with a passphrase/i),
    ).toBeInTheDocument();
    expect(screen.getByPlaceholderText('New passphrase')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^encrypt$/i })).toBeInTheDocument();
  });

  it('blocks passphrases under 8 characters', () => {
    const onLock = vi.fn();
    render(<VaultEncryptForm onLock={onLock} onCancel={vi.fn()} />);
    fillPassphrases('short');
    expect(
      screen.getByText(/must be at least 8 characters/i),
    ).toBeInTheDocument();
    const submit = screen.getByRole('button', { name: /^encrypt$/i });
    expect(submit).toBeDisabled();
    fireEvent.click(submit);
    expect(onLock).not.toHaveBeenCalled();
  });

  it('nudges toward 12+ characters without blocking', async () => {
    const onLock = vi.fn().mockResolvedValue(undefined);
    render(<VaultEncryptForm onLock={onLock} onCancel={vi.fn()} />);
    fillPassphrases('ninechars');
    expect(screen.getByText(/12\+ characters recommended/i)).toBeInTheDocument();
    const submit = screen.getByRole('button', { name: /^encrypt$/i });
    expect(submit).toBeEnabled();
    await act(async () => {
      fireEvent.click(submit);
    });
    expect(onLock).toHaveBeenCalledWith('ninechars');
  });

  it('submits the passphrase exactly as typed, including a trailing space', async () => {
    const onLock = vi.fn().mockResolvedValue(undefined);
    render(<VaultEncryptForm onLock={onLock} onCancel={vi.fn()} />);
    fillPassphrases('padded-passphrase ');
    expect(
      screen.getByText(/starts or ends with a space, and that space is part of the passphrase/i),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^encrypt$/i })).toBeEnabled();
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /^encrypt$/i }));
    });
    expect(onLock).toHaveBeenCalledWith('padded-passphrase ');
  });

  it('counts a trailing space toward the 8 character minimum', async () => {
    const onLock = vi.fn().mockResolvedValue(undefined);
    render(<VaultEncryptForm onLock={onLock} onCancel={vi.fn()} />);
    fillPassphrases('1234567 ');
    expect(screen.queryByText(/must be at least 8 characters/i)).not.toBeInTheDocument();
    const submit = screen.getByRole('button', { name: /^encrypt$/i });
    expect(submit).toBeEnabled();
    await act(async () => {
      fireEvent.click(submit);
    });
    expect(onLock).toHaveBeenCalledWith('1234567 ');
  });

  it('shows the no-recovery and restart notes before submit and toggles both fields', () => {
    const onCancel = vi.fn();
    render(<VaultEncryptForm onLock={vi.fn()} onCancel={onCancel} />);
    expect(
      screen.getByText(/there is no recovery. if the passphrase is lost/i),
    ).toBeInTheDocument();
    const restart = screen.getByText(/restarted daemon loads it locked/i);
    expect(restart).toHaveTextContent('gridctl var unlock');
    expect(restart).toHaveTextContent('unlock itself at start');
    expect(restart).toHaveTextContent('GRIDCTL_VAULT_PASSPHRASE');
    expect(restart).toHaveTextContent('GRIDCTL_VAULT_PASSPHRASE_FILE');
    const restartText = restart.textContent ?? '';
    expect(restartText.indexOf('gridctl apply')).toBeGreaterThan(restartText.indexOf('at start'));
    expect(restartText).not.toMatch(/unlock a running daemon/i);

    const passphrase = screen.getByLabelText('New passphrase');
    const confirm = screen.getByLabelText('Confirm passphrase');
    const notesId = passphrase.getAttribute('aria-describedby');
    expect(notesId).toBeTruthy();
    expect(document.getElementById(notesId ?? '')).toHaveTextContent('There is no recovery');
    expect(passphrase).toHaveAttribute('type', 'password');
    expect(confirm).toHaveAttribute('type', 'password');

    const show = screen.getByRole('button', { name: 'Show passphrase' });
    expect(show).toHaveAttribute('type', 'button');
    expect(show).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(show);
    expect(passphrase).toHaveAttribute('type', 'text');
    expect(confirm).toHaveAttribute('type', 'text');
    expect(screen.getByRole('button', { name: 'Hide passphrase' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onCancel).toHaveBeenCalled();
    expect(screen.getByLabelText('New passphrase')).toHaveAttribute('type', 'password');
    expect(screen.getByLabelText('Confirm passphrase')).toHaveAttribute('type', 'password');
  });

  it('hides the passphrase again after a successful submit', async () => {
    const onLock = vi.fn().mockResolvedValue(undefined);
    render(<VaultEncryptForm onLock={onLock} onCancel={vi.fn()} />);
    fillPassphrases('long-enough-pass');
    fireEvent.click(screen.getByRole('button', { name: 'Show passphrase' }));
    expect(screen.getByLabelText('New passphrase')).toHaveAttribute('type', 'text');
    expect(screen.getByLabelText('Confirm passphrase')).toHaveAttribute('type', 'text');

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /^encrypt$/i }));
    });

    expect(onLock).toHaveBeenCalledWith('long-enough-pass');
    expect(screen.getByLabelText('New passphrase')).toHaveAttribute('type', 'password');
    expect(screen.getByLabelText('Confirm passphrase')).toHaveAttribute('type', 'password');
    expect(screen.getByRole('button', { name: 'Show passphrase' })).toHaveAttribute(
      'aria-pressed',
      'false',
    );
  });

  it('rejects mismatched passphrases', () => {
    const onLock = vi.fn();
    render(<VaultEncryptForm onLock={onLock} onCancel={vi.fn()} />);
    fillPassphrases('long-enough-pass', 'different-pass');
    fireEvent.click(screen.getByRole('button', { name: /^encrypt$/i }));
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent(/do not match/i);
    expect(screen.getByLabelText('New passphrase')).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByLabelText('Confirm passphrase')).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByLabelText('New passphrase')).toHaveAttribute(
      'aria-describedby',
      expect.stringContaining(alert.id),
    );
    expect(screen.getByLabelText('Confirm passphrase')).toHaveAttribute('aria-describedby', alert.id);
    expect(onLock).not.toHaveBeenCalled();
  });
});

describe('VaultEncryptForm — encrypt only', () => {
  it('has no re-lock copy and always applies the length floor', () => {
    render(<VaultEncryptForm onLock={vi.fn()} onCancel={vi.fn()} />);
    expect(
      screen.queryByText(/lock variables with your passphrase/i),
    ).not.toBeInTheDocument();
    expect(screen.queryByPlaceholderText('Passphrase')).not.toBeInTheDocument();
    fillPassphrases('old');
    expect(screen.getByRole('button', { name: /^encrypt$/i })).toBeDisabled();
  });
});

describe('VaultLockPrompt — unlock errors', () => {
  it('shows the specific error returned by the unlock action', async () => {
    const onUnlock = vi
      .fn()
      .mockResolvedValue({ ok: false, error: 'Unlock failed: gateway is down' });
    render(<VaultLockPrompt onUnlock={onUnlock} />);
    fireEvent.change(screen.getByPlaceholderText('Enter passphrase'), {
      target: { value: 'anything' },
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /unlock variables/i }));
    });
    expect(
      screen.getByText('Unlock failed: gateway is down'),
    ).toBeInTheDocument();
  });

  it('clears the field on success', async () => {
    const onUnlock = vi.fn().mockResolvedValue({ ok: true });
    render(<VaultLockPrompt onUnlock={onUnlock} />);
    const input = screen.getByPlaceholderText<HTMLInputElement>(
      'Enter passphrase',
    );
    fireEvent.change(input, { target: { value: 'correct-pass' } });
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /unlock variables/i }));
    });
    expect(onUnlock).toHaveBeenCalledWith('correct-pass');
    expect(input.value).toBe('');
  });
});
