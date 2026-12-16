import React from 'react';
import {
  FloatingPortal,
  autoUpdate,
  flip,
  offset,
  shift,
  useDismiss,
  useFloating,
  useInteractions,
  useTransitionStatus,
  type Placement,
} from '@floating-ui/react';

/**
 * Reusable Floating UI popover with automatic flip/shift viewport clamping,
 * live scroll/resize repositioning (`autoUpdate`), outside-click & Escape dismiss,
 * smooth directional enter + exit transitions, and `data-mote-child-overlay="true"`
 * so parent drawers (e.g. Side-Peek) stay open when pressing Escape to dismiss
 * a nested popover.
 */
export function FloatingPopover({
  open,
  onOpenChange,
  placement = 'bottom-start',
  offsetPx = 6,
  childOverlay = true,
  trigger,
  children,
  className = '',
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  placement?: Placement;
  offsetPx?: number;
  childOverlay?: boolean;
  trigger: (props: {
    ref: (node: HTMLElement | null) => void;
    getReferenceProps: (userProps?: React.HTMLProps<Element>) => Record<string, unknown>;
  }) => React.ReactNode;
  children: React.ReactNode;
  className?: string;
}) {
  const { refs, floatingStyles, context, placement: resolvedPlacement } = useFloating({
    open,
    onOpenChange,
    placement,
    strategy: 'fixed',
    whileElementsMounted: autoUpdate,
    middleware: [
      offset(offsetPx),
      flip({ padding: 12 }),
      shift({ padding: 12 }),
    ],
  });

  const dismiss = useDismiss(context, {
    escapeKey: true,
    outsidePress: true,
    bubbles: { escapeKey: false },
  });

  const { getReferenceProps, getFloatingProps } = useInteractions([dismiss]);
  const { isMounted, status } = useTransitionStatus(context, {
    duration: { open: 240, close: 150 },
  });
  const isTop = resolvedPlacement.startsWith('top');
  const isClosing = status === 'close';
  const motionCls = isClosing
    ? isTop
      ? 'mote-pop-up-out'
      : 'mote-pop-out'
    : isTop
      ? 'mote-pop-up'
      : 'mote-pop-in';

  return (
    <>
      {trigger({
        ref: refs.setReference,
        getReferenceProps,
      })}
      {isMounted && (
        <FloatingPortal>
          <div
            ref={refs.setFloating}
            data-mote-child-overlay={childOverlay && !isClosing ? 'true' : undefined}
            inert={isClosing || undefined}
            style={floatingStyles}
            onClick={(e) => e.stopPropagation()}
            {...getFloatingProps()}
            className={`z-[70] outline-none ${isClosing ? 'pointer-events-none' : ''}`}
          >
            <div className={`${motionCls} ${className}`}>{children}</div>
          </div>
        </FloatingPortal>
      )}
    </>
  );
}
