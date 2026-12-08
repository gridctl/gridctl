import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { useEffect } from 'react';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import '@testing-library/jest-dom';
import { MemoryRouter, useLocation } from 'react-router';
import { CommandRegistryProvider, useCommandRegistry } from '../hooks/useCommandRegistry';
import { PinsWorkspace } from '../components/workspaces/PinsWorkspace';
import { PinDriftConsequence, PinsExplainer } from '../components/pins/PinsExplainer';
import { usePinsStore } from '../stores/usePinsStore';
import { useUIStore } from '../stores/useUIStore';
import * as api from '../lib/api';
import type { ContextPin, ServerPins, SkillPin, SkillPinsDiff } from '../lib/api';
import { showToast } from '../components/ui/Toast';

vi.mock('../components/ui/Toast', () => ({ showToast: vi.fn(), copyWithToast: vi.fn() }));
vi.mock('../hooks/usePolling', () => ({
  requestGatewayPoll: vi.fn(),
  usePolling: () => ({ refresh: vi.fn() }),
}));

function serverPins(status: ServerPins['status'], tools: ServerPins['tools'] = {}): ServerPins {
  return {
    server_hash: 'h2:abc',
    pinned_at: '2026-07-01T00:00:00Z',
    last_verified_at: '2026-07-15T00:00:00Z',
    tool_count: Object.keys(tools).length,
    status,
    tools,
  };
}

function tool(name: string, description: string, findings?: ServerPins['tools'][string]['findings']) {
  return {
    hash: `h2:${name}`,
    name,
    description,
    pinned_at: '2026-07-01T00:00:00Z',
    findings,
  };
}

function skillPin(status: SkillPin['status']): SkillPin {
  return {
    skill_hash: 's1:abc',
    files: [],
    source: 'local',
    pinned_at: '2026-07-01T00:00:00Z',
    last_verified_at: '2026-07-15T00:00:00Z',
    status,
  };
}

function contextPin(status: ContextPin['status']): ContextPin {
  return {
    hash: 'c1:abc',
    pinned_at: '2026-07-01T00:00:00Z',
    last_verified_at: '2026-07-15T00:00:00Z',
    status,
    findings: [],
    document: 'old',
  };
}

const skillDiff: SkillPinsDiff = {
  skill: 'incident-triage',
  status: 'drift',
  composite_hash: 'reviewed-composite',
  old_document: 'old',
  new_document: 'new',
  added_files: [],
  removed_files: [],
  modified_files: [],
  findings: [],
};

let registryProbe: ReturnType<typeof useCommandRegistry> | null = null;
function RegistryProbe() {
  const registry = useCommandRegistry();
  useEffect(() => {
    registryProbe = registry;
  });
  return null;
}

function LocationProbe() {
  const location = useLocation();
  return <div data-testid="location">{location.pathname + location.search}</div>;
}

function renderWorkspace(initialEntry = '/pins') {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <CommandRegistryProvider>
        <PinsWorkspace />
        <RegistryProbe />
        <LocationProbe />
      </CommandRegistryProvider>
    </MemoryRouter>,
  );
}

function locationText(): string {
  return screen.getByTestId('location').textContent ?? '';
}

beforeEach(() => {
  usePinsStore.setState({
    pins: {
      github: serverPins('pinned'),
      zapier: serverPins('drift'),
    },
    skillPins: null,
    contextPins: null,
    hookPins: null,
    pinsError: null,
    skillPinsError: null,
    contextPinsError: null,
    hookPinsError: null,
  });
  useUIStore.setState({
    pinsPrefs: { attentionOnly: null, findingsOnly: false, explainerDismissed: false },
  });
  vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
    server: 'zapier',
    status: 'drift',
    live_server_hash: 'h2:live',
    modified_tools: [],
    new_tools: [],
    removed_tools: [],
  });
});

afterEach(() => {
  usePinsStore.setState({
    pins: null,
    skillPins: null,
    contextPins: null,
    hookPins: null,
    pinsError: null,
  });
  useUIStore.setState({
    pinsPrefs: { attentionOnly: null, findingsOnly: false, explainerDismissed: false },
  });
  vi.restoreAllMocks();
});

describe('pins explainer', () => {
  it('shows the explainer, the block claim, and the schema reference on a first visit', () => {
    renderWorkspace();
    const about = screen.getByRole('region', { name: 'About pins' });
    expect(about).toHaveTextContent(
      'A drifted MCP server is held only when the stack sets gateway.security.schema_pinning.action: block: its tools, prompts, and resources are withheld from clients and its calls are refused until the drift is approved.',
    );
    expect(about).not.toHaveTextContent('A2A');
    expect(about).toHaveTextContent('Approving replaces the pin with the current content');
    expect(about).toHaveTextContent('There is no undo');
    const link = screen.getByRole('link', { name: 'Schema pinning reference' });
    expect(link).toHaveAttribute(
      'href',
      'https://github.com/gridctl/gridctl/blob/main/docs/config-schema.md#security',
    );
    expect(link).toHaveAttribute('target', '_blank');
    expect(link).toHaveAttribute('rel', 'noreferrer');
    expect(screen.queryByRole('button', { name: 'What is a pin?' })).not.toBeInTheDocument();
  });

  it('dismisses the explainer, remembers the choice, and restores it', () => {
    renderWorkspace();
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByRole('region', { name: 'About pins' })).not.toBeInTheDocument();
    expect(useUIStore.getState().pinsPrefs.explainerDismissed).toBe(true);
    fireEvent.click(screen.getByRole('button', { name: 'What is a pin?' }));
    expect(screen.getByRole('region', { name: 'About pins' })).toBeInTheDocument();
    expect(useUIStore.getState().pinsPrefs.explainerDismissed).toBe(false);
  });

  it('says approval releases a hold with no restart, and only for MCP servers', () => {
    const { container, rerender } = render(<PinsExplainer onDismiss={() => {}} />);
    expect(container).toHaveTextContent(
      'Approving releases the hold with no restart once the server verifies clean.',
    );
    rerender(<PinDriftConsequence kind="server" />);
    expect(container).toHaveTextContent(
      'the server is held instead: its tools, prompts, and resources are withheld from clients and its calls are refused.',
    );
    expect(container).toHaveTextContent(
      'releases a held server with no restart once it verifies clean.',
    );
    for (const kind of ['skill', 'context'] as const) {
      rerender(<PinDriftConsequence kind={kind} />);
      expect(container.textContent).not.toMatch(/\bhold|\bheld\b|releas/i);
    }
  });
});

describe('pin drift consequence', () => {
  it('names warn and block on a drifted MCP server', async () => {
    renderWorkspace('/pins?server=zapier');
    const line = await screen.findByText(/While this drift is unapproved/);
    expect(line).toHaveTextContent('action: warn');
    expect(line).toHaveTextContent('schema_pinning.action: block');
    expect(line).toHaveTextContent('its tools, prompts, and resources are withheld from clients and its calls are refused');
    expect(line).not.toHaveTextContent('A2A');
    const heading = screen.getByRole('heading', { name: 'Schema drift' });
    expect(heading.compareDocumentPosition(line) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('shows the skill and context lines in their drift sections', async () => {
    vi.spyOn(api, 'fetchSkillPinDiff').mockResolvedValue(skillDiff);
    vi.spyOn(api, 'fetchContextPinDiff').mockResolvedValue({
      fragment: 'style',
      status: 'drift',
      composite_hash: 'abc',
      old_document: 'old',
      new_document: 'new',
      findings: [],
    });
    usePinsStore.setState({
      skillPins: { 'incident-triage': skillPin('drift') },
      contextPins: { style: contextPin('drift') },
    });

    const { unmount } = renderWorkspace('/pins?kind=skill&skill=incident-triage');
    expect(
      await screen.findByText('Pin drift does not stop this skill from being served. Approving pins the current files as the new baseline.'),
    ).toBeInTheDocument();
    unmount();

    renderWorkspace('/pins?kind=context&fragment=style');
    expect(
      await screen.findByText(
        'Pin drift does not block projection: the changed fragment may already be in your clients. Approving pins the current content as the new baseline.',
      ),
    ).toBeInTheDocument();
  });
});

describe('pinned tool records', () => {
  const hidden = 'hi\u200b';
  const multiline = 'first line\nsecond\u200b';

  function records() {
    return {
      plain: tool('plain', 'Short note'),
      hidden: tool('hidden', hidden),
      multiline: tool('multiline', multiline),
      long: tool('long_tool', 'x'.repeat(81)),
      flagged: tool('flagged', 'Flagged tool description that stays under eighty', [
        {
          code: 'P001',
          severity: 'warn' as const,
          confidence: 'high' as const,
          field: 'description',
          message: 'hidden-instruction phrasing',
        },
      ]),
    };
  }

  beforeEach(() => {
    usePinsStore.setState({
      pins: { github: serverPins('pinned', records()) },
    });
  });

  it('keeps escapes visible in the clamped row and on separate lines when expanded', async () => {
    renderWorkspace('/pins?server=github&attention=0');
    const collapsed = await screen.findByText('first line\\nsecond\\u200b');
    expect(collapsed).toHaveClass('line-clamp-2');
    expect(collapsed).not.toHaveClass('whitespace-pre-wrap');

    fireEvent.click(screen.getByRole('button', { name: 'Show full description for multiline' }));
    expect(screen.getByText('first line\\n')).toBeInTheDocument();
    expect(screen.getByText('second\\u200b')).toBeInTheDocument();
    expect(screen.getByText('first line\\n')).toHaveClass('whitespace-pre-wrap');
    expect(screen.queryByText('first line\\nsecond\\u200b')).not.toBeInTheDocument();

    const short = screen.getByRole('button', { name: 'Show full description for hidden' });
    expect(short).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('button', { name: 'Show full description for plain' })).not.toBeInTheDocument();
  });

  it('filters by name, composes with findings only, and expands every visible toggle', async () => {
    renderWorkspace('/pins?server=github&attention=0');
    await screen.findByText('plain');

    const filter = screen.getByRole('searchbox', { name: 'Filter tools by name' });
    fireEvent.change(filter, { target: { value: 'LONG' } });
    expect(screen.getByText('1 of 5 tools')).toBeInTheDocument();
    expect(screen.getByText('long_tool')).toBeInTheDocument();
    expect(screen.queryByText('plain')).not.toBeInTheDocument();

    fireEvent.change(filter, { target: { value: 'zzz\u200b' } });
    expect(screen.getByText('No tools match "zzz\\u200b".')).toBeInTheDocument();
    expect(screen.getByText('0 of 5 tools')).toBeInTheDocument();

    fireEvent.change(filter, { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: /findings only/i }));
    fireEvent.change(filter, { target: { value: 'plain' } });
    expect(screen.getByText('No tools match "plain".')).toBeInTheDocument();
    fireEvent.change(filter, { target: { value: 'flag' } });
    expect(screen.getByText('flagged')).toBeInTheDocument();
    expect(screen.getByText('1 of 5 tools')).toBeInTheDocument();

    fireEvent.change(filter, { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: /findings only/i }));
    const expand = screen.getByRole('button', { name: 'Expand all' });
    fireEvent.click(expand);
    expect(screen.getByRole('button', { name: 'Collapse all' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Show less of the description for multiline' })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
    expect(screen.getByRole('button', { name: 'Show less of the description for hidden' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Show less of the description for long_tool' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /description for plain/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Collapse all' }));
    expect(screen.getByRole('button', { name: 'Expand all' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Show full description for multiline' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
  });
});

describe('pins rail and header filters', () => {
  it('names the attention filter and Show all restores every rail row', async () => {
    renderWorkspace();
    expect(await screen.findByText(/showing 1 of 2/)).toBeInTheDocument();
    expect(screen.getByText(/Attention filter on/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^github/ })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Show all' }));
    expect(screen.getByRole('button', { name: /^github/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^zapier/ })).toBeInTheDocument();
    expect(screen.queryByText(/showing 1 of 2/)).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Attention' })).toHaveAttribute('aria-pressed', 'false');
  });

  it('narrows the rail without changing the selection URL, and slash and Escape drive search', async () => {
    renderWorkspace('/pins?server=zapier&attention=0');
    await screen.findByRole('button', { name: /^zapier/ });
    const search = screen.getByRole('searchbox', { name: 'Search pinned MCP servers' });

    fireEvent.keyDown(document.body, { key: '/' });
    expect(search).toHaveFocus();

    fireEvent.change(search, { target: { value: 'no-such' } });
    expect(screen.getByRole('button', { name: /^zapier/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^zapier/ })).toHaveAttribute('title', 'Not in the current filter');
    expect(screen.queryByRole('button', { name: /^github/ })).not.toBeInTheDocument();
    expect(locationText()).toContain('server=zapier');
    expect(locationText()).not.toContain('q=');
    expect(screen.getByText(/search active/)).toBeInTheDocument();

    fireEvent.keyDown(search, { key: 'Escape' });
    expect(search).toHaveValue('');
    expect(search).toHaveFocus();
    expect(screen.getByRole('button', { name: /^github/ })).toBeInTheDocument();
  });

  it('names both filters together and shows an escaped no-match state', async () => {
    renderWorkspace('/pins?server=zapier');
    await screen.findByRole('button', { name: /^zapier/ });
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search pinned MCP servers' }), {
      target: { value: 'git' },
    });
    expect(screen.getByText(/Attention filter and search active/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Show all' }));
    expect(screen.getByRole('searchbox', { name: 'Search pinned MCP servers' })).toHaveValue('');
    expect(screen.getByRole('button', { name: 'Attention' })).toHaveAttribute('aria-pressed', 'false');

    usePinsStore.setState({ pins: {} });
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search pinned MCP servers' }), {
      target: { value: 'zzz\u200b' },
    });
    expect(screen.getByText('No matches for "zzz\\u200b"')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Clear search' }));
    expect(screen.getByRole('searchbox', { name: 'Search pinned MCP servers' })).toHaveValue('');
  });

  it('shows a drift count only on kinds that have drifted items', () => {
    usePinsStore.setState({
      skillPins: {
        alpha: skillPin('drift'),
        beta: skillPin('drift'),
        gamma: skillPin('pinned'),
      },
    });
    renderWorkspace();
    const servers = screen.getByRole('button', { name: 'MCP servers, 1 drifted' });
    expect(servers).toHaveTextContent('1');
    expect(screen.getByRole('button', { name: 'Skills, 2 drifted' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Context' })).not.toHaveAttribute('aria-label');
    expect(screen.getByRole('button', { name: 'Hooks' })).not.toHaveAttribute('aria-label');
  });
});

describe('approval row and wording', () => {
  it('puts a labeled reason beside Approve and describes why Approve is unavailable', async () => {
    vi.spyOn(api, 'fetchPinsDiff').mockReturnValue(new Promise(() => {}));
    renderWorkspace('/pins?server=zapier');
    const approve = await screen.findByRole('button', { name: /^approve/i });
    const reason = screen.getByText('Reason (optional)');
    expect(approve.parentElement).toHaveClass('flex-wrap', 'items-end');
    expect(approve.parentElement).toContainElement(reason);
    expect(screen.getByRole('heading', { name: 'Schema drift' }).parentElement).not.toContainElement(approve);
    const loading = screen.getByText('Loading the changes. Approve is available once they are shown.');
    expect(approve.getAttribute('aria-describedby')?.split(/\s+/)).toContain(loading.id);
    expect(screen.getByLabelText('Approval reason')).toBeInTheDocument();
    expect(screen.getByLabelText('Evidence references, one per line')).toBeInTheDocument();
  });

  it('explains a failed server diff instead of a loading state', async () => {
    vi.spyOn(api, 'fetchPinsDiff').mockRejectedValue(new Error('offline'));
    renderWorkspace('/pins?server=zapier');
    const failed = await screen.findByText('The changes could not be loaded. Retry before approving.');
    const approve = screen.getByRole('button', { name: /^approve/i });
    expect(approve).toHaveAccessibleDescription('The changes could not be loaded. Retry before approving.');
    expect(approve.getAttribute('aria-describedby')?.split(/\s+/)).toContain(failed.id);
    expect(screen.queryByText(/Loading the changes/)).not.toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent('offline');
  });

  it('explains a failed skill diff and a required reason', async () => {
    vi.spyOn(api, 'fetchSkillPinDiff').mockRejectedValue(new Error('offline'));
    usePinsStore.setState({ skillPins: { 'incident-triage': skillPin('drift') } });
    const { unmount } = renderWorkspace('/pins?kind=skill&skill=incident-triage');
    const failed = await screen.findByText('The changes could not be loaded. Retry before approving.');
    expect(screen.getByRole('button', { name: 'Approve' })).toHaveAttribute('aria-describedby', failed.id);
    unmount();

    vi.spyOn(api, 'fetchSkillPinDiff').mockResolvedValue({
      ...skillDiff,
      findings: [
        {
          code: 'P001',
          severity: 'warn',
          confidence: 'high',
          field: 'body',
          message: 'hidden-instruction phrasing',
        },
      ],
    });
    renderWorkspace('/pins?kind=skill&skill=incident-triage');
    const required = await screen.findByText(
      'A reason is required: the current content has advisory findings.',
    );
    const approve = screen.getByRole('button', { name: 'Approve' });
    expect(approve.getAttribute('aria-describedby')?.split(/\s+/)).toContain(required.id);
    expect(screen.getByText('Reason (required)')).toBeInTheDocument();
    expect(approve).toHaveAttribute('aria-disabled', 'true');
  });

  it('says MCP server in the empty state and selected item in the palette guards', async () => {
    usePinsStore.setState({ pins: {}, skillPins: {}, contextPins: {}, hookPins: {} });
    renderWorkspace();
    expect(screen.getByText('No MCP servers pinned yet')).toBeInTheDocument();
    expect(screen.getByText(/MCP servers are pinned automatically on first verify after deploy/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'MCP servers' })).toBeInTheDocument();

    await waitFor(() => expect(registryProbe?.commands.some((c) => c.id === 'pins:reverify')).toBe(true));
    const run = (id: string) => {
      const command = registryProbe!.commands.find((c) => c.id === id);
      command!.onSelect();
    };
    run('pins:reverify');
    run('pins:toggle-findings');
    run('pins:reset');
    run('pins:approve');
    expect(showToast).toHaveBeenCalledWith('warning', 'No MCP server selected');
    expect(showToast).toHaveBeenCalledWith('warning', 'No item selected');
    expect(showToast).toHaveBeenCalledWith('warning', 'No reviewable drift on the selected item');
    expect(registryProbe!.commands.find((c) => c.id === 'pins:reverify')?.label).toBe(
      'Pins: Re-verify Selected MCP Server',
    );
    expect(registryProbe!.commands.find((c) => c.id === 'pins:reset')?.label).toBe(
      'Pins: Reset Pin for Selected Item',
    );
  });
});
