package syncfolder

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/crypto/chacha20poly1305"

	"github.com/Lynrando/Mote/internal/store/db"
)

const (
	blobFrameMagic       = "MOTEBL01"
	blobFrameVersion     = byte(0x01)
	blobStreamIDSize     = 16
	blobFileHeaderSize   = 8 + 1 + blobStreamIDSize // 25 bytes
	blobChunkHeaderSize  = 4 + 1                    // PlainLen (uint32 BE) + FinalFlag (byte)
	minValidBlobFileSize = blobFileHeaderSize + blobChunkHeaderSize + chacha20poly1305.Overhead
	maxBlobFramePlainLen = 16 * 1024 * 1024 // hard upper bound on decoded frame allocation
)

const defaultBlobStreamChunkSize = 4 * 1024 * 1024

// blobStreamChunkSize is the plaintext frame size for streaming AEAD blob encryption (4 MiB).
var blobStreamChunkSize = defaultBlobStreamChunkSize

var blobUploadBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, defaultBlobStreamChunkSize+1)
		return &b
	},
}

var errBlobChecksumMismatch = errors.New("blob checksum or authentication mismatch")

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func localBlobPath(dataDir, sha string) (string, bool) {
	clean := strings.ToLower(strings.TrimSpace(sha))
	if !isValidSHA256Hex(clean) {
		return "", false
	}
	return filepath.Join(dataDir, "assets", clean[:2], clean[2:4], clean), true
}

func makeBlobFrameNonce(streamID []byte, frameIdx uint64) [chacha20poly1305.NonceSizeX]byte {
	var nonce [chacha20poly1305.NonceSizeX]byte
	copy(nonce[:blobStreamIDSize], streamID)
	binary.BigEndian.PutUint64(nonce[blobStreamIDSize:], frameIdx)
	return nonce
}

func blobFrameAAD(vaultID, lowerPlainSHA string, frameIdx uint64, finalFlag byte) []byte {
	return []byte(fmt.Sprintf("mote-blob-v1|%s|%s|%d|%d", vaultID, lowerPlainSHA, frameIdx, finalFlag))
}

type blobSyncOptions struct {
	verified   map[string]struct{} // optional in-memory cache of lowercase sha256 already confirmed present both locally and remotely
	pushOnly   bool                // skip pulling missing local blobs (used by local-write debounce / shutdown flush)
	onTransfer func()              // invoked immediately before the first actual blob upload or download
}

// syncBlobs encrypts/decrypts immutable CAS assets bidirectionally between local <data_dir>/assets/
// and the remote encrypted Transport using HMAC-obfuscated blob IDs and 4 MiB streaming AEAD frames.
func syncBlobs(ctx context.Context, store *db.SQLStore, dataDir string, tr Transport, vaultID string, kr *vaultKeyring) (pushed, pulled, malformed int, err error) {
	pushed, pulled, malformed, _, err = syncBlobsWithCache(ctx, store, dataDir, tr, vaultID, kr, blobSyncOptions{})
	return pushed, pulled, malformed, err
}

func syncBlobsWithCache(ctx context.Context, store *db.SQLStore, dataDir string, tr Transport, vaultID string, kr *vaultKeyring, opts blobSyncOptions) (pushed, pulled, malformed, missing int, err error) {
	if kr == nil {
		return 0, 0, 0, 0, ErrSyncLocked
	}
	blobs, err := store.ListBlobs(ctx)
	if err != nil {
		return 0, 0, 0, 0, fmt.Errorf("list blobs for sync: %w", err)
	}
	for _, b := range blobs {
		if err := ctx.Err(); err != nil {
			return pushed, pulled, malformed, missing, err
		}
		sha := strings.ToLower(strings.TrimSpace(b.SHA256))
		if opts.verified != nil {
			if _, ok := opts.verified[sha]; ok {
				continue
			}
		}
		lPath, okL := localBlobPath(dataDir, sha)
		obfID, okR := kr.ObfuscateBlobID(sha)
		if !okL || !okR {
			continue
		}
		_, lErr := os.Stat(lPath)
		localExists := lErr == nil
		if opts.pushOnly && !localExists {
			continue
		}
		remoteExists, rErr := tr.StatBlob(ctx, obfID)
		if rErr != nil {
			if ctx.Err() == nil && isTransientCloudIOError(rErr) {
				malformed++
				continue
			}
			return pushed, pulled, malformed, missing, fmt.Errorf("stat remote blob %s: %w", sha[:12], rErr)
		}

		switch {
		case localExists && remoteExists:
			if opts.verified != nil {
				opts.verified[sha] = struct{}{}
			}
		case localExists && !remoteExists:
			if opts.onTransfer != nil {
				opts.onTransfer()
			}
			pushErr := tr.WriteBlobStream(ctx, obfID, func(w io.Writer) error {
				return encryptVerifiedBlobStream(lPath, w, vaultID, sha, kr)
			})
			if pushErr != nil {
				if ctx.Err() == nil && isTransientCloudIOError(pushErr) {
					malformed++
					continue
				}
				return pushed, pulled, malformed, missing, fmt.Errorf("push blob %s: %w", sha[:12], pushErr)
			}
			pushed++
			if opts.verified != nil {
				opts.verified[sha] = struct{}{}
			}
		case !localExists && remoteExists:
			if opts.onTransfer != nil {
				opts.onTransfer()
			}
			rc, openErr := tr.OpenBlob(ctx, obfID)
			if openErr != nil {
				if ctx.Err() == nil && isTransientCloudIOError(openErr) {
					malformed++
					continue
				}
				return pushed, pulled, malformed, missing, fmt.Errorf("open remote blob %s: %w", sha[:12], openErr)
			}
			decErr := decryptVerifiedBlobAtomic(rc, lPath, vaultID, sha, kr)
			_ = rc.Close()
			if decErr != nil {
				if ctx.Err() == nil && isTransientCloudIOError(decErr) {
					// Cloud drive may still be hydrating or streaming this blob; retry on next pass.
					malformed++
					continue
				}
				return pushed, pulled, malformed, missing, fmt.Errorf("pull blob %s: %w", sha[:12], decErr)
			}
			pulled++
			if opts.verified != nil {
				opts.verified[sha] = struct{}{}
			}
		default:
			missing++
		}
	}
	return pushed, pulled, malformed, missing, nil
}

func encryptVerifiedBlobStream(srcPath string, dst io.Writer, vaultID, expectedSHA string, kr *vaultKeyring) error {
	lowerExpected := strings.ToLower(strings.TrimSpace(expectedSHA))
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	var streamID [blobStreamIDSize]byte
	if _, err := rand.Read(streamID[:]); err != nil {
		return fmt.Errorf("generate blob stream id: %w", err)
	}
	var hdr [blobFileHeaderSize]byte
	copy(hdr[:8], blobFrameMagic)
	hdr[8] = blobFrameVersion
	copy(hdr[9:], streamID[:])
	if _, err := dst.Write(hdr[:]); err != nil {
		return err
	}

	chunkSize := blobStreamChunkSize
	if chunkSize <= 0 {
		chunkSize = defaultBlobStreamChunkSize
	}
	wantLen := chunkSize + 1
	var (
		buf        []byte
		maxTouched int
	)
	if wantLen == defaultBlobStreamChunkSize+1 {
		bp := blobUploadBufPool.Get().(*[]byte)
		buf = *bp
		defer func() {
			clear(buf[:maxTouched])
			blobUploadBufPool.Put(bp)
		}()
	} else {
		buf = make([]byte, wantLen)
	}
	var ctBuf []byte
	var frameHdr [blobChunkHeaderSize]byte
	h := sha256.New()

	carry := 0
	var frameIdx uint64
	for {
		nRead, rErr := io.ReadFull(src, buf[carry:])
		if rErr != nil && !errors.Is(rErr, io.EOF) && !errors.Is(rErr, io.ErrUnexpectedEOF) {
			if carry+nRead > maxTouched {
				maxTouched = carry + nRead
			}
			return rErr
		}
		total := carry + nRead
		if total > maxTouched {
			maxTouched = total
		}
		eofReached := errors.Is(rErr, io.EOF) || errors.Is(rErr, io.ErrUnexpectedEOF)

		var chunk []byte
		var finalFlag byte
		if !eofReached && total > chunkSize {
			chunk = buf[:chunkSize]
			finalFlag = 0x00
		} else {
			chunk = buf[:total]
			finalFlag = 0x01
		}

		if len(chunk) > 0 {
			_, _ = h.Write(chunk)
		}
		nonce := makeBlobFrameNonce(streamID[:], frameIdx)
		aad := blobFrameAAD(vaultID, lowerExpected, frameIdx, finalFlag)
		ctBuf = kr.blobAEAD.Seal(ctBuf[:0], nonce[:], chunk, aad)

		binary.BigEndian.PutUint32(frameHdr[:4], uint32(len(chunk)))
		frameHdr[4] = finalFlag
		if _, err := dst.Write(frameHdr[:]); err != nil {
			return err
		}
		if _, err := dst.Write(ctBuf); err != nil {
			return err
		}

		if finalFlag == 0x01 {
			break
		}
		buf[0] = buf[chunkSize]
		carry = 1
		frameIdx++
	}

	actual := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(actual, lowerExpected) {
		return fmt.Errorf("%w for %s (got %s)", errBlobChecksumMismatch, lowerExpected, actual)
	}
	return nil
}

func decryptVerifiedBlobAtomic(src io.Reader, dstPath, vaultID, expectedSHA string, kr *vaultKeyring) error {
	lowerExpected := strings.ToLower(strings.TrimSpace(expectedSHA))

	var hdr [blobFileHeaderSize]byte
	if _, err := io.ReadFull(src, hdr[:]); err != nil {
		return fmt.Errorf("%w: truncated blob header: %v", errBlobChecksumMismatch, err)
	}
	if string(hdr[:8]) != blobFrameMagic || hdr[8] != blobFrameVersion {
		return fmt.Errorf("%w: invalid blob header", errBlobChecksumMismatch)
	}
	streamID := hdr[9:]

	dstDir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dstDir, ".mote-blob-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}

	h := sha256.New()
	var frameHdr [blobChunkHeaderSize]byte
	var ctBuf []byte
	var plainBuf []byte
	var frameIdx uint64

	for {
		if _, err := io.ReadFull(src, frameHdr[:]); err != nil {
			cleanup()
			return fmt.Errorf("%w: truncated blob frame %d header: %v", errBlobChecksumMismatch, frameIdx, err)
		}
		plainLen := int(binary.BigEndian.Uint32(frameHdr[:4]))
		finalFlag := frameHdr[4]
		if plainLen > maxBlobFramePlainLen || (finalFlag != 0x00 && finalFlag != 0x01) {
			cleanup()
			return fmt.Errorf("%w: invalid blob frame %d metadata", errBlobChecksumMismatch, frameIdx)
		}
		ctLen := plainLen + chacha20poly1305.Overhead
		if cap(ctBuf) < ctLen {
			ctBuf = make([]byte, ctLen)
		} else {
			ctBuf = ctBuf[:ctLen]
		}
		if _, err := io.ReadFull(src, ctBuf); err != nil {
			cleanup()
			return fmt.Errorf("%w: truncated blob frame %d body: %v", errBlobChecksumMismatch, frameIdx, err)
		}

		nonce := makeBlobFrameNonce(streamID, frameIdx)
		aad := blobFrameAAD(vaultID, lowerExpected, frameIdx, finalFlag)
		plainBuf, err = kr.blobAEAD.Open(plainBuf[:0], nonce[:], ctBuf, aad)
		if err != nil || len(plainBuf) != plainLen {
			cleanup()
			return fmt.Errorf("%w: authenticate blob frame %d failed", errBlobChecksumMismatch, frameIdx)
		}
		if len(plainBuf) > 0 {
			if _, err := tmp.Write(plainBuf); err != nil {
				cleanup()
				return err
			}
			_, _ = h.Write(plainBuf)
		}
		if finalFlag == 0x01 {
			var extra [1]byte
			n, rErr := src.Read(extra[:])
			if n != 0 || !errors.Is(rErr, io.EOF) {
				cleanup()
				return fmt.Errorf("%w: unexpected trailing bytes after final blob frame", errBlobChecksumMismatch)
			}
			break
		}
		frameIdx++
	}

	actual := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(actual, lowerExpected) {
		cleanup()
		return fmt.Errorf("%w for %s (got %s)", errBlobChecksumMismatch, lowerExpected, actual)
	}
	_ = tmp.Chmod(0o644)
	if err := syncFileTolerant(tmp); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := renameWithRetry(tmpName, dstPath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
