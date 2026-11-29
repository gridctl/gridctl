import { Fragment } from 'react';
import { cn } from '../../lib/cn';
import { toTitleCase } from '../../lib/text';
import { SkillCard } from './SkillCard';
import { SourceGroupHeader } from './SourceGroupHeader';
import { orderSkillsForGrid, type GroupMode } from '../../lib/skillGrid';
import type { AgentSkill, SkillSourceStatus } from '../../types';

export type { GroupMode };

const GRID_STYLE: React.CSSProperties = {
  display: 'grid',
  gridTemplateColumns: 'repeat(auto-fill, minmax(280px, 1fr))',
  gap: '12px',
};

export interface LibraryGridProps {
  skills: AgentSkill[];
  hasSearch: boolean;
  onEnable: (skill: AgentSkill) => void;
  onDisable: (skill: AgentSkill) => void;
  onEdit: (skill: AgentSkill) => void;
  onDelete: (skill: AgentSkill) => void;
  className?: string;
  /**
   * Grouping mode. When omitted, the grid uses its legacy category-or-flat
   * heuristic — keeping the detached registry window and existing callers
   * unchanged.
   */
  groupMode?: GroupMode;
  /** skill name → owning source, used for provenance grouping and card badges. */
  sourceMap?: Map<string, SkillSourceStatus>;
  /** Active provenance isolate: a source name, `local`, or null. */
  activeSource?: string | null;
  onIsolateSource?: (key: string | null) => void;
  /** Refresh callback invoked after an inline source update. */
  onRefresh?: () => void;
  /** Select a card into the inspector. Optional so the detached grid (which
   *  has no inspector rail) is unaffected. */
  onSelect?: (skill: AgentSkill) => void;
  /** Name of the skill currently shown in the inspector, for active styling. */
  activeSkillName?: string | null;
  /** Multi-select set (skill names). Optional so the detached grid renders no
   *  checkboxes. */
  selectedNames?: Set<string>;
  /** Toggle a card's membership in the multi-select set. */
  onToggleSelect?: (skill: AgentSkill) => void;
  /** Pin the checkboxes visible even with nothing selected (Select mode). */
  selectMode?: boolean;
}

/**
 * Card grid used by both the in-app Library workspace and the detached
 * /library-window page. Section order comes from orderSkillsForGrid so
 * keyboard movement and the painted cards stay the same list.
 */
export function LibraryGrid({
  skills,
  hasSearch,
  onEnable,
  onDisable,
  onEdit,
  onDelete,
  className,
  groupMode,
  sourceMap,
  activeSource = null,
  onIsolateSource,
  onRefresh,
  onSelect,
  activeSkillName = null,
  selectedNames,
  onToggleSelect,
  selectMode = false,
}: LibraryGridProps) {
  const cardHandlers = { onEnable, onDisable, onEdit, onDelete };
  // An existing selection already pins the checkboxes; Select mode pins them
  // up front so the affordance is findable before the first click.
  const selectionActive = selectMode || (selectedNames?.size ?? 0) > 0;
  const sections = orderSkillsForGrid(skills, groupMode, sourceMap);

  const renderCard = (skill: AgentSkill, i: number) => (
    <SkillCard
      key={skill.name}
      skill={skill}
      source={sourceMap?.get(skill.name)}
      onSelect={onSelect}
      isActive={skill.name === activeSkillName}
      onToggleSelect={onToggleSelect}
      selected={selectedNames?.has(skill.name) ?? false}
      selectionActive={selectionActive}
      className={cn(
        'motion-safe:animate-fade-in-scale',
        skill.metadata?.colspan === '2' ? 'col-span-2' : undefined,
      )}
      style={{ animationDelay: `${Math.min(i, 10) * 30}ms` }}
      {...cardHandlers}
    />
  );

  return (
    <div className={cn('p-4', className)} style={GRID_STYLE}>
      {sections.map((section) => (
        <Fragment key={section.key}>
          {section.kind === 'local' && (
            <SourceGroupHeader
              count={section.skills.length}
              hasSearch={hasSearch}
              isActive={activeSource === 'local'}
              onToggle={() => onIsolateSource?.(activeSource === 'local' ? null : 'local')}
            />
          )}
          {section.kind === 'source' && (
            <SourceGroupHeader
              source={section.source}
              count={section.skills.length}
              hasSearch={hasSearch}
              isActive={activeSource === section.source.name}
              onToggle={() =>
                onIsolateSource?.(activeSource === section.source.name ? null : section.source.name)
              }
              onUpdated={onRefresh}
            />
          )}
          {section.kind === 'category' && (
            <div
              style={{ gridColumn: '1 / -1' }}
              className="flex flex-col gap-1 mt-2 first:mt-0 animate-fade-in-scale"
            >
              <div className="flex items-center justify-between">
                <span className="text-3xs uppercase tracking-widest text-text-muted font-medium">
                  {section.categoryKey ? toTitleCase(section.categoryKey) : 'Other'}
                </span>
                <span className="text-3xs px-1.5 rounded-full bg-surface-highlight text-text-muted">
                  {section.skills.length} {hasSearch ? 'matched' : 'skills'}
                </span>
              </div>
              <div className="border-b border-border/30" />
            </div>
          )}
          {section.skills.map(renderCard)}
        </Fragment>
      ))}
    </div>
  );
}
