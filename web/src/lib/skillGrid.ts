import { skillCategory } from './skillMeta';
import type { AgentSkill, SkillSourceStatus } from '../types';

export type GroupMode = 'source' | 'category' | 'none';

export type SkillGridSection =
  | { kind: 'flat'; key: string; skills: AgentSkill[] }
  | { kind: 'local'; key: 'local'; skills: AgentSkill[] }
  | { kind: 'source'; key: string; source: SkillSourceStatus; skills: AgentSkill[] }
  | { kind: 'category'; key: string; categoryKey: string; skills: AgentSkill[] };

function groupByCategory(skills: AgentSkill[]): Map<string, AgentSkill[]> {
  const groups = new Map<string, AgentSkill[]>();
  for (const skill of skills) {
    const key = skillCategory(skill.dir, skill.metadata);
    const group = groups.get(key);
    if (group) group.push(skill);
    else groups.set(key, [skill]);
  }
  return groups;
}

/**
 * On-screen card order for the Library grid. LibraryGrid renders these
 * sections, and the workspace flattens them for keyboard movement, so the
 * two cannot disagree. Within a section, skills keep the order they were
 * given (the workspace sorts first).
 */
export function orderSkillsForGrid(
  skills: AgentSkill[],
  groupMode: GroupMode | undefined,
  sourceMap?: Map<string, SkillSourceStatus>,
): SkillGridSection[] {
  if (groupMode === 'source' && sourceMap) {
    const local: AgentSkill[] = [];
    const bySource = new Map<string, { source: SkillSourceStatus; skills: AgentSkill[] }>();
    for (const skill of skills) {
      const src = sourceMap.get(skill.name);
      if (!src) {
        local.push(skill);
        continue;
      }
      const group = bySource.get(src.name);
      if (group) group.skills.push(skill);
      else bySource.set(src.name, { source: src, skills: [skill] });
    }
    const sections: SkillGridSection[] = [];
    if (local.length > 0) sections.push({ kind: 'local', key: 'local', skills: local });
    const sourceGroups = Array.from(bySource.values()).sort((a, b) =>
      a.source.name.localeCompare(b.source.name),
    );
    for (const group of sourceGroups) {
      sections.push({
        kind: 'source',
        // Prefixed so a source named "local" cannot share the local section's key.
        key: `source:${group.source.name}`,
        source: group.source,
        skills: group.skills,
      });
    }
    return sections;
  }

  if (groupMode === 'none') {
    return [{ kind: 'flat', key: 'flat', skills }];
  }

  const groups = groupByCategory(skills);
  const hasMeaningfulGrouping =
    groups.size > 1 && Array.from(groups.values()).some((group) => group.length > 1);
  if (!hasMeaningfulGrouping) {
    return [{ kind: 'flat', key: 'flat', skills }];
  }

  return Array.from(groups.entries()).map(([categoryKey, groupSkills]) => ({
    kind: 'category' as const,
    key: categoryKey || '__ungrouped__',
    categoryKey,
    skills: groupSkills,
  }));
}

/** Names in the order the grid paints cards, for list keyboard movement. */
export function skillGridNames(sections: readonly SkillGridSection[]): string[] {
  return sections.flatMap((section) => section.skills.map((skill) => skill.name));
}
