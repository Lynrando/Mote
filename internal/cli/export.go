package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Lynrando/Mote/internal/export"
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

// ExportNoteResult summarizes a completed `mote export-note` command.
type ExportNoteResult struct {
	NoteID    string `json:"note_id,omitempty"`
	OutPath   string `json:"out"`
	Format    string `json:"format"`
	Theme     string `json:"theme"`
	SizeBytes int    `json:"size_bytes"`
}

func (r *Runner) runExportNote(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("export-note", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		outPath string
		format  string
		theme   string
	)
	fs.StringVar(&outPath, "out", "", "Destination .html or .pdf file path")
	fs.StringVar(&format, "format", "", "Export format: html or pdf (auto-inferred from --out extension if omitted)")
	fs.StringVar(&theme, "theme", "auto", "Export color theme: auto, light, or dark")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 || strings.TrimSpace(outPath) == "" {
		return fmt.Errorf("usage: mote export-note <note-ref> --out <file> [--format html|pdf] [--theme auto|light|dark] [--json]")
	}
	noteRef := fs.Arg(0)

	if strings.TrimSpace(format) == "" {
		switch strings.ToLower(filepath.Ext(strings.TrimSpace(outPath))) {
		case ".pdf":
			format = export.FormatPDF
		default:
			format = export.FormatHTML
		}
	}
	normFormat, err := export.NormalizeFormat(format)
	if err != nil {
		return err
	}
	normTheme, err := export.NormalizeTheme(theme)
	if err != nil {
		return err
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	payload, err := client.DownloadExportNote(ctx, noteRef, normFormat, normTheme)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	tmpPath := outPath + ".tmp"
	if err := os.WriteFile(tmpPath, payload.Data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}

	res := ExportNoteResult{
		NoteID:    payload.NoteID,
		OutPath:   outPath,
		Format:    normFormat,
		Theme:     normTheme,
		SizeBytes: len(payload.Data),
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Exported note (%s, %s, %d bytes) to %s\n", res.Format, res.Theme, res.SizeBytes, res.OutPath)
	return nil
}

func shortID(id string) string {
	if len(id) <= 18 {
		return id
	}
	return id[:18]
}
