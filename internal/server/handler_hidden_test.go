package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

func TestHTTPVisibilityFilteringAndMutations(t *testing.T) {
	_, ts := setupTestServer(t)

	postJSON := func(path string, payload any) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		resp, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	patchJSON := func(path string, payload any) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPatch, ts.URL+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("PATCH %s: %v", path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	getJSON := func(path string) (int, map[string]any) {
		t.Helper()
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	// Create hidden folder + note inside it + visible note at root.
	code, folder := postJSON("/api/v1/folders", map[string]any{"name": "Vault", "hidden": true})
	if code != http.StatusCreated || folder["hidden"] != true || folder["effective_hidden"] != true {
		t.Fatalf("POST /api/v1/folders hidden failed: %d %+v", code, folder)
	}
	folderID := folder["id"].(string)

	code, gotFolder := getJSON("/api/v1/folders/" + folderID)
	if code != http.StatusOK || gotFolder["hidden"] != true || gotFolder["hidden_at"] == nil {
		t.Fatalf("GET /api/v1/folders/{id} failed: %d %+v", code, gotFolder)
	}

	code, hiddenNote := postJSON("/api/v1/notes", map[string]any{
		"title":     "Hidden Entry",
		"content":   "secret keyword alpha",
		"folder_id": folderID,
	})
	if code != http.StatusCreated || hiddenNote["effective_hidden"] != true || hiddenNote["hidden"] != false {
		t.Fatalf("POST hidden note unexpected: %d %+v", code, hiddenNote)
	}
	code, visibleNote := postJSON("/api/v1/notes", map[string]any{
		"title":   "Visible Entry",
		"content": "public keyword alpha",
	})
	if code != http.StatusCreated || visibleNote["effective_hidden"] != false {
		t.Fatalf("POST visible note unexpected: %d %+v", code, visibleNote)
	}

	// Default list returns all (2 notes); ?hidden=exclude returns 1; ?hidden=only returns 1; invalid returns 400.
	code, allRes := getJSON("/api/v1/notes")
	if code != http.StatusOK || int(allRes["total"].(float64)) != 2 {
		t.Fatalf("GET /api/v1/notes default expected 2, got %d %+v", code, allRes)
	}
	code, exclRes := getJSON("/api/v1/notes?hidden=exclude")
	if code != http.StatusOK || int(exclRes["total"].(float64)) != 1 {
		t.Fatalf("GET /api/v1/notes?hidden=exclude expected 1, got %d %+v", code, exclRes)
	}
	code, onlyRes := getJSON("/api/v1/notes?hidden=only")
	if code != http.StatusOK || int(onlyRes["total"].(float64)) != 1 {
		t.Fatalf("GET /api/v1/notes?hidden=only expected 1, got %d %+v", code, onlyRes)
	}
	code, _ = getJSON("/api/v1/notes?hidden=invalid")
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid hidden query param, got %d", code)
	}

	// Search endpoint honors ?hidden=exclude and ?hidden=only.
	code, sExcl := getJSON("/api/v1/search?q=alpha&hidden=exclude")
	if code != http.StatusOK || len(sExcl["results"].([]any)) != 1 {
		t.Fatalf("GET /api/v1/search?hidden=exclude expected 1 hit, got %d %+v", code, sExcl)
	}
	code, sOnly := getJSON("/api/v1/search?q=alpha&hidden=only")
	if code != http.StatusOK || len(sOnly["results"].([]any)) != 1 {
		t.Fatalf("GET /api/v1/search?hidden=only expected 1 hit, got %d %+v", code, sOnly)
	}

	// PATCH folder hidden=false unhides both folder and its child note.
	code, unhidFolder := patchJSON("/api/v1/folders/"+folderID, map[string]any{"hidden": false})
	if code != http.StatusOK || unhidFolder["hidden"] != false || unhidFolder["effective_hidden"] != false {
		t.Fatalf("PATCH unhide folder failed: %d %+v", code, unhidFolder)
	}
	code, onlyAfter := getJSON("/api/v1/notes?hidden=only")
	if code != http.StatusOK || int(onlyAfter["total"].(float64)) != 0 {
		t.Fatalf("expected 0 hidden notes after unhiding folder, got %d %+v", code, onlyAfter)
	}
}
