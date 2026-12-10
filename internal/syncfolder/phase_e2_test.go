package syncfolder

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

type blockingManifestTransport struct {
	inner   Transport
	release chan struct{}
	once    sync.Once
}

func (b *blockingManifestTransport) unblock() {
	b.once.Do(func() { close(b.release) })
}

func (b *blockingManifestTransport) EnsureLayout(ctx context.Context) error {
	return b.inner.EnsureLayout(ctx)
}
func (b *blockingManifestTransport) ReadManifest(ctx context.Context) ([]byte, error) {
	select {
	case <-b.release:
		return b.inner.ReadManifest(ctx)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (b *blockingManifestTransport) WriteManifest(ctx context.Context, data []byte) error {
	return b.inner.WriteManifest(ctx, data)
}
func (b *blockingManifestTransport) HasAnySyncArtifacts(ctx context.Context) (bool, error) {
	return b.inner.HasAnySyncArtifacts(ctx)
}
func (b *blockingManifestTransport) ListDevices(ctx context.Context) ([]string, error) {
	return b.inner.ListDevices(ctx)
}
func (b *blockingManifestTransport) ListDeviceChunks(ctx context.Context, deviceID string) ([]string, error) {
	return b.inner.ListDeviceChunks(ctx, deviceID)
}
func (b *blockingManifestTransport) ReadChunk(ctx context.Context, deviceID, fileName string) ([]byte, error) {
	return b.inner.ReadChunk(ctx, deviceID, fileName)
}
func (b *blockingManifestTransport) WriteChunk(ctx context.Context, deviceID, fileName string, data []byte) error {
	return b.inner.WriteChunk(ctx, deviceID, fileName, data)
}
func (b *blockingManifestTransport) ListSnapshots(ctx context.Context) ([]string, error) {
	return b.inner.ListSnapshots(ctx)
}
func (b *blockingManifestTransport) ReadSnapshot(ctx context.Context, fileName string) ([]byte, error) {
	return b.inner.ReadSnapshot(ctx, fileName)
}
func (b *blockingManifestTransport) WriteSnapshot(ctx context.Context, fileName string, data []byte) error {
	return b.inner.WriteSnapshot(ctx, fileName, data)
}
func (b *blockingManifestTransport) StatBlob(ctx context.Context, blobIDHex string) (bool, error) {
	return b.inner.StatBlob(ctx, blobIDHex)
}
func (b *blockingManifestTransport) OpenBlob(ctx context.Context, blobIDHex string) (io.ReadCloser, error) {
	return b.inner.OpenBlob(ctx, blobIDHex)
}
func (b *blockingManifestTransport) WriteBlobStream(ctx context.Context, blobIDHex string, writeFn func(w io.Writer) error) error {
	return b.inner.WriteBlobStream(ctx, blobIDHex, writeFn)
}

func TestManagerInitialPollDelayAndCancelResponsiveness(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	syncDir := filepath.Join(t.TempDir(), "InitialDelayVault")
	dataDir := filepath.Join(t.TempDir(), "dev_delay")

	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	ct := &countingTransport{inner: NewLocalDirTransport(syncDir)}
	mgr, err := New(Options{
		Store:            store,
		DataDir:          dataDir,
		SyncDir:          syncDir,
		DeviceID:         "dev_delay",
		Passphrase:       "initial-delay-pass-1234",
		Transport:        ct,
		KDFParams:        fastKDF,
		PollInterval:     40 * time.Millisecond,
		InitialPollDelay: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ct.reset()
	loopCtx, cancel := context.WithCancel(ctx)
	mgr.Start(loopCtx)

	time.Sleep(100 * time.Millisecond)
	if got := ct.listDevices.Load(); got != 0 {
		cancel()
		mgr.Close()
		t.Fatalf("expected 0 polls during InitialPollDelay, got %d ListDevices calls", got)
	}

	stopStart := time.Now()
	cancel()
	mgr.Close()
	if elapsed := time.Since(stopStart); elapsed > 500*time.Millisecond {
		t.Fatalf("cancel/Close during InitialPollDelay took %v, expected immediate return", elapsed)
	}
	if got := ct.listDevices.Load(); got != 0 {
		t.Fatalf("expected 0 ListDevices calls after immediate cancel, got %d", got)
	}

	// Short InitialPollDelay fires cleanly once elapsed.
	mgr2, err := New(Options{
		Store:        store,
		DataDir:      dataDir,
		SyncDir:      syncDir,
		DeviceID:     "dev_delay",
		Passphrase:   "initial-delay-pass-1234",
		Transport:    ct,
		KDFParams:    fastKDF,
		PollInterval: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("New mgr2: %v", err)
	}
	mgr2.SetInitialPollDelay(35 * time.Millisecond)
	ct.reset()
	loopCtx2, cancel2 := context.WithCancel(ctx)
	defer func() {
		cancel2()
		mgr2.Close()
	}()
	mgr2.Start(loopCtx2)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ct.listDevices.Load() >= 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected delayed initial poll to execute once InitialPollDelay elapsed")
}

func TestManagerDeferredStartupProbeBoundedTimeoutAndFastClose(t *testing.T) {
	ctx := context.Background()
	syncDir := filepath.Join(t.TempDir(), "SlowCloudVault")
	dataDir := filepath.Join(t.TempDir(), "dev_probe")

	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	bt := &blockingManifestTransport{
		inner:   NewLocalDirTransport(syncDir),
		release: make(chan struct{}),
	}
	defer bt.unblock()

	statusCh := make(chan SyncStatus, 4)
	openStart := time.Now()
	mgr, err := New(Options{
		Store:               store,
		DataDir:             dataDir,
		SyncDir:             syncDir,
		DeviceID:            "dev_probe",
		Transport:           bt,
		DeferStartupProbe:   true,
		StartupProbeTimeout: 60 * time.Millisecond,
		OnStatusChange: func(st SyncStatus) {
			select {
			case statusCh <- st:
			default:
			}
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer mgr.Close()

	if elapsed := time.Since(openStart); elapsed > 100*time.Millisecond {
		t.Fatalf("New with DeferStartupProbe blocked for %v", elapsed)
	}

	select {
	case st := <-statusCh:
		if st.State != StateError || !strings.Contains(st.LastError, "timed out") {
			t.Fatalf("expected timeout StateError status transition, got %+v", st)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for deferred startup probe timeout status notification")
	}
}

func TestStreamingSnapshotMatchesBuildSnapshotDoc(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	syncDir := filepath.Join(t.TempDir(), "StreamSnapVault")
	dev := newE2EEDevice(t, "dev_snap", syncDir, "stream-snap-pass-1234", fastKDF, 200)

	folder, err := dev.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Design"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	n1, err := dev.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Alpha", Content: "Body alpha", FolderID: &folder.ID})
	if err != nil {
		t.Fatalf("CreateNote 1: %v", err)
	}
	n2, err := dev.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Beta", Content: "Body beta"})
	if err != nil {
		t.Fatalf("CreateNote 2: %v", err)
	}
	baseTS := time.Now().UnixMilli()
	if err := dev.store.WithTx(ctx, func(tx db.Tx) error {
		for _, nid := range []string{n2.ID, n1.ID} {
			for i := 0; i < 3; i++ {
				text := fmt.Sprintf("rev-%s-%d", nid[:6], i)
				if err := tx.InsertNoteRevision(ctx, model.NoteRevision{
					ID:          fmt.Sprintf("rev_%s_%d", nid, i),
					NoteID:      nid,
					Title:       "Snap",
					ContentJSON: json.RawMessage(fmt.Sprintf(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":%q}]}]}`, text)),
					PlainText:   text,
					Reason:      "manual",
					CreatedAt:   baseTS + int64(i*10),
				}); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("insert revisions: %v", err)
	}
	if _, err := dev.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}

	dev.mgr.mu.RLock()
	kr := dev.mgr.keyring
	vaultID := dev.mgr.status.VaultID
	dev.mgr.mu.RUnlock()

	want, err := buildSnapshotDoc(ctx, dev.store, vaultID, "dev_snap")
	if err != nil {
		t.Fatalf("buildSnapshotDoc: %v", err)
	}
	fileName, frame, _, snapHLC, watermarks, err := encodeEncryptedSnapshotFromStore(ctx, dev.store, vaultID, "dev_snap", kr)
	if err != nil {
		t.Fatalf("encodeEncryptedSnapshotFromStore: %v", err)
	}
	got, _, err := decodeVerifiedSnapshot(frame, fileName, vaultID, kr)
	if err != nil {
		t.Fatalf("decodeVerifiedSnapshot: %v", err)
	}
	if got.SnapshotHLC != snapHLC {
		t.Fatalf("SnapshotHLC = %q, want %q", got.SnapshotHLC, snapHLC)
	}
	gotWM, _ := json.Marshal(got.DeviceWatermarks)
	wantWM, _ := json.Marshal(watermarks)
	if !bytes.Equal(gotWM, wantWM) {
		t.Fatalf("watermarks mismatch: got=%s want=%s", gotWM, wantWM)
	}
	want.SnapshotHLC = got.SnapshotHLC
	want.CreatedAt = got.CreatedAt
	if len(got.NoteRevisions) != 6 {
		t.Fatalf("expected 6 note revisions in streamed snapshot, got %d", len(got.NoteRevisions))
	}
	for _, rev := range got.NoteRevisions {
		if rev.PlainText != "" {
			t.Fatalf("expected streamed revision PlainText stripped, got %q", rev.PlainText)
		}
	}
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal got: %v", err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("marshal want: %v", err)
	}
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Fatalf("streamed snapshot JSON differs from buildSnapshotDoc:\ngot:  %s\nwant: %s", gotJSON, wantJSON)
	}
}

func TestIdleBackgroundPollSkipsBlobScanWhileManualSyncNowPicksUpDirectBlob(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	syncDir := filepath.Join(t.TempDir(), "IdleBlobPollVault")
	dataDir := filepath.Join(t.TempDir(), "dev_blob_poll")

	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	blobStore, err := local.New(dataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	blobSvc := blob.NewService(store, blobStore, 20<<20, filepath.Join(dataDir, "thumbs"), 32)
	mgr, err := New(Options{
		Store:      store,
		DataDir:    dataDir,
		SyncDir:    syncDir,
		DeviceID:   "dev_blob_poll",
		Passphrase: "idle-blob-poll-pass-1234",
		KDFParams:  fastKDF,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer mgr.Close()

	if _, err := blobSvc.Upload(ctx, "application/octet-stream", bytes.NewReader([]byte("first-blob")), nil, nil); err != nil {
		t.Fatalf("Upload first blob: %v", err)
	}
	if rep, err := mgr.SyncNow(ctx); err != nil || rep.BlobsPushed != 1 {
		t.Fatalf("initial SyncNow: rep=%+v err=%v", rep, err)
	}

	// Idle background poll must keep blobsDirty clear and perform no blob transfers.
	if rep, err := mgr.syncPoll(ctx); err != nil || rep.BlobsPushed != 0 || rep.BlobsPulled != 0 {
		t.Fatalf("idle syncPoll: rep=%+v err=%v", rep, err)
	}
	mgr.syncMu.Lock()
	dirtyAfterIdle := mgr.blobsDirty
	mgr.syncMu.Unlock()
	if dirtyAfterIdle {
		t.Fatal("expected blobsDirty=false after clean sync")
	}

	// Upload a blob with sync capture disabled so localSyncWriteEpoch does not advance;
	// idle background syncPoll skips the unchanged SQLite blob scan, while explicit manual SyncNow
	// still picks it up and pushes it immediately.
	store.SetOnLocalSyncWrite(nil)
	store.DisableSyncCapture()
	if _, err := blobSvc.Upload(ctx, "application/octet-stream", bytes.NewReader([]byte("direct-sqlite-blob")), nil, nil); err != nil {
		t.Fatalf("Upload direct blob: %v", err)
	}
	if pollRep, err := mgr.syncPoll(ctx); err != nil || pollRep.BlobsPushed != 0 {
		t.Fatalf("expected idle syncPoll to skip blob scan when epoch/dir unchanged, got rep=%+v err=%v", pollRep, err)
	}
	rep, err := mgr.SyncNow(ctx)
	if err != nil || rep.BlobsPushed != 1 {
		t.Fatalf("manual SyncNow must push directly inserted blob immediately: rep=%+v err=%v", rep, err)
	}
}
