import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent, waitFor, within, act } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import '@testing-library/jest-dom';
import { EnvImportModal } from '../components/vault/EnvImportModal';
import { SECRET_PREVIEW } from '../components/vault/VariableRow';
import { NavigationGuardDialog } from '../components/shell/NavigationGuardDialog';
import { useNavigationGuardStore } from '../stores/useNavigationGuardStore';
import type { ImportVariableInput, Variable } from '../lib/api';

const existing: Variable[] = [
  { key: 'A', type: 'string', is_secret: true },
  { key: 'B', type: 'string', is_secret: true },
];

const text = ['A=1', 'B=2', 'C=3', 'D=4', 'E=5'].join('\n');

function renderModal() {
  const onImport = vi
    .fn<(vars: ImportVariableInput[]) => Promise<{ imported: number }>>()
    .mockResolvedValue({ imported: 0 });
  render(
    <EnvImportModal
      onClose={vi.fn()}
      onImport={onImport}
      existingVariables={existing}
      sets={[]}
      initialText={text}
    />,
  );
  return { onImport };
}

const skip = (key: string) =>
  screen.getByRole('checkbox', { name: `Skip ${key}` }) as HTMLInputElement;
const skipAllConflicts = () =>
  screen.getByRole('checkbox', { name: 'Skip all conflicts' }) as HTMLInputElement;

describe('EnvImportModal — existing keys', () => {
  it('starts conflicting rows skipped and labels the button with new rows only', () => {
    renderModal();
    expect(skip('A')).toBeChecked();
    expect(skip('B')).toBeChecked();
    expect(skip('C')).not.toBeChecked();
    expect(skip('D')).not.toBeChecked();
    expect(skip('E')).not.toBeChecked();
    expect(screen.getAllByText('exists', { selector: 'td span' })).toHaveLength(2);
    expect(screen.queryByText('overwrites', { selector: 'td span' })).toBeNull();
    expect(skipAllConflicts()).toBeChecked();
    expect(
      screen.getByText(
        '2 keys already exist. Skipped rows are not written. Clear Skip on a row to overwrite it.',
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Import 3' })).toBeEnabled();
    expect(screen.queryByText('Rows marked overwrites replace the stored value for that key.')).not.toBeInTheDocument();
  });

  it('imports exactly the new keys by default', async () => {
    const { onImport } = renderModal();
    fireEvent.click(screen.getByRole('button', { name: 'Import 3' }));
    await waitFor(() => expect(onImport).toHaveBeenCalledTimes(1));
    expect(onImport.mock.calls[0][0].map((v) => v.key)).toEqual(['C', 'D', 'E']);
  });

  it('names the overwrites once conflicting rows are un-skipped', () => {
    renderModal();
    fireEvent.click(skip('A'));
    fireEvent.click(skip('B'));
    const chips = screen.getAllByText('overwrites', { selector: 'td span' });
    expect(chips).toHaveLength(2);
    for (const chip of chips) expect(chip).not.toHaveAttribute('title');
    const overwrite = screen.getByText('Rows marked overwrites replace the stored value for that key.');
    expect(overwrite.tagName).toBe('P');
    expect(overwrite.closest('footer')).toBeNull();
    expect(screen.getByRole('button', { name: 'Import 3, overwrite 2' })).toBeInTheDocument();
  });

  it('reads Overwrite N when only conflicting rows are active', () => {
    renderModal();
    fireEvent.click(skip('A'));
    fireEvent.click(skip('B'));
    fireEvent.click(skip('C'));
    fireEvent.click(skip('D'));
    fireEvent.click(skip('E'));
    expect(screen.getByRole('button', { name: 'Overwrite 2' })).toBeInTheDocument();
  });

  it('toggles every conflict with Skip all conflicts', () => {
    renderModal();
    fireEvent.click(skipAllConflicts());
    expect(skip('A')).not.toBeChecked();
    expect(skip('B')).not.toBeChecked();
    expect(skipAllConflicts()).not.toBeChecked();
    expect(screen.getByRole('button', { name: 'Import 3, overwrite 2' })).toBeInTheDocument();

    fireEvent.click(skipAllConflicts());
    expect(skip('A')).toBeChecked();
    expect(skip('B')).toBeChecked();
    expect(screen.getByRole('button', { name: 'Import 3' })).toBeInTheDocument();
  });
});

describe('EnvImportModal — discard confirm', () => {
  function renderPlain(initialText = '') {
    const onClose = vi.fn();
    const onImport = vi
      .fn<(vars: ImportVariableInput[]) => Promise<{ imported: number }>>()
      .mockResolvedValue({ imported: 1 });
    const view = render(
      <EnvImportModal
        onClose={onClose}
        onImport={onImport}
        existingVariables={existing}
        sets={[]}
        initialText={initialText}
      />,
    );
    return { onClose, onImport, view };
  }

  const textarea = () =>
    screen.getByRole('textbox', { name: 'Environment file content' }) as HTMLTextAreaElement;
  const backdrop = (container: HTMLElement) =>
    container.querySelector('.absolute.inset-0') as HTMLElement;

  it('closes a pristine modal on Escape with no confirm', () => {
    const { onClose } = renderPlain();
    fireEvent.keyDown(textarea(), { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('confirms Escape on typed text; Keep editing keeps it and Discard closes', () => {
    const { onClose } = renderPlain();
    fireEvent.change(textarea(), { target: { value: 'NEW=1' } });
    fireEvent.keyDown(textarea(), { key: 'Escape' });
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole('alertdialog', { name: 'Discard import' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Keep editing' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(textarea().value).toBe('NEW=1');
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.keyDown(textarea(), { key: 'Escape' });
    fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('ignores a second dismiss while the confirm is open', () => {
    const { onClose } = renderPlain();
    fireEvent.change(textarea(), { target: { value: 'NEW=1' } });
    fireEvent.keyDown(textarea(), { key: 'Escape' });
    fireEvent.click(screen.getByRole('button', { name: 'Close import' }));
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getAllByRole('alertdialog')).toHaveLength(1);
  });

  it.each([
    ['the backdrop', (c: HTMLElement) => fireEvent.click(backdrop(c))],
    ['the close button', () => fireEvent.click(screen.getByRole('button', { name: 'Close import' }))],
    ['Cancel', () => fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))],
  ])('confirms %s on typed text', (_name, dismiss) => {
    const { onClose, view } = renderPlain();
    fireEvent.change(textarea(), { target: { value: 'NEW=1' } });
    dismiss(view.container);
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole('alertdialog', { name: 'Discard import' })).toBeInTheDocument();
  });

  it('places the confirm inside the modal panel', () => {
    renderPlain();
    fireEvent.change(textarea(), { target: { value: 'NEW=1' } });
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    const panel = screen.getByRole('dialog', { name: 'Import variables' });
    expect(panel).toContainElement(screen.getByRole('alertdialog'));
  });

  it('closes a seeded, untouched modal on Cancel at once', () => {
    const { onClose } = renderPlain('A=1\nB=2');
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('does not count revealing a value as a change', () => {
    const { onClose } = renderPlain('A=1\nB=2');
    fireEvent.click(screen.getAllByRole('button', { name: 'Reveal value' })[0]);
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('counts a skip choice as a change', () => {
    const { onClose } = renderPlain('A=1\nB=2');
    fireEvent.click(skip('A'));
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole('alertdialog', { name: 'Discard import' })).toBeInTheDocument();
  });

  it('counts a set choice as a change', () => {
    const onClose = vi.fn();
    render(
      <EnvImportModal
        onClose={onClose}
        onImport={vi.fn()}
        existingVariables={[]}
        sets={[{ name: 'dev', count: 0 }]}
        initialText="C=3"
      />,
    );
    fireEvent.change(screen.getByRole('combobox', { name: 'Variable set' }), {
      target: { value: 'dev' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole('alertdialog')).toBeInTheDocument();
  });

  it('counts a type choice as a change', () => {
    const { onClose } = renderPlain('C=3');
    fireEvent.click(
      within(screen.getByRole('radiogroup', { name: 'Variable type' })).getByRole('radio', {
        name: 'number',
      }),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole('alertdialog', { name: 'Discard import' })).toBeInTheDocument();
  });

  it('closes at once when dismissed during an in-flight import', async () => {
    const onClose = vi.fn();
    const onImport = vi.fn(() => new Promise<{ imported: number }>(() => {}));
    render(
      <EnvImportModal
        onClose={onClose}
        onImport={onImport}
        existingVariables={[]}
        sets={[]}
        initialText=""
      />,
    );
    fireEvent.change(textarea(), { target: { value: 'C=3' } });
    fireEvent.click(screen.getByRole('button', { name: 'Import 1' }));
    await waitFor(() => expect(onImport).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Close import' }));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('blocks a guarded navigation while dirty; Discard & leave closes, then proceeds', async () => {
    const onClose = vi.fn();
    const proceed = vi.fn();
    render(
      <MemoryRouter>
        <EnvImportModal
          onClose={onClose}
          onImport={vi.fn()}
          existingVariables={[]}
          sets={[]}
          initialText=""
        />
        <NavigationGuardDialog />
      </MemoryRouter>,
    );
    fireEvent.change(textarea(), { target: { value: 'C=3' } });
    act(() => {
      useNavigationGuardStore.getState().guard('/stack', proceed);
    });
    expect(proceed).not.toHaveBeenCalled();
    fireEvent.click(await screen.findByRole('button', { name: 'Discard & leave' }));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(proceed).toHaveBeenCalledTimes(1);
    expect(onClose.mock.invocationCallOrder[0]).toBeLessThan(
      proceed.mock.invocationCallOrder[0],
    );
  });

  it('closes after a successful import with no confirm', async () => {
    const { onClose, onImport } = renderPlain('C=3');
    fireEvent.change(textarea(), { target: { value: 'C=3\nD=4' } });
    fireEvent.click(screen.getByRole('button', { name: 'Import 2' }));
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(onImport).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('warns on reload while dirty and not while pristine', () => {
    renderPlain('A=1');
    const pristine = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(pristine);
    expect(pristine.defaultPrevented).toBe(false);
    fireEvent.change(textarea(), { target: { value: 'A=2' } });
    const dirty = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(dirty);
    expect(dirty.defaultPrevented).toBe(true);
  });
});

function renderImport(initialText: string, existingVariables: Variable[] = []) {
  const onClose = vi.fn();
  const onImport = vi
    .fn<(vars: ImportVariableInput[]) => Promise<{ imported: number }>>()
    .mockResolvedValue({ imported: 1 });
  render(
    <EnvImportModal
      onClose={onClose}
      onImport={onImport}
      existingVariables={existingVariables}
      sets={[]}
      initialText={initialText}
    />,
  );
  return { onClose, onImport };
}

function rowFor(key: string): HTMLElement {
  const row = screen.getByText(key).closest('tr');
  if (!row) throw new Error(`no row for ${key}`);
  return row;
}

function visibility(key: string) {
  return within(within(rowFor(key)).getByRole('radiogroup', { name: `Visibility for ${key}` }));
}

const secretButton = (key: string) =>
  visibility(key).getByRole('radio', { name: 'Secret' });
const plaintextButton = (key: string) =>
  visibility(key).getByRole('radio', { name: 'Plaintext' });

describe('EnvImportModal — row visibility', () => {
  it('starts unmarked rows secret and sends a per-row plaintext choice', async () => {
    const { onImport } = renderImport('LOG_LEVEL=info\nAPI_KEY=sk_live_abc');

    for (const key of ['LOG_LEVEL', 'API_KEY']) {
      expect(within(rowFor(key)).getByRole('radiogroup', { name: `Visibility for ${key}` })).toBeInTheDocument();
      expect(secretButton(key)).toHaveAttribute('aria-checked', 'true');
      expect(plaintextButton(key)).toHaveAttribute('aria-checked', 'false');
    }

    fireEvent.click(plaintextButton('LOG_LEVEL'));
    expect(plaintextButton('LOG_LEVEL')).toHaveAttribute('aria-checked', 'true');
    expect(secretButton('LOG_LEVEL')).toHaveAttribute('aria-checked', 'false');
    expect(secretButton('API_KEY')).toHaveAttribute('aria-checked', 'true');
    // Plaintext must not reveal the value in the preview.
    expect(rowFor('LOG_LEVEL').querySelector('code')).toHaveTextContent(SECRET_PREVIEW);
    expect(rowFor('LOG_LEVEL').textContent).not.toContain('info');

    fireEvent.click(screen.getByRole('button', { name: 'Import 2' }));
    await waitFor(() => expect(onImport).toHaveBeenCalledTimes(1));
    expect(onImport.mock.calls[0][0]).toEqual([
      expect.objectContaining({ key: 'LOG_LEVEL', isSecret: false }),
      expect.objectContaining({ key: 'API_KEY', isSecret: true }),
    ]);
  });

  it('sets every parsed row from the bulk controls and counts non-skipped rows', async () => {
    const { onImport } = renderImport('LOG_LEVEL=info\nAPI_KEY=sk_live_abc');
    const bulk = screen.getByRole('group', { name: 'Set visibility for all rows' });
    const allSecret = within(bulk).getByRole('button', { name: 'All secret' });
    const allPlaintext = within(bulk).getByRole('button', { name: 'All plaintext' });
    expect(allSecret).toBeEnabled();
    expect(allPlaintext).toBeEnabled();
    expect(allSecret.textContent).not.toMatch(/^import/i);
    expect(allPlaintext.textContent).not.toMatch(/^import/i);

    fireEvent.click(allPlaintext);
    expect(plaintextButton('LOG_LEVEL')).toHaveAttribute('aria-checked', 'true');
    expect(plaintextButton('API_KEY')).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByText('0 secret · 2 plaintext')).toBeInTheDocument();

    fireEvent.click(secretButton('API_KEY'));
    expect(secretButton('API_KEY')).toHaveAttribute('aria-checked', 'true');
    expect(plaintextButton('LOG_LEVEL')).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByText('1 secret · 1 plaintext')).toBeInTheDocument();
    expect(allSecret).toBeEnabled();
    expect(allPlaintext).toBeEnabled();

    fireEvent.click(screen.getByRole('button', { name: 'Import 2' }));
    await waitFor(() => expect(onImport).toHaveBeenCalledTimes(1));
    const submitted = onImport.mock.calls[0][0];
    expect(submitted.find((v) => v.key === 'LOG_LEVEL')?.isSecret).toBe(false);
    expect(submitted.find((v) => v.key === 'API_KEY')?.isSecret).toBe(true);
  });

  it('lets All secret win after All plaintext', async () => {
    const { onImport } = renderImport('LOG_LEVEL=info\nAPI_KEY=sk_live_abc');
    const bulk = screen.getByRole('group', { name: 'Set visibility for all rows' });
    fireEvent.click(within(bulk).getByRole('button', { name: 'All plaintext' }));
    fireEvent.click(within(bulk).getByRole('button', { name: 'All secret' }));
    expect(secretButton('LOG_LEVEL')).toHaveAttribute('aria-checked', 'true');
    expect(secretButton('API_KEY')).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByText('2 secret · 0 plaintext')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Import 2' }));
    await waitFor(() => expect(onImport).toHaveBeenCalledTimes(1));
    expect(onImport.mock.calls[0][0].every((v) => v.isSecret)).toBe(true);
  });

  it('omits skipped rows from the visibility count but still sets them', () => {
    renderImport('LOG_LEVEL=info\nAPI_KEY=sk_live_abc', [
      { key: 'LOG_LEVEL', type: 'string', is_secret: true },
    ]);
    expect(screen.getByText('1 secret · 0 plaintext')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'All plaintext' }));
    expect(plaintextButton('LOG_LEVEL')).toHaveAttribute('aria-checked', 'true');
    expect(plaintextButton('API_KEY')).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByText('0 secret · 1 plaintext')).toBeInTheDocument();
  });

  it('hides the bulk controls when the preview has no rows', () => {
    renderImport('');
    expect(screen.queryByRole('group', { name: 'Set visibility for all rows' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'All secret' })).toBeNull();
  });
});

describe('EnvImportModal — source visibility markers', () => {
  it('starts a # @public row as plaintext and an unmarked row as secret', () => {
    renderImport('# @public\nREGION=us-east-1\n\nTOKEN=abc');
    expect(plaintextButton('REGION')).toHaveAttribute('aria-checked', 'true');
    expect(secretButton('REGION')).toHaveAttribute('aria-checked', 'false');
    expect(secretButton('TOKEN')).toHaveAttribute('aria-checked', 'true');
    expect(plaintextButton('TOKEN')).toHaveAttribute('aria-checked', 'false');
    expect(screen.getByText('1 secret · 1 plaintext')).toBeInTheDocument();
  });

  it('starts a JSON row with is_secret false as plaintext', () => {
    renderImport(
      JSON.stringify({
        variables: [
          { key: 'REGION', value: 'us-east-1', is_secret: false },
          { key: 'TOKEN', value: 'abc' },
        ],
      }),
    );
    expect(plaintextButton('REGION')).toHaveAttribute('aria-checked', 'true');
    expect(secretButton('TOKEN')).toHaveAttribute('aria-checked', 'true');
  });
});

describe('EnvImportModal — visibility survives a re-parse', () => {
  it('keeps a per-row choice and defaults a newly appended row to secret', () => {
    renderImport('LOG_LEVEL=info\nAPI_KEY=sk_live_abc');
    fireEvent.click(plaintextButton('LOG_LEVEL'));
    fireEvent.change(screen.getByRole('textbox', { name: 'Environment file content' }), {
      target: { value: 'LOG_LEVEL=info\nAPI_KEY=sk_live_abc\nNEW=1' },
    });
    expect(plaintextButton('LOG_LEVEL')).toHaveAttribute('aria-checked', 'true');
    expect(secretButton('API_KEY')).toHaveAttribute('aria-checked', 'true');
    expect(secretButton('NEW')).toHaveAttribute('aria-checked', 'true');
  });

  it('does not apply a bulk choice to a row added afterward', () => {
    renderImport('LOG_LEVEL=info');
    fireEvent.click(screen.getByRole('button', { name: 'All plaintext' }));
    fireEvent.change(screen.getByRole('textbox', { name: 'Environment file content' }), {
      target: { value: 'LOG_LEVEL=info\nNEW=1' },
    });
    expect(plaintextButton('LOG_LEVEL')).toHaveAttribute('aria-checked', 'true');
    expect(secretButton('NEW')).toHaveAttribute('aria-checked', 'true');
  });
});

describe('EnvImportModal — file picker', () => {
  it('is a native enabled button that opens the hidden file input', () => {
    renderImport('');
    const picker = screen.getByRole('button', { name: /pick a file/i });
    expect(picker.tagName).toBe('BUTTON');
    expect(picker).toBeEnabled();
    expect(picker.tabIndex).toBeGreaterThanOrEqual(0);
    expect(picker.className).not.toMatch(/outline-none|focus-visible:ring-/);
    picker.focus();
    expect(document.activeElement).toBe(picker);

    const input = document.querySelector('input[type="file"]') as HTMLInputElement;
    expect(input).not.toBeNull();
    expect(input.closest('label')).toBeNull();
    expect(input).toHaveAttribute('accept', '.env,.json,text/plain,application/json');
    expect(input).toHaveAttribute('tabindex', '-1');
    expect(input).toHaveAttribute('aria-hidden', 'true');
    expect(input).toHaveClass('hidden');

    const click = vi.spyOn(HTMLInputElement.prototype, 'click').mockImplementation(() => {});
    fireEvent.click(picker);
    expect(click).toHaveBeenCalledTimes(1);
    click.mockRestore();
  });

  it('loads a picked file into the preview', async () => {
    renderImport('');
    const input = document.querySelector('input[type="file"]') as HTMLInputElement;
    const file = { name: 'app.env', type: '', text: () => Promise.resolve('FOO=bar') };
    await act(async () => {
      fireEvent.change(input, { target: { files: [file] } });
    });
    expect(await screen.findByText('FOO')).toBeInTheDocument();
    expect(secretButton('FOO')).toHaveAttribute('aria-checked', 'true');
  });
});

describe('EnvImportModal — fixed mask', () => {
  it('masks every non-empty unrevealed value with the shared constant', () => {
    renderImport(`PIN=123\nLONG=${'x'.repeat(40)}\nEMPTY=`);
    const pin = rowFor('PIN').querySelector('code');
    const long = rowFor('LONG').querySelector('code');
    const empty = rowFor('EMPTY').querySelector('code');
    expect(pin?.textContent).toBe(SECRET_PREVIEW);
    expect(long?.textContent).toBe(SECRET_PREVIEW);
    expect(pin?.textContent).toBe(long?.textContent);
    expect(pin?.textContent).not.toBe('•••');
    expect(long?.textContent).not.toBe('•••');
    expect(empty?.textContent).toBe('');
    expect(within(rowFor('EMPTY')).queryByRole('button', { name: /reveal value/i })).toBeNull();
    expect(within(rowFor('PIN')).getByRole('button', { name: 'Reveal value' })).toBeInTheDocument();
  });

  it('reveals the real value and hides it again', () => {
    renderImport('PIN=123');
    fireEvent.click(within(rowFor('PIN')).getByRole('button', { name: 'Reveal value' }));
    expect(rowFor('PIN').querySelector('code')).toHaveTextContent('123');
    fireEvent.click(within(rowFor('PIN')).getByRole('button', { name: 'Hide value' }));
    expect(rowFor('PIN').querySelector('code')).toHaveTextContent(SECRET_PREVIEW);
  });
});

describe('EnvImportModal — submit error', () => {
  it('announces a rejected import', async () => {
    const onImport = vi.fn().mockRejectedValue(new Error('gateway is down'));
    render(
      <EnvImportModal
        onClose={vi.fn()}
        onImport={onImport}
        existingVariables={[]}
        sets={[]}
        initialText="C=3"
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Import 1' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('gateway is down');
    expect(onImport).toHaveBeenCalledTimes(1);
  });
});
