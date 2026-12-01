import React from 'react';
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import '@testing-library/jest-dom';
import { TokenUsageSection } from '../components/sidebar/TokenUsageSection';
import { useStackStore } from '../stores/useStackStore';
import { useUIStore } from '../stores/useUIStore';
import { fetchTokenMetrics } from '../lib/api';
import type { TokenMetricsResponse, TokenUsage } from '../types';
import source from '../components/sidebar/TokenUsageSection.tsx?raw';

vi.mock('../lib/api', () => ({
  fetchTokenMetrics: vi.fn(),
}));

// ResponsiveContainer waits on ResizeObserver, which the setup polyfill never
// fires. Give the chart a fixed size so the lazy module can paint in jsdom.
vi.mock('recharts', async (importActual) => {
  const actual = await importActual<typeof import('recharts')>();
  return {
    ...actual,
    ResponsiveContainer: ({ children }: { children: React.ReactElement }) =>
      React.isValidElement(children)
        ? React.cloneElement(children as React.ReactElement<{ width?: number; height?: number }>, {
            width: 120,
            height: 32,
          })
        : children,
  };
});

function usage(serverName: string, total = 15): TokenUsage {
  return {
    session: { input_tokens: 10, output_tokens: 5, total_tokens: total },
    per_server: {
      [serverName]: { input_tokens: 10, output_tokens: 5, total_tokens: total },
    },
    format_savings: { original_tokens: 0, formatted_tokens: 0, saved_tokens: 0, savings_percent: 0 },
  };
}

function series(serverName: string): TokenMetricsResponse {
  return {
    range: '30m',
    interval: '1m',
    data_points: [],
    per_server: {
      [serverName]: [
        { timestamp: '2026-12-01T00:00:00Z', input_tokens: 1, output_tokens: 2, total_tokens: 3 },
        { timestamp: '2026-12-01T00:01:00Z', input_tokens: 4, output_tokens: 5, total_tokens: 9 },
      ],
    },
  };
}

beforeEach(() => {
  useUIStore.setState({ sidebarOpen: true });
  useStackStore.setState({ tokenUsage: null });
  vi.mocked(fetchTokenMetrics).mockReset();
});

afterEach(() => {
  cleanup();
  useUIStore.setState({ sidebarOpen: false });
  useStackStore.setState({ tokenUsage: null });
});

describe('TokenUsageSection', () => {
  it('loads the sparkline lazily from SparkChart, not the chart index', () => {
    // Import path only. Resolution is the test below, not this source match.
    expect(source).toMatch(/import\('\.\.\/chart\/SparkChart'\)/);
    expect(source).not.toMatch(/from ['"]\.\.\/chart(\/index)?['"]/);
    expect(source).not.toMatch(/from ['"]\.\.\/chart\/SparkChart['"]/);
  });

  it('shows the labeled trend and resolves the lazy chart when the server has history', async () => {
    const rejections: unknown[] = [];
    const onRejection = (event: PromiseRejectionEvent) => {
      rejections.push(event.reason);
    };
    window.addEventListener('unhandledrejection', onRejection);
    try {
      vi.mocked(fetchTokenMetrics).mockResolvedValue(series('github'));
      useStackStore.setState({ tokenUsage: usage('github') });

      render(<TokenUsageSection serverName="github" />);

      const chart = await screen.findByRole('img', {
        name: 'Token usage trend for github over last 30 minutes',
      });
      expect(chart.querySelector('.h-8.w-full')).not.toBeNull();
      await waitFor(() => {
        expect(chart.querySelector('svg')).not.toBeNull();
      });
      expect(rejections).toEqual([]);
    } finally {
      window.removeEventListener('unhandledrejection', onRejection);
    }
  });

  it('renders nothing when the server has no token usage', () => {
    useStackStore.setState({ tokenUsage: null });
    const { container } = render(<TokenUsageSection serverName="github" />);
    expect(container).toBeEmptyDOMElement();
    expect(fetchTokenMetrics).not.toHaveBeenCalled();
  });

  it('renders nothing when the server total is zero', () => {
    useStackStore.setState({ tokenUsage: usage('github', 0) });
    const { container } = render(<TokenUsageSection serverName="github" />);
    expect(container).toBeEmptyDOMElement();
  });
});
