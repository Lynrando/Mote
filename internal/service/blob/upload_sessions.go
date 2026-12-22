package blob

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// UploadTicketPrefix identifies a one-time HTTP upload capability token.
	UploadTicketPrefix = "mote_up_"
	// ChunkUploadIDPrefix identifies a server-side chunked base64 upload session.
	ChunkUploadIDPrefix = "mote_chk_"

	// UploadTicketTTL is the validity window of a single-use HTTP upload URL.
	UploadTicketTTL = 5 * time.Minute
	// ChunkSessionTTL is the idle expiration window for an in-progress chunked upload.
	ChunkSessionTTL = 10 * time.Minute

	maxUploadTickets = 64
	maxChunkSessions = 32
)

var (
	// ErrInvalidUploadTicket indicates an unknown, expired, or already-consumed upload ticket.
	ErrInvalidUploadTicket = errors.New("invalid or expired upload ticket")
	// ErrInvalidChunkSession indicates an unknown or expired chunked upload session.
	ErrInvalidChunkSession = errors.New("invalid or expired chunk upload session")
	// ErrInvalidChunkIndex indicates an out-of-order chunk_index.
	ErrInvalidChunkIndex = errors.New("chunk_index must be sequential starting from 0")
)

// UploadTicket describes a short-lived, single-use HTTP blob upload grant.
type UploadTicket struct {
	Token       string    `json:"-"`
	TenantID    string    `json:"tenant_id,omitempty"`
	ContentType string    `json:"content_type,omitempty"`
	Filename    string    `json:"filename,omitempty"`
	MaxBytes    int64     `json:"max_bytes"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// ChunkAppendResult reports progress after appending a chunk to a chunked upload session.
type ChunkAppendResult struct {
	UploadID      string `json:"upload_id"`
	ChunkIndex    int    `json:"chunk_index"`
	NextIndex     int    `json:"next_index"`
	ReceivedBytes int64  `json:"received_bytes"`
	Completed     bool   `json:"completed"`
}

type chunkSession struct {
	ID          string
	TempPath    string
	ContentType string
	NextIndex   int
	TotalBytes  int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// UploadManager coordinates short-lived one-time HTTP upload tickets and
// disk-backed chunked base64 upload sessions without buffering large payloads in RAM.
type UploadManager struct {
	mu           sync.Mutex
	maxBlobBytes int64
	tempDir      string
	nowFn        func() time.Time
	tickets      map[string]UploadTicket  // sha256(token) -> ticket
	chunks       map[string]*chunkSession // upload_id -> session
}

// NewUploadManager constructs a bounded UploadManager backed by tempDir (defaults to os.TempDir()).
func NewUploadManager(maxBlobBytes int64, tempDir string) *UploadManager {
	if maxBlobBytes <= 0 {
		maxBlobBytes = 50 * 1024 * 1024
	}
	dir := strings.TrimSpace(tempDir)
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "mote-chunk-uploads")
	}
	return &UploadManager{
		maxBlobBytes: maxBlobBytes,
		tempDir:      dir,
		nowFn:        time.Now,
		tickets:      make(map[string]UploadTicket),
		chunks:       make(map[string]*chunkSession),
	}
}

// SetNowFunc overrides the clock for deterministic expiration tests.
func (m *UploadManager) SetNowFunc(fn func() time.Time) {
	if m == nil || fn == nil {
		return
	}
	m.mu.Lock()
	m.nowFn = fn
	m.mu.Unlock()
}

// MaxBlobBytes returns the maximum allowed upload size in bytes.
func (m *UploadManager) MaxBlobBytes() int64 {
	if m == nil || m.maxBlobBytes <= 0 {
		return 50 * 1024 * 1024
	}
	return m.maxBlobBytes
}

func (m *UploadManager) now() time.Time {
	if m != nil && m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

func randomPrefixedHex(prefix string, numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(buf), nil
}

func sha256HexString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// CreateTicket mints a single-use, 5-minute HTTP upload ticket.
func (m *UploadManager) CreateTicket(tenantID, contentType, filename string) (UploadTicket, error) {
	tok, err := randomPrefixedHex(UploadTicketPrefix, 32)
	if err != nil {
		return UploadTicket{}, fmt.Errorf("generate upload ticket: %w", err)
	}
	now := m.now()
	t := UploadTicket{
		Token:       tok,
		TenantID:    strings.TrimSpace(tenantID),
		ContentType: strings.TrimSpace(contentType),
		Filename:    strings.TrimSpace(filename),
		MaxBytes:    m.MaxBlobBytes(),
		CreatedAt:   now,
		ExpiresAt:   now.Add(UploadTicketTTL),
	}
	key := sha256HexString(tok)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneTicketsLocked(now)
	for len(m.tickets) >= maxUploadTickets {
		var oldestKey string
		var oldestAt time.Time
		for k, v := range m.tickets {
			if oldestKey == "" || v.CreatedAt.Before(oldestAt) {
				oldestKey = k
				oldestAt = v.CreatedAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(m.tickets, oldestKey)
	}
	stored := t
	stored.Token = "" // never retain raw secret token in memory map
	m.tickets[key] = stored
	return t, nil
}

// ConsumeTicket validates and atomically consumes a single-use upload ticket.
func (m *UploadManager) ConsumeTicket(rawToken string) (UploadTicket, bool) {
	if m == nil {
		return UploadTicket{}, false
	}
	tok := strings.TrimSpace(rawToken)
	if !strings.HasPrefix(tok, UploadTicketPrefix) || len(tok) < len(UploadTicketPrefix)+32 {
		return UploadTicket{}, false
	}
	key := sha256HexString(tok)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneTicketsLocked(now)
	t, ok := m.tickets[key]
	if !ok {
		return UploadTicket{}, false
	}
	delete(m.tickets, key)
	if !now.Before(t.ExpiresAt) {
		return UploadTicket{}, false
	}
	return t, true
}

func (m *UploadManager) pruneTicketsLocked(now time.Time) {
	for k, v := range m.tickets {
		if !now.Before(v.ExpiresAt) {
			delete(m.tickets, k)
		}
	}
}

// DecodeBase64Payload decodes standard or unpadded base64 payloads, stripping optional
// `data:<mime>;base64,` prefixes and whitespace/newlines commonly emitted by LLM tools.
func DecodeBase64Payload(raw, fallbackContentType string) ([]byte, string, error) {
	s := strings.TrimSpace(raw)
	detectedCT := strings.TrimSpace(fallbackContentType)
	if strings.HasPrefix(strings.ToLower(s), "data:") {
		if commaIdx := strings.IndexByte(s, ','); commaIdx > 0 {
			meta := s[5:commaIdx]
			if semiIdx := strings.IndexByte(meta, ';'); semiIdx > 0 {
				if detectedCT == "" {
					detectedCT = strings.TrimSpace(meta[:semiIdx])
				}
			}
			s = s[commaIdx+1:]
		}
	}
	// Strip ASCII whitespace/newlines (base64 is strictly ASCII).
	if strings.ContainsAny(s, " \t\r\n") {
		var b strings.Builder
		b.Grow(len(s))
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				continue
			}
			b.WriteByte(c)
		}
		s = b.String()
	}
	if s == "" {
		return nil, detectedCT, nil
	}
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		// Retry without padding in case an agent stripped trailing '=' characters.
		if rawData, rawErr := base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "=")); rawErr == nil {
			return rawData, detectedCT, nil
		}
		return nil, detectedCT, err
	}
	return data, detectedCT, nil
}

// AppendChunk appends raw decoded bytes for chunkIndex into a disk-backed upload session.
// If uploadID is empty and chunkIndex == 0, a new session is created automatically.
func (m *UploadManager) AppendChunk(uploadID string, chunkIndex int, data []byte, contentType string) (ChunkAppendResult, error) {
	if chunkIndex < 0 {
		return ChunkAppendResult{}, ErrInvalidChunkIndex
	}
	uploadID = strings.TrimSpace(uploadID)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneChunksLocked(now)

	var sess *chunkSession
	if uploadID == "" {
		if chunkIndex != 0 {
			return ChunkAppendResult{}, ErrInvalidChunkIndex
		}
		if err := os.MkdirAll(m.tempDir, 0o700); err != nil {
			return ChunkAppendResult{}, fmt.Errorf("prepare chunk upload dir: %w", err)
		}
		// Evict oldest idle session if at capacity.
		for len(m.chunks) >= maxChunkSessions {
			var oldestID string
			var oldestAt time.Time
			for id, s := range m.chunks {
				if oldestID == "" || s.UpdatedAt.Before(oldestAt) {
					oldestID = id
					oldestAt = s.UpdatedAt
				}
			}
			if oldestID == "" {
				break
			}
			_ = os.Remove(m.chunks[oldestID].TempPath)
			delete(m.chunks, oldestID)
		}
		id, err := randomPrefixedHex(ChunkUploadIDPrefix, 16)
		if err != nil {
			return ChunkAppendResult{}, fmt.Errorf("generate chunk upload_id: %w", err)
		}
		tmpFile, err := os.CreateTemp(m.tempDir, "mote-chunk-*.bin")
		if err != nil {
			return ChunkAppendResult{}, fmt.Errorf("create chunk temp file: %w", err)
		}
		tmpPath := tmpFile.Name()
		_ = tmpFile.Close()

		sess = &chunkSession{
			ID:          id,
			TempPath:    tmpPath,
			ContentType: strings.TrimSpace(contentType),
			NextIndex:   0,
			TotalBytes:  0,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		m.chunks[id] = sess
	} else {
		var ok bool
		sess, ok = m.chunks[uploadID]
		if !ok {
			return ChunkAppendResult{}, ErrInvalidChunkSession
		}
		if chunkIndex != sess.NextIndex {
			return ChunkAppendResult{}, fmt.Errorf("%w: expected %d, got %d", ErrInvalidChunkIndex, sess.NextIndex, chunkIndex)
		}
		if sess.ContentType == "" && strings.TrimSpace(contentType) != "" {
			sess.ContentType = strings.TrimSpace(contentType)
		}
	}

	if sess.TotalBytes+int64(len(data)) > m.MaxBlobBytes() {
		_ = os.Remove(sess.TempPath)
		delete(m.chunks, sess.ID)
		return ChunkAppendResult{}, ErrPayloadTooLarge
	}

	if len(data) > 0 {
		f, err := os.OpenFile(sess.TempPath, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			_ = os.Remove(sess.TempPath)
			delete(m.chunks, sess.ID)
			return ChunkAppendResult{}, fmt.Errorf("open chunk temp file: %w", err)
		}
		if _, err := f.Write(data); err != nil {
			_ = f.Close()
			_ = os.Remove(sess.TempPath)
			delete(m.chunks, sess.ID)
			return ChunkAppendResult{}, fmt.Errorf("write chunk temp file: %w", err)
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(sess.TempPath)
			delete(m.chunks, sess.ID)
			return ChunkAppendResult{}, fmt.Errorf("close chunk temp file: %w", err)
		}
		sess.TotalBytes += int64(len(data))
	}
	sess.NextIndex++
	sess.UpdatedAt = now

	return ChunkAppendResult{
		UploadID:      sess.ID,
		ChunkIndex:    chunkIndex,
		NextIndex:     sess.NextIndex,
		ReceivedBytes: sess.TotalBytes,
		Completed:     false,
	}, nil
}

// FinalizeChunkSession streams an assembled chunked upload session into svc.Upload
// and removes the temporary file regardless of outcome.
func (m *UploadManager) FinalizeChunkSession(ctx context.Context, svc *Service, uploadID, overrideContentType string) (*UploadResult, error) {
	if svc == nil {
		return nil, errors.New("blob service unavailable")
	}
	uploadID = strings.TrimSpace(uploadID)
	now := m.now()

	m.mu.Lock()
	m.pruneChunksLocked(now)
	sess, ok := m.chunks[uploadID]
	if ok {
		delete(m.chunks, uploadID)
	}
	m.mu.Unlock()

	if !ok {
		return nil, ErrInvalidChunkSession
	}
	defer func() {
		_ = os.Remove(sess.TempPath)
	}()

	if sess.TotalBytes == 0 {
		return nil, ErrEmptyPayload
	}
	ct := strings.TrimSpace(overrideContentType)
	if ct == "" {
		ct = sess.ContentType
	}
	f, err := os.Open(sess.TempPath)
	if err != nil {
		return nil, fmt.Errorf("open assembled chunk file: %w", err)
	}
	defer f.Close()

	return svc.Upload(ctx, ct, f, nil, nil)
}

// AbortChunkSession cancels an in-progress chunked upload and deletes its temporary file.
func (m *UploadManager) AbortChunkSession(uploadID string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if sess, ok := m.chunks[strings.TrimSpace(uploadID)]; ok {
		_ = os.Remove(sess.TempPath)
		delete(m.chunks, sess.ID)
	}
	m.mu.Unlock()
}

// Close removes all temporary chunk files and clears pending tickets.
func (m *UploadManager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, sess := range m.chunks {
		_ = os.Remove(sess.TempPath)
		delete(m.chunks, id)
	}
	clear(m.tickets)
	return nil
}

func (m *UploadManager) pruneChunksLocked(now time.Time) {
	for id, sess := range m.chunks {
		if now.Sub(sess.UpdatedAt) > ChunkSessionTTL {
			_ = os.Remove(sess.TempPath)
			delete(m.chunks, id)
		}
	}
}
