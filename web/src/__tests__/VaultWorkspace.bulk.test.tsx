import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, fireEvent, act, waitFor, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import '@testing-library/jest-dom';
import { VaultWorkspace } from '../components/workspaces/VaultWorkspace';
import { ToastContainer } from '../components/ui/Toast';
import { useVaultStore } from '../stores/useVaultStore';
import { AuthError, HTTPError, type Variable } from '../lib/api';
import * as api from '../lib/api';
import { downloadTextFile } from '../lib/download';

vi.mock('../lib/api', async () => {
  const actual = await vi.importActual<typeof import('../lib/api')>('../lib/api');
  return {
    ...actual,
    fetchVariables: vi.fn().mockResolvedValue([]),
    fetchVariableSets: vi.fn().mockResolvedValue([]),
    fetchVariableUsage: vi.fn().mockResolvedValue({}),
    fetchVariableDrift: vi.fn().mockResolvedValue([]),
    createVariable: vi.fn().mockResolvedValue(undefined),
    getVariable: vi.fn().mockResolvedValue({ value: '' }),
    updateVariable: vi.fn().mockResolvedValue(undefined),
    deleteVariable: vi.fn().mockResolvedValue(undefined),
    createVariableSet: vi.fn().mockResolvedValue(undefined),
    deleteVariableSet: vi.fn().mockResolvedValue(undefined),
    assignVariableToSet: vi.fn().mockResolvedValue(undefined),
    fetchVariableStoreStatus: vi.fn().mockResolvedValue({ locked: false, encrypted: false }),
    unlockVariableStore: vi.fn().mockResolvedValue({ status: 'unlocked' }),
    lockVariableStore: vi.fn().mockResolvedValue(undefined),
    relockVariableStore: vi.fn().mockResolvedValue({ status: 'locked' }),
    importVariables: vi.fn().mockResolvedValue({ imported: 0 }),
  };
});

vi.mock('../lib/download', async () => {
  const actual = await vi.importActual<typeof import('../lib/download')>('../lib/download');
  return { ...actual, downloadTextFile: vi.fn() };
});

function variable(partial: Partial<Variable> & Pick<Variable, 'key'>): Variable {
  return { type: 'string', is_secret: true, ...partial };
}

function renderAt(entry = '/vault') {
  return render(
    <MemoryRouter initialEntries={[entry]}>
      <VaultWorkspace />
      <ToastContainer />
    </MemoryRouter>,
  );
}

function seed(variables: Variable[], sets: { name: string; count: number }[] = [{ name: 'prod', count: 1 }]) {
  vi.mocked(api.fetchVariableStoreStatus).mockResolvedValue({ locked: false, encrypted: false });
  vi.mocked(api.fetchVariables).mockResolvedValue(variables);
  vi.mocked(api.fetchVariableSets).mockResolvedValue(sets);
  useVaultStore.setState({
    variables,
    sets,
    usage: {},
    usageLoaded: true,
    drift: [],
    recentlyEdited: {},
    loading: false,
    error: null,
    locked: false,
    encrypted: false,
    unlockSource: null,
  });
}

async function check(key: string) {
  fireEvent.click(await screen.findByRole('checkbox', { name: `Select ${key}` }));
}

afterEach(() => {
  act(() => {
    screen.queryAllByRole('button', { name: 'Dismiss' }).forEach((button) => {
      fireEvent.click(button);
    });
  });
});

describe('VaultWorkspace bulk selection', () => {
  const rows = [variable({ key: 'ALPHA' }), variable({ key: 'BETA' }), variable({ key: 'GAMMA' })];

  beforeEach(() => {
    vi.clearAllMocks();
    seed(rows);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue({});
  });

  it('reports the header checkbox state and toggles only shown rows', async () => {
    renderAt();
    const header = await screen.findByRole('checkbox', { name: 'Select all shown variables' });
    expect(header).toHaveAttribute('aria-checked', 'false');
    await check('ALPHA');
    expect(header).toHaveAttribute('aria-checked', 'mixed');
    fireEvent.click(header);
    expect(screen.getByRole('checkbox', { name: 'Clear selection' })).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByRole('checkbox', { name: 'Deselect BETA' })).toBeInTheDocument();

    fireEvent.change(screen.getByRole('textbox', { name: 'Filter variables' }), {
      target: { value: 'ALPHA' },
    });
    const shownHeader = await screen.findByRole('checkbox', { name: 'Clear selection' });
    fireEvent.click(shownHeader);
    fireEvent.click(screen.getByRole('button', { name: 'Clear search' }));
    expect(await screen.findByRole('checkbox', { name: 'Select ALPHA' })).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Deselect BETA' })).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Deselect GAMMA' })).toBeInTheDocument();
  });

  it('keeps a checkbox click from changing the inspector selection', async () => {
    renderAt();
    await check('ALPHA');
    expect(screen.getByText('Variables overview')).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'ALPHA' })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('option', { name: /BETA/ }));
    expect(await screen.findByRole('heading', { name: 'BETA' })).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Deselect ALPHA' })).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Select BETA' })).toBeInTheDocument();
  });

  it('checks a shift range and toggles the selected row with x', async () => {
    renderAt();
    await check('ALPHA');
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select GAMMA' }), { shiftKey: true });
    expect(screen.getByRole('checkbox', { name: 'Deselect BETA' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('option', { name: /ALPHA/ }));
    fireEvent.keyDown(document.body, { key: 'x' });
    expect(screen.getByRole('checkbox', { name: 'Select ALPHA' })).toBeInTheDocument();
    fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(screen.queryByRole('region', { name: 'Bulk actions' })).not.toBeInTheDocument();

    await check('BETA');
    const search = screen.getByRole('textbox', { name: 'Filter variables' });
    search.focus();
    fireEvent.keyDown(search, { key: 'x' });
    fireEvent.keyDown(search, { key: 'Escape' });
    expect(screen.getByRole('checkbox', { name: 'Deselect BETA' })).toBeInTheDocument();
  });

  it('keeps checkboxes outside the listbox and the header visible to assistive tech', async () => {
    renderAt();
    const list = await screen.findByRole('listbox', { name: 'Variables' });
    expect([...list.children].every((child) => child.getAttribute('role') === 'option')).toBe(true);
    expect(within(list).queryByRole('checkbox')).not.toBeInTheDocument();
    const group = screen.getByRole('group', { name: 'Select variables' });
    expect(within(group).getAllByRole('checkbox')).toHaveLength(3);
    const header = screen.getByRole('button', { name: 'Sort by key, ascending' });
    expect(list.contains(header)).toBe(false);
    expect(header.closest('[aria-hidden="true"]')).toBeNull();
  });
});

describe('VaultWorkspace bulk actions', () => {
  const ten = Array.from({ length: 10 }, (_, index) => variable({
    key: `KEY_${String(index).padStart(2, '0')}`,
    set: 'dev',
  }));

  beforeEach(() => {
    vi.clearAllMocks();
    seed(ten, [{ name: 'dev', count: 10 }, { name: 'prod', count: 0 }]);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue({});
  });

  async function settled() {
    await waitFor(() => {
      expect(api.fetchVariables).toHaveBeenCalled();
      expect(useVaultStore.getState().loading).toBe(false);
    });
  }

  async function checkAll() {
    await screen.findByRole('option', { name: /KEY_00/ });
    await settled();
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select all shown variables' }));
  }

  it('moves ten variables with one refresh and clears the checks', async () => {
    renderAt();
    await checkAll();
    const before = vi.mocked(api.fetchVariables).mock.calls.length;
    fireEvent.change(within(screen.getByRole('region', { name: 'Bulk actions' })).getByLabelText('Move to set'), {
      target: { value: 'prod' },
    });
    expect(await screen.findByRole('status')).toHaveTextContent('Moved 10 variables to prod');
    expect(api.assignVariableToSet).toHaveBeenCalledTimes(10);
    expect(api.fetchVariables).toHaveBeenCalledTimes(before + 1);
    expect(api.getVariable).not.toHaveBeenCalled();
    expect(screen.queryByRole('region', { name: 'Bulk actions' })).not.toBeInTheDocument();
  });

  it('confirms delete, lists every key, and sends nothing when cancelled', async () => {
    const usage = {
      KEY_00: [{ kind: 'mcp-server' as const, name: 'github', field: 'env.KEY_00' }],
      KEY_01: [{ kind: 'secrets-set' as const, name: 'dev', field: 'secrets.sets' }],
    };
    vi.mocked(api.fetchVariableUsage).mockResolvedValue(usage);
    useVaultStore.setState({ usage, usageLoaded: true });
    renderAt();
    await check('KEY_00');
    await check('KEY_01');
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete variables' });
    expect(dialog).toHaveTextContent('KEY_00');
    expect(dialog).toHaveTextContent('KEY_01');
    expect(dialog).toHaveTextContent('The active stack uses 2 of the selected variables');
    expect(dialog).toHaveTextContent('Deleting may break those consumers');
    expect(dialog).toHaveTextContent('secrets.sets');
    expect(dialog).toHaveTextContent('This action cannot be undone.');
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(api.deleteVariable).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Delete 2 variables' }));
    await waitFor(() => expect(api.deleteVariable).toHaveBeenCalledTimes(2));
    expect(await screen.findByRole('status')).toHaveTextContent('Deleted 2 variables');
  });

  it('confirms mark plaintext and skips variables already secret when marking secret', async () => {
    const mixed = [
      variable({ key: 'SECRET_ONE', is_secret: true }),
      variable({ key: 'PLAIN_ONE', is_secret: false }),
    ];
    seed(mixed);
    renderAt();
    await check('SECRET_ONE');
    await check('PLAIN_ONE');
    fireEvent.click(screen.getByRole('button', { name: 'Mark plaintext' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Mark as plaintext' });
    expect(dialog).toHaveTextContent('SECRET_ONE');
    expect(dialog).not.toHaveTextContent('PLAIN_ONE');
    expect(dialog).toHaveTextContent(
      'Their values will display in the variable list and can appear in logs.',
    );
    fireEvent.click(within(dialog).getByRole('button', { name: 'Mark 1 plaintext' }));
    await waitFor(() => expect(api.updateVariable).toHaveBeenCalledTimes(1));
    expect(api.updateVariable).toHaveBeenCalledWith('SECRET_ONE', { isSecret: false });

    vi.mocked(api.updateVariable).mockClear();
    await check('PLAIN_ONE');
    fireEvent.click(screen.getByRole('button', { name: 'Mark secret' }));
    expect(screen.queryByRole('alertdialog', { name: 'Mark as plaintext' })).not.toBeInTheDocument();
    await waitFor(() => expect(api.updateVariable).toHaveBeenCalledTimes(1));
    expect(api.updateVariable).toHaveBeenCalledWith('PLAIN_ONE', { isSecret: true });
  });

  it('keeps only the failed key checked when one call fails', async () => {
    const five = ['K1', 'K2', 'K3', 'K4', 'K5'].map((key) => variable({ key, set: 'dev' }));
    seed(five, [{ name: 'dev', count: 5 }, { name: 'prod', count: 0 }]);
    let calls = 0;
    vi.mocked(api.assignVariableToSet).mockImplementation(async () => {
      calls += 1;
      if (calls === 3) throw new HTTPError(400, 'store busy');
    });
    renderAt();
    await screen.findByRole('option', { name: /K1/ });
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select all shown variables' }));
    fireEvent.change(within(screen.getByRole('region', { name: 'Bulk actions' })).getByLabelText('Move to set'), {
      target: { value: 'prod' },
    });
    const toast = await screen.findByRole('alert');
    expect(toast).toHaveTextContent('4 succeeded, 1 failed');
    expect(toast).toHaveTextContent('store busy');
    expect(api.assignVariableToSet).toHaveBeenCalledTimes(5);
    expect(screen.getByRole('checkbox', { name: 'Deselect K3' })).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Select K1' })).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Select K5' })).toBeInTheDocument();
  });

  it('ignores Escape during a bulk run and keeps the failed key checked', async () => {
    const five = ['K1', 'K2', 'K3', 'K4', 'K5'].map((key) => variable({ key, set: 'dev' }));
    seed(five, [{ name: 'dev', count: 5 }, { name: 'prod', count: 0 }]);
    let release: () => void = () => {};
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    let calls = 0;
    vi.mocked(api.assignVariableToSet).mockImplementation(async () => {
      calls += 1;
      if (calls === 1) {
        await gate;
        return;
      }
      if (calls === 2) throw new HTTPError(400, 'store busy');
    });
    renderAt();
    await screen.findByRole('option', { name: /K1/ });
    fireEvent.click(screen.getByRole('option', { name: /K1/ }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select all shown variables' }));
    fireEvent.change(within(screen.getByRole('region', { name: 'Bulk actions' })).getByLabelText('Move to set'), {
      target: { value: 'prod' },
    });
    expect(await screen.findByText('Moving 1 of 5')).toBeInTheDocument();
    const first = screen.getByRole('checkbox', { name: 'Deselect K1' });
    expect(first).toBeDisabled();
    expect(screen.getByRole('checkbox', { name: 'Clear selection' })).toBeDisabled();
    fireEvent.click(first);
    fireEvent.keyDown(document.body, { key: 'x' });
    fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(screen.getByRole('region', { name: 'Bulk actions' })).toHaveTextContent('Moving 1 of 5');
    expect(screen.getByRole('checkbox', { name: 'Deselect K1' })).toBeInTheDocument();
    await act(async () => {
      release();
    });
    const toast = await screen.findByRole('alert');
    expect(toast).toHaveTextContent('4 succeeded, 1 failed');
    expect(toast).toHaveTextContent('store busy');
    expect(screen.getByRole('checkbox', { name: 'Deselect K2' })).toBeEnabled();
    expect(screen.getByRole('checkbox', { name: 'Select K1' })).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Select K5' })).toBeInTheDocument();
  });

  it('stops the batch on status 423 and leaves the rest checked', async () => {
    const five = ['K1', 'K2', 'K3', 'K4', 'K5'].map((key) => variable({ key, set: 'dev' }));
    seed(five, [{ name: 'dev', count: 5 }, { name: 'prod', count: 0 }]);
    let calls = 0;
    vi.mocked(api.assignVariableToSet).mockImplementation(async () => {
      calls += 1;
      if (calls === 2) throw new HTTPError(423, 'locked');
    });
    renderAt();
    await screen.findByRole('option', { name: /K1/ });
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select all shown variables' }));
    fireEvent.change(within(screen.getByRole('region', { name: 'Bulk actions' })).getByLabelText('Move to set'), {
      target: { value: 'prod' },
    });
    expect(await screen.findByRole('alert')).toHaveTextContent('not attempted');
    expect(api.assignVariableToSet).toHaveBeenCalledTimes(2);
    expect(screen.getByRole('checkbox', { name: 'Deselect K2' })).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Deselect K5' })).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Select K1' })).toBeInTheDocument();
  });

  it('stops the batch on AuthError', async () => {
    renderAt();
    await checkAll();
    vi.mocked(api.assignVariableToSet).mockRejectedValueOnce(new AuthError('rejected'));
    fireEvent.change(within(screen.getByRole('region', { name: 'Bulk actions' })).getByLabelText('Move to set'), {
      target: { value: 'prod' },
    });
    expect(await screen.findByRole('alert')).toHaveTextContent('not attempted');
    expect(api.assignVariableToSet).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('checkbox', { name: 'Deselect KEY_09' })).toBeInTheDocument();
  });

  it('sends nothing and names the no-op when every variable is already in the target state', async () => {
    const rows = [variable({ key: 'ONLY', set: 'prod' })];
    seed(rows, [{ name: 'prod', count: 1 }]);
    renderAt();
    await screen.findByRole('option', { name: /ONLY/ });
    await waitFor(() => expect(useVaultStore.getState().loading).toBe(false));
    await check('ONLY');
    const before = vi.mocked(api.fetchVariables).mock.calls.length;
    fireEvent.change(within(screen.getByRole('region', { name: 'Bulk actions' })).getByLabelText('Move to set'), {
      target: { value: 'prod' },
    });
    expect(await screen.findByRole('status')).toHaveTextContent('No changes: ONLY is already in prod');
    expect(api.assignVariableToSet).not.toHaveBeenCalled();
    expect(api.fetchVariables).toHaveBeenCalledTimes(before);
    expect(screen.getByRole('checkbox', { name: 'Deselect ONLY' })).toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
  });
});

describe('VaultWorkspace sort and export', () => {
  const rows = [
    variable({ key: 'NEW', last_rotated: '2026-11-03T00:00:00Z', set: 'dev' }),
    variable({ key: 'OLD', last_rotated: '2020-01-01T00:00:00Z', set: 'prod' }),
    variable({ key: 'NONE' }),
  ];

  beforeEach(() => {
    vi.clearAllMocks();
    seed(rows, [{ name: 'dev', count: 1 }, { name: 'prod', count: 1 }]);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue({
      NEW: [{ kind: 'mcp-server', name: 'github', field: 'env.NEW' }],
    });
    useVaultStore.setState({
      usage: { NEW: [{ kind: 'mcp-server', name: 'github', field: 'env.NEW' }] },
      usageLoaded: true,
    });
  });

  function optionKeys(): string[] {
    return screen.getAllByRole('option').map((option) => option.textContent ?? '');
  }

  it('sorts changed newest first, then oldest first, and restores that from the URL', async () => {
    renderAt();
    fireEvent.click(await screen.findByRole('button', { name: 'Sort by changed' }));
    expect(screen.getByRole('button', { name: 'Sort by changed, newest first' })).toHaveAttribute('aria-pressed', 'true');
    const newest = optionKeys();
    expect(newest[0]).toContain('NEW');
    expect(newest[1]).toContain('OLD');
    expect(newest[2]).toContain('NONE');
    fireEvent.click(screen.getByRole('button', { name: 'Sort by changed, newest first' }));
    const oldest = optionKeys();
    expect(oldest[0]).toContain('OLD');
    expect(oldest[1]).toContain('NEW');
    expect(oldest[2]).toContain('NONE');
  });

  it('restores a changed sort from the URL', async () => {
    renderAt('/vault?sort=changed&dir=desc');
    await screen.findByRole('option', { name: /NEW/ });
    const restored = screen.getAllByRole('option').map((option) => option.textContent ?? '');
    expect(restored[0]).toContain('NEW');
    expect(restored[restored.length - 1]).toContain('NONE');
  });

  it('disables used-by and ignores a used-by URL while usage is unknown', async () => {
    vi.mocked(api.fetchVariableUsage).mockRejectedValue(new Error('no usage'));
    useVaultStore.setState({ usage: {}, usageLoaded: false });
    renderAt('/vault?sort=usedBy&dir=desc');
    const button = await screen.findByRole('button', { name: 'Sort by used by' });
    expect(button).toBeDisabled();
    expect(button).toHaveAttribute('title', 'Usage unavailable');
    const keys = optionKeys();
    expect(keys[0]).toContain('NEW');
    expect(keys[1]).toContain('NONE');
    expect(keys[2]).toContain('OLD');
  });

  it('moves the inspector selection with j in the displayed order', async () => {
    renderAt();
    fireEvent.click(await screen.findByRole('button', { name: 'Sort by changed' }));
    fireEvent.click(screen.getByRole('option', { name: /NEW/ }));
    fireEvent.keyDown(document.body, { key: 'j' });
    expect(await screen.findByRole('option', { name: /OLD/, selected: true })).toBeInTheDocument();
  });

  it('exports checked keys, or the shown rows in display order, without values', async () => {
    vi.mocked(api.getVariable).mockResolvedValue({ ...variable({ key: 'NEW' }), value: 'must-not-export' });
    renderAt();
    fireEvent.click(await screen.findByRole('button', { name: 'Sort by changed' }));
    fireEvent.click(screen.getByRole('button', { name: 'Export' }));
    await waitFor(() => expect(downloadTextFile).toHaveBeenCalled());
    const [body, filename, mime] = vi.mocked(downloadTextFile).mock.calls[0];
    expect(filename).toMatch(/^gridctl-variables-\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}\.json$/);
    expect(mime).toBe('application/json');
    expect(body).not.toContain('must-not-export');
    const parsed = JSON.parse(body) as { variables: { key: string }[] };
    expect(parsed.variables.map((item) => item.key)).toEqual(['NEW', 'OLD', 'NONE']);

    vi.mocked(downloadTextFile).mockClear();
    await check('OLD');
    fireEvent.click(screen.getByRole('button', { name: 'Export 1 selected' }));
    const selected = JSON.parse(vi.mocked(downloadTextFile).mock.calls[0][0]) as {
      count: number;
      variables: { key: string }[];
    };
    expect(selected.count).toBe(1);
    expect(selected.variables.map((item) => item.key)).toEqual(['OLD']);
    expect(await screen.findByText('Exported 1 variable')).toBeInTheDocument();
  });

  it('exports null usage fields when the index is unknown', async () => {
    vi.mocked(api.fetchVariableUsage).mockRejectedValue(new Error('no usage'));
    useVaultStore.setState({ usage: {}, usageLoaded: false });
    renderAt();
    fireEvent.click(await screen.findByRole('button', { name: 'Export' }));
    await waitFor(() => expect(downloadTextFile).toHaveBeenCalled());
    const parsed = JSON.parse(vi.mocked(downloadTextFile).mock.calls[0][0]) as {
      usage_known: boolean;
      variables: { used_by: number | null; consumers: unknown }[];
    };
    expect(parsed.usage_known).toBe(false);
    expect(parsed.variables[0].used_by).toBeNull();
    expect(parsed.variables[0].consumers).toBeNull();
  });
});

describe('VaultWorkspace injected move and lock', () => {
  const injected = variable({ key: 'INJECTED', set: 'prod', is_secret: false });
  const plain = variable({ key: 'OTHER', set: 'dev', is_secret: false });
  const usage = {
    INJECTED: [{ kind: 'secrets-set' as const, name: 'prod', field: 'secrets.sets' }],
  };

  beforeEach(() => {
    vi.clearAllMocks();
    seed([injected, plain], [{ name: 'prod', count: 1 }, { name: 'dev', count: 1 }, { name: 'staging', count: 0 }]);
    vi.mocked(api.fetchVariableUsage).mockResolvedValue(usage);
    useVaultStore.setState({ usage, usageLoaded: true });
    vi.mocked(api.getVariable).mockResolvedValue({
      ...variable({ key: 'INJECTED', is_secret: false }),
      value: 'visible-value',
    });
  });

  async function moveSelected(value: string) {
    await check('INJECTED');
    fireEvent.change(within(screen.getByRole('region', { name: 'Bulk actions' })).getByLabelText('Move to set'), {
      target: { value },
    });
  }

  it('confirms a move out of an injected set for a named set and for Unassigned', async () => {
    renderAt();
    await moveSelected('staging');
    const named = await screen.findByRole('alertdialog', { name: 'Move variables' });
    expect(named).toHaveTextContent('INJECTED');
    expect(named).toHaveTextContent('stops that injection on the next apply or reload');
    fireEvent.click(within(named).getByRole('button', { name: 'Cancel' }));
    expect(api.assignVariableToSet).not.toHaveBeenCalled();

    fireEvent.change(within(screen.getByRole('region', { name: 'Bulk actions' })).getByLabelText('Move to set'), {
      target: { value: '__unassign__' },
    });
    const unassigned = await screen.findByRole('alertdialog', { name: 'Move variables' });
    fireEvent.click(within(unassigned).getByRole('button', { name: 'Move 1 variable' }));
    await waitFor(() => expect(api.assignVariableToSet).toHaveBeenCalledWith('INJECTED', ''));
  });

  it('does not confirm a move that leaves no injected set', async () => {
    renderAt();
    await check('OTHER');
    fireEvent.change(within(screen.getByRole('region', { name: 'Bulk actions' })).getByLabelText('Move to set'), {
      target: { value: 'staging' },
    });
    expect(screen.queryByRole('alertdialog', { name: 'Move variables' })).not.toBeInTheDocument();
    await waitFor(() => expect(api.assignVariableToSet).toHaveBeenCalledWith('OTHER', 'staging'));
  });

  it('clears checks when the store locks', async () => {
    renderAt();
    await check('OTHER');
    expect(screen.getByRole('region', { name: 'Bulk actions' })).toBeInTheDocument();
    vi.mocked(api.fetchVariableStoreStatus).mockResolvedValueOnce({ locked: true, encrypted: true });
    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    expect(await screen.findByPlaceholderText('Enter passphrase')).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Bulk actions' })).not.toBeInTheDocument();
  });

  it('refetches every plaintext value from the header Refresh button', async () => {
    renderAt();
    await screen.findAllByText('visible-value');
    vi.mocked(api.getVariable).mockClear();
    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    await waitFor(() => expect(api.getVariable).toHaveBeenCalledTimes(2));
  });
});
