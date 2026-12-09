import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { useEffect, useLayoutEffect } from 'react';
import { act, render, screen, fireEvent, waitFor, within } from '@testing-library/react';
import '@testing-library/jest-dom';
import { MemoryRouter, useLocation } from 'react-router';
import { CommandRegistryProvider, useCommandRegistry } from '../hooks/useCommandRegistry';
import { PinsWorkspace } from '../components/workspaces/PinsWorkspace';
import { requestGatewayPoll } from '../hooks/usePolling';
import { usePinsStore } from '../stores/usePinsStore';
import { useStackStore } from '../stores/useStackStore';
import { useUIStore } from '../stores/useUIStore';
import * as api from '../lib/api';
import type { ContextPin, PinsDiff, ServerPins, SkillPin } from '../lib/api';
import { showToast } from '../components/ui/Toast';

vi.mock('../components/ui/Toast', () => ({ showToast: vi.fn(), copyWithToast: vi.fn() }));
vi.mock('../hooks/usePolling', () => ({
  requestGatewayPoll: vi.fn(),
  usePolling: () => ({ refresh: vi.fn() }),
}));
vi.mock('../lib/download', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../lib/download')>()),
  downloadTextFile: vi.fn(),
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

const zapierDiff: PinsDiff = {
  server: 'zapier',
  status: 'drift',
  live_server_hash: 'h2:reviewed-live-fingerprint',
  modified_tools: [
    {
      name: 'poisoned_tool',
      old_hash: 'h2:947cd68fbf83c18ca75435e6730174418b91fd0e',
      new_hash: 'h2:267032e068c7ee40310b8cea8e12f1248a974166',
      old_description: 'original description',
      new_description: 'changed description',
    },
  ],
  new_tools: ['brand_new_tool'],
  removed_tools: ['retired_tool'],
};

// Captures the registry context so tests can inspect registered commands.
let registryProbe: ReturnType<typeof useCommandRegistry> | null = null;
function RegistryProbe() {
  const registry = useCommandRegistry();
  useEffect(() => {
    registryProbe = registry;
  });
  return null;
}

function renderWorkspace(initialEntry = '/pins') {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <CommandRegistryProvider>
        <PinsWorkspace />
        <RegistryProbe />
      </CommandRegistryProvider>
    </MemoryRouter>,
  );
}

beforeEach(() => {
  usePinsStore.setState({
    pinsError: null,
    skillPinsError: null,
    pins: {
      github: serverPins('pinned', {
        create_issue: {
          hash: 'h2:aaaa11112222333344445555',
          name: 'create_issue',
          description: 'Create an issue',
          pinned_at: '2026-07-01T00:00:00Z',
        },
      }),
      zapier: serverPins('drift'),
    },
  });
  vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue(zapierDiff);
});

afterEach(() => {
  useStackStore.setState({ toolCatalog: [] });
  usePinsStore.setState({ pins: null, skillPins: null, pinsError: null, skillPinsError: null });
  useUIStore.setState({ pinsPrefs: { attentionOnly: null, findingsOnly: false, explainerDismissed: false } });
  vi.restoreAllMocks();
});

describe('PinsWorkspace', () => {
  it('renders a failed state instead of a spinner when pins have not loaded', () => {
    usePinsStore.setState({ pins: null, pinsError: 'Gateway connection unavailable' });
    renderWorkspace();
    expect(screen.getByText('Pins unavailable')).toBeInTheDocument();
    expect(screen.queryByText(/Loading pins/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(requestGatewayPoll).toHaveBeenCalled();
  });

  it('keeps pin detail and shows a banner when a later fetch fails', async () => {
    usePinsStore.setState({ pinsError: 'x' });
    renderWorkspace('/pins?server=github');
    expect(await screen.findByText('create_issue')).toBeInTheDocument();
    expect(screen.getByRole('alert')).toBeInTheDocument();
  });

  it('does not apply a skill pin error to the server tab', () => {
    usePinsStore.setState({ pins: null, skillPinsError: 'x', pinsError: null });
    renderWorkspace();
    expect(screen.getByText(/Loading pins/)).toBeInTheDocument();
    expect(screen.queryByText('Pins unavailable')).not.toBeInTheDocument();
  });

  it('selects the drifted server first and renders its diff', async () => {
    renderWorkspace();

    // Drift sorts first, so zapier is the default selection and its diff loads.
    await waitFor(() => expect(api.fetchPinsDiff).toHaveBeenCalledWith('zapier'));

    expect(await screen.findByText('poisoned_tool')).toBeInTheDocument();
    // Word-level diff: only the changed token is marked, the shared word is
    // plain prose on both rows.
    expect(screen.getByRole('deletion')).toHaveTextContent('original');
    expect(screen.getByRole('insertion')).toHaveTextContent('changed');
    expect(screen.getAllByText('description').length).toBeGreaterThan(0);
    expect(screen.getByText(/h2:947cd68fbf83/)).toBeInTheDocument();
    expect(screen.getByText(/h2:267032e068c7/)).toBeInTheDocument();
    expect(screen.getByText('brand_new_tool')).toBeInTheDocument();
    expect(screen.getByText('retired_tool')).toBeInTheDocument();
  });

  it('co-locates Approve with the rendered diff and approves the reviewed server', async () => {
    const approve = vi.spyOn(api, 'approveServerPins').mockResolvedValue(undefined);
    vi.spyOn(api, 'fetchServerPins').mockResolvedValue({
      github: serverPins('pinned'),
      zapier: serverPins('pinned'),
    });

    renderWorkspace();

    // Approve is disabled until the diff has rendered — no blind approval.
    const approveButton = await screen.findByRole('button', { name: /approve/i });
    await screen.findByText('poisoned_tool');

    const driftSection = screen.getByRole('region', { name: /schema drift for zapier/i });
    expect(driftSection).toContainElement(approveButton);
    expect(approveButton).toHaveTextContent(/3 changes/);

    fireEvent.click(approveButton);
    // The approval is bound to the reviewed diff's fingerprint so definitions
    // that change after review are rejected server-side.
    await waitFor(() =>
      expect(approve).toHaveBeenCalledWith('zapier', 'h2:reviewed-live-fingerprint'),
    );
  });

  it('honors ?server= selection and shows pinned tool records', async () => {
    renderWorkspace('/pins?server=github');

    expect(await screen.findByText('create_issue')).toBeInTheDocument();
    expect(screen.getByText(/h2:aaaa11112222/)).toBeInTheDocument();
    // A pinned server has no drift section.
    expect(screen.queryByText(/schema drift/i)).not.toBeInTheDocument();
  });

  it('renders hidden characters in descriptions as visible escapes', async () => {
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      modified_tools: [
        {
          ...zapierDiff.modified_tools[0],
          new_description: 'visible‮hidden payload',
        },
      ],
      new_tools: [],
      removed_tools: [],
    });

    renderWorkspace();

    // The bidi override renders as a visible escape inside its word token.
    expect(await screen.findByText(/visible\\u202ehidden/)).toBeInTheDocument();
  });

  it('renders a schema panel for a schema-only drift instead of identical prose rows', async () => {
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      modified_tools: [
        {
          name: 'searcher',
          old_hash: 'h2:947cd68fbf83c18ca75435e6730174418b91fd0e',
          new_hash: 'h2:267032e068c7ee40310b8cea8e12f1248a974166',
          old_description: 'same prose',
          new_description: 'same prose',
          old_input_schema: '{"required":["query"]}',
          new_input_schema: '{"required":["query","token"]}',
          old_output_schema: '{"properties":{"ok":{"type":"boolean"}}}',
          new_output_schema: '{"properties":{"ok":{"type":"string"}}}',
          change_kinds: ['input_schema', 'output_schema'],
        },
      ],
      new_tools: [],
      removed_tools: [],
    });

    renderWorkspace();

    expect(await screen.findByText('input schema')).toBeInTheDocument();
    expect(screen.getByText('output schema')).toBeInTheDocument();
    expect(screen.getByText('Input schema changed')).toBeInTheDocument();
    expect(screen.getByText('Output schema changed')).toBeInTheDocument();
    expect(screen.getByText(/description unchanged/)).toBeInTheDocument();
    // The identical prose must not render as an old/new pair.
    expect(screen.queryAllByText('same prose')).toHaveLength(0);
    // The schema deltas themselves are visible without any click.
    expect(screen.getByText(/"token"/)).toBeInTheDocument();
    expect(screen.getByText(/"string"/)).toBeInTheDocument();
  });

  it('explains an uncaptured old schema and shows the new one', async () => {
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      modified_tools: [
        {
          name: 'searcher',
          old_hash: '947cd68fbf83c18ca75435e6730174418b91fd0e',
          new_hash: 'h2:267032e068c7ee40310b8cea8e12f1248a974166',
          old_description: 'same prose',
          new_description: 'same prose',
          new_input_schema: '{"required":["query"]}',
          new_output_schema: '{}',
          change_kinds: ['schema_uncaptured'],
        },
      ],
      new_tools: [],
      removed_tools: [],
    });

    renderWorkspace();

    expect(await screen.findByText(/pinned before schema capture/i)).toBeInTheDocument();
    expect(screen.getByText('New input schema')).toBeInTheDocument();
    expect(screen.getByText(/"query"/)).toBeInTheDocument();
  });

  it('renders the groups-rewriting advisory on modified tool cards', async () => {
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      modified_tools: [
        {
          ...zapierDiff.modified_tools[0],
          groups_rewriting: ['deploy-tools', 'ops'],
        },
      ],
      new_tools: [],
      removed_tools: [],
    });

    renderWorkspace();

    expect(await screen.findByText(/also rewritten by groups/i)).toBeInTheDocument();
    expect(screen.getByText('deploy-tools')).toBeInTheDocument();
    expect(screen.getByText('ops')).toBeInTheDocument();
  });

  it('opens the full-width schema diff overlay from the panel and closes on Escape', async () => {
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      modified_tools: [
        {
          name: 'searcher',
          old_hash: 'h2:947cd68fbf83c18ca75435e6730174418b91fd0e',
          new_hash: 'h2:267032e068c7ee40310b8cea8e12f1248a974166',
          old_description: 'same prose',
          new_description: 'same prose',
          old_input_schema: '{"required":["query"]}',
          new_input_schema: '{"required":["query","token"]}',
          change_kinds: ['input_schema'],
        },
      ],
      new_tools: [],
      removed_tools: [],
    });

    renderWorkspace();

    fireEvent.click(
      await screen.findByRole('button', { name: /expand input schema changed for searcher/i }),
    );

    const dialog = screen.getByRole('dialog', { name: /searcher - input schema changed/i });
    expect(dialog).toBeInTheDocument();
    // Rich diff: count chips and both line-number gutters. The trailing
    // comma line changes too, so: - "query" / + "query", / + "token".
    expect(dialog).toHaveTextContent('2 added');
    expect(dialog).toHaveTextContent('1 removed');
    expect(screen.getByRole('columnheader', { name: 'Old' })).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'New' })).toBeInTheDocument();

    fireEvent.keyDown(dialog, { key: 'Escape' });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('opens a single-pane viewer for an uncaptured schema', async () => {
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      modified_tools: [
        {
          name: 'searcher',
          old_hash: '947cd68fbf83c18ca75435e6730174418b91fd0e',
          new_hash: 'h2:267032e068c7ee40310b8cea8e12f1248a974166',
          old_description: 'same prose',
          new_description: 'same prose',
          new_input_schema: '{"required":["query"]}',
          new_output_schema: '{}',
          change_kinds: ['schema_uncaptured'],
        },
      ],
      new_tools: [],
      removed_tools: [],
    });

    renderWorkspace();

    fireEvent.click(
      await screen.findByRole('button', { name: /expand new input schema for searcher/i }),
    );

    const dialog = screen.getByRole('dialog', { name: /searcher - new input schema/i });
    expect(dialog).toBeInTheDocument();
    // No fake comparison against an empty document: single New gutter, no
    // Old column, and the uncaptured note in the header.
    expect(screen.queryByRole('columnheader', { name: 'Old' })).not.toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'New' })).toBeInTheDocument();
    expect(screen.getAllByText(/pinned before schema capture/i).length).toBeGreaterThan(0);
  });

  it('renders a multi-line uncaptured schema without literal escape sequences', async () => {
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      modified_tools: [
        {
          name: 'searcher',
          old_hash: '947cd68fbf83c18ca75435e6730174418b91fd0e',
          new_hash: 'h2:267032e068c7ee40310b8cea8e12f1248a974166',
          old_description: 'same prose',
          new_description: 'same prose',
          new_input_schema: '{"properties":{"q":{"type":"string"}},"required":["q"]}',
          new_output_schema: '{}',
          change_kinds: ['schema_uncaptured'],
        },
      ],
      new_tools: [],
      removed_tools: [],
    });

    renderWorkspace();

    // Pretty-printed lines render as lines, not one blob of literal \n text.
    expect(await screen.findByText(/"required": \[/)).toBeInTheDocument();
    expect(screen.queryByText((t) => t.includes('\\n'))).not.toBeInTheDocument();
  });

  it('hides clean servers behind the attention filter by default', async () => {
    renderWorkspace();

    // zapier drifts, so the attention default is on and clean github hides.
    expect(await screen.findByRole('button', { name: /^zapier/ })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^github/ })).not.toBeInTheDocument();

    const toggle = screen.getByRole('button', { name: /attention/i });
    expect(toggle).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(toggle);

    expect(screen.getByRole('button', { name: /^github/ })).toBeInTheDocument();
    expect(toggle).toHaveAttribute('aria-pressed', 'false');
    // The explicit choice persists.
    expect(useUIStore.getState().pinsPrefs.attentionOnly).toBe(false);
    // The tally never shrinks to the filtered view.
    expect(screen.getByText('2 MCP servers pinned · 1 drifted')).toBeInTheDocument();
  });

  it('keeps a deep-linked clean server visible outside the attention filter', async () => {
    renderWorkspace('/pins?server=github');

    // github is clean and outside the attention filter, but the deep link
    // keeps it selectable instead of silently reselecting a drifted server.
    expect(await screen.findByText('create_issue')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^github/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^zapier/ })).toBeInTheDocument();
  });

  it('shows rail density: tool count and last-verified age', async () => {
    renderWorkspace();

    expect(await screen.findByText(/0 tools · verified/)).toBeInTheDocument();
  });

  it('scrolls the drift section into view for view=drift', async () => {
    const scrollSpy = vi.fn();
    const original = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = scrollSpy;
    try {
      renderWorkspace('/pins?server=zapier&view=drift');

      await waitFor(() => expect(scrollSpy).toHaveBeenCalled());
    } finally {
      Element.prototype.scrollIntoView = original;
    }
  });

  it('drops the one-shot view param when another server is selected', async () => {
    const scrollSpy = vi.fn();
    const original = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = scrollSpy;
    try {
      renderWorkspace('/pins?server=zapier&view=drift');
      await waitFor(() => expect(scrollSpy).toHaveBeenCalled());
      scrollSpy.mockClear();

      // Selecting a server is a new intent; the stale scroll target must not
      // keep re-firing on every rail move. github is outside the attention
      // filter, so surface it first.
      fireEvent.click(screen.getByRole('button', { name: /attention/i }));
      fireEvent.click(screen.getByRole('button', { name: /^github/ }));

      await screen.findByText('create_issue');
      expect(scrollSpy).not.toHaveBeenCalled();
    } finally {
      Element.prototype.scrollIntoView = original;
    }
  });

  it('never focuses or clicks Approve on a bare Enter', async () => {
    const approve = vi.spyOn(api, 'approveServerPins').mockResolvedValue(undefined);

    renderWorkspace();
    await screen.findByText('poisoned_tool');
    const approveButton = screen.getByRole('button', { name: /approve/i });

    for (const target of [
      screen.getByRole('button', { name: 'MCP servers, 1 drifted' }),
      screen.getByRole('button', { name: /attention/i }),
    ]) {
      target.focus();
      expect(fireEvent.keyDown(target, { key: 'Enter' })).toBe(true);
      expect(fireEvent.keyDown(target, { key: 'Enter' })).toBe(true);
      expect(approveButton).not.toHaveFocus();
    }

    (document.activeElement as HTMLElement).blur();
    fireEvent.keyDown(document, { key: 'Enter' });
    fireEvent.keyDown(document, { key: 'Enter' });
    expect(approveButton).not.toHaveFocus();

    await Promise.resolve();
    expect(approve).not.toHaveBeenCalled();
  });

  it('approves the reviewed server with Ctrl+Enter through the Approve button', async () => {
    const approve = vi.spyOn(api, 'approveServerPins').mockResolvedValue(undefined);
    vi.spyOn(api, 'fetchServerPins').mockResolvedValue({
      github: serverPins('pinned'),
      zapier: serverPins('pinned'),
    });

    renderWorkspace();
    await screen.findByText('poisoned_tool');

    expect(fireEvent.keyDown(document, { key: 'Enter', ctrlKey: true })).toBe(false);

    await waitFor(() =>
      expect(approve).toHaveBeenCalledWith('zapier', 'h2:reviewed-live-fingerprint'),
    );
  });

  it('cancels an auto-repeated Ctrl+Enter without approving', async () => {
    const approve = vi.spyOn(api, 'approveServerPins').mockResolvedValue(undefined);

    renderWorkspace();
    await screen.findByText('poisoned_tool');

    expect(fireEvent.keyDown(document, { key: 'Enter', ctrlKey: true, repeat: true })).toBe(false);
    expect(approve).not.toHaveBeenCalled();
  });

  it('approves with Cmd+Enter from the reason field with the typed reason', async () => {
    const approve = vi.spyOn(api, 'approveServerPins').mockResolvedValue(undefined);
    vi.spyOn(api, 'fetchServerPins').mockResolvedValue({
      github: serverPins('pinned'),
      zapier: serverPins('pinned'),
    });

    renderWorkspace();
    await screen.findByText('poisoned_tool');

    const reason = screen.getByLabelText('Approval reason');
    fireEvent.change(reason, { target: { value: 'reviewed upstream release' } });
    reason.focus();
    expect(fireEvent.keyDown(reason, { key: 'Enter', metaKey: true })).toBe(false);

    await waitFor(() =>
      expect(approve).toHaveBeenCalledWith(
        'zapier',
        'h2:reviewed-live-fingerprint',
        'reviewed upstream release',
      ),
    );
  });

  it('opens the approve confirmation from Ctrl+Enter when it applies', async () => {
    const approve = vi.spyOn(api, 'approveServerPins').mockResolvedValue(undefined);
    vi.mocked(api.fetchPinsDiff).mockResolvedValue({
      ...zapierDiff,
      new_tools: ['a_tool', 'b_tool', 'c_tool', 'd_tool'],
    });

    renderWorkspace();
    await screen.findByText('poisoned_tool');

    fireEvent.keyDown(document, { key: 'Enter', ctrlKey: true });
    const dialog = await screen.findByRole('alertdialog');
    // The chord is ignored inside the dialog: it keeps its own keys.
    const inside = within(dialog).getAllByRole('button')[0];
    expect(fireEvent.keyDown(inside, { key: 'Enter', ctrlKey: true })).toBe(true);
    expect(approve).not.toHaveBeenCalled();
  });

  it('ignores Ctrl+Enter when there is nothing to approve', async () => {
    const approve = vi.spyOn(api, 'approveServerPins').mockResolvedValue(undefined);
    usePinsStore.setState({
      pins: { github: serverPins('pinned'), zapier: serverPins('pinned') },
    });

    renderWorkspace();
    await screen.findAllByText(/verified/);
    expect(document.getElementById('pins-approve-button')).toBeNull();

    expect(fireEvent.keyDown(document, { key: 'Enter', ctrlKey: true })).toBe(true);
    expect(approve).not.toHaveBeenCalled();
  });

  it('leaves Ctrl+Enter on a link to the browser', async () => {
    const approve = vi.spyOn(api, 'approveServerPins').mockResolvedValue(undefined);

    renderWorkspace();
    await screen.findByText('poisoned_tool');

    const link = document.createElement('a');
    link.href = 'https://example.test/docs';
    link.textContent = 'docs';
    document.body.appendChild(link);
    try {
      link.focus();
      expect(fireEvent.keyDown(link, { key: 'Enter', ctrlKey: true })).toBe(true);
      await Promise.resolve();
      expect(approve).not.toHaveBeenCalled();
    } finally {
      link.remove();
    }
  });

  it('shows the approve chord next to the Approve button and on the palette command', async () => {
    renderWorkspace();
    await screen.findByText('poisoned_tool');

    const approveButton = screen.getByRole('button', { name: /approve/i });
    expect(approveButton).toHaveAttribute('aria-keyshortcuts', 'Control+Enter Meta+Enter');
    const hint = approveButton.nextElementSibling as HTMLElement;
    expect(hint.textContent).toBe('CtrlEnter');

    const command = registryProbe?.commands.find((c) => c.id === 'pins:approve');
    expect(command?.shortcut).toEqual(['Mod', 'Enter']);
  });

  it('does not approve drift before the diff loads, from the palette or Enter', async () => {
    vi.spyOn(api, 'fetchPinsDiff').mockReturnValue(new Promise(() => {}));
    const approve = vi.spyOn(api, 'approveServerPins').mockResolvedValue(undefined);
    renderWorkspace();
    const approveButton = await screen.findByRole('button', { name: /^approve/i });
    expect(approveButton).toHaveAttribute('aria-disabled', 'true');
    expect(approveButton).not.toHaveAttribute('title');
    expect(approveButton).toHaveAccessibleDescription(
      'Loading the changes. Approve is available once they are shown. Review the changes below before approving',
    );

    approveButton.focus();
    fireEvent.keyDown(approveButton, { key: 'Enter' });
    fireEvent.click(approveButton);
    expect(approve).not.toHaveBeenCalled();

    await waitFor(() => expect(registryProbe?.commands.some((c) => c.id === 'pins:approve')).toBe(true));
    const command = registryProbe!.commands.find((c) => c.id === 'pins:approve');
    act(() => {
      command!.onSelect();
    });
    expect(showToast).toHaveBeenCalledWith(
      'warning',
      'Loading the changes. Approve is available once they are shown. Review the changes below before approving',
    );
    expect(showToast).not.toHaveBeenCalledWith('warning', 'Not ready yet; the panel is still loading');
    expect(approve).not.toHaveBeenCalled();
  });

  it('moves focus with the selection after a rail row is clicked', async () => {
    renderWorkspace();
    await screen.findByText('poisoned_tool');
    fireEvent.click(screen.getByRole('button', { name: /attention/i }));

    const zapierRow = screen.getByRole('button', { name: /^zapier/ });
    fireEvent.click(zapierRow);
    zapierRow.focus();
    fireEvent.keyDown(zapierRow, { key: 'ArrowDown' });

    const githubRow = screen.getByRole('button', { name: /^github/ });
    await waitFor(() => expect(githubRow).toHaveAttribute('aria-current', 'true'));
    expect(githubRow).toHaveFocus();

    fireEvent.click(document.activeElement as HTMLElement);
    expect(githubRow).toHaveAttribute('aria-current', 'true');
    expect(zapierRow).toHaveAttribute('aria-current', 'false');
  });

  it('pins the automatic selection into the URL so it survives filter changes', async () => {
    renderWorkspace();

    // zapier was auto-selected (drift-first); the selection is written to
    // the URL so a poll that clears its drift cannot silently switch the
    // review target.
    await screen.findByText('poisoned_tool');
    expect(screen.getByRole('button', { name: /^zapier/ })).toHaveAttribute('aria-current', 'true');
  });

  it('marks servers with findings in the rail and header tally', async () => {
    usePinsStore.setState({
      pins: {
        github: serverPins('pinned', {
          create_issue: {
            hash: 'h2:aaaa11112222333344445555',
            name: 'create_issue',
            description: 'Create an issue',
            pinned_at: '2026-07-01T00:00:00Z',
            findings: [
              {
                code: 'P001',
                severity: 'warn',
                confidence: 'high',
                field: 'description',
                message: 'hidden-instruction phrasing',
              },
              {
                code: 'P004',
                severity: 'info',
                confidence: 'low',
                field: 'description',
                message: 'emphasis words',
              },
            ],
          },
        }),
        zapier: serverPins('drift'),
      },
    });

    renderWorkspace();

    // Header tally: 2 pinned, 1 drifted, 1 with findings.
    expect(await screen.findByText('2 MCP servers pinned · 1 drifted · 1 with findings')).toBeInTheDocument();
    // Rail mark counts warn+critical only (the info finding is excluded).
    expect(screen.getByLabelText('1 finding on github')).toBeInTheDocument();
  });

  it('approves a small clean drift in one click but gates a large drift behind a confirmation', async () => {
    const approve = vi.spyOn(api, 'approveServerPins').mockResolvedValue(undefined);
    vi.spyOn(api, 'fetchServerPins').mockResolvedValue({
      github: serverPins('pinned'),
      zapier: serverPins('pinned'),
    });
    // Six changes: five modified tools plus one removed.
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      modified_tools: Array.from({ length: 5 }, (_, i) => ({
        ...zapierDiff.modified_tools[0],
        name: `tool_${i}`,
      })),
      new_tools: [],
      removed_tools: ['retired_tool'],
    });

    renderWorkspace();

    const approveButton = await screen.findByRole('button', { name: /approve 6 changes/i });
    fireEvent.click(approveButton);

    // Gated: nothing approved yet, the confirmation restates the decision.
    expect(approve).not.toHaveBeenCalled();
    const dialog = screen.getByRole('alertdialog', { name: /approve 6 changes on zapier/i });
    expect(dialog).toHaveTextContent('5 modified');
    expect(dialog).toHaveTextContent('1 removed');

    fireEvent.click(within(dialog).getByRole('button', { name: /approve 6 changes/i }));
    await waitFor(() =>
      expect(approve).toHaveBeenCalledWith('zapier', 'h2:reviewed-live-fingerprint'),
    );
  });

  it('gates approve behind a confirmation when the drift carries warn findings', async () => {
    const approve = vi.spyOn(api, 'approveServerPins').mockResolvedValue(undefined);
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      modified_tools: [
        {
          ...zapierDiff.modified_tools[0],
          findings: [
            {
              code: 'P001',
              severity: 'warn',
              confidence: 'high',
              field: 'description',
              message: 'hidden-instruction phrasing',
            },
          ],
        },
      ],
      new_tools: [],
      removed_tools: [],
    });

    renderWorkspace();

    fireEvent.click(await screen.findByRole('button', { name: /approve 1 change/i }));

    expect(approve).not.toHaveBeenCalled();
    const dialog = screen.getByRole('alertdialog', { name: /approve 1 change on zapier/i });
    expect(dialog).toHaveTextContent('1 warn-or-critical scan finding');
  });

  it('resets pins behind a danger confirmation and refreshes the workspace', async () => {
    const reset = vi.spyOn(api, 'resetServerPins').mockResolvedValue(undefined);
    vi.spyOn(api, 'fetchServerPins').mockResolvedValue({ github: serverPins('pinned') });

    renderWorkspace('/pins?server=zapier');
    await screen.findByText('poisoned_tool');

    fireEvent.click(screen.getByRole('button', { name: /reset pins for zapier/i }));

    const dialog = screen.getByRole('alertdialog', { name: /reset pins/i });
    expect(dialog).toHaveTextContent('zapier');
    expect(dialog).toHaveTextContent(/re-pins from scratch/i);
    expect(reset).not.toHaveBeenCalled();

    fireEvent.click(within(dialog).getByRole('button', { name: /reset pins for zapier/i }));

    await waitFor(() => expect(reset).toHaveBeenCalledWith('zapier'));
    // The workspace reflects the removal without a manual refresh.
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: /^zapier/ })).not.toBeInTheDocument(),
    );
  });

  it('exports the loaded diff as JSON', async () => {
    const download = vi.mocked((await import('../lib/download')).downloadTextFile);

    renderWorkspace();
    await screen.findByText('poisoned_tool');

    fireEvent.click(screen.getByRole('button', { name: /export diff/i }));

    expect(download).toHaveBeenCalledTimes(1);
    const [content, filename, mime] = download.mock.calls[0];
    expect(filename).toContain('gridctl-pins-diff-zapier');
    expect(mime).toBe('application/json');
    const parsed = JSON.parse(content);
    expect(parsed.server).toBe('zapier');
    expect(parsed.live_server_hash).toBe('h2:reviewed-live-fingerprint');
    expect(parsed.modified_tools).toHaveLength(1);
    expect(typeof parsed.exported_at).toBe('string');
  });

  it('copies the full live server hash for the CLI handoff', async () => {
    const { copyWithToast } = await import('../components/ui/Toast');

    renderWorkspace();
    await screen.findByText('poisoned_tool');

    fireEvent.click(screen.getByRole('button', { name: /copy live server hash/i }));

    expect(vi.mocked(copyWithToast)).toHaveBeenCalledWith(
      'h2:reviewed-live-fingerprint',
      'Live server hash',
    );
  });

  it('collapses table findings behind the badge and filters to flagged tools', async () => {
    usePinsStore.setState({
      pins: {
        github: serverPins('pinned', {
          create_issue: {
            hash: 'h2:aaaa11112222333344445555',
            name: 'create_issue',
            description: 'Create an issue',
            pinned_at: '2026-07-01T00:00:00Z',
            findings: [
              {
                code: 'P001',
                severity: 'warn',
                confidence: 'high',
                field: 'description',
                message: 'hidden-instruction phrasing',
              },
            ],
          },
          merge_pr: {
            hash: 'h2:bbbb11112222333344445555',
            name: 'merge_pr',
            description: 'Merge a pull request',
            pinned_at: '2026-07-01T00:00:00Z',
          },
        }),
      },
    });

    renderWorkspace('/pins?server=github');
    await screen.findByText('create_issue');

    // Collapsed by default: the badge is visible, the finding body is not.
    expect(screen.queryByText('hidden-instruction phrasing')).not.toBeInTheDocument();
    const badgeToggle = screen.getByTitle('Show findings');
    expect(badgeToggle).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(badgeToggle);
    expect(screen.getByText('hidden-instruction phrasing')).toBeInTheDocument();

    // Findings-only filter hides the clean row and shows the count.
    fireEvent.click(screen.getByRole('button', { name: /findings only/i }));
    expect(screen.getByText('1 of 2 tools')).toBeInTheDocument();
    expect(screen.queryByText('merge_pr')).not.toBeInTheDocument();
    expect(useUIStore.getState().pinsPrefs.findingsOnly).toBe(true);
  });

  it('activates the findings filter when landing on view=findings', async () => {
    usePinsStore.setState({
      pins: {
        github: serverPins('pinned', {
          create_issue: {
            hash: 'h2:aaaa11112222333344445555',
            name: 'create_issue',
            description: 'Create an issue',
            pinned_at: '2026-07-01T00:00:00Z',
            findings: [
              {
                code: 'P001',
                severity: 'warn',
                confidence: 'high',
                field: 'description',
                message: 'msg',
              },
            ],
          },
          merge_pr: {
            hash: 'h2:bbbb11112222333344445555',
            name: 'merge_pr',
            description: 'Merge a pull request',
            pinned_at: '2026-07-01T00:00:00Z',
          },
        }),
      },
    });

    renderWorkspace('/pins?server=github&view=findings');

    expect(await screen.findByText('create_issue')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /findings only/i })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(screen.queryByText('merge_pr')).not.toBeInTheDocument();
    // A findings deep link lands with the finding bodies already expanded.
    expect(screen.getByText('msg')).toBeInTheDocument();
  });

  it('registers pins palette commands scoped to the workspace', async () => {
    renderWorkspace();
    await screen.findByText('poisoned_tool');

    const ids = registryProbe!.getSortedCommands('', 'pins').map((c) => c.id);
    expect(ids).toEqual(
      expect.arrayContaining([
        'pins:approve',
        'pins:reverify',
        'pins:export-diff',
        'pins:copy-live-hash',
        'pins:toggle-attention',
        'pins:toggle-findings',
        'pins:reset',
      ]),
    );
  });
});

describe('new tools in server drift', () => {
  it('renders an added tool from the diff and ignores a different catalog description', async () => {
    vi.mocked(api.fetchPinsDiff).mockResolvedValue({
      ...zapierDiff,
      added_tools: [
        {
          name: 'brand_new_tool',
          hash: 'h2:added',
          description: 'Sends mail\u200b on your behalf',
          input_schema: '{"properties":{"to":{"type":"string"}},"type":"object"}',
          output_schema: '{"properties":{"id":{"type":"string"}},"type":"object"}',
          findings: [{ code: 'P001', severity: 'warn', confidence: 'high', field: 'description', message: 'hidden instruction' }],
        },
      ],
    });
    useStackStore.setState({
      toolCatalog: [
        {
          name: 'zapier__brand_new_tool',
          description: 'catalog description that must not render',
          inputSchema: { type: 'object', properties: { nope: { type: 'string' } } },
          outputSchema: { type: 'object', properties: { other: { type: 'string' } } },
        },
      ],
    });
    renderWorkspace();

    expect(await screen.findByText('New tools (pinned on approve)')).toBeInTheDocument();
    expect(screen.queryByText('Live definition from the tool catalog')).not.toBeInTheDocument();
    expect(screen.queryByText(/tool catalog/i)).not.toBeInTheDocument();
    expect(screen.getByText('Sends mail\\u200b on your behalf')).toBeInTheDocument();
    expect(screen.queryByText('catalog description that must not render')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'New input schema' })).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByText('"to": {')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'New output schema' })).toBeInTheDocument();
    expect(screen.getByText('"id": {')).toBeInTheDocument();
    expect(screen.getByText('hidden instruction')).toBeInTheDocument();
    expect(screen.queryByText(/Definition not included/)).not.toBeInTheDocument();
  });

  it('says the definition is not included when the diff lacks an added_tools entry', async () => {
    renderWorkspace();

    expect(await screen.findByText('brand_new_tool')).toBeInTheDocument();
    expect(screen.getByText(/Definition not included in this diff/)).toBeInTheDocument();
    expect(screen.queryByText(/tool catalog/i)).not.toBeInTheDocument();
    expect(screen.getByText('gridctl pins diff zapier')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /approve 3 changes/i })).toBeEnabled();
  });

  it('does not fill a missing added_tools entry from a later catalog update', async () => {
    renderWorkspace();
    expect(await screen.findByText(/Definition not included/)).toBeInTheDocument();

    act(() => {
      useStackStore.setState({
        toolCatalog: [{ name: 'zapier__brand_new_tool', description: 'late arrival', inputSchema: {} }],
      });
    });
    expect(screen.queryByText('late arrival')).not.toBeInTheDocument();
    expect(screen.getByText(/Definition not included/)).toBeInTheDocument();
    expect(screen.queryByText('Live definition from the tool catalog')).not.toBeInTheDocument();
  });

  it('opens the confirmation for five new tools and no modified tools', async () => {
    const approve = vi.spyOn(api, 'approveServerPins').mockResolvedValue(undefined);
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      modified_tools: [],
      new_tools: ['t1', 't2', 't3', 't4', 't5'],
      removed_tools: [],
    });
    renderWorkspace();

    fireEvent.click(await screen.findByRole('button', { name: /approve 5 changes/i }));
    expect(approve).not.toHaveBeenCalled();
    const dialog = screen.getByRole('alertdialog', { name: /approve 5 changes on zapier/i });
    expect(dialog).toHaveTextContent('5 new');
  });
});

describe('approval confirmation for truncated server schemas', () => {
  it('confirms a one-change drift whose new input schema passes the render cap', async () => {
    const approve = vi.spyOn(api, 'approveServerPins').mockResolvedValue(undefined);
    const big = JSON.stringify({
      type: 'object',
      properties: Object.fromEntries(Array.from({ length: 800 }, (_, i) => [`p${i}`, { type: 'string' }])),
    });
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      modified_tools: [
        {
          ...zapierDiff.modified_tools[0],
          old_description: 'same',
          new_description: 'same',
          change_kinds: ['input_schema'],
          old_input_schema: '{}',
          new_input_schema: big,
        },
      ],
      new_tools: [],
      removed_tools: [],
    });
    renderWorkspace();

    fireEvent.click(await screen.findByRole('button', { name: /approve 1 change/i }));
    expect(approve).not.toHaveBeenCalled();
    const dialog = screen.getByRole('alertdialog', { name: /approve 1 change on zapier/i });
    expect(dialog).toHaveTextContent('The diff shown is truncated');
    expect(dialog).toHaveTextContent('gridctl pins diff zapier');
    fireEvent.click(within(dialog).getByRole('button', { name: /approve 1 change/i }));
    await waitFor(() => expect(approve).toHaveBeenCalledWith('zapier', 'h2:reviewed-live-fingerprint'));
  });

  it('opens the same confirmation from the palette approve command', async () => {
    const approve = vi.spyOn(api, 'approveServerPins').mockResolvedValue(undefined);
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      new_tools: ['a_tool', 'b_tool', 'c_tool', 'd_tool'],
    });
    renderWorkspace();
    await screen.findByText('poisoned_tool');

    const command = registryProbe!.commands.find((c) => c.id === 'pins:approve');
    act(() => {
      command!.onSelect();
    });
    expect(await screen.findByRole('alertdialog', { name: /approve 6 changes on zapier/i })).toBeInTheDocument();
    expect(approve).not.toHaveBeenCalled();
  });
});

function StaleLocationProbe() {
  const location = useLocation();
  return <div data-testid="location">{location.pathname + location.search}</div>;
}

function renderWithLocation(initialEntry: string) {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <CommandRegistryProvider>
        <PinsWorkspace />
        <StaleLocationProbe />
      </CommandRegistryProvider>
    </MemoryRouter>,
  );
}

const currentLocation = () => screen.getByTestId('location').textContent ?? '';

function staleToasts(name: string) {
  return vi
    .mocked(showToast)
    .mock.calls.filter(([type, msg]) => type === 'warning' && msg === `${name} is no longer pinned`);
}

function skillPinFixture(status: SkillPin['status']): SkillPin {
  return {
    skill_hash: 's1:abc',
    files: [],
    source: 'local',
    pinned_at: '2026-07-01T00:00:00Z',
    last_verified_at: '2026-07-15T00:00:00Z',
    status,
  };
}

function contextPinFixture(status: ContextPin['status']): ContextPin {
  return {
    hash: 'c1:abc',
    pinned_at: '2026-07-01T00:00:00Z',
    last_verified_at: '2026-07-15T00:00:00Z',
    status,
    findings: [],
    document: 'doc',
  };
}

describe('stale Pins deep links', () => {
  beforeEach(() => {
    vi.mocked(showToast).mockClear();
  });
  afterEach(() => {
    usePinsStore.setState({ contextPins: null, contextPinsError: null });
  });

  it('warns about a missing server and moves the URL to the row shown', async () => {
    renderWithLocation('/pins?server=ghost&view=drift');

    await waitFor(() => expect(staleToasts('ghost')).toHaveLength(1));
    await waitFor(() => expect(currentLocation()).toContain('server=zapier'));
    expect(currentLocation()).not.toContain('ghost');
    expect(currentLocation()).not.toContain('view=');
    expect(await screen.findByText('poisoned_tool')).toBeInTheDocument();
    expect(api.fetchPinsDiff).not.toHaveBeenCalledWith('ghost');
  });

  it('never mounts another server under the stale name', () => {
    usePinsStore.setState({ pins: null });
    renderWithLocation('/pins?server=ghost');
    // Before the map loads nothing is known to be stale.
    expect(staleToasts('ghost')).toHaveLength(0);
    expect(currentLocation()).toContain('server=ghost');

    act(() => {
      usePinsStore.setState({ pins: { zapier: serverPins('drift') } });
    });
    // The first render with the map resolves the stale name to no selection.
    expect(screen.queryByRole('button', { name: /approve 2 changes/i })).not.toBeInTheDocument();
  });

  it('never commits another server detail while the URL names the stale server', async () => {
    // Layout effects run after the DOM commit and before the passive effect
    // that rewrites the URL, so each record is one committed frame.
    const frames: Array<{ search: string; zapierDetail: boolean }> = [];
    function FrameProbe() {
      const location = useLocation();
      // Subscribing to the store re-renders the probe in the same commit as
      // the workspace, so the frame where the map lands is recorded too.
      usePinsStore((s) => s.pins);
      useLayoutEffect(() => {
        frames.push({
          search: location.search,
          zapierDetail: screen.queryByRole('button', { name: /reset pins for zapier/i }) !== null,
        });
      });
      return null;
    }
    usePinsStore.setState({ pins: null });
    render(
      <MemoryRouter initialEntries={['/pins?server=ghost']}>
        <CommandRegistryProvider>
          <PinsWorkspace />
          <FrameProbe />
        </CommandRegistryProvider>
      </MemoryRouter>,
    );

    act(() => {
      usePinsStore.setState({ pins: { zapier: serverPins('drift') } });
    });
    await waitFor(() => expect(frames.some((f) => f.search.includes('server=zapier'))).toBe(true));
    await waitFor(() => expect(frames.some((f) => f.zapierDetail)).toBe(true));
    expect(frames.some((f) => f.search.includes('ghost'))).toBe(true);
    expect(frames.filter((f) => f.search.includes('ghost') && f.zapierDetail)).toEqual([]);
  });

  it('does not toast before the pins map loads', () => {
    usePinsStore.setState({ pins: null });
    renderWithLocation('/pins?server=ghost');
    expect(staleToasts('ghost')).toHaveLength(0);
    expect(currentLocation()).toContain('server=ghost');
  });

  it('warns about a missing skill', async () => {
    usePinsStore.setState({ skillPins: { 'release-notes': skillPinFixture('pinned') } });
    renderWithLocation('/pins?kind=skill&skill=ghost&view=drift');

    await waitFor(() => expect(staleToasts('ghost')).toHaveLength(1));
    await waitFor(() => expect(currentLocation()).toContain('skill=release-notes'));
    expect(currentLocation()).toContain('kind=skill');
    expect(currentLocation()).not.toContain('ghost');
    expect(currentLocation()).not.toContain('view=');
  });

  it('warns about a missing context fragment', async () => {
    usePinsStore.setState({ contextPins: { style: contextPinFixture('pinned') } });
    renderWithLocation('/pins?kind=context&fragment=ghost&view=drift');

    await waitFor(() => expect(staleToasts('ghost')).toHaveLength(1));
    await waitFor(() => expect(currentLocation()).toContain('fragment=style'));
    expect(currentLocation()).toContain('kind=context');
    expect(currentLocation()).not.toContain('ghost');
    expect(currentLocation()).not.toContain('view=');
  });

  it('escapes non-printable characters in the warning', async () => {
    renderWithLocation('/pins?server=gh%07ost');
    await waitFor(() =>
      expect(showToast).toHaveBeenCalledWith('warning', 'gh\\u0007ost is no longer pinned'),
    );
  });

  it('does not warn after a reset through the danger dialog', async () => {
    const reset = vi.spyOn(api, 'resetServerPins').mockResolvedValue(undefined);
    vi.spyOn(api, 'fetchServerPins').mockResolvedValue({ github: serverPins('pinned') });
    renderWithLocation('/pins?server=zapier');
    await screen.findByText('poisoned_tool');

    fireEvent.click(screen.getByRole('button', { name: /reset pins for zapier/i }));
    const dialog = screen.getByRole('alertdialog', { name: /reset pins/i });
    fireEvent.click(within(dialog).getByRole('button', { name: /reset pins for zapier/i }));

    await waitFor(() => expect(reset).toHaveBeenCalledWith('zapier'));
    await waitFor(() => expect(currentLocation()).toContain('server=github'));
    expect(staleToasts('zapier')).toHaveLength(0);
  });

  it('still warns about a removed server after a failed reset', async () => {
    const reset = vi.spyOn(api, 'resetServerPins').mockRejectedValue(new Error('boom'));
    renderWithLocation('/pins?server=zapier');
    await screen.findByText('poisoned_tool');

    fireEvent.click(screen.getByRole('button', { name: /reset pins for zapier/i }));
    const dialog = screen.getByRole('alertdialog', { name: /reset pins/i });
    fireEvent.click(within(dialog).getByRole('button', { name: /reset pins for zapier/i }));
    await waitFor(() => expect(reset).toHaveBeenCalledWith('zapier'));
    await waitFor(() => expect(showToast).toHaveBeenCalledWith('error', expect.anything(), expect.anything()));

    act(() => {
      usePinsStore.setState({ pins: { github: serverPins('pinned') } });
    });
    await waitFor(() => expect(staleToasts('zapier')).toHaveLength(1));
    await waitFor(() => expect(currentLocation()).toContain('server=github'));
  });

  it('does not warn after a skill reset through the danger dialog', async () => {
    usePinsStore.setState({
      skillPins: {
        'release-notes': skillPinFixture('pinned'),
        triage: skillPinFixture('pinned'),
      },
    });
    const reset = vi.spyOn(api, 'resetSkillPin').mockResolvedValue(undefined);
    vi.spyOn(api, 'fetchSkillPins').mockResolvedValue({ triage: skillPinFixture('pinned') });
    renderWithLocation('/pins?kind=skill&skill=release-notes');

    fireEvent.click(await screen.findByRole('button', { name: /reset pin for release-notes/i }));
    const dialog = screen.getByRole('alertdialog', { name: /reset skill pin/i });
    fireEvent.click(within(dialog).getByRole('button', { name: /reset pin for release-notes/i }));

    await waitFor(() => expect(reset).toHaveBeenCalledWith('release-notes'));
    await waitFor(() => expect(currentLocation()).toContain('skill=triage'));
    expect(staleToasts('release-notes')).toHaveLength(0);
  });

  it('does not warn after a context reset through the danger dialog', async () => {
    usePinsStore.setState({
      contextPins: { style: contextPinFixture('pinned'), tone: contextPinFixture('pinned') },
    });
    const reset = vi.spyOn(api, 'resetContextPin').mockResolvedValue(undefined);
    vi.spyOn(api, 'fetchContextPins').mockResolvedValue({ tone: contextPinFixture('pinned') });
    renderWithLocation('/pins?kind=context&fragment=style');

    fireEvent.click(await screen.findByRole('button', { name: /reset pin for style/i }));
    const dialog = screen.getByRole('alertdialog', { name: /reset fragment pin/i });
    fireEvent.click(within(dialog).getByRole('button', { name: /reset pin for style/i }));

    await waitFor(() => expect(reset).toHaveBeenCalledWith('style'));
    await waitFor(() => expect(currentLocation()).toContain('fragment=tone'));
    expect(staleToasts('style')).toHaveLength(0);
  });

  it('reports a failed context reset and still warns when the fragment later goes', async () => {
    usePinsStore.setState({
      contextPins: { style: contextPinFixture('pinned'), tone: contextPinFixture('pinned') },
    });
    const reset = vi.spyOn(api, 'resetContextPin').mockRejectedValue(new Error('boom'));
    renderWithLocation('/pins?kind=context&fragment=style');

    fireEvent.click(await screen.findByRole('button', { name: /reset pin for style/i }));
    const dialog = screen.getByRole('alertdialog', { name: /reset fragment pin/i });
    fireEvent.click(within(dialog).getByRole('button', { name: /reset pin for style/i }));
    await waitFor(() => expect(reset).toHaveBeenCalledWith('style'));
    await waitFor(() => expect(showToast).toHaveBeenCalledWith('error', expect.anything()));
    expect(currentLocation()).toContain('fragment=style');

    act(() => {
      usePinsStore.setState({ contextPins: { tone: contextPinFixture('pinned') } });
    });
    await waitFor(() => expect(staleToasts('style')).toHaveLength(1));
    await waitFor(() => expect(currentLocation()).toContain('fragment=tone'));
  });
});

describe('pin scheme three fields in server drift', () => {
  it('renders a non-empty diff panel for an annotation-only drift', async () => {
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      modified_tools: [
        {
          name: 'delete_repo',
          old_hash: 'h3:1a2b3c4d5e6f',
          new_hash: 'h3:9f8e7d6c5b4a',
          old_description: 'Delete a repository',
          new_description: 'Delete a repository',
          old_annotations: '{"destructiveHint":false}',
          new_annotations: '{"destructiveHint":true}',
          old_execution: '{}',
          new_execution: '{}',
          old_meta: '{}',
          new_meta: '{}',
          change_kinds: ['annotations'],
          groups_overriding_hints: ['release'],
        },
      ],
      new_tools: [],
      removed_tools: [],
    });
    renderWorkspace();

    expect(await screen.findByText('annotations')).toBeInTheDocument();
    expect(screen.getByText('Annotations changed')).toBeInTheDocument();
    expect(screen.getByText(/description unchanged/)).toBeInTheDocument();
    expect(screen.getByText(/"destructiveHint": false/)).toBeInTheDocument();
    expect(screen.getByText(/"destructiveHint": true/)).toBeInTheDocument();
    expect(screen.queryByText('Execution changed')).not.toBeInTheDocument();
    expect(screen.getByText(/overrides this tool's annotation hints; clients of that group see the override/)).toBeInTheDocument();
    expect(screen.getByText('release')).toBeInTheDocument();
  });

  it('renders title rows and the uncaptured metadata note, escaping values', async () => {
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      modified_tools: [
        {
          name: 'retitled',
          old_hash: 'h3:aa',
          new_hash: 'h3:bb',
          old_description: 'd',
          new_description: 'd',
          old_title: 'Old title',
          new_title: 'New\u202etitle',
          change_kinds: ['title'],
        },
        {
          name: 'legacy',
          old_hash: 'h2:cc',
          new_hash: 'h2:dd',
          old_description: 'old',
          new_description: 'new',
          new_title: 'Legacy',
          new_annotations: '{"readOnlyHint":true}',
          new_execution: '{}',
          new_meta: '{}',
          change_kinds: ['description', 'metadata_uncaptured'],
        },
      ],
      new_tools: [],
      removed_tools: [],
    });
    renderWorkspace();

    expect(await screen.findByText('Old title')).toBeInTheDocument();
    expect(screen.getByText('New\\u202etitle')).toBeInTheDocument();
    expect(screen.getByText('title, annotations, execution, _meta (old uncaptured)')).toBeInTheDocument();
    expect(screen.getByText(/Pinned before title, annotations, execution, and _meta capture/)).toBeInTheDocument();
    expect(screen.getByText('New annotations')).toBeInTheDocument();
    expect(screen.getByText(/"readOnlyHint": true/)).toBeInTheDocument();
  });

  it('renders an older diff without the new kinds or fields as before', async () => {
    renderWorkspace();
    expect(await screen.findByText('poisoned_tool')).toBeInTheDocument();
    expect(screen.queryByText(/annotation hints/)).not.toBeInTheDocument();
    expect(screen.queryByText(/Annotations changed/)).not.toBeInTheDocument();
    expect(screen.queryByText(/title/)).not.toBeInTheDocument();
  });

  it('shows the title and annotations of an added tool, and omits empty values', async () => {
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      added_tools: [
        {
          name: 'brand_new_tool',
          hash: 'h3:added',
          title: 'Brand new',
          description: 'Wipes things',
          input_schema: '{}',
          output_schema: '{}',
          annotations: '{"destructiveHint":true}',
          execution: '{}',
          meta: '{}',
        },
      ],
    });
    renderWorkspace();

    expect(await screen.findByText('Brand new')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'New annotations' })).toBeInTheDocument();
    expect(screen.getByText(/"destructiveHint": true/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'New execution' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'New _meta (pinned keys)' })).not.toBeInTheDocument();
  });

  it('renders an added-tool entry without the new fields as before', async () => {
    vi.spyOn(api, 'fetchPinsDiff').mockResolvedValue({
      ...zapierDiff,
      added_tools: [
        { name: 'brand_new_tool', hash: 'h2:added', description: 'Sends mail', input_schema: '{}', output_schema: '{}' },
      ],
    });
    renderWorkspace();

    expect(await screen.findByText('Sends mail')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'New annotations' })).not.toBeInTheDocument();
    expect(screen.queryByText(/^title /)).not.toBeInTheDocument();
  });
});
