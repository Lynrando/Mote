package model

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const (
	// SysPropTagsID is the deterministic UUIDv7-format constant for the built-in global Tags property.
	SysPropTagsID = "00000000-0000-7000-8000-000000000001"
	// SysDefaultDatabaseID is the deterministic constant ID for the single optional Database.
	SysDefaultDatabaseID = "00000000-0000-7000-8000-000000000002"
	// SysPropTagsName is the display name of the built-in global Tags property.
	SysPropTagsName = "Tags"
	// SysDefaultDatabaseName is the default display name of the single optional Database.
	SysDefaultDatabaseName = "数据表"

	// Built-in default template IDs (seeded once on initial empty templates table; users can edit or delete them).
	SysTemplateMeetingID  = "00000000-0000-7000-8000-000000000101"
	SysTemplateReadingID  = "00000000-0000-7000-8000-000000000102"
	SysTemplateTechSpecID = "00000000-0000-7000-8000-000000000103"
)

// NormalizeTagLabel trims surrounding whitespace and lowercases a tag label.
func NormalizeTagLabel(label string) string {
	return strings.ToLower(strings.TrimSpace(label))
}

// UUIDv5 computes a deterministic RFC 9562 / RFC 4122 UUIDv5 string (SHA-1).
func UUIDv5(namespaceUUID, name string) (string, error) {
	clean := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(namespaceUUID), "-", ""))
	if len(clean) != 32 {
		return "", fmt.Errorf("invalid namespace UUID: %q", namespaceUUID)
	}
	nsBytes, err := hex.DecodeString(clean)
	if err != nil || len(nsBytes) != 16 {
		return "", fmt.Errorf("invalid namespace UUID: %q", namespaceUUID)
	}
	h := sha1.New()
	_, _ = h.Write(nsBytes)
	_, _ = h.Write([]byte(name))
	sum := h.Sum(nil)

	var b [16]byte
	copy(b[:], sum[:16])
	b[6] = (b[6] & 0x0f) | 0x50 // version 5
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		binary.BigEndian.Uint32(b[0:4]),
		binary.BigEndian.Uint16(b[4:6]),
		binary.BigEndian.Uint16(b[6:8]),
		binary.BigEndian.Uint16(b[8:10]),
		b[10:16],
	), nil
}

// TagOptionID returns the deterministic UUIDv5(SysPropTagsID, NormalizeTagLabel(label)) option ID.
func TagOptionID(label string) (string, error) {
	norm := NormalizeTagLabel(label)
	if norm == "" {
		return "", fmt.Errorf("tag label cannot be empty")
	}
	return UUIDv5(SysPropTagsID, norm)
}

// NewUUIDv7 generates a standard RFC 9562 UUIDv7 string.
func NewUUIDv7() string {
	var b [16]byte
	nowMs := uint64(time.Now().UnixMilli())
	b[0] = byte(nowMs >> 40)
	b[1] = byte(nowMs >> 32)
	b[2] = byte(nowMs >> 24)
	b[3] = byte(nowMs >> 16)
	b[4] = byte(nowMs >> 8)
	b[5] = byte(nowMs)
	_, _ = rand.Read(b[6:])
	b[6] = (b[6] & 0x0f) | 0x70 // version 7
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		binary.BigEndian.Uint32(b[0:4]),
		binary.BigEndian.Uint16(b[4:6]),
		binary.BigEndian.Uint16(b[6:8]),
		binary.BigEndian.Uint16(b[8:10]),
		b[10:16],
	)
}
