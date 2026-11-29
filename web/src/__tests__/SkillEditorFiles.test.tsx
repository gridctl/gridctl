import { describe, it, expect, beforeEach, vi } from 'vitest';
import '@testing-library/jest-dom';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { SkillEditor } from '../components/registry/SkillEditor';
import { fetchSkillFile, fetchSkillFiles, validateSkill } from '../lib/api';
import { showToast } from '../components/ui/Toast';
import type { AgentSkill } from '../types';

vi.mock('../components/ui/Toast', () => ({
  showToast: vi.fn(),
  ToastContainer: () => null,
}));

vi.mock('../lib/api', () => ({
  fetchRegistrySkill: vi.fn(),
  createRegistrySkill: vi.fn().mockResolvedValue({}),
  updateRegistrySkill: vi.fn().mockResolvedValue({}),
  validateSkill: vi.fn().mockResolvedValue({ valid: true, errors: [], warnings: [] }),
  resetSkill: vi.fn().mockResolvedValue({}),
  detachSkill: vi.fn().mockResolvedValue({}),
  fetchSkillFiles: vi.fn().mockResolvedValue([]),
  fetchSkillFile: vi.fn().mockResolvedValue(''),
  writeSkillFile: vi.fn(),
  deleteSkillFile: vi.fn(),
}));

const SKILL: AgentSkill = {
  name: 'incident-triage',
  description: 'Triage incidents quickly',
  state: 'active',
  fileCount: 1,
  body: '# Triage',
};

describe('SkillEditor files', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(validateSkill).mockResolvedValue({ valid: true, errors: [], warnings: [] });
    vi.mocked(fetchSkillFiles).mockResolvedValue([{ path: 'scripts/notes.md', size: 8, isDir: false }]);
    vi.mocked(fetchSkillFile).mockResolvedValue('note body');
  });

  it('previews a file instead of toasting the path', async () => {
    render(<SkillEditor isOpen onClose={() => {}} onSaved={() => {}} skill={SKILL} />);
    fireEvent.click(screen.getByRole('button', { name: /Files/ }));
    fireEvent.click(await screen.findByRole('button', { name: 'notes.md' }));
    expect(await screen.findByRole('region', { name: 'Preview of scripts/notes.md' })).toHaveTextContent('note body');
    await waitFor(() => expect(fetchSkillFile).toHaveBeenCalledWith('incident-triage', 'scripts/notes.md'));
    expect(showToast).not.toHaveBeenCalledWith('success', expect.stringMatching(/^Selected:/));
  });
});
