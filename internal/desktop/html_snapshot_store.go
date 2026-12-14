package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Lynrando/Mote/internal/theme"
)

const (
	// htmlDiskCacheVersion invalidates all on-disk HTML snapshots whenever Mote's base HTML
	// reset CSS, sandbox markup, or corner-detection semantics change incompatibly.
	htmlDiskCacheVersion = 1

	// DefaultMaxDiskHTMLSnapshots caps retained on-disk PNG snapshots per workspace.
	DefaultMaxDiskHTMLSnapshots = 128
	// DefaultMaxDiskHTMLSnapshotBytes caps total on-disk PNG bytes per workspace (64 MiB).
	DefaultMaxDiskHTMLSnapshotBytes int64 = 64 << 20
	// DefaultDiskHTMLSnapshotTTL drops unused snapshots after 30 days.
	DefaultDiskHTMLSnapshotTTL = 30 * 24 * time.Hour

	maxSingleDiskHTMLSnapshotBytes int64 = 8 << 20
	htmlDiskIndexFileName                = "index.json"
	htmlDiskIndexFlushDelay              = 500 * time.Millisecond
	htmlDiskTouchFlushInterval           = 60 * time.Second
	htmlDynamicSnapshotRefreshAge        = 10 * time.Minute
	maxNoteIDsPerDiskEntry               = 16
)

var htmlDiskTmpSeq atomic.Uint64

// ResolveHTMLSnapshotCacheDir returns the OS-local, workspace-scoped, non-synced cache directory
// for persisted htmlBlock Retina snapshots and measured heights/radii.
// Always resides under os.UserCacheDir() (or MOTE_HTML_CACHE_DIR when explicitly overridden),
// physically separated from dataDir so Sync Folder / Google Drive / iCloud never sync screenshots.
func ResolveHTMLSnapshotCacheDir(dataDir string) string {
	trimmed := strings.TrimSpace(dataDir)
	if trimmed == "" {
		return ""
	}
	absDir := filepath.Clean(trimmed)
	if resolved, err := filepath.Abs(absDir); err == nil {
		absDir = resolved
	}
	sum := sha256.Sum256([]byte(absDir))
	wsHash := hex.EncodeToString(sum[:16])

	if override := strings.TrimSpace(os.Getenv("MOTE_HTML_CACHE_DIR")); override != "" {
		return filepath.Join(filepath.Clean(override), wsHash)
	}
	base, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(base) == "" {
		return ""
	}
	return filepath.Join(base, "Mote", "html_snapshots", wsHash)
}

func htmlThemeSignature(tok HTMLThemeTokens) string {
	payload := strings.Join([]string{
		tok.PageBg, tok.Bg, tok.Card, tok.Fg,
		tok.Muted, tok.Border, tok.Accent, tok.Link,
	}, "|")
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:8])
}

func normalizeScalePct(scale float32) int {
	if scale <= 0 || math.IsNaN(float64(scale)) || math.IsInf(float64(scale), 0) {
		if runtime.GOOS == "darwin" {
			return 200
		}
		return 100
	}
	pct := int(math.Round(float64(scale)*4.0)) * 25
	if pct < 100 {
		pct = 100
	} else if pct > 400 {
		pct = 400
	}
	return pct
}

func isDynamicHTMLContent(rawHTML string) bool {
	return containsASCIIFold(rawHTML, "<script") ||
		containsASCIIFold(rawHTML, "https://") ||
		containsASCIIFold(rawHTML, "http://")
}

func containsASCIIFold(s, needle string) bool {
	n := len(needle)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	firstLo := needle[0]
	if firstLo >= 'A' && firstLo <= 'Z' {
		firstLo += 'a' - 'A'
	}
	firstHi := firstLo
	if firstLo >= 'a' && firstLo <= 'z' {
		firstHi = firstLo - ('a' - 'A')
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c != firstLo && c != firstHi {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			sc := s[i+j]
			nc := needle[j]
			if sc == nc {
				continue
			}
			if sc >= 'A' && sc <= 'Z' {
				sc += 'a' - 'A'
			}
			if nc >= 'A' && nc <= 'Z' {
				nc += 'a' - 'A'
			}
			if sc != nc {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

type htmlSnapshotDiskKey struct {
	HTMLHash    [32]byte
	WidthBucket int
	Dark        bool
	Surface     theme.SurfacePreset
	ThemeSig    string
	ScalePct    int
}

func (k htmlSnapshotDiskKey) id() string {
	raw := fmt.Sprintf("v%d:%x:%d:%t:%s:%s:%d",
		htmlDiskCacheVersion, k.HTMLHash, k.WidthBucket, k.Dark, k.Surface, k.ThemeSig, k.ScalePct)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:20])
}

type htmlDiskStoreConfig struct {
	MaxEntries int
	MaxBytes   int64
	TTL        time.Duration
}

type htmlDiskIndexFile struct {
	Version int                    `json:"version"`
	Entries []htmlDiskIndexEntry   `json:"entries"`
}

type htmlDiskIndexEntry struct {
	Key         string     `json:"k"`
	HTMLHash    string     `json:"h"`
	WidthBucket int        `json:"w"`
	Dark        bool       `json:"d"`
	Surface     string     `json:"s"`
	ThemeSig    string     `json:"t"`
	ScalePct    int        `json:"sc"`
	HeightDIP   float32    `json:"hd"`
	Radii       [4]float32 `json:"r,omitempty"`
	NoteIDs     []string   `json:"n,omitempty"`
	ByteSize    int64      `json:"b"`
	CreatedAt   int64      `json:"c"`
	LastUsed    int64      `json:"u"`
	Seq         uint64     `json:"q,omitempty"`
	FileName    string     `json:"f"`
}

// htmlSnapshotDiskStore manages a bounded, private (0700/0600), crash-safe on-disk LRU cache
// of 2x Retina HTML block PNG snapshots and measured height/corner-radius metadata.
// All filesystem I/O must be called outside HTMLBlockPool.mu (typically on background goroutines).
type htmlSnapshotDiskStore struct {
	dir        string
	maxEntries int
	maxBytes   int64
	ttl        time.Duration

	mu         sync.Mutex
	closed     bool
	loaded     bool
	dirReady   bool
	dirty      bool
	seq        uint64
	totalBytes int64
	entries    map[string]*htmlDiskIndexEntry
	flushTimer *time.Timer
	flushMu    sync.Mutex // serializes index.json atomic writes
	removeWG   sync.WaitGroup
}

func newHTMLSnapshotDiskStore(dir string, cfgs ...htmlDiskStoreConfig) *htmlSnapshotDiskStore {
	maxEntries := DefaultMaxDiskHTMLSnapshots
	maxBytes := DefaultMaxDiskHTMLSnapshotBytes
	ttl := DefaultDiskHTMLSnapshotTTL
	if len(cfgs) > 0 {
		c := cfgs[0]
		if c.MaxEntries > 0 {
			maxEntries = c.MaxEntries
		}
		if c.MaxBytes > 0 {
			maxBytes = c.MaxBytes
		}
		if c.TTL > 0 {
			ttl = c.TTL
		}
	}
	return &htmlSnapshotDiskStore{
		dir:        filepath.Clean(dir),
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		ttl:        ttl,
		entries:    make(map[string]*htmlDiskIndexEntry),
	}
}

func isSafeSnapshotFileName(name string) bool {
	if len(name) != 44 || !strings.HasSuffix(name, ".png") {
		return false
	}
	for i := 0; i < 40; i++ {
		c := name[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func (s *htmlSnapshotDiskStore) Dir() string {
	if s == nil {
		return ""
	}
	return s.dir
}

func (s *htmlSnapshotDiskStore) HasEntries() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	n := len(s.entries)
	s.mu.Unlock()
	return n > 0
}

func (s *htmlSnapshotDiskStore) Stats() (count int, totalBytes int64) {
	if s == nil {
		return 0, 0
	}
	s.mu.Lock()
	count = len(s.entries)
	totalBytes = s.totalBytes
	s.mu.Unlock()
	return count, totalBytes
}

// Load reads and validates index.json from disk, purges expired/corrupt entries and orphan PNGs,
// and returns seed height and corner-radius maps for instant Frame-1 layout parity.
func (s *htmlSnapshotDiskStore) Load(now time.Time) (map[htmlHeightKey]float32, map[htmlHeightKey][4]float32, int) {
	if s == nil || s.dir == "" {
		return nil, nil, 0
	}
	idxPath := filepath.Join(s.dir, htmlDiskIndexFileName)
	raw, err := os.ReadFile(idxPath)
	if err != nil {
		s.mu.Lock()
		s.loaded = true
		s.mu.Unlock()
		if !os.IsNotExist(err) {
			s.purgeDirFiles()
		}
		return nil, nil, 0
	}

	var parsed htmlDiskIndexFile
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.Version != htmlDiskCacheVersion {
		// Schema bump or corrupt index: wipe cache directory cleanly and start fresh.
		s.purgeDirFiles()
		s.mu.Lock()
		s.loaded = true
		s.mu.Unlock()
		return nil, nil, 0
	}

	cutoff := now.Add(-s.ttl).Unix()
	loaded := make(map[string]*htmlDiskIndexEntry, len(parsed.Entries))
	keepFiles := make(map[string]struct{}, len(parsed.Entries))
	var maxSeq uint64
	var totalBytes int64
	needsFlush := false

	for i := range parsed.Entries {
		e := parsed.Entries[i]
		if e.Key == "" || !isSafeSnapshotFileName(e.FileName) {
			needsFlush = true
			continue
		}
		if e.FileName != e.Key+".png" {
			needsFlush = true
			continue
		}
		if len(e.HTMLHash) != 64 {
			needsFlush = true
			continue
		}
		if _, decErr := hex.DecodeString(e.HTMLHash); decErr != nil {
			needsFlush = true
			continue
		}
		if e.HeightDIP < htmlMinHeightDIP || e.HeightDIP > htmlMaxHeightDIP || math.IsNaN(float64(e.HeightDIP)) {
			needsFlush = true
			continue
		}
		if e.LastUsed < cutoff || len(e.NoteIDs) == 0 {
			needsFlush = true
			continue
		}
		info, statErr := os.Stat(filepath.Join(s.dir, e.FileName))
		if statErr != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxSingleDiskHTMLSnapshotBytes || info.Size() > s.maxBytes {
			needsFlush = true
			continue
		}
		if e.ByteSize != info.Size() {
			e.ByteSize = info.Size()
			needsFlush = true
		}
		copyEntry := e
		if copyEntry.Seq > maxSeq {
			maxSeq = copyEntry.Seq
		}
		if prev, dup := loaded[copyEntry.Key]; dup {
			totalBytes -= prev.ByteSize
			needsFlush = true
		}
		loaded[copyEntry.Key] = &copyEntry
		keepFiles[copyEntry.FileName] = struct{}{}
		totalBytes += copyEntry.ByteSize
	}

	// Remove orphan PNGs or interrupted .tmp files left behind by crashes.
	var toRemove []string
	if dirEntries, rdErr := os.ReadDir(s.dir); rdErr == nil {
		for _, de := range dirEntries {
			name := de.Name()
			if name == htmlDiskIndexFileName || de.IsDir() {
				continue
			}
			if _, ok := keepFiles[name]; !ok {
				toRemove = append(toRemove, filepath.Join(s.dir, name))
			}
		}
	}

	heights := make(map[htmlHeightKey]float32, len(loaded))
	heightStamp := make(map[htmlHeightKey]int64, len(loaded))
	radii := make(map[htmlHeightKey][4]float32, len(loaded))

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, nil, 0
	}
	// Merge with any entries written concurrently before Load finished (newer writes win).
	for k, e := range loaded {
		if _, exists := s.entries[k]; !exists {
			s.entries[k] = e
			s.totalBytes += e.ByteSize
		}
	}
	if maxSeq > s.seq {
		s.seq = maxSeq
	}
	evicted := s.evictOverflowLocked("")
	if len(evicted) > 0 {
		needsFlush = true
		toRemove = append(toRemove, evicted...)
	}
	for _, e := range s.entries {
		hb, err := hex.DecodeString(e.HTMLHash)
		if err != nil || len(hb) != 32 {
			continue
		}
		var h32 [32]byte
		copy(h32[:], hb)
		hk := htmlHeightKey{htmlHash: h32, widthBucket: e.WidthBucket}
		if prevT, ok := heightStamp[hk]; !ok || e.LastUsed >= prevT {
			heightStamp[hk] = e.LastUsed
			heights[hk] = e.HeightDIP
			if hasAnyCornerRadius(e.Radii) {
				radii[hk] = e.Radii
			} else {
				delete(radii, hk)
			}
		}
	}
	s.loaded = true
	s.dirReady = true
	count := len(s.entries)
	if needsFlush {
		s.dirty = true
		s.armFlushTimerLocked()
	}
	s.mu.Unlock()

	for _, p := range toRemove {
		_ = os.Remove(p)
	}
	return heights, radii, count
}

func (s *htmlSnapshotDiskStore) purgeDirFiles() {
	dirEntries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, de := range dirEntries {
		if de.IsDir() {
			continue
		}
		_ = os.Remove(filepath.Join(s.dir, de.Name()))
	}
}

// Lookup returns metadata and the verified on-disk PNG path for key in O(1) without any disk I/O.
func (s *htmlSnapshotDiskStore) Lookup(key htmlSnapshotDiskKey, now time.Time) (htmlDiskIndexEntry, string, bool) {
	if s == nil {
		return htmlDiskIndexEntry{}, "", false
	}
	id := key.id()
	nowUnix := now.Unix()
	cutoff := now.Add(-s.ttl).Unix()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return htmlDiskIndexEntry{}, "", false
	}
	e, ok := s.entries[id]
	if !ok || e == nil || !isSafeSnapshotFileName(e.FileName) {
		s.mu.Unlock()
		return htmlDiskIndexEntry{}, "", false
	}
	if e.LastUsed < cutoff {
		delete(s.entries, id)
		s.totalBytes -= e.ByteSize
		if s.totalBytes < 0 {
			s.totalBytes = 0
		}
		s.dirty = true
		s.armFlushTimerLocked()
		rmPath := filepath.Join(s.dir, e.FileName)
		s.removeWG.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.removeWG.Done()
			_ = os.Remove(rmPath)
		}()
		return htmlDiskIndexEntry{}, "", false
	}
	if nowUnix-e.LastUsed >= int64(htmlDiskTouchFlushInterval/time.Second) {
		e.LastUsed = nowUnix
		s.seq++
		e.Seq = s.seq
		s.dirty = true
		s.armFlushTimerLocked()
	}
	out := *e
	p := filepath.Join(s.dir, e.FileName)
	s.mu.Unlock()
	return out, p, true
}

// FindByHTMLHash performs a fast O(N<=128) in-memory index lookup for the best unexpired
// persisted snapshot matching (htmlHash, dark, surface, themeSig) without touching disk.
func (s *htmlSnapshotDiskStore) FindByHTMLHash(htmlHash [32]byte, dark bool, surface theme.SurfacePreset, themeSig string, now time.Time) (htmlDiskIndexEntry, bool) {
	if s == nil {
		return htmlDiskIndexEntry{}, false
	}
	wantHex := hex.EncodeToString(htmlHash[:])
	wantSurface := string(surface)
	cutoff := now.Add(-s.ttl).Unix()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return htmlDiskIndexEntry{}, false
	}
	var (
		best  htmlDiskIndexEntry
		found bool
	)
	for _, e := range s.entries {
		if e == nil || !isSafeSnapshotFileName(e.FileName) || e.LastUsed < cutoff {
			continue
		}
		if e.HTMLHash != wantHex || e.Dark != dark || e.Surface != wantSurface || e.ThemeSig != themeSig {
			continue
		}
		if !found || e.LastUsed > best.LastUsed || (e.LastUsed == best.LastUsed && e.ScalePct > best.ScalePct) {
			best = *e
			found = true
		}
	}
	return best, found
}

// HasFresh reports whether disk already stores a matching snapshot for key at (curH, curRadii).
// Pure static HTML/SVG stays fresh indefinitely; dynamic/external HTML refreshes after 10 minutes.
func (s *htmlSnapshotDiskStore) HasFresh(key htmlSnapshotDiskKey, curH float32, curRadii [4]float32, dynamic bool, now time.Time) bool {
	if s == nil || curH < htmlMinHeightDIP {
		return false
	}
	return s.HasFreshByID(key.id(), curH, curRadii, dynamic, now)
}

// HasFreshByID matches HasFresh using a precomputed htmlSnapshotDiskKey.id() digest to avoid
// per-frame formatting and SHA-256 hashing on steady-state live WebView slots.
func (s *htmlSnapshotDiskStore) HasFreshByID(id string, curH float32, curRadii [4]float32, dynamic bool, now time.Time) bool {
	if s == nil || id == "" || curH < htmlMinHeightDIP {
		return false
	}
	cutoff := now.Add(-s.ttl).Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	e, ok := s.entries[id]
	if !ok || e == nil || e.LastUsed < cutoff {
		return false
	}
	if math.Abs(float64(e.HeightDIP-curH)) >= 1.0 {
		return false
	}
	if !cornerRadiiEqual(e.Radii, curRadii) {
		return false
	}
	if dynamic && now.Unix()-e.CreatedAt >= int64(htmlDynamicSnapshotRefreshAge/time.Second) {
		return false
	}
	return true
}

// Put atomically writes pngBytes for key on disk and updates the bounded LRU index.
// Caller must pass a non-empty noteID belonging to a verified visible (non-hidden, non-deleted) note.
func (s *htmlSnapshotDiskStore) Put(key htmlSnapshotDiskKey, pngBytes []byte, heightDIP float32, radii [4]float32, noteID string, now time.Time) error {
	if s == nil || s.dir == "" || len(pngBytes) == 0 || noteID == "" {
		return nil
	}
	size := int64(len(pngBytes))
	if size > maxSingleDiskHTMLSnapshotBytes || size > s.maxBytes {
		return nil
	}
	if heightDIP < htmlMinHeightDIP || heightDIP > htmlMaxHeightDIP || math.IsNaN(float64(heightDIP)) {
		return nil
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	needMkdir := !s.dirReady
	s.mu.Unlock()

	if needMkdir {
		if err := os.MkdirAll(s.dir, 0o700); err != nil {
			return err
		}
		if runtime.GOOS != "windows" {
			_ = os.Chmod(s.dir, 0o700)
		}
		s.mu.Lock()
		s.dirReady = true
		s.mu.Unlock()
	}

	id := key.id()
	fileName := id + ".png"
	dstPath := filepath.Join(s.dir, fileName)
	if err := writeFileAtomic(dstPath, pngBytes, 0o600); err != nil {
		return err
	}

	nowUnix := now.Unix()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = os.Remove(dstPath)
		return nil
	}
	var noteIDs []string
	if old, exists := s.entries[id]; exists && old != nil {
		s.totalBytes -= old.ByteSize
		if s.totalBytes < 0 {
			s.totalBytes = 0
		}
		noteIDs = append(noteIDs, old.NoteIDs...)
	}
	if !slices.Contains(noteIDs, noteID) {
		if len(noteIDs) >= maxNoteIDsPerDiskEntry {
			noteIDs = noteIDs[len(noteIDs)-maxNoteIDsPerDiskEntry+1:]
		}
		noteIDs = append(noteIDs, noteID)
	}
	s.seq++
	s.entries[id] = &htmlDiskIndexEntry{
		Key:         id,
		HTMLHash:    hex.EncodeToString(key.HTMLHash[:]),
		WidthBucket: key.WidthBucket,
		Dark:        key.Dark,
		Surface:     string(key.Surface),
		ThemeSig:    key.ThemeSig,
		ScalePct:    key.ScalePct,
		HeightDIP:   heightDIP,
		Radii:       radii,
		NoteIDs:     noteIDs,
		ByteSize:    size,
		CreatedAt:   nowUnix,
		LastUsed:    nowUnix,
		Seq:         s.seq,
		FileName:    fileName,
	}
	s.totalBytes += size
	evicted := s.evictOverflowLocked(id)
	s.dirty = true
	s.armFlushTimerLocked()
	s.mu.Unlock()

	for _, p := range evicted {
		_ = os.Remove(p)
	}
	return nil
}

// DeleteKey removes a single key and its PNG file (e.g. when a corrupted PNG fails to decode).
func (s *htmlSnapshotDiskStore) DeleteKey(keyID string) {
	if s == nil || keyID == "" {
		return
	}
	s.mu.Lock()
	e, ok := s.entries[keyID]
	if !ok {
		s.mu.Unlock()
		return
	}
	delete(s.entries, keyID)
	if e != nil {
		s.totalBytes -= e.ByteSize
		if s.totalBytes < 0 {
			s.totalBytes = 0
		}
	}
	var rmPath string
	if e != nil && isSafeSnapshotFileName(e.FileName) {
		rmPath = filepath.Join(s.dir, e.FileName)
	}
	s.dirty = true
	s.armFlushTimerLocked()
	s.mu.Unlock()

	if rmPath != "" {
		_ = os.Remove(rmPath)
	}
}

// ReconcileVisibleNotes purges any on-disk snapshot associated with a noteID not present in
// visible (fail-closed privacy: automatically cleans up snapshots when notes are hidden, moved
// into a hidden folder/collection, trashed, or permanently deleted — including via CLI/MCP/Sync).
func (s *htmlSnapshotDiskStore) ReconcileVisibleNotes(visible map[string]struct{}) int {
	if s == nil {
		return 0
	}
	var toRemove []string
	removed := 0
	s.mu.Lock()
	if s.closed || len(s.entries) == 0 {
		s.mu.Unlock()
		return 0
	}
	for k, e := range s.entries {
		if e == nil || len(e.NoteIDs) == 0 {
			delete(s.entries, k)
			removed++
			continue
		}
		drop := false
		for _, nid := range e.NoteIDs {
			if _, ok := visible[nid]; !ok {
				drop = true
				break
			}
		}
		if drop {
			delete(s.entries, k)
			s.totalBytes -= e.ByteSize
			if s.totalBytes < 0 {
				s.totalBytes = 0
			}
			if isSafeSnapshotFileName(e.FileName) {
				toRemove = append(toRemove, filepath.Join(s.dir, e.FileName))
			}
			removed++
		}
	}
	if removed > 0 {
		s.dirty = true
		s.armFlushTimerLocked()
	}
	s.mu.Unlock()

	for _, p := range toRemove {
		_ = os.Remove(p)
	}
	return removed
}

// DeleteNotes immediately deletes every on-disk snapshot associated with any noteID in ids.
func (s *htmlSnapshotDiskStore) DeleteNotes(ids ...string) int {
	if s == nil || len(ids) == 0 {
		return 0
	}
	dropSet := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id != "" {
			dropSet[id] = struct{}{}
		}
	}
	if len(dropSet) == 0 {
		return 0
	}
	var toRemove []string
	removed := 0
	s.mu.Lock()
	if s.closed || len(s.entries) == 0 {
		s.mu.Unlock()
		return 0
	}
	for k, e := range s.entries {
		if e == nil {
			delete(s.entries, k)
			removed++
			continue
		}
		hit := false
		for _, nid := range e.NoteIDs {
			if _, ok := dropSet[nid]; ok {
				hit = true
				break
			}
		}
		if hit {
			delete(s.entries, k)
			s.totalBytes -= e.ByteSize
			if s.totalBytes < 0 {
				s.totalBytes = 0
			}
			if isSafeSnapshotFileName(e.FileName) {
				toRemove = append(toRemove, filepath.Join(s.dir, e.FileName))
			}
			removed++
		}
	}
	if removed > 0 {
		s.dirty = true
		s.armFlushTimerLocked()
	}
	s.mu.Unlock()

	for _, p := range toRemove {
		_ = os.Remove(p)
	}
	return removed
}

// Clear wipes all in-memory index entries and on-disk files for this workspace cache.
func (s *htmlSnapshotDiskStore) Clear() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.flushTimer != nil {
		s.flushTimer.Stop()
		s.flushTimer = nil
	}
	clear(s.entries)
	s.totalBytes = 0
	s.dirty = false
	s.mu.Unlock()
	s.purgeDirFiles()
}

// Flush synchronously writes index.json if dirty.
func (s *htmlSnapshotDiskStore) Flush() error {
	if s == nil || s.dir == "" {
		return nil
	}
	s.flushMu.Lock()
	defer s.flushMu.Unlock()

	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}
	if s.flushTimer != nil {
		s.flushTimer.Stop()
		s.flushTimer = nil
	}
	snapshot := htmlDiskIndexFile{
		Version: htmlDiskCacheVersion,
		Entries: make([]htmlDiskIndexEntry, 0, len(s.entries)),
	}
	for _, e := range s.entries {
		if e != nil {
			cp := *e
			cp.NoteIDs = slices.Clone(e.NoteIDs)
			snapshot.Entries = append(snapshot.Entries, cp)
		}
	}
	s.dirty = false
	needMkdir := !s.dirReady
	s.mu.Unlock()

	if len(snapshot.Entries) == 0 {
		_ = os.Remove(filepath.Join(s.dir, htmlDiskIndexFileName))
		return nil
	}
	if needMkdir {
		if err := os.MkdirAll(s.dir, 0o700); err != nil {
			return err
		}
		if runtime.GOOS != "windows" {
			_ = os.Chmod(s.dir, 0o700)
		}
		s.mu.Lock()
		s.dirReady = true
		s.mu.Unlock()
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(s.dir, htmlDiskIndexFileName), data, 0o600); err != nil {
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
		return err
	}
	return nil
}

// Close marks the store closed and synchronously flushes any pending index.json updates.
func (s *htmlSnapshotDiskStore) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	if s.flushTimer != nil {
		s.flushTimer.Stop()
		s.flushTimer = nil
	}
	s.mu.Unlock()
	s.removeWG.Wait()
	_ = s.Flush()
}

func (s *htmlSnapshotDiskStore) armFlushTimerLocked() {
	if s.closed || s.flushTimer != nil {
		return
	}
	s.flushTimer = time.AfterFunc(htmlDiskIndexFlushDelay, func() {
		s.mu.Lock()
		s.flushTimer = nil
		s.mu.Unlock()
		_ = s.Flush()
	})
}

func (s *htmlSnapshotDiskStore) evictOverflowLocked(keepKey string) []string {
	var removed []string
	for len(s.entries) > s.maxEntries || s.totalBytes > s.maxBytes {
		var oldestKey string
		var oldestTime int64 = math.MaxInt64
		var oldestSeq uint64 = math.MaxUint64
		found := false
		for k, e := range s.entries {
			if k == keepKey || e == nil {
				continue
			}
			if !found || e.LastUsed < oldestTime || (e.LastUsed == oldestTime && e.Seq < oldestSeq) {
				oldestKey = k
				oldestTime = e.LastUsed
				oldestSeq = e.Seq
				found = true
			}
		}
		if !found {
			break
		}
		old := s.entries[oldestKey]
		delete(s.entries, oldestKey)
		s.totalBytes -= old.ByteSize
		if s.totalBytes < 0 {
			s.totalBytes = 0
		}
		if isSafeSnapshotFileName(old.FileName) {
			removed = append(removed, filepath.Join(s.dir, old.FileName))
		}
	}
	return removed
}

func writeFileAtomic(dstPath string, data []byte, perm os.FileMode) error {
	seq := htmlDiskTmpSeq.Add(1)
	tmpPath := fmt.Sprintf("%s.tmp.%d.%d", dstPath, os.Getpid(), seq)
	f, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, wErr := f.Write(data)
	cErr := f.Close()
	if wErr != nil {
		_ = os.Remove(tmpPath)
		return wErr
	}
	if cErr != nil {
		_ = os.Remove(tmpPath)
		return cErr
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(tmpPath, perm)
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
