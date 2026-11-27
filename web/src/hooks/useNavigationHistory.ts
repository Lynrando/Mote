import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { navTargetEquals, type NavTarget } from '../components/types';

export type NavigationHistoryEntry =
  | { kind: 'note'; noteId: string; navTarget: NavTarget }
  | { kind: 'whiteboard'; whiteboardId: string; navTarget: NavTarget }
  | { kind: 'view'; navTarget: NavTarget };

export interface NavigationHistoryState {
  entries: NavigationHistoryEntry[];
  index: number;
}

export type HistoryEntryValidator = (entry: NavigationHistoryEntry) => boolean;

const MAX_HISTORY_ENTRIES = 100;

export function historyEntryEquals(a: NavigationHistoryEntry, b: NavigationHistoryEntry): boolean {
  if (a.kind !== b.kind) return false;
  if (a.kind === 'note' && b.kind === 'note') {
    return a.noteId === b.noteId;
  }
  if (a.kind === 'whiteboard' && b.kind === 'whiteboard') {
    return a.whiteboardId === b.whiteboardId;
  }
  return navTargetEquals(a.navTarget, b.navTarget);
}

export function createInitialHistoryState(initial: NavigationHistoryEntry): NavigationHistoryState {
  return { entries: [initial], index: 0 };
}

export function pushHistoryEntry(
  state: NavigationHistoryState,
  next: NavigationHistoryEntry,
  maxSize = MAX_HISTORY_ENTRIES,
): NavigationHistoryState {
  const current = state.entries[state.index];
  if (current && historyEntryEquals(current, next)) {
    return state;
  }
  const truncated = state.entries.slice(0, state.index + 1);
  truncated.push(next);
  if (truncated.length > maxSize) {
    truncated.splice(0, truncated.length - maxSize);
  }
  return {
    entries: truncated,
    index: truncated.length - 1,
  };
}

export function findPreviousValidIndex(
  state: NavigationHistoryState,
  isValid: HistoryEntryValidator = () => true,
): number {
  const current = state.entries[state.index];
  for (let i = state.index - 1; i >= 0; i -= 1) {
    const candidate = state.entries[i]!;
    if (!isValid(candidate)) continue;
    if (current && historyEntryEquals(current, candidate)) continue;
    return i;
  }
  return -1;
}

export function findNextValidIndex(
  state: NavigationHistoryState,
  isValid: HistoryEntryValidator = () => true,
): number {
  const current = state.entries[state.index];
  for (let i = state.index + 1; i < state.entries.length; i += 1) {
    const candidate = state.entries[i]!;
    if (!isValid(candidate)) continue;
    if (current && historyEntryEquals(current, candidate)) continue;
    return i;
  }
  return -1;
}

export function stepHistoryBack(
  state: NavigationHistoryState,
  isValid: HistoryEntryValidator = () => true,
): { state: NavigationHistoryState; entry: NavigationHistoryEntry | null } {
  const targetIdx = findPreviousValidIndex(state, isValid);
  if (targetIdx < 0) return { state, entry: null };
  return {
    state: { entries: state.entries, index: targetIdx },
    entry: state.entries[targetIdx]!,
  };
}

export function stepHistoryForward(
  state: NavigationHistoryState,
  isValid: HistoryEntryValidator = () => true,
): { state: NavigationHistoryState; entry: NavigationHistoryEntry | null } {
  const targetIdx = findNextValidIndex(state, isValid);
  if (targetIdx < 0) return { state, entry: null };
  return {
    state: { entries: state.entries, index: targetIdx },
    entry: state.entries[targetIdx]!,
  };
}

function isEditableElement(el: Element | null): boolean {
  if (!el || !(el instanceof HTMLElement)) return false;
  const tag = el.tagName;
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
  return el.isContentEditable;
}

function isMacPlatform(): boolean {
  if (typeof navigator === 'undefined') return false;
  return /mac|iphone|ipad|ipod/i.test(navigator.platform || navigator.userAgent || '');
}

export interface UseNavigationHistoryOptions {
  initialEntry: NavigationHistoryEntry;
  isEntryValid: HistoryEntryValidator;
  onRestoreEntry: (entry: NavigationHistoryEntry) => void;
  disabled?: boolean;
}

export interface NavigationHistoryControls {
  canGoBack: boolean;
  canGoForward: boolean;
  push: (entry: NavigationHistoryEntry) => void;
  goBack: () => boolean;
  goForward: () => boolean;
}

export function useNavigationHistory({
  initialEntry,
  isEntryValid,
  onRestoreEntry,
  disabled = false,
}: UseNavigationHistoryOptions): NavigationHistoryControls {
  const [state, setState] = useState<NavigationHistoryState>(() =>
    createInitialHistoryState(initialEntry),
  );

  const stateRef = useRef(state);
  stateRef.current = state;

  const isValidRef = useRef(isEntryValid);
  isValidRef.current = isEntryValid;

  const onRestoreRef = useRef(onRestoreEntry);
  onRestoreRef.current = onRestoreEntry;

  const push = useCallback((entry: NavigationHistoryEntry) => {
    setState((prev) => pushHistoryEntry(prev, entry));
  }, []);

  const goBack = useCallback((): boolean => {
    const res = stepHistoryBack(stateRef.current, isValidRef.current);
    if (!res.entry) return false;
    stateRef.current = res.state;
    setState(res.state);
    onRestoreRef.current(res.entry);
    return true;
  }, []);

  const goForward = useCallback((): boolean => {
    const res = stepHistoryForward(stateRef.current, isValidRef.current);
    if (!res.entry) return false;
    stateRef.current = res.state;
    setState(res.state);
    onRestoreRef.current(res.entry);
    return true;
  }, []);

  const canGoBack = useMemo(
    () => findPreviousValidIndex(state, isEntryValid) >= 0,
    [state, isEntryValid],
  );
  const canGoForward = useMemo(
    () => findNextValidIndex(state, isEntryValid) >= 0,
    [state, isEntryValid],
  );

  // Global keyboard shortcuts (⌘[ / ⌘] / Alt+ArrowLeft / Alt+ArrowRight) + mouse side buttons (3 / 4)
  useEffect(() => {
    if (disabled) return;

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.isComposing) return;

      const mod = e.metaKey || e.ctrlKey;
      const isBracketLeft = e.key === '[' || e.code === 'BracketLeft';
      const isBracketRight = e.key === ']' || e.code === 'BracketRight';

      if (mod && !e.altKey && !e.shiftKey && isBracketLeft) {
        e.preventDefault();
        goBack();
        return;
      }
      if (mod && !e.altKey && !e.shiftKey && isBracketRight) {
        e.preventDefault();
        goForward();
        return;
      }

      if (e.altKey && !e.metaKey && !e.ctrlKey && !e.shiftKey) {
        if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
          // On macOS, Option+Left/Right jumps words inside text inputs & rich editor
          if (isMacPlatform() && isEditableElement(document.activeElement)) {
            return;
          }
          e.preventDefault();
          if (e.key === 'ArrowLeft') goBack();
          else goForward();
        }
      }
    };

    const onMouseUp = (e: MouseEvent) => {
      if (e.button === 3) {
        e.preventDefault();
        goBack();
      } else if (e.button === 4) {
        e.preventDefault();
        goForward();
      }
    };

    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('mouseup', onMouseUp);
    return () => {
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('mouseup', onMouseUp);
    };
  }, [disabled, goBack, goForward]);

  return {
    canGoBack,
    canGoForward,
    push,
    goBack,
    goForward,
  };
}
