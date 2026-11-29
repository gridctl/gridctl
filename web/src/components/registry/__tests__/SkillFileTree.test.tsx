import { describe, it, expect, beforeEach, vi } from 'vitest';
import '@testing-library/jest-dom';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { SkillFileTree } from '../SkillFileTree';
import { showToast } from '../../ui/Toast';
import { sortSkillFiles } from '../../../lib/skillFiles';
import { deleteSkillFile, fetchSkillFile, fetchSkillFiles, writeSkillFile } from '../../../lib/api';
import type { SkillFile } from '../../../types';

vi.mock('../../ui/Toast', () => ({
  showToast: vi.fn(),
  ToastContainer: () => null,
}));

vi.mock('../../../lib/api', async () => ({
  ...(await vi.importActual<typeof import('../../../lib/api')>('../../../lib/api')),
  fetchSkillFiles: vi.fn(),
  fetchSkillFile: vi.fn(),
  writeSkillFile: vi.fn(),
  deleteSkillFile: vi.fn(),
}));

// Deliberately returned out of every useful order: fetch order is the backend
// walk, which is what the tree used to render verbatim.
const FILES: SkillFile[] = [
  { path: 'scripts/zebra.sh', size: 120, isDir: false },
  { path: 'scripts/alpha.sh', size: 9000, isDir: false },
  { path: 'scripts/middle.sh', size: 4000, isDir: false },
];

function fileNames(): string[] {
  return screen
    .getAllByRole('button')
    .map((b) => b.textContent ?? '')
    .filter((t) => t.endsWith('.sh'));
}

describe('sortSkillFiles', () => {
  it('orders by basename for the name axis', () => {
    expect(sortSkillFiles(FILES, 'name').map((f) => f.path)).toEqual([
      'scripts/alpha.sh',
      'scripts/middle.sh',
      'scripts/zebra.sh',
    ]);
  });

  it('orders largest first for the size axis', () => {
    expect(sortSkillFiles(FILES, 'size').map((f) => f.path)).toEqual([
      'scripts/alpha.sh',
      'scripts/middle.sh',
      'scripts/zebra.sh',
    ]);
  });

  it('breaks size ties by path so equal sizes stay stable', () => {
    const tied: SkillFile[] = [
      { path: 'scripts/b.sh', size: 10, isDir: false },
      { path: 'scripts/a.sh', size: 10, isDir: false },
    ];
    expect(sortSkillFiles(tied, 'size').map((f) => f.path)).toEqual(['scripts/a.sh', 'scripts/b.sh']);
  });

  it('orders by full path for the path axis', () => {
    const nested: SkillFile[] = [
      { path: 'references/b/one.md', size: 1, isDir: false },
      { path: 'references/a/one.md', size: 1, isDir: false },
    ];
    expect(sortSkillFiles(nested, 'path').map((f) => f.path)).toEqual([
      'references/a/one.md',
      'references/b/one.md',
    ]);
  });

  it('does not mutate its input', () => {
    const input = [...FILES];
    sortSkillFiles(input, 'size');
    expect(input.map((f) => f.path)).toEqual(FILES.map((f) => f.path));
  });
});

describe('SkillFileTree', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(fetchSkillFiles).mockResolvedValue(FILES);
  });

  it('offers a sort control and defaults to name order', async () => {
    render(<SkillFileTree skillName="docx" readOnly />);
    expect(await screen.findByRole('group', { name: 'Sort files by' })).toBeInTheDocument();
    await waitFor(() => expect(fileNames()).toEqual(['alpha.sh', 'middle.sh', 'zebra.sh']));
  });

  it('marks the selected axis as pressed', async () => {
    render(<SkillFileTree skillName="docx" readOnly />);
    await screen.findByRole('group', { name: 'Sort files by' });

    expect(screen.getByRole('button', { name: 'Name' })).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(screen.getByRole('button', { name: 'Size' }));
    expect(screen.getByRole('button', { name: 'Size' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: 'Name' })).toHaveAttribute('aria-pressed', 'false');
  });

  it('puts the largest file first once size is selected', async () => {
    vi.mocked(fetchSkillFiles).mockResolvedValue([
      { path: 'scripts/aaa.sh', size: 1, isDir: false },
      { path: 'scripts/zzz.sh', size: 999, isDir: false },
    ]);
    render(<SkillFileTree skillName="docx" readOnly />);
    await waitFor(() => expect(fileNames()).toEqual(['aaa.sh', 'zzz.sh']));

    fireEvent.click(screen.getByRole('button', { name: 'Size' }));
    await waitFor(() => expect(fileNames()).toEqual(['zzz.sh', 'aaa.sh']));
  });

  it('omits the sort control when there is nothing to reorder', async () => {
    vi.mocked(fetchSkillFiles).mockResolvedValue([{ path: 'scripts/only.sh', size: 1, isDir: false }]);
    render(<SkillFileTree skillName="docx" readOnly />);
    await screen.findByText('only.sh');
    expect(screen.queryByRole('group', { name: 'Sort files by' })).not.toBeInTheDocument();
  });

  it('confirms before deleting a file', async () => {
    vi.mocked(deleteSkillFile).mockResolvedValue(undefined);
    render(<SkillFileTree skillName="docx" />);
    const trigger = await screen.findByRole('button', { name: 'Delete file scripts/alpha.sh' });
    fireEvent.click(trigger);
    expect(deleteSkillFile).not.toHaveBeenCalled();
    expect(screen.getByRole('alertdialog')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(deleteSkillFile).not.toHaveBeenCalled();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Delete file scripts/alpha.sh' }));
    fireEvent.click(screen.getByRole('button', { name: 'Delete "alpha.sh"' }));
    await waitFor(() => expect(deleteSkillFile).toHaveBeenCalledWith('docx', 'scripts/alpha.sh'));
  });

  it('renders the empty state when a skill has no supporting files', async () => {
    vi.mocked(fetchSkillFiles).mockResolvedValue([]);
    render(<SkillFileTree skillName="docx" readOnly />);
    expect(await screen.findByText('No supporting files')).toBeInTheDocument();
  });

  it('shows a failure notice with Retry instead of the empty copy when the fetch fails', async () => {
    vi.mocked(fetchSkillFiles).mockRejectedValueOnce(new Error('offline'));
    render(<SkillFileTree skillName="docx" readOnly />);
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Load files failed: offline.');
    expect(screen.queryByText('No supporting files')).not.toBeInTheDocument();
    expect(showToast).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(fileNames()).toEqual(['alpha.sh', 'middle.sh', 'zebra.sh']));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('shows the loading line while a Retry is in flight', async () => {
    vi.mocked(fetchSkillFiles).mockRejectedValueOnce(new Error('offline'));
    render(<SkillFileTree skillName="docx" readOnly />);
    await screen.findByRole('alert');

    vi.mocked(fetchSkillFiles).mockReturnValueOnce(new Promise(() => {}));
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(screen.getByText('Loading files...')).toBeInTheDocument();
    expect(screen.queryByText('No supporting files')).not.toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('clears a failure when the skill changes', async () => {
    vi.mocked(fetchSkillFiles).mockRejectedValueOnce(new Error('offline'));
    const { rerender } = render(<SkillFileTree skillName="docx" readOnly />);
    await screen.findByRole('alert');

    rerender(<SkillFileTree skillName="pdf" readOnly />);
    await waitFor(() => expect(fileNames()).toEqual(['alpha.sh', 'middle.sh', 'zebra.sh']));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(fetchSkillFiles).toHaveBeenLastCalledWith('pdf');
  });

  it('stays on the loading line for a cancelled fetch', async () => {
    const aborted = Promise.reject(new DOMException('aborted', 'AbortError'));
    aborted.catch(() => {});
    vi.mocked(fetchSkillFiles).mockReturnValueOnce(aborted);
    render(<SkillFileTree skillName="docx" readOnly />);
    await waitFor(() => expect(fetchSkillFiles).toHaveBeenCalledWith('docx'));
    await Promise.resolve();
    await Promise.resolve();
    expect(screen.getByText('Loading files...')).toBeInTheDocument();
    expect(screen.queryByText('No supporting files')).not.toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(showToast).not.toHaveBeenCalled();
  });

  it('clears a failure once creating a file reloads the list', async () => {
    vi.mocked(writeSkillFile).mockResolvedValue(undefined);
    vi.mocked(fetchSkillFiles).mockRejectedValueOnce(new Error('offline'));
    render(<SkillFileTree skillName="docx" />);
    await screen.findByRole('alert');

    fireEvent.click(screen.getByRole('button', { name: 'Add' }));
    fireEvent.change(screen.getByPlaceholderText('scripts/my-script.sh'), {
      target: { value: 'scripts/alpha.sh' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Create' }));

    await waitFor(() => expect(screen.queryByRole('alert')).not.toBeInTheDocument());
    expect(fileNames()).toEqual(['alpha.sh', 'middle.sh', 'zebra.sh']);
  });

  it('previews a text file and closes it', async () => {
    vi.mocked(fetchSkillFile).mockResolvedValue('hello from alpha');
    render(<SkillFileTree skillName="docx" readOnly />);
    fireEvent.click(await screen.findByRole('button', { name: 'alpha.sh' }));

    const preview = await screen.findByRole('region', { name: 'Preview of scripts/alpha.sh' });
    expect(preview).toHaveTextContent('hello from alpha');
    expect(preview).toHaveTextContent('scripts/alpha.sh');
    expect(fetchSkillFile).toHaveBeenCalledTimes(1);
    expect(fetchSkillFile).toHaveBeenCalledWith('docx', 'scripts/alpha.sh');
    expect(screen.getByRole('button', { name: 'alpha.sh' })).toHaveAttribute('aria-current', 'true');
    expect(preview.querySelector('img')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Close preview' }));
    expect(screen.queryByRole('region', { name: 'Preview of scripts/alpha.sh' })).not.toBeInTheDocument();
  });

  it('renders markup as text and creates no img element', async () => {
    vi.mocked(fetchSkillFile).mockResolvedValue('<img src=x onerror=alert(1)>');
    const { container } = render(<SkillFileTree skillName="docx" readOnly />);
    fireEvent.click(await screen.findByRole('button', { name: 'alpha.sh' }));
    expect(await screen.findByText('<img src=x onerror=alert(1)>')).toBeInTheDocument();
    expect(container.querySelector('img')).toBeNull();
  });

  it('does not fetch a file that is too large or a denied type', async () => {
    vi.mocked(fetchSkillFiles).mockResolvedValue([
      { path: 'assets/diagram.png', size: 20, isDir: false },
      { path: 'references/huge.md', size: 256 * 1024 + 1, isDir: false },
    ]);
    render(<SkillFileTree skillName="docx" readOnly />);
    fireEvent.click(await screen.findByRole('button', { name: 'diagram.png' }));
    expect(screen.getByRole('region', { name: 'Preview of assets/diagram.png' })).toHaveTextContent(
      'No preview for this file type.',
    );
    fireEvent.click(screen.getByRole('button', { name: 'huge.md' }));
    expect(screen.getByRole('region', { name: 'Preview of references/huge.md' })).toHaveTextContent(
      /Too large to preview/,
    );
    expect(fetchSkillFile).not.toHaveBeenCalled();
  });

  it('shows a binary file and an empty file without rendering their bytes', async () => {
    vi.mocked(fetchSkillFile).mockResolvedValueOnce('a\u0000b').mockResolvedValueOnce('');
    render(<SkillFileTree skillName="docx" readOnly />);
    fireEvent.click(await screen.findByRole('button', { name: 'alpha.sh' }));
    expect(await screen.findByText('Binary file, no preview.')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'middle.sh' }));
    expect(await screen.findByText('Empty file.')).toBeInTheDocument();
  });

  it('shows a failed preview and retries the fetch', async () => {
    vi.mocked(fetchSkillFile).mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce('recovered');
    render(<SkillFileTree skillName="docx" readOnly />);
    fireEvent.click(await screen.findByRole('button', { name: 'alpha.sh' }));
    expect(await screen.findByText(/Preview failed: offline/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText('recovered')).toBeInTheDocument();
    expect(fetchSkillFile).toHaveBeenCalledTimes(2);
  });

  it('keeps only the later file when the first response arrives late', async () => {
    let resolveFirst: (value: string) => void = () => {};
    vi.mocked(fetchSkillFile).mockImplementation((_name, path) => {
      if (path === 'scripts/alpha.sh') {
        return new Promise((resolve) => {
          resolveFirst = resolve;
        });
      }
      return Promise.resolve('from middle');
    });
    render(<SkillFileTree skillName="docx" readOnly />);
    fireEvent.click(await screen.findByRole('button', { name: 'alpha.sh' }));
    fireEvent.click(screen.getByRole('button', { name: 'middle.sh' }));
    expect(await screen.findByText('from middle')).toBeInTheDocument();
    resolveFirst('from alpha');
    await Promise.resolve();
    expect(screen.queryByText('from alpha')).not.toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'Preview of scripts/middle.sh' })).toBeInTheDocument();
  });
});
