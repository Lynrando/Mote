package updater

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	// DefaultRepo is the canonical GitHub repository hosting Mote releases.
	DefaultRepo = "Lynrando/Mote"
	// DefaultAPIBaseURL is the default GitHub REST API base URL.
	DefaultAPIBaseURL = "https://api.github.com"
	// DefaultCheckInterval is the minimum cooldown between automatic background checks.
	DefaultCheckInterval = 6 * time.Hour
	// EnvNoUpdateCheck disables automatic background update checks when set to a truthy value.
	EnvNoUpdateCheck = "MOTE_NO_UPDATE_CHECK"
	// EnvRepo overrides the target GitHub repository (owner/repo).
	EnvRepo = "MOTE_REPO"
)

// InstallFlavor identifies how the running Mote executable was installed so the
// updater downloads the exact matching release asset.
type InstallFlavor string

const (
	FlavorDesktopApp InstallFlavor = "desktop_app" // macOS Mote.app bundle
	FlavorBinary     InstallFlavor = "binary"      // Full desktop+CLI standalone binary
	FlavorCLIOnly    InstallFlavor = "cli_only"    // Zero-GUI standalone CLI binary (-tags cli)
)

// ReleaseAsset describes a single downloadable file attached to a GitHub Release.
type ReleaseAsset struct {
	Name        string `json:"name"`
	DownloadURL string `json:"browser_download_url"`
	Size        int64  `json:"size"`
}

// ReleaseInfo holds metadata parsed from a GitHub Release API response.
type ReleaseInfo struct {
	Tag         string         `json:"tag_name"`
	Name        string         `json:"name"`
	Body        string         `json:"body"`
	HTMLURL     string         `json:"html_url"`
	PublishedAt string         `json:"published_at"`
	Draft       bool           `json:"draft"`
	Prerelease  bool           `json:"prerelease"`
	Assets      []ReleaseAsset `json:"assets"`
}

// CheckResult is the structured result of checking GitHub Releases for an update.
type CheckResult struct {
	CurrentVersion  string        `json:"current_version"`
	LatestVersion   string        `json:"latest_version"`
	UpdateAvailable bool          `json:"update_available"`
	Flavor          InstallFlavor `json:"flavor"`
	TargetPath      string        `json:"target_path,omitempty"`
	Release         *ReleaseInfo  `json:"release,omitempty"`
	Asset           *ReleaseAsset `json:"asset,omitempty"`
	ChecksumsAsset  *ReleaseAsset `json:"checksums_asset,omitempty"`
}

// AssetName returns the matched release asset filename, or an empty string if none.
func (r *CheckResult) AssetName() string {
	if r == nil || r.Asset == nil {
		return ""
	}
	return r.Asset.Name
}

// ApplyMethod describes how Apply installed (or handed off) the verified release.
type ApplyMethod string

const (
	ApplyMethodBinary    ApplyMethod = "binary"     // Atomically replaced executable binary
	ApplyMethodAppBundle ApplyMethod = "app_bundle" // Atomically replaced macOS Mote.app bundle
	ApplyMethodDMGOpened ApplyMethod = "dmg_opened" // Saved verified .dmg & opened it (non-writable target fallback)
)

// ApplyResult summarizes a completed, SHA-256 verified update installation.
type ApplyResult struct {
	PreviousVersion string      `json:"previous_version"`
	NewVersion      string      `json:"new_version"`
	Method          ApplyMethod `json:"method"`
	TargetPath      string      `json:"target_path"`
	InstallerPath   string      `json:"installer_path,omitempty"`
	SHA256          string      `json:"sha256"`
	RelaunchNeeded  bool        `json:"relaunch_needed"`
}

// ProgressFunc receives download progress updates (downloaded bytes, total bytes or -1 if unknown).
type ProgressFunc func(downloaded, total int64)

// Client checks GitHub Releases and applies verified updates for Mote.
type Client struct {
	Repo           string
	APIBaseURL     string
	CurrentVersion string
	CLIOnly        bool
	GOOS           string
	GOARCH         string
	ExecPath       string
	HTTPClient     *http.Client
	UserAgent      string
	// OpenDMGFn optionally overrides opening a fallback .dmg (for tests).
	OpenDMGFn func(path string) error
}

// NewClient creates a configured updater Client for the running host & build.
func NewClient(currentVersion string, cliOnly bool) *Client {
	repo := strings.TrimSpace(os.Getenv(EnvRepo))
	if repo == "" {
		repo = DefaultRepo
	}
	execPath, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(execPath); err == nil && resolved != "" {
		execPath = resolved
	}
	// When running inside a packaged Linux AppImage, Electron/AppRun exposes the
	// outer AppImage file path in $APPIMAGE (the sidecar itself sits inside the
	// read-only FUSE mount). Prefer $APPIMAGE so updates replace the AppImage cleanly.
	if runtime.GOOS == "linux" && !cliOnly {
		if appImage := strings.TrimSpace(os.Getenv("APPIMAGE")); appImage != "" {
			execPath = appImage
		}
	}
	return &Client{
		Repo:           repo,
		APIBaseURL:     DefaultAPIBaseURL,
		CurrentVersion: strings.TrimSpace(currentVersion),
		CLIOnly:        cliOnly,
		GOOS:           runtime.GOOS,
		GOARCH:         runtime.GOARCH,
		ExecPath:       execPath,
		HTTPClient:     &http.Client{Timeout: 20 * time.Second},
		UserAgent:      "Mote-Updater/" + NormalizeVersion(currentVersion),
	}
}

func (c *Client) httpClient(timeout time.Duration) *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: timeout}
}

func (c *Client) effectiveRepo() string {
	if r := strings.TrimSpace(c.Repo); r != "" {
		return r
	}
	return DefaultRepo
}

func (c *Client) effectiveAPIBase() string {
	if b := strings.TrimSpace(c.APIBaseURL); b != "" {
		return strings.TrimRight(b, "/")
	}
	return DefaultAPIBaseURL
}

func (c *Client) effectivePlatform() (string, string) {
	goos := c.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := c.GOARCH
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	return goos, goarch
}

func cleanExecPathForGOOS(execPath, goos string) string {
	trimmed := strings.TrimSpace(execPath)
	if goos != "" && goos != "windows" {
		return path.Clean(strings.ReplaceAll(trimmed, "\\", "/"))
	}
	return filepath.Clean(trimmed)
}

// DetectInstallTarget identifies the InstallFlavor and filesystem target path
// (either the .app bundle on macOS or the executable file itself).
func DetectInstallTarget(execPath string, goos string, cliOnly bool) (InstallFlavor, string) {
	cleanExec := cleanExecPathForGOOS(execPath, goos)
	if cliOnly {
		return FlavorCLIOnly, cleanExec
	}
	if goos == "darwin" {
		if appPath, ok := FindMacAppBundle(cleanExec); ok {
			return FlavorDesktopApp, appPath
		}
	}
	if goos == "linux" && strings.HasSuffix(strings.ToLower(cleanExec), ".appimage") {
		return FlavorDesktopApp, cleanExec
	}
	return FlavorBinary, cleanExec
}

// FindMacAppBundle returns the enclosing *.app bundle path when execPath points to
// <Something>.app/Contents/MacOS/<binary> or <Something>.app/Contents/Resources/(bin/)?<binary>
// (used by both single-binary and Electron + Go sidecar bundles).
func FindMacAppBundle(execPath string) (string, bool) {
	trimmed := strings.TrimSpace(execPath)
	if trimmed == "" || trimmed == "." {
		return "", false
	}
	clean := path.Clean(strings.ReplaceAll(trimmed, "\\", "/"))
	dir := path.Dir(clean)
	// Walk upward up to 4 levels to find <App>.app/Contents/(MacOS|Resources[/bin]).
	for depth := 0; depth < 4; depth++ {
		base := path.Base(dir)
		parent := path.Dir(dir)
		if base == "Contents" && strings.HasSuffix(strings.ToLower(parent), ".app") {
			return parent, true
		}
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", false
}

// ExpectedAssetName returns the canonical GitHub Release filename for a given tag, OS, arch, and flavor.
func ExpectedAssetName(tag, goos, goarch string, flavor InstallFlavor) string {
	ext := "tar.gz"
	if goos == "windows" {
		ext = "zip"
	}
	switch flavor {
	case FlavorDesktopApp:
		if goos == "linux" {
			return fmt.Sprintf("Mote-%s-%s-%s.AppImage", tag, goos, goarch)
		}
		return fmt.Sprintf("Mote-%s-%s-%s.dmg", tag, goos, goarch)
	case FlavorCLIOnly:
		return fmt.Sprintf("mote-cli-%s-%s-%s.%s", tag, goos, goarch, ext)
	default:
		return fmt.Sprintf("mote-%s-%s-%s.%s", tag, goos, goarch, ext)
	}
}

// Check queries GitHub Releases (latest or a specific targetTag) and returns update metadata.
func (c *Client) Check(ctx context.Context, targetTag string) (*CheckResult, error) {
	goos, goarch := c.effectivePlatform()
	flavor, targetPath := DetectInstallTarget(c.ExecPath, goos, c.CLIOnly)

	rel, err := c.fetchRelease(ctx, targetTag)
	if err != nil {
		return nil, err
	}

	wantAsset := ExpectedAssetName(rel.Tag, goos, goarch, flavor)
	var matchedAsset, sumsAsset *ReleaseAsset
	for i := range rel.Assets {
		a := &rel.Assets[i]
		if a.Name == wantAsset {
			matchedAsset = a
		}
		if a.Name == "SHA256SUMS.txt" {
			sumsAsset = a
		}
	}
	// If running as a macOS .app bundle and the release has no .dmg (rare), fall back to tarball.
	if matchedAsset == nil && flavor == FlavorDesktopApp {
		fallback := ExpectedAssetName(rel.Tag, goos, goarch, FlavorBinary)
		for i := range rel.Assets {
			if rel.Assets[i].Name == fallback {
				matchedAsset = &rel.Assets[i]
				break
			}
		}
	}

	avail := IsNewer(c.CurrentVersion, rel.Tag)
	if strings.TrimSpace(targetTag) != "" {
		avail = CompareVersions(c.CurrentVersion, rel.Tag) != 0
	}

	return &CheckResult{
		CurrentVersion:  c.CurrentVersion,
		LatestVersion:   rel.Tag,
		UpdateAvailable: avail,
		Flavor:          flavor,
		TargetPath:      targetPath,
		Release:         rel,
		Asset:           matchedAsset,
		ChecksumsAsset:  sumsAsset,
	}, nil
}

func (c *Client) fetchRelease(ctx context.Context, targetTag string) (*ReleaseInfo, error) {
	tag := strings.TrimSpace(targetTag)
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", c.effectiveAPIBase(), c.effectiveRepo())
	if tag != "" && !strings.EqualFold(tag, "latest") {
		if !strings.HasPrefix(tag, "v") {
			tag = "v" + tag
		}
		endpoint = fmt.Sprintf("%s/repos/%s/releases/tags/%s", c.effectiveAPIBase(), c.effectiveRepo(), tag)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("create release request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if ua := strings.TrimSpace(c.UserAgent); ua != "" {
		req.Header.Set("User-Agent", ua)
	}

	resp, err := c.httpClient(15 * time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch release metadata: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		if tag != "" {
			return nil, fmt.Errorf("release %s not found on %s", tag, c.effectiveRepo())
		}
		return nil, fmt.Errorf("no published releases found on %s", c.effectiveRepo())
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("GitHub API rate limit reached (HTTP %d); try again shortly", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected GitHub API response: HTTP %d", resp.StatusCode)
	}

	var rel ReleaseInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("decode release metadata: %w", err)
	}
	if strings.TrimSpace(rel.Tag) == "" {
		return nil, fmt.Errorf("release metadata missing tag_name")
	}
	return &rel, nil
}

// Apply downloads the release asset from check, strictly verifies its SHA-256 against
// SHA256SUMS.txt, and atomically installs it for the running flavor.
func (c *Client) Apply(ctx context.Context, check *CheckResult, onProgress ProgressFunc) (*ApplyResult, error) {
	if check == nil || check.Release == nil {
		return nil, fmt.Errorf("missing release check result")
	}
	if check.Asset == nil || strings.TrimSpace(check.Asset.DownloadURL) == "" {
		goos, goarch := c.effectivePlatform()
		return nil, fmt.Errorf("release %s has no asset for %s/%s (%s)", check.LatestVersion, goos, goarch, check.Flavor)
	}
	if check.ChecksumsAsset == nil || strings.TrimSpace(check.ChecksumsAsset.DownloadURL) == "" {
		return nil, fmt.Errorf("release %s is missing SHA256SUMS.txt; refusing unverified update", check.LatestVersion)
	}

	tmpDir, err := os.MkdirTemp("", "mote-update-*")
	if err != nil {
		return nil, fmt.Errorf("create temp update dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	// 1. Download SHA256SUMS.txt and resolve expected digest for our asset.
	sumsPath := filepath.Join(tmpDir, "SHA256SUMS.txt")
	if _, err := c.downloadToFile(ctx, check.ChecksumsAsset.DownloadURL, sumsPath, nil); err != nil {
		return nil, fmt.Errorf("download SHA256SUMS.txt: %w", err)
	}
	expectedHash, err := LookupSHA256(sumsPath, check.Asset.Name)
	if err != nil {
		return nil, err
	}

	// 2. Download the release archive or DMG while streaming SHA-256 and progress.
	assetPath := filepath.Join(tmpDir, check.Asset.Name)
	actualHash, err := c.downloadToFile(ctx, check.Asset.DownloadURL, assetPath, onProgress)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", check.Asset.Name, err)
	}
	if !strings.EqualFold(actualHash, expectedHash) {
		return nil, fmt.Errorf("SHA-256 mismatch for %s (expected %s, got %s)", check.Asset.Name, expectedHash, actualHash)
	}

	// 3. Apply according to artifact type and install flavor.
	lowerAsset := strings.ToLower(check.Asset.Name)
	if strings.HasSuffix(lowerAsset, ".dmg") && check.Flavor == FlavorDesktopApp {
		return c.applyMacOSDMG(ctx, check, assetPath, actualHash)
	}
	if strings.HasSuffix(lowerAsset, ".appimage") && check.Flavor == FlavorDesktopApp {
		goos, _ := c.effectivePlatform()
		targetPath := strings.TrimSpace(check.TargetPath)
		if targetPath == "" {
			targetPath = strings.TrimSpace(c.ExecPath)
		}
		if err := replaceExecutableAtomic(targetPath, assetPath, goos); err != nil {
			return nil, err
		}
		return &ApplyResult{
			PreviousVersion: check.CurrentVersion,
			NewVersion:      check.LatestVersion,
			Method:          ApplyMethodBinary,
			TargetPath:      targetPath,
			SHA256:          actualHash,
			RelaunchNeeded:  true,
		}, nil
	}
	return c.applyArchiveBinary(check, assetPath, actualHash, tmpDir)
}

func (c *Client) downloadToFile(ctx context.Context, url, destPath string, onProgress ProgressFunc) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	if ua := strings.TrimSpace(c.UserAgent); ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	// Use a client without a short 15s total timeout when downloading larger binaries/DMGs.
	dlClient := c.HTTPClient
	if dlClient == nil {
		dlClient = &http.Client{Timeout: 10 * time.Minute}
	} else if dlClient.Timeout > 0 && dlClient.Timeout < 2*time.Minute {
		cloned := *dlClient
		cloned.Timeout = 10 * time.Minute
		dlClient = &cloned
	}

	resp, err := dlClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}

	f, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	total := resp.ContentLength
	var downloaded int64
	buf := make([]byte, 32*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				return "", wErr
			}
			_, _ = h.Write(buf[:n])
			downloaded += int64(n)
			if onProgress != nil {
				onProgress(downloaded, total)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// LookupSHA256 parses a standard sha256sum / shasum -a 256 manifest for assetName.
func LookupSHA256(sumsFilePath, assetName string) (string, error) {
	f, err := os.Open(sumsFilePath)
	if err != nil {
		return "", fmt.Errorf("open checksums: %w", err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		hash := strings.TrimSpace(fields[0])
		name := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
		if name == assetName {
			if len(hash) != 64 {
				return "", fmt.Errorf("invalid SHA-256 entry for %s", assetName)
			}
			return strings.ToLower(hash), nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("read checksums: %w", err)
	}
	return "", fmt.Errorf("checksum entry for %s not found in SHA256SUMS.txt", assetName)
}

func (c *Client) applyArchiveBinary(check *CheckResult, archivePath, hash, tmpDir string) (*ApplyResult, error) {
	goos, _ := c.effectivePlatform()
	wantBin := "mote"
	if goos == "windows" {
		wantBin = "mote.exe"
	}

	extractedBin := filepath.Join(tmpDir, wantBin)
	lower := strings.ToLower(archivePath)
	switch {
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		if err := extractBinaryFromTarGz(archivePath, wantBin, extractedBin); err != nil {
			return nil, err
		}
	case strings.HasSuffix(lower, ".zip"):
		if err := extractBinaryFromZip(archivePath, wantBin, extractedBin); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported archive format: %s", filepath.Base(archivePath))
	}

	targetPath := strings.TrimSpace(c.ExecPath)
	if targetPath == "" {
		return nil, fmt.Errorf("cannot determine current executable path")
	}
	if err := replaceExecutableAtomic(targetPath, extractedBin, goos); err != nil {
		return nil, err
	}

	return &ApplyResult{
		PreviousVersion: check.CurrentVersion,
		NewVersion:      check.LatestVersion,
		Method:          ApplyMethodBinary,
		TargetPath:      targetPath,
		SHA256:          hash,
		RelaunchNeeded:  true,
	}, nil
}

func extractBinaryFromTarGz(archivePath, wantName, destPath string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if path.Base(strings.ReplaceAll(hdr.Name, "\\", "/")) == wantName {
			return copyStreamToFile(tr, destPath, 0o755)
		}
	}
	return fmt.Errorf("archive %s did not contain %q", filepath.Base(archivePath), wantName)
}

func extractBinaryFromZip(archivePath, wantName, destPath string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer zr.Close()

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if path.Base(strings.ReplaceAll(f.Name, "\\", "/")) == wantName {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			err = copyStreamToFile(rc, destPath, 0o755)
			_ = rc.Close()
			return err
		}
	}
	return fmt.Errorf("archive %s did not contain %q", filepath.Base(archivePath), wantName)
}

func copyStreamToFile(r io.Reader, destPath string, mode os.FileMode) error {
	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, r); err != nil {
		_ = out.Close()
		_ = os.Remove(destPath)
		return err
	}
	if mode != 0 {
		// OpenFile ignores mode when destPath already exists (e.g. os.CreateTemp's 0600 file),
		// and umask may restrict newly created files. Explicitly apply the requested mode.
		if err := out.Chmod(mode); err != nil {
			_ = out.Close()
			_ = os.Remove(destPath)
			return err
		}
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(destPath)
		return err
	}
	return out.Close()
}

func replaceExecutableAtomic(targetPath, newBinPath, goos string) error {
	targetMode := os.FileMode(0o755)
	if info, statErr := os.Stat(targetPath); statErr == nil {
		if perm := info.Mode().Perm(); perm&0o111 != 0 {
			targetMode = perm | 0o700
		}
	}

	dir := filepath.Dir(targetPath)
	tmpFile, err := os.CreateTemp(dir, ".mote-upgrade-*.tmp")
	if err != nil {
		return fmt.Errorf("cannot write to %s (permission denied or read-only): %w", dir, err)
	}
	stagedPath := tmpFile.Name()
	_ = tmpFile.Close()

	src, err := os.Open(newBinPath)
	if err != nil {
		_ = os.Remove(stagedPath)
		return err
	}
	err = copyStreamToFile(src, stagedPath, targetMode)
	_ = src.Close()
	if err != nil {
		_ = os.Remove(stagedPath)
		return fmt.Errorf("stage replacement binary: %w", err)
	}

	if goos == "windows" {
		backupPath := targetPath + ".old"
		_ = os.Remove(backupPath)
		if err := os.Rename(targetPath, backupPath); err != nil {
			_ = os.Remove(stagedPath)
			return fmt.Errorf("backup running binary: %w", err)
		}
		if err := os.Rename(stagedPath, targetPath); err != nil {
			_ = os.Rename(backupPath, targetPath)
			_ = os.Remove(stagedPath)
			return fmt.Errorf("install replacement binary: %w", err)
		}
		return nil
	}

	if err := os.Rename(stagedPath, targetPath); err != nil {
		_ = os.Remove(stagedPath)
		return fmt.Errorf("replace binary %s: %w", targetPath, err)
	}
	return nil
}

func (c *Client) applyMacOSDMG(ctx context.Context, check *CheckResult, dmgPath, hash string) (*ApplyResult, error) {
	appPath := check.TargetPath
	parentDir := filepath.Dir(appPath)

	// Check if parent directory (e.g. /Applications or ~/Applications) is writable.
	if !isDirWritable(parentDir) {
		savedDMG, err := persistVerifiedInstallerDMG(dmgPath, check.Asset.Name)
		if err != nil {
			return nil, fmt.Errorf("save verified installer: %w", err)
		}
		openFn := c.OpenDMGFn
		if openFn == nil {
			openFn = func(p string) error {
				return exec.Command("open", p).Start()
			}
		}
		if err := openFn(savedDMG); err != nil {
			return nil, fmt.Errorf("open installer %s: %w", savedDMG, err)
		}
		return &ApplyResult{
			PreviousVersion: check.CurrentVersion,
			NewVersion:      check.LatestVersion,
			Method:          ApplyMethodDMGOpened,
			TargetPath:      appPath,
			InstallerPath:   savedDMG,
			SHA256:          hash,
			RelaunchNeeded:  false,
		}, nil
	}

	mountDir, err := os.MkdirTemp("", "mote-dmg-mount-*")
	if err != nil {
		return nil, fmt.Errorf("create mount dir: %w", err)
	}
	defer os.RemoveAll(mountDir)

	attachCmd := exec.CommandContext(ctx, "hdiutil", "attach", dmgPath, "-readonly", "-nobrowse", "-mountpoint", mountDir)
	if out, err := attachCmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("mount update disk image: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	defer func() {
		_ = exec.Command("hdiutil", "detach", mountDir, "-force").Run()
	}()

	srcApp := filepath.Join(mountDir, "Mote.app")
	if info, err := os.Stat(srcApp); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("update disk image does not contain Mote.app")
	}

	pid := os.Getpid()
	stagedApp := filepath.Join(parentDir, fmt.Sprintf(".Mote.app.new.%d", pid))
	backupApp := filepath.Join(parentDir, fmt.Sprintf(".Mote.app.old.%d", pid))
	_ = os.RemoveAll(stagedApp)
	_ = os.RemoveAll(backupApp)

	dittoCmd := exec.CommandContext(ctx, "ditto", srcApp, stagedApp)
	if out, err := dittoCmd.CombinedOutput(); err != nil {
		_ = os.RemoveAll(stagedApp)
		return nil, fmt.Errorf("copy updated Mote.app: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	// Verify the new bundle contains the executable before swapping.
	// Electron macOS bundles ship Contents/MacOS/Mote (and Contents/Resources/bin/mote-sidecar),
	// while legacy single-binary bundles ship Contents/MacOS/mote. Accept either so
	// case-sensitive APFS volumes never fail verification.
	if !hasMacOSBundleExecutable(stagedApp) {
		_ = os.RemoveAll(stagedApp)
		return nil, fmt.Errorf("updated Mote.app is missing Contents/MacOS/Mote executable")
	}

	// Atomic two-step bundle swap with automatic rollback on error.
	if err := os.Rename(appPath, backupApp); err != nil {
		_ = os.RemoveAll(stagedApp)
		return nil, fmt.Errorf("move current Mote.app aside: %w", err)
	}
	if err := os.Rename(stagedApp, appPath); err != nil {
		_ = os.Rename(backupApp, appPath)
		_ = os.RemoveAll(stagedApp)
		return nil, fmt.Errorf("activate updated Mote.app: %w", err)
	}
	_ = os.RemoveAll(backupApp)

	return &ApplyResult{
		PreviousVersion: check.CurrentVersion,
		NewVersion:      check.LatestVersion,
		Method:          ApplyMethodAppBundle,
		TargetPath:      appPath,
		SHA256:          hash,
		RelaunchNeeded:  true,
	}, nil
}

// hasMacOSBundleExecutable reports whether appDir contains a regular executable
// at Contents/MacOS/Mote (Electron) or Contents/MacOS/mote (standalone).
func hasMacOSBundleExecutable(appDir string) bool {
	for _, name := range []string{"Mote", "mote"} {
		p := filepath.Join(appDir, "Contents", "MacOS", name)
		info, err := os.Stat(p)
		if err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

func isDirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".mote-write-check-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func persistVerifiedInstallerDMG(srcDMG, assetName string) (string, error) {
	home, err := os.UserHomeDir()
	destDir := os.TempDir()
	if err == nil && home != "" {
		dl := filepath.Join(home, "Downloads")
		if info, statErr := os.Stat(dl); statErr == nil && info.IsDir() && isDirWritable(dl) {
			destDir = dl
		}
	}
	destPath := filepath.Join(destDir, filepath.Base(assetName))
	src, err := os.Open(srcDMG)
	if err != nil {
		return "", err
	}
	defer src.Close()
	if err := copyStreamToFile(src, destPath, 0o644); err != nil {
		return "", err
	}
	return destPath, nil
}

// Relaunch schedules a detached restart of the updated Mote application shortly after
// the caller quits (allowing the current process to release single-instance locks and SQLite WAL).
func Relaunch(targetPath string, flavor InstallFlavor) error {
	clean := filepath.Clean(strings.TrimSpace(targetPath))
	if clean == "" || clean == "." {
		return fmt.Errorf("missing relaunch target path")
	}
	if runtime.GOOS == "windows" {
		cmd := exec.Command("cmd", "/C", "ping 127.0.0.1 -n 2 > nul && start \"\" \""+clean+"\"")
		detachRelaunchCommand(cmd)
		return cmd.Start()
	}
	pidStr := fmt.Sprintf("%d", os.Getpid())
	if runtime.GOOS == "darwin" && flavor == FlavorDesktopApp {
		cmd := exec.Command("/bin/sh", "-c",
			`pid="$1"; app="$2"; i=0; while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i+1)); done; sleep 0.15; open -n "$app" || open "$app"`,
			"_", pidStr, clean)
		detachRelaunchCommand(cmd)
		return cmd.Start()
	}
	cmd := exec.Command("/bin/sh", "-c",
		`pid="$1"; exe="$2"; i=0; while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i+1)); done; sleep 0.15; exec "$exe"`,
		"_", pidStr, clean)
	detachRelaunchCommand(cmd)
	return cmd.Start()
}

// --- Local Update Check Cooldown State (<data_dir>/update_state.json) ---

// State records the timestamp of the last automatic background check so Mote
// stays gentle on GitHub's unauthenticated REST API rate limits.
type State struct {
	LastCheckedUnix int64  `json:"last_checked_unix"`
	LastLatestTag   string `json:"last_latest_tag,omitempty"`
}

// StatePath returns <data_dir>/update_state.json.
func StatePath(dataDir string) string {
	return filepath.Join(dataDir, "update_state.json")
}

// LoadState reads <data_dir>/update_state.json if present.
func LoadState(dataDir string) State {
	if strings.TrimSpace(dataDir) == "" {
		return State{}
	}
	raw, err := os.ReadFile(StatePath(dataDir))
	if err != nil || len(raw) == 0 {
		return State{}
	}
	var st State
	if json.Unmarshal(raw, &st) != nil {
		return State{}
	}
	return st
}

// SaveState atomically persists State to <data_dir>/update_state.json.
func SaveState(dataDir string, st State) error {
	if strings.TrimSpace(dataDir) == "" {
		return nil
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	tmp, err := os.CreateTemp(dataDir, ".update-state-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	_ = tmp.Close()
	if err := os.Rename(tmpName, StatePath(dataDir)); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// AutoCheckDisabled reports whether MOTE_NO_UPDATE_CHECK is set to a truthy value.
func AutoCheckDisabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(EnvNoUpdateCheck)))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

// ShouldAutoCheck reports whether enough time has passed since the last check.
func ShouldAutoCheck(dataDir string, now time.Time, interval time.Duration) bool {
	if AutoCheckDisabled() {
		return false
	}
	if interval <= 0 {
		interval = DefaultCheckInterval
	}
	st := LoadState(dataDir)
	if st.LastCheckedUnix <= 0 {
		return true
	}
	return now.Sub(time.Unix(st.LastCheckedUnix, 0)) >= interval
}
