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
  type Placement,
} from '@floating-ui/react';

/**
 * Reusable Floating UI popover with automatic flip/shift viewport clamping,
 * live scroll/resize repositioning (`autoUpdate`), outside-click & Escape dismiss,
 * and `data-mote-child-overlay="true"` so parent drawers (e.g. Side-Peek) stay open
 * when pressing Escape to dismiss a nested popover.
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
  const motionCls = resolvedPlacement.startsWith('top') ? 'mote-pop-up' : 'mote-pop-in';

  return (
    <>
      {trigger({
        ref: refs.setReference,
        getReferenceProps,
      })}
      {open && (
        <FloatingPortal>
          <div
            ref={refs.setFloating}
            data-mote-child-overlay={childOverlay ? 'true' : undefined}
            style={floatingStyles}
            onClick={(e) => e.stopPropagation()}
            {...getFloatingProps()}
            className="z-[70] outline-none"
          >
            <div className={`${motionCls} ${className}`}>{children}</div>
          </div>
        </FloatingPortal>
      )}
    </>
  );
}
