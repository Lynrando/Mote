import { useEffect, useState } from 'react';

/**
 * Keeps an overlay mounted briefly while its GPU exit animation plays so
 * modals, drawers, and sheets fade/slide out smoothly instead of vanishing
 * instantaneously on frame 0.
 */
export function useAnimatedPresence(open: boolean, exitMs = 170): { mounted: boolean; closing: boolean } {
  const [mounted, setMounted] = useState(open);

  useEffect(() => {
    if (open) {
      setMounted(true);
      return;
    }
    if (!mounted) return;
    const timer = window.setTimeout(() => setMounted(false), exitMs);
    return () => window.clearTimeout(timer);
  }, [open, mounted, exitMs]);

  return {
    mounted: open || mounted,
    closing: !open && mounted,
  };
}
