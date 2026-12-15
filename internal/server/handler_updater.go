package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/updater"
)

// UpdateStatusDTO is returned by GET /api/v1/update/status and POST /api/v1/update/*.
type UpdateStatusDTO struct {
	State           string `json:"state"` // idle | checking | available | up_to_date | downloading | ready | error
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
	ReleaseNotes    string `json:"release_notes,omitempty"`
	ReleaseURL      string `json:"release_url,omitempty"`
	AssetName       string `json:"asset_name,omitempty"`
	TargetPath      string `json:"target_path,omitempty"`
	Flavor          string `json:"flavor,omitempty"`
	Method          string `json:"method,omitempty"`
	DownloadedBytes int64  `json:"downloaded_bytes,omitempty"`
	TotalBytes      int64  `json:"total_bytes,omitempty"`
	Percent         int    `json:"percent,omitempty"`
	RelaunchNeeded  bool   `json:"relaunch_needed,omitempty"`
	InstallerPath   string `json:"installer_path,omitempty"`
	Error           string `json:"error,omitempty"`
	LastCheckedAt   int64  `json:"last_checked_at,omitempty"`
}

type serverUpdaterState struct {
	mu          sync.Mutex
	dto         UpdateStatusDTO
	client      *updater.Client
	lastCheck   *updater.CheckResult
	lastApply   *updater.ApplyResult
	downloading bool
}

func (s *Server) updaterClient() *updater.Client {
	s.updater.mu.Lock()
	defer s.updater.mu.Unlock()
	if s.updater.client == nil {
		s.updater.client = updater.NewClient(s.version, false)
	}
	return s.updater.client
}

// SetUpdaterClientForTest overrides the updater client in unit tests.
func (s *Server) SetUpdaterClientForTest(c *updater.Client) {
	s.updater.mu.Lock()
	defer s.updater.mu.Unlock()
	s.updater.client = c
}

func (s *Server) snapshotUpdateStatus() UpdateStatusDTO {
	s.updater.mu.Lock()
	defer s.updater.mu.Unlock()
	dto := s.updater.dto
	if dto.State == "" {
		dto.State = "idle"
	}
	if dto.CurrentVersion == "" {
		dto.CurrentVersion = s.version
	}
	return dto
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.snapshotUpdateStatus())
}

func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	// Respect the 6-hour cooldown & MOTE_NO_UPDATE_CHECK when called by automatic startup checks.
	autoMode := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("auto")), "1") ||
		strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("auto")), "true")
	if autoMode {
		s.updater.mu.Lock()
		busy := s.updater.downloading || s.updater.dto.State == "ready"
		s.updater.mu.Unlock()
		if busy {
			writeJSON(w, http.StatusOK, s.snapshotUpdateStatus())
			return
		}
		dataDir := ""
		if s.cfg != nil {
			dataDir = s.cfg.DataDir
		}
		if !updater.ShouldAutoCheck(dataDir, time.Now(), updater.DefaultCheckInterval) {
			writeJSON(w, http.StatusOK, s.snapshotUpdateStatus())
			return
		}
	}

	client := s.updaterClient()
	s.updater.mu.Lock()
	s.updater.dto.State = "checking"
	s.updater.dto.CurrentVersion = s.version
	s.updater.dto.Error = ""
	s.updater.mu.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	res, err := client.Check(ctx, "")
	now := time.Now()
	if err != nil {
		s.updater.mu.Lock()
		s.updater.dto.State = "error"
		s.updater.dto.Error = err.Error()
		s.updater.dto.LastCheckedAt = now.UnixMilli()
		dto := s.updater.dto
		s.updater.mu.Unlock()
		writeJSON(w, http.StatusOK, dto)
		return
	}

	if s.cfg != nil && s.cfg.DataDir != "" {
		st := updater.LoadState(s.cfg.DataDir)
		st.LastCheckedUnix = now.Unix()
		st.LastLatestTag = res.LatestVersion
		_ = updater.SaveState(s.cfg.DataDir, st)
	}

	s.updater.mu.Lock()
	s.updater.lastCheck = res
	s.updater.dto = UpdateStatusDTO{
		State:           "up_to_date",
		CurrentVersion:  res.CurrentVersion,
		LatestVersion:   res.LatestVersion,
		UpdateAvailable: res.UpdateAvailable,
		AssetName:       res.AssetName(),
		TargetPath:      res.TargetPath,
		Flavor:          string(res.Flavor),
		LastCheckedAt:   now.UnixMilli(),
	}
	if res.UpdateAvailable {
		s.updater.dto.State = "available"
	}
	if res.Release != nil {
		s.updater.dto.ReleaseNotes = res.Release.Body
		s.updater.dto.ReleaseURL = res.Release.HTMLURL
	}
	dto := s.updater.dto
	s.updater.mu.Unlock()

	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleUpdateDownload(w http.ResponseWriter, r *http.Request) {
	s.updater.mu.Lock()
	if s.updater.downloading {
		dto := s.updater.dto
		s.updater.mu.Unlock()
		writeJSON(w, http.StatusOK, dto)
		return
	}
	check := s.updater.lastCheck
	if check == nil || !check.UpdateAvailable {
		s.updater.mu.Unlock()
		writeErrorJSON(w, http.StatusBadRequest, "no_update", "check for updates first; no pending update available")
		return
	}
	s.updater.downloading = true
	s.updater.dto.State = "downloading"
	s.updater.dto.DownloadedBytes = 0
	s.updater.dto.TotalBytes = 0
	s.updater.dto.Percent = 0
	s.updater.dto.Error = ""
	dto := s.updater.dto
	s.updater.mu.Unlock()

	client := s.updaterClient()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		applied, err := client.Apply(ctx, check, func(downloaded, total int64) {
			s.updater.mu.Lock()
			s.updater.dto.DownloadedBytes = downloaded
			s.updater.dto.TotalBytes = total
			if total > 0 {
				pct := int((downloaded * 100) / total)
				if pct > 100 {
					pct = 100
				}
				s.updater.dto.Percent = pct
			}
			s.updater.mu.Unlock()
		})

		s.updater.mu.Lock()
		defer s.updater.mu.Unlock()
		s.updater.downloading = false
		if err != nil {
			s.updater.dto.State = "error"
			s.updater.dto.Error = err.Error()
			return
		}
		s.updater.lastApply = applied
		s.updater.dto.State = "ready"
		s.updater.dto.Percent = 100
		if applied != nil {
			s.updater.dto.RelaunchNeeded = applied.RelaunchNeeded
			s.updater.dto.InstallerPath = applied.InstallerPath
			if applied.TargetPath != "" {
				s.updater.dto.TargetPath = applied.TargetPath
			}
			s.updater.dto.Method = string(applied.Method)
		}
	}()

	writeJSON(w, http.StatusAccepted, dto)
}

func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ManagedByHost bool `json:"managed_by_host"`
	}
	if r.Body != nil {
		if raw, err := io.ReadAll(io.LimitReader(r.Body, 4096)); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
			_ = json.Unmarshal(raw, &req)
		}
	}

	s.updater.mu.Lock()
	applied := s.updater.lastApply
	check := s.updater.lastCheck
	dto := s.updater.dto
	s.updater.mu.Unlock()

	if applied == nil || check == nil {
		writeErrorJSON(w, http.StatusBadRequest, "not_ready", "no downloaded update ready to apply")
		return
	}
	if applied.RelaunchNeeded && !req.ManagedByHost {
		if err := updater.Relaunch(applied.TargetPath, check.Flavor); err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "relaunch_failed", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, dto)
}
