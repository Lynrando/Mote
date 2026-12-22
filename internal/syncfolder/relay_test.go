package syncfolder

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

type mockRelayBlob struct {
	Data     []byte
	MimeType string
	Width    string
	Height   string
}

type mockRelayPeer struct {
	mu              sync.Mutex
	server          *httptest.Server
	validCode       string
	issuedToken     string
	revoked         bool
	revokeCalls     atomic.Int32
	exchangeCalls   atomic.Int32
	sseConnectCount atomic.Int32
	ops             []OpRecord
	pushedOps       []OpRecord
	blobs           map[string]mockRelayBlob
	sseClients      map[chan string]struct{}
	remoteLabel     string
}

func newMockRelayPeer(t *testing.T) *mockRelayPeer {
	t.Helper()
	m := &mockRelayPeer{
		validCode:   "pair_test_code_1234",
		issuedToken: "tok_relay_session_secret_abc",
		blobs:       make(map[string]mockRelayBlob),
		sseClients:  make(map[chan string]struct{}),
		remoteLabel: "Peer Workspace",
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/relay/inspect", m.handleInspect)
	mux.HandleFunc("POST /api/v1/relay/exchange", m.handleExchange)
	mux.HandleFunc("GET /api/v1/relay/pull", m.handlePull)
	mux.HandleFunc("POST /api/v1/relay/push", m.handlePush)
	mux.HandleFunc("POST /api/v1/relay/blobs/missing", m.handleBlobsMissing)
	mux.HandleFunc("POST /api/v1/blobs", m.handleBlobUpload)
	mux.HandleFunc("GET /api/v1/blobs/{sha256}", m.handleBlobDownload)
	mux.HandleFunc("POST /api/v1/relay/revoke", m.handleRevoke)
	mux.HandleFunc("GET /api/v1/events", m.handleEvents)
	m.server = httptest.NewServer(mux)
	t.Cleanup(func() {
		m.closeAllSSE()
		m.server.Close()
	})
	return m
}

func (m *mockRelayPeer) closeAllSSE() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for ch := range m.sseClients {
		close(ch)
		delete(m.sseClients, ch)
	}
}

func (m *mockRelayPeer) checkAuth(w http.ResponseWriter, r *http.Request) bool {
	m.mu.Lock()
	revoked := m.revoked
	tok := m.issuedToken
	m.mu.Unlock()
	if revoked || strings.TrimSpace(r.Header.Get("Authorization")) != "Bearer "+tok {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized","message":"session revoked"}`))
		return false
	}
	return true
}

func (m *mockRelayPeer) handleInspect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	m.mu.Lock()
	valid := req.Code == m.validCode
	noteCount := 0
	for _, op := range m.ops {
		if op.EntityType == db.SyncEntityNote && op.OpType == db.SyncOpUpsert {
			noteCount++
		}
	}
	label := m.remoteLabel
	m.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"valid":                   valid,
		"expires_in_seconds":      180,
		"remote_note_count":       noteCount,
		"remote_folder_count":     0,
		"remote_database_count":   0,
		"remote_whiteboard_count": 0,
		"remote_entity_count":     noteCount,
		"remote_label":            label,
	})
}

func (m *mockRelayPeer) handleExchange(w http.ResponseWriter, r *http.Request) {
	m.exchangeCalls.Add(1)
	var req struct {
		Code       string `json:"code"`
		DeviceID   string `json:"device_id"`
		DeviceName string `json:"device_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	m.mu.Lock()
	ok := req.Code == m.validCode
	tok := m.issuedToken
	m.mu.Unlock()
	if !ok {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_code","message":"invalid pairing code"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"token":     tok,
		"device_id": req.DeviceID,
	})
}

func (m *mockRelayPeer) handlePull(w http.ResponseWriter, r *http.Request) {
	if !m.checkAuth(w, r) {
		return
	}
	since := 0
	_, _ = fmt.Sscanf(r.URL.Query().Get("since"), "%d", &since)
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		_, _ = fmt.Sscanf(raw, "%d", &limit)
	}
	if limit <= 0 {
		limit = 200
	}

	m.mu.Lock()
	start := since
	if start < 0 {
		start = 0
	}
	if start > len(m.ops) {
		start = len(m.ops)
	}
	end := start + limit
	hasMore := false
	if end < len(m.ops) {
		hasMore = true
	} else {
		end = len(m.ops)
	}
	slice := append([]OpRecord(nil), m.ops[start:end]...)
	nextCursor := int64(end)
	m.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ops":         slice,
		"next_cursor": nextCursor,
		"has_more":    hasMore,
	})
}

func (m *mockRelayPeer) handlePush(w http.ResponseWriter, r *http.Request) {
	if !m.checkAuth(w, r) {
		return
	}
	var req struct {
		DeviceID string     `json:"device_id"`
		Ops      []OpRecord `json:"ops"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	m.mu.Lock()
	m.ops = append(m.ops, req.Ops...)
	m.pushedOps = append(m.pushedOps, req.Ops...)
	cursor := int64(len(m.ops))
	m.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":      true,
		"applied": len(req.Ops),
		"cursor":  cursor,
	})
}

func (m *mockRelayPeer) handleBlobsMissing(w http.ResponseWriter, r *http.Request) {
	if !m.checkAuth(w, r) {
		return
	}
	var req struct {
		Hashes []string `json:"hashes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	m.mu.Lock()
	var missing []string
	for _, h := range req.Hashes {
		sha := strings.ToLower(strings.TrimSpace(h))
		if _, ok := m.blobs[sha]; !ok {
			missing = append(missing, sha)
		}
	}
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"missing": missing})
}

func (m *mockRelayPeer) handleBlobUpload(w http.ResponseWriter, r *http.Request) {
	if !m.checkAuth(w, r) {
		return
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])

	m.mu.Lock()
	m.blobs[sha] = mockRelayBlob{
		Data:     data,
		MimeType: r.Header.Get("Content-Type"),
		Width:    r.URL.Query().Get("width"),
		Height:   r.URL.Query().Get("height"),
	}
	m.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"sha256":     sha,
		"size_bytes": len(data),
		"mime_type":  r.Header.Get("Content-Type"),
	})
}

func (m *mockRelayPeer) handleBlobDownload(w http.ResponseWriter, r *http.Request) {
	if !m.checkAuth(w, r) {
		return
	}
	sha := strings.ToLower(strings.TrimSpace(r.PathValue("sha256")))
	m.mu.Lock()
	b, ok := m.blobs[sha]
	m.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if b.MimeType != "" {
		w.Header().Set("Content-Type", b.MimeType)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b.Data)
}

func (m *mockRelayPeer) handleRevoke(w http.ResponseWriter, r *http.Request) {
	if !m.checkAuth(w, r) {
		return
	}
	m.revokeCalls.Add(1)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func (m *mockRelayPeer) handleEvents(w http.ResponseWriter, r *http.Request) {
	if !m.checkAuth(w, r) {
		return
	}
	m.sseConnectCount.Add(1)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	if flusher != nil {
		flusher.Flush()
	}

	ch := make(chan string, 8)
	m.mu.Lock()
	m.sseClients[ch] = struct{}{}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.sseClients, ch)
		m.mu.Unlock()
	}()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg, open := <-ch:
			if !open {
				return
			}
			_, _ = fmt.Fprintf(w, "event: change\ndata: %s\n\n", msg)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

func (m *mockRelayPeer) addRemoteOp(op OpRecord) {
	m.mu.Lock()
	m.ops = append(m.ops, op)
	m.mu.Unlock()
}

func (m *mockRelayPeer) addRemoteBlob(data []byte, mimeType string) string {
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	m.mu.Lock()
	m.blobs[sha] = mockRelayBlob{Data: data, MimeType: mimeType}
	m.mu.Unlock()
	return sha
}

func (m *mockRelayPeer) broadcastSSE(payload string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for ch := range m.sseClients {
		select {
		case ch <- payload:
		default:
		}
	}
}

func newTestRelayStack(t *testing.T) (*db.SQLStore, *noteops.Service, *blob.Service, string) {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ls, err := local.New(dataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	blobSvc := blob.NewService(store, ls, 10<<20, filepath.Join(dataDir, "thumbs"), 16)
	broker := events.NewBroker()
	ops := noteops.NewService(store, broker)
	ops.SetDataDir(dataDir)
	ops.SetBlobService(blobSvc)
	if err := ops.EnsureSystemSpaces(ctx); err != nil {
		t.Fatalf("EnsureSystemSpaces: %v", err)
	}
	return store, ops, blobSvc, dataDir
}

func mustMarshalRaw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return b
}

func TestRelayInspectLocalUserData(t *testing.T) {
	ctx := context.Background()
	store, ops, blobSvc, dataDir := newTestRelayStack(t)

	rm, err := NewRelayManager(RelayOptions{
		Store:       store,
		DataDir:     dataDir,
		DeviceID:    "dev_inspect",
		NoteOps:     ops,
		BlobService: blobSvc,
	})
	if err != nil {
		t.Fatalf("NewRelayManager: %v", err)
	}
	defer rm.Close()

	// Fresh workspace with built-in system spaces only -> no user data, not demo-only.
	sum, err := rm.InspectLocalUserData(ctx)
	if err != nil {
		t.Fatalf("InspectLocalUserData: %v", err)
	}
	if sum.HasLocalUserData || sum.HasDemoOnly || sum.UserEntityCount != 0 {
		t.Fatalf("expected empty user data summary, got %+v", sum)
	}

	// Insert untouched starter demo note (UpdatedAt == CreatedAt) -> HasDemoOnly=true, HasLocalUserData=false.
	now := time.Now().UnixMilli()
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNote(ctx, model.Note{
			ID:        noteops.DemoNoteWelcomeID,
			Title:     "Welcome to Mote",
			CreatedAt: now,
			UpdatedAt: now,
		})
	}); err != nil {
		t.Fatalf("insert demo note: %v", err)
	}
	sum, err = rm.InspectLocalUserData(ctx)
	if err != nil {
		t.Fatalf("InspectLocalUserData demo: %v", err)
	}
	if sum.HasLocalUserData || !sum.HasDemoOnly {
		t.Fatalf("expected HasDemoOnly=true, HasLocalUserData=false, got %+v", sum)
	}

	// Edit starter demo note (UpdatedAt > CreatedAt) -> counts as user data!
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNote(ctx, model.Note{
			ID:        noteops.DemoNoteWelcomeID,
			Title:     "Welcome (Edited)",
			CreatedAt: now,
			UpdatedAt: now + 5000,
		})
	}); err != nil {
		t.Fatalf("update demo note: %v", err)
	}
	sum, err = rm.InspectLocalUserData(ctx)
	if err != nil {
		t.Fatalf("InspectLocalUserData edited demo: %v", err)
	}
	if !sum.HasLocalUserData || sum.UserNoteCount != 1 || sum.HasDemoOnly {
		t.Fatalf("expected edited demo note to count as user data, got %+v", sum)
	}

	// Add user folder + user database + user whiteboard + soft-deleted user note.
	delAt := now
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertFolder(ctx, model.Folder{ID: model.NewUUIDv7(), Name: "Work", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.UpsertDatabase(ctx, model.Database{ID: model.NewUUIDv7(), Name: "Tasks", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.UpsertWhiteboard(ctx, model.Whiteboard{ID: model.NewUUIDv7(), Title: "Board", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		return tx.UpsertNote(ctx, model.Note{ID: model.NewUUIDv7(), Title: "Trashed", CreatedAt: now, UpdatedAt: now, DeletedAt: &delAt})
	}); err != nil {
		t.Fatalf("insert user entities: %v", err)
	}
	sum, err = rm.InspectLocalUserData(ctx)
	if err != nil {
		t.Fatalf("InspectLocalUserData full: %v", err)
	}
	if sum.UserNoteCount != 1 || sum.UserFolderCount != 1 || sum.UserDatabaseCount != 1 || sum.UserWhiteboardCount != 1 || sum.UserEntityCount != 4 {
		t.Fatalf("unexpected summary counts: %+v", sum)
	}
}

func TestRelayPreparePairAndMergeBidirectionalWithBlobs(t *testing.T) {
	ctx := context.Background()
	peer := newMockRelayPeer(t)
	store, ops, blobSvc, dataDir := newTestRelayStack(t)

	// Prepare local user data BEFORE connecting: a user note with an uploaded local blob,
	// plus an untouched starter demo note (which must NOT be pushed to remote during merge).
	w, h := 640, 480
	localBlobBytes := []byte("local-image-binary-payload-001")
	uploaded, err := blobSvc.Upload(ctx, "image/png", bytes.NewReader(localBlobBytes), &w, &h)
	if err != nil {
		t.Fatalf("Upload local blob: %v", err)
	}
	localNoteID := model.NewUUIDv7()
	now := time.Now().UnixMilli()
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertNote(ctx, model.Note{
			ID:            localNoteID,
			Title:         "Local Existing Note",
			CoverBlobHash: uploaded.SHA256,
			ContentJSON:   json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Local prose"}]}]}`),
			PlainText:     "Local prose",
			CreatedAt:     now,
			UpdatedAt:     now,
		}); err != nil {
			return err
		}
		return tx.UpsertNote(ctx, model.Note{
			ID:        noteops.DemoNoteWelcomeID,
			Title:     "Untouched Starter Demo",
			CreatedAt: now,
			UpdatedAt: now,
		})
	}); err != nil {
		t.Fatalf("seed local notes: %v", err)
	}

	// Seed remote peer with a remote note + remote blob.
	remoteBlobBytes := []byte("remote-peer-attachment-payload-999")
	remoteBlobSHA := peer.addRemoteBlob(remoteBlobBytes, "image/png")
	remoteNoteID := model.NewUUIDv7()
	peer.addRemoteOp(OpRecord{
		HLC:        "1796050000001-0000-dev_remote",
		DeviceID:   "dev_remote",
		EntityType: db.SyncEntityBlob,
		EntityID:   remoteBlobSHA,
		OpType:     db.SyncOpUpsert,
		Payload: mustMarshalRaw(t, model.Blob{
			SHA256:    remoteBlobSHA,
			ObjectKey: remoteBlobSHA,
			SizeBytes: int64(len(remoteBlobBytes)),
			MimeType:  "image/png",
			CreatedAt: now,
		}),
	})
	peer.addRemoteOp(OpRecord{
		HLC:        "1796050000002-0000-dev_remote",
		DeviceID:   "dev_remote",
		EntityType: db.SyncEntityNote,
		EntityID:   remoteNoteID,
		OpType:     db.SyncOpUpsert,
		Payload: mustMarshalRaw(t, model.Note{
			ID:            remoteNoteID,
			Title:         "Remote Peer Note",
			CoverBlobHash: remoteBlobSHA,
			ContentJSON:   json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hello from peer"}]}]}`),
			PlainText:     "Hello from peer",
			CreatedAt:     now,
			UpdatedAt:     now,
		}),
	})

	rm, err := NewRelayManager(RelayOptions{
		Store:         store,
		DataDir:       dataDir,
		DeviceID:      "dev_local_merge",
		NoteOps:       ops,
		BlobService:   blobSvc,
		DebounceDelay: 50 * time.Millisecond,
		PollInterval:  10 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewRelayManager: %v", err)
	}
	defer rm.Close()

	// 1. PreparePair combines remote counts and local user data summary.
	preview, err := rm.PreparePair(ctx, peer.server.URL, peer.validCode)
	if err != nil {
		t.Fatalf("PreparePair: %v", err)
	}
	if !preview.Valid || preview.RemoteNoteCount != 1 || !preview.HasLocalUserData || preview.Local.UserNoteCount != 1 || preview.RecommendedMode != "merge" {
		t.Fatalf("unexpected PreparePair preview: %+v", preview)
	}

	// 2. ConnectWithCode in merge mode pushes local user note + blob and pulls remote note + blob.
	res, err := rm.ConnectWithCode(ctx, peer.server.URL, peer.validCode, "merge")
	if err != nil {
		t.Fatalf("ConnectWithCode merge: %v", err)
	}
	if !res.Status.Enabled || res.Status.State != StateIdle || res.BackupPath != "" {
		t.Fatalf("unexpected connect result: %+v", res)
	}
	if res.Report == nil || res.Report.PulledOps < 2 || res.Report.PushedOps < 2 || res.Report.BlobsPulled != 1 || res.Report.BlobsPushed != 1 {
		t.Fatalf("expected bidirectional ops & blobs in report, got %+v", res.Report)
	}

	// Verify status JSON never leaks the token.
	statusJSON, _ := json.Marshal(rm.Status())
	if strings.Contains(string(statusJSON), peer.issuedToken) {
		t.Fatalf("RelayStatus leaked token: %s", statusJSON)
	}

	// Verify remote note & verified remote blob file arrived locally with zero outbox side effects.
	pulledNote, err := store.GetNote(ctx, remoteNoteID)
	if err != nil || pulledNote == nil || pulledNote.Title != "Remote Peer Note" {
		t.Fatalf("expected remote note locally, got %+v err=%v", pulledNote, err)
	}
	remoteBlobDisk, _ := localBlobPath(dataDir, remoteBlobSHA)
	gotRemoteBytes, err := os.ReadFile(remoteBlobDisk)
	if err != nil || !bytes.Equal(gotRemoteBytes, remoteBlobBytes) {
		t.Fatalf("expected downloaded remote blob matching bytes, err=%v", err)
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(remoteBlobDisk); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("downloaded blob perm = %o, want 0600 (err=%v)", st.Mode().Perm(), err)
		}
	}
	if outboxCnt, _ := store.CountSyncOutbox(ctx); outboxCnt != 0 {
		t.Fatalf("expected 0 pending outbox rows after merge sync, got %d", outboxCnt)
	}

	// Verify local user note & local blob uploaded to remote peer, and untouched demo note was NOT pushed!
	peer.mu.Lock()
	pushedLocalNote := false
	pushedDemoNote := false
	for _, op := range peer.pushedOps {
		if op.EntityType == db.SyncEntityNote && op.EntityID == localNoteID {
			pushedLocalNote = true
		}
		if op.EntityType == db.SyncEntityNote && op.EntityID == noteops.DemoNoteWelcomeID {
			pushedDemoNote = true
		}
	}
	remoteUploadedBlob, hasLocalBlob := peer.blobs[uploaded.SHA256]
	peer.mu.Unlock()

	if !pushedLocalNote {
		t.Fatalf("expected pre-existing local user note %s to be pushed to remote", localNoteID)
	}
	if pushedDemoNote {
		t.Fatalf("untouched starter demo note must NOT be pushed to remote during merge")
	}
	if !hasLocalBlob || !bytes.Equal(remoteUploadedBlob.Data, localBlobBytes) || remoteUploadedBlob.Width != "640" || remoteUploadedBlob.Height != "480" {
		t.Fatalf("expected local blob uploaded with width/height, got exists=%v blob=%+v", hasLocalBlob, remoteUploadedBlob)
	}
}

func TestRelayReplaceModeBackupZeroTombstonesAndFailClosed(t *testing.T) {
	ctx := context.Background()
	peer := newMockRelayPeer(t)
	store, ops, blobSvc, dataDir := newTestRelayStack(t)

	now := time.Now().UnixMilli()
	localNoteID := model.NewUUIDv7()
	if err := store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNote(ctx, model.Note{
			ID:          localNoteID,
			Title:       "Important Local Note",
			ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Keep safe in zip"}]}]}`),
			PlainText:   "Keep safe in zip",
			CreatedAt:   now,
			UpdatedAt:   now,
		})
	}); err != nil {
		t.Fatalf("insert local note: %v", err)
	}

	// 1. Fail-closed check: if backup fails, local rows remain intact and pairing code is NOT exchanged!
	rmFail, err := NewRelayManager(RelayOptions{
		Store:    store,
		DataDir:  dataDir,
		DeviceID: "dev_replace_fail",
		BackupFn: func(context.Context, io.Writer) error {
			return errors.New("disk full simulated")
		},
	})
	if err != nil {
		t.Fatalf("NewRelayManager fail: %v", err)
	}
	if _, err := rmFail.ConnectWithCode(ctx, peer.server.URL, peer.validCode, "replace"); err == nil {
		t.Fatalf("expected error when pre-relay backup fails")
	}
	rmFail.Close()
	if peer.exchangeCalls.Load() != 0 {
		t.Fatalf("pairing code must NOT be consumed when backup fails closed; exchangeCalls=%d", peer.exchangeCalls.Load())
	}
	if n, _ := store.GetNote(ctx, localNoteID); n == nil {
		t.Fatalf("local note must remain intact after failed backup")
	}

	// 2. Successful replace mode: creates valid .zip backup (0600), wipes local user rows, emits 0 tombstones, preserves built-ins, pulls remote!
	remoteNoteID := model.NewUUIDv7()
	peer.addRemoteOp(OpRecord{
		HLC:        "1796050000100-0000-dev_remote",
		DeviceID:   "dev_remote",
		EntityType: db.SyncEntityNote,
		EntityID:   remoteNoteID,
		OpType:     db.SyncOpUpsert,
		Payload: mustMarshalRaw(t, model.Note{
			ID:          remoteNoteID,
			Title:       "Authoritative Remote Note",
			ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Remote body"}]}]}`),
			PlainText:   "Remote body",
			CreatedAt:   now,
			UpdatedAt:   now,
		}),
	})

	rm, err := NewRelayManager(RelayOptions{
		Store:       store,
		DataDir:     dataDir,
		DeviceID:    "dev_replace_ok",
		NoteOps:     ops,
		BlobService: blobSvc,
	})
	if err != nil {
		t.Fatalf("NewRelayManager: %v", err)
	}
	defer rm.Close()

	// Safety guard: replace_clean must reject when local user data exists.
	if _, err := rm.ConnectWithCode(ctx, peer.server.URL, peer.validCode, "replace_clean"); !errors.Is(err, ErrInvalidRelayInput) {
		t.Fatalf("expected ErrInvalidRelayInput for replace_clean with user data, got %v", err)
	}

	res, err := rm.ConnectWithCode(ctx, peer.server.URL, peer.validCode, "replace")
	if err != nil {
		t.Fatalf("ConnectWithCode replace: %v", err)
	}
	if res.BackupPath == "" || !strings.Contains(res.BackupPath, filepath.Join("backups", "pre-relay-")) || !strings.HasSuffix(res.BackupPath, ".zip") {
		t.Fatalf("unexpected backup path: %q", res.BackupPath)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(res.BackupPath)
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("backup zip perm = %o, want 0600 (err=%v)", st.Mode().Perm(), err)
		}
	}

	// Verify backup zip is valid and contains the wiped local note.
	zr, err := zip.OpenReader(res.BackupPath)
	if err != nil {
		t.Fatalf("open backup zip: %v", err)
	}
	foundBackedUp := false
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			continue
		}
		content, _ := io.ReadAll(rc)
		_ = rc.Close()
		if strings.Contains(string(content), "Keep safe in zip") {
			foundBackedUp = true
			break
		}
	}
	_ = zr.Close()
	if !foundBackedUp {
		t.Fatalf("expected backup zip %s to contain wiped local note content", res.BackupPath)
	}

	// Local user note is gone, remote note is present, built-in Inbox folder preserved!
	if n, _ := store.GetNote(ctx, localNoteID); n != nil {
		t.Fatalf("expected local user note wiped in replace mode, got %+v", n)
	}
	if n, _ := store.GetNote(ctx, remoteNoteID); n == nil || n.Title != "Authoritative Remote Note" {
		t.Fatalf("expected remote note after replace sync, got %+v", n)
	}
	if inbox, _ := store.GetFolder(ctx, model.SysFolderInboxID); inbox == nil {
		t.Fatalf("expected built-in Inbox folder preserved after replace wipe")
	}

	// ZERO tombstones emitted locally or pushed remotely!
	if tombs, _ := store.ListAllSyncTombstones(ctx); len(tombs) != 0 {
		t.Fatalf("expected 0 local tombstones after replace mode, got %+v", tombs)
	}
	peer.mu.Lock()
	for _, op := range peer.pushedOps {
		if op.OpType == db.SyncOpTombstone {
			t.Fatalf("replace mode must NEVER push tombstones, saw %+v", op)
		}
	}
	peer.mu.Unlock()
}

func TestRelaySSELiveWakeup401RevokeAndDisconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	peer := newMockRelayPeer(t)
	store, ops, blobSvc, dataDir := newTestRelayStack(t)

	appliedCh := make(chan RelayReport, 4)
	rm, err := NewRelayManager(RelayOptions{
		Store:         store,
		DataDir:       dataDir,
		DeviceID:      "dev_sse_live",
		NoteOps:       ops,
		BlobService:   blobSvc,
		DebounceDelay: 50 * time.Millisecond,
		PollInterval:  10 * time.Second,
		OnRemoteApplied: func(rep RelayReport) {
			appliedCh <- rep
		},
	})
	if err != nil {
		t.Fatalf("NewRelayManager: %v", err)
	}
	defer rm.Close()
	rm.Start(ctx)

	if _, err := rm.ConnectWithCode(ctx, peer.server.URL, peer.validCode, "merge"); err != nil {
		t.Fatalf("ConnectWithCode: %v", err)
	}

	// Wait for SSE client to attach.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && peer.sseConnectCount.Load() == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if peer.sseConnectCount.Load() == 0 {
		t.Fatalf("expected SSE listener to connect to /api/v1/events")
	}

	// Append a new remote op and emit SSE wakeup -> local DB should pull immediately!
	liveNoteID := model.NewUUIDv7()
	now := time.Now().UnixMilli()
	peer.addRemoteOp(OpRecord{
		HLC:        "1796050000555-0000-dev_other",
		DeviceID:   "dev_other",
		EntityType: db.SyncEntityNote,
		EntityID:   liveNoteID,
		OpType:     db.SyncOpUpsert,
		Payload: mustMarshalRaw(t, model.Note{
			ID:        liveNoteID,
			Title:     "Live SSE Note",
			CreatedAt: now,
			UpdatedAt: now,
		}),
	})
	peer.broadcastSSE(`{"entity":"note","id":"` + liveNoteID + `","action":"upsert","device_id":"dev_other"}`)

	select {
	case rep := <-appliedCh:
		if rep.PulledOps == 0 {
			t.Fatalf("expected pulled ops > 0 on SSE wakeup, got %+v", rep)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for SSE live wakeup to pull remote note")
	}

	if n, _ := store.GetNote(ctx, liveNoteID); n == nil || n.Title != "Live SSE Note" {
		t.Fatalf("expected live SSE note in SQLite, got %+v", n)
	}

	// Revoke token on remote (HTTP 401): SyncNow must record AuthRevoked + clear LastError message,
	// stop SSE reconnect loop, and preserve all local notes!
	peer.mu.Lock()
	peer.revoked = true
	peer.mu.Unlock()

	if _, err := rm.SyncNow(ctx); !errors.Is(err, ErrRelayUnauthorized) {
		t.Fatalf("expected ErrRelayUnauthorized on 401, got %v", err)
	}
	st := rm.Status()
	if !st.AuthRevoked || st.State != StateError || st.LastError != ErrRelayUnauthorized.Error() {
		t.Fatalf("unexpected status after 401 revoke: %+v", st)
	}
	if n, _ := store.GetNote(ctx, liveNoteID); n == nil {
		t.Fatalf("401 revoke must leave local notes untouched")
	}

	// Re-enable auth briefly and test Disconnect calls /api/v1/relay/revoke, removes relay.json,
	// disables sync capture, and leaves local notes intact.
	peer.mu.Lock()
	peer.revoked = false
	peer.mu.Unlock()

	if err := rm.Disconnect(ctx); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if peer.revokeCalls.Load() != 1 {
		t.Fatalf("expected 1 revoke call on Disconnect, got %d", peer.revokeCalls.Load())
	}
	if rm.Enabled() || rm.Status().State != StateDisabled {
		t.Fatalf("expected disabled status after Disconnect, got %+v", rm.Status())
	}
	if _, err := os.Stat(config.RelayConfigPath(dataDir)); !os.IsNotExist(err) {
		t.Fatalf("expected relay.json removed on Disconnect, stat err=%v", err)
	}
	if store.SyncCaptureEnabled() {
		t.Fatalf("expected sync capture disabled after Disconnect when folder sync is inactive")
	}
	if n, _ := store.GetNote(ctx, liveNoteID); n == nil {
		t.Fatalf("Disconnect must keep all local data untouched")
	}
}

func TestRelayFolderSyncMutualExclusionAndStartupHydration(t *testing.T) {
	ctx := context.Background()
	peer := newMockRelayPeer(t)
	store, ops, blobSvc, dataDir := newTestRelayStack(t)

	// Configure active folder sync first.
	syncDir := filepath.Join(t.TempDir(), "folder-sync")
	syncMgr, err := New(Options{
		Store:     store,
		DataDir:   dataDir,
		DeviceID:  "dev_mutex_test",
		KDFParams: &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1},
	})
	if err != nil {
		t.Fatalf("syncfolder.New: %v", err)
	}
	defer syncMgr.Close()

	if _, err := syncMgr.ReconfigureWithCredential(ctx, syncDir, PassphraseCredential("test-passphrase-1234")); err != nil {
		t.Fatalf("enable folder sync: %v", err)
	}
	if !syncMgr.Enabled() {
		t.Fatalf("expected folder sync enabled")
	}

	rm, err := NewRelayManager(RelayOptions{
		Store:       store,
		DataDir:     dataDir,
		DeviceID:    "dev_mutex_test",
		SyncManager: syncMgr,
		NoteOps:     ops,
		BlobService: blobSvc,
	})
	if err != nil {
		t.Fatalf("NewRelayManager: %v", err)
	}
	defer rm.Close()

	// PreparePair reports folder_sync_active = true.
	preview, err := rm.PreparePair(ctx, peer.server.URL, peer.validCode)
	if err != nil || !preview.FolderSyncActive {
		t.Fatalf("expected FolderSyncActive=true, got preview=%+v err=%v", preview, err)
	}

	// Connecting relay automatically disables folder sync cleanly.
	if _, err := rm.ConnectWithToken(ctx, peer.server.URL, peer.issuedToken, "merge"); err != nil {
		t.Fatalf("ConnectWithToken: %v", err)
	}
	if syncMgr.Enabled() {
		t.Fatalf("expected folder sync automatically disabled when relay connects")
	}
	if !rm.Enabled() || !store.SyncCaptureEnabled() {
		t.Fatalf("expected relay enabled and sync capture active")
	}

	// Simulate restart: open folder sync manager first (which disables capture because folder sync is off),
	// THEN construct a fresh RelayManager which must hydrate relay.json and re-enable sync capture!
	rm.Close()
	syncMgr.Close()

	syncMgr2, err := OpenForDataDirWithOptions(store, dataDir, Options{})
	if err != nil {
		t.Fatalf("OpenForDataDirWithOptions restart: %v", err)
	}
	defer syncMgr2.Close()
	if store.SyncCaptureEnabled() {
		t.Fatalf("expected folder sync open to leave capture disabled before relay hydration")
	}

	rm2, err := NewRelayManager(RelayOptions{
		Store:       store,
		DataDir:     dataDir,
		SyncManager: syncMgr2,
		NoteOps:     ops,
		BlobService: blobSvc,
	})
	if err != nil {
		t.Fatalf("NewRelayManager restart: %v", err)
	}
	defer rm2.Close()

	if !rm2.Enabled() || rm2.Status().Endpoint != peer.server.URL {
		t.Fatalf("expected hydrated RelayManager after restart, got %+v", rm2.Status())
	}
	if !store.SyncCaptureEnabled() {
		t.Fatalf("expected hydrated RelayManager to re-enable sync capture after restart")
	}
}

func TestRelayDeferredDependencyOrdering(t *testing.T) {
	ctx := context.Background()
	peer := newMockRelayPeer(t)
	store, ops, blobSvc, dataDir := newTestRelayStack(t)

	now := time.Now().UnixMilli()
	noteID := model.NewUUIDv7()
	threadID := model.NewUUIDv7()
	msgID := model.NewUUIDv7()

	// Push comment_message BEFORE its parent comment_thread in the same pull batch!
	peer.addRemoteOp(OpRecord{
		HLC:        "1796050000010-0000-dev_remote",
		DeviceID:   "dev_remote",
		EntityType: db.SyncEntityCommentMessage,
		EntityID:   msgID,
		OpType:     db.SyncOpUpsert,
		Payload: mustMarshalRaw(t, model.CommentMessage{
			ID:        msgID,
			ThreadID:  threadID,
			Author:    "Peer",
			Body:      "Out-of-order reply",
			CreatedAt: now,
			UpdatedAt: now,
		}),
	})
	peer.addRemoteOp(OpRecord{
		HLC:        "1796050000011-0000-dev_remote",
		DeviceID:   "dev_remote",
		EntityType: db.SyncEntityCommentThread,
		EntityID:   threadID,
		OpType:     db.SyncOpUpsert,
		Payload: mustMarshalRaw(t, model.CommentThread{
			ID:        threadID,
			NoteID:    noteID,
			Scope:     "page",
			CreatedAt: now,
			UpdatedAt: now,
		}),
	})
	peer.addRemoteOp(OpRecord{
		HLC:        "1796050000012-0000-dev_remote",
		DeviceID:   "dev_remote",
		EntityType: db.SyncEntityNote,
		EntityID:   noteID,
		OpType:     db.SyncOpUpsert,
		Payload: mustMarshalRaw(t, model.Note{
			ID:        noteID,
			Title:     "Commented Note",
			CreatedAt: now,
			UpdatedAt: now,
		}),
	})

	rm, err := NewRelayManager(RelayOptions{
		Store:       store,
		DataDir:     dataDir,
		DeviceID:    "dev_deferred",
		NoteOps:     ops,
		BlobService: blobSvc,
	})
	if err != nil {
		t.Fatalf("NewRelayManager: %v", err)
	}
	defer rm.Close()

	if _, err := rm.ConnectWithToken(ctx, peer.server.URL, peer.issuedToken, "merge"); err != nil {
		t.Fatalf("ConnectWithToken deferred batch: %v", err)
	}
	if msg, err := store.GetCommentMessage(ctx, msgID); err != nil || msg == nil || msg.Body != "Out-of-order reply" {
		t.Fatalf("expected deferred comment message applied cleanly, got %+v err=%v", msg, err)
	}
}

func TestRelaySSEIdleWatchdogReconnectAndRecoveryRestart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	peer := newMockRelayPeer(t)
	store, ops, blobSvc, dataDir := newTestRelayStack(t)

	appliedCh := make(chan RelayReport, 4)
	rm, err := NewRelayManager(RelayOptions{
		Store:          store,
		DataDir:        dataDir,
		DeviceID:       "dev_sse_watchdog",
		NoteOps:        ops,
		BlobService:    blobSvc,
		DebounceDelay:  30 * time.Millisecond,
		PollInterval:   30 * time.Second,
		SSEIdleTimeout: 150 * time.Millisecond,
		OnRemoteApplied: func(rep RelayReport) {
			appliedCh <- rep
		},
	})
	if err != nil {
		t.Fatalf("NewRelayManager: %v", err)
	}
	defer rm.Close()
	rm.Start(ctx)

	if _, err := rm.ConnectWithCode(ctx, peer.server.URL, peer.validCode, "merge"); err != nil {
		t.Fatalf("ConnectWithCode: %v", err)
	}

	// Wait for initial SSE connection and let any post-connect debounce settle.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && peer.sseConnectCount.Load() < 1 {
		time.Sleep(15 * time.Millisecond)
	}
	if peer.sseConnectCount.Load() < 1 {
		t.Fatalf("expected initial SSE connection")
	}
	time.Sleep(100 * time.Millisecond)
	for {
		select {
		case <-appliedCh:
		default:
			goto drained
		}
	}
drained:
	connectsBefore := peer.sseConnectCount.Load()

	// Enqueue a remote note WITHOUT sending SSE events; the 150ms idle watchdog must abort the
	// silent/half-open stream, reconnect, and trigger an automatic catch-up pull!
	missedID := model.NewUUIDv7()
	now := time.Now().UnixMilli()
	peer.addRemoteOp(OpRecord{
		HLC:        "1796050000888-0000-dev_other",
		DeviceID:   "dev_other",
		EntityType: db.SyncEntityNote,
		EntityID:   missedID,
		OpType:     db.SyncOpUpsert,
		Payload: mustMarshalRaw(t, model.Note{
			ID:        missedID,
			Title:     "Recovered After Idle SSE Reconnect",
			CreatedAt: now,
			UpdatedAt: now,
		}),
	})

	select {
	case rep := <-appliedCh:
		if rep.PulledOps == 0 {
			t.Fatalf("expected catch-up pull on SSE reconnect, got %+v", rep)
		}
	case <-time.After(4 * time.Second):
		t.Fatalf("timed out waiting for SSE idle watchdog reconnect + catch-up pull (sseConnects=%d)", peer.sseConnectCount.Load())
	}
	if peer.sseConnectCount.Load() <= connectsBefore {
		t.Fatalf("expected SSE to reconnect after idle timeout, got connects=%d (before=%d)", peer.sseConnectCount.Load(), connectsBefore)
	}
	if n, _ := store.GetNote(ctx, missedID); n == nil || n.Title != "Recovered After Idle SSE Reconnect" {
		t.Fatalf("expected missed note recovered after SSE reconnect, got %+v", n)
	}

	// Simulate transient 401 -> background session cancels -> auth recovers -> SyncNow must restart background SSE session!
	peer.mu.Lock()
	peer.revoked = true
	peer.mu.Unlock()
	if _, err := rm.SyncNow(ctx); !errors.Is(err, ErrRelayUnauthorized) {
		t.Fatalf("expected ErrRelayUnauthorized, got %v", err)
	}

	beforeConnects := peer.sseConnectCount.Load()
	peer.mu.Lock()
	peer.revoked = false
	peer.mu.Unlock()
	if _, err := rm.SyncNow(ctx); err != nil {
		t.Fatalf("recovery SyncNow failed: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && peer.sseConnectCount.Load() <= beforeConnects {
		time.Sleep(15 * time.Millisecond)
	}
	if peer.sseConnectCount.Load() <= beforeConnects {
		t.Fatalf("expected background SSE session to restart after SyncNow recovery (before=%d, after=%d)", beforeConnects, peer.sseConnectCount.Load())
	}
}
