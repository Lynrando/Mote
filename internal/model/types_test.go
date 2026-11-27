package model_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/model"
)

func TestExtractWhiteboardAttachedNoteIDs(t *testing.T) {
	// Empty / invalid scenes always yield non-nil empty slice (marshals as []).
	for _, raw := range [][]byte{nil, []byte(""), []byte("not-json"), []byte(`{"elements":[]}`)} {
		got := model.ExtractWhiteboardAttachedNoteIDs(raw)
		if got == nil || len(got) != 0 {
			t.Fatalf("expected non-nil empty slice for %q, got %#v", string(raw), got)
		}
		enc, _ := json.Marshal(got)
		if string(enc) != "[]" {
			t.Fatalf("expected [], got %s", string(enc))
		}
	}

	// Deduplicates in order, ignores non-noteCard elements and blank noteId.
	scene := []byte(`{
		"version": 1,
		"viewport": {"x": 0, "y": 0, "zoom": 1},
		"elements": [
			{"id": "r1", "type": "rect", "noteId": "should-ignore"},
			{"id": "n1", "type": "noteCard", "noteId": "  note-a  "},
			{"id": "n2", "type": "noteCard", "noteId": ""},
			{"id": "n3", "type": "noteCard", "noteId": "note-b"},
			{"id": "n4", "type": "noteCard", "noteId": "note-a"},
			{"id": "n5", "type": "noteCard", "noteId": "note-c"}
		]
	}`)
	got := model.ExtractWhiteboardAttachedNoteIDs(scene)
	want := []string{"note-a", "note-b", "note-c"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	// Summary() never yields nil AttachedNoteIDs.
	wb := model.Whiteboard{ID: "wb-1"}
	summary := wb.Summary()
	if summary.AttachedNoteIDs == nil {
		t.Fatal("expected Summary().AttachedNoteIDs to be non-nil")
	}
	rawJSON, _ := json.Marshal(summary)
	if !strings.Contains(string(rawJSON), `"attached_note_ids":[]`) {
		t.Fatalf("expected attached_note_ids:[] in marshaled summary, got %s", string(rawJSON))
	}
}
