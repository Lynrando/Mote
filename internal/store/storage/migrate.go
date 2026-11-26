package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/Lynrando/Mote/internal/model"
)

// MigrationDB defines the minimal DB operations needed by Migrate.
type MigrationDB interface {
	ListBlobsByStorage(ctx context.Context, storageID, afterSHA string, limit int) ([]model.Blob, error)
	UpdateBlobStorageID(ctx context.Context, sha256, newStorageID string) error
}

// MigrateOptions controls zero-downtime cross-storage blob migration.
type MigrateOptions struct {
	FromID       string
	ToID         string
	Concurrency  int
	VerifySHA256 bool
	DeleteSource bool
	BatchSize    int
	OnProgress   func(MigrateStats)
}

// MigrateStats reports live and final migration counters.
type MigrateStats struct {
	Total       int64
	Migrated    int64
	Failed      int64
	BytesCopied int64
}

// Migrate streams blobs from opts.FromID to opts.ToID with io.TeeReader SHA-256 verification,
// dst.Stat double-check, atomic DB storage_id switch, and optional source deletion.
func Migrate(ctx context.Context, reg *StorageRegistry, store MigrationDB, opts MigrateOptions) (MigrateStats, error) {
	if opts.FromID == "" || opts.ToID == "" {
		return MigrateStats{}, errors.New("both --from and --to storage IDs are required")
	}
	if opts.FromID == opts.ToID {
		return MigrateStats{}, errors.New("source and destination storage IDs must differ")
	}
	src, ok := reg.Get(opts.FromID)
	if !ok {
		return MigrateStats{}, fmt.Errorf("source storage %q not found", opts.FromID)
	}
	dst, ok := reg.Get(opts.ToID)
	if !ok {
		return MigrateStats{}, fmt.Errorf("destination storage %q not found", opts.ToID)
	}
	if reg.IsReadOnly(opts.ToID) {
		return MigrateStats{}, fmt.Errorf("destination storage %q is read-only", opts.ToID)
	}
	if opts.DeleteSource && reg.IsReadOnly(opts.FromID) {
		return MigrateStats{}, fmt.Errorf("cannot --delete-source when source storage %q is read-only", opts.FromID)
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = 4
	}
	if opts.BatchSize <= 0 {
		opts.BatchSize = 200
	}

	var (
		total    atomic.Int64
		migrated atomic.Int64
		failed   atomic.Int64
		copied   atomic.Int64

		errMu    sync.Mutex
		firstErr error
	)

	recordErr := func(err error) {
		failed.Add(1)
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
	}

	jobs := make(chan model.Blob, opts.Concurrency*2)
	var wg sync.WaitGroup
	for i := 0; i < opts.Concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for b := range jobs {
				if err := migrateOne(ctx, src, dst, store, b, opts); err != nil {
					recordErr(fmt.Errorf("blob %s: %w", b.SHA256, err))
				} else {
					migrated.Add(1)
					copied.Add(b.SizeBytes)
				}
				if opts.OnProgress != nil {
					opts.OnProgress(MigrateStats{
						Total:       total.Load(),
						Migrated:    migrated.Load(),
						Failed:      failed.Load(),
						BytesCopied: copied.Load(),
					})
				}
			}
		}()
	}

	afterSHA := ""
	var listErr error
	for {
		if err := ctx.Err(); err != nil {
			listErr = err
			break
		}
		batch, err := store.ListBlobsByStorage(ctx, opts.FromID, afterSHA, opts.BatchSize)
		if err != nil {
			listErr = fmt.Errorf("list blobs for storage %q: %w", opts.FromID, err)
			break
		}
		if len(batch) == 0 {
			break
		}
		for _, b := range batch {
			total.Add(1)
			afterSHA = b.SHA256
			select {
			case jobs <- b:
			case <-ctx.Done():
				listErr = ctx.Err()
			}
			if listErr != nil {
				break
			}
		}
		if listErr != nil || len(batch) < opts.BatchSize {
			break
		}
	}
	close(jobs)
	wg.Wait()

	stats := MigrateStats{
		Total:       total.Load(),
		Migrated:    migrated.Load(),
		Failed:      failed.Load(),
		BytesCopied: copied.Load(),
	}
	if listErr != nil {
		return stats, listErr
	}
	return stats, firstErr
}

func migrateOne(ctx context.Context, src, dst BlobStorage, store MigrationDB, b model.Blob, opts MigrateOptions) error {
	rc, _, err := src.Get(ctx, b.ObjectKey)
	if err != nil {
		return fmt.Errorf("src get: %w", err)
	}
	defer rc.Close()

	hasher := sha256.New()
	reader := io.TeeReader(rc, hasher)

	if _, err := dst.Put(ctx, b.ObjectKey, reader, b.SizeBytes, PutOptions{
		ContentType: b.MimeType,
		SHA256Hex:   b.SHA256,
	}); err != nil {
		return fmt.Errorf("dst put: %w", err)
	}

	if opts.VerifySHA256 {
		got := hex.EncodeToString(hasher.Sum(nil))
		if got != b.SHA256 {
			_ = dst.Delete(ctx, b.ObjectKey)
			return fmt.Errorf("sha256 mismatch during migration: expected %s got %s", b.SHA256, got)
		}
	}

	info, err := dst.Stat(ctx, b.ObjectKey)
	if err != nil {
		return fmt.Errorf("dst stat verify: %w", err)
	}
	if info.Size != b.SizeBytes {
		_ = dst.Delete(ctx, b.ObjectKey)
		return fmt.Errorf("size mismatch after migration: expected %d got %d", b.SizeBytes, info.Size)
	}

	if err := store.UpdateBlobStorageID(ctx, b.SHA256, opts.ToID); err != nil {
		return fmt.Errorf("switch db storage_id: %w", err)
	}

	if opts.DeleteSource {
		if err := src.Delete(ctx, b.ObjectKey); err != nil {
			return fmt.Errorf("delete source object: %w", err)
		}
	}
	return nil
}
