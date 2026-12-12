//go:build cli

package main

import (
	"fmt"
	"path/filepath"
)

const isCLIOnlyBuild = true

func wantsGallery(_ []string) bool {
	return false
}

func runGallery() error {
	return fmt.Errorf("component gallery is not included in the standalone CLI build")
}

func isDesktopValueFlag(arg string) bool {
	switch arg {
	case "--data", "-data", "--addr", "-addr", "--cors-origins", "-cors-origins",
		"--max-blob-mb", "-max-blob-mb", "--thumb-cache-mb", "-thumb-cache-mb",
		"--quicknote-hotkey", "-quicknote-hotkey":
		return true
	default:
		return false
	}
}

func resolveExternalMarkdownPath(_, _ string) (string, bool) {
	return "", false
}

func canonicalExternalMDPath(absPath string) string {
	return filepath.Clean(absPath)
}

func runDesktop(args []string, initialMarkdownFiles []string, initialDeepLinks []string, explicit bool) error {
	if !explicit && len(args) == 0 && len(initialMarkdownFiles) == 0 && len(initialDeepLinks) == 0 {
		printUsage()
		return nil
	}
	return fmt.Errorf("desktop GUI is not included in this standalone CLI build; install the Mote desktop app or run 'mote serve' / 'mote --help'")
}
