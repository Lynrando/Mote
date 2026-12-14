import React, { createContext, useCallback, useContext, useState } from 'react';
import { createPortal } from 'react-dom';

interface TopbarContextValue {
  leftEl: HTMLDivElement | null;
  rightEl: HTMLDivElement | null;
  setLeftEl: (el: HTMLDivElement | null) => void;
  setRightEl: (el: HTMLDivElement | null) => void;
}

const TopbarContext = createContext<TopbarContextValue | null>(null);

export function TopbarProvider({ children }: { children: React.ReactNode }) {
  const [leftEl, setLeftElState] = useState<HTMLDivElement | null>(null);
  const [rightEl, setRightElState] = useState<HTMLDivElement | null>(null);

  const setLeftEl = useCallback((el: HTMLDivElement | null) => setLeftElState(el), []);
  const setRightEl = useCallback((el: HTMLDivElement | null) => setRightElState(el), []);

  return (
    <TopbarContext.Provider value={{ leftEl, rightEl, setLeftEl, setRightEl }}>
      {children}
    </TopbarContext.Provider>
  );
}

export function useTopbarTargets() {
  const ctx = useContext(TopbarContext);
  if (!ctx) throw new Error('useTopbarTargets must be used inside TopbarProvider');
  return ctx;
}

/**
 * Portals contextual breadcrumbs / title / status into the unified single-row macOS topbar.
 * No-ops cleanly when `enabled` is false (e.g. Split View secondary pane or Pinned Note window).
 */
export function TopbarLeft({ enabled = true, children }: { enabled?: boolean; children: React.ReactNode }) {
  const ctx = useContext(TopbarContext);
  if (!enabled || !ctx?.leftEl) return null;
  return createPortal(children, ctx.leftEl);
}

/**
 * Portals contextual page actions (Favorite, Comments, Pin, Document ⋯, Canvas Undo/Layout)
 * into the right side of the unified single-row macOS topbar.
 */
export function TopbarRight({ enabled = true, children }: { enabled?: boolean; children: React.ReactNode }) {
  const ctx = useContext(TopbarContext);
  if (!enabled || !ctx?.rightEl) return null;
  return createPortal(children, ctx.rightEl);
}
