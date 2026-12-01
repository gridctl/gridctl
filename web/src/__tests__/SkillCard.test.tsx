import { describe, it, expect, beforeEach, vi } from 'vitest';
import '@testing-library/jest-dom';
import { MemoryRouter } from 'react-router';
import { act, render, screen, cleanup, fireEvent, within } from '@testing-library/react';
import { SkillCard } from '../components/registry/SkillCard';
import { useRegistryStore } from '../stores/useRegistryStore';
import type { PackListItem } from '../lib/api';
import type { AgentSkill, SkillSourceStatus } from '../types';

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
    fileCount: 3,
    acceptanceCriteria: ['a', 'b', 'c', 'd'],
    ...overrides,
  } as AgentSkill;
}

const noop = () => {};

function renderCard(
  s: AgentSkill,
  source?: SkillSourceStatus,
  handlers: {
    onSelect?: (skill: AgentSkill) => void;
    onToggleSelect?: (skill: AgentSkill) => void;
    onEdit?: (skill: AgentSkill) => void;
  } = {},
) {
  return render(
    <MemoryRouter><SkillCard
      skill={s}
      onEnable={noop}
      onDisable={noop}
      onEdit={handlers.onEdit ?? noop}
      onDelete={noop}
      source={source}
      onSelect={handlers.onSelect}
      onToggleSelect={handlers.onToggleSelect}
    /></MemoryRouter>,
  );
}

describe('SkillCard', () => {
  it('shows a category label and metadata line for a skill with files and criteria', () => {
    renderCard(skill());
    // Category renders title-cased text (CSS uppercases it visually).
    expect(screen.getByText('Git Workflow')).toBeInTheDocument();
    expect(screen.getByText('3 files · 4 criteria')).toBeInTheDocument();
  });

  it('omits file/criteria segments when there are none, leaving an empty slot', () => {
    renderCard(skill({ fileCount: 0, acceptanceCriteria: [] }));
    expect(screen.queryByText(/\d+\s+files?/)).not.toBeInTheDocument();
    expect(screen.queryByText(/criteri/)).not.toBeInTheDocument();
    // The fixed-height metadata slot is still present (only the category text).
    const meta = screen.getByTestId('skill-meta');
    expect(meta).toBeInTheDocument();
    expect(meta).toHaveTextContent('Git Workflow');
  });

  it('renders a completely empty metadata slot for a skill with no category or summary', () => {
    renderCard(skill({ dir: undefined, fileCount: 0, acceptanceCriteria: [] }));
    expect(screen.queryByText('Git Workflow')).not.toBeInTheDocument();
    // Slot still exists (reserves card height) but carries no visible text.
    expect(screen.getByTestId('skill-meta').textContent).toBe('');
  });

  it('omits the category when the skill has no dir', () => {
    renderCard(skill({ dir: undefined }));
    expect(screen.queryByText('Git Workflow')).not.toBeInTheDocument();
    // Summary still renders.
    expect(screen.getByText('3 files · 4 criteria')).toBeInTheDocument();
  });

  it('keeps the StateBadge rendered in the header', () => {
    renderCard(skill({ state: 'draft' }));
    expect(screen.getByText('draft')).toBeInTheDocument();
  });

  it('still renders the #719 imported-source icon when a source is provided', () => {
    const source: SkillSourceStatus = {
      name: 'acme-skills',
      repo: 'acme/skills',
      autoUpdate: false,
      updateInterval: '',
      updateAvailable: false,
      skills: [],
    };
    renderCard(skill(), source);
    expect(screen.getByLabelText('Imported from acme/skills')).toBeInTheDocument();
    // State badge remains alongside it.
    expect(screen.getByText('active')).toBeInTheDocument();
  });

  it('keeps the skill name readable beside a pack chip', () => {
    const source: SkillSourceStatus = {
      name: 'acme-skills',
      repo: 'acme/skills',
      autoUpdate: false,
      updateInterval: '',
      updateAvailable: false,
      skills: [],
    };
    const pack: PackListItem = {
      name: 'team-pack',
      origin: { source: 'acme-skills', repo: 'https://github.com/acme/skills' },
      counts: { skills: 1, agents: 0, rules: 0, wiring: false },
      applied: true,
      needs_attention: false,
    };
    useRegistryStore.setState({ packs: [pack] });
    renderCard(skill({ state: 'active' }), source);

    const name = screen.getByText('branch-fork');
    expect(name).toHaveAttribute('title', 'branch-fork');
    expect(name.closest('[class*="@container"]')).toBeTruthy();

    const chip = screen.getByTitle('Imported through pack team-pack; open the pack detail');
    expect(chip).toHaveTextContent('team-pack');
    expect(chip.querySelector('span')?.className).toContain('@max-[339px]:hidden');
  });

  it('shows a frontmatter category on the card', () => {
    renderCard(skill({ dir: 'docx', metadata: { category: 'documents' } }));
    expect(within(screen.getByTestId('skill-meta')).getByText('Documents')).toBeInTheDocument();
  });

  it('exposes one inspect button whose description includes the state', () => {
    const { container } = renderCard(skill(), undefined, { onSelect: vi.fn() });
    const button = screen.getByRole('button', { name: 'Inspect branch-fork' });
    expect(button.tagName).toBe('BUTTON');
    expect(button).toHaveAccessibleDescription(/active/);
    expect(button).not.toHaveAccessibleDescription(/sync will skip this/);
    expect(button.className).toContain('after:absolute');
    expect(button.className).toContain('after:inset-0');
    expect(button.className).toContain('focus-visible:after:ring-2');
    expect(button.className).not.toContain('relative');
    expect(container.querySelector('[role="button"]')).toBeNull();
    const body = screen.getByText('branch-fork').closest('[class*="@container"]');
    expect(body).not.toHaveAttribute('role');
    expect(body).not.toHaveAttribute('aria-label');
    expect(body?.className).not.toContain('relative');
  });

  it('describes local edits and pin drift', () => {
    const source: SkillSourceStatus = {
      name: 'acme-skills',
      repo: 'acme/skills',
      autoUpdate: false,
      updateInterval: '',
      updateAvailable: false,
      skills: [],
      driftedSkills: ['branch-fork'],
    };
    renderCard(skill(), source, { onSelect: vi.fn() });
    const inspect = screen.getByRole('button', { name: 'Inspect branch-fork' });
    expect(inspect).toHaveAccessibleDescription(/Modified/);
    expect(inspect).toHaveAccessibleDescription(/Edited locally; a sync will skip this unless you overwrite/);
    const chip = screen.getByText('Modified');
    expect(chip).not.toHaveAttribute('tabindex');
    vi.useFakeTimers();
    fireEvent.mouseEnter(chip);
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(screen.getByRole('tooltip')).toHaveTextContent(
      'Edited locally; a sync will skip this unless you overwrite',
    );
    vi.useRealTimers();

    cleanup();
    renderCard(skill({ governance: { pinStatus: 'drift' } }), undefined, { onSelect: vi.fn() });
    expect(screen.getByRole('button', { name: 'Inspect branch-fork' })).toHaveAccessibleDescription(/Pin drift/);
  });

  it('keeps the checkbox, pack chip, and actions outside the inspect button', () => {
    const source: SkillSourceStatus = {
      name: 'acme-skills',
      repo: 'acme/skills',
      autoUpdate: false,
      updateInterval: '',
      updateAvailable: false,
      skills: [],
    };
    useRegistryStore.setState({
      packs: [{
        name: 'team-pack',
        origin: { source: 'acme-skills', repo: 'https://github.com/acme/skills' },
        counts: { skills: 1, agents: 0, rules: 0, wiring: false },
        applied: true,
        needs_attention: false,
      }],
    });
    const { container } = renderCard(skill(), source, { onSelect: vi.fn(), onToggleSelect: vi.fn() });
    const button = screen.getByRole('button', { name: 'Inspect branch-fork' });
    expect(button.querySelector('button, [role="checkbox"]')).toBeNull();
    expect(container.querySelector('[role="button"]')).toBeNull();

    const interactive = container.querySelectorAll('button, a, [role="checkbox"], [role="link"]');
    for (const el of interactive) {
      expect(el.parentElement?.closest('button, a, [role="checkbox"], [role="link"], [role="button"]')).toBeNull();
    }

    expect(screen.getByRole('checkbox', { name: 'Select branch-fork' }).className).toContain('z-10');
    expect(screen.getByTitle('Imported through pack team-pack; open the pack detail').className).toContain('z-10');
    const overlay = screen.getByRole('button', { name: 'Edit skill' }).closest('[class*="opacity-0"]');
    expect(overlay?.className).toContain('z-10');
    expect(overlay?.className).toContain('group-hover:opacity-100');
    expect(overlay?.className).toContain('group-focus-within:opacity-100');
    expect(overlay?.className).toContain('hover-none:opacity-100');
    expect(overlay?.className).not.toContain('opacity-60');
    expect(container.querySelector('[class*="border-t"]')).toBeNull();
    expect(screen.getByTestId('skill-meta').className).toContain('hover-none:pr-28');
  });

  it('keeps tooltip chips above the stretched inspect target', () => {
    const source: SkillSourceStatus = {
      name: 'acme-skills',
      repo: 'acme/skills',
      autoUpdate: false,
      updateInterval: '',
      updateAvailable: false,
      skills: [],
      driftedSkills: ['branch-fork'],
    };
    renderCard(
      skill({
        governance: { pinStatus: 'drift' },
        modelPreference: { declared: { value: 'opus', sourceKey: 'model' } },
      }),
      source,
      { onSelect: vi.fn() },
    );

    for (const el of [
      screen.getByLabelText('Imported from acme/skills'),
      screen.getByRole('img', { name: 'Pin drift' }),
      screen.getByText('Modified'),
      screen.getByTestId('model-chip'),
    ]) {
      expect(el.className).toContain('relative');
      expect(el.className).toContain('z-10');
    }
  });

  it('opens the inspector only from the inspect button', () => {
    const onSelect = vi.fn();
    const onToggleSelect = vi.fn();
    const onEdit = vi.fn();
    const s = skill();
    renderCard(s, undefined, { onSelect, onToggleSelect, onEdit });

    fireEvent.click(screen.getByRole('button', { name: 'Inspect branch-fork' }));
    expect(onSelect).toHaveBeenCalledWith(s);

    fireEvent.click(screen.getByRole('checkbox', { name: 'Select branch-fork' }));
    expect(onToggleSelect).toHaveBeenCalledWith(s);
    expect(onSelect).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: 'Edit skill' }));
    expect(onEdit).toHaveBeenCalledWith(s);
    expect(onSelect).toHaveBeenCalledTimes(1);
  });

  it('renders the name without an inspect button when selection is omitted', () => {
    renderCard(skill());
    expect(screen.queryByRole('button', { name: /Inspect/ })).not.toBeInTheDocument();
    expect(screen.getByText('branch-fork')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Edit skill' })).toBeInTheDocument();
    expect(screen.queryByText(/State: active/)).not.toBeInTheDocument();
  });

  it('uses singular nouns for a count of one', () => {
    renderCard(skill({ fileCount: 1, acceptanceCriteria: ['only'] }));
    const meta = screen.getByTestId('skill-meta');
    expect(within(meta).getByText('1 file · 1 criterion')).toBeInTheDocument();
  });
});
