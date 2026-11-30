import { Minus, Plus } from 'lucide-react';
import { cn } from '../../lib/cn';
import { Button } from './Button';
import { IconButton } from './IconButton';

interface ZoomControlsProps {
  fontSize: number;
  onZoomIn: () => void;
  onZoomOut: () => void;
  onReset: () => void;
  isMin: boolean;
  isMax: boolean;
  isDefault: boolean;
}

export function ZoomControls({
  fontSize,
  onZoomIn,
  onZoomOut,
  onReset,
  isMin,
  isMax,
  isDefault,
}: ZoomControlsProps) {
  // The wrapper clips overflow, so each control insets the global outline.
  return (
    <div className="flex items-center gap-0.5 rounded-md border border-border/50 bg-surface-elevated/60 overflow-hidden">
      <IconButton
        icon={Minus}
        onClick={onZoomOut}
        disabled={isMin}
        size="xs"
        variant="ghost"
        className="rounded-none focus-visible:-outline-offset-2"
        ariaLabel="Decrease font size"
        tooltip="Decrease font size (Ctrl+Scroll down)"
      />

      <Button
        variant="ghost"
        size="xs"
        onClick={onReset}
        disabled={isDefault}
        title="Reset font size"
        aria-label={`Reset font size, currently ${fontSize}px`}
        className={cn(
          'h-6 rounded-none px-1.5 py-0 text-3xs font-mono tabular-nums min-w-[32px]',
          'disabled:opacity-100 disabled:cursor-default focus-visible:-outline-offset-2',
          isDefault
            ? 'text-text-muted hover:text-text-muted hover:bg-transparent'
            : 'text-primary hover:text-primary cursor-pointer',
        )}
      >
        {fontSize}px
      </Button>

      <IconButton
        icon={Plus}
        onClick={onZoomIn}
        disabled={isMax}
        size="xs"
        variant="ghost"
        className="rounded-none focus-visible:-outline-offset-2"
        ariaLabel="Increase font size"
        tooltip="Increase font size (Ctrl+Scroll up)"
      />
    </div>
  );
}
