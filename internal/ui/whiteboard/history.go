package whiteboard

import "unsafe"

const (
	// MaxHistorySteps bounds the immutable undo/redo stack depth.
	MaxHistorySteps = 100
	// DefaultMaxHistoryBytes is the soft memory budget across undo and redo snapshots.
	// At least the single most recent undo (or redo, during undo) entry is always retained.
	DefaultMaxHistoryBytes int64 = 32 * 1024 * 1024

	estimatedSceneOverheadBytes   int64 = 64
	estimatedElementOverheadBytes       = int64(unsafe.Sizeof(Element{}))
	estimatedPenPointBytes              = int64(unsafe.Sizeof(PenPoint{}))
	estimatedBindingBytes               = int64(unsafe.Sizeof(ArrowBinding{}))
	estimatedExtraEntryOverhead   int64 = 48
)

// History manages an immutable undo/redo snapshot stack bounded by both step count and a soft byte budget.
// Continuous gestures (dragging, resizing, pen drawing, erasing) push a single pre-gesture snapshot on commit.
type History struct {
	past        []Scene
	future      []Scene
	pastSizes   []int64
	futureSizes []int64
	pastBytes   int64
	futureBytes int64
	maxSteps    int
	maxBytes    int64
}

// NewHistory creates an empty History bounded to maxSteps (defaults to MaxHistorySteps)
// and DefaultMaxHistoryBytes.
func NewHistory(maxSteps int) *History {
	if maxSteps <= 0 {
		maxSteps = MaxHistorySteps
	}
	capHint := min(maxSteps, 32)
	return &History{
		past:        make([]Scene, 0, capHint),
		future:      make([]Scene, 0, 16),
		pastSizes:   make([]int64, 0, capHint),
		futureSizes: make([]int64, 0, 16),
		maxSteps:    maxSteps,
		maxBytes:    DefaultMaxHistoryBytes,
	}
}

func (h *History) byteBudget() int64 {
	if h.maxBytes <= 0 {
		return DefaultMaxHistoryBytes
	}
	return h.maxBytes
}

func estimateSceneBytes(s Scene) int64 {
	total := estimatedSceneOverheadBytes + int64(len(s.Elements))*estimatedElementOverheadBytes
	for i := range s.Elements {
		el := &s.Elements[i]
		total += int64(len(el.ID) + len(el.StrokeColor) + len(el.FillColor) +
			len(el.Text) + len(el.Title) + len(el.Label) +
			len(el.SHA256) + len(el.Alt) + len(el.NoteID) +
			len(el.FolderPath) + len(el.Excerpt))
		total += int64(len(el.Points)) * estimatedPenPointBytes
		if el.FontSize != nil {
			total += 8
		}
		if el.CornerRadius != nil {
			total += 8
		}
		if el.NaturalWidth != nil {
			total += 8
		}
		if el.NaturalHeight != nil {
			total += 8
		}
		if el.StartBinding != nil {
			total += estimatedBindingBytes + int64(len(el.StartBinding.ElementID))
		}
		if el.EndBinding != nil {
			total += estimatedBindingBytes + int64(len(el.EndBinding.ElementID))
		}
		for k, v := range el.Extra {
			total += estimatedExtraEntryOverhead + int64(len(k)+len(v))
		}
	}
	for k, v := range s.Extra {
		total += estimatedExtraEntryOverhead + int64(len(k)+len(v))
	}
	return total
}

func dropOldestScenes(stack []Scene, sizes []int64, total int64, drop int) ([]Scene, []int64, int64) {
	if drop <= 0 {
		return stack, sizes, total
	}
	if drop > len(stack) {
		drop = len(stack)
	}
	for i := 0; i < drop; i++ {
		total -= sizes[i]
	}
	if total < 0 {
		total = 0
	}
	kept := len(stack) - drop
	copy(stack, stack[drop:])
	clear(stack[kept:])
	stack = stack[:kept]
	copy(sizes, sizes[drop:])
	clear(sizes[kept:])
	sizes = sizes[:kept]
	return stack, sizes, total
}

func appendBoundedScene(stack []Scene, sizes []int64, total int64, item Scene, itemBytes int64, maxSteps int) ([]Scene, []int64, int64) {
	if maxSteps <= 0 {
		maxSteps = MaxHistorySteps
	}
	stack = append(stack, item)
	sizes = append(sizes, itemBytes)
	total += itemBytes
	if len(stack) > maxSteps {
		stack, sizes, total = dropOldestScenes(stack, sizes, total, len(stack)-maxSteps)
	}
	return stack, sizes, total
}

func trimStackToByteBudget(stack []Scene, sizes []int64, total, otherBytes, maxBytes int64) ([]Scene, []int64, int64) {
	if total+otherBytes <= maxBytes || len(stack) <= 1 {
		return stack, sizes, total
	}
	drop := 0
	rem := total
	for len(stack)-drop > 1 && rem+otherBytes > maxBytes {
		rem -= sizes[drop]
		drop++
	}
	return dropOldestScenes(stack, sizes, total, drop)
}

func (h *History) enforceBudget(preferTrimFuture bool) {
	budget := h.byteBudget()
	if h.pastBytes+h.futureBytes <= budget {
		return
	}
	if preferTrimFuture {
		h.future, h.futureSizes, h.futureBytes = trimStackToByteBudget(h.future, h.futureSizes, h.futureBytes, h.pastBytes, budget)
		h.past, h.pastSizes, h.pastBytes = trimStackToByteBudget(h.past, h.pastSizes, h.pastBytes, h.futureBytes, budget)
		return
	}
	h.past, h.pastSizes, h.pastBytes = trimStackToByteBudget(h.past, h.pastSizes, h.pastBytes, h.futureBytes, budget)
	h.future, h.futureSizes, h.futureBytes = trimStackToByteBudget(h.future, h.futureSizes, h.futureBytes, h.pastBytes, budget)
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
	clear(h.future)
	clear(h.futureSizes)
	h.future = h.future[:0]
	h.futureSizes = h.futureSizes[:0]
	h.futureBytes = 0
	h.past, h.pastSizes, h.pastBytes = appendBoundedScene(
		h.past, h.pastSizes, h.pastBytes, snapshot, estimateSceneBytes(snapshot), h.maxSteps,
	)
	h.enforceBudget(false)
}

// Undo pops the previous scene from past and pushes a cloned copy of current onto future.
// Ownership of the popped snapshot transfers to the caller without an extra CloneScene.
func (h *History) Undo(current Scene) (Scene, bool) {
	if h == nil || len(h.past) == 0 {
		return current, false
	}
	return h.UndoOwned(CloneScene(current))
}

// UndoOwned pops the previous scene from past and transfers ownership of current directly onto
// future without calling CloneScene. Callers must not mutate or alias current after calling UndoOwned.
func (h *History) UndoOwned(current Scene) (Scene, bool) {
	if h == nil || len(h.past) == 0 {
		return current, false
	}
	last := len(h.past) - 1
	prev := h.past[last]
	h.past[last] = Scene{}
	h.past = h.past[:last]
	h.pastBytes -= h.pastSizes[last]
	if h.pastBytes < 0 {
		h.pastBytes = 0
	}
	h.pastSizes[last] = 0
	h.pastSizes = h.pastSizes[:last]
	h.future, h.futureSizes, h.futureBytes = appendBoundedScene(
		h.future, h.futureSizes, h.futureBytes, current, estimateSceneBytes(current), h.maxSteps,
	)
	h.enforceBudget(true)
	return prev, true
}

// Redo pops the next scene from future and pushes a cloned copy of current onto past.
// Ownership of the popped snapshot transfers to the caller without an extra CloneScene.
func (h *History) Redo(current Scene) (Scene, bool) {
	if h == nil || len(h.future) == 0 {
		return current, false
	}
	return h.RedoOwned(CloneScene(current))
}

// RedoOwned pops the next scene from future and transfers ownership of current directly onto
// past without calling CloneScene. Callers must not mutate or alias current after calling RedoOwned.
func (h *History) RedoOwned(current Scene) (Scene, bool) {
	if h == nil || len(h.future) == 0 {
		return current, false
	}
	last := len(h.future) - 1
	next := h.future[last]
	h.future[last] = Scene{}
	h.future = h.future[:last]
	h.futureBytes -= h.futureSizes[last]
	if h.futureBytes < 0 {
		h.futureBytes = 0
	}
	h.futureSizes[last] = 0
	h.futureSizes = h.futureSizes[:last]
	h.past, h.pastSizes, h.pastBytes = appendBoundedScene(
		h.past, h.pastSizes, h.pastBytes, current, estimateSceneBytes(current), h.maxSteps,
	)
	h.enforceBudget(false)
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

// EstimatedBytes returns the approximate combined memory footprint of retained undo and redo snapshots.
func (h *History) EstimatedBytes() int64 {
	if h == nil {
		return 0
	}
	return h.pastBytes + h.futureBytes
}

// Reset clears both past and future stacks and zeroes dropped slots so scenes can be GC'd.
func (h *History) Reset() {
	if h == nil {
		return
	}
	clear(h.past)
	clear(h.future)
	clear(h.pastSizes)
	clear(h.futureSizes)
	h.past = h.past[:0]
	h.future = h.future[:0]
	h.pastSizes = h.pastSizes[:0]
	h.futureSizes = h.futureSizes[:0]
	h.pastBytes = 0
	h.futureBytes = 0
}
