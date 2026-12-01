import { describe, expect, it, vi } from 'vitest';
import { render } from '@testing-library/react';
import { LAYOUT } from '../lib/constants';
import { pxToRem } from '../lib/zoomSize';
import { useUIStore } from '../stores/useUIStore';

vi.mock('@xyflow/react', () => ({
  Handle: () => null,
  Position: { Left: 'left', Right: 'right', Top: 'top', Bottom: 'bottom' },
}));

import ClientNode from '../components/graph/ClientNode';
import CustomNode from '../components/graph/CustomNode';
import ToolNode from '../components/graph/ToolNode';
import ToolOverflowNode from '../components/graph/ToolOverflowNode';

describe('canvas node dimensions', () => {
  it('sets fixed card and pill sizes in rem', () => {
    useUIStore.setState({ compactCards: true });
    const { container: tool } = render(
      <ToolNode data={{ type: 'tool', name: 'search', serverName: 'github', serverNodeId: 'mcp-github' }} />,
    );
    expect((tool.firstElementChild as HTMLElement).style.width).toBe(pxToRem(LAYOUT.TOOL_WIDTH));

    const { container: overflow } = render(
      <ToolOverflowNode
        data={{
          type: 'tool-overflow',
          serverName: 'github',
          serverNodeId: 'mcp-github',
          overflowCount: 2,
          hiddenTools: ['a', 'b'],
        }}
      />,
    );
    expect((overflow.firstElementChild as HTMLElement).style.width).toBe(pxToRem(LAYOUT.TOOL_WIDTH));

    const { container: client } = render(
      <ClientNode data={{ type: 'client', name: 'Claude', slug: 'claude', status: 'running', transport: 'http' }} />,
    );
    expect((client.firstElementChild as HTMLElement).style.height).toBe(pxToRem(LAYOUT.CLIENT_HEIGHT_COMPACT));

    const { container: card } = render(
      <CustomNode
        data={{
          type: 'mcp-server',
          name: 'github',
          status: 'running',
          transport: 'http',
          initialized: true,
          toolCount: 1,
          tools: ['search'],
          enabled: true,
        }}
      />,
    );
    expect((card.firstElementChild as HTMLElement).style.height).toBe(pxToRem(LAYOUT.NODE_HEIGHT_COMPACT));
  });
});
