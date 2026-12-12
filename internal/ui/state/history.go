package state

import "sync"

const (
	// MaxNavHistoryEntries caps the in-memory navigation stack length.
	MaxNavHistoryEntries = 100
)

// Navigation target kinds supported by the native Mote workspace shell.
const (
	NavHome        = "home"
	NavFolder      = "folder"
	NavTags        = "tags"
	NavTag         = "tag"
	NavNote        = "note"
	NavWhiteboard  = "whiteboard"
	NavWhiteboards = "whiteboards"
	NavTemplates   = "templates"
	NavDatabase    = "database"
	NavTrash       = "trash"
	NavHidden      = "hidden"
	NavGraph       = "graph"
	NavPDF         = "pdf"
)

// NavTarget identifies a single navigable destination in the native desktop shell.
type NavTarget struct {
	Kind string `json:"kind"` // home | folder | tags | tag | note | whiteboard | whiteboards | templates | database | trash
	ID   string `json:"id,omitempty"`
}

// Equal reports whether t and other point to the exact same destination.
func (t NavTarget) Equal(other NavTarget) bool {
	return t.Kind == other.Kind && t.ID == other.ID
}

// NavHistory is a thread-safe browser-style navigation history stack supporting
// consecutive deduplication, forward truncation on Push, and automatic skipping
// of deleted/invalid destinations during Back/Forward traversal.
type NavHistory struct {
	mu      sync.Mutex
	entries []NavTarget
	index   int
	maxSize int
	isValid func(NavTarget) bool
}

// NewNavHistory constructs a NavHistory initialized at initial.
// If isValid is nil, all targets are treated as valid.
func NewNavHistory(initial NavTarget, isValid func(NavTarget) bool) *NavHistory {
	if initial.Kind == "" {
		initial = NavTarget{Kind: NavHome}
	}
	return &NavHistory{
		entries: []NavTarget{initial},
		index:   0,
		maxSize: MaxNavHistoryEntries,
		isValid: isValid,
	}
}

// SetValidator sets or replaces the destination validator used to skip deleted items.
func (h *NavHistory) SetValidator(isValid func(NavTarget) bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.isValid = isValid
}

// Current returns the currently active NavTarget.
func (h *NavHistory) Current() NavTarget {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.entries) == 0 || h.index < 0 || h.index >= len(h.entries) {
		return NavTarget{Kind: NavHome}
	}
	return h.entries[h.index]
}

// Push records next in the history stack:
//   - Consecutive duplicates are ignored.
//   - Any forward entries after the current index are truncated.
//   - Stack size is bounded by MaxNavHistoryEntries.
func (h *NavHistory) Push(next NavTarget) {
	if next.Kind == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	if len(h.entries) > 0 && h.index >= 0 && h.index < len(h.entries) {
		if h.entries[h.index].Equal(next) {
			return
		}
		h.entries = append([]NavTarget(nil), h.entries[:h.index+1]...)
	} else {
		h.entries = nil
	}

	h.entries = append(h.entries, next)
	if h.maxSize > 0 && len(h.entries) > h.maxSize {
		excess := len(h.entries) - h.maxSize
		h.entries = append([]NavTarget(nil), h.entries[excess:]...)
	}
	h.index = len(h.entries) - 1
}

// CanBack reports whether at least one valid, distinct prior entry exists.
func (h *NavHistory) CanBack() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.findPrevValidLocked(h.isValid) >= 0
}

// CanForward reports whether at least one valid, distinct forward entry exists.
func (h *NavHistory) CanForward() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.findNextValidLocked(h.isValid) >= 0
}

// Back moves to the nearest valid prior entry (skipping deleted entries) and returns it.
func (h *NavHistory) Back() (NavTarget, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stepBackLocked(h.isValid)
}

// Forward moves to the nearest valid forward entry (skipping deleted entries) and returns it.
func (h *NavHistory) Forward() (NavTarget, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stepForwardLocked(h.isValid)
}

// BackWith steps backward using an explicit one-off validator override.
func (h *NavHistory) BackWith(isValid func(NavTarget) bool) (NavTarget, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stepBackLocked(isValid)
}

// ForwardWith steps forward using an explicit one-off validator override.
func (h *NavHistory) ForwardWith(isValid func(NavTarget) bool) (NavTarget, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stepForwardLocked(isValid)
}

// Len returns the number of recorded entries.
func (h *NavHistory) Len() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.entries)
}

// Index returns the current cursor index in the stack.
func (h *NavHistory) Index() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.index
}

func (h *NavHistory) stepBackLocked(isValid func(NavTarget) bool) (NavTarget, bool) {
	idx := h.findPrevValidLocked(isValid)
	if idx < 0 {
		return NavTarget{}, false
	}
	h.index = idx
	return h.entries[idx], true
}

func (h *NavHistory) stepForwardLocked(isValid func(NavTarget) bool) (NavTarget, bool) {
	idx := h.findNextValidLocked(isValid)
	if idx < 0 {
		return NavTarget{}, false
	}
	h.index = idx
	return h.entries[idx], true
}

func (h *NavHistory) findPrevValidLocked(isValid func(NavTarget) bool) int {
	if h.index <= 0 || h.index >= len(h.entries) {
		return -1
	}
	cur := h.entries[h.index]
	for i := h.index - 1; i >= 0; i-- {
		cand := h.entries[i]
		if isValid != nil && !isValid(cand) {
			continue
		}
		if cand.Equal(cur) {
			continue
		}
		return i
	}
	return -1
}

func (h *NavHistory) findNextValidLocked(isValid func(NavTarget) bool) int {
	if h.index < 0 || h.index >= len(h.entries)-1 {
		return -1
	}
	cur := h.entries[h.index]
	for i := h.index + 1; i < len(h.entries); i++ {
		cand := h.entries[i]
		if isValid != nil && !isValid(cand) {
			continue
		}
		if cand.Equal(cur) {
			continue
		}
		return i
	}
	return -1
}
