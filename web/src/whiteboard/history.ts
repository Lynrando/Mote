export const MAX_HISTORY_STEPS = 100;

export interface HistoryState<T> {
  past: T[];
  present: T;
  future: T[];
}

export function createHistory<T>(initial: T): HistoryState<T> {
  return {
    past: [],
    present: initial,
    future: [],
  };
}

export function canUndo<T>(state: HistoryState<T>): boolean {
  return state.past.length > 0;
}

export function canRedo<T>(state: HistoryState<T>): boolean {
  return state.future.length > 0;
}

/**
 * Pushes a new committed snapshot onto the undo stack, clearing redo history.
 */
export function pushHistory<T>(
  state: HistoryState<T>,
  next: T,
  maxSteps = MAX_HISTORY_STEPS,
): HistoryState<T> {
  if (Object.is(state.present, next)) return state;
  const past = [...state.past, state.present];
  if (past.length > maxSteps) {
    past.splice(0, past.length - maxSteps);
  }
  return {
    past,
    present: next,
    future: [],
  };
}

/**
 * Replaces the live present state without adding an undo step (used during active drag/draw).
 */
export function replacePresent<T>(state: HistoryState<T>, next: T): HistoryState<T> {
  if (Object.is(state.present, next)) return state;
  return {
    ...state,
    present: next,
  };
}

/**
 * Commits a multi-frame interaction (drag, resize, freehand draw) as a single undo step
 * from `baseSnapshot` (state before gesture began) to `finalSnapshot`.
 */
export function commitHistory<T>(
  state: HistoryState<T>,
  baseSnapshot: T,
  finalSnapshot: T,
  maxSteps = MAX_HISTORY_STEPS,
): HistoryState<T> {
  if (Object.is(baseSnapshot, finalSnapshot)) {
    return replacePresent(state, finalSnapshot);
  }
  const past = [...state.past, baseSnapshot];
  if (past.length > maxSteps) {
    past.splice(0, past.length - maxSteps);
  }
  return {
    past,
    present: finalSnapshot,
    future: [],
  };
}

export function undoHistory<T>(state: HistoryState<T>): HistoryState<T> {
  if (state.past.length === 0) return state;
  const previous = state.past[state.past.length - 1]!;
  return {
    past: state.past.slice(0, -1),
    present: previous,
    future: [state.present, ...state.future],
  };
}

export function redoHistory<T>(state: HistoryState<T>): HistoryState<T> {
  if (state.future.length === 0) return state;
  const next = state.future[0]!;
  return {
    past: [...state.past, state.present],
    present: next,
    future: state.future.slice(1),
  };
}
