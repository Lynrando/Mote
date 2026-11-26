package blob

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/sync/semaphore"
	"golang.org/x/sync/singleflight"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/storage"
)

const (
	// PendingBlobExpiry is 24 hours for abandoned pending uploads.
	PendingBlobExpiry = 24 * time.Hour
	// MaxThumbConcurrency caps simultaneous image decode/resize operations to prevent OOM.
	MaxThumbConcurrency = 3
)

var (
	// ErrInvalidHash indicates a malformed SHA-256 parameter.
	ErrInvalidHash = errors.New("invalid sha256 digest")
	// ErrHashMismatch indicates the uploaded stream SHA-256 did not match the URL digest.
	ErrHashMismatch = errors.New("uploaded content sha256 mismatch")
	// ErrPayloadTooLarge indicates the upload exceeded max_blob_bytes.
	ErrPayloadTooLarge = errors.New("blob exceeds maximum allowed size")
	// ErrInvalidThumbSpec indicates a thumb parameter outside the w400|w800 whitelist.
	ErrInvalidThumbSpec = errors.New("unsupported thumb spec (allowed: w400, w800)")
	// ErrNotImage indicates thumbnail generation was requested for a non-image blob.
	ErrNotImage = errors.New("blob cannot be decoded as an image")
)

// ThumbWhitelist maps allowed ?thumb= values to target pixel widths.
var ThumbWhitelist = map[string]int{
	"w400": 400,
	"w800": 800,
}

// Service handles CAS blob deduplication, streaming SHA-256 upload, Range reads,
// singleflight+semaphore thumbnail generation, and safe tombstone GC.
type Service struct {
	store           db.Store
	registry        *storage.StorageRegistry
	maxBlobBytes    int64
	graceDays       int
	thumbCacheDir   string
	thumbCacheBytes int64

	thumbSF  singleflight.Group
	thumbSem *semaphore.Weighted
	nowFn    func() time.Time
}

// NewService constructs a Blob Service.
func NewService(store db.Store, registry *storage.StorageRegistry, maxBlobBytes int64, graceDays int, thumbCacheDir string, thumbCacheMB int64) *Service {
	if maxBlobBytes <= 0 {
		maxBlobBytes = 50 * 1024 * 1024
	}
	if graceDays < 0 {
		graceDays = 30
	}
	if thumbCacheMB <= 0 {
		thumbCacheMB = 256
	}
	return &Service{
		store:           store,
		registry:        registry,
		maxBlobBytes:    maxBlobBytes,
		graceDays:       graceDays,
		thumbCacheDir:   thumbCacheDir,
		thumbCacheBytes: thumbCacheMB * 1024 * 1024,
		thumbSem:        semaphore.NewWeighted(MaxThumbConcurrency),
		nowFn:           time.Now,
	}
}

// SetNowFunc overrides the clock for deterministic GC tests.
func (s *Service) SetNowFunc(fn func() time.Time) {
	if fn != nil {
		s.nowFn = fn
	}
}

func (s *Service) nowMs() int64 { return s.nowFn().UnixMilli() }

func (s *Service) graceMs() int64 {
	return int64(s.graceDays) * 24 * int64(time.Hour/time.Millisecond)
}

// ExistsResult matches POST /api/v1/blobs/exists response.
type ExistsResult struct {
	Existing []string `json:"existing"`
	Missing  []string `json:"missing"`
}

// Exists checks which CAS hashes already exist in ready state and extends their protection window
// by clearing gc_eligible_at on hits.
func (s *Service) Exists(ctx context.Context, hashes []string) (*ExistsResult, error) {
	res := &ExistsResult{
		Existing: []string{},
		Missing:  []string{},
	}
	if len(hashes) == 0 {
		return res, nil
	}

	seen := make(map[string]struct{}, len(hashes))
	unique := make([]string, 0, len(hashes))
	for _, raw := range hashes {
		h := strings.ToLower(strings.TrimSpace(raw))
		if !storage.ValidateSHA256(h) {
			continue
		}
		if _, dup := seen[h]; dup {
			continue
		}
		seen[h] = struct{}{}
		unique = append(unique, h)
	}
	if len(unique) == 0 {
		return res, nil
	}

	blobs, err := s.store.GetBlobsByHashes(ctx, unique)
	if err != nil {
		return nil, err
	}
	readyMap := make(map[string]bool, len(blobs))
	for _, b := range blobs {
		if b.State == "ready" {
			readyMap[b.SHA256] = true
		}
	}

	for _, h := range unique {
		if readyMap[h] {
			res.Existing = append(res.Existing, h)
		} else {
			res.Missing = append(res.Missing, h)
		}
	}

	// Extend GC protection window on existing hits so offline clients uploading notes don't race GC.
	if len(res.Existing) > 0 {
		if err := s.store.ClearBlobsGCEligible(ctx, res.Existing); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// PutResponse matches PUT /api/v1/blobs/{sha256} response.
type PutResponse struct {
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	MimeType  string `json:"mime_type"`
	Width     *int   `json:"width"`
	Height    *int   `json:"height"`
	StorageID string `json:"storage_id"`
}

type countingLimitedReader struct {
	r       io.Reader
	maxSize int64
	read    int64
	tooBig  bool
}

func (c *countingLimitedReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += int64(n)
	if c.read > c.maxSize {
		c.tooBig = true
		return 0, ErrPayloadTooLarge
	}
	return n, err
}

// PutStream streams an upload through io.TeeReader to compute & verify real SHA-256 on the fly.
// On mismatch or oversize, the temporary/uploaded object is immediately deleted and an error returned.
func (s *Service) PutStream(ctx context.Context, expectedSHA, contentType string, body io.Reader, contentLength int64, width, height *int) (*PutResponse, error) {
	expectedSHA = strings.ToLower(strings.TrimSpace(expectedSHA))
	if !storage.ValidateSHA256(expectedSHA) {
		return nil, ErrInvalidHash
	}
	if contentLength > s.maxBlobBytes {
		return nil, ErrPayloadTooLarge
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/octet-stream"
	}

	key, err := storage.KeyForSHA256(expectedSHA)
	if err != nil {
		return nil, ErrInvalidHash
	}

	// If blob is already ready in DB, still stream-verify SHA-256 to reject corrupted PUTs cleanly,
	// without touching existing CAS storage object.
	existing, err := s.store.GetBlob(ctx, expectedSHA)
	if err != nil {
		return nil, err
	}
	if existing != nil && existing.State == "ready" {
		hasher := sha256.New()
		lr := &countingLimitedReader{r: io.TeeReader(body, hasher), maxSize: s.maxBlobBytes}
		if _, copyErr := io.Copy(io.Discard, lr); copyErr != nil {
			if lr.tooBig || errors.Is(copyErr, ErrPayloadTooLarge) {
				return nil, ErrPayloadTooLarge
			}
			return nil, copyErr
		}
		if hex.EncodeToString(hasher.Sum(nil)) != expectedSHA {
			return nil, ErrHashMismatch
		}
		_ = s.store.ClearBlobsGCEligible(ctx, []string{expectedSHA})
		return &PutResponse{
			SHA256:    existing.SHA256,
			SizeBytes: existing.SizeBytes,
			MimeType:  existing.MimeType,
			Width:     existing.Width,
			Height:    existing.Height,
			StorageID: existing.StorageID,
		}, nil
	}

	dst := s.registry.Default()
	if dst == nil {
		return nil, errors.New("no default storage backend configured")
	}

	nowMs := s.nowMs()
	// Record pending state first so crashed uploads are reaped after 24h.
	if err := s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertBlob(ctx, model.Blob{
			SHA256:    expectedSHA,
			StorageID: dst.ID(),
			ObjectKey: key,
			SizeBytes: 0,
			MimeType:  contentType,
			Width:     width,
			Height:    height,
			State:     "pending",
			CreatedAt: nowMs,
		})
	}); err != nil {
		return nil, err
	}

	// Stream through TeeReader -> sha256 directly into storage backend.
	hasher := sha256.New()
	limited := &countingLimitedReader{
		r:       io.TeeReader(body, hasher),
		maxSize: s.maxBlobBytes,
	}

	cleanupOnFailure := func() {
		_ = dst.Delete(context.Background(), key)
		_ = s.store.WithTx(context.Background(), func(tx db.Tx) error {
			cur, err := tx.GetBlob(context.Background(), expectedSHA)
			if err == nil && cur != nil && cur.State == "pending" {
				return tx.DeleteBlobRow(context.Background(), expectedSHA)
			}
			return nil
		})
	}

	_, putErr := dst.Put(ctx, key, limited, contentLength, storage.PutOptions{
		ContentType: contentType,
		SHA256Hex:   expectedSHA,
	})
	if putErr != nil {
		cleanupOnFailure()
		if limited.tooBig || errors.Is(putErr, ErrPayloadTooLarge) {
			return nil, ErrPayloadTooLarge
		}
		return nil, putErr
	}

	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if actualSHA != expectedSHA {
		cleanupOnFailure()
		return nil, ErrHashMismatch
	}

	finalBlob := model.Blob{
		SHA256:       expectedSHA,
		StorageID:    dst.ID(),
		ObjectKey:    key,
		SizeBytes:    limited.read,
		MimeType:     contentType,
		Width:        width,
		Height:       height,
		State:        "ready",
		GCEligibleAt: nil,
		CreatedAt:    nowMs,
	}
	if err := s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertBlob(ctx, finalBlob)
	}); err != nil {
		cleanupOnFailure()
		return nil, err
	}

	return &PutResponse{
		SHA256:    finalBlob.SHA256,
		SizeBytes: finalBlob.SizeBytes,
		MimeType:  finalBlob.MimeType,
		Width:     finalBlob.Width,
		Height:    finalBlob.Height,
		StorageID: finalBlob.StorageID,
	}, nil
}

// GetMetadata fetches ready blob metadata by sha256.
func (s *Service) GetMetadata(ctx context.Context, sha string) (*model.Blob, error) {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if !storage.ValidateSHA256(sha) {
		return nil, ErrInvalidHash
	}
	b, err := s.store.GetBlob(ctx, sha)
	if err != nil {
		return nil, err
	}
	if b == nil || b.State != "ready" {
		return nil, storage.ErrNotFound
	}
	return b, nil
}

// Open opens the full blob stream routed by blobs.storage_id.
func (s *Service) Open(ctx context.Context, b *model.Blob) (io.ReadCloser, storage.ObjectInfo, error) {
	backend, ok := s.registry.Get(b.StorageID)
	if !ok {
		return nil, storage.ObjectInfo{}, fmt.Errorf("storage backend %q for blob %s not configured", b.StorageID, b.SHA256)
	}
	return backend.Get(ctx, b.ObjectKey)
}

// OpenRange opens a byte range [offset, offset+length) routed by blobs.storage_id.
func (s *Service) OpenRange(ctx context.Context, b *model.Blob, offset, length int64) (io.ReadCloser, storage.ObjectInfo, error) {
	backend, ok := s.registry.Get(b.StorageID)
	if !ok {
		return nil, storage.ObjectInfo{}, fmt.Errorf("storage backend %q for blob %s not configured", b.StorageID, b.SHA256)
	}
	return backend.OpenRange(ctx, b.ObjectKey, offset, length)
}

// GetThumbnail returns a cached or freshly generated thumbnail for whitelisted specs (w400|w800),
// protected by singleflight coalescing and semaphore(3) concurrency limiting.
func (s *Service) GetThumbnail(ctx context.Context, b *model.Blob, spec string) ([]byte, string, error) {
	targetW, ok := ThumbWhitelist[spec]
	if !ok {
		return nil, "", ErrInvalidThumbSpec
	}

	cachePath := filepath.Join(s.thumbCacheDir, fmt.Sprintf("%s_%s.jpg", b.SHA256, spec))
	if data, err := os.ReadFile(cachePath); err == nil && len(data) > 0 {
		now := s.nowFn()
		_ = os.Chtimes(cachePath, now, now)
		return data, "image/jpeg", nil
	}

	sfKey := b.SHA256 + "_" + spec
	v, err, _ := s.thumbSF.Do(sfKey, func() (any, error) {
		// Double-check cache after entering singleflight.
		if data, err := os.ReadFile(cachePath); err == nil && len(data) > 0 {
			return data, nil
		}

		if err := s.thumbSem.Acquire(ctx, 1); err != nil {
			return nil, err
		}
		defer s.thumbSem.Release(1)

		rc, _, err := s.Open(ctx, b)
		if err != nil {
			return nil, err
		}
		defer rc.Close()

		srcImg, _, err := image.Decode(rc)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrNotImage, err)
		}

		bounds := srcImg.Bounds()
		srcW := bounds.Dx()
		srcH := bounds.Dy()
		if srcW <= 0 || srcH <= 0 {
			return nil, ErrNotImage
		}

		dstW := srcW
		dstH := srcH
		if srcW > targetW {
			dstW = targetW
			dstH = int(float64(srcH) * float64(targetW) / float64(srcW))
			if dstH < 1 {
				dstH = 1
			}
		}

		dstImg := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
		xdraw.CatmullRom.Scale(dstImg, dstImg.Bounds(), srcImg, bounds, xdraw.Over, nil)

		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, dstImg, &jpeg.Options{Quality: 82}); err != nil {
			return nil, fmt.Errorf("encode thumbnail jpeg: %w", err)
		}
		encoded := buf.Bytes()

		if s.thumbCacheDir != "" {
			_ = s.writeThumbCache(cachePath, encoded)
		}
		return encoded, nil
	})
	if err != nil {
		return nil, "", err
	}
	return v.([]byte), "image/jpeg", nil
}

func (s *Service) writeThumbCache(cachePath string, data []byte) error {
	if err := os.MkdirAll(s.thumbCacheDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.thumbCacheDir, ".thumb-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, cachePath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	s.evictThumbCacheLRU()
	return nil
}

func (s *Service) evictThumbCacheLRU() {
	entries, err := os.ReadDir(s.thumbCacheDir)
	if err != nil {
		return
	}
	type fileInfo struct {
		path    string
		size    int64
		modTime time.Time
	}
	var (
		files []fileInfo
		total int64
	)
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		total += info.Size()
		files = append(files, fileInfo{
			path:    filepath.Join(s.thumbCacheDir, e.Name()),
			size:    info.Size(),
			modTime: info.ModTime(),
		})
	}
	if total <= s.thumbCacheBytes {
		return
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.Before(files[j].modTime)
	})
	for _, f := range files {
		if total <= s.thumbCacheBytes {
			break
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
		}
	}
}

// GCStats reports blobs cleaned during one GC sweep.
type GCStats struct {
	PendingDeleted int
	ReadyDeleted   int
	RetriedDeleted int
}

// RunGC executes safe two-phase blob garbage collection:
//  1. Pending uploads older than 24h are deleted (storage + DB).
//  2. Ready blobs older than grace_days with no active blob_refs and expired/null gc_eligible_at
//     are marked deleting -> deleted from storage -> deleted from DB.
//  3. Any previously stuck deleting blobs are retried.
func (s *Service) RunGC(ctx context.Context) (GCStats, error) {
	nowMs := s.nowMs()
	pendingCutoff := nowMs - int64(PendingBlobExpiry/time.Millisecond)
	readyCreatedCutoff := nowMs - s.graceMs()

	var (
		stats          GCStats
		pendingTargets []model.Blob
		readyTargets   []model.Blob
		retryTargets   []model.Blob
	)

	// Step 1: Collect candidates & mark ready targets as 'deleting' inside a transaction.
	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		var err error
		pendingTargets, err = tx.ListExpiredPendingBlobs(ctx, pendingCutoff)
		if err != nil {
			return err
		}
		readyTargets, err = tx.ListGCEligibleReadyBlobs(ctx, nowMs, readyCreatedCutoff)
		if err != nil {
			return err
		}
		retryTargets, err = tx.ListDeletingBlobs(ctx)
		if err != nil {
			return err
		}

		// Transition ready targets on writable backends to 'deleting'.
		filtered := make([]model.Blob, 0, len(readyTargets))
		for _, b := range readyTargets {
			if s.registry.IsReadOnly(b.StorageID) {
				continue
			}
			if err := tx.MarkBlobDeleting(ctx, b.SHA256); err != nil {
				return err
			}
			filtered = append(filtered, b)
		}
		readyTargets = filtered
		return nil
	})
	if err != nil {
		return stats, err
	}

	deleteBlob := func(b model.Blob) error {
		if s.registry.IsReadOnly(b.StorageID) {
			return nil
		}
		backend, ok := s.registry.Get(b.StorageID)
		if !ok {
			return fmt.Errorf("storage backend %q unavailable for GC", b.StorageID)
		}
		if err := backend.Delete(ctx, b.ObjectKey); err != nil {
			return err
		}
		return s.store.WithTx(ctx, func(tx db.Tx) error {
			return tx.DeleteBlobRow(ctx, b.SHA256)
		})
	}

	var firstErr error
	for _, b := range pendingTargets {
		if err := deleteBlob(b); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		stats.PendingDeleted++
	}
	for _, b := range readyTargets {
		if err := deleteBlob(b); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		stats.ReadyDeleted++
	}
	for _, b := range retryTargets {
		if err := deleteBlob(b); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		stats.RetriedDeleted++
	}
	return stats, firstErr
}
