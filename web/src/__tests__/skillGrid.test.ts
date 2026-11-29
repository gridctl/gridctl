import { describe, expect, it } from 'vitest';
import { orderSkillsForGrid, skillGridNames } from '../lib/skillGrid';
import type { AgentSkill, SkillSourceStatus } from '../types';

function skill(name: string, dir = 'ops'): AgentSkill {
  return { name, description: name, state: 'active', dir, fileCount: 1 };
}

const source = (name: string, skillName: string): SkillSourceStatus => ({
  name,
  repo: `https://github.com/acme/${name}`,
  commitSha: 'abc',
  autoUpdate: false,
  updateInterval: '',
  updateAvailable: false,
  skills: [{ name: skillName, description: skillName, state: 'active', isRemote: true }],
});

describe('orderSkillsForGrid', () => {
  const skills = [skill('alpha', 'ops'), skill('mid', 'tools'), skill('zebra', 'ops')];

  it('keeps input order in a flat grid', () => {
    const sections = orderSkillsForGrid(skills, 'none');
    expect(skillGridNames(sections)).toEqual(['alpha', 'mid', 'zebra']);
  });

  it('puts local skills before imported sources, preserving order within each', () => {
    const sourceMap = new Map<string, SkillSourceStatus>([['mid', source('acme', 'mid')]]);
    const sections = orderSkillsForGrid(skills, 'source', sourceMap);
    expect(sections.map((section) => section.kind)).toEqual(['local', 'source']);
    expect(skillGridNames(sections)).toEqual(['alpha', 'zebra', 'mid']);
  });

  it('sorts imported source sections by source name', () => {
    const sourceMap = new Map<string, SkillSourceStatus>([
      ['zebra', source('zeta', 'zebra')],
      ['alpha', source('acme', 'alpha')],
    ]);
    const sections = orderSkillsForGrid(skills, 'source', sourceMap);
    expect(sections.map((section) => section.key)).toEqual(['local', 'source:acme', 'source:zeta']);
    expect(skillGridNames(sections)).toEqual(['mid', 'alpha', 'zebra']);
  });

  it('does not reuse the local section key for a source named local', () => {
    const sourceMap = new Map<string, SkillSourceStatus>([['alpha', source('local', 'alpha')]]);
    const sections = orderSkillsForGrid([skill('mid'), skill('alpha')], 'source', sourceMap);
    expect(sections.map((section) => section.key)).toEqual(['local', 'source:local']);
  });

  it('groups by category only when the grouping is meaningful', () => {
    const grouped = orderSkillsForGrid(
      [skill('a', 'ops/a'), skill('b', 'ops/b'), skill('c', 'tools/c')],
      'category',
    );
    expect(grouped.map((section) => section.kind)).toEqual(['category', 'category']);
    expect(skillGridNames(grouped)).toEqual(['a', 'b', 'c']);

    const flat = orderSkillsForGrid([skill('a', 'ops'), skill('b', 'tools')], 'category');
    expect(flat).toEqual([{ kind: 'flat', key: 'flat', skills: [skill('a', 'ops'), skill('b', 'tools')] }]);
  });
});
