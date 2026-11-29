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
import { useRegistryStore } from '../stores/useRegistryStore';
import {
  fetchAgentProjectionStatus,
  fetchPackDetail,
  fetchPacks,
  fetchProposal,
  fetchProposals,
  fetchRegistryAgents,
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
    fetchRegistryHook: vi.fn().mockResolvedValue({
      name: 'block-force-push',
      description: 'Deny force push',
      dialect: 'claude-code',
      events: ['PreToolUse'],
      scripts: 1,
      pin_status: 'pinned',
    }),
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

const agents: RegistryAgent[] = [
  { name: 'code-reviewer', description: 'Reviews code' },
  { name: 'late-agent', description: 'later' },
];

const hooks: RegistryHook[] = [
  { name: 'block-force-push', description: 'Deny force push', dialect: 'claude-code', events: ['PreToolUse'], scripts: 1, pin_status: 'pinned' },
  { name: 'late-hook', description: 'later', dialect: 'claude-code', events: ['PreToolUse'], scripts: 1, pin_status: 'pinned' },
];

function pack(name: string): PackListItem {
  return {
    name,
    version: '1.0.0',
    description: `${name} description`,
    origin: { source: name, repo: `https://example.test/${name}` },
    counts: { skills: 1, agents: 0, rules: 0, wiring: false },
    applied: true,
    needs_attention: false,
  };
}

function proposal(id: string): Proposal {
  return {
    id,
    version: '1',
    kind: 'skill',
    target: id,
    base_hash: 'h2:abc',
    base_current: true,
    diff: '--- a\n+++ b\n',
    classification: 'knowledge',
    prevalence: { sessions: 1, runs: 1 },
    evidence: null,
    created_at: '2026-11-09T14:02:00Z',
    status: 'pending',
    path: 'apply',
    provenance: { kind: 'local' },
    findings: null,
    verdict: null,
    files: null,
  };
}

const proposalList: ProposalList = {
  schema_version: 1,
  proposals: [proposal('p-known'), proposal('p-late')],
  skipped: [],
  truncated: false,
};

function LocationProbe() {
  const location = useLocation();
  return <div data-testid="location">{location.pathname + location.search}</div>;
}

function searchOf(): string {
  return screen.getByTestId('location').textContent ?? '';
}

function renderWithLocation(node: React.ReactNode, url: string) {
  return render(
    <MemoryRouter initialEntries={[url]}>
      <CommandRegistryProvider>
        {node}
        <LocationProbe />
      </CommandRegistryProvider>
    </MemoryRouter>,
  );
}

describe('library segment keys', () => {
  beforeEach(() => {
    cleanup();
    vi.clearAllMocks();
    useRegistryStore.setState({ skills: null, error: null, agents: null, agentStatuses: null, packs: null });
  });

  it('moves agents, hooks, packs, and proposals in on-screen order', async () => {
    vi.mocked(fetchRegistryAgents).mockResolvedValue(agents);
    vi.mocked(fetchAgentProjectionStatus).mockResolvedValue([]);
    renderWithLocation(<AgentsWorkspace onKindChange={() => {}} />, '/library?kind=agent');
    expect(await screen.findByText('code-reviewer')).toBeInTheDocument();
    fireEvent.keyDown(document.body, { key: '/' });
    expect(screen.getByRole('textbox', { name: 'Search agents' })).toHaveFocus();
    (document.activeElement as HTMLElement).blur();
    expect(fireEvent.keyDown(screen.getByRole('textbox', { name: 'Search agents' }), { key: '/' })).toBe(true);
    fireEvent.keyDown(document.body, { key: 'k' });
    await waitFor(() => expect(searchOf()).toContain('selected=late-agent'));
    fireEvent.keyDown(document.body, { key: 'j' });
    await waitFor(() => expect(searchOf()).toContain('selected=code-reviewer'));
    expect(fireEvent.keyDown(document.body, { key: 'n' })).toBe(true);
    cleanup();

    vi.mocked(fetchRegistryHooks).mockResolvedValue({ hooks, unsupported_clients: [] });
    renderWithLocation(<HooksWorkspace onKindChange={() => {}} />, '/library?kind=hook');
    expect(await screen.findByText('block-force-push')).toBeInTheDocument();
    fireEvent.keyDown(document.body, { key: '/' });
    expect(screen.getByRole('textbox', { name: 'Search hooks' })).toHaveFocus();
    fireEvent.keyDown(document.body, { key: 'j' });
    await waitFor(() => expect(searchOf()).toContain('selected=block-force-push'));
    fireEvent.keyDown(document.body, { key: 'j' });
    await waitFor(() => expect(searchOf()).toContain('selected=late-hook'));
    expect(fireEvent.keyDown(document.body, { key: 'n' })).toBe(true);
    cleanup();

    vi.mocked(fetchPacks).mockResolvedValue([pack('team-pack'), pack('late-pack')]);
    vi.mocked(fetchPackDetail).mockResolvedValue({ info: pack('late-pack'), rows: [], needs_attention: false });
    useRegistryStore.setState({ packs: null });
    renderWithLocation(<PacksWorkspace onKindChange={() => {}} />, '/library?kind=pack');
    expect(await screen.findByRole('button', { name: /late-pack/ })).toBeInTheDocument();
    fireEvent.keyDown(document.body, { key: 'j' });
    await waitFor(() => expect(searchOf()).toContain('selected=late-pack'));
    fireEvent.keyDown(document.body, { key: 'j' });
    await waitFor(() => expect(searchOf()).toContain('selected=team-pack'));
    expect(fireEvent.keyDown(document.body, { key: 'n' })).toBe(true);
    cleanup();

    vi.mocked(fetchProposals).mockResolvedValue(proposalList);
    vi.mocked(fetchProposal).mockImplementation(async (id: string) => proposalList.proposals.find((p) => p.id === id) ?? proposalList.proposals[0]);
    renderWithLocation(<ProposalsWorkspace onKindChange={() => {}} />, '/library?kind=proposal');
    expect(await screen.findByRole('button', { name: /Review p-known/ })).toBeInTheDocument();
    fireEvent.keyDown(document.body, { key: 'j' });
    await waitFor(() => expect(searchOf()).toContain('selected=p-known'));
    fireEvent.keyDown(document.body, { key: 'k' });
    await waitFor(() => expect(searchOf()).toContain('selected=p-late'));
    expect(fireEvent.keyDown(document.body, { key: 'n' })).toBe(true);
  });

  it('changes an agent selection by one item when Skills is also mounted', async () => {
    const skills: AgentSkill[] = [
      { name: 'incident-triage', description: 'triage', state: 'active', dir: 'ops', fileCount: 1 },
      { name: 'other-skill', description: 'other', state: 'active', dir: 'ops', fileCount: 1 },
    ];
    useRegistryStore.setState({ skills, error: null });
    vi.mocked(fetchRegistryAgents).mockResolvedValue(agents);
    vi.mocked(fetchAgentProjectionStatus).mockResolvedValue([]);
    renderWithLocation(<LibraryWorkspace />, '/library?kind=agent');
    expect(await screen.findByText('code-reviewer')).toBeInTheDocument();
    fireEvent.keyDown(document.body, { key: 'j' });
    await waitFor(() => expect(searchOf()).toContain('selected=code-reviewer'));
    expect(searchOf()).not.toContain('incident-triage');
    fireEvent.keyDown(document.body, { key: 'j' });
    await waitFor(() => expect(searchOf()).toContain('selected=late-agent'));
  });
});

describe('library changelog', () => {
  it('records the list changes under Unreleased', () => {
    const changelog = readFileSync(resolve(__dirname, '../../../CHANGELOG.md'), 'utf8');
    const unreleased = changelog.split('## [')[1] ?? '';
    expect(unreleased).toContain('partial delete');
    expect(unreleased).toContain('New skill and Import from git');
  });
});
