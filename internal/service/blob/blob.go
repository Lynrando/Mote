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
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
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
	// MaxFetchImageBytes caps external image downloads for POST /api/v1/blobs/fetch-url (15 MiB).
	MaxFetchImageBytes = 15 * 1024 * 1024
	// FetchImageTimeout caps the end-to-end HTTP fetch duration for external image localization.
	FetchImageTimeout = 10 * time.Second

	// thumbCacheResyncEveryWrites periodically re-scans thumbCacheDir to reconcile external edits
	// even while the tracked byte estimate remains below thumbCacheBytes.
	thumbCacheResyncEveryWrites = 64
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
	// ErrInvalidURL indicates a malformed or non-http(s) URL for external image localization.
	ErrInvalidURL = errors.New("only http:// and https:// URLs are supported")
	// ErrUnsupportedImageType indicates the remote URL did not return a valid image/* payload.
	ErrUnsupportedImageType = errors.New("remote resource is not a supported image")
	// ErrFetchFailed indicates the remote server could not be reached or returned a non-2xx status.
	ErrFetchFailed = errors.New("failed to fetch remote image")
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

	thumbSF    singleflight.Group
	thumbSem   *semaphore.Weighted
	httpClient *http.Client
	nowFn      func() time.Time

	thumbMu           sync.Mutex
	thumbDirReady     bool
	thumbTrackedInit  bool
	thumbTrackedBytes int64
	thumbWritesSince  int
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

// SetHTTPClient overrides the HTTP client used by FetchURL (primarily for tests).
func (s *Service) SetHTTPClient(c *http.Client) {
	s.httpClient = c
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
	return s.uploadWithLimit(ctx, contentType, body, width, height, s.maxBlobBytes)
}

func (s *Service) uploadWithLimit(ctx context.Context, contentType string, body io.Reader, width, height *int, maxBytes int64) (*UploadResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = s.maxBlobBytes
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
		maxSize: maxBytes,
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

// FetchURL downloads an external http(s) image (10s timeout, 15 MiB limit, strict image/* validation
// with magic-byte sniffing), computes SHA-256 while streaming into local CAS assets/, and returns
// the standard UploadResult.
func (s *Service) FetchURL(ctx context.Context, rawURL string) (*UploadResult, error) {
	parsed, err := validateRemoteImageURL(rawURL)
	if err != nil {
		return nil, err
	}

	fetchCtx, cancel := context.WithTimeout(ctx, FetchImageTimeout)
	defer cancel()

	client := s.buildFetchClient()
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidURL, err)
	}
	req.Header.Set("User-Agent", "Mote/1.0 (Local Image Fetcher)")
	req.Header.Set("Accept", "image/*,*/*;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, ErrInvalidURL) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrFetchFailed, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: HTTP %d", ErrFetchFailed, resp.StatusCode)
	}

	maxBytes := int64(MaxFetchImageBytes)
	if s.maxBlobBytes > 0 && s.maxBlobBytes < maxBytes {
		maxBytes = s.maxBlobBytes
	}
	if resp.ContentLength > maxBytes {
		return nil, ErrPayloadTooLarge
	}

	var sniffBuf [512]byte
	n, readErr := io.ReadFull(resp.Body, sniffBuf[:])
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("%w: %v", ErrFetchFailed, readErr)
	}
	if n == 0 {
		return nil, ErrEmptyPayload
	}
	sniff := sniffBuf[:n]

	mimeType, ok := validateFetchedImageMIME(resp.Header.Get("Content-Type"), sniff, parsed.Path)
	if !ok {
		return nil, ErrUnsupportedImageType
	}

	combined := io.MultiReader(bytes.NewReader(sniff), resp.Body)
	return s.uploadWithLimit(fetchCtx, mimeType, combined, nil, nil, maxBytes)
}

func (s *Service) buildFetchClient() *http.Client {
	checkRedirect := func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("%w: too many redirects", ErrFetchFailed)
		}
		if _, err := validateRemoteImageURL(req.URL.String()); err != nil {
			return err
		}
		return nil
	}
	if s.httpClient != nil {
		cp := *s.httpClient
		if cp.Timeout <= 0 || cp.Timeout > FetchImageTimeout {
			cp.Timeout = FetchImageTimeout
		}
		cp.CheckRedirect = checkRedirect
		return &cp
	}
	return &http.Client{
		Timeout:       FetchImageTimeout,
		CheckRedirect: checkRedirect,
	}
}

func validateRemoteImageURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: url is required", ErrInvalidURL)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidURL, err)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("%w: scheme %q is not allowed", ErrInvalidURL, u.Scheme)
	}
	if strings.TrimSpace(u.Host) == "" {
		return nil, fmt.Errorf("%w: host is required", ErrInvalidURL)
	}
	return u, nil
}

func validateFetchedImageMIME(headerCT string, sniff []byte, urlPath string) (string, bool) {
	headerMedia := ""
	if strings.TrimSpace(headerCT) != "" {
		if mt, _, err := mime.ParseMediaType(headerCT); err == nil {
			headerMedia = strings.ToLower(strings.TrimSpace(mt))
		}
	}

	detectedRaw := http.DetectContentType(sniff)
	detectedMedia := ""
	if mt, _, err := mime.ParseMediaType(detectedRaw); err == nil {
		detectedMedia = strings.ToLower(strings.TrimSpace(mt))
	}

	// 1. Magic bytes unambiguously identify an image (PNG, JPEG, GIF, WebP, BMP, ICO, etc.).
	if strings.HasPrefix(detectedMedia, "image/") {
		return detectedMedia, true
	}

	// 2. SVG detection (text/xml/plain containing <svg).
	trimmedLower := strings.ToLower(strings.TrimSpace(string(sniff)))
	looksSVG := strings.Contains(trimmedLower, "<svg")
	if looksSVG && (headerMedia == "image/svg+xml" || strings.HasSuffix(strings.ToLower(urlPath), ".svg")) {
		return "image/svg+xml", true
	}

	// 3. Modern binary image formats not recognized by Go's http.DetectContentType (e.g., AVIF, HEIC, TIFF):
	// allow if the server declares image/* AND sniffed bytes are binary (never HTML/text/JSON).
	if strings.HasPrefix(headerMedia, "image/") && headerMedia != "image/svg+xml" {
		if detectedMedia == "application/octet-stream" {
			return headerMedia, true
		}
	}

	return "", false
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

func (s *Service) ensureThumbDir() error {
	s.thumbMu.Lock()
	ready := s.thumbDirReady
	s.thumbMu.Unlock()
	if ready {
		return nil
	}
	if err := os.MkdirAll(s.thumbCacheDir, 0o755); err != nil {
		return err
	}
	s.thumbMu.Lock()
	s.thumbDirReady = true
	s.thumbMu.Unlock()
	return nil
}

func (s *Service) writeThumbCache(cachePath string, data []byte) error {
	if err := s.ensureThumbDir(); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.thumbCacheDir, ".thumb-*")
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if mkErr := os.MkdirAll(s.thumbCacheDir, 0o755); mkErr != nil {
			return mkErr
		}
		s.thumbMu.Lock()
		s.thumbDirReady = true
		s.thumbTrackedInit = false
		s.thumbMu.Unlock()
		tmp, err = os.CreateTemp(s.thumbCacheDir, ".thumb-*")
		if err != nil {
			return err
		}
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
	s.recordThumbWriteAndEvict(int64(len(data)))
	return nil
}

func (s *Service) recordThumbWriteAndEvict(writtenBytes int64) {
	s.thumbMu.Lock()
	defer s.thumbMu.Unlock()
	if !s.thumbTrackedInit {
		s.evictThumbCacheLRULocked()
		return
	}
	s.thumbTrackedBytes += writtenBytes
	s.thumbWritesSince++
	if s.thumbTrackedBytes > s.thumbCacheBytes || s.thumbWritesSince >= thumbCacheResyncEveryWrites {
		s.evictThumbCacheLRULocked()
	}
}

func (s *Service) evictThumbCacheLRU() {
	s.thumbMu.Lock()
	defer s.thumbMu.Unlock()
	s.evictThumbCacheLRULocked()
}

func (s *Service) evictThumbCacheLRULocked() {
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
	if total > s.thumbCacheBytes {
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
	s.thumbTrackedBytes = total
	s.thumbTrackedInit = true
	s.thumbWritesSince = 0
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
