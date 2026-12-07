package noteops

import (
	"context"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
)

type workspacePrefsLister interface {
	ListWorkspacePrefs(ctx context.Context) ([]model.WorkspacePref, error)
}

type workspacePrefsBatchWriter interface {
	UpsertWorkspacePrefsBatch(ctx context.Context, upserts []model.WorkspacePref, deletes []string) error
}

type workspacePrefsBatchChangedWriter interface {
	UpsertWorkspacePrefsBatchChanged(ctx context.Context, upserts []model.WorkspacePref, deletes []string) (bool, error)
}

// ListWorkspacePrefs returns all persisted synced workspace preferences keyed by preference key.
func (s *Service) ListWorkspacePrefs(ctx context.Context) (map[string]model.WorkspacePref, error) {
	out := make(map[string]model.WorkspacePref)
	lister, ok := s.store.(workspacePrefsLister)
	if !ok {
		return out, nil
	}
	rows, err := lister.ListWorkspacePrefs(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.Key != "" {
			out[row.Key] = row
		}
	}
	return out, nil
}

// ApplyWorkspacePrefChanges persists only workspace preference rows whose ValueJSON actually changed
// (or existed when deleted) inside a single write transaction. Publishes a workspace/prefs upsert SSE
// event only when at least one row changed.
func (s *Service) ApplyWorkspacePrefChanges(ctx context.Context, upserts []model.WorkspacePref, deletes []string) (bool, error) {
	nowMs := s.nowMs()
	var normUpserts []model.WorkspacePref
	for _, pref := range upserts {
		key := strings.TrimSpace(pref.Key)
		if key == "" {
			continue
		}
		pref.Key = key
		if pref.UpdatedAt <= 0 {
			pref.UpdatedAt = nowMs
		}
		normUpserts = append(normUpserts, pref)
	}
	var normDeletes []string
	for _, rawKey := range deletes {
		if key := strings.TrimSpace(rawKey); key != "" {
			normDeletes = append(normDeletes, key)
		}
	}
	if len(normUpserts) == 0 && len(normDeletes) == 0 {
		return false, nil
	}

	var (
		changed bool
		err     error
	)
	switch w := s.store.(type) {
	case workspacePrefsBatchChangedWriter:
		changed, err = w.UpsertWorkspacePrefsBatchChanged(ctx, normUpserts, normDeletes)
	case workspacePrefsBatchWriter:
		existing, lErr := s.ListWorkspacePrefs(ctx)
		if lErr != nil {
			return false, lErr
		}
		var diffUpserts []model.WorkspacePref
		for _, pref := range normUpserts {
			if cur, ok := existing[pref.Key]; ok && cur.ValueJSON == pref.ValueJSON {
				continue
			}
			diffUpserts = append(diffUpserts, pref)
			existing[pref.Key] = pref
		}
		var diffDeletes []string
		for _, key := range normDeletes {
			if _, ok := existing[key]; !ok {
				continue
			}
			diffDeletes = append(diffDeletes, key)
			delete(existing, key)
		}
		if len(diffUpserts) == 0 && len(diffDeletes) == 0 {
			return false, nil
		}
		err = w.UpsertWorkspacePrefsBatch(ctx, diffUpserts, diffDeletes)
		changed = err == nil
	default:
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if changed {
		s.publish("workspace", "prefs", "upsert")
	}
	return changed, nil
}
