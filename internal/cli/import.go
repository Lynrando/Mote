package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

var cliImportImageExts = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".gif":  true,
	".webp": true,
	".svg":  true,
}

// ImportPath imports a local .md file, directory tree (Obsidian vault or Markdown folder),
// or .zip archive into the Mote server via POST /api/v1/import/markdown or POST /api/v1/import/zip.
func ImportPath(ctx context.Context, client *Client, targetPath, targetFolder string) (*noteops.ImportResult, error) {
	cleaned := strings.TrimSpace(targetPath)
	if cleaned == "" {
		return nil, fmt.Errorf("usage: mote import <path-to-md-or-dir-or-zip> [--folder <target>] [--json]")
	}
	info, err := os.Stat(cleaned)
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", cleaned, err)
	}

	if !info.IsDir() {
		ext := strings.ToLower(filepath.Ext(cleaned))
		switch ext {
		case ".zip":
			raw, err := os.ReadFile(cleaned)
			if err != nil {
				return nil, fmt.Errorf("read zip %s: %w", cleaned, err)
			}
			return client.ImportZip(ctx, raw, targetFolder)
		case ".md", ".markdown":
			raw, err := os.ReadFile(cleaned)
			if err != nil {
				return nil, fmt.Errorf("read markdown %s: %w", cleaned, err)
			}
			return client.ImportMarkdown(ctx, noteops.ImportMarkdownInput{
				Files: []noteops.ImportMarkdownFile{
					{
						Path:    filepath.Base(cleaned),
						Content: string(raw),
					},
				},
				Folder: targetFolder,
			})
		default:
			return nil, fmt.Errorf("unsupported import file %q (expected .md, .markdown, .zip, or directory)", cleaned)
		}
	}

	// Directory mode: pack all markdown files and supported local images into an in-memory .zip
	// while skipping hidden folders/files (.git, .obsidian, .DS_Store, __MACOSX).
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mdCount := 0

	walkErr := filepath.WalkDir(cleaned, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == cleaned {
			return nil
		}
		name := d.Name()
		if name == "__MACOSX" || strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		isMD := ext == ".md" || ext == ".markdown"
		if !isMD && !cliImportImageExts[ext] {
			return nil
		}
		rel, err := filepath.Rel(cleaned, p)
		if err != nil {
			return err
		}
		zipEntryPath := filepath.ToSlash(rel)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		fw, err := zw.Create(zipEntryPath)
		if err != nil {
			return err
		}
		if _, err := fw.Write(data); err != nil {
			return err
		}
		if isMD {
			mdCount++
		}
		return nil
	})
	if walkErr != nil {
		_ = zw.Close()
		return nil, fmt.Errorf("scan directory %s: %w", cleaned, walkErr)
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if mdCount == 0 {
		return nil, fmt.Errorf("no markdown (.md) files found in %s", cleaned)
	}

	return client.ImportZip(ctx, buf.Bytes(), targetFolder)
}
