import { describe, it, expect, beforeEach, vi } from 'vitest';
import '@testing-library/jest-dom';
import { MemoryRouter } from 'react-router';
import { render, screen, cleanup, fireEvent, within } from '@testing-library/react';
import { LibraryTable, type LibraryTableProps } from '../components/registry/LibraryTable';
import type { AgentSkill, SkillUsageStat } from '../types';

beforeEach(() => {
  cleanup();
});

function skill(overrides: Partial<AgentSkill> = {}): AgentSkill {
  return {
    name: 'branch-fork',
    description: 'Create a feature branch',
    state: 'active',
    dir: 'git-workflow/branch-fork',
    body: '',
    fileCount: 2,
    ...overrides,
  } as AgentSkill;
}

const usageMap = new Map<string, SkillUsageStat>([
  ['branch-fork', { calls: 3, lastCalledAt: '2026-05-01T00:00:00Z' }],
]);

function renderTable(overrides: Partial<LibraryTableProps> = {}) {
  const props: LibraryTableProps = {
    skills: [skill()],
    sortMode: 'name',
    sortOrder: 'asc',
    onSort: () => {},
    selectedNames: new Set(),
    onToggleSelect: () => {},
    onSelectAll: () => {},
    onClearSelection: () => {},
    allSelected: false,
    someSelected: false,
    onSelect: () => {},
    activeSkillName: null,
    usageMap,
    onEnable: () => {},
    onDisable: () => {},
    onEdit: () => {},
    onDelete: () => {},
    compact: false,
    ...overrides,
  };
  return render(
    <MemoryRouter>
      <LibraryTable {...props} />
    </MemoryRouter>,
  );
}

describe('LibraryTable', () => {
  it('renders Category when a skill has one and Last used when usage is supplied', () => {
    renderTable();
    expect(screen.getByRole('columnheader', { name: /category/i })).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: /last used/i })).toBeInTheDocument();
  });

  it('omits Category and Last used when neither applies', () => {
    renderTable({
      skills: [skill({ dir: 'docx', metadata: undefined })],
      usageMap: undefined,
    });
    expect(screen.queryByRole('columnheader', { name: /category/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('columnheader', { name: /last used/i })).not.toBeInTheDocument();
  });

  it('marks the active column with aria-sort and a direction icon', () => {
    renderTable({ sortMode: 'files', sortOrder: 'desc' });

    const files = screen.getByRole('columnheader', { name: /files/i });
    expect(files).toHaveAttribute('aria-sort', 'descending');
    expect(files).not.toHaveTextContent('↓');
    expect(files.querySelector('svg')).toHaveClass('lucide-arrow-down');
    expect(screen.getByRole('columnheader', { name: /^name$/i })).toHaveAttribute('aria-sort', 'none');
    expect(screen.getByRole('columnheader', { name: /^state$/i })).toHaveAttribute('aria-sort', 'none');
    expect(screen.getByRole('columnheader', { name: /last used/i })).toHaveAttribute('aria-sort', 'none');
    expect(screen.getByRole('columnheader', { name: /^name$/i }).querySelector('svg')).toBeNull();
    expect(screen.getByRole('columnheader', { name: /^state$/i }).querySelector('svg')).toBeNull();
    expect(screen.getByRole('columnheader', { name: /last used/i }).querySelector('svg')).toBeNull();

    for (const header of screen.getAllByRole('columnheader')) {
      const button = within(header).queryByRole('button');
      if (button) expect(button).not.toHaveAttribute('aria-pressed');
    }
  });

  it('requests the flipped order on the active header and the default on another', () => {
    const onSort = vi.fn();
    renderTable({ sortMode: 'files', sortOrder: 'desc', onSort });

    fireEvent.click(within(screen.getByRole('columnheader', { name: /files/i })).getByRole('button'));
    expect(onSort).toHaveBeenCalledWith('files', 'asc');

    fireEvent.click(within(screen.getByRole('columnheader', { name: /^name$/i })).getByRole('button'));
    expect(onSort).toHaveBeenCalledWith('name');
  });

  it('marks Last used ascending when usage is the active ascending column', () => {
    renderTable({ sortMode: 'usage', sortOrder: 'asc' });
    const lastUsed = screen.getByRole('columnheader', { name: /last used/i });
    expect(lastUsed).toHaveAttribute('aria-sort', 'ascending');
    expect(lastUsed.querySelector('svg')).toHaveClass('lucide-arrow-up');
    expect(screen.getByRole('columnheader', { name: /^name$/i }).querySelector('svg')).toBeNull();
    expect(screen.getByRole('columnheader', { name: /^state$/i }).querySelector('svg')).toBeNull();
    expect(screen.getByRole('columnheader', { name: /files/i }).querySelector('svg')).toBeNull();
  });

  it('leaves Category and Actions unsorted', () => {
    renderTable();
    expect(screen.getByRole('columnheader', { name: /category/i })).not.toHaveAttribute('aria-sort');
    expect(screen.getByRole('columnheader', { name: /actions/i })).not.toHaveAttribute('aria-sort');
  });
});
