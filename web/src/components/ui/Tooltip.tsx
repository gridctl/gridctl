import {
  cloneElement,
  isValidElement,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type FocusEvent,
  type MouseEvent,
  type ReactElement,
  type ReactNode,
} from 'react';
import { createPortal } from 'react-dom';
import { cn } from '../../lib/cn';

type Placement = 'top' | 'bottom' | 'left' | 'right';

interface TriggerProps {
  'aria-describedby'?: string;
  onMouseEnter?: (event: MouseEvent<HTMLElement>) => void;
  onMouseLeave?: (event: MouseEvent<HTMLElement>) => void;
  onFocus?: (event: FocusEvent<HTMLElement>) => void;
  onBlur?: (event: FocusEvent<HTMLElement>) => void;
}

interface TooltipProps {
  /** Description shown beside the trigger. Empty content renders the child alone. */
  content?: ReactNode;
  placement?: Placement;
  children: ReactElement<TriggerProps>;
}

const HOVER_OPEN_MS = 300;
const LEAVE_GRACE_MS = 100;
const VIEWPORT_MARGIN = 8;
const GAP = 6;

const OPPOSITE: Record<Placement, Placement> = {
  top: 'bottom',
  bottom: 'top',
  left: 'right',
  right: 'left',
};

// Tooltip is a non-interactive description. It opens on hover and on keyboard
// focus, and focus never moves into it. Links, buttons, and text a user must
// copy belong in a disclosure or Popover, not here.
export function Tooltip({ content, placement = 'top', children }: TooltipProps) {
  const tooltipId = useId();
  const [open, setOpen] = useState(false);
  const [coords, setCoords] = useState<{ top: number; left: number } | null>(null);
  const triggerRef = useRef<HTMLElement | null>(null);
  const bubbleRef = useRef<HTMLDivElement | null>(null);
  const openTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const closeTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const pointerOnTrigger = useRef(false);
  const pointerOnBubble = useRef(false);
  const focused = useRef(false);
  // Escape closes without moving focus. Stay closed until the pointer or focus
  // leaves and comes back, so a still-hovered trigger does not reopen at once.
  const suppressed = useRef(false);

  const empty = isEmptyContent(content);
  const active = !empty && isValidElement(children);

  function clearOpenTimer() {
    if (openTimer.current != null) {
      clearTimeout(openTimer.current);
      openTimer.current = null;
    }
  }

  function clearCloseTimer() {
    if (closeTimer.current != null) {
      clearTimeout(closeTimer.current);
      closeTimer.current = null;
    }
  }

  function rememberTrigger(target: EventTarget | null) {
    if (target instanceof HTMLElement) triggerRef.current = target;
  }

  function show() {
    if (suppressed.current) return;
    clearCloseTimer();
    setOpen(true);
  }

  function hide() {
    clearOpenTimer();
    clearCloseTimer();
    setOpen(false);
  }

  function scheduleOpen() {
    clearOpenTimer();
    openTimer.current = setTimeout(() => {
      openTimer.current = null;
      if (pointerOnTrigger.current) show();
    }, HOVER_OPEN_MS);
  }

  function scheduleClose() {
    clearCloseTimer();
    closeTimer.current = setTimeout(() => {
      closeTimer.current = null;
      if (pointerOnTrigger.current || pointerOnBubble.current || focused.current) return;
      setOpen(false);
    }, LEAVE_GRACE_MS);
  }

  // Drop a bubble that content no longer asks for, in the same render.
  if (empty && open) setOpen(false);

  useEffect(() => {
    return () => {
      if (openTimer.current != null) clearTimeout(openTimer.current);
      if (closeTimer.current != null) clearTimeout(closeTimer.current);
    };
  }, []);

  // Content can disappear while the trigger is focused. The child is then
  // rendered without these handlers, so a later blur never clears the focus
  // hold and a hover stays open. Drop that tracking with the content.
  useEffect(() => {
    if (!empty) return;
    focused.current = false;
    pointerOnTrigger.current = false;
    pointerOnBubble.current = false;
    suppressed.current = false;
    if (openTimer.current != null) {
      clearTimeout(openTimer.current);
      openTimer.current = null;
    }
    if (closeTimer.current != null) {
      clearTimeout(closeTimer.current);
      closeTimer.current = null;
    }
  }, [empty]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      // Capture on window runs before document listeners, so one Escape closes
      // only the tooltip and does not also close a Modal or ConfirmDialog.
      event.stopPropagation();
      suppressed.current = true;
      if (openTimer.current != null) clearTimeout(openTimer.current);
      if (closeTimer.current != null) clearTimeout(closeTimer.current);
      openTimer.current = null;
      closeTimer.current = null;
      setOpen(false);
    };
    const onScroll = (event: Event) => {
      const trigger = triggerRef.current;
      if (!trigger) return;
      const target = event.target;
      const fromWindow =
        target === document || target === document.documentElement || target === document.body;
      if (!fromWindow && !(target instanceof Node && target.contains(trigger))) return;
      if (openTimer.current != null) clearTimeout(openTimer.current);
      if (closeTimer.current != null) clearTimeout(closeTimer.current);
      openTimer.current = null;
      closeTimer.current = null;
      setOpen(false);
    };
    const onResize = () => {
      if (openTimer.current != null) clearTimeout(openTimer.current);
      if (closeTimer.current != null) clearTimeout(closeTimer.current);
      openTimer.current = null;
      closeTimer.current = null;
      setOpen(false);
    };
    window.addEventListener('keydown', onKeyDown, true);
    window.addEventListener('scroll', onScroll, true);
    window.addEventListener('resize', onResize);
    return () => {
      window.removeEventListener('keydown', onKeyDown, true);
      window.removeEventListener('scroll', onScroll, true);
      window.removeEventListener('resize', onResize);
    };
  }, [open]);

  useLayoutEffect(() => {
    if (!open) return;
    const trigger = triggerRef.current;
    const bubble = bubbleRef.current;
    if (!trigger || !bubble) return;
    setCoords(placeTooltip(placement, trigger.getBoundingClientRect(), bubble.getBoundingClientRect()));
  }, [open, placement, content]);

  if (!active) return children;

  const describedBy = [children.props['aria-describedby'], tooltipId].filter(Boolean).join(' ');
  // These handlers run on pointer and focus events. They read refs then, not
  // during render. cloneElement is how the trigger stays the child element.
  // eslint-disable-next-line react-hooks/refs
  const trigger = cloneElement(children, {
    'aria-describedby': describedBy,
    onMouseEnter: (event: MouseEvent<HTMLElement>) => {
      children.props.onMouseEnter?.(event);
      rememberTrigger(event.currentTarget);
      pointerOnTrigger.current = true;
      // A mouseenter only fires after the pointer left, so this is a re-entry.
      suppressed.current = false;
      clearCloseTimer();
      scheduleOpen();
    },
    onMouseLeave: (event: MouseEvent<HTMLElement>) => {
      children.props.onMouseLeave?.(event);
      pointerOnTrigger.current = false;
      clearOpenTimer();
      scheduleClose();
    },
    onFocus: (event: FocusEvent<HTMLElement>) => {
      children.props.onFocus?.(event);
      rememberTrigger(event.currentTarget);
      focused.current = true;
      if (suppressed.current) return;
      clearCloseTimer();
      show();
    },
    onBlur: (event: FocusEvent<HTMLElement>) => {
      children.props.onBlur?.(event);
      focused.current = false;
      suppressed.current = false;
      hide();
    },
  });

  return (
    <>
      {trigger}
      {createPortal(
        <div
          ref={bubbleRef}
          id={tooltipId}
          role="tooltip"
          hidden={!open}
          style={coords ? { top: coords.top, left: coords.left } : undefined}
          onMouseEnter={() => {
            pointerOnBubble.current = true;
            clearCloseTimer();
          }}
          onMouseLeave={() => {
            pointerOnBubble.current = false;
            scheduleClose();
          }}
          className={cn(
            'fixed z-tooltip max-w-[18rem] rounded-md border border-border bg-surface-elevated px-2.5 py-1.5 text-xs text-text-secondary shadow-lg break-words',
            open && 'animate-fade-in-scale',
          )}
        >
          {content}
        </div>,
        document.body,
      )}
    </>
  );
}

function isEmptyContent(content: ReactNode): boolean {
  return content == null || content === false || content === '';
}

function fits(side: Placement, trigger: DOMRect, bubble: DOMRect, vw: number, vh: number): boolean {
  switch (side) {
    case 'top':
      return trigger.top - GAP - bubble.height >= VIEWPORT_MARGIN;
    case 'bottom':
      return trigger.bottom + GAP + bubble.height <= vh - VIEWPORT_MARGIN;
    case 'left':
      return trigger.left - GAP - bubble.width >= VIEWPORT_MARGIN;
    case 'right':
      return trigger.right + GAP + bubble.width <= vw - VIEWPORT_MARGIN;
  }
}

function placeTooltip(preferred: Placement, trigger: DOMRect, bubble: DOMRect): { top: number; left: number } {
  const vw = window.innerWidth;
  const vh = window.innerHeight;
  const side = fits(preferred, trigger, bubble, vw, vh) ? preferred : OPPOSITE[preferred];
  let top = 0;
  let left = 0;
  switch (side) {
    case 'top':
      top = trigger.top - GAP - bubble.height;
      left = trigger.left + trigger.width / 2 - bubble.width / 2;
      break;
    case 'bottom':
      top = trigger.bottom + GAP;
      left = trigger.left + trigger.width / 2 - bubble.width / 2;
      break;
    case 'left':
      top = trigger.top + trigger.height / 2 - bubble.height / 2;
      left = trigger.left - GAP - bubble.width;
      break;
    case 'right':
      top = trigger.top + trigger.height / 2 - bubble.height / 2;
      left = trigger.right + GAP;
      break;
  }
  const maxLeft = Math.max(VIEWPORT_MARGIN, vw - VIEWPORT_MARGIN - bubble.width);
  const maxTop = Math.max(VIEWPORT_MARGIN, vh - VIEWPORT_MARGIN - bubble.height);
  return {
    top: Math.min(Math.max(top, VIEWPORT_MARGIN), maxTop),
    left: Math.min(Math.max(left, VIEWPORT_MARGIN), maxLeft),
  };
}
