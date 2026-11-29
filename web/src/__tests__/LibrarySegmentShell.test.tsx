import { describe, it, expect, vi, beforeEach } from 'vitest';
import '@testing-library/jest-dom';
import { render, screen, fireEvent, cleanup } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { BookOpen } from 'lucide-react';
import { LibrarySegmentShell } from '../components/library/LibrarySegmentShell';
import { LibraryInspector } from '../components/library/LibraryInspector';

vi.mock('../lib/api', async () => {
  const actual = await vi.importActual<typeof import('../lib/api')>('../lib/api');
  return {
    ...actual,
    fetchProposals: vi.fn().mockResolvedValue({ schema_version: 1, proposals: [], skipped: [], truncated: false }),
  };
});

function renderShell(overrides: Partial<Parameters<typeof LibrarySegmentShell>[0]> = {}) {
  const onRetry = vi.fn();
  const onChange = vi.fn();
  render(
    <MemoryRouter>
      <LibrarySegmentShell
        kind="skill"
        onKindChange={() => {}}
        search={{ plural: 'skills', value: '', onChange }}
        catalog={{
          label: 'Skills',
          plural: 'skills',
          loaded: true,
          total: 2,
          visibleCount: 2,
          error: null,
          onRetry,
          empty: { icon: BookOpen, title: 'No skills registered', description: 'Create a SKILL.md to get started' },
          noMatch: { title: 'No skills match this filter' },
        }}
        inspector={<div>inspector</div>}
        {...overrides}
      >
        <p>skill rows</p>
      </LibrarySegmentShell>
    </MemoryRouter>,
  );
  return { onRetry, onChange };
}

describe('LibrarySegmentShell', () => {
  beforeEach(() => cleanup());

  it('renders one Library heading and the kind switch', () => {
    renderShell();
    expect(screen.getAllByRole('heading', { level: 1, name: 'Library' })).toHaveLength(1);
    expect(screen.getByRole('group', { name: 'Library catalog kind' })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Search skills' })).toBeInTheDocument();
  });

  it('shows the failed state when nothing is loaded', () => {
    renderShell({
      catalog: {
        label: 'Skills',
        plural: 'skills',
        loaded: false,
        total: 0,
        visibleCount: 0,
        error: 'boom',
        onRetry: vi.fn(),
        empty: { icon: BookOpen, title: 'No skills registered' },
      },
    });
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('Skills unavailable');
    expect(alert).toHaveTextContent('boom');
    expect(screen.queryByText('No skills registered')).not.toBeInTheDocument();
    expect(screen.queryByText('skill rows')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
  });

  it('calls the failed-state retry handler', () => {
    const onRetry = vi.fn();
    renderShell({
      catalog: {
        label: 'Agents',
        plural: 'agents',
        loaded: false,
        total: 0,
        visibleCount: 0,
        error: 'offline',
        onRetry,
        empty: { icon: BookOpen, title: 'No agents imported' },
      },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it('shows the loading state and not the first-use copy', () => {
    renderShell({
      catalog: {
        label: 'Hooks',
        plural: 'hooks',
        loaded: false,
        total: 0,
        visibleCount: 0,
        empty: { icon: BookOpen, title: 'No hooks imported' },
      },
    });
    expect(screen.getByRole('status')).toHaveTextContent('Loading hooks…');
    expect(screen.queryByText('No hooks imported')).not.toBeInTheDocument();
  });

  it('uses a loading fallback when one is supplied', () => {
    renderShell({
      catalog: {
        label: 'Skills',
        plural: 'skills',
        loaded: false,
        total: 0,
        visibleCount: 0,
        loadingFallback: <div data-testid="skill-skeletons">skeletons</div>,
        empty: { icon: BookOpen, title: 'No skills registered' },
      },
    });
    expect(screen.getByTestId('skill-skeletons')).toBeInTheDocument();
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('shows the first-use empty state when the collection is empty', () => {
    renderShell({
      catalog: {
        label: 'Packs',
        plural: 'packs',
        loaded: true,
        total: 0,
        visibleCount: 0,
        empty: { icon: BookOpen, title: 'No packs imported', description: 'A pack is one git repository' },
      },
    });
    expect(screen.getByText('No packs imported')).toBeInTheDocument();
    expect(screen.queryByText('skill rows')).not.toBeInTheDocument();
  });

  it('names the query when a search matches nothing', () => {
    const onChange = vi.fn();
    renderShell({
      search: { plural: 'skills', value: 'zebra', onChange },
      catalog: {
        label: 'Skills',
        plural: 'skills',
        loaded: true,
        total: 3,
        visibleCount: 0,
        empty: { icon: BookOpen, title: 'No skills registered' },
        noMatch: { title: 'No skills match this filter' },
      },
    });
    expect(screen.getByText('No skills match "zebra"')).toBeInTheDocument();
    expect(screen.queryByText('No skills registered')).not.toBeInTheDocument();
    expect(screen.queryByText('No skills match this filter')).not.toBeInTheDocument();
    fireEvent.click(screen.getAllByRole('button', { name: 'Clear search' })[0]);
    expect(onChange).toHaveBeenCalledWith('');
  });

  it('uses the segment title when a filter matches nothing and the query is blank', () => {
    renderShell({
      catalog: {
        label: 'Proposals',
        plural: 'proposals',
        loaded: true,
        total: 2,
        visibleCount: 0,
        empty: { icon: BookOpen, title: 'No proposals' },
        noMatch: { title: 'No pending proposals.' },
      },
    });
    expect(screen.getByText('No pending proposals.')).toBeInTheDocument();
  });

  it('renders children when the list is ready', () => {
    renderShell();
    expect(screen.getByText('skill rows')).toBeInTheDocument();
  });

  it('shows a banner and keeps the rows when a refresh fails', () => {
    renderShell({
      catalog: {
        label: 'Skills',
        plural: 'skills',
        loaded: true,
        total: 2,
        visibleCount: 2,
        error: 'offline',
        onRetry: vi.fn(),
        empty: { icon: BookOpen, title: 'No skills registered' },
      },
    });
    expect(screen.getByRole('alert')).toHaveTextContent('offline');
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    expect(screen.getByText('skill rows')).toBeInTheDocument();
    expect(screen.queryByText('Skills unavailable')).not.toBeInTheDocument();
  });

  it('renders a note above an empty visible list', () => {
    renderShell({
      note: <p role="note">1 proposal file could not be loaded</p>,
      catalog: {
        label: 'Proposals',
        plural: 'proposals',
        loaded: true,
        total: 1,
        visibleCount: 0,
        empty: { icon: BookOpen, title: 'No proposals' },
        noMatch: { title: 'No pending proposals.' },
      },
    });
    expect(screen.getByRole('note')).toHaveTextContent('could not be loaded');
    expect(screen.getByText('No pending proposals.')).toBeInTheDocument();
  });
});

describe('LibraryInspector', () => {
  beforeEach(() => cleanup());

  it('is one labelled landmark with and without a selection', () => {
    const { rerender } = render(
      <LibraryInspector label="Hook details" emptyIcon={BookOpen} emptyText="Select a hook to inspect it." />,
    );
    expect(screen.getByRole('complementary', { name: 'Hook details' })).toBeInTheDocument();
    expect(screen.getByText('Select a hook to inspect it.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Close inspector' })).not.toBeInTheDocument();

    rerender(
      <LibraryInspector
        label="Hook details"
        emptyIcon={BookOpen}
        emptyText="Select a hook to inspect it."
        header={{ title: 'block-force-push', onClose: () => {} }}
      >
        <p>body</p>
      </LibraryInspector>,
    );
    expect(screen.getAllByRole('complementary', { name: 'Hook details' })).toHaveLength(1);
    expect(screen.getByRole('button', { name: 'Close inspector' })).toBeInTheDocument();
    expect(screen.getByText('body')).toBeInTheDocument();
  });
});
