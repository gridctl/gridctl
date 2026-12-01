import { describe, it, expect, beforeEach, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import '@testing-library/jest-dom';
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react';
import { MemoryRouter, useLocation } from 'react-router';
import { CommandRegistryProvider } from '../hooks/useCommandRegistry';
import { LibraryWorkspace } from '../components/workspaces/LibraryWorkspace';
import { AgentsWorkspace } from '../components/registry/agents/AgentsWorkspace';
import { HooksWorkspace } from '../components/registry/hooks/HooksWorkspace';
import { PacksWorkspace } from '../components/registry/packs/PacksWorkspace';
import { ProposalsWorkspace } from '../components/registry/proposals/ProposalsWorkspace';
import { requestGatewayPoll } from '../hooks/usePolling';
import { showToast } from '../components/ui/Toast';
import { useRegistryStore } from '../stores/useRegistryStore';
import { usePinsStore } from '../stores/usePinsStore';
import {
  fetchAgentProjectionStatus,
  fetchHookProjectionStatus,
  fetchPackDetail,
  fetchPacks,
  fetchProposal,
  fetchProposals,
  fetchRegistryAgents,
  fetchRegistryHook,
  fetchRegistryHooks,
} from '../lib/api';
import type { AgentSkill, Proposal, ProposalList, RegistryAgent, RegistryHook } from '../types';
import type { PackListItem } from '../lib/api';

vi.mock('../hooks/usePolling', () => ({
  requestGatewayPoll: vi.fn(),
  usePolling: () => ({ refresh: vi.fn() }),
}));

vi.mock('../components/ui/Toast', () => ({
  showToast: vi.fn(),
  ToastContainer: () => null,
}));

vi.mock('../lib/api', async () => {
  const actual = await vi.importActual<typeof import('../lib/api')>('../lib/api');
  return {
    ...actual,
    fetchRegistryStatus: vi.fn().mockResolvedValue({ totalSkills: 0, activeSkills: 0 }),
    fetchRegistrySkills: vi.fn().mockResolvedValue([]),
    fetchSkillSources: vi.fn().mockResolvedValue([]),
    fetchSkillUsage: vi.fn().mockResolvedValue({ observedSince: null, skills: {} }),
    fetchSkillFiles: vi.fn().mockResolvedValue([]),
    fetchRegistrySkill: vi.fn().mockResolvedValue({ name: 'incident-triage', description: '', state: 'active', fileCount: 0, body: '' }),
    fetchPacks: vi.fn().mockResolvedValue([]),
    fetchPackDetail: vi.fn(),
    fetchProposals: vi.fn().mockResolvedValue({ schema_version: 1, proposals: [], skipped: [], truncated: false }),
    fetchProposal: vi.fn(),
    fetchRegistryAgents: vi.fn().mockResolvedValue([]),
    fetchRegistryAgent: vi.fn(),
    fetchAgentProjectionStatus: vi.fn().mockResolvedValue([]),
    fetchRegistryHooks: vi.fn().mockResolvedValue({ hooks: [], unsupported_clients: [] }),
    fetchRegistryHook: vi.fn(),
    fetchHookProjectionStatus: vi.fn().mockResolvedValue([]),
    fetchGlobalContext: vi.fn().mockResolvedValue({
      canonical: { path: '/tmp/AGENTS.md', exists: true, content: '# Rules\n' },
      needs_sync: false,
      clients: [],
    }),
  };
});

vi.mock('../components/registry/SkillEditor', () => ({
  SkillEditor: () => null,
}));

const LATE = `${'x'.repeat(80)}zebrafinch`;

const skills: AgentSkill[] = [
  { name: 'incident-triage', description: 'triage incidents', state: 'active', dir: 'ops', fileCount: 1 },
  { name: 'late-skill', description: LATE, state: 'active', dir: 'ops', fileCount: 1 },
];

const agents: RegistryAgent[] = [
  { name: 'code-reviewer', description: 'Reviews code' },
  { name: 'late-agent', description: LATE },
];

const hooks: RegistryHook[] = [
  { name: 'block-force-push', description: 'Deny force push', dialect: 'claude-code', events: ['PreToolUse'], scripts: 1, pin_status: 'pinned' },
  { name: 'late-hook', description: LATE, dialect: 'claude-code', events: ['PreToolUse'], scripts: 1, pin_status: 'pinned' },
];

function pack(name: string, description: string): PackListItem {
  return {
    name,
    version: '1.0.0',
    description,
    origin: { source: name, repo: `https://example.test/${name}` },
    counts: { skills: 1, agents: 0, rules: 0, wiring: false },
    applied: true,
    needs_attention: false,
  };
}

const packs = [pack('team-pack', 'Team conventions'), pack('late-pack', LATE)];

function proposal(id: string, target: string, path: Proposal['path']): Proposal {
  return {
    id,
    version: '1',
    kind: 'skill',
    target,
    base_hash: 'h2:abc',
    base_current: true,
    diff: '--- a\n+++ b\n',
    classification: 'knowledge',
    prevalence: { sessions: 1, runs: 1 },
    evidence: null,
    created_at: '2026-11-09T14:02:00Z',
    status: 'pending',
    path,
    provenance: { kind: 'local' },
    findings: null,
    verdict: null,
    files: null,
  };
}

const proposals = [
  proposal('p-known', 'incident-triage', 'apply'),
  proposal('p-late', 'late-target', `${LATE}` as Proposal['path']),
];

function proposalList(rows: Proposal[] = proposals): ProposalList {
  return { schema_version: 1, proposals: rows, skipped: [], truncated: false };
}

function LocationProbe() {
  const location = useLocation();
  return <div data-testid="location">{location.pathname + location.search}</div>;
}

function renderAt(node: React.ReactNode, url: string) {
  return render(
    <MemoryRouter initialEntries={[url]}>
      <CommandRegistryProvider>
        {node}
        <LocationProbe />
      </CommandRegistryProvider>
    </MemoryRouter>,
  );
}

interface SegmentCase {
  kind: string;
  plural: string;
  label: string;
  kindLabel: string;
  firstUse: string;
  item: string;
  other: string;
  selected: string;
  renderLoaded: (url: string) => void;
  renderPending: () => void;
  renderEmpty: () => void;
  renderFailed: () => void;
  expectRetry: () => Promise<void>;
}

const segments: SegmentCase[] = [
  {
    kind: 'skill',
    plural: 'skills',
    label: 'Skills',
    kindLabel: 'Skill',
    firstUse: 'No skills registered',
    item: 'incident-triage',
    other: 'late-skill',
    selected: 'incident-triage',
    renderLoaded: (url) => {
      useRegistryStore.setState({ skills, error: null });
      renderAt(<LibraryWorkspace />, url);
    },
    renderPending: () => {
      useRegistryStore.setState({ skills: null, error: null });
      renderAt(<LibraryWorkspace />, '/library');
    },
    renderEmpty: () => {
      useRegistryStore.setState({ skills: [], error: null });
      renderAt(<LibraryWorkspace />, '/library');
    },
    renderFailed: () => {
      useRegistryStore.setState({ skills: null, error: 'boom' });
      renderAt(<LibraryWorkspace />, '/library');
    },
    expectRetry: async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      expect(requestGatewayPoll).toHaveBeenCalled();
    },
  },
  {
    kind: 'agent',
    plural: 'agents',
    label: 'Agents',
    kindLabel: 'Agent',
    firstUse: 'No agents imported',
    item: 'code-reviewer',
    other: 'late-agent',
    selected: 'code-reviewer',
    renderLoaded: (url) => {
      vi.mocked(fetchRegistryAgents).mockResolvedValue(agents);
      vi.mocked(fetchAgentProjectionStatus).mockResolvedValue([]);
      renderAt(<AgentsWorkspace onKindChange={() => {}} />, url);
    },
    renderPending: () => {
      vi.mocked(fetchRegistryAgents).mockReturnValue(new Promise(() => {}));
      useRegistryStore.setState({ agents: null, agentStatuses: null });
      renderAt(<AgentsWorkspace onKindChange={() => {}} />, '/library?kind=agent');
    },
    renderEmpty: () => {
      vi.mocked(fetchRegistryAgents).mockResolvedValue([]);
      useRegistryStore.setState({ agents: null, agentStatuses: null });
      renderAt(<AgentsWorkspace onKindChange={() => {}} />, '/library?kind=agent');
    },
    renderFailed: () => {
      vi.mocked(fetchRegistryAgents).mockRejectedValue(new Error('offline'));
      useRegistryStore.setState({ agents: null, agentStatuses: null });
      renderAt(<AgentsWorkspace onKindChange={() => {}} />, '/library?kind=agent');
    },
    expectRetry: async () => {
      vi.mocked(fetchRegistryAgents).mockResolvedValue(agents);
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      expect(await screen.findByText('code-reviewer')).toBeInTheDocument();
    },
  },
  {
    kind: 'hook',
    plural: 'hooks',
    label: 'Hooks',
    kindLabel: 'Hook',
    firstUse: 'No hooks imported',
    item: 'block-force-push',
    other: 'late-hook',
    selected: 'block-force-push',
    renderLoaded: (url) => {
      vi.mocked(fetchRegistryHooks).mockResolvedValue({ hooks, unsupported_clients: [] });
      renderAt(<HooksWorkspace onKindChange={() => {}} />, url);
    },
    renderPending: () => {
      vi.mocked(fetchRegistryHooks).mockReturnValue(new Promise(() => {}));
      renderAt(<HooksWorkspace onKindChange={() => {}} />, '/library?kind=hook');
    },
    renderEmpty: () => {
      vi.mocked(fetchRegistryHooks).mockResolvedValue({ hooks: [], unsupported_clients: [] });
      renderAt(<HooksWorkspace onKindChange={() => {}} />, '/library?kind=hook');
    },
    renderFailed: () => {
      vi.mocked(fetchRegistryHooks).mockRejectedValue(new Error('offline'));
      renderAt(<HooksWorkspace onKindChange={() => {}} />, '/library?kind=hook');
    },
    expectRetry: async () => {
      vi.mocked(fetchRegistryHooks).mockResolvedValue({ hooks, unsupported_clients: [] });
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      expect(await screen.findByText('block-force-push')).toBeInTheDocument();
    },
  },
  {
    kind: 'pack',
    plural: 'packs',
    label: 'Packs',
    kindLabel: 'Pack',
    firstUse: 'No packs imported',
    item: 'team-pack',
    other: 'late-pack',
    selected: 'team-pack',
    renderLoaded: (url) => {
      vi.mocked(fetchPacks).mockResolvedValue(packs);
      vi.mocked(fetchPackDetail).mockResolvedValue({ info: packs[0], rows: [], needs_attention: false });
      useRegistryStore.setState({ packs: null });
      renderAt(<PacksWorkspace onKindChange={() => {}} />, url);
    },
    renderPending: () => {
      vi.mocked(fetchPacks).mockReturnValue(new Promise(() => {}));
      useRegistryStore.setState({ packs: null });
      renderAt(<PacksWorkspace onKindChange={() => {}} />, '/library?kind=pack');
    },
    renderEmpty: () => {
      vi.mocked(fetchPacks).mockResolvedValue([]);
      useRegistryStore.setState({ packs: null });
      renderAt(<PacksWorkspace onKindChange={() => {}} />, '/library?kind=pack');
    },
    renderFailed: () => {
      vi.mocked(fetchPacks).mockRejectedValue(new Error('offline'));
      useRegistryStore.setState({ packs: null });
      renderAt(<PacksWorkspace onKindChange={() => {}} />, '/library?kind=pack');
    },
    expectRetry: async () => {
      vi.mocked(fetchPacks).mockResolvedValue(packs);
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      expect(await screen.findByText('team-pack')).toBeInTheDocument();
    },
  },
  {
    kind: 'proposal',
    plural: 'proposals',
    label: 'Proposals',
    kindLabel: 'Proposal',
    firstUse: 'No proposals',
    item: 'incident-triage',
    other: 'late-target',
    selected: 'p-known',
    renderLoaded: (url) => {
      vi.mocked(fetchProposals).mockResolvedValue(proposalList());
      vi.mocked(fetchProposal).mockImplementation(async (id: string) => proposals.find((p) => p.id === id) ?? proposals[0]);
      renderAt(<ProposalsWorkspace onKindChange={() => {}} />, url);
    },
    renderPending: () => {
      vi.mocked(fetchProposals).mockReturnValue(new Promise(() => {}));
      renderAt(<ProposalsWorkspace onKindChange={() => {}} />, '/library?kind=proposal');
    },
    renderEmpty: () => {
      vi.mocked(fetchProposals).mockResolvedValue(proposalList([]));
      renderAt(<ProposalsWorkspace onKindChange={() => {}} />, '/library?kind=proposal');
    },
    renderFailed: () => {
      vi.mocked(fetchProposals).mockRejectedValue(new Error('offline'));
      renderAt(<ProposalsWorkspace onKindChange={() => {}} />, '/library?kind=proposal');
    },
    expectRetry: async () => {
      vi.mocked(fetchProposals).mockResolvedValue(proposalList());
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      expect(await screen.findByText('incident-triage')).toBeInTheDocument();
    },
  },
];

describe.each(segments)('$label segment', (segment) => {
  beforeEach(() => {
    cleanup();
    vi.clearAllMocks();
    useRegistryStore.setState({ skills: null, error: null, agents: null, agentStatuses: null, packs: null });
    usePinsStore.setState({ hookPins: null, hookPinsError: null });
    vi.mocked(fetchProposals).mockResolvedValue(proposalList([]));
    vi.mocked(fetchPacks).mockResolvedValue([]);
    vi.mocked(fetchRegistryAgents).mockResolvedValue([]);
    vi.mocked(fetchAgentProjectionStatus).mockResolvedValue([]);
    vi.mocked(fetchRegistryHooks).mockResolvedValue({ hooks: [], unsupported_clients: [] });
    vi.mocked(fetchRegistryHook).mockResolvedValue(hooks[0]);
    vi.mocked(fetchProposal).mockResolvedValue(proposals[0]);
  });

  it('filters from a shared search field and restores the list', async () => {
    const url = segment.kind === 'skill' ? '/library' : `/library?kind=${segment.kind}`;
    segment.renderLoaded(url);
    expect(await screen.findByText(segment.item)).toBeInTheDocument();
    expect(screen.getByText(segment.other)).toBeInTheDocument();

    const input = screen.getByRole('textbox', { name: `Search ${segment.plural}` });
    expect(input).toHaveAttribute('placeholder', `Search ${segment.plural}…`);
    fireEvent.change(input, { target: { value: segment.item.slice(0, 6) } });
    await waitFor(() => expect(screen.getByTestId('location')).toHaveTextContent('q='));
    expect(screen.getByText(segment.item)).toBeInTheDocument();
    expect(screen.queryByText(segment.other)).not.toBeInTheDocument();

    fireEvent.click(screen.getAllByRole('button', { name: 'Clear search' })[0]);
    await waitFor(() => expect(screen.getByTestId('location').textContent ?? '').not.toContain('q='));
    expect(screen.getByText(segment.other)).toBeInTheDocument();
  });

  it('matches a term late in the searched field', async () => {
    const url = segment.kind === 'skill' ? '/library' : `/library?kind=${segment.kind}`;
    segment.renderLoaded(url);
    expect(await screen.findByText(segment.item)).toBeInTheDocument();
    fireEvent.change(screen.getByRole('textbox', { name: `Search ${segment.plural}` }), {
      target: { value: 'zebrafinch' },
    });
    expect(await screen.findByText(segment.other)).toBeInTheDocument();
    expect(screen.queryByText(segment.item)).not.toBeInTheDocument();
  });

  it('shows the no-match state instead of the first-use copy', async () => {
    const url = segment.kind === 'skill' ? '/library' : `/library?kind=${segment.kind}`;
    segment.renderLoaded(url);
    expect(await screen.findByText(segment.item)).toBeInTheDocument();
    fireEvent.change(screen.getByRole('textbox', { name: `Search ${segment.plural}` }), {
      target: { value: 'no-such-term' },
    });
    expect(await screen.findByText(`No ${segment.plural} match "no-such-term"`)).toBeInTheDocument();
    expect(screen.queryByText(segment.firstUse)).not.toBeInTheDocument();
  });

  it('shows loading before the first load and not the first-use copy', () => {
    segment.renderPending();
    if (segment.kind === 'skill') {
      expect(screen.getByTestId('skill-skeletons')).toBeInTheDocument();
    } else {
      expect(screen.getByRole('status')).toHaveTextContent(`Loading ${segment.plural}…`);
    }
    expect(screen.queryByText(segment.firstUse)).not.toBeInTheDocument();
  });

  it('shows the first-use title for an empty collection', async () => {
    segment.renderEmpty();
    expect(await screen.findByText(segment.firstUse)).toBeInTheDocument();
  });

  it('shows a failed alert with Retry and does not toast a list load', async () => {
    segment.renderFailed();
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(`${segment.label} unavailable`);
    expect(alert).toHaveTextContent(segment.kind === 'skill' ? 'boom' : `Load ${segment.plural} failed: offline.`);
    expect(screen.queryByText(segment.firstUse)).not.toBeInTheDocument();
    if (segment.kind !== 'skill') expect(showToast).not.toHaveBeenCalled();
    await segment.expectRetry();
  });

  it('closes the inspector on Escape except from the search field or a modal', async () => {
    const url = segment.kind === 'skill'
      ? `/library?selected=${segment.selected}`
      : `/library?kind=${segment.kind}&selected=${segment.selected}`;
    segment.renderLoaded(url);
    expect(await screen.findByRole('button', { name: 'Close inspector' })).toBeInTheDocument();
    expect(screen.getByRole('complementary', { name: `${segment.kindLabel} details` })).toBeInTheDocument();

    const input = screen.getByRole('textbox', { name: `Search ${segment.plural}` });
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(screen.getByTestId('location').textContent).toContain(`selected=${segment.selected}`);

    const modal = document.createElement('div');
    modal.setAttribute('aria-modal', 'true');
    document.body.appendChild(modal);
    fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(screen.getByTestId('location').textContent).toContain(`selected=${segment.selected}`);
    modal.remove();

    fireEvent.keyDown(document.body, { key: 'Escape' });
    await waitFor(() => expect(screen.getByTestId('location').textContent ?? '').not.toContain('selected='));
  });

  it('toasts once and clears an unknown selection', async () => {
    const url = segment.kind === 'skill'
      ? '/library?selected=missing-item'
      : `/library?kind=${segment.kind}&selected=missing-item`;
    segment.renderLoaded(url);
    await waitFor(() => {
      expect(showToast).toHaveBeenCalledWith('error', `${segment.kindLabel} "missing-item" not found`);
    });
    expect(vi.mocked(showToast).mock.calls.filter((call) => call[1] === `${segment.kindLabel} "missing-item" not found`)).toHaveLength(1);
    await waitFor(() => expect(screen.getByTestId('location').textContent ?? '').not.toContain('selected='));
  });

  it('names the inspector with and without a selection', async () => {
    const url = segment.kind === 'skill' ? '/library' : `/library?kind=${segment.kind}`;
    segment.renderLoaded(url);
    expect(await screen.findByRole('complementary', { name: `${segment.kindLabel} details` })).toBeInTheDocument();
    const selectedUrl = segment.kind === 'skill'
      ? `/library?selected=${segment.selected}`
      : `/library?kind=${segment.kind}&selected=${segment.selected}`;
    cleanup();
    segment.renderLoaded(selectedUrl);
    expect(await screen.findByRole('button', { name: 'Close inspector' })).toBeInTheDocument();
    expect(screen.getByRole('complementary', { name: `${segment.kindLabel} details` })).toBeInTheDocument();
  });
});

describe('Skills multi-selection Escape', () => {
  beforeEach(() => {
    cleanup();
    vi.clearAllMocks();
    useRegistryStore.setState({ skills, error: null, packs: [] });
  });

  it('clears the selection first and the inspector on the next press', async () => {
    renderAt(<LibraryWorkspace />, '/library?selected=incident-triage');
    expect(await screen.findByRole('heading', { name: 'incident-triage' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select incident-triage' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select late-skill' }));
    expect(screen.getByText('2 selected')).toBeInTheDocument();

    fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(screen.queryByText('2 selected')).not.toBeInTheDocument();
    expect(screen.getByTestId('location').textContent).toContain('selected=incident-triage');

    fireEvent.keyDown(document.body, { key: 'Escape' });
    await waitFor(() => expect(screen.getByTestId('location').textContent ?? '').not.toContain('selected='));
  });
});

describe('inline review Escape', () => {
  beforeEach(() => {
    cleanup();
    vi.clearAllMocks();
    vi.mocked(fetchHookProjectionStatus).mockResolvedValue([{
      hook: 'block-force-push',
      client: 'claude-code',
      channel: 'merge-key',
      render: 'identity',
      state: 'drifted',
      target: '/tmp/settings.json',
    }]);
    vi.mocked(fetchRegistryHook).mockResolvedValue(hooks[0]);
    vi.mocked(fetchRegistryHooks).mockResolvedValue({ hooks: [hooks[0]], unsupported_clients: [] });
    vi.mocked(fetchProposals).mockResolvedValue(proposalList([proposals[0]]));
    vi.mocked(fetchProposal).mockResolvedValue({ ...proposals[0], pin_status: 'pinned' });
  });

  it('does not close the hook inspector from the drift review', async () => {
    renderAt(<HooksWorkspace onKindChange={() => {}} />, '/library?kind=hook&selected=block-force-push');
    fireEvent.click(await screen.findByRole('tab', { name: 'Projection' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Review drift' }));
    const review = screen.getByRole('group', { name: 'Drift review' });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    fireEvent.keyDown(review.querySelector('button') as HTMLButtonElement, { key: 'Escape' });
    expect(screen.queryByRole('group', { name: 'Drift review' })).not.toBeInTheDocument();
    expect(screen.getByTestId('location').textContent).toContain('selected=block-force-push');
  });

  it('does not close the proposal inspector from the reject region', async () => {
    renderAt(<ProposalsWorkspace onKindChange={() => {}} />, '/library?kind=proposal&selected=p-known');
    fireEvent.click(await screen.findByRole('button', { name: 'Reject' }));
    const review = screen.getByRole('group', { name: 'Reject proposal' });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    fireEvent.keyDown(review.querySelector('button') as HTMLButtonElement, { key: 'Escape' });
    expect(screen.queryByRole('group', { name: 'Reject proposal' })).not.toBeInTheDocument();
    expect(screen.getByTestId('location').textContent).toContain('selected=p-known');
  });
});

describe('library segment structure', () => {
  const root = resolve(__dirname, '..');
  const production = [
    'components/workspaces/LibraryWorkspace.tsx',
    'components/registry/agents/AgentsWorkspace.tsx',
    'components/registry/hooks/HooksWorkspace.tsx',
    'components/registry/packs/PacksWorkspace.tsx',
    'components/registry/proposals/ProposalsWorkspace.tsx',
    'components/context/ContextFrame.tsx',
  ];

  it('renders the kind switch and library shell only from the segment shell', () => {
    for (const file of production) {
      const source = readFileSync(resolve(root, file), 'utf8');
      expect(source, file).not.toContain('LibraryKindSwitch');
      expect(source, file).not.toContain('workspace="library"');
    }
    const shell = readFileSync(resolve(root, 'components/library/LibrarySegmentShell.tsx'), 'utf8');
    expect(shell).toContain('LibraryKindSwitch');
    expect(shell).toContain('workspace="library"');
  });

  it('does not keep the unmounted library sidebar', () => {
    const sidebar = 'Registry' + 'Sidebar';
    const names = [`components/registry/${sidebar}.tsx`, '__tests__/RegistryPanel.test.tsx'];
    for (const name of names) {
      expect(() => readFileSync(resolve(root, name), 'utf8'), name).toThrow();
    }
    const hits = production.filter((file) => readFileSync(resolve(root, file), 'utf8').includes(sidebar));
    expect(hits).toEqual([]);
  });

  it('does not keep a private pack panel header', () => {
    const source = readFileSync(resolve(root, 'components/registry/packs/PackDetailPanel.tsx'), 'utf8');
    expect(source).not.toContain('function PanelHeader');
    expect(source).toContain('LibraryInspector');
  });
});
