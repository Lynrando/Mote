package syncfolder

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/mcp"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

type e2eeDevice struct {
	dataDir string
	store   *db.SQLStore
	blobSvc *blob.Service
	ops     *noteops.Service
	mgr     *Manager
}

func newE2EEDevice(t *testing.T, devID, syncDir, passphrase string, kdf *Argon2Params, snapThresh int) *e2eeDevice {
	t.Helper()
	ctx := context.Background()
	dataDir := filepath.Join(t.TempDir(), devID)
	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open(%s): %v", devID, err)
	}
	blobStore, err := local.New(dataDir)
	if err != nil {
		_ = store.Close()
		t.Fatalf("local.New(%s): %v", devID, err)
	}
	blobSvc := blob.NewService(store, blobStore, 20<<20, filepath.Join(dataDir, "thumbs"), 32)
	ops := noteops.NewService(store, events.NewBroker())

	mgr, err := New(Options{
		Store:             store,
		DataDir:           dataDir,
		SyncDir:           syncDir,
		DeviceID:          devID,
		Passphrase:        passphrase,
		KDFParams:         kdf,
		SnapshotThreshold: snapThresh,
	})
	if err != nil {
		_ = store.Close()
		t.Fatalf("syncfolder.New(%s): %v", devID, err)
	}
	t.Cleanup(func() {
		mgr.Close()
		_ = store.Close()
	})
	return &e2eeDevice{
		dataDir: dataDir,
		store:   store,
		blobSvc: blobSvc,
		ops:     ops,
		mgr:     mgr,
	}
}

func TestE2EEProductionArgon2ZeroPlaintextAuditAndRecoveryUnlock(t *testing.T) {
	ctx := context.Background()
	syncDir := filepath.Join(t.TempDir(), "GDrive-Encrypted")

	// Use REAL DefaultArgon2Params (64 MiB, t=3, p=4) to verify production crypto path end-to-end.
	devA := newE2EEDevice(t, "dev_prod_a", "", "", nil, 1)

	secretTitle := "ULTRA_SECRET_TITLE_99182"
	secretBody := "CONFIDENTIAL_PAYLOAD_ALPHA_BRAVO_CHARLIE_7741"
	secretFolder := "TOP_SECRET_FOLDER_X9"

	folder, err := devA.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: secretFolder})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	note, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    secretTitle,
		Content:  secretBody,
		FolderID: &folder.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	pngHeaderPayload := append([]byte("\x89PNG\r\n\x1a\nFAKE_PNG_SECRET_IMAGE_BYTES_"), bytes.Repeat([]byte("Z"), 4096)...)
	upBlob, err := devA.blobSvc.Upload(ctx, "image/png", bytes.NewReader(pngHeaderPayload), nil, nil)
	if err != nil {
		t.Fatalf("blob Upload: %v", err)
	}

	// Empty passphrase must be rejected before creating manifest.json.
	if _, err := devA.mgr.ReconfigureWithCredential(ctx, syncDir, PassphraseCredential("")); !errors.Is(err, ErrPassphraseRequired) {
		t.Fatalf("expected ErrPassphraseRequired on empty passphrase, got %v", err)
	}
	if _, err := devA.mgr.ReconfigureWithCredential(ctx, syncDir, PassphraseCredential("short")); !errors.Is(err, ErrPassphraseTooShort) {
		t.Fatalf("expected ErrPassphraseTooShort on short passphrase, got %v", err)
	}

	// Initialize encrypted sync folder with strong passphrase -> returns one-time Recovery Key.
	passphrase := "correct-horse-battery-staple-2026"
	repA, err := devA.mgr.ReconfigureWithCredential(ctx, syncDir, PassphraseCredential(passphrase))
	if err != nil {
		t.Fatalf("ReconfigureWithCredential: %v", err)
	}
	if !strings.HasPrefix(repA.RecoveryKey, "MOTE-") || len(strings.Split(repA.RecoveryKey, "-")) != 9 {
		t.Fatalf("unexpected formatted recovery key: %q", repA.RecoveryKey)
	}
	if !repA.SnapshotWritten || repA.PushedChunks != 1 || repA.BlobsPushed != 1 {
		t.Fatalf("expected 1 chunk, 1 blob, and compacted snapshot; got %+v", repA)
	}

	// Verify local key file permissions on Unix (0600) and zero key files inside syncDir.
	keyPath, err := localVEKPath(devA.dataDir, repA.VaultID)
	if err != nil {
		t.Fatalf("localVEKPath: %v", err)
	}
	if info, err := os.Stat(keyPath); err != nil {
		t.Fatalf("expected local VEK file at %s: %v", keyPath, err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on local VEK file, got %o", info.Mode().Perm())
	}

	// ZERO-PLAINTEXT DISK AUDIT: inspect EVERY file inside syncDir!
	var seenManifest, seenChunk, seenSnap, seenBlob int
	err = filepath.WalkDir(syncDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasSuffix(name, ".jsonl.gz") || strings.HasSuffix(name, ".json.gz") || strings.HasSuffix(name, ".key") {
			t.Fatalf("forbidden legacy or key file found inside syncDir: %s", path)
		}
		if strings.Contains(strings.ToLower(path), strings.ToLower(upBlob.SHA256)) {
			t.Fatalf("plaintext blob SHA-256 leaked in remote path: %s", path)
		}
		raw, rErr := os.ReadFile(path)
		if rErr != nil {
			return rErr
		}
		for _, secret := range []string{secretTitle, secretBody, secretFolder, upBlob.SHA256, "FAKE_PNG_SECRET_IMAGE_BYTES"} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatalf("plaintext secret %q leaked inside synced file %s", secret, path)
			}
		}
		if name == "manifest.json" {
			seenManifest++
			if bytes.Contains(raw, []byte("dev_prod_a")) {
				t.Fatalf("device ID must not appear in manifest.json: %s", string(raw))
			}
		}
		if strings.HasSuffix(name, ChunkFileExt) {
			seenChunk++
			if !bytes.HasPrefix(raw, []byte(chunkFrameMagic)) {
				t.Fatalf("chunk %s missing MOTEOP01 header", path)
			}
		}
		if strings.HasSuffix(name, SnapshotFileExt) {
			seenSnap++
			if !bytes.HasPrefix(raw, []byte(snapshotFrameMagic)) {
				t.Fatalf("snapshot %s missing MOTESN01 header", path)
			}
		}
		if strings.HasSuffix(name, BlobFileExt) {
			seenBlob++
			if !bytes.HasPrefix(raw, []byte(blobFrameMagic)) {
				t.Fatalf("blob %s missing MOTEBL01 header", path)
			}
			if bytes.Contains(raw, []byte("\x89PNG")) {
				t.Fatalf("raw PNG header leaked in encrypted blob %s", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir(syncDir): %v", err)
	}
	if seenManifest != 1 || seenChunk < 1 || seenSnap < 1 || seenBlob != 1 {
		t.Fatalf("unexpected encrypted file counts: manifest=%d chunks=%d snaps=%d blobs=%d", seenManifest, seenChunk, seenSnap, seenBlob)
	}

	// Device B joins WITHOUT local key or passphrase -> starts in StateLocked!
	devB := newE2EEDevice(t, "dev_prod_b", syncDir, "", nil, 200)
	if !devB.mgr.Locked() || devB.mgr.Status().State != StateLocked {
		t.Fatalf("expected Device B without key to start locked, got %+v", devB.mgr.Status())
	}
	if _, err := devB.mgr.SyncNow(ctx); !errors.Is(err, ErrSyncLocked) {
		t.Fatalf("expected SyncNow while locked to return ErrSyncLocked, got %v", err)
	}
	// Wrong credential must fail cleanly with ErrInvalidCredentials.
	if _, err := devB.mgr.Unlock(ctx, PassphraseCredential("wrong-passphrase-12345")); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials on wrong passphrase, got %v", err)
	}
	// Strict CredentialKind separation: recovery key passed as PassphraseCredential must fail; passphrase passed as RecoveryCredential must fail.
	if _, err := devB.mgr.Unlock(ctx, PassphraseCredential(repA.RecoveryKey)); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("recovery key must NOT unwrap passphrase slot when CredentialPassphrase is explicit, got %v", err)
	}
	if _, err := devB.mgr.Unlock(ctx, RecoveryCredential(passphrase)); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("passphrase must NOT unwrap recovery slot when CredentialRecovery is explicit, got %v", err)
	}

	// Unlock Device B using the Recovery Key (lowercase + spaces to verify normalization)!
	recLower := strings.ToLower(strings.ReplaceAll(repA.RecoveryKey, "-", " "))
	if _, err := devB.mgr.Unlock(ctx, RecoveryCredential(recLower)); err != nil {
		t.Fatalf("devB Unlock via recovery key failed: %v", err)
	}
	gotNote, err := devB.ops.GetNote(ctx, note.ID)
	if err != nil || gotNote.Title != secretTitle || !strings.Contains(gotNote.PlainText, secretBody) {
		t.Fatalf("unexpected decrypted note on Device B: %+v err=%v", gotNote, err)
	}
	gotBlob, _, err := devB.blobSvc.ReadBytes(ctx, upBlob.SHA256)
	if err != nil || !bytes.Equal(gotBlob, pngHeaderPayload) {
		t.Fatalf("decrypted blob mismatch on Device B: err=%v len=%d", err, len(gotBlob))
	}
}

func TestE2EETamperAndAADContextBindingAndStreamingBlobTruncation(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	syncDir := filepath.Join(t.TempDir(), "TamperVault")
	pass := "tamper-test-passphrase-99"

	// Force small streaming frame size (1024 B) so a 5 KiB attachment spans 5 encrypted AEAD frames!
	origChunkSize := blobStreamChunkSize
	blobStreamChunkSize = 1024
	t.Cleanup(func() { blobStreamChunkSize = origChunkSize })

	devA := newE2EEDevice(t, "dev_a", "", "", fastKDF, 200)
	note, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Original", Content: "Integrity protected"})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	multiFramePayload := bytes.Repeat([]byte("0123456789abcdef"), 320) // 5120 bytes = 5 full frames
	upBlob, err := devA.blobSvc.Upload(ctx, "application/octet-stream", bytes.NewReader(multiFramePayload), nil, nil)
	if err != nil {
		t.Fatalf("blob Upload: %v", err)
	}
	if _, err := devA.mgr.ReconfigureWithCredential(ctx, syncDir, PassphraseCredential(pass)); err != nil {
		t.Fatalf("devA Reconfigure: %v", err)
	}

	// 1. Locate dev_a's .moteop chunk and copy it into ops/dev_spoofed/ with recalculated sha8 ->
	//    checksum passes, yet AAD device_id binding MUST reject it!
	devAChunks, _ := os.ReadDir(filepath.Join(syncDir, "ops", "dev_a"))
	if len(devAChunks) == 0 {
		t.Fatal("expected at least 1 chunk in ops/dev_a")
	}
	origChunkName := devAChunks[0].Name()
	origChunkBytes, _ := os.ReadFile(filepath.Join(syncDir, "ops", "dev_a", origChunkName))

	// Flip 1 byte in ciphertext and update sha8 prefix so only AEAD catches the tamper.
	flipped := append([]byte(nil), origChunkBytes...)
	flipped[len(flipped)-1] ^= 0xFF
	flippedSum := sha256.Sum256(flipped)
	flippedSHA8 := hex.EncodeToString(flippedSum[:])[:8]
	seq, safeHLC, _, ok := parseChunkFileName(origChunkName)
	if !ok {
		t.Fatalf("parseChunkFileName(%s) failed", origChunkName)
	}
	flippedName := filepath.Join(syncDir, "ops", "dev_a", "000099_"+safeHLC+"_"+flippedSHA8+ChunkFileExt)
	_ = os.WriteFile(flippedName, flipped, 0o644)

	// Move exact unmodified chunk to a different device folder (spoofed device_id in AAD).
	spoofDir := filepath.Join(syncDir, "ops", "dev_spoofed")
	_ = os.MkdirAll(spoofDir, 0o755)
	_ = os.WriteFile(filepath.Join(spoofDir, origChunkName), origChunkBytes, 0o644)

	// Rename seq in same device folder (000001 -> 000002) -> seq AAD binding MUST fail!
	renamedName := filepath.Join(syncDir, "ops", "dev_a", "000002_"+safeHLC+"_"+origChunkName[len(origChunkName)-len(ChunkFileExt)-8:])
	_ = os.WriteFile(renamedName, origChunkBytes, 0o644)
	_ = seq

	devB := newE2EEDevice(t, "dev_b", syncDir, pass, fastKDF, 200)
	repB, err := devB.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devB SyncNow: %v", err)
	}
	// All 3 tampered/spoofed/reordered chunks MUST be skipped (not applied)!
	if repB.SkippedMalformed < 3 {
		t.Fatalf("expected >= 3 tampered/spoofed chunks rejected by AEAD/AAD, got %+v", repB)
	}
	if gotNote, err := devB.ops.GetNote(ctx, note.ID); err != nil || gotNote.Title != "Original" {
		t.Fatalf("expected valid note still hydrated on devB, got %+v err=%v", gotNote, err)
	}
	// Verify valid 5-frame streaming blob decrypted identically on devB!
	gotBlob, _, err := devB.blobSvc.ReadBytes(ctx, upBlob.SHA256)
	if err != nil || !bytes.Equal(gotBlob, multiFramePayload) {
		t.Fatalf("multi-frame streaming blob mismatch on devB: err=%v len=%d", err, len(gotBlob))
	}

	// 2. Truncate the final frame off the encrypted .moteblob on disk -> Device C MUST reject truncation!
	var blobDiskPath string
	_ = filepath.WalkDir(filepath.Join(syncDir, "blobs"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), BlobFileExt) {
			blobDiskPath = path
		}
		return nil
	})
	if blobDiskPath == "" {
		t.Fatal("could not locate remote .moteblob file")
	}
	fullBlobRaw, _ := os.ReadFile(blobDiskPath)
	// Truncate last 500 bytes (removing final frame with FinalFlag=1).
	if err := os.WriteFile(blobDiskPath, fullBlobRaw[:len(fullBlobRaw)-500], 0o644); err != nil {
		t.Fatalf("truncate blob: %v", err)
	}

	devC := newE2EEDevice(t, "dev_c", syncDir, pass, fastKDF, 200)
	repC, err := devC.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devC SyncNow with truncated blob should skip malformed, not crash: %v", err)
	}
	if repC.BlobsPulled != 0 || repC.SkippedMalformed < 1 {
		t.Fatalf("expected truncated blob rejected as malformed, got %+v", repC)
	}
	if _, _, err := devC.blobSvc.ReadBytes(ctx, upBlob.SHA256); err == nil {
		t.Fatal("truncated blob must NOT be materialized into local assets")
	}
}

func TestE2EEPassphraseRotationO1AndLockedMCPPlaintextContinuity(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	syncDir := filepath.Join(t.TempDir(), "RotateAndLockedVault")

	devA := newE2EEDevice(t, "dev_a", "", "", fastKDF, 200)
	n1, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Before Rotation", Content: "Hello world"})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	oldPass := "old-passphrase-12345"
	repA, err := devA.mgr.ReconfigureWithCredential(ctx, syncDir, PassphraseCredential(oldPass))
	if err != nil {
		t.Fatalf("devA Reconfigure: %v", err)
	}
	oldRecKey := repA.RecoveryKey

	// Record existing .moteop chunk names & SHA-256 BEFORE rotating passphrase.
	chunksBefore := make(map[string][32]byte)
	_ = filepath.WalkDir(filepath.Join(syncDir, "ops"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), ChunkFileExt) {
			raw, _ := os.ReadFile(path)
			chunksBefore[path] = sha256.Sum256(raw)
		}
		return nil
	})

	// O(1) Passphrase + Recovery Key Rotation!
	newPass := "brand-new-passphrase-67890"
	newRecKey, err := devA.mgr.ChangePassphrase(ctx, newPass, true)
	if err != nil {
		t.Fatalf("ChangePassphrase: %v", err)
	}
	if newRecKey == "" || newRecKey == oldRecKey {
		t.Fatalf("expected brand-new rotated recovery key, got %q", newRecKey)
	}

	// Verify existing chunks were NOT touched or re-written!
	for path, wantHash := range chunksBefore {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("chunk disappeared after passphrase rotation: %s (%v)", path, err)
		}
		if sha256.Sum256(raw) != wantHash {
			t.Fatalf("O(1) passphrase rotation must NOT rewrite existing chunk %s", path)
		}
	}

	// Device B joins: old passphrase & old recovery key MUST fail; new passphrase succeeds!
	devB := newE2EEDevice(t, "dev_b", syncDir, "", fastKDF, 200)
	if _, err := devB.mgr.Unlock(ctx, PassphraseCredential(oldPass)); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected old passphrase rejected, got %v", err)
	}
	if _, err := devB.mgr.Unlock(ctx, RecoveryCredential(oldRecKey)); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected old recovery key rejected after rotation, got %v", err)
	}
	if _, err := devB.mgr.Unlock(ctx, PassphraseCredential(newPass)); err != nil {
		t.Fatalf("expected new passphrase to unlock vault: %v", err)
	}
	if got, err := devB.ops.GetNote(ctx, n1.ID); err != nil || got.Title != "Before Rotation" {
		t.Fatalf("expected historical note decrypted on devB after O(1) rotation, got %+v err=%v", got, err)
	}

	// Lock Device A -> MCP engine & local noteops MUST still read & write 100% plaintext locally,
	// queueing outbox changes without writing any new files into syncDir until unlocked!
	if err := devA.mgr.Lock(ctx); err != nil {
		t.Fatalf("devA Lock: %v", err)
	}
	if !devA.mgr.Locked() || devA.mgr.Status().State != StateLocked {
		t.Fatalf("expected devA locked, got %+v", devA.mgr.Status())
	}

	// Direct MCP engine reads existing note in plaintext while sync is locked!
	mcpEngine := mcp.NewEngine(devA.ops, "test")
	mcpResp := mcpEngine.HandleMessage(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_notes","arguments":{"query":"Before Rotation"}}}`))
	if !strings.Contains(string(mcpResp), "Before Rotation") {
		t.Fatalf("MCP search_notes must read local plaintext while sync is locked; resp=%s", string(mcpResp))
	}

	// Create a new note while locked -> local plaintext succeeds & queues in sync_outbox, zero new chunks pushed.
	nLocked, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Written While Locked",
		Content: "Queued locally in SQLite outbox",
	})
	if err != nil {
		t.Fatalf("CreateNote while locked: %v", err)
	}
	if st := devA.mgr.Status(); st.PendingOps == 0 || st.State != StateLocked {
		t.Fatalf("expected PendingOps > 0 and StateLocked while locked, got %+v", st)
	}
	if _, err := devA.mgr.FlushOutbox(ctx); !errors.Is(err, ErrSyncLocked) {
		t.Fatalf("FlushOutbox while locked must return ErrSyncLocked, got %v", err)
	}

	// Unlock Device A via new Recovery Key -> automatically flushes queued note to syncDir -> Device B pulls it!
	repUnlock, err := devA.mgr.Unlock(ctx, RecoveryCredential(newRecKey))
	if err != nil {
		t.Fatalf("devA Unlock via rotated recovery key: %v", err)
	}
	if repUnlock.PushedOps == 0 {
		t.Fatalf("expected queued note flushed on unlock, got %+v", repUnlock)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB SyncNow after devA unlock: %v", err)
	}
	gotLockedB, err := devB.ops.GetNote(ctx, nLocked.ID)
	if err != nil || gotLockedB.Title != "Written While Locked" {
		t.Fatalf("expected queued note synced to devB after unlock, got %+v err=%v", gotLockedB, err)
	}
}

func TestE2EERecoveryKeyPendingSurvivalKeyCommitmentAndLockedPollSelfHeal(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	syncDir := filepath.Join(t.TempDir(), "SelfHealVault")

	devA := newE2EEDevice(t, "dev_a", "", "", fastKDF, 200)
	note, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Cross-Process Note", Content: "Self-healed body"})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	repA, err := devA.mgr.ReconfigureWithCredential(ctx, syncDir, PassphraseCredential("self-heal-passphrase-2026"))
	if err != nil {
		t.Fatalf("devA Reconfigure: %v", err)
	}

	// 1. PendingRecoveryKey stays visible in SyncStatus until AcknowledgeRecoveryKey is explicitly called.
	if got := devA.mgr.Status().PendingRecoveryKey; got != repA.RecoveryKey {
		t.Fatalf("expected PendingRecoveryKey=%q, got %q", repA.RecoveryKey, got)
	}
	if got := StatusFromConfig(devA.dataDir).PendingRecoveryKey; got != repA.RecoveryKey {
		t.Fatalf("expected StatusFromConfig PendingRecoveryKey=%q, got %q", repA.RecoveryKey, got)
	}
	if err := devA.mgr.AcknowledgeRecoveryKey(); err != nil {
		t.Fatalf("AcknowledgeRecoveryKey: %v", err)
	}
	if got := devA.mgr.Status().PendingRecoveryKey; got != "" {
		t.Fatalf("expected empty PendingRecoveryKey after ack, got %q", got)
	}

	// 2. Stale/mismatched local .key file (wrong key_commitment) must be detected as VaultLocked!
	devB := newE2EEDevice(t, "dev_b", syncDir, "", fastKDF, 200)
	wrongVEK, _ := generateVEK()
	if err := SaveLocalVEK(devB.dataDir, repA.VaultID, wrongVEK); err != nil {
		t.Fatalf("SaveLocalVEK wrong: %v", err)
	}
	if insp := InspectSyncFolder(devB.dataDir, syncDir); insp.State != VaultLocked {
		t.Fatalf("expected mismatched local VEK detected as VaultLocked, got %+v", insp)
	}

	// 3. Corrupt manifest.json at startup must report StateError (not StateIdle).
	badDir := filepath.Join(t.TempDir(), "CorruptManifest")
	_ = os.MkdirAll(badDir, 0o755)
	_ = os.WriteFile(filepath.Join(badDir, "manifest.json"), []byte(`{"schema_version":1,"vault_id":"legacy"}`), 0o644)
	devBad := newE2EEDevice(t, "dev_bad", badDir, "", fastKDF, 200)
	if st := devBad.mgr.Status(); st.State != StateError || st.LastError == "" {
		t.Fatalf("expected StateError on unencrypted/corrupt manifest at startup, got %+v", st)
	}

	// 4. StateLocked background runLoop self-heals when another process writes the valid local VEK!
	//    Construct a fresh Device C with fast PollInterval=40ms starting in StateLocked.
	dataDirC := filepath.Join(t.TempDir(), "dev_c")
	storeC, err := sqlite.Open(ctx, filepath.Join(dataDirC, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open C: %v", err)
	}
	defer storeC.Close()
	opsC := noteops.NewService(storeC, events.NewBroker())
	mgrC, err := New(Options{
		Store:        storeC,
		DataDir:      dataDirC,
		SyncDir:      syncDir,
		DeviceID:     "dev_c",
		KDFParams:    fastKDF,
		PollInterval: 40 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New dev_c: %v", err)
	}
	defer mgrC.Close()
	if !mgrC.Locked() {
		t.Fatalf("expected dev_c to start locked, got %+v", mgrC.Status())
	}
	loopCtx, cancelLoop := context.WithCancel(ctx)
	defer cancelLoop()
	mgrC.Start(loopCtx)

	// Simulate another process (e.g. `mote sync unlock --direct`) writing dev_a's valid VEK into dev_c's local keys dir.
	validVEK, ok, err := LoadLocalVEK(devA.dataDir, repA.VaultID)
	if err != nil || !ok {
		t.Fatalf("LoadLocalVEK devA: ok=%v err=%v", ok, err)
	}
	if err := SaveLocalVEK(dataDirC, repA.VaultID, validVEK); err != nil {
		t.Fatalf("SaveLocalVEK devC: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !mgrC.Locked() {
			if got, gErr := opsC.GetNote(ctx, note.ID); gErr == nil && got.Title == "Cross-Process Note" {
				return // Self-healed and hydrated!
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("expected locked background runLoop to self-heal after external key unlock; final status=%+v", mgrC.Status())
}

func TestPairedUnlockedSyncFolderTemporarilyUnmountedDoesNotLockOrCreateDirs(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	tmpRoot := t.TempDir()
	syncDir := filepath.Join(tmpRoot, "MountedDrive", "Mote")
	backupDir := filepath.Join(tmpRoot, "UnmountedBackup")

	// 1. Pair & sync an initial note so manifest.json, local .key, and sync_meta(vault_id) all exist.
	dev := newE2EEDevice(t, "dev_mount", "", "", fastKDF, 200)
	if _, err := dev.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Before Unmount",
		Content: "Initial synced body",
	}); err != nil {
		t.Fatalf("CreateNote initial: %v", err)
	}
	repInit, err := dev.mgr.ReconfigureWithCredential(ctx, syncDir, PassphraseCredential("drive-mount-passphrase-2026"))
	if err != nil {
		t.Fatalf("ReconfigureWithCredential: %v", err)
	}
	if repInit.VaultID == "" {
		t.Fatalf("expected non-empty VaultID after initial sync")
	}

	// 2. Simulate external/cloud drive unmount by moving syncDir aside completely.
	if err := os.Rename(syncDir, backupDir); err != nil {
		t.Fatalf("os.Rename unmount: %v", err)
	}

	// 3. Mid-session SyncNow must report missing manifest as StateError (never StateLocked)
	//    and MUST NOT create stub directories at the unmounted mountpoint.
	if _, err := dev.mgr.SyncNow(ctx); err == nil || !strings.Contains(err.Error(), "manifest.json is missing") {
		t.Fatalf("expected missing-manifest error on unmounted drive, got %v", err)
	}
	if st := dev.mgr.Status(); st.Locked || st.State != StateError {
		t.Fatalf("expected unlocked StateError while drive unmounted, got %+v", st)
	}
	if _, statErr := os.Stat(syncDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected unmounted syncDir not to be created by EnsureLayout, statErr=%v", statErr)
	}

	// 4. Restarting Manager while drive is still unmounted (sync probe & deferred probe) must also stay unlocked StateError.
	mgrSyncProbe, err := New(Options{
		Store:     dev.store,
		DataDir:   dev.dataDir,
		SyncDir:   syncDir,
		DeviceID:  "dev_mount",
		KDFParams: fastKDF,
	})
	if err != nil {
		t.Fatalf("New sync probe: %v", err)
	}
	defer mgrSyncProbe.Close()
	if st := mgrSyncProbe.Status(); st.Locked || st.State != StateError || st.VaultID != repInit.VaultID {
		t.Fatalf("expected sync-probe unlocked StateError with VaultID=%s, got %+v", repInit.VaultID, st)
	}
	if _, statErr := os.Stat(syncDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected sync probe not to create unmounted syncDir, statErr=%v", statErr)
	}

	mgrDeferred, err := New(Options{
		Store:             dev.store,
		DataDir:           dev.dataDir,
		SyncDir:           syncDir,
		DeviceID:          "dev_mount",
		KDFParams:         fastKDF,
		DeferStartupProbe: true,
		PollInterval:      40 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New deferred probe: %v", err)
	}
	defer mgrDeferred.Close()

	probeDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(probeDeadline) {
		st := mgrDeferred.Status()
		if st.State == StateError && !st.Locked && strings.Contains(st.LastError, "manifest.json is missing") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if st := mgrDeferred.Status(); st.Locked || st.State != StateError || st.VaultID != repInit.VaultID {
		t.Fatalf("expected deferred-probe unlocked StateError with VaultID=%s, got %+v", repInit.VaultID, st)
	}

	// 5. Queue a local edit while unmounted, then remount drive -> background runLoop auto-recovers and flushes without unlock.
	queuedNote, err := dev.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Written While Drive Unmounted",
		Content: "Auto-flushed once drive remounts",
	})
	if err != nil {
		t.Fatalf("CreateNote while unmounted: %v", err)
	}
	if st := mgrDeferred.Status(); st.PendingOps == 0 {
		t.Fatalf("expected PendingOps > 0 while unmounted, got %+v", st)
	}

	if err := os.Rename(backupDir, syncDir); err != nil {
		t.Fatalf("os.Rename remount: %v", err)
	}
	loopCtx, cancelLoop := context.WithCancel(ctx)
	defer cancelLoop()
	mgrDeferred.Start(loopCtx)

	recoverDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(recoverDeadline) {
		st := mgrDeferred.Status()
		if st.State == StateIdle && !st.Locked && st.LastError == "" && st.PendingOps == 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if st := mgrDeferred.Status(); st.State != StateIdle || st.Locked || st.LastError != "" || st.PendingOps != 0 {
		t.Fatalf("expected auto-recovery after drive remount without re-unlocking, got %+v", st)
	}

	// Verify a second device with the same passphrase pulls the note written while unmounted.
	devB := newE2EEDevice(t, "dev_mount_b", syncDir, "drive-mount-passphrase-2026", fastKDF, 200)
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB SyncNow: %v", err)
	}
	if got, err := devB.ops.GetNote(ctx, queuedNote.ID); err != nil || got.Title != "Written While Drive Unmounted" {
		t.Fatalf("expected queued note synced after remount, got %+v err=%v", got, err)
	}
}
