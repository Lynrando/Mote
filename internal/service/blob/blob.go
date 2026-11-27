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
	"mime"
	"net/http"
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
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

const (
	// MaxThumbConcurrency caps simultaneous image decode/resize operations to prevent OOM.
	MaxThumbConcurrency = 3
)

var (
	// ErrInvalidHash indicates a malformed SHA-256 parameter.
	ErrInvalidHash = errors.New("invalid sha256 digest")
	// ErrPayloadTooLarge indicates the upload exceeded max_blob_bytes.
	ErrPayloadTooLarge = errors.New("blob exceeds maximum allowed size")
	// ErrEmptyPayload indicates an empty upload body.
	ErrEmptyPayload = errors.New("blob upload cannot be empty")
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

// UploadResult matches POST /api/v1/blobs response.
type UploadResult struct {
	SHA256    string `json:"sha256"`
	URL       string `json:"url"`
	MimeType  string `json:"mime_type"`
	SizeBytes int64  `json:"size_bytes"`
	Width     *int   `json:"width"`
	Height    *int   `json:"height"`
}

// Service handles local CAS blob upload (streaming SHA-256), Range reads,
// and singleflight+semaphore thumbnail generation with bounded LRU disk cache.
type Service struct {
	store           db.Store
	localStore      *local.Store
	blobStore       storage.BlobStorage
	maxBlobBytes    int64
	thumbCacheDir   string
	thumbCacheBytes int64

	thumbSF  singleflight.Group
	thumbSem *semaphore.Weighted
	nowFn    func() time.Time
}

// NewService constructs a local Blob Service backed by SQLite + local filesystem CAS.
func NewService(store db.Store, localStore *local.Store, maxBlobBytes int64, thumbCacheDir string, thumbCacheMB int64) *Service {
	if maxBlobBytes <= 0 {
		maxBlobBytes = 50 * 1024 * 1024
	}
	if thumbCacheMB <= 0 {
		thumbCacheMB = 256
	}
	return &Service{
		store:           store,
		localStore:      localStore,
		blobStore:       localStore,
		maxBlobBytes:    maxBlobBytes,
		thumbCacheDir:   thumbCacheDir,
		thumbCacheBytes: thumbCacheMB * 1024 * 1024,
		thumbSem:        semaphore.NewWeighted(MaxThumbConcurrency),
		nowFn:           time.Now,
	}
}

func (s *Service) nowMs() int64 { return s.nowFn().UnixMilli() }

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

// Upload streams body to a temporary file while computing SHA-256 on the fly,
// auto-detects MIME type and image dimensions when missing, commits atomically into assets/,
// and persists the blobs row in SQLite.
func (s *Service) Upload(ctx context.Context, contentType string, body io.Reader, width, height *int) (*UploadResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tmpFile, err := s.localStore.CreateTemp()
	if err != nil {
		return nil, fmt.Errorf("create temp upload file: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	limited := &countingLimitedReader{
		r:       io.TeeReader(body, hasher),
		maxSize: s.maxBlobBytes,
	}

	var sniffBuf [512]byte
	sniffed := 0
	buf := make([]byte, 32*1024)
	for {
		n, rErr := limited.Read(buf)
		if n > 0 {
			if sniffed < len(sniffBuf) {
				copied := copy(sniffBuf[sniffed:], buf[:n])
				sniffed += copied
			}
			if _, wErr := tmpFile.Write(buf[:n]); wErr != nil {
				_ = tmpFile.Close()
				return nil, fmt.Errorf("write upload temp file: %w", wErr)
			}
		}
		if rErr != nil {
			if errors.Is(rErr, io.EOF) {
				break
			}
			_ = tmpFile.Close()
			if limited.tooBig || errors.Is(rErr, ErrPayloadTooLarge) {
				return nil, ErrPayloadTooLarge
			}
			return nil, rErr
		}
	}

	if limited.read == 0 {
		_ = tmpFile.Close()
		return nil, ErrEmptyPayload
	}

	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return nil, fmt.Errorf("sync upload temp file: %w", err)
	}

	mimeType := normalizeContentType(contentType, sniffBuf[:sniffed])

	// Auto-detect image width & height if not explicitly supplied.
	if (width == nil || height == nil) && strings.HasPrefix(mimeType, "image/") {
		if _, seekErr := tmpFile.Seek(0, io.SeekStart); seekErr == nil {
			if cfg, _, decErr := image.DecodeConfig(tmpFile); decErr == nil && cfg.Width > 0 && cfg.Height > 0 {
				wVal, hVal := cfg.Width, cfg.Height
				if width == nil {
					width = &wVal
				}
				if height == nil {
					height = &hVal
				}
			}
		}
	}

	if err := tmpFile.Close(); err != nil {
		return nil, fmt.Errorf("close upload temp file: %w", err)
	}

	digest := hex.EncodeToString(hasher.Sum(nil))
	key, err := storage.KeyForSHA256(digest)
	if err != nil {
		return nil, err
	}

	// Deduplicate: if object already exists on disk, drop temp file; otherwise move atomically.
	if _, statErr := s.blobStore.Stat(ctx, key); statErr == nil {
		_ = os.Remove(tmpPath)
		cleanupTmp = false
	} else {
		if err := s.localStore.CommitTemp(tmpPath, key); err != nil {
			return nil, err
		}
		cleanupTmp = false
	}

	nowMs := s.nowMs()
	var saved model.Blob
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		existing, err := tx.GetBlob(ctx, digest)
		if err != nil {
			return err
		}
		if existing != nil {
			saved = *existing
			if saved.Width == nil && width != nil {
				saved.Width = width
			}
			if saved.Height == nil && height != nil {
				saved.Height = height
			}
			return tx.UpsertBlob(ctx, saved)
		}
		saved = model.Blob{
			SHA256:    digest,
			ObjectKey: key,
			SizeBytes: limited.read,
			MimeType:  mimeType,
			Width:     width,
			Height:    height,
			CreatedAt: nowMs,
		}
		return tx.UpsertBlob(ctx, saved)
	})
	if err != nil {
		return nil, err
	}

	return &UploadResult{
		SHA256:    saved.SHA256,
		URL:       "/api/v1/blobs/" + saved.SHA256,
		MimeType:  saved.MimeType,
		SizeBytes: saved.SizeBytes,
		Width:     saved.Width,
		Height:    saved.Height,
	}, nil
}

// GetMetadata fetches blob metadata by sha256.
func (s *Service) GetMetadata(ctx context.Context, sha string) (*model.Blob, error) {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if !storage.ValidateSHA256(sha) {
		return nil, ErrInvalidHash
	}
	b, err := s.store.GetBlob(ctx, sha)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, storage.ErrNotFound
	}
	return b, nil
}

// Open opens the full blob stream.
func (s *Service) Open(ctx context.Context, b *model.Blob) (io.ReadCloser, storage.ObjectInfo, error) {
	return s.blobStore.Get(ctx, b.ObjectKey)
}

// OpenRange opens a byte range [offset, offset+length).
func (s *Service) OpenRange(ctx context.Context, b *model.Blob, offset, length int64) (io.ReadCloser, storage.ObjectInfo, error) {
	return s.blobStore.OpenRange(ctx, b.ObjectKey, offset, length)
}

// ReadBytes reads an entire blob into memory (used by Zip export).
func (s *Service) ReadBytes(ctx context.Context, sha string) ([]byte, string, error) {
	meta, err := s.GetMetadata(ctx, sha)
	if err != nil {
		return nil, "", err
	}
	rc, _, err := s.Open(ctx, meta)
	if err != nil {
		return nil, "", err
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, "", err
	}
	return data, meta.MimeType, nil
}

// HealthCheck verifies local attachment directory is writable.
func (s *Service) HealthCheck(ctx context.Context) error {
	return s.blobStore.HealthCheck(ctx)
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

func normalizeContentType(header string, sniff []byte) string {
	mediaType := ""
	if strings.TrimSpace(header) != "" {
		if mt, _, err := mime.ParseMediaType(header); err == nil {
			mediaType = strings.ToLower(strings.TrimSpace(mt))
		}
	}
	if mediaType == "" || mediaType == "application/octet-stream" {
		if len(sniff) > 0 {
			detected := http.DetectContentType(sniff)
			if mt, _, err := mime.ParseMediaType(detected); err == nil {
				mediaType = strings.ToLower(strings.TrimSpace(mt))
			}
		}
	}
	if mediaType == "" {
		return "application/octet-stream"
	}
	return mediaType
}
