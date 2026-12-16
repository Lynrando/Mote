import React from 'react';
import { useAnimatedPresence } from '../hooks/useAnimatedPresence';

export type OverlayMotionVariant = 'pop-in' | 'pop-up';

const MOTION_CLASSES: Record<OverlayMotionVariant, { enter: string; exit: string; exitMs: number }> = {
  'pop-in': { enter: 'mote-pop-in', exit: 'mote-pop-out', exitMs: 150 },
  'pop-up': { enter: 'mote-pop-up', exit: 'mote-pop-up-out', exitMs: 150 },
};

/**
 * Wraps conditional popovers, dropdown menus, and floating bars so they animate
 * smoothly both in AND out (with `inert` + `pointer-events-none` immediately on
 * close so clicks and Escape pass through with zero lag).
 */
export function AnimatedOverlay({
  open,
  variant = 'pop-in',
  className = '',
  role,
  testId,
  children,
}: {
  open: boolean;
  variant?: OverlayMotionVariant;
  className?: string;
  role?: string;
  testId?: string;
  children: React.ReactNode;
}) {
  const spec = MOTION_CLASSES[variant];
  const { mounted, closing } = useAnimatedPresence(open, spec.exitMs);
  if (!mounted) return null;

  return (
    <div
      role={role}
      data-testid={testId}
      inert={closing || undefined}
      className={`${className} ${closing ? spec.exit : spec.enter}`}
    >
      {children}
    </div>
  );
}
