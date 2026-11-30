import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import '@testing-library/jest-dom';
import { ConfigDiff, UnifiedConfigDiff } from '../components/connections/ConfigDiff';
import { MAX_DIFF_LINES } from '../lib/diff';

describe('ConfigDiff', () => {
  it('says when a before/after diff is truncated', () => {
    const before = Array.from({ length: MAX_DIFF_LINES }, () => 'old').join('\n');
    const after = Array.from({ length: MAX_DIFF_LINES }, () => 'new').join('\n');
    render(<ConfigDiff before={before} after={after} label="config diff" />);
    expect(screen.getByText(`Diff truncated at ${MAX_DIFF_LINES} lines.`)).toBeInTheDocument();
  });

  it('says when a unified diff is truncated', () => {
    const diff = Array.from({ length: MAX_DIFF_LINES + 1 }, (_, i) => `+line ${i}`).join('\n');
    render(<UnifiedConfigDiff diff={diff} label="Diff" />);
    expect(screen.getByText(`Diff truncated at ${MAX_DIFF_LINES} lines.`)).toBeInTheDocument();
  });

  it('escapes a server-supplied diff label', () => {
    render(<UnifiedConfigDiff diff={'@@ -1 +1 @@\n-a\n+b'} label={'path\u200b'} />);
    expect(screen.getByRole('region', { name: 'path\\u200b' })).toBeInTheDocument();
    expect(screen.getByText('path\\u200b')).toBeInTheDocument();
  });
});
