package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ExportResult summarizes a completed `mote export` archive.
type ExportResult struct {
	OutPath         string   `json:"out"`
	NoteCount       int      `json:"note_count"`
	BlobCount       int      `json:"blob_count"`
	WhiteboardCount int      `json:"whiteboard_count,omitempty"`
	Files           []string `json:"files"`
}

// ExportZip downloads GET /api/v1/export/zip from the local Mote server, atomically writes it to outPath,
// and inspects the archive entries to produce ExportResult.
func ExportZip(ctx context.Context, client *Client, outPath string, includeTrash bool) (*ExportResult, error) {
	if strings.TrimSpace(outPath) == "" {
		return nil, fmt.Errorf("--out <backup.zip> is required")
	}

	rawZip, err := client.DownloadExportZip(ctx, includeTrash)
	if err != nil {
		return nil, err
	}

	zr, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
	if err != nil {
		return nil, fmt.Errorf("verify downloaded zip: %w", err)
	}

	var (
		files           []string
		noteCount       int
		blobCount       int
		whiteboardCount int
	)
	for _, f := range zr.File {
		files = append(files, f.Name)
		if strings.HasPrefix(f.Name, "assets/") {
			blobCount++
		} else if strings.HasPrefix(f.Name, "_whiteboards/") && strings.HasSuffix(f.Name, ".mote-board.json") {
			whiteboardCount++
		} else if strings.HasSuffix(f.Name, ".md") {
			noteCount++
		}
	}
	sort.Strings(files)

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return nil, err
	}
	tmpPath := outPath + ".tmp"
	if err := os.WriteFile(tmpPath, rawZip, 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}

	return &ExportResult{
		OutPath:         outPath,
		NoteCount:       noteCount,
		BlobCount:       blobCount,
		WhiteboardCount: whiteboardCount,
		Files:           files,
	}, nil
}

func shortID(id string) string {
	if len(id) <= 18 {
		return id
	}
	return id[:18]
}
