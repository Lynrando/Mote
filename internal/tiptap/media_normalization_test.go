package tiptap_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/tiptap"
)

func TestExtractBlobSHA256Variants(t *testing.T) {
	sha := strings.Repeat("a1", 32)
	upper := strings.ToUpper(sha)

	cases := []struct {
		in   string
		want string
	}{
		{sha, sha},
		{upper, sha},
		{"assets/" + sha, sha},
		{"./assets/" + sha + ".png", sha},
		{"/assets/" + upper + ".webp?v=1", sha},
		{"mote-asset://" + sha, sha},
		{"mote-asset://" + upper + ".jpg#frag", sha},
		{"/api/v1/blobs/" + sha, sha},
		{"/api/v1/blobs/" + sha + "?thumb=w400", sha},
		{"https://api.example.com/api/v1/blobs/" + sha + "?token=abc", sha},
		{"https://cdn.example.com/blobs/default/" + sha + "?exp=123&sig=deadbeef", sha},
		{"</api/v1/blobs/" + sha + ">", sha},
		{"https://example.com/images/photo.png", ""},
		{"/api/v1/blobs/not-a-hash", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := tiptap.ExtractBlobSHA256(tc.in); got != tc.want {
			t.Errorf("ExtractBlobSHA256(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMarkdownParsesAllCASMediaURLForms(t *testing.T) {
	sha1 := strings.Repeat("1", 64)
	sha2 := strings.Repeat("2", 64)
	sha3 := strings.Repeat("3", 64)
	sha4 := strings.Repeat("4", 64)

	md := strings.Join([]string{
		"![Local API](/api/v1/blobs/" + sha1 + ")",
		"",
		"![Protocol Asset](mote-asset://" + sha2 + ")",
		"",
		"![Full URL](https://example.com/api/v1/blobs/" + sha3 + "?thumb=w400)",
		"",
		"[Report.pdf](/api/v1/blobs/" + sha4 + ")",
	}, "\n")

	docBytes := tiptap.FromMarkdown(md)
	var doc struct {
		Type    string `json:"type"`
		Content []struct {
			Type  string         `json:"type"`
			Attrs map[string]any `json:"attrs"`
		} `json:"content"`
	}
	if err := json.Unmarshal(docBytes, &doc); err != nil {
		t.Fatalf("unmarshal doc: %v", err)
	}
	if len(doc.Content) != 4 {
		t.Fatalf("expected 4 media blocks, got %d: %s", len(doc.Content), string(docBytes))
	}
	wantImages := []struct {
		sha     string
		caption string
	}{
		{sha1, "Local API"},
		{sha2, "Protocol Asset"},
		{sha3, "Full URL"},
	}
	for i, w := range wantImages {
		b := doc.Content[i]
		if b.Type != "moteImage" {
			t.Fatalf("block %d: got type %q, want moteImage", i, b.Type)
		}
		if b.Attrs["sha256"] != w.sha || b.Attrs["caption"] != w.caption {
			t.Fatalf("block %d: unexpected attrs %#v", i, b.Attrs)
		}
	}
	att := doc.Content[3]
	if att.Type != "moteAttachment" || att.Attrs["sha256"] != sha4 || att.Attrs["filename"] != "Report.pdf" {
		t.Fatalf("unexpected attachment block: %#v", att)
	}
}

func TestNormalizeDocJSONNormalizesMediaSrcAndURL(t *testing.T) {
	shaImg := strings.Repeat("b", 64)
	shaAtt := strings.Repeat("c", 64)
	shaHTML1 := strings.Repeat("d", 64)
	shaHTML2 := strings.Repeat("e", 64)

	rawDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type": "moteImage",
				"attrs": map[string]any{
					"src":      "/api/v1/blobs/" + shaImg,
					"caption":  "Bench Press",
					"autoPick": true,
				},
			},
			map[string]any{
				"type": "moteAttachment",
				"attrs": map[string]any{
					"url":      "mote-asset://" + shaAtt,
					"filename": "clip.mp4",
				},
			},
			map[string]any{
				"type": "moteImage",
				"attrs": map[string]any{
					"src":     "https://cdn.example.com/photo.jpg",
					"caption": "External",
				},
			},
			map[string]any{
				"type": "htmlBlock",
				"attrs": map[string]any{
					"html": `<img src="mote-asset://` + shaHTML1 + `"/><img src="/api/v1/blobs/` + shaHTML2 + `"/>`,
				},
			},
		},
	}
	rawBytes, _ := json.Marshal(rawDoc)

	normBytes, err := tiptap.NormalizeDocJSON(rawBytes)
	if err != nil {
		t.Fatalf("NormalizeDocJSON: %v", err)
	}

	var norm struct {
		Content []struct {
			Type  string         `json:"type"`
			Attrs map[string]any `json:"attrs"`
		} `json:"content"`
	}
	if err := json.Unmarshal(normBytes, &norm); err != nil {
		t.Fatalf("unmarshal normalized: %v", err)
	}
	img0 := norm.Content[0].Attrs
	if img0["sha256"] != shaImg {
		t.Fatalf("expected sha256=%s, got %#v", shaImg, img0)
	}
	if _, hasSrc := img0["src"]; hasSrc {
		t.Fatalf("expected normalized src to be removed, got %#v", img0)
	}
	if img0["autoPick"] != false {
		t.Fatalf("expected autoPick=false after normalization, got %#v", img0)
	}

	att1 := norm.Content[1].Attrs
	if att1["sha256"] != shaAtt {
		t.Fatalf("expected attachment sha256=%s, got %#v", shaAtt, att1)
	}
	if _, hasURL := att1["url"]; hasURL {
		t.Fatalf("expected normalized attachment url to be removed, got %#v", att1)
	}

	ext2 := norm.Content[2].Attrs
	if ext2["src"] != "https://cdn.example.com/photo.jpg" {
		t.Fatalf("expected external src preserved, got %#v", ext2)
	}

	_, _, cover, blobs := tiptap.ExtractProjection(normBytes)
	if cover != shaImg {
		t.Fatalf("expected cover=%s, got %q", shaImg, cover)
	}
	gotSet := map[string]bool{}
	for _, h := range blobs {
		gotSet[h] = true
	}
	for _, want := range []string{shaImg, shaAtt, shaHTML1, shaHTML2} {
		if !gotSet[want] {
			t.Fatalf("expected blob %s in projection blobs %v", want, blobs)
		}
	}
}
