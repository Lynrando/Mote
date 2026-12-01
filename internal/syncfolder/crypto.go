package syncfolder

import (
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/hkdf"
)

const (
	vekSize         = 32
	saltSize        = 16
	recoveryKeySize = 20 // 160-bit CSPRNG secret = 32 Base32 chars (8 groups of 4)
	kdfArgon2id     = "argon2id"
	kdfHKDFSHA256   = "hkdf-sha256"

	minArgon2Time      uint32 = 1
	maxArgon2Time      uint32 = 32
	minArgon2MemoryKiB uint32 = 8 * 1024
	maxArgon2MemoryKiB uint32 = 1024 * 1024
	minArgon2Threads   uint8  = 1
	maxArgon2Threads   uint8  = 64
)

type vaultKeyring struct {
	vaultID    string
	vek        [vekSize]byte
	opsAEAD    cipher.AEAD
	snapAEAD   cipher.AEAD
	blobAEAD   cipher.AEAD
	blobIDKey  [32]byte
	commitment string
}

func (kr *vaultKeyring) zeroize() {
	if kr == nil {
		return
	}
	clear(kr.vek[:])
	clear(kr.blobIDKey[:])
}

func newVaultKeyring(vek [vekSize]byte, vaultID string) (*vaultKeyring, error) {
	vid := strings.TrimSpace(vaultID)
	if vid == "" {
		return nil, fmt.Errorf("vault_id cannot be empty")
	}
	salt := []byte(vid)

	opsKey, err := deriveKey32(vek[:], salt, "mote-e2ee-v1:ops")
	if err != nil {
		return nil, err
	}
	snapKey, err := deriveKey32(vek[:], salt, "mote-e2ee-v1:snapshot")
	if err != nil {
		return nil, err
	}
	blobEncKey, err := deriveKey32(vek[:], salt, "mote-e2ee-v1:blob-enc")
	if err != nil {
		return nil, err
	}
	blobIDKey, err := deriveKey32(vek[:], salt, "mote-e2ee-v1:blob-id")
	if err != nil {
		return nil, err
	}

	opsAEAD, err := chacha20poly1305.NewX(opsKey[:])
	if err != nil {
		return nil, err
	}
	snapAEAD, err := chacha20poly1305.NewX(snapKey[:])
	if err != nil {
		return nil, err
	}
	blobAEAD, err := chacha20poly1305.NewX(blobEncKey[:])
	if err != nil {
		return nil, err
	}

	return &vaultKeyring{
		vaultID:    vid,
		vek:        vek,
		opsAEAD:    opsAEAD,
		snapAEAD:   snapAEAD,
		blobAEAD:   blobAEAD,
		blobIDKey:  blobIDKey,
		commitment: computeKeyCommitment(vek, vid),
	}, nil
}

func (kr *vaultKeyring) KeyCommitment() string {
	return kr.commitment
}

func (kr *vaultKeyring) ObfuscateBlobID(plainSHA256 string) (string, bool) {
	clean := strings.ToLower(strings.TrimSpace(plainSHA256))
	if !isValidSHA256Hex(clean) {
		return "", false
	}
	mac := hmac.New(sha256.New, kr.blobIDKey[:])
	_, _ = mac.Write([]byte(clean))
	return hex.EncodeToString(mac.Sum(nil)), true
}

func deriveKey32(secret, salt []byte, info string) ([32]byte, error) {
	var out [32]byte
	r := hkdf.New(sha256.New, secret, salt, []byte(info))
	if _, err := io.ReadFull(r, out[:]); err != nil {
		return out, fmt.Errorf("hkdf derive (%s): %w", info, err)
	}
	return out, nil
}

func computeKeyCommitment(vek [vekSize]byte, vaultID string) string {
	mac := hmac.New(sha256.New, vek[:])
	_, _ = mac.Write([]byte("mote-e2ee-v1:commitment:" + vaultID))
	return hex.EncodeToString(mac.Sum(nil))
}

func generateVEK() ([vekSize]byte, error) {
	var vek [vekSize]byte
	if _, err := rand.Read(vek[:]); err != nil {
		return vek, fmt.Errorf("generate vault encryption key: %w", err)
	}
	return vek, nil
}

func generateRecoveryKey() (formatted string, raw []byte, err error) {
	raw = make([]byte, recoveryKeySize)
	if _, err = rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("generate recovery key: %w", err)
	}
	enc := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
	var b strings.Builder
	b.WriteString("MOTE")
	for i := 0; i < len(enc); i += 4 {
		b.WriteByte('-')
		b.WriteString(enc[i : i+4])
	}
	return b.String(), raw, nil
}

func normalizeRecoveryKey(raw string) ([]byte, error) {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		if r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		b.WriteRune(r)
	}
	s := b.String()
	if len(s) == 36 && strings.HasPrefix(s, "MOTE") {
		s = s[4:]
	}
	if len(s) != 32 {
		return nil, fmt.Errorf("invalid recovery key length")
	}
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s)
	if err != nil || len(decoded) != recoveryKeySize {
		return nil, fmt.Errorf("invalid recovery key encoding")
	}
	return decoded, nil
}

func validateArgon2Params(p Argon2Params) error {
	if p.Time < minArgon2Time || p.Time > maxArgon2Time {
		return fmt.Errorf("invalid argon2 time parameter: %d", p.Time)
	}
	if p.MemoryKiB < minArgon2MemoryKiB || p.MemoryKiB > maxArgon2MemoryKiB {
		return fmt.Errorf("invalid argon2 memory_kib parameter: %d", p.MemoryKiB)
	}
	if p.Threads < minArgon2Threads || p.Threads > maxArgon2Threads {
		return fmt.Errorf("invalid argon2 threads parameter: %d", p.Threads)
	}
	return nil
}

func validatePassphrase(pass string) error {
	if pass == "" {
		return ErrPassphraseRequired
	}
	if utf8.RuneCountInString(pass) < MinPassphraseLen {
		return ErrPassphraseTooShort
	}
	return nil
}

func wrapVEKWithPassphrase(vaultID string, vek [vekSize]byte, passphrase string, kdf Argon2Params) (KeySlot, error) {
	if err := validatePassphrase(passphrase); err != nil {
		return KeySlot{}, err
	}
	if err := validateArgon2Params(kdf); err != nil {
		return KeySlot{}, err
	}
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return KeySlot{}, fmt.Errorf("generate passphrase salt: %w", err)
	}
	kek := argon2.IDKey([]byte(passphrase), salt, kdf.Time, kdf.MemoryKiB, kdf.Threads, vekSize)
	aead, err := chacha20poly1305.NewX(kek)
	if err != nil {
		return KeySlot{}, err
	}
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err := rand.Read(nonce); err != nil {
		return KeySlot{}, fmt.Errorf("generate slot nonce: %w", err)
	}
	aad := []byte("mote-e2ee-v1:slot:passphrase:" + vaultID)
	wrapped := aead.Seal(nil, nonce, vek[:], aad)

	return KeySlot{
		KDF:        kdfArgon2id,
		Salt:       base64.StdEncoding.EncodeToString(salt),
		Time:       kdf.Time,
		MemoryKiB:  kdf.MemoryKiB,
		Threads:    kdf.Threads,
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		WrappedVEK: base64.StdEncoding.EncodeToString(wrapped),
	}, nil
}

func wrapVEKWithRecoveryKey(vaultID string, vek [vekSize]byte, rawRecovery []byte) (KeySlot, error) {
	if len(rawRecovery) != recoveryKeySize {
		return KeySlot{}, fmt.Errorf("invalid recovery key length")
	}
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return KeySlot{}, fmt.Errorf("generate recovery salt: %w", err)
	}
	kek, err := deriveKey32(rawRecovery, salt, "mote-e2ee-v1:recovery-kek:"+vaultID)
	if err != nil {
		return KeySlot{}, err
	}
	aead, err := chacha20poly1305.NewX(kek[:])
	if err != nil {
		return KeySlot{}, err
	}
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err := rand.Read(nonce); err != nil {
		return KeySlot{}, fmt.Errorf("generate recovery nonce: %w", err)
	}
	aad := []byte("mote-e2ee-v1:slot:recovery:" + vaultID)
	wrapped := aead.Seal(nil, nonce, vek[:], aad)

	return KeySlot{
		KDF:        kdfHKDFSHA256,
		Salt:       base64.StdEncoding.EncodeToString(salt),
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		WrappedVEK: base64.StdEncoding.EncodeToString(wrapped),
	}, nil
}

func createEncryptedManifest(vaultID string, vek [vekSize]byte, passphrase string, kdf Argon2Params) (*Manifest, string, error) {
	passSlot, err := wrapVEKWithPassphrase(vaultID, vek, passphrase, kdf)
	if err != nil {
		return nil, "", err
	}
	recFormatted, recRaw, err := generateRecoveryKey()
	if err != nil {
		return nil, "", err
	}
	recSlot, err := wrapVEKWithRecoveryKey(vaultID, vek, recRaw)
	if err != nil {
		return nil, "", err
	}

	m := &Manifest{
		SchemaVersion: ManifestSchemaVersion,
		VaultID:       vaultID,
		CreatedAt:     time.Now().UnixMilli(),
		Encryption: &ManifestEncryption{
			Mode:          EncryptionModeV1,
			KeyCommitment: computeKeyCommitment(vek, vaultID),
			Slots: ManifestKeySlots{
				Passphrase: passSlot,
				Recovery:   recSlot,
			},
		},
	}
	return m, recFormatted, nil
}

func openWrappedVEKSlot(slot KeySlot, expectedKDF, slotLabel string, deriveKEK func(salt []byte) ([]byte, error), aad []byte) ([vekSize]byte, error) {
	var zero [vekSize]byte
	if slot.KDF != expectedKDF {
		return zero, fmt.Errorf("unsupported %s slot KDF %q", slotLabel, slot.KDF)
	}
	salt, err := base64.StdEncoding.DecodeString(slot.Salt)
	if err != nil || len(salt) != saltSize {
		return zero, fmt.Errorf("invalid %s slot salt", slotLabel)
	}
	nonce, err := base64.StdEncoding.DecodeString(slot.Nonce)
	if err != nil || len(nonce) != chacha20poly1305.NonceSizeX {
		return zero, fmt.Errorf("invalid %s slot nonce", slotLabel)
	}
	wrapped, err := base64.StdEncoding.DecodeString(slot.WrappedVEK)
	if err != nil || len(wrapped) < chacha20poly1305.Overhead {
		return zero, fmt.Errorf("invalid %s slot ciphertext", slotLabel)
	}

	kek, err := deriveKEK(salt)
	if err != nil {
		return zero, err
	}
	aead, err := chacha20poly1305.NewX(kek)
	if err != nil {
		return zero, err
	}
	plain, err := aead.Open(nil, nonce, wrapped, aad)
	if err != nil || len(plain) != vekSize {
		return zero, ErrInvalidCredentials
	}
	var vek [vekSize]byte
	copy(vek[:], plain)
	return vek, nil
}

func unwrapManifestWithPassphrase(m *Manifest, passphrase string) (*vaultKeyring, error) {
	if m == nil || m.Encryption == nil {
		return nil, fmt.Errorf("manifest missing encryption metadata")
	}
	if passphrase == "" {
		return nil, ErrInvalidCredentials
	}
	slot := m.Encryption.Slots.Passphrase
	params := Argon2Params{Time: slot.Time, MemoryKiB: slot.MemoryKiB, Threads: slot.Threads}
	if err := validateArgon2Params(params); err != nil {
		return nil, err
	}
	vek, err := openWrappedVEKSlot(slot, kdfArgon2id, "passphrase", func(salt []byte) ([]byte, error) {
		return argon2.IDKey([]byte(passphrase), salt, params.Time, params.MemoryKiB, params.Threads, vekSize), nil
	}, []byte("mote-e2ee-v1:slot:passphrase:"+m.VaultID))
	if err != nil {
		return nil, err
	}
	return verifyAndBuildKeyring(m, vek)
}

func unwrapManifestWithRecoveryKey(m *Manifest, recoveryKey string) (*vaultKeyring, error) {
	if m == nil || m.Encryption == nil {
		return nil, fmt.Errorf("manifest missing encryption metadata")
	}
	rawRec, err := normalizeRecoveryKey(recoveryKey)
	if err != nil {
		return nil, ErrInvalidCredentials
	}
	vek, err := openWrappedVEKSlot(m.Encryption.Slots.Recovery, kdfHKDFSHA256, "recovery", func(salt []byte) ([]byte, error) {
		kek, dErr := deriveKey32(rawRec, salt, "mote-e2ee-v1:recovery-kek:"+m.VaultID)
		return kek[:], dErr
	}, []byte("mote-e2ee-v1:slot:recovery:"+m.VaultID))
	if err != nil {
		return nil, err
	}
	return verifyAndBuildKeyring(m, vek)
}

func unwrapManifest(m *Manifest, cred UnlockCredential) (*vaultKeyring, error) {
	if cred.IsEmpty() {
		return nil, ErrInvalidCredentials
	}
	switch cred.EffectiveKind() {
	case CredentialPassphrase:
		return unwrapManifestWithPassphrase(m, cred.Secret)
	case CredentialRecovery:
		return unwrapManifestWithRecoveryKey(m, cred.Secret)
	default:
		if _, err := normalizeRecoveryKey(cred.Secret); err == nil {
			if kr, recErr := unwrapManifestWithRecoveryKey(m, cred.Secret); recErr == nil {
				return kr, nil
			}
		}
		return unwrapManifestWithPassphrase(m, cred.Secret)
	}
}

func verifyAndBuildKeyring(m *Manifest, vek [vekSize]byte) (*vaultKeyring, error) {
	kr, err := newVaultKeyring(vek, m.VaultID)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(kr.KeyCommitment()), []byte(m.Encryption.KeyCommitment)) != 1 {
		kr.zeroize()
		return nil, ErrInvalidCredentials
	}
	return kr, nil
}

func rewrapManifestPassphrase(m *Manifest, vek [vekSize]byte, newPassphrase string, rotateRecovery bool, kdf Argon2Params) (*Manifest, string, error) {
	if m == nil || m.Encryption == nil {
		return nil, "", fmt.Errorf("manifest missing encryption metadata")
	}
	if _, err := verifyAndBuildKeyring(m, vek); err != nil {
		return nil, "", err
	}
	newPassSlot, err := wrapVEKWithPassphrase(m.VaultID, vek, newPassphrase, kdf)
	if err != nil {
		return nil, "", err
	}
	updated := *m
	encCopy := *m.Encryption
	encCopy.Slots.Passphrase = newPassSlot

	var newRecFormatted string
	if rotateRecovery {
		var recRaw []byte
		newRecFormatted, recRaw, err = generateRecoveryKey()
		if err != nil {
			return nil, "", err
		}
		recSlot, err := wrapVEKWithRecoveryKey(m.VaultID, vek, recRaw)
		if err != nil {
			return nil, "", err
		}
		encCopy.Slots.Recovery = recSlot
	}
	updated.Encryption = &encCopy
	return &updated, newRecFormatted, nil
}

// VerifyVaultCredential performs a strictly read-only credential check against <syncDir>/manifest.json.
func VerifyVaultCredential(syncDir string, cred UnlockCredential) error {
	raw, err := os.ReadFile(filepath.Join(syncDir, "manifest.json"))
	if err != nil {
		return err
	}
	m, err := parseAndValidateManifest(raw)
	if err != nil {
		return err
	}
	kr, err := unwrapManifest(m, cred)
	if kr != nil {
		kr.zeroize()
	}
	return err
}
