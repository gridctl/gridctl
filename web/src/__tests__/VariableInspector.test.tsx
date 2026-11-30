import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, fireEvent, act, within } from '@testing-library/react';
import '@testing-library/jest-dom';
import { VariableInspector } from '../components/vault/VariableInspector';
import { ToastContainer } from '../components/ui/Toast';
import { HTTPError, type Consumer, type Variable } from '../lib/api';
import { AuthError } from '../lib/gatewayRequest';

const SECRET_VAR: Variable = {
  key: 'API_KEY',
  type: 'string',
  is_secret: true,
};

const PLAIN_VAR: Variable = {
  key: 'IMAGE_TAG',
  type: 'string',
  is_secret: false,
  set: 'dev',
};

const CONSUMERS: Consumer[] = [
  { kind: 'mcp-server', name: 'github', field: 'env.API_KEY' },
  { kind: 'gateway', field: 'auth.token' },
];

function makeProps(overrides: Partial<Parameters<typeof VariableInspector>[0]> = {}) {
  return {
    variable: null as Variable | null,
    consumers: [] as Consumer[],
    allVariables: [SECRET_VAR, PLAIN_VAR],
    usage: { API_KEY: CONSUMERS },
    setNames: ['dev', 'prod'],
    locked: false,
    getValue: vi.fn().mockResolvedValue({ value: 's3cret-value' }),
    onUpdate: vi.fn().mockResolvedValue(undefined),
    onAssignSet: vi.fn(),
    onDelete: vi.fn(),
    onConsumerClick: vi.fn(),
    onClose: vi.fn(),
    ...overrides,
  };
}

// Flush the microtask queue so reveal/copy promise chains settle.
async function flush() {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
  });
}

beforeEach(() => {
  Object.defineProperty(navigator, 'clipboard', {
    value: { writeText: vi.fn().mockResolvedValue(undefined) },
    configurable: true,
  });
});

afterEach(() => {
  vi.useRealTimers();
  // Toasts live in module state. A test that does not mount the container
  // still leaves them for the next render, so clear them here.
  act(() => {
    const view = screen.queryByRole('region', { name: 'Notifications' })
      ? null
      : render(<ToastContainer />);
    screen.queryAllByRole('button', { name: 'Dismiss' }).forEach((button) => {
      fireEvent.click(button);
    });
    view?.unmount();
  });
});

describe('VariableInspector — overview state', () => {
  it('renders the overview with stats when nothing is selected', () => {
    render(<VariableInspector {...makeProps()} />);
    expect(screen.getByText('Variables overview')).toBeInTheDocument();
    // 2 variables, 1 secret, 1 plaintext, 1 unreferenced (IMAGE_TAG).
    expect(screen.getByText('Secrets')).toBeInTheDocument();
    expect(screen.getByText('Unreferenced')).toBeInTheDocument();
    expect(screen.getByText(/drop a \.env or \.json file/i)).toBeInTheDocument();
  });

  it('shows the Unreferenced stat as unknown when usage failed to load', () => {
    render(<VariableInspector {...makeProps({ usageLoaded: false })} />);
    const row = screen.getByText('Unreferenced').closest('div');
    expect(row).toHaveTextContent('—');
  });

  it('notes the locked vault instead of stats', () => {
    render(
      <VariableInspector {...makeProps({ allVariables: null, locked: true })} />,
    );
    expect(screen.getByText(/variable store is locked/i)).toBeInTheDocument();
    expect(screen.queryByText('At a glance')).not.toBeInTheDocument();
  });
});

describe('VariableInspector — usage section', () => {
  it('lists all consumers with the summary line', () => {
    render(
      <VariableInspector
        {...makeProps({ variable: SECRET_VAR, consumers: CONSUMERS })}
      />,
    );
    expect(screen.getByText('Referenced in stack')).toBeInTheDocument();
    expect(screen.getByText(/used by 2 sites/i)).toBeInTheDocument();
    expect(screen.getByText(/github · env\.API_KEY/)).toBeInTheDocument();
    expect(screen.getByText(/gateway · auth\.token/)).toBeInTheDocument();
  });

  it('navigates on consumer click', () => {
    const props = makeProps({ variable: SECRET_VAR, consumers: CONSUMERS });
    render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /go to github/i }));
    expect(props.onConsumerClick).toHaveBeenCalledWith(CONSUMERS[0]);
  });

  it('shows the hedged orphan callout with a delete shortcut', () => {
    const props = makeProps({ variable: SECRET_VAR, consumers: [] });
    render(<VariableInspector {...props} />);
    expect(screen.getByText(/not referenced by/i)).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole('button', { name: /delete this variable/i }),
    );
    expect(props.onDelete).toHaveBeenCalledWith('API_KEY');
  });

  it('shows a set-injection consumer instead of the orphan callout', () => {
    const setConsumer: Consumer = {
      kind: 'secrets-set',
      name: 'dev',
      field: 'secrets.sets',
    };
    render(
      <VariableInspector
        {...makeProps({ variable: SECRET_VAR, consumers: [setConsumer] })}
      />,
    );
    expect(screen.getByText(/set: dev · injected into server env/)).toBeInTheDocument();
    expect(screen.queryByText(/not referenced by/i)).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /delete this variable/i }),
    ).not.toBeInTheDocument();
    // Set injection has no canvas node, so it must not offer Jump to Stack.
    expect(
      screen.queryByRole('button', { name: /jump to stack/i }),
    ).not.toBeInTheDocument();
  });

  it('suppresses the orphan callout when usage is unknown', () => {
    const props = makeProps({
      variable: SECRET_VAR,
      consumers: [],
      usageLoaded: false,
    });
    render(<VariableInspector {...props} />);
    expect(screen.getByText(/usage unknown/i)).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /delete this variable/i }),
    ).not.toBeInTheDocument();
  });
});

describe('VariableInspector — value section', () => {
  it('masks a secret with a fixed-length mask', () => {
    render(<VariableInspector {...makeProps({ variable: SECRET_VAR })} />);
    expect(screen.getByLabelText('Value hidden')).toHaveTextContent(
      '••••••••••',
    );
  });

  it('copies the value without revealing it on screen', async () => {
    const props = makeProps({ variable: SECRET_VAR });
    render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /copy value/i }));
    await flush();
    expect(props.getValue).toHaveBeenCalledWith('API_KEY');
    expect(navigator.clipboard.writeText).toHaveBeenCalledWith('s3cret-value');
    // The mask never leaves the screen.
    expect(screen.getByLabelText('Value hidden')).toBeInTheDocument();
    expect(screen.queryByText('s3cret-value')).not.toBeInTheDocument();
  });

  it('reveals a secret and auto-hides it after 10 seconds', async () => {
    vi.useFakeTimers();
    render(<VariableInspector {...makeProps({ variable: SECRET_VAR })} />);
    fireEvent.click(screen.getByRole('button', { name: /^reveal$/i }));
    await flush();
    expect(screen.getByText('s3cret-value')).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(10_000);
    });
    expect(screen.queryByText('s3cret-value')).not.toBeInTheDocument();
    expect(screen.getByLabelText('Value hidden')).toBeInTheDocument();
  });

  it('drops an in-flight reveal when the selection moves away', async () => {
    let resolveValue: (v: { value: string }) => void = () => {};
    const getValue = vi.fn().mockImplementation(
      () =>
        new Promise<{ value: string }>((res) => {
          resolveValue = res;
        }),
    );
    const props = makeProps({ variable: SECRET_VAR, getValue });
    const { rerender } = render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /^reveal$/i }));

    // Switch away while the fetch is in flight, then let it resolve.
    rerender(<VariableInspector {...props} variable={PLAIN_VAR} />);
    await act(async () => {
      resolveValue({ value: 's3cret-value' });
      await Promise.resolve();
    });

    // Back on the secret: the late resolution must not have unmasked it.
    rerender(<VariableInspector {...props} variable={SECRET_VAR} />);
    expect(screen.queryByText('s3cret-value')).not.toBeInTheDocument();
    expect(screen.getByLabelText('Value hidden')).toBeInTheDocument();
  });

  it('shows a plaintext value without a reveal step', async () => {
    render(
      <VariableInspector
        {...makeProps({
          variable: PLAIN_VAR,
          getValue: vi.fn().mockResolvedValue({ value: 'v1.2.3' }),
        })}
      />,
    );
    await flush();
    expect(screen.getByText('v1.2.3')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /^reveal$/i }),
    ).not.toBeInTheDocument();
  });
});

describe('VariableInspector — edit mode', () => {
  it('saves an edited value through onUpdate and exits edit mode', async () => {
    const props = makeProps({ variable: SECRET_VAR });
    render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    await flush();

    const input = screen.getByPlaceholderText('secret value');
    fireEvent.change(input, { target: { value: 'next-value' } });
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }));
    await flush();

    expect(props.onUpdate).toHaveBeenCalledWith('API_KEY', {
      value: 'next-value',
      type: 'string',
      isSecret: true,
    });
    expect(
      screen.queryByPlaceholderText('secret value'),
    ).not.toBeInTheDocument();
  });

  it('seeds the edit form with the fetched value for an unrevealed secret', async () => {
    const props = makeProps({ variable: SECRET_VAR });
    render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    await flush();

    // The stored value is fetched (never an empty seed) so an untouched save
    // can't silently wipe the secret. The input stays masked (type=password).
    expect(props.getValue).toHaveBeenCalledWith('API_KEY');
    const input = screen.getByPlaceholderText<HTMLInputElement>('secret value');
    expect(input.value).toBe('s3cret-value');
    expect(input.type).toBe('password');
  });

  it('saves an explicit empty string value', async () => {
    const props = makeProps({ variable: SECRET_VAR });
    render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    await flush();

    const input = screen.getByPlaceholderText('secret value');
    fireEvent.change(input, { target: { value: '' } });
    const save = screen.getByRole('button', { name: /^save$/i });
    expect(save).toBeEnabled();
    fireEvent.click(save);
    await flush();

    expect(props.onUpdate).toHaveBeenCalledWith('API_KEY', {
      value: '',
      type: 'string',
      isSecret: true,
    });
  });

  it('saves a changed type and secret flag', async () => {
    const props = makeProps({ variable: SECRET_VAR });
    render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    await flush();

    fireEvent.click(screen.getByRole('radio', { name: /plaintext/i }));
    // Secret → plaintext warns that the value becomes visible.
    expect(
      screen.getByText(/switching to plaintext displays this value/i),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /^save$/i }));
    await flush();

    expect(props.onUpdate).toHaveBeenCalledWith('API_KEY', {
      value: 's3cret-value',
      type: 'string',
      isSecret: false,
    });
  });

  it('validates against the newly selected type', async () => {
    const props = makeProps({ variable: SECRET_VAR });
    render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    await flush();

    // "s3cret-value" is not a number, so switching the type disables Save.
    fireEvent.click(screen.getByRole('radio', { name: /^number$/i }));
    await flush();
    expect(screen.getByRole('button', { name: /^save$/i })).toBeDisabled();
  });

  it('drops an in-flight edit seed when the selection moves away', async () => {
    let resolveValue: (v: { value: string }) => void = () => {};
    const getValue = vi.fn().mockImplementation(
      () =>
        new Promise<{ value: string }>((res) => {
          resolveValue = res;
        }),
    );
    const props = makeProps({ variable: SECRET_VAR, getValue });
    const { rerender } = render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));

    // Switch to another variable while the seed fetch is in flight, then let
    // it resolve. The form must not open under the new variable carrying the
    // old variable's value.
    rerender(<VariableInspector {...props} variable={PLAIN_VAR} />);
    await act(async () => {
      resolveValue({ value: 'crossed-secret' });
      await Promise.resolve();
    });

    expect(
      screen.queryByRole('button', { name: /^save$/i }),
    ).not.toBeInTheDocument();
    expect(screen.queryByDisplayValue('crossed-secret')).not.toBeInTheDocument();
  });

  it('restores the seeded value after a bool type round-trip', async () => {
    const props = makeProps({ variable: SECRET_VAR });
    render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    await flush();

    fireEvent.click(screen.getByRole('radio', { name: /^bool$/i }));
    await flush();
    fireEvent.click(screen.getByRole('radio', { name: /^string$/i }));
    await flush();

    // Round-tripping through bool must not leave a blank the next Save would
    // persist as an empty value.
    const input = screen.getByPlaceholderText<HTMLInputElement>('secret value');
    expect(input.value).toBe('s3cret-value');
  });

  it('cancels editing without saving', async () => {
    const props = makeProps({ variable: SECRET_VAR });
    render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    await flush();
    fireEvent.click(screen.getByRole('button', { name: /^cancel$/i }));
    expect(props.onUpdate).not.toHaveBeenCalled();
    expect(
      screen.queryByPlaceholderText('secret value'),
    ).not.toBeInTheDocument();
  });

  it('cancels editing on Escape without clearing the selection', async () => {
    const props = makeProps({ variable: SECRET_VAR });
    render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    await flush();
    fireEvent.keyDown(screen.getByPlaceholderText('secret value'), {
      key: 'Escape',
    });
    expect(
      screen.queryByPlaceholderText('secret value'),
    ).not.toBeInTheDocument();
    expect(props.onClose).not.toHaveBeenCalled();
    // Still on the detail view, not the overview.
    expect(screen.getByRole('heading', { name: 'API_KEY' })).toBeInTheDocument();
  });
});

describe('VariableInspector — properties and actions', () => {
  it('reassigns the set from the move select', () => {
    const props = makeProps({ variable: PLAIN_VAR });
    render(<VariableInspector {...props} />);
    fireEvent.change(screen.getByLabelText('Move to set'), {
      target: { value: 'prod' },
    });
    expect(props.onAssignSet).toHaveBeenCalledWith('IMAGE_TAG', 'prod');
  });

  it('unassigns from the current set via the Unassigned option', () => {
    const props = makeProps({ variable: PLAIN_VAR });
    render(<VariableInspector {...props} />);
    fireEvent.change(screen.getByLabelText('Move to set'), {
      target: { value: '__unassign__' },
    });
    expect(props.onAssignSet).toHaveBeenCalledWith('IMAGE_TAG', '');
  });

  it('moves an injected variable to another named set without confirming', () => {
    const setConsumer: Consumer = {
      kind: 'secrets-set',
      name: 'dev',
      field: 'secrets.sets',
    };
    const props = makeProps({
      variable: PLAIN_VAR,
      consumers: [setConsumer],
    });
    render(<VariableInspector {...props} />);
    fireEvent.change(screen.getByLabelText('Move to set'), {
      target: { value: 'prod' },
    });
    expect(props.onAssignSet).toHaveBeenCalledWith('IMAGE_TAG', 'prod');
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
  });

  it('confirms before unassigning from a set injected via secrets.sets', async () => {
    const setConsumer: Consumer = {
      kind: 'secrets-set',
      name: 'dev',
      field: 'secrets.sets',
    };
    const props = makeProps({
      variable: PLAIN_VAR,
      consumers: [setConsumer],
      usage: { IMAGE_TAG: [setConsumer] },
    });
    render(<VariableInspector {...props} />);
    fireEvent.change(screen.getByLabelText('Move to set'), {
      target: { value: '__unassign__' },
    });
    // Nothing happens until the dialog is confirmed.
    expect(props.onAssignSet).not.toHaveBeenCalled();
    fireEvent.click(
      await screen.findByRole('button', { name: /remove from set/i }),
    );
    expect(props.onAssignSet).toHaveBeenCalledWith('IMAGE_TAG', '');
  });

  it('offers the move select even when no other sets exist', () => {
    const props = makeProps({ variable: PLAIN_VAR, setNames: ['dev'] });
    render(<VariableInspector {...props} />);
    // PLAIN_VAR is in "dev", the only set — the select still renders so the
    // variable can be unassigned.
    expect(screen.getByLabelText('Move to set')).toBeInTheDocument();
  });

  it('offers no generate action for plaintext variables', async () => {
    render(<VariableInspector {...makeProps({ variable: PLAIN_VAR })} />);
    await flush();
    expect(
      screen.queryByRole('button', { name: /generate new value/i }),
    ).not.toBeInTheDocument();
  });

  async function openGenerate(props: ReturnType<typeof makeProps>) {
    render(
      <>
        <VariableInspector {...props} />
        <ToastContainer />
      </>,
    );
    fireEvent.click(screen.getByRole('button', { name: /generate new value/i }));
    return screen.findByRole('alertdialog', { name: 'Generate new value' });
  }

  it('shows consumers and the provider warning before writing', async () => {
    const onUpdate = vi.fn().mockResolvedValue(undefined);
    const props = makeProps({ variable: SECRET_VAR, consumers: CONSUMERS, onUpdate });
    const dialog = await openGenerate(props);
    const text = dialog.textContent ?? '';
    expect(text.indexOf('24-character')).toBeLessThan(text.indexOf('provider'));
    expect(text.indexOf('provider')).toBeLessThan(text.indexOf('github'));
    expect(
      within(dialog).getByRole('region', { name: 'Sites using this variable' }),
    ).toHaveAttribute('tabindex', '0');
    expect(dialog).toHaveTextContent(/used by 2 sites in the current stack/i);
    expect(dialog).toHaveTextContent(/github · env\.API_KEY/);
    expect(dialog).toHaveTextContent(/gateway · auth\.token/);
    expect(dialog).toHaveTextContent(/until the next apply or reload/i);
    expect(dialog).toHaveTextContent(/will not work with that provider/i);
    expect(onUpdate).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: 'Generate and replace' })).toBeInTheDocument();
  });

  it('says the variable is not referenced when usage loaded with no consumers', async () => {
    const props = makeProps({ variable: SECRET_VAR, consumers: [], usageLoaded: true });
    const dialog = await openGenerate(props);
    expect(dialog).toHaveTextContent(/not referenced in the current stack/i);
    expect(dialog).not.toHaveTextContent(/until the next apply or reload/i);
  });

  it('says usage is unknown when the reference index did not load', async () => {
    const props = makeProps({ variable: SECRET_VAR, consumers: [], usageLoaded: false });
    const dialog = await openGenerate(props);
    expect(dialog).toHaveTextContent(/usage unknown/i);
    expect(dialog).toHaveTextContent(/reference index could not be loaded/i);
    expect(dialog).toHaveTextContent(/may still be in use/i);
  });

  it('keeps the generated value only in the notice and copies it without fetching', async () => {
    const onUpdate = vi.fn().mockResolvedValue(undefined);
    const props = makeProps({ variable: SECRET_VAR, onUpdate });
    const { rerender, unmount } = render(
      <>
        <VariableInspector {...props} />
        <ToastContainer />
      </>,
    );
    fireEvent.click(screen.getByRole('button', { name: /generate new value/i }));
    fireEvent.click(await screen.findByRole('button', { name: 'Generate and replace' }));
    await flush();

    expect(onUpdate).toHaveBeenCalledTimes(1);
    const input = onUpdate.mock.calls[0][1] as { value: string; type: string; isSecret: boolean };
    expect(input.type).toBe('string');
    expect(input.isSecret).toBe(true);
    expect(input.value).toHaveLength(24);
    const notice = screen.getByText('New value generated.').closest('[role="status"]') as HTMLElement;
    expect(notice).toBeInTheDocument();
    expect(screen.getByLabelText('Value hidden')).toBeInTheDocument();
    expect(document.body.textContent).not.toContain(input.value);

    vi.mocked(props.getValue).mockClear();
    vi.mocked(navigator.clipboard.writeText).mockClear();
    fireEvent.click(screen.getByRole('button', { name: 'Copy new value' }));
    await flush();
    expect(navigator.clipboard.writeText).toHaveBeenCalledWith(input.value);
    expect(props.getValue).not.toHaveBeenCalled();
    expect(document.body.textContent).not.toContain(input.value);

    fireEvent.click(within(notice).getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByText('New value generated.')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /generate new value/i }));
    fireEvent.click(await screen.findByRole('button', { name: 'Generate and replace' }));
    await flush();
    expect(screen.getByText('New value generated.')).toBeInTheDocument();
    rerender(
      <>
        <VariableInspector {...props} variable={PLAIN_VAR} />
        <ToastContainer />
      </>,
    );
    expect(screen.queryByText('New value generated.')).not.toBeInTheDocument();
    expect(document.body.textContent).not.toContain(input.value);
    unmount();
    render(<VariableInspector {...props} />);
    expect(screen.queryByText('New value generated.')).not.toBeInTheDocument();
  });

  it('drops the generated value when edit starts', async () => {
    const props = makeProps({ variable: SECRET_VAR });
    render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /generate new value/i }));
    fireEvent.click(await screen.findByRole('button', { name: 'Generate and replace' }));
    await flush();
    expect(screen.getByText('New value generated.')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    await flush();
    expect(screen.queryByText('New value generated.')).not.toBeInTheDocument();
    expect(document.body.textContent).not.toContain(
      (props.onUpdate as ReturnType<typeof vi.fn>).mock.calls[0][1].value,
    );
  });

  it('drops an in-flight generated value when the selection changes', async () => {
    let resolveUpdate: () => void = () => {};
    const onUpdate = vi.fn().mockImplementation(
      () => new Promise<void>((resolve) => {
        resolveUpdate = resolve;
      }),
    );
    const props = makeProps({ variable: SECRET_VAR, onUpdate });
    const { rerender } = render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /generate new value/i }));
    fireEvent.click(await screen.findByRole('button', { name: 'Generate and replace' }));
    rerender(<VariableInspector {...props} variable={PLAIN_VAR} />);
    resolveUpdate();
    await flush();
    expect(screen.queryByText('New value generated.')).not.toBeInTheDocument();
  });

  it('toasts a failed generate from the thrown error and shows no notice', async () => {
    const onUpdate = vi.fn().mockRejectedValue(new Error('store rejected the write'));
    const props = makeProps({ variable: SECRET_VAR, onUpdate });
    render(
      <>
        <VariableInspector {...props} />
        <ToastContainer />
      </>,
    );
    fireEvent.click(screen.getByRole('button', { name: /generate new value/i }));
    fireEvent.click(await screen.findByRole('button', { name: 'Generate and replace' }));
    await flush();
    expect(screen.getByRole('alert')).toHaveTextContent('store rejected the write');
    expect(screen.queryByText('New value generated.')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Copy new value' })).not.toBeInTheDocument();
  });

  it('uses the secret copy toast for a secret and the plain toast for plaintext', async () => {
    const props = makeProps({ variable: PLAIN_VAR });
    const { rerender } = render(
      <>
        <VariableInspector {...props} />
        <ToastContainer />
      </>,
    );
    await flush();
    fireEvent.click(screen.getByRole('button', { name: /copy value/i }));
    await flush();
    expect(screen.getByText('Copied')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Clear clipboard' })).not.toBeInTheDocument();

    rerender(
      <>
        <VariableInspector {...props} variable={SECRET_VAR} />
        <ToastContainer />
      </>,
    );
    fireEvent.click(screen.getByRole('button', { name: /copy value/i }));
    await flush();
    expect(screen.getByRole('button', { name: 'Clear clipboard' })).toBeInTheDocument();
    expect(screen.getByText('Copied')).toBeInTheDocument();
    expect(screen.getByText('Secret copied')).toBeInTheDocument();
  });

  it('re-masks and resets edit state when the selection changes', async () => {
    const props = makeProps({ variable: SECRET_VAR });
    const { rerender } = render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /^reveal$/i }));
    await flush();
    expect(screen.getByText('s3cret-value')).toBeInTheDocument();

    rerender(
      <VariableInspector
        {...props}
        variable={PLAIN_VAR}
        getValue={vi.fn().mockResolvedValue({ value: 'v1.2.3' })}
      />,
    );
    await flush();
    rerender(<VariableInspector {...props} />);
    // Back on the secret: it starts masked again.
    expect(screen.queryByText('s3cret-value')).not.toBeInTheDocument();
    expect(screen.getByLabelText('Value hidden')).toBeInTheDocument();
  });
});

describe('VariableInspector — dirty edit reporting', () => {
  function lastReport(fn: ReturnType<typeof vi.fn>) {
    return fn.mock.calls.at(-1)?.[0];
  }

  async function openEdit() {
    const onEditDirtyChange = vi.fn();
    const props = makeProps({ variable: SECRET_VAR, onEditDirtyChange });
    const view = render(<VariableInspector {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    await flush();
    return { onEditDirtyChange, props, view };
  }

  it('never reports dirty for an edit form opened and left unchanged', async () => {
    const { onEditDirtyChange } = await openEdit();
    expect(onEditDirtyChange).not.toHaveBeenCalledWith(true);
  });

  it('reports a changed value, then clean after Cancel', async () => {
    const { onEditDirtyChange } = await openEdit();
    fireEvent.change(screen.getByPlaceholderText('secret value'), {
      target: { value: 'next-value' },
    });
    expect(lastReport(onEditDirtyChange)).toBe(true);
    fireEvent.click(screen.getByRole('button', { name: /^cancel$/i }));
    expect(lastReport(onEditDirtyChange)).toBe(false);
  });

  it('reports clean after Save', async () => {
    const { onEditDirtyChange } = await openEdit();
    fireEvent.change(screen.getByPlaceholderText('secret value'), {
      target: { value: 'next-value' },
    });
    expect(lastReport(onEditDirtyChange)).toBe(true);
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }));
    await flush();
    expect(lastReport(onEditDirtyChange)).toBe(false);
  });

  it('reports clean when the value is typed back to the seed', async () => {
    const { onEditDirtyChange } = await openEdit();
    const input = screen.getByPlaceholderText('secret value');
    fireEvent.change(input, { target: { value: 'next-value' } });
    expect(lastReport(onEditDirtyChange)).toBe(true);
    fireEvent.change(input, { target: { value: 's3cret-value' } });
    expect(lastReport(onEditDirtyChange)).toBe(false);
  });

  it('reports a changed type alone as dirty', async () => {
    const { onEditDirtyChange } = await openEdit();
    fireEvent.click(screen.getByRole('radio', { name: /^number$/i }));
    expect(lastReport(onEditDirtyChange)).toBe(true);
  });

  it('reports a changed secret flag alone as dirty', async () => {
    const { onEditDirtyChange } = await openEdit();
    fireEvent.click(screen.getByRole('radio', { name: /plaintext/i }));
    expect(lastReport(onEditDirtyChange)).toBe(true);
  });

  it('reports clean on unmount', async () => {
    const { onEditDirtyChange, view } = await openEdit();
    fireEvent.change(screen.getByPlaceholderText('secret value'), {
      target: { value: 'next-value' },
    });
    view.unmount();
    expect(lastReport(onEditDirtyChange)).toBe(false);
  });

  it('warns on reload only while the edit is dirty', async () => {
    await openEdit();
    const before = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(before);
    expect(before.defaultPrevented).toBe(false);
    fireEvent.change(screen.getByPlaceholderText('secret value'), {
      target: { value: 'next-value' },
    });
    const after = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(after);
    expect(after.defaultPrevented).toBe(true);
  });
});

describe('VariableInspector — type selector focus', () => {
  it('keeps arrow focus on the type radio when the value editor remounts', async () => {
    const listVar: Variable = {
      key: 'TAGS',
      type: 'list',
      is_secret: true,
    };
    render(
      <VariableInspector
        {...makeProps({
          variable: listVar,
          allVariables: [listVar],
          getValue: vi.fn().mockResolvedValue({ value: '["a","b"]' }),
        })}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    await flush();
    expect(screen.getByRole('textbox', { name: 'Add list item' })).toHaveFocus();

    const group = screen.getByRole('radiogroup', { name: 'Variable type' });
    const list = within(group).getByRole('radio', { name: 'list' });
    list.focus();
    fireEvent.keyDown(list, { key: 'ArrowRight' });

    const number = within(group).getByRole('radio', { name: 'number' });
    expect(number).toHaveAttribute('aria-checked', 'true');
    expect(number).toHaveFocus();
    // The carried list text is not a number. A blur from the remounted editor
    // would mark it touched and show that error; an arrow must not.
    expect(screen.queryByText(/invalid number/i)).not.toBeInTheDocument();
  });
});

describe('VariableInspector — action errors', () => {
  function renderInspector(
    overrides: Partial<Parameters<typeof VariableInspector>[0]> = {},
  ) {
    const props = makeProps({ variable: SECRET_VAR, ...overrides });
    render(
      <>
        <VariableInspector {...props} />
        <ToastContainer />
      </>,
    );
    return props;
  }

  function alertText() {
    return screen.getByRole('region', { name: 'Notifications' }).textContent ?? '';
  }

  function dismissToasts() {
    const region = screen.getByRole('region', { name: 'Notifications' });
    within(region).queryAllByRole('button', { name: 'Dismiss' }).forEach((button) => {
      fireEvent.click(button);
    });
  }

  it('shows the server message when save and generate fail', async () => {
    const onUpdate = vi
      .fn()
      .mockRejectedValue(new HTTPError(400, 'value is not valid json'));
    renderInspector({ onUpdate });

    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    await flush();
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Update variable failed: value is not valid json',
    );

    dismissToasts();
    fireEvent.click(screen.getByRole('button', { name: /generate new value/i }));
    fireEvent.click(await screen.findByRole('button', { name: 'Generate and replace' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Generate new value failed: value is not valid json',
    );
  });

  it('shows the status hint when reveal, copy, and edit load fail', async () => {
    const getValue = vi
      .fn()
      .mockRejectedValue(new HTTPError(404, 'API error: 404 Not Found'));
    renderInspector({ getValue });

    fireEvent.click(screen.getByRole('button', { name: /^reveal$/i }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Reveal failed');
    expect(alertText()).toContain('404');
    expect(alertText()).toContain('It may have been removed');

    dismissToasts();
    fireEvent.click(screen.getByRole('button', { name: /copy value/i }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Copy value failed');
    expect(alertText()).toContain('404');
    expect(alertText()).toContain('It may have been removed');

    dismissToasts();
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Load value for editing failed');
    expect(alertText()).toContain('404');
    expect(alertText()).toContain('It may have been removed');
  });

  it('describes a clipboard rejection when copying plaintext', async () => {
    const writeText = vi.fn().mockRejectedValue(new DOMException('denied', 'NotAllowedError'));
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    });
    renderInspector({
      variable: PLAIN_VAR,
      getValue: vi.fn().mockResolvedValue({ value: 'plain' }),
    });
    await flush();
    fireEvent.click(screen.getByRole('button', { name: /copy value/i }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Copy value failed: denied');
  });

  it('pauses on an auth error and stays quiet for a cancellation', async () => {
    const getValue = vi.fn().mockRejectedValue(new AuthError());
    renderInspector({ getValue });
    fireEvent.click(screen.getByRole('button', { name: /^reveal$/i }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Reveal paused. Verify your gateway credential to resume.',
    );

    dismissToasts();
    getValue.mockRejectedValueOnce(new DOMException('x', 'AbortError'));
    fireEvent.click(screen.getByRole('button', { name: /copy value/i }));
    await flush();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();

    getValue.mockRejectedValueOnce(new DOMException('x', 'AbortError'));
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    await flush();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('pauses save and generate on an auth error and stays quiet when cancelled', async () => {
    const onUpdate = vi.fn().mockRejectedValue(new AuthError());
    renderInspector({ onUpdate });
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    await flush();
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Update variable paused. Verify your gateway credential to resume.',
    );

    dismissToasts();
    onUpdate.mockRejectedValueOnce(new DOMException('x', 'AbortError'));
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }));
    await flush();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();

    onUpdate.mockRejectedValueOnce(new AuthError());
    fireEvent.click(screen.getByRole('button', { name: /generate new value/i }));
    fireEvent.click(await screen.findByRole('button', { name: 'Generate and replace' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Generate new value paused. Verify your gateway credential to resume.',
    );

    dismissToasts();
    onUpdate.mockRejectedValueOnce(new DOMException('x', 'AbortError'));
    fireEvent.click(screen.getByRole('button', { name: /generate new value/i }));
    fireEvent.click(await screen.findByRole('button', { name: 'Generate and replace' }));
    await flush();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('does not toast an edit load after the selection moves', async () => {
    let rejectValue: (err: unknown) => void = () => {};
    const getValue = vi.fn().mockImplementation(
      () =>
        new Promise<{ value: string }>((_resolve, reject) => {
          rejectValue = reject;
        }),
    );
    const props = makeProps({ variable: SECRET_VAR, getValue });
    const view = render(
      <>
        <VariableInspector {...props} />
        <ToastContainer />
      </>,
    );
    fireEvent.click(screen.getByRole('button', { name: /edit value/i }));
    view.rerender(
      <>
        <VariableInspector {...props} variable={PLAIN_VAR} />
        <ToastContainer />
      </>,
    );
    await act(async () => {
      rejectValue(new HTTPError(404, 'API error: 404 Not Found'));
      await Promise.resolve();
    });
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });
});
