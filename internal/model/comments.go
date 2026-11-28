package model

const (
	CommentScopePage   = "page"
	CommentScopeInline = "inline"
	CommentScopeBlock  = "block"
)

// CommentMessage represents a single message or reply inside a CommentThread.
type CommentMessage struct {
	ID        string `json:"id"`
	ShortID   string `json:"short_id,omitempty"`
	ThreadID  string `json:"thread_id"`
	Author    string `json:"author"`
	Body      string `json:"body"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
	DeletedAt *int64 `json:"deleted_at,omitempty"`
}

// CommentThread represents an inline selection, block-anchored, or page-level discussion thread on a note or Collection record.
type CommentThread struct {
	ID         string           `json:"id"`
	ShortID    string           `json:"short_id,omitempty"`
	NoteID     string           `json:"note_id"`
	Scope      string           `json:"scope"` // "page" | "inline" | "block"
	BlockID    string           `json:"block_id"`
	QuoteText  string           `json:"quote_text"`
	Resolved   bool             `json:"resolved"`
	ResolvedAt *int64           `json:"resolved_at"`
	ResolvedBy string           `json:"resolved_by"`
	Messages   []CommentMessage `json:"messages"`
	CreatedAt  int64            `json:"created_at"`
	UpdatedAt  int64            `json:"updated_at"`
	DeletedAt  *int64           `json:"deleted_at,omitempty"`
}

// IsOpen reports whether the comment thread is active (not soft-deleted) and unresolved.
func (t CommentThread) IsOpen() bool {
	return t.DeletedAt == nil && t.ResolvedAt == nil
}
