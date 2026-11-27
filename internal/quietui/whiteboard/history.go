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

// Push records a deep-cloned pre-mutation snapshot onto the undo stack and clears redo history.
func (h *History) Push(snapshot Scene) {
	if h == nil {
		return
	}
	h.past = append(h.past, CloneScene(snapshot))
	if len(h.past) > h.maxSteps {
		drop := len(h.past) - h.maxSteps
		copy(h.past, h.past[drop:])
		h.past = h.past[:h.maxSteps]
	}
	h.future = h.future[:0]
}

// Undo pops the previous scene from past and pushes current onto future.
func (h *History) Undo(current Scene) (Scene, bool) {
	if h == nil || len(h.past) == 0 {
		return current, false
	}
	prev := h.past[len(h.past)-1]
	h.past = h.past[:len(h.past)-1]
	h.future = append(h.future, CloneScene(current))
	if len(h.future) > h.maxSteps {
		drop := len(h.future) - h.maxSteps
		copy(h.future, h.future[drop:])
		h.future = h.future[:h.maxSteps]
	}
	return CloneScene(prev), true
}

// Redo pops the next scene from future and pushes current onto past.
func (h *History) Redo(current Scene) (Scene, bool) {
	if h == nil || len(h.future) == 0 {
		return current, false
	}
	next := h.future[len(h.future)-1]
	h.future = h.future[:len(h.future)-1]
	h.past = append(h.past, CloneScene(current))
	if len(h.past) > h.maxSteps {
		drop := len(h.past) - h.maxSteps
		copy(h.past, h.past[drop:])
		h.past = h.past[:h.maxSteps]
	}
	return CloneScene(next), true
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

// Reset clears both past and future stacks.
func (h *History) Reset() {
	if h == nil {
		return
	}
	h.past = h.past[:0]
	h.future = h.future[:0]
}
