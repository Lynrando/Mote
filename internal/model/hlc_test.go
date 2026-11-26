package model

import (
	"testing"
)

func TestUUIDv5RFC4122AndTagOptionID(t *testing.T) {
	// RFC 4122 Appendix B / RFC 9562 standard DNS namespace test vector:
	// uuidv5(6ba7b810-9dad-11d1-80b4-00c04fd430c8, "www.widgets.com") == 21f7f8de-8051-5b89-8680-0195ef798b6a
	got, err := UUIDv5("6ba7b810-9dad-11d1-80b4-00c04fd430c8", "www.widgets.com")
	if err != nil {
		t.Fatalf("UUIDv5: %v", err)
	}
	want := "21f7f8de-8051-5b89-8680-0195ef798b6a"
	if got != want {
		t.Fatalf("UUIDv5 RFC vector mismatch: got %q, want %q", got, want)
	}

	// Deterministic tag normalization: case & whitespace insensitive
	id1, err := TagOptionID("  Go ")
	if err != nil {
		t.Fatalf("TagOptionID: %v", err)
	}
	id2, err := TagOptionID("go")
	if err != nil {
		t.Fatalf("TagOptionID: %v", err)
	}
	if id1 != id2 {
		t.Fatalf("expected identical TagOptionID for '  Go ' and 'go', got %q vs %q", id1, id2)
	}
	if _, err := TagOptionID("   "); err == nil {
		t.Fatal("expected error for empty tag label")
	}
}
