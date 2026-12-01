import { memo, useState, useCallback } from 'react';
import { Handle, Position } from '@xyflow/react';
import { Check, MoreHorizontal, Wrench } from 'lucide-react';
import { cn } from '../../lib/cn';
import { LAYOUT } from '../../lib/constants';
import { pxToRem } from '../../lib/zoomSize';
import { overflowGridShape } from '../../lib/graph/toolFanout';
import { useDismiss } from '../../hooks/useDismiss';
import { useAccessLensTool } from '../../hooks/useAccessLensTool';
import ToolDetailPopover from './ToolDetailPopover';
import type { ToolOverflowNodeData } from '../../types';

interface ToolOverflowNodeProps {
  data: ToolOverflowNodeData;
}

/**
 * The "+N more" aggregate node shown when an expanded server has more tools
 * than the fan-out cap. Clicking it opens an in-node popover listing the
 * remaining tools rather than mounting more canvas nodes, so a large server
 * stays legible. The popover lives inside this single node, anchored to it,
 * so it pans and zooms with the canvas.
 *
 * Each listed tool is itself a button that opens the same canvas-anchored
 * detail popover the visible tool pills use, so the hidden tools are just as
 * inspectable as the ones below the cap.
 */
const ToolOverflowNode = memo(({ data }: ToolOverflowNodeProps) => {
  const [open, setOpen] = useState(false);
  // The hidden tool whose detail popover is showing, or null. Distinct from
  // `open` (the list itself) so the list stays put while a detail is inspected.
  const [selectedTool, setSelectedTool] = useState<string | null>(null);

  const closeAll = useCallback(() => {
    setOpen(false);
    setSelectedTool(null);
  }, []);

  // One wrapper ref covers the trigger, the list, and any open detail popover,
  // so an outside click or Escape dismisses the whole node's overlays at once.
  const wrapperRef = useDismiss<HTMLDivElement>(open || selectedTool !== null, closeAll);

  const toggle = useCallback((event: React.MouseEvent) => {
    // Keep the click from bubbling to the canvas node-selection handler.
    event.stopPropagation();
    setOpen((prev) => !prev);
  }, []);

  // In Access Lens edit mode the hidden-tool rows become grant/revoke toggles,
  // so tools beyond the fan-out cap stay reachable on the canvas (not just in
  // the slide-over). Outside edit mode the rows open the detail popover.
  const { editMode, isOn, toggle: toggleScope } = useAccessLensTool(data.serverName);

  // Hidden tools lay out in columns of 10 growing rightward, so typical lists
  // are fully visible with no scrolling; beyond the column cap the panel
  // scrolls vertically.
  const { rows, cols } = overflowGridShape(data.hiddenTools.length);

  return (
    <div ref={wrapperRef} className="relative nodrag" style={{ width: pxToRem(LAYOUT.TOOL_WIDTH) }}>
      <button
        type="button"
        onClick={toggle}
        aria-expanded={open}
        aria-label={`Show ${data.overflowCount} more ${data.serverName} tools`}
        className={cn(
          'animate-slide-in-right',
          'w-full flex items-center gap-2 px-2.5 rounded-lg',
          'border border-dashed border-text-secondary/40',
          'bg-gradient-to-b from-surface/95 via-surface/90 to-surface/80',
          'text-left',
          'transition-colors duration-200 hover:border-text-secondary/70'
        )}
        style={{ height: pxToRem(LAYOUT.TOOL_HEIGHT) }}
      >
        <MoreHorizontal size={12} className="text-text-secondary flex-shrink-0" />
        <span className="font-mono text-2xs text-text-secondary tracking-tight">
          +{data.overflowCount} more
        </span>
      </button>

      {open && (
        <div
          className={cn(
            'absolute left-0 top-full mt-1.5 z-popover',
            'rounded-lg border border-border bg-surface-elevated/95',
            'backdrop-blur-xl shadow-bevel p-1.5',
            // node-scroll wins overflow-y:auto back from the react-flow
            // overflow:visible !important rule; nowheel lets the wheel scroll
            // the list instead of zooming the canvas.
            'max-h-80 node-scroll nowheel scrollbar-dark animate-fade-in-scale'
          )}
          style={{ width: pxToRem(cols * LAYOUT.TOOL_WIDTH) }}
        >
          <div className="px-1.5 py-1 text-3xs uppercase tracking-widest text-text-muted">
            {data.serverName} · {data.overflowCount} more
          </div>
          <ul
            className="grid gap-y-0.5 gap-x-1.5"
            style={{
              gridAutoFlow: 'column',
              gridTemplateRows: `repeat(${rows}, min-content)`,
              gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))`,
            }}
          >
            {data.hiddenTools.map((tool) => {
              const on = isOn(tool);
              return (
                <li key={tool}>
                  <button
                    type="button"
                    role={editMode ? 'checkbox' : undefined}
                    aria-checked={editMode ? on : undefined}
                    onClick={(e) => {
                      e.stopPropagation();
                      if (editMode) toggleScope(tool);
                      else setSelectedTool(tool);
                    }}
                    aria-label={
                      editMode
                        ? `${on ? 'Revoke' : 'Grant'} ${data.serverName} tool ${tool}`
                        : `Show details for ${data.serverName} tool ${tool}`
                    }
                    className={cn(
                      'w-full flex items-center gap-1.5 px-1.5 py-1 rounded-md text-left',
                      'hover:bg-surface-overlay-3 transition-colors',
                      selectedTool === tool && 'bg-surface-overlay-3',
                      editMode && !on && 'opacity-60',
                    )}
                  >
                    {editMode ? (
                      <span
                        className={cn(
                          'w-3 h-3 rounded border flex items-center justify-center flex-shrink-0',
                          on ? 'bg-primary border-primary' : 'border-border/60 bg-background/50',
                        )}
                      >
                        {on && <Check size={8} className="text-background" aria-hidden="true" />}
                      </span>
                    ) : (
                      <Wrench size={10} className="text-text-secondary flex-shrink-0" aria-hidden="true" />
                    )}
                    <span className="tool-label min-w-0 flex-1 font-mono text-2xs text-text-secondary truncate" title={tool}>
                      {tool}
                    </span>
                  </button>
                </li>
              );
            })}
          </ul>
        </div>
      )}

      <Handle
        type="target"
        position={Position.Left}
        className={cn(
          '!w-2 !h-2 !bg-text-secondary !border-2 !border-background !rounded-full',
          'transition-transform duration-200'
        )}
        id="input"
      />

      {selectedTool && (
        <ToolDetailPopover
          serverName={data.serverName}
          toolName={selectedTool}
          // Top-aligned with the panel (top-full + its mt-1.5), just past its
          // right edge, so the card never covers the list being browsed. Near
          // the canvas's right edge the popover pans the viewport to bring
          // itself into view.
          positionStyle={{ left: pxToRem(cols * LAYOUT.TOOL_WIDTH + 8), top: '100%', marginTop: 6 }}
          onClose={() => setSelectedTool(null)}
        />
      )}
    </div>
  );
});

ToolOverflowNode.displayName = 'ToolOverflowNode';

export default ToolOverflowNode;
