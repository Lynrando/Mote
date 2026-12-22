package noteops_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func TestMediaBlockInsertAndUpdateNormalization(t *testing.T) {
	ctx := context.Background()
	svc, _ := setupBlocksService(t)

	note, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Media Normalization Test",
		Content: "Intro paragraph",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	sha1 := strings.Repeat("1", 64)
	sha2 := strings.Repeat("2", 64)
	sha3 := strings.Repeat("3", 64)
	sha4 := strings.Repeat("4", 64)
	w := 1152

	// 1. Insert via structured block specs using src/url/attrs + aliases (image, file)
	insRes, err := svc.InsertNoteBlocks(ctx, note.ID, noteops.InsertBlocksInput{
		Position: "end",
		Blocks: []noteops.BlockSpecInput{
			{
				Type:     "moteImage",
				Src:      "/api/v1/blobs/" + sha1,
				Caption:  "Via src",
				MimeType: "image/jpeg",
				Width:    &w,
				Height:   864,
			},
			{
				Type:  "image",
				Attrs: map[string]any{"src": "mote-asset://" + sha2, "caption": "Via attrs.src"},
			},
			{
				Type:      "file",
				URL:       "https://example.com/api/v1/blobs/" + sha3,
				Filename:  "demo.mp4",
				MimeType:  "video/mp4",
				SizeBytes: 204800,
			},
		},
	})
	if err != nil {
		t.Fatalf("InsertNoteBlocks structured: %v", err)
	}
	if insRes.BlockCount != 4 {
		t.Fatalf("expected 4 blocks (intro + 3 media), got %d", insRes.BlockCount)
	}

	// 2. Insert via Markdown using /api/v1/blobs/<sha>
	_, err = svc.InsertNoteBlocks(ctx, note.ID, noteops.InsertBlocksInput{
		Position: "end",
		Markdown: "![Markdown Image](/api/v1/blobs/" + sha4 + ")",
	})
	if err != nil {
		t.Fatalf("InsertNoteBlocks markdown: %v", err)
	}

	// 3. Update first image block (index 1) via src + caption
	newSrc := "mote-asset://" + sha4
	newCap := "Updated Caption"
	_, err = svc.UpdateNoteBlock(ctx, note.ID, "1", noteops.UpdateBlockInput{
		Src:     &newSrc,
		Caption: &newCap,
	})
	if err != nil {
		t.Fatalf("UpdateNoteBlock: %v", err)
	}

	detail, err := svc.GetNote(ctx, note.ID)
	if err != nil {
		t.Fatalf("GetNote: %v", err)
	}
	if detail.CoverBlobHash != sha4 {
		t.Fatalf("expected cover_blob_hash=%s, got %q", sha4, detail.CoverBlobHash)
	}

	var doc struct {
		Content []struct {
			Type  string         `json:"type"`
			Attrs map[string]any `json:"attrs"`
		} `json:"content"`
	}
	if err := json.Unmarshal(detail.ContentJSON, &doc); err != nil {
		t.Fatalf("unmarshal content_json: %v", err)
	}
	if len(doc.Content) != 5 {
		t.Fatalf("expected 5 blocks in doc, got %d", len(doc.Content))
	}
	if doc.Content[1].Type != "moteImage" || doc.Content[1].Attrs["sha256"] != sha4 || doc.Content[1].Attrs["caption"] != "Updated Caption" {
		t.Fatalf("unexpected block 1: %#v", doc.Content[1])
	}
	if _, hasSrc := doc.Content[1].Attrs["src"]; hasSrc {
		t.Fatalf("expected block 1 src stripped after normalization: %#v", doc.Content[1].Attrs)
	}
	if doc.Content[2].Type != "moteImage" || doc.Content[2].Attrs["sha256"] != sha2 {
		t.Fatalf("unexpected block 2: %#v", doc.Content[2])
	}
	if doc.Content[3].Type != "moteAttachment" || doc.Content[3].Attrs["sha256"] != sha3 || doc.Content[3].Attrs["filename"] != "demo.mp4" || doc.Content[3].Attrs["mimeType"] != "video/mp4" {
		t.Fatalf("unexpected block 3: %#v", doc.Content[3])
	}
	if doc.Content[4].Type != "moteImage" || doc.Content[4].Attrs["sha256"] != sha4 || doc.Content[4].Attrs["caption"] != "Markdown Image" {
		t.Fatalf("unexpected block 4: %#v", doc.Content[4])
	}
}
