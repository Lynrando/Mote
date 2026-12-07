package whiteboard

// MaxHistorySteps bounds the immutable undo/redo stack depth.
const MaxHistorySteps = 100

// History manages an immutable 100-step undo/redo snapshot stack.
// Continuous gestures (dragging, resizing, pen drawing, erasing) push a single pre-gesture snapshot on commit.
type History struct {
	past     []Scene
	future   []Scene
	maxSteps int
}

// NewHistory creates an empty History bounded to maxSteps (defaults to MaxHistorySteps).
func NewHistory(maxSteps int) *History {
	if maxSteps <= 0 {
		maxSteps = MaxHistorySteps
	}
	return &History{
		past:     make([]Scene, 0, min(maxSteps, 32)),
		future:   make([]Scene, 0, 16),
		maxSteps: maxSteps,
	}
}

func appendBoundedScene(stack []Scene, item Scene, maxSteps int) []Scene {
	stack = append(stack, item)
	if len(stack) > maxSteps {
		drop := len(stack) - maxSteps
		copy(stack, stack[drop:])
		clear(stack[maxSteps:])
		stack = stack[:maxSteps]
	}
	return stack
}

// Push records a deep-cloned pre-mutation snapshot onto the undo stack and clears redo history.
func (h *History) Push(snapshot Scene) {
	if h == nil {
		return
	}
	h.PushOwned(CloneScene(snapshot))
}

// PushOwned records an already-cloned pre-mutation snapshot onto the undo stack without cloning
// it a second time, taking ownership of snapshot and clearing redo history. Callers must not
// mutate snapshot after calling PushOwned.
func (h *History) PushOwned(snapshot Scene) {
	if h == nil {
		return
	}
	h.past = appendBoundedScene(h.past, snapshot, h.maxSteps)
	clear(h.future)
	h.future = h.future[:0]
}

// Undo pops the previous scene from past and pushes a cloned copy of current onto future.
// Ownership of the popped snapshot transfers to the caller without an extra CloneScene.
func (h *History) Undo(current Scene) (Scene, bool) {
	if h == nil || len(h.past) == 0 {
		return current, false
	}
	last := len(h.past) - 1
	prev := h.past[last]
	h.past[last] = Scene{}
	h.past = h.past[:last]
	h.future = appendBoundedScene(h.future, CloneScene(current), h.maxSteps)
	return prev, true
}

// Redo pops the next scene from future and pushes a cloned copy of current onto past.
// Ownership of the popped snapshot transfers to the caller without an extra CloneScene.
func (h *History) Redo(current Scene) (Scene, bool) {
	if h == nil || len(h.future) == 0 {
		return current, false
	}
	last := len(h.future) - 1
	next := h.future[last]
	h.future[last] = Scene{}
	h.future = h.future[:last]
	h.past = appendBoundedScene(h.past, CloneScene(current), h.maxSteps)
	return next, true
}

// CanUndo reports whether an undo step is available.
func (h *History) CanUndo() bool { return h != nil && len(h.past) > 0 }

// CanRedo reports whether a redo step is available.
func (h *History) CanRedo() bool { return h != nil && len(h.future) > 0 }

// PastLen returns the number of recorded undo steps.
func (h *History) PastLen() int {
	if h == nil {
		return 0
	}
	return len(h.past)
}

// FutureLen returns the number of recorded redo steps.
func (h *History) FutureLen() int {
	if h == nil {
		return 0
	}
	return len(h.future)
}

// Reset clears both past and future stacks and zeroes dropped slots so scenes can be GC'd.
func (h *History) Reset() {
	if h == nil {
		return
	}
	clear(h.past)
	clear(h.future)
	h.past = h.past[:0]
	h.future = h.future[:0]
}
