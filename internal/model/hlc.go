package model

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	// SysPropTagsID is the deterministic UUIDv7-format constant for the built-in global Tags property.
	SysPropTagsID = "00000000-0000-7000-8000-000000000001"
	// SysDefaultDatabaseID is the deterministic constant ID for the single default Database.
	SysDefaultDatabaseID = "00000000-0000-7000-8000-000000000002"
	// SysMCPDeviceID is the fixed device ID injected for /mcp requests (which exempt X-Mote-Device-Id).
	SysMCPDeviceID = "00000000-0000-7000-8000-000000000003"
	// ServerNodePrefix is the fixed 8-hex-char device prefix for server-generated HLCs.
	ServerNodePrefix = "ffffffff"
)

// NormalizeTagLabel trims surrounding whitespace and lowercases a tag label,
// matching web/src/core/constants.ts normalizeTagLabel().
func NormalizeTagLabel(label string) string {
	return strings.ToLower(strings.TrimSpace(label))
}

// UUIDv5 computes a deterministic RFC 9562 / RFC 4122 UUIDv5 string (SHA-1) matching web/src/core/ids.ts.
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

// CompareHLC compares two HLC strings lexicographically.
// Format: <13-digit UTC ms>-<4-hex counter>-<8-hex device prefix>.
func CompareHLC(a, b string) int {
	if a == b {
		return 0
	}
	if a < b {
		return -1
	}
	return 1
}

// FormatHLC formats an HLC string from milliseconds, 16-bit logical counter, and 8-char node prefix.
func FormatHLC(ms int64, counter uint16, node string) string {
	if ms < 0 {
		ms = 0
	}
	node = normalizeNode(node)
	return fmt.Sprintf("%013d-%04x-%s", ms, counter, node)
}

// ParseHLC splits an HLC string into (ms, counter, node).
func ParseHLC(hlc string) (ms int64, counter uint16, node string, ok bool) {
	parts := strings.Split(hlc, "-")
	if len(parts) != 3 {
		return 0, 0, "", false
	}
	m, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, 0, "", false
	}
	c, err := strconv.ParseUint(parts[1], 16, 16)
	if err != nil {
		return 0, 0, "", false
	}
	return m, uint16(c), strings.ToLower(parts[2]), true
}

// NowHLC returns an HLC anchored at nowMs with node prefix.
func NowHLC(nowMs int64, node string) string {
	return FormatHLC(nowMs, 0, node)
}

// MaxHLCPlusOne returns an HLC strictly greater than both a and b (and >= nowMs).
// Used for Edit-Wins revival (max(now_hlc, deleted_hlc+1)) and server GC reparenting.
func MaxHLCPlusOne(nowMs int64, node string, others ...string) string {
	best := FormatHLC(nowMs, 0, node)
	needIncrement := false
	for _, o := range others {
		if o == "" {
			continue
		}
		if CompareHLC(o, best) >= 0 {
			best = o
			needIncrement = true
		}
	}
	if !needIncrement {
		return best
	}
	ms, counter, _, ok := ParseHLC(best)
	if !ok {
		return FormatHLC(nowMs+1, 0, node)
	}
	if counter == 0xffff {
		return FormatHLC(ms+1, 0, node)
	}
	return FormatHLC(ms, counter+1, node)
}

func normalizeNode(node string) string {
	clean := strings.ToLower(strings.ReplaceAll(node, "-", ""))
	if len(clean) >= 8 {
		return clean[:8]
	}
	return clean + strings.Repeat("0", 8-len(clean))
}
