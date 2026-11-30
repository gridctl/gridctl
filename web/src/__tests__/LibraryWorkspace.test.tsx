import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import '@testing-library/jest-dom';
import { act, render, screen, fireEvent, waitFor, within } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router';
import { LibraryWorkspace } from '../components/workspaces/LibraryWorkspace';
import { requestGatewayPoll } from '../hooks/usePolling';
import { useRegistryStore } from '../stores/useRegistryStore';
import { useUIStore } from '../stores/useUIStore';
import { useWizardStore } from '../stores/useWizardStore';
import {
  setRegistrySkillsBatch,
  fetchSkillUsage,
  syncAllSources,
  fetchRegistrySkill,
  fetchRegistrySkills,
  fetchSkillFile,
  fetchSkillFiles,
  deleteRegistrySkill,
  disableRegistrySkill,
} from '../lib/api';
import { showToast } from '../components/ui/Toast';
import { CommandRegistryProvider, useCommandRegistry } from '../hooks/useCommandRegistry';
import type { AgentSkill, SkillSourceStatus } from '../types';

vi.mock('../hooks/usePolling', () => ({
  requestGatewayPoll: vi.fn(),
  usePolling: () => ({ refresh: vi.fn() }),
}));

vi.mock('../components/ui/Toast', () => ({
  showToast: vi.fn(),
  ToastContainer: () => null,
}));

vi.mock('../lib/api', () => {
  class MockError extends Error {}
  return {
  AgentScanError: MockError,
  ClientLinkError: MockError,
  ClientScopeError: MockError,
  HTTPError: MockError,
  PackFindingsError: MockError,
  ProbeError: MockError,
  RestartRequiredError: MockError,
  SetServerToolsError: MockError,
  StackAlreadyActiveError: MockError,
  StackModifiedError: MockError,
  fetchRegistryStatus: vi.fn().mockResolvedValue({ totalSkills: 0, activeSkills: 0 }),
  fetchPacks: vi.fn().mockResolvedValue([]),
  // The kind switch's pending-proposal badge.
  fetchProposals: vi.fn().mockResolvedValue({ schema_version: 1, proposals: [], skipped: [], truncated: false }),
  fetchRegistrySkills: vi.fn().mockResolvedValue([]),
  fetchSkillSources: vi.fn().mockResolvedValue([]),
  updateSkillSource: vi.fn().mockResolvedValue({ source: 'acme-skills', results: [] }),
  syncAllSources: vi.fn().mockResolvedValue({
    sources: [],
    syncedSources: 0,
    updatedSkills: 0,
    failedSources: 0,
    pinnedSources: 0,
  }),
  activateRegistrySkill: vi.fn().mockResolvedValue(undefined),
  disableRegistrySkill: vi.fn().mockResolvedValue(undefined),
  deleteRegistrySkill: vi.fn().mockResolvedValue(undefined),
  setRegistrySkillsBatch: vi.fn().mockResolvedValue({ skills: [] }),
  // Usage overlay (joined by name). Defaults to "available, no calls yet";
  // tests that exercise usage UI override it with mockResolvedValueOnce.
  fetchSkillUsage: vi.fn().mockResolvedValue({ observedSince: null, skills: {} }),
  // Used by SkillFileTree and by the inspector's package check.
  fetchSkillFiles: vi.fn().mockResolvedValue([]),
  fetchSkillFile: vi.fn().mockResolvedValue('file body'),
  // The inspector loads the selected skill's body (package check + Instructions).
  fetchRegistrySkill: vi.fn().mockResolvedValue({
    name: 'incident-triage', description: '', state: 'active', fileCount: 0, body: '',
  }),
  fetchGlobalContext: vi.fn().mockResolvedValue({
    canonical: { path: '/home/u/.gridctl/context/AGENTS.md', exists: true, content: '# Rules\n' },
    needs_sync: false,
    clients: [],
  }),
  fetchRegistryAgents: vi.fn().mockResolvedValue([]),
  fetchAgentProjectionStatus: vi.fn().mockResolvedValue([]),
  fetchRegistryHooks: vi.fn().mockResolvedValue({ hooks: [], unsupported_clients: [] }),
  fetchHookProjectionStatus: vi.fn().mockResolvedValue([]),
  };
});

// SkillEditor is heavy and unrelated to the workspace's URL-state behavior.
// Stub so we can detect "mounted with this skill".
vi.mock('../components/registry/SkillEditor', () => ({
  SkillEditor: ({ isOpen, skill, onClose, onSaved }: {
    isOpen: boolean;
    skill?: AgentSkill;
    onClose: () => void;
    onSaved: () => void;
  }) =>
    isOpen ? (
      <div data-testid="skill-editor">
        <span data-testid="editing-skill-name">{skill?.name ?? ''}</span>
        <button onClick={onClose}>close-editor</button>
        <button onClick={onSaved}>save-editor</button>
      </div>
    ) : null,
}));

const SAMPLE_SKILLS: AgentSkill[] = [
  { name: 'incident-triage', description: 'triage incidents', state: 'active', dir: 'ops', fileCount: 1 },
  { name: 'draft-summarizer', description: 'summarize drafts', state: 'draft', dir: 'tools', fileCount: 1 },
  { name: 'disabled-skill', description: 'paused', state: 'disabled', dir: 'archive', fileCount: 1 },
];

// One imported source that owns `draft-summarizer`; the other two skills are
// local ("My Skills").
const SAMPLE_SOURCES: SkillSourceStatus[] = [
  {
    name: 'acme-skills',
    repo: 'https://github.com/acme/skills',
    commitSha: 'abcdef1234567',
    autoUpdate: false,
    updateInterval: '',
    updateAvailable: false,
    skills: [{ name: 'draft-summarizer', description: 'summarize drafts', state: 'draft', isRemote: true }],
  },
];

function LocationProbe({ onChange }: { onChange: (search: string) => void }) {
  const location = useLocation();
  onChange(location.search);
  return null;
}

function renderAt(path: string, onLocationChange?: (search: string) => void) {
  return render(
    <CommandRegistryProvider>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/library" element={
            <>
              <LibraryWorkspace />
              {onLocationChange && <LocationProbe onChange={onLocationChange} />}
            </>
          } />
          <Route path="/library/:skillName" element={
            <>
              <LibraryWorkspace />
              {onLocationChange && <LocationProbe onChange={onLocationChange} />}
            </>
          } />
        </Routes>
      </MemoryRouter>
    </CommandRegistryProvider>,
  );
}

describe('LibraryWorkspace', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    // Reset sources to null so provenance grouping is off by default; tests that
    // exercise grouping opt in explicitly.
    useRegistryStore.setState({ skills: SAMPLE_SKILLS, error: null, status: { totalSkills: 3, activeSkills: 1 }, sources: null });
    // Both are persisted global stores; reset so test order cannot leak state.
    useUIStore.setState({ libraryPrefs: { selectMode: false } });
    useWizardStore.setState({ isOpen: false });
  });

  // Icon-only row actions used to expose no accessible name at all, so they
  // were unreachable by role and invisible to assistive tech.
  it('exposes one workspace heading and no nested main', () => {
    renderAt('/library');
    expect(screen.queryAllByRole('main')).toHaveLength(0);
    expect(screen.getByRole('heading', { level: 1, name: 'Library' })).toBeInTheDocument();
  });

  it('shows a visible title with the kind switch, skill count, and compact padding', () => {
    useUIStore.setState({ compactMode: { ...useUIStore.getState().compactMode, library: true } });
    try {
      renderAt('/library');
      expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1);
      const h1 = screen.getByRole('heading', { level: 1, name: 'Library' });
      expect(h1.className).not.toMatch(/sr-only|uppercase|tracking-/);
      const header = h1.closest('header')!;
      expect(header).toHaveClass('py-2');
      expect(within(header).getByRole('group', { name: 'Library catalog kind' })).toBeInTheDocument();
      expect(within(header).getByTestId('workspace-header-summary')).toHaveTextContent(`${SAMPLE_SKILLS.length} skills`);
    } finally {
      useUIStore.setState({ compactMode: { ...useUIStore.getState().compactMode, library: false } });
    }
  });

  it('renders a failed state instead of skeleton cards when skills have not loaded', () => {
    useRegistryStore.setState({ skills: null, error: 'boom' });
    renderAt('/library');
    expect(screen.getByText('Skills unavailable')).toBeInTheDocument();
    expect(screen.queryByTestId('skill-skeletons')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(requestGatewayPoll).toHaveBeenCalled();
  });

  it('keeps the skill grid and shows a banner when a later fetch fails', () => {
    useRegistryStore.setState({ skills: SAMPLE_SKILLS, error: 'boom' });
    renderAt('/library');
    expect(screen.getByText('incident-triage')).toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent('boom');
  });

  it('exposes icon-only skill actions by their accessible name', () => {
    renderAt('/library?view=table');
    expect(screen.getAllByRole('button', { name: 'Disable skill' }).length).toBeGreaterThan(0);
    expect(screen.getAllByRole('button', { name: 'Delete skill' }).length).toBeGreaterThan(0);
    expect(screen.getAllByRole('button', { name: 'Edit skill' }).length).toBeGreaterThan(0);
  });

  // The table's Files header drives the shared ?sort axis. It reads as inert
  // whenever every skill reports the same file count, so pin the wiring.
  it('orders the table by file count under ?sort=files', () => {
    useRegistryStore.setState({
      skills: [
        { name: 'few-files', description: '', state: 'active', dir: 'ops', fileCount: 1 },
        { name: 'many-files', description: '', state: 'active', dir: 'ops', fileCount: 9 },
        { name: 'some-files', description: '', state: 'active', dir: 'ops', fileCount: 4 },
      ] as AgentSkill[],
    });
    renderAt('/library?view=table&sort=files');

    const names = screen
      .getAllByRole('row')
      .slice(1)
      .map((row) => row.querySelector('td:nth-child(3) button')?.textContent);
    expect(names).toEqual(['many-files', 'some-files', 'few-files']);
    // Scope to the column header: a "Files" sort button also lives in the
    // SortControl, so an unscoped button query matches two elements.
    const filesHeader = screen.getByRole('columnheader', { name: /files/i });
    expect(filesHeader).toHaveAttribute('aria-sort', 'descending');
  });

  it('orders the table by ascending file count under ?order=asc', () => {
    useRegistryStore.setState({
      skills: [
        { name: 'few-files', description: '', state: 'active', dir: 'ops', fileCount: 1 },
        { name: 'many-files', description: '', state: 'active', dir: 'ops', fileCount: 9 },
        { name: 'some-files', description: '', state: 'active', dir: 'ops', fileCount: 4 },
      ] as AgentSkill[],
    });
    renderAt('/library?view=table&sort=files&order=asc');

    const names = screen
      .getAllByRole('row')
      .slice(1)
      .map((row) => row.querySelector('td:nth-child(3) button')?.textContent);
    expect(names).toEqual(['few-files', 'some-files', 'many-files']);
  });

  it('keeps the name tiebreak ascending when file counts match', () => {
    useRegistryStore.setState({
      skills: [
        { name: 'zeta', description: '', state: 'active', dir: 'ops', fileCount: 4 },
        { name: 'alpha', description: '', state: 'active', dir: 'ops', fileCount: 4 },
        { name: 'many-files', description: '', state: 'active', dir: 'ops', fileCount: 9 },
      ] as AgentSkill[],
    });
    renderAt('/library?view=table&sort=files');

    const names = screen
      .getAllByRole('row')
      .slice(1)
      .map((row) => row.querySelector('td:nth-child(3) button')?.textContent);
    expect(names).toEqual(['many-files', 'alpha', 'zeta']);
  });

  it('orders the table by name when sort is omitted', () => {
    renderAt('/library?view=table');
    const names = screen
      .getAllByRole('row')
      .slice(1)
      .map((row) => row.querySelector('td:nth-child(3) button')?.textContent);
    expect(names).toEqual(['disabled-skill', 'draft-summarizer', 'incident-triage']);
  });

  it('orders the table by state under ?sort=state', () => {
    renderAt('/library?view=table&sort=state');
    const names = screen
      .getAllByRole('row')
      .slice(1)
      .map((row) => row.querySelector('td:nth-child(3) button')?.textContent);
    expect(names).toEqual(['incident-triage', 'draft-summarizer', 'disabled-skill']);
  });

  it('flips the active files header through ?order and back to the default', async () => {
    let currentSearch = '?view=table&sort=files';
    renderAt('/library?view=table&sort=files', (s) => { currentSearch = s; });

    const clickFiles = () => fireEvent.click(
      within(screen.getByRole('columnheader', { name: /files/i })).getByRole('button'),
    );
    clickFiles();
    await waitFor(() => expect(currentSearch).toContain('order=asc'));
    expect(currentSearch).toContain('sort=files');

    clickFiles();
    await waitFor(() => expect(currentSearch).not.toContain('order='));
    expect(currentSearch).toContain('sort=files');
  });

  it('selects another axis at its default and drops a stale order', async () => {
    let currentSearch = '?view=table&sort=files&order=asc';
    renderAt('/library?view=table&sort=files&order=asc', (s) => { currentSearch = s; });
    fireEvent.click(within(screen.getByRole('columnheader', { name: /^name$/i })).getByRole('button'));
    await waitFor(() => {
      expect(currentSearch).not.toContain('sort=');
      expect(currentSearch).not.toContain('order=');
    });
  });

  it('treats an invalid order as the axis default', () => {
    useRegistryStore.setState({
      skills: [
        { name: 'few-files', description: '', state: 'active', dir: 'ops', fileCount: 1 },
        { name: 'many-files', description: '', state: 'active', dir: 'ops', fileCount: 9 },
        { name: 'some-files', description: '', state: 'active', dir: 'ops', fileCount: 4 },
      ] as AgentSkill[],
    });
    renderAt('/library?view=table&sort=files&order=sideways');
    const names = screen
      .getAllByRole('row')
      .slice(1)
      .map((row) => row.querySelector('td:nth-child(3) button')?.textContent);
    expect(names).toEqual(['many-files', 'some-files', 'few-files']);
  });

  it('renders the skill grid with all skills when filter is all', () => {
    renderAt('/library');
    expect(screen.getByText('incident-triage')).toBeInTheDocument();
    expect(screen.getByText('draft-summarizer')).toBeInTheDocument();
    expect(screen.getByText('disabled-skill')).toBeInTheDocument();
  });

  it('restores search query from URL ?q= on initial render', () => {
    renderAt('/library?q=incident');
    const input = screen.getByLabelText('Search skills') as HTMLInputElement;
    expect(input.value).toBe('incident');
  });

  it('restores filter from URL ?filter= on initial render', () => {
    renderAt('/library?filter=draft');
    expect(screen.getByText('draft-summarizer')).toBeInTheDocument();
    expect(screen.queryByText('incident-triage')).not.toBeInTheDocument();
  });

  it('updates the URL when the user types in the search box', async () => {
    let currentSearch = '';
    renderAt('/library', (s) => { currentSearch = s; });
    const input = screen.getByLabelText('Search skills') as HTMLInputElement;
    fireEvent.change(input, { target: { value: 'incident' } });
    await waitFor(() => {
      expect(currentSearch).toContain('q=incident');
    });
  });

  it('mounts the editor for /library/:skillName when the skill exists', async () => {
    renderAt('/library/incident-triage');
    await waitFor(() => {
      expect(screen.getByTestId('skill-editor')).toBeInTheDocument();
    });
    expect(screen.getByTestId('editing-skill-name').textContent).toBe('incident-triage');
  });

  it('toasts when /library/:skillName names an unknown skill', async () => {
    renderAt('/library/never-existed');
    await waitFor(() => {
      expect(showToast).toHaveBeenCalledWith('error', expect.stringContaining('never-existed'));
    });
  });

  it('does not fire the not-found toast while the registry is still loading', () => {
    useRegistryStore.setState({ skills: null });
    renderAt('/library/never-existed');
    expect(showToast).not.toHaveBeenCalled();
  });

  describe('KPI summary header', () => {
    it('renders a clickable KPI card per state with search-aware counts', () => {
      renderAt('/library');
      // SAMPLE_SKILLS: 3 total, 1 active, 1 draft, 1 disabled.
      expect(screen.getByRole('button', { name: 'Total (3)' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Active (1)' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Draft (1)' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Disabled (1)' })).toBeInTheDocument();
    });

    it('applies the matching ?filter when a KPI card is clicked', async () => {
      let currentSearch = '';
      renderAt('/library', (s) => { currentSearch = s; });

      fireEvent.click(screen.getByRole('button', { name: 'Draft (1)' }));
      await waitFor(() => expect(currentSearch).toContain('filter=draft'));
      // Only the draft skill remains visible.
      expect(screen.getByText('draft-summarizer')).toBeInTheDocument();
      expect(screen.queryByText('incident-triage')).not.toBeInTheDocument();
    });

    it('clears the filter when Total is clicked (counts stay search-aware, not tab-aware)', async () => {
      let currentSearch = '?filter=draft';
      renderAt('/library?filter=draft', (s) => { currentSearch = s; });

      // Counts come from the unfiltered search results, so Total is still 3.
      fireEvent.click(screen.getByRole('button', { name: 'Total (3)' }));
      await waitFor(() => expect(currentSearch).not.toContain('filter='));
      expect(screen.getByText('incident-triage')).toBeInTheDocument();
    });

    it('marks the KPI card matching ?filter as active', () => {
      renderAt('/library?filter=active');
      expect(screen.getByRole('button', { name: 'Active (1)' })).toHaveAttribute('aria-pressed', 'true');
      expect(screen.getByRole('button', { name: 'Total (3)' })).toHaveAttribute('aria-pressed', 'false');
    });
  });

  describe('inspector pane', () => {
    it('shows the empty state when nothing is selected', () => {
      renderAt('/library');
      expect(screen.getByText(/select a skill to inspect/i)).toBeInTheDocument();
    });

    it('opens the inspector and sets ?selected= when a card is clicked', async () => {
      let currentSearch = '';
      renderAt('/library', (s) => { currentSearch = s; });

      fireEvent.click(screen.getByText('incident-triage'));
      await waitFor(() => expect(currentSearch).toContain('selected=incident-triage'));
      // The inspector header (h2) carries the selected skill's name.
      expect(screen.getByRole('heading', { name: 'incident-triage' })).toBeInTheDocument();
    });

    it('restores the inspector from ?selected= on initial render', () => {
      renderAt('/library?selected=draft-summarizer');
      expect(screen.getByRole('heading', { name: 'draft-summarizer' })).toBeInTheDocument();
    });

    it('toasts and clears an unknown ?selected=', async () => {
      let currentSearch = '?selected=never-existed';
      renderAt('/library?selected=never-existed', (s) => { currentSearch = s; });
      await waitFor(() => {
        expect(showToast).toHaveBeenCalledWith('error', 'Skill "never-existed" not found');
      });
      expect(showToast).toHaveBeenCalledTimes(1);
      await waitFor(() => expect(currentSearch).not.toContain('selected='));
      expect(screen.getByText(/select a skill to inspect/i)).toBeInTheDocument();
      expect(screen.queryByRole('heading', { name: 'never-existed' })).not.toBeInTheDocument();
    });

    it('clears the selection and ?selected= when the inspector is closed', async () => {
      let currentSearch = '?selected=incident-triage';
      renderAt('/library?selected=incident-triage', (s) => { currentSearch = s; });

      expect(screen.getByRole('heading', { name: 'incident-triage' })).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: /close inspector/i }));
      await waitFor(() => expect(currentSearch).not.toContain('selected='));
      expect(screen.getByText(/select a skill to inspect/i)).toBeInTheDocument();
    });

    it('keeps the selection on Escape while a modal dialog is open', async () => {
      let currentSearch = '?selected=incident-triage';
      renderAt('/library?selected=incident-triage', (s) => { currentSearch = s; });
      const dialog = document.createElement('div');
      dialog.setAttribute('role', 'dialog');
      dialog.setAttribute('aria-modal', 'true');
      document.body.appendChild(dialog);

      fireEvent.keyDown(document.body, { key: 'Escape' });
      expect(screen.getByRole('heading', { name: 'incident-triage' })).toBeInTheDocument();
      expect(currentSearch).toContain('selected=incident-triage');

      dialog.remove();
      fireEvent.keyDown(document.body, { key: 'Escape' });
      await waitFor(() => expect(currentSearch).not.toContain('selected='));
    });

    it('promotes to the editor when the inspector Edit button is clicked', async () => {
      renderAt('/library?selected=incident-triage');
      fireEvent.click(screen.getByRole('button', { name: /^edit$/i }));
      await waitFor(() => expect(screen.getByTestId('skill-editor')).toBeInTheDocument());
      expect(screen.getByTestId('editing-skill-name').textContent).toBe('incident-triage');
    });

    // The inspector's skill name does not change across a save, so the
    // workspace has to tell it to reload the body.
    it('refetches the inspector body after an editor save', async () => {
      vi.mocked(fetchRegistrySkills).mockResolvedValueOnce(SAMPLE_SKILLS);
      renderAt('/library?selected=incident-triage');
      await waitFor(() => expect(fetchRegistrySkill).toHaveBeenCalledTimes(1));

      fireEvent.click(screen.getByRole('button', { name: /^edit$/i }));
      fireEvent.click(await screen.findByRole('button', { name: 'save-editor' }));
      await waitFor(() => expect(fetchRegistrySkill).toHaveBeenCalledTimes(2));
      expect(fetchRegistrySkill).toHaveBeenLastCalledWith('incident-triage');
    });

    // Enable, disable, and delete refresh the registry without touching bodies.
    it('does not refetch the inspector body after a state toggle', async () => {
      vi.mocked(fetchRegistrySkills).mockResolvedValueOnce(SAMPLE_SKILLS);
      renderAt('/library?selected=incident-triage');
      await waitFor(() => expect(fetchRegistrySkill).toHaveBeenCalledTimes(1));
      const listReads = vi.mocked(fetchRegistrySkills).mock.calls.length;

      const inspector = screen.getByRole('complementary', { name: 'Skill details' });
      fireEvent.click(within(inspector).getByRole('button', { name: /disable skill/i }));
      await waitFor(() => expect(disableRegistrySkill).toHaveBeenCalled());
      await waitFor(() => expect(fetchRegistrySkills).toHaveBeenCalledTimes(listReads + 1));
      await act(async () => {});
      expect(fetchRegistrySkill).toHaveBeenCalledTimes(1);
    });
  });

  describe('provenance grouping', () => {
    it('shows no grouping control or "My Skills" header when there are no sources', () => {
      renderAt('/library');
      expect(screen.queryByRole('group', { name: 'Group skills by' })).not.toBeInTheDocument();
      expect(screen.queryByText('My Skills')).not.toBeInTheDocument();
      // All skills still render (category/flat behavior is unchanged).
      expect(screen.getByText('incident-triage')).toBeInTheDocument();
      expect(screen.getByText('draft-summarizer')).toBeInTheDocument();
    });

    it('defaults to source grouping with "My Skills" + per-source sections when sources exist', () => {
      useRegistryStore.setState({ sources: SAMPLE_SOURCES });
      renderAt('/library');
      expect(screen.getByRole('group', { name: 'Group skills by' })).toBeInTheDocument();
      expect(screen.getByText('My Skills')).toBeInTheDocument();
      expect(screen.getByText('acme/skills')).toBeInTheDocument();
      // Everything is still visible — grouping organizes, it does not hide.
      expect(screen.getByText('incident-triage')).toBeInTheDocument();
      expect(screen.getByText('draft-summarizer')).toBeInTheDocument();
      expect(screen.getByText('disabled-skill')).toBeInTheDocument();
    });

    it('shows the short commit SHA in the source header', () => {
      useRegistryStore.setState({ sources: SAMPLE_SOURCES });
      renderAt('/library');
      expect(screen.getByText('abcdef1')).toBeInTheDocument();
    });

    it('reflects the Group by selection in ?group= (and omits the default)', async () => {
      useRegistryStore.setState({ sources: SAMPLE_SOURCES });
      let currentSearch = '';
      renderAt('/library', (s) => { currentSearch = s; });

      fireEvent.click(screen.getByRole('button', { name: 'None' }));
      await waitFor(() => expect(currentSearch).toContain('group=none'));

      fireEvent.click(screen.getByRole('button', { name: 'Source' }));
      await waitFor(() => expect(currentSearch).not.toContain('group='));
    });

    it('restores grouping from ?group=none on initial render', () => {
      useRegistryStore.setState({ sources: SAMPLE_SOURCES });
      renderAt('/library?group=none');
      // Flat mode → no group headers.
      expect(screen.queryByText('My Skills')).not.toBeInTheDocument();
      expect(screen.queryByText('acme/skills')).not.toBeInTheDocument();
      expect(screen.getByText('draft-summarizer')).toBeInTheDocument();
    });

    it('isolates a source when its header is clicked and sets ?source=', async () => {
      useRegistryStore.setState({ sources: SAMPLE_SOURCES });
      let currentSearch = '';
      renderAt('/library', (s) => { currentSearch = s; });

      fireEvent.click(screen.getByText('acme/skills'));
      await waitFor(() => expect(currentSearch).toContain('source=acme-skills'));
      // Only the imported skill remains; local skills are hidden.
      expect(screen.getByText('draft-summarizer')).toBeInTheDocument();
      expect(screen.queryByText('incident-triage')).not.toBeInTheDocument();
    });

    it('restores the isolate from ?source= and clears it via the source facet chip', async () => {
      useRegistryStore.setState({ sources: SAMPLE_SOURCES });
      let currentSearch = '?source=acme-skills';
      renderAt('/library?source=acme-skills', (s) => { currentSearch = s; });

      expect(screen.queryByText('incident-triage')).not.toBeInTheDocument();
      // The source facet chip is now the persistent clear control.
      fireEvent.click(screen.getByRole('button', { name: /clear source filter/i }));
      await waitFor(() => expect(currentSearch).not.toContain('source='));
      expect(screen.getByText('incident-triage')).toBeInTheDocument();
    });

    it('isolates "My Skills" with ?source=local', async () => {
      useRegistryStore.setState({ sources: SAMPLE_SOURCES });
      let currentSearch = '';
      renderAt('/library', (s) => { currentSearch = s; });

      fireEvent.click(screen.getByText('My Skills'));
      await waitFor(() => expect(currentSearch).toContain('source=local'));
      expect(screen.getByText('incident-triage')).toBeInTheDocument();
      expect(screen.queryByText('draft-summarizer')).not.toBeInTheDocument();
    });
  });

  describe('sort control', () => {
    it('round-trips the sort axis through ?sort (default name omitted)', async () => {
      let currentSearch = '';
      renderAt('/library', (s) => { currentSearch = s; });

      fireEvent.click(screen.getByRole('button', { name: 'State' }));
      await waitFor(() => expect(currentSearch).toContain('sort=state'));

      fireEvent.click(screen.getByRole('button', { name: 'Name' }));
      await waitFor(() => expect(currentSearch).not.toContain('sort='));
    });

    it('sorts by name (alphabetical) by default', () => {
      // group=none → flat list, so DOM order equals sort order.
      renderAt('/library?group=none');
      const disabled = screen.getByText('disabled-skill');
      const incident = screen.getByText('incident-triage');
      // 'd' sorts before 'i', so disabled-skill renders first.
      expect(disabled.compareDocumentPosition(incident) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });

    it('reorders by state when ?sort=state (active before disabled)', () => {
      renderAt('/library?group=none&sort=state');
      const active = screen.getByText('incident-triage');
      const disabled = screen.getByText('disabled-skill');
      expect(active.compareDocumentPosition(disabled) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });
  });

  describe('facet chips', () => {
    it('renders no facet strip when nothing is active', () => {
      renderAt('/library');
      expect(screen.queryByRole('group', { name: 'Active filters' })).not.toBeInTheDocument();
    });

    it('shows a search chip that clears ?q', async () => {
      let currentSearch = '?q=incident';
      renderAt('/library?q=incident', (s) => { currentSearch = s; });
      fireEvent.click(screen.getByRole('button', { name: /clear search filter/i }));
      await waitFor(() => expect(currentSearch).not.toContain('q='));
    });

    it('shows a state chip that clears ?filter', async () => {
      let currentSearch = '?filter=draft';
      renderAt('/library?filter=draft', (s) => { currentSearch = s; });
      fireEvent.click(screen.getByRole('button', { name: /clear state filter/i }));
      await waitFor(() => expect(currentSearch).not.toContain('filter='));
    });

    it('shows a sort chip that resets sort to default', async () => {
      let currentSearch = '?sort=files';
      renderAt('/library?sort=files', (s) => { currentSearch = s; });
      fireEvent.click(screen.getByRole('button', { name: /clear sort filter/i }));
      await waitFor(() => expect(currentSearch).not.toContain('sort='));
    });

    it('shows a sort chip for a reversed name order and clears it', async () => {
      let currentSearch = '?order=desc';
      renderAt('/library?order=desc', (s) => { currentSearch = s; });
      fireEvent.click(screen.getByRole('button', { name: /clear sort filter: name, descending/i }));
      await waitFor(() => expect(currentSearch).not.toContain('order='));
      expect(screen.queryByRole('button', { name: /clear sort filter/i })).not.toBeInTheDocument();
    });

    it('resets a non-default order when the pressed sort axis is chosen again', async () => {
      let currentSearch = '?sort=files&order=asc';
      renderAt('/library?sort=files&order=asc', (s) => { currentSearch = s; });
      expect(screen.getByRole('button', { name: /clear sort filter: files, ascending/i })).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: /^files$/i, pressed: true }));
      await waitFor(() => expect(currentSearch).not.toContain('order='));
      expect(currentSearch).toContain('sort=files');
    });

    it('clears order along with the other facets from Clear all', async () => {
      let currentSearch = '?view=table&order=desc&q=x';
      renderAt('/library?view=table&order=desc&q=x', (s) => { currentSearch = s; });
      expect(screen.getByRole('button', { name: /clear sort filter/i })).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: /clear all filters/i }));
      await waitFor(() => {
        expect(currentSearch).not.toContain('order=');
        expect(currentSearch).not.toContain('q=');
      });
      expect(screen.queryByRole('button', { name: /clear sort filter/i })).not.toBeInTheDocument();
    });

    it('clears multiple facets at once with Clear all', async () => {
      let currentSearch = '?q=incident&filter=active';
      renderAt('/library?q=incident&filter=active', (s) => { currentSearch = s; });
      fireEvent.click(screen.getByRole('button', { name: /clear all filters/i }));
      await waitFor(() => {
        expect(currentSearch).not.toContain('q=');
        expect(currentSearch).not.toContain('filter=');
      });
    });
  });

  describe('table view + multi-select', () => {
    it('toggles to the table view via ?view=table', async () => {
      let currentSearch = '';
      renderAt('/library', (s) => { currentSearch = s; });
      fireEvent.click(screen.getByRole('button', { name: 'Table view' }));
      await waitFor(() => expect(currentSearch).toContain('view=table'));
      // The table-only header select-all checkbox is now present.
      expect(screen.getByRole('checkbox', { name: /select all skills/i })).toBeInTheDocument();
    });

    it('selecting a card reveals the bulk action bar with a live count', async () => {
      renderAt('/library?group=none');
      fireEvent.click(screen.getByRole('checkbox', { name: 'Select incident-triage' }));
      expect(await screen.findByRole('region', { name: 'Bulk actions' })).toBeInTheDocument();
      expect(screen.getByText('1 selected')).toBeInTheDocument();
    });

    it('bulk Enable calls the batch endpoint for the selection', async () => {
      renderAt('/library?group=none');
      fireEvent.click(screen.getByRole('checkbox', { name: 'Select draft-summarizer' }));
      fireEvent.click(await screen.findByRole('button', { name: 'Enable' }));
      await waitFor(() =>
        expect(setRegistrySkillsBatch).toHaveBeenCalledWith([{ name: 'draft-summarizer', state: 'active' }]),
      );
    });

    it('select-all in the table selects every row', async () => {
      renderAt('/library?view=table');
      fireEvent.click(screen.getByRole('checkbox', { name: /select all skills/i }));
      expect(await screen.findByText('3 selected')).toBeInTheDocument();
    });

    it('clears the selection with the bulk bar Clear button', async () => {
      renderAt('/library?group=none');
      fireEvent.click(screen.getByRole('checkbox', { name: 'Select incident-triage' }));
      expect(await screen.findByText('1 selected')).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: /clear selection/i }));
      await waitFor(() => expect(screen.queryByRole('region', { name: 'Bulk actions' })).not.toBeInTheDocument());
    });
  });

  describe('usage analytics', () => {
    // Two active skills (one used, one never used), plus a draft. The "Never
    // used" KPI counts active + zero-call skills, so it should report 1.
    const USAGE_SKILLS: AgentSkill[] = [
          { name: 'used-skill', description: 'used', state: 'active', dir: 'ops', fileCount: 1 },
          { name: 'unused-skill', description: 'never run', state: 'active', dir: 'ops', fileCount: 1 },
          { name: 'draft-one', description: 'draft', state: 'draft', dir: 'tools', fileCount: 1 },
    ];

    const seedUsage = () => {
      useRegistryStore.setState({ skills: USAGE_SKILLS });
      vi.mocked(fetchSkillUsage).mockResolvedValueOnce({
        observedSince: '2026-05-01T00:00:00Z',
        skills: { 'used-skill': { calls: 5, lastCalledAt: '2026-05-26T00:00:00Z' } },
      });
    };

    it('shows a "Never used" KPI counting active zero-call skills', async () => {
      seedUsage();
      renderAt('/library');
      // used-skill has calls; unused-skill is active with none → count 1.
      expect(await screen.findByRole('button', { name: 'Never used (1)' })).toBeInTheDocument();
    });

    it('applies ?usage=unused and filters to unused active skills on KPI click', async () => {
      seedUsage();
      let currentSearch = '';
      renderAt('/library', (s) => { currentSearch = s; });

      fireEvent.click(await screen.findByRole('button', { name: 'Never used (1)' }));
      await waitFor(() => expect(currentSearch).toContain('usage=unused'));
      // Only the unused active skill remains; the used one is filtered out.
      expect(screen.getByText('unused-skill')).toBeInTheDocument();
      expect(screen.queryByText('used-skill')).not.toBeInTheDocument();
      // The draft is not active, so it is excluded too.
      expect(screen.queryByText('draft-one')).not.toBeInTheDocument();
    });

    it('shows a removable usage chip that clears ?usage', async () => {
      seedUsage();
      let currentSearch = '?usage=unused';
      renderAt('/library?usage=unused', (s) => { currentSearch = s; });

      fireEvent.click(await screen.findByRole('button', { name: /clear usage filter/i }));
      await waitFor(() => expect(currentSearch).not.toContain('usage='));
    });

    it('orders equal usage timestamps by call count when order is ascending', async () => {
      useRegistryStore.setState({
        skills: [
          { name: 'many-calls', description: '', state: 'active', dir: 'ops', fileCount: 1 },
          { name: 'few-calls', description: '', state: 'active', dir: 'ops', fileCount: 1 },
          { name: 'older', description: '', state: 'active', dir: 'ops', fileCount: 1 },
        ] as AgentSkill[],
      });
      vi.mocked(fetchSkillUsage).mockResolvedValueOnce({
        observedSince: '2026-01-01T00:00:00Z',
        skills: {
          'many-calls': { calls: 9, lastCalledAt: '2026-05-01T00:00:00Z' },
          'few-calls': { calls: 1, lastCalledAt: '2026-05-01T00:00:00Z' },
          older: { calls: 4, lastCalledAt: '2026-04-01T00:00:00Z' },
        },
      });
      renderAt('/library?view=table&sort=usage&order=asc');
      await waitFor(() => {
        const names = screen
          .getAllByRole('row')
          .slice(1)
          .map((row) => row.querySelector('td:nth-child(3) button')?.textContent);
        expect(names).toEqual(['older', 'few-calls', 'many-calls']);
      });
    });

    it('orders usage descending under ?sort=usage', async () => {
      useRegistryStore.setState({
        skills: [
          { name: 'many-calls', description: '', state: 'active', dir: 'ops', fileCount: 1 },
          { name: 'few-calls', description: '', state: 'active', dir: 'ops', fileCount: 1 },
          { name: 'never-used', description: '', state: 'active', dir: 'ops', fileCount: 1 },
        ] as AgentSkill[],
      });
      vi.mocked(fetchSkillUsage).mockResolvedValueOnce({
        observedSince: '2026-01-01T00:00:00Z',
        skills: {
          'many-calls': { calls: 9, lastCalledAt: '2026-05-01T00:00:00Z' },
          'few-calls': { calls: 1, lastCalledAt: '2026-05-01T00:00:00Z' },
        },
      });
      renderAt('/library?view=table&sort=usage');
      await waitFor(() => {
        const names = screen
          .getAllByRole('row')
          .slice(1)
          .map((row) => row.querySelector('td:nth-child(3) button')?.textContent);
        expect(names).toEqual(['many-calls', 'few-calls', 'never-used']);
      });
    });

    it('renders a sortable "Last used" column in the table when usage exists', async () => {
      seedUsage();
      renderAt('/library?view=table');
      // Scope to the column header (a "Last used" sort button also appears in
      // the SortControl, so an unscoped button query would match two elements).
      expect(await screen.findByRole('columnheader', { name: /last used/i })).toBeInTheDocument();
    });

    it('hides all usage UI when the usage endpoint is unavailable', async () => {
      useRegistryStore.setState({ skills: USAGE_SKILLS });
      vi.mocked(fetchSkillUsage).mockRejectedValueOnce(new Error('no accumulator'));
      renderAt('/library?view=table');

      // The state KPIs still render, but the usage KPI and column never appear.
      expect(await screen.findByRole('button', { name: 'Active (2)' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /never used/i })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /last used/i })).not.toBeInTheDocument();
    });

    // A freshly started gateway reports an empty map over a window minutes old.
    // Read literally that says "nothing has ever been called", which would make
    // "Never used" equal the whole active catalog and let one Select all plus
    // Disable take the library down. The KPI must withhold the count instead.
    describe('cold tracking window', () => {
      const seedColdUsage = (observedSince: string | null = new Date().toISOString()) => {
        useRegistryStore.setState({ skills: USAGE_SKILLS });
        vi.mocked(fetchSkillUsage).mockResolvedValue({ observedSince, skills: {} });
      };

      it('renders the Never used KPI without a count and inert', async () => {
        seedColdUsage();
        renderAt('/library');

        // Present (usage is available) but nameless of any number, and disabled.
        const kpi = await screen.findByRole('button', { name: 'Never used' });
        expect(kpi).toHaveAttribute('aria-disabled', 'true');
        expect(kpi).not.toHaveAttribute('title');
        expect(screen.queryByRole('button', { name: /never used \(\d+\)/i })).not.toBeInTheDocument();
      });

      it('explains the withheld count in the KPI tooltip', async () => {
        seedColdUsage();
        renderAt('/library');
        const kpi = await screen.findByRole('button', { name: 'Never used' });
        expect(kpi).toHaveAccessibleDescription(/tracking started/i);
        fireEvent.click(kpi);
        expect(kpi).not.toHaveAttribute('aria-pressed', 'true');
      });

      it('treats a null observedSince as cold rather than as epoch zero', async () => {
        seedColdUsage(null);
        renderAt('/library');
        expect(await screen.findByRole('button', { name: 'Never used' })).toHaveAttribute('aria-disabled', 'true');
      });

      it('leaves a stale ?usage=unused inert instead of selecting the whole catalog', async () => {
        seedColdUsage();
        renderAt('/library?usage=unused');

        // Every active skill stays visible: the facet did not narrow anything.
        expect(await screen.findByText('used-skill')).toBeInTheDocument();
        expect(screen.getByText('unused-skill')).toBeInTheDocument();
        expect(screen.getByText('draft-one')).toBeInTheDocument();
      });

      it('shows the tracking-window caveat in the bulk action bar', async () => {
        seedColdUsage();
        renderAt('/library?group=none');
        fireEvent.click(await screen.findByRole('checkbox', { name: 'Select used-skill' }));
        const bar = await screen.findByRole('region', { name: 'Bulk actions' });
        expect(bar).toHaveTextContent(/have not been observed yet/i);
      });

      it('confirms before a bulk disable instead of firing on one click', async () => {
        seedColdUsage();
        renderAt('/library?group=none');
        fireEvent.click(await screen.findByRole('checkbox', { name: 'Select used-skill' }));
        fireEvent.click(await screen.findByRole('button', { name: /^disable$/i }));

        // Nothing is written until the dialog is confirmed.
        expect(setRegistrySkillsBatch).not.toHaveBeenCalled();
        fireEvent.click(await screen.findByRole('button', { name: /disable 1 skill/i }));
        await waitFor(() => expect(setRegistrySkillsBatch).toHaveBeenCalledWith([
          { name: 'used-skill', state: 'disabled' },
        ]));
      });

      it('renders the count normally once the window is older than a day', async () => {
        useRegistryStore.setState({ skills: USAGE_SKILLS });
        vi.mocked(fetchSkillUsage).mockResolvedValue({
          observedSince: new Date(Date.now() - 48 * 60 * 60 * 1000).toISOString(),
          skills: { 'used-skill': { calls: 5, lastCalledAt: '2026-05-26T00:00:00Z' } },
        });
        renderAt('/library');

        const kpi = await screen.findByRole('button', { name: 'Never used (1)' });
        expect(kpi).toBeEnabled();
      });
    });
  });

  describe('import from Library', () => {
    it('opens the skill import wizard directly from the header', () => {
      renderAt('/library');
      fireEvent.click(screen.getByRole('button', { name: /import/i }));
      // Presets the resource type, so the generic type-picker step is skipped.
      expect(useWizardStore.getState().isOpen).toBe(true);
      expect(useWizardStore.getState().selectedType).toBe('skill');
    });
  });

  describe('select mode', () => {
    it('pins the checkboxes visible without any selection', async () => {
      renderAt('/library?group=none');
      const box = screen.getByRole('checkbox', { name: 'Select incident-triage' });
      // Hover-reveal by default.
      expect(box.className).toContain('opacity-0');

      fireEvent.click(screen.getByRole('button', { name: /show selection checkboxes/i }));
      await waitFor(() =>
        expect(screen.getByRole('checkbox', { name: 'Select incident-triage' }).className)
          .not.toContain('opacity-0'),
      );
      expect(useUIStore.getState().libraryPrefs.selectMode).toBe(true);
    });

    it('leaves checkboxes reachable with the toggle off', () => {
      renderAt('/library?group=none');
      fireEvent.click(screen.getByRole('checkbox', { name: 'Select incident-triage' }));
      expect(screen.getByText('1 selected')).toBeInTheDocument();
    });
  });

  describe('stale usage facet', () => {
    const STALE_SKILLS: AgentSkill[] = [
      { name: 'fresh-skill', description: 'used today', state: 'active', dir: 'ops', fileCount: 1 },
      { name: 'idle-skill', description: 'used long ago', state: 'active', dir: 'ops', fileCount: 1 },
      { name: 'virgin-skill', description: 'never run', state: 'active', dir: 'ops', fileCount: 1 },
    ] as AgentSkill[];

    const daysAgo = (n: number) => new Date(Date.now() - n * 24 * 60 * 60 * 1000).toISOString();

    // Tracking for 90 days, so a 7d or 30d question is answerable.
    const seedMatureUsage = () => {
      useRegistryStore.setState({ skills: STALE_SKILLS });
      vi.mocked(fetchSkillUsage).mockResolvedValue({
        observedSince: daysAgo(90),
        skills: {
          'fresh-skill': { calls: 5, lastCalledAt: daysAgo(1) },
          'idle-skill': { calls: 2, lastCalledAt: daysAgo(45) },
        },
      });
    };

    it('counts active skills idle beyond the window', async () => {
      seedMatureUsage();
      renderAt('/library');
      // idle-skill only: fresh-skill is recent, virgin-skill never ran (that is
      // the never-used axis, not this one).
      expect(await screen.findByRole('button', { name: 'Stale (1)' })).toBeInTheDocument();
    });

    it('filters to the idle skill on ?usage=stale', async () => {
      seedMatureUsage();
      renderAt('/library?usage=stale');
      expect(await screen.findByText('idle-skill')).toBeInTheDocument();
      expect(screen.queryByText('fresh-skill')).not.toBeInTheDocument();
      expect(screen.queryByText('virgin-skill')).not.toBeInTheDocument();
    });

    it('re-counts when the window changes', async () => {
      seedMatureUsage();
      renderAt('/library');
      await screen.findByRole('button', { name: 'Stale (1)' });

      // At 30 days the 45-day-idle skill still qualifies; drop to 24 hours and
      // the 1-day-old call qualifies too.
      fireEvent.click(screen.getByRole('button', { name: '24 hours' }));
      expect(await screen.findByRole('button', { name: 'Stale (2)' })).toBeInTheDocument();
    });

    it('round-trips the window through ?window= with the default omitted', async () => {
      seedMatureUsage();
      let currentSearch = '';
      renderAt('/library', (s) => { currentSearch = s; });
      await screen.findByRole('button', { name: /^stale/i });

      fireEvent.click(screen.getByRole('button', { name: '30 days' }));
      await waitFor(() => expect(currentSearch).toContain('window=30d'));
      fireEvent.click(screen.getByRole('button', { name: '7 days' }));
      await waitFor(() => expect(currentSearch).not.toContain('window='));
    });

    // The second unknowability condition, independent of the cold-window gate:
    // a 30-day question cannot be answered by three days of tracking.
    it('withholds the count when the window exceeds the tracking period', async () => {
      useRegistryStore.setState({ skills: STALE_SKILLS });
      vi.mocked(fetchSkillUsage).mockResolvedValue({
        observedSince: daysAgo(3),
        skills: { 'idle-skill': { calls: 2, lastCalledAt: daysAgo(2) } },
      });
      renderAt('/library?window=30d');

      const kpi = await screen.findByRole('button', { name: 'Stale' });
      expect(kpi).toHaveAttribute('aria-disabled', 'true');
      expect(kpi).not.toHaveAttribute('title');
      expect(kpi).toHaveAccessibleDescription(/less than 30 days/i);
      fireEvent.click(kpi);
      fireEvent.keyDown(kpi, { key: 'Enter' });
      fireEvent.click(kpi);
      expect(kpi).not.toHaveAttribute('aria-pressed', 'true');
    });

    it('leaves ?usage=stale inert when the window exceeds the tracking period', async () => {
      useRegistryStore.setState({ skills: STALE_SKILLS });
      vi.mocked(fetchSkillUsage).mockResolvedValue({
        observedSince: daysAgo(3),
        skills: { 'idle-skill': { calls: 2, lastCalledAt: daysAgo(2) } },
      });
      renderAt('/library?usage=stale&window=30d');

      // Nothing is filtered out: the facet cannot make a claim.
      expect(await screen.findByText('fresh-skill')).toBeInTheDocument();
      expect(screen.getByText('idle-skill')).toBeInTheDocument();
      expect(screen.getByText('virgin-skill')).toBeInTheDocument();
    });

    it('withholds the count on a cold gateway', async () => {
      useRegistryStore.setState({ skills: STALE_SKILLS });
      vi.mocked(fetchSkillUsage).mockResolvedValue({
        observedSince: new Date().toISOString(),
        skills: {},
      });
      renderAt('/library');
      expect(await screen.findByRole('button', { name: 'Stale' })).toHaveAttribute('aria-disabled', 'true');
    });
  });

  describe('sync sources button', () => {
    it('is hidden when no sources are imported', () => {
      useRegistryStore.setState({ skills: SAMPLE_SKILLS, sources: [] });
      renderAt('/library');
      expect(screen.queryByRole('button', { name: /sync sources/i })).not.toBeInTheDocument();
    });

    it('renders as a low-emphasis icon button when sources have no pending updates', () => {
      useRegistryStore.setState({ skills: SAMPLE_SKILLS, sources: SAMPLE_SOURCES });
      renderAt('/library');
      const btn = screen.getByRole('button', { name: /sync sources from git/i });
      expect(btn).toBeInTheDocument();
      // Quiet variant has no update-count label in its accessible name.
      expect(btn.textContent).not.toMatch(/\d+\s+update/i);
    });

    it('morphs to "Sync sources (N updates)" when sources have updateAvailable', () => {
      const sourcesWithUpdates: SkillSourceStatus[] = [
        { ...SAMPLE_SOURCES[0], updateAvailable: true },
        {
          name: 'other',
          repo: 'https://github.com/other/skills',
          autoUpdate: false,
          updateInterval: '',
          updateAvailable: true,
          skills: [],
        },
      ];
      useRegistryStore.setState({ skills: SAMPLE_SKILLS, sources: sourcesWithUpdates });
      renderAt('/library');
      expect(screen.getByRole('button', { name: /sync sources, 2 updates available/i })).toBeInTheDocument();
      expect(screen.getByText('Sync sources (2 updates)')).toBeInTheDocument();
    });

    it('calls syncAllSources on click and toasts the no-change summary', async () => {
      useRegistryStore.setState({ skills: SAMPLE_SKILLS, sources: SAMPLE_SOURCES });
      renderAt('/library');
      fireEvent.click(screen.getByRole('button', { name: /sync sources from git/i }));
      await waitFor(() => expect(syncAllSources).toHaveBeenCalled());
      await waitFor(() =>
        expect(showToast).toHaveBeenCalledWith('success', 'All sources up to date'),
      );
    });

    it('toasts the happy-path summary when skills were updated', async () => {
      vi.mocked(syncAllSources).mockResolvedValueOnce({
        sources: [
          { name: 'acme-skills', repo: 'https://github.com/acme/skills', skills: [{ skill: 'draft-summarizer', imported: 1 }] },
        ],
        syncedSources: 1,
        updatedSkills: 1,
        failedSources: 0,
        pinnedSources: 0,
      });
      useRegistryStore.setState({ skills: SAMPLE_SKILLS, sources: SAMPLE_SOURCES });
      renderAt('/library');
      fireEvent.click(screen.getByRole('button', { name: /sync sources from git/i }));
      await waitFor(() =>
        expect(showToast).toHaveBeenCalledWith('success', 'Sync complete: 1 updated'),
      );
    });

    it('warns and exposes a Details action when any source failed', async () => {
      vi.mocked(syncAllSources).mockResolvedValueOnce({
        sources: [
          { name: 'acme-skills', repo: 'https://github.com/acme/skills', skills: [{ skill: 'draft-summarizer', imported: 1 }] },
          { name: 'broken', repo: 'https://github.com/broken/repo', error: 'authentication required' },
        ],
        syncedSources: 1,
        updatedSkills: 1,
        failedSources: 1,
        pinnedSources: 0,
      });
      useRegistryStore.setState({ skills: SAMPLE_SKILLS, sources: SAMPLE_SOURCES });
      renderAt('/library');
      fireEvent.click(screen.getByRole('button', { name: /sync sources from git/i }));
      await waitFor(() =>
        expect(showToast).toHaveBeenCalledWith(
          'warning',
          'Synced 1 of 2 sources. 1 failed',
          expect.objectContaining({ action: expect.objectContaining({ label: 'Details' }) }),
        ),
      );
    });
  });

  describe('Global Context segment routing', () => {
    it('renders the Context segment on /library?kind=context with Global Context pressed', async () => {
      renderAt('/library?kind=context');
      expect(await screen.findByLabelText('Canonical global context')).toBeInTheDocument();
      const btn = screen.getByRole('button', { name: 'Global Context' });
      expect(btn).toHaveAttribute('aria-pressed', 'true');
    });

    it('leaves /library?kind=context&selected=x unchanged when Escape is pressed', async () => {
      let latestSearch = '';
      renderAt('/library?kind=context&selected=x', (search) => {
        latestSearch = search;
      });
      await screen.findByLabelText('Canonical global context');
      expect(latestSearch).toBe('?kind=context&selected=x');

      fireEvent.keyDown(window, { key: 'Escape' });
      expect(latestSearch).toBe('?kind=context&selected=x');
    });

    it.each([
      ['Skills', '/library'],
      ['Agents', '/library?kind=agent'],
      ['Hooks', '/library?kind=hook'],
      ['Packs', '/library?kind=pack'],
      ['Proposals', '/library?kind=proposal'],
    ])('exposes a Global Context switch button on the %s segment', async (_name, url) => {
      let latestSearch = '';
      renderAt(url, (search) => {
        latestSearch = search;
      });
      const btn = screen.getByRole('button', { name: 'Global Context' });
      expect(btn).toHaveAttribute('aria-pressed', 'false');
      fireEvent.click(btn);
      await waitFor(() => expect(latestSearch).toBe('?kind=context'));
      expect(await screen.findByLabelText('Canonical global context')).toBeInTheDocument();
    });

    it.each([
      ['Skills', '/library'],
      ['Agents', '/library?kind=agent'],
      ['Hooks', '/library?kind=hook'],
      ['Packs', '/library?kind=pack'],
      ['Proposals', '/library?kind=proposal'],
    ])('registers a Library: View Context command on the %s segment', async (_name, url) => {
      let latestSearch = '';
      function PaletteRunner() {
        const { commands } = useCommandRegistry();
        const cmd = commands.find((c) => c.label === 'Library: View Context');
        return cmd ? (
          <button data-testid="run-view-context" onClick={cmd.onSelect}>
            run
          </button>
        ) : null;
      }
      render(
        <CommandRegistryProvider>
          <MemoryRouter initialEntries={[url]}>
            <Routes>
              <Route
                path="/library"
                element={
                  <>
                    <LibraryWorkspace />
                    <LocationProbe onChange={(s) => { latestSearch = s; }} />
                    <PaletteRunner />
                  </>
                }
              />
            </Routes>
          </MemoryRouter>
        </CommandRegistryProvider>,
      );
      const trigger = await screen.findByTestId('run-view-context');
      fireEvent.click(trigger);
      await waitFor(() => expect(latestSearch).toBe('?kind=context'));
    });
  });

  describe('Skills header collapse after a kind switch', () => {
    function rect(width: number): DOMRect {
      return {
        width,
        height: 40,
        x: 0,
        y: 0,
        top: 0,
        left: 0,
        right: width,
        bottom: 40,
        toJSON: () => ({}),
      } as DOMRect;
    }

    afterEach(() => {
      vi.restoreAllMocks();
    });

    it('collapses secondary actions when Skills is opened from another segment', () => {
      vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(rect(400));
      renderAt('/library?kind=agent');

      fireEvent.click(screen.getByRole('button', { name: 'Skills' }));

      expect(screen.getByRole('button', { name: 'More actions' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Import' })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Refresh' })).not.toBeInTheDocument();
      expect(screen.getByRole('button', { name: /New Skill/ })).toBeInTheDocument();
    });

    it('remeasures the row after leaving Skills and returning', () => {
      const box = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(rect(1200));
      renderAt('/library');
      expect(screen.queryByRole('button', { name: 'More actions' })).not.toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Import' })).toBeInTheDocument();

      fireEvent.click(screen.getByRole('button', { name: 'Agents' }));
      box.mockReturnValue(rect(400));
      fireEvent.click(screen.getByRole('button', { name: 'Skills' }));

      expect(screen.getByRole('button', { name: 'More actions' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Import' })).not.toBeInTheDocument();
    });
  });

  describe('bulk confirms and delete results', () => {
    beforeEach(() => {
      vi.mocked(deleteRegistrySkill).mockReset();
      vi.mocked(deleteRegistrySkill).mockResolvedValue(undefined);
      vi.mocked(fetchRegistrySkills).mockResolvedValue(SAMPLE_SKILLS);
    });

    async function selectAll() {
      for (const name of ['incident-triage', 'draft-summarizer', 'disabled-skill']) {
        fireEvent.click(screen.getByRole('checkbox', { name: `Select ${name}` }));
      }
      expect(await screen.findByText('3 selected')).toBeInTheDocument();
    }

    it('shows a hidden count only when the filter hides a selection', async () => {
      renderAt('/library?group=none');
      await selectAll();
      expect(screen.queryByText(/not shown by the current filter/)).not.toBeInTheDocument();

      fireEvent.change(screen.getByRole('textbox', { name: 'Search skills' }), {
        target: { value: 'incident' },
      });
      const bar = await screen.findByRole('region', { name: 'Bulk actions' });
      expect(bar).toHaveTextContent('3 selected, 2 not shown by the current filter');
    });

    it('lists every selected skill in the disable and delete confirms', async () => {
      renderAt('/library?group=none');
      await selectAll();
      fireEvent.change(screen.getByRole('textbox', { name: 'Search skills' }), {
        target: { value: 'incident' },
      });
      fireEvent.click(await screen.findByRole('button', { name: 'Disable' }));
      const disableList = await screen.findByRole('list', { name: 'Skills to disable' });
      expect(within(disableList).getAllByRole('listitem').map((item) => item.textContent)).toEqual([
        'disabled-skill (not shown)',
        'draft-summarizer (not shown)',
        'incident-triage',
      ]);
      expect(screen.getByText('2 of these are not shown by the current filter.')).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));

      fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
      const deleteList = await screen.findByRole('list', { name: 'Skills to delete' });
      expect(within(deleteList).getByText('draft-summarizer')).toBeInTheDocument();
      expect(within(deleteList).getByText(/disabled-skill/)).toHaveTextContent('(not shown)');
      expect(screen.getByText('This action cannot be undone.')).toBeInTheDocument();
    });

    it('names a failed delete, keeps that skill selected, and refreshes', async () => {
      vi.mocked(deleteRegistrySkill).mockImplementation(async (name) => {
        if (name === 'disabled-skill') throw new Error('disk full');
      });
      renderAt('/library?group=none');
      await selectAll();
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
      fireEvent.click(await screen.findByRole('button', { name: 'Delete 3 skills' }));

      await waitFor(() =>
        expect(showToast).toHaveBeenCalledWith(
          'error',
          'Deleted 2 of 3 skills. Failed: disabled-skill',
          expect.objectContaining({ detail: expect.stringContaining('disabled-skill: Delete failed: disk full.') }),
        ),
      );
      expect(await screen.findByText('1 selected')).toBeInTheDocument();
      expect(screen.getByRole('checkbox', { name: 'Deselect disabled-skill' })).toBeInTheDocument();
      expect(screen.queryByRole('checkbox', { name: 'Deselect incident-triage' })).not.toBeInTheDocument();
      expect(fetchRegistrySkills).toHaveBeenCalled();
    });

    it('clears the inspected skill from the URL when the bulk delete removes it', async () => {
      let currentSearch = '?group=none&selected=incident-triage';
      renderAt('/library?group=none&selected=incident-triage', (search) => {
        currentSearch = search;
      });
      await selectAll();
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
      fireEvent.click(await screen.findByRole('button', { name: 'Delete 3 skills' }));
      await waitFor(() => expect(currentSearch).not.toContain('selected='));
      expect(showToast).toHaveBeenCalledWith('success', 'Deleted 3 skills');
      await waitFor(() => expect(screen.queryByRole('region', { name: 'Bulk actions' })).not.toBeInTheDocument());
    });

    it('treats cancellations as not deleted and not failed', async () => {
      const aborted = new DOMException('aborted', 'AbortError');
      vi.mocked(deleteRegistrySkill).mockImplementation(async (name) => {
        if (name === 'draft-summarizer' || name === 'disabled-skill') throw aborted;
      });
      renderAt('/library?group=none');
      await selectAll();
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
      fireEvent.click(await screen.findByRole('button', { name: 'Delete 3 skills' }));
      await waitFor(() => expect(showToast).toHaveBeenCalledWith('success', 'Deleted 1 of 3 skills'));
      expect(showToast).not.toHaveBeenCalledWith('error', expect.anything(), expect.anything());
      expect(await screen.findByText('2 selected')).toBeInTheDocument();

      vi.mocked(showToast).mockClear();
      vi.mocked(deleteRegistrySkill).mockImplementation(async (name) => {
        if (name === 'disabled-skill') throw aborted;
        if (name === 'draft-summarizer') throw new Error('disk full');
      });
      fireEvent.click(screen.getByRole('checkbox', { name: 'Select incident-triage' }));
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
      fireEvent.click(await screen.findByRole('button', { name: 'Delete 3 skills' }));
      await waitFor(() =>
        expect(showToast).toHaveBeenCalledWith(
          'error',
          'Deleted 1 of 3 skills. Failed: draft-summarizer',
          expect.objectContaining({ detail: expect.not.stringContaining('disabled-skill') }),
        ),
      );
      expect(await screen.findByText('2 selected')).toBeInTheDocument();
    });
  });

  describe('empty registry actions', () => {
    it('offers New skill and Import from git', () => {
      useRegistryStore.setState({ skills: [], error: null, status: { totalSkills: 0, activeSkills: 0 } });
      renderAt('/library');
      expect(screen.getByText('Create a skill or import one from a git repository.')).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: 'New skill' }));
      expect(screen.getByTestId('skill-editor')).toBeInTheDocument();
      expect(screen.getByTestId('editing-skill-name')).toHaveTextContent('');
    });

    it('opens the skill import wizard from the empty state', () => {
      useRegistryStore.setState({ skills: [], error: null, status: { totalSkills: 0, activeSkills: 0 } });
      renderAt('/library');
      fireEvent.click(screen.getByRole('button', { name: 'Import from git' }));
      expect(useWizardStore.getState().isOpen).toBe(true);
      expect(useWizardStore.getState().selectedType).toBe('skill');
    });
  });

  describe('findings link', () => {
    it('navigates to the skill findings view in Pins', async () => {
      useRegistryStore.setState({
        skills: [{
          ...SAMPLE_SKILLS[0],
          governance: { findingsCount: 2, maxFindingSeverity: 'warn' },
        }],
      });
      let location = '';
      render(
        <CommandRegistryProvider>
          <MemoryRouter initialEntries={['/library?group=none&selected=incident-triage']}>
            <Routes>
              <Route path="/library" element={<LibraryWorkspace />} />
              <Route path="/pins" element={<LocationProbe onChange={(search) => { location = search; }} />} />
            </Routes>
            <LocationProbe onChange={() => {}} />
          </MemoryRouter>
        </CommandRegistryProvider>,
      );
      const findings = await screen.findByText('Findings');
      fireEvent.click(within(findings.closest('div')!).getByRole('button', { name: 'Review in Pins' }));
      await waitFor(() => expect(location).toContain('kind=skill'));
      expect(location).toContain('skill=incident-triage');
      expect(location).toContain('view=findings');
    });
  });

  describe('list keys', () => {
    it('focuses search on / and opens a new skill on n', () => {
      renderAt('/library?group=none');
      fireEvent.keyDown(document.body, { key: '/' });
      expect(screen.getByRole('textbox', { name: 'Search skills' })).toHaveFocus();
      (document.activeElement as HTMLElement).blur();
      fireEvent.keyDown(document.body, { key: 'n' });
      expect(screen.getByTestId('skill-editor')).toBeInTheDocument();
    });

    it('does not handle list keys while the skill editor is open', () => {
      let currentSearch = '';
      renderAt('/library?group=none', (search) => { currentSearch = search; });
      fireEvent.keyDown(document.body, { key: 'n' });
      expect(screen.getByTestId('skill-editor')).toBeInTheDocument();
      // The editor stub is not aria-modal. These keys stay inert only because
      // the Skills hook is disabled while the editor is open.
      expect(fireEvent.keyDown(document.body, { key: 'j' })).toBe(true);
      expect(fireEvent.keyDown(document.body, { key: 'k' })).toBe(true);
      expect(fireEvent.keyDown(document.body, { key: '/' })).toBe(true);
      expect(fireEvent.keyDown(document.body, { key: 'n' })).toBe(true);
      expect(currentSearch).not.toContain('selected=');
      expect(screen.getByRole('textbox', { name: 'Search skills' })).not.toHaveFocus();
      expect(screen.getByTestId('skill-editor')).toBeInTheDocument();
    });

    it('does not handle n or j while a confirm dialog is open', async () => {
      let currentSearch = '';
      renderAt('/library?group=none', (search) => { currentSearch = search; });
      fireEvent.click(screen.getByRole('checkbox', { name: 'Select incident-triage' }));
      fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));
      expect(await screen.findByRole('alertdialog')).toBeInTheDocument();
      expect(fireEvent.keyDown(document.body, { key: 'j' })).toBe(true);
      expect(fireEvent.keyDown(document.body, { key: 'n' })).toBe(true);
      expect(currentSearch).not.toContain('selected=');
      expect(screen.queryByTestId('skill-editor')).not.toBeInTheDocument();
    });

    it('follows on-screen card order when grouped by source', async () => {
      useRegistryStore.setState({ skills: SAMPLE_SKILLS, sources: SAMPLE_SOURCES });
      let currentSearch = '';
      renderAt('/library', (search) => { currentSearch = search; });
      fireEvent.keyDown(document.body, { key: 'j' });
      await waitFor(() => expect(currentSearch).toContain('selected=disabled-skill'));
      fireEvent.keyDown(document.body, { key: 'j' });
      await waitFor(() => expect(currentSearch).toContain('selected=incident-triage'));
      fireEvent.keyDown(document.body, { key: 'j' });
      await waitFor(() => expect(currentSearch).toContain('selected=draft-summarizer'));
    });

    it('scrolls the newly selected card and not the open file button', async () => {
      const scrolled: Element[] = [];
      vi.spyOn(HTMLElement.prototype, 'scrollIntoView').mockImplementation(function (this: HTMLElement) {
        scrolled.push(this);
      });
      vi.mocked(fetchSkillFiles).mockResolvedValue([{ path: 'scripts/notes.md', size: 12, isDir: false }]);
      vi.mocked(fetchSkillFile).mockResolvedValue('notes');
      renderAt('/library?group=none&selected=incident-triage');
      fireEvent.click(await screen.findByRole('tab', { name: 'Files' }));
      fireEvent.click(await screen.findByRole('button', { name: 'notes.md' }));
      expect(await screen.findByRole('region', { name: 'Preview of scripts/notes.md' })).toBeInTheDocument();
      const fileButton = screen.getByRole('button', { name: 'notes.md' });
      expect(fileButton).toHaveAttribute('aria-current', 'true');
      scrolled.length = 0;
      fireEvent.keyDown(document.body, { key: 'j' });
      await waitFor(() => expect(scrolled.length).toBeGreaterThan(0));
      expect(scrolled).not.toContain(fileButton);
      expect(scrolled[0]?.getAttribute('aria-current')).toBe('true');
      expect(scrolled[0]).not.toBe(fileButton);
    });
  });
});
