package gc

import (
	"context"
	"log/slog"
	"time"

	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/crdt"
	syncsvc "github.com/Lynrando/Mote/internal/service/sync"
	"github.com/Lynrando/Mote/internal/store/db"
)

const (
	DefaultInterval           = 6 * time.Hour
	SyncEventRetentionDays    = 60
	AppliedOpsRetentionDays   = 90
)

// Runner coordinates periodic background cleanup tasks.
type Runner struct {
	store    db.Store
	syncSvc  *syncsvc.Service
	crdtSvc  *crdt.Service
	blobSvc  *blob.Service
	interval time.Duration
	logger   *slog.Logger
	nowFn    func() time.Time
}

// NewRunner constructs a background GC Runner.
func NewRunner(store db.Store, syncSvc *syncsvc.Service, crdtSvc *crdt.Service, blobSvc *blob.Service, logger *slog.Logger) *Runner {
	if logger == nil {
		logger = slog.Default()
	}
	return &Runner{
		store:    store,
		syncSvc:  syncSvc,
		crdtSvc:  crdtSvc,
		blobSvc:  blobSvc,
		interval: DefaultInterval,
		logger:   logger,
		nowFn:    time.Now,
	}
}

// SetNowFunc overrides the clock for deterministic tests.
func (r *Runner) SetNowFunc(fn func() time.Time) {
	if fn != nil {
		r.nowFn = fn
	}
}

// RunReport summarizes one GC pass.
type RunReport struct {
	Blobs           blob.GCStats
	CRDTPruned      int64
	FoldersPurged   int
	EventsPruned    int64
	NewMinSeq       int64
	AppliedOpPruned int64
}

// RunOnce executes all maintenance tasks once.
func (r *Runner) RunOnce(ctx context.Context) (RunReport, error) {
	var (
		rep      RunReport
		firstErr error
	)

	if r.blobSvc != nil {
		st, err := r.blobSvc.RunGC(ctx)
		rep.Blobs = st
		if err != nil {
			r.logger.Warn("blob gc error", "err", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}

	if r.crdtSvc != nil {
		n, err := r.crdtSvc.PruneOldUpdates(ctx)
		rep.CRDTPruned = n
		if err != nil {
			r.logger.Warn("crdt prune error", "err", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}

	if r.syncSvc != nil {
		n, err := r.syncSvc.PurgeExpiredFolders(ctx)
		rep.FoldersPurged = n
		if err != nil {
			r.logger.Warn("folder purge error", "err", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}

	nowMs := r.nowFn().UnixMilli()
	eventsCutoff := nowMs - int64(SyncEventRetentionDays)*24*int64(time.Hour/time.Millisecond)
	opsCutoff := nowMs - int64(AppliedOpsRetentionDays)*24*int64(time.Hour/time.Millisecond)

	if err := r.store.WithTx(ctx, func(tx db.Tx) error {
		newMin, prunedEvents, err := tx.PruneOldSyncEvents(ctx, eventsCutoff)
		if err != nil {
			return err
		}
		rep.NewMinSeq = newMin
		rep.EventsPruned = prunedEvents

		prunedOps, err := tx.PruneOldAppliedOps(ctx, opsCutoff)
		if err != nil {
			return err
		}
		rep.AppliedOpPruned = prunedOps
		return nil
	}); err != nil {
		r.logger.Warn("sync event / applied_ops prune error", "err", err)
		if firstErr == nil {
			firstErr = err
		}
	}

	return rep, firstErr
}

// Start launches the periodic GC loop until ctx is cancelled.
func (r *Runner) Start(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rep, err := r.RunOnce(ctx)
			if err != nil {
				r.logger.Warn("periodic gc finished with errors", "err", err)
			} else {
				r.logger.Info("periodic gc completed",
					"pending_blobs_deleted", rep.Blobs.PendingDeleted,
					"ready_blobs_deleted", rep.Blobs.ReadyDeleted,
					"crdt_updates_pruned", rep.CRDTPruned,
					"folders_purged", rep.FoldersPurged,
					"sync_events_pruned", rep.EventsPruned,
					"min_available_seq", rep.NewMinSeq,
				)
			}
		}
	}
}
