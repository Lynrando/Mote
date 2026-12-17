package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/syncfolder"
)

func TestHiddenSyncRelayCLICommands(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()

	const tok = "tok_cli_relay_secret_001"
	peerMux := http.NewServeMux()
	peerMux.HandleFunc("GET /api/v1/relay/pull", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+tok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ops":[],"next_cursor":0,"has_more":false}`))
	})
	peerMux.HandleFunc("POST /api/v1/relay/push", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"applied":0,"cursor":0}`))
	})
	peerMux.HandleFunc("POST /api/v1/relay/revoke", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	peerSrv := httptest.NewServer(peerMux)
	defer peerSrv.Close()

	runCLI := func(stdin string, args ...string) (string, error) {
		var out, errOut bytes.Buffer
		runner := &Runner{
			In:     strings.NewReader(stdin),
			Out:    &out,
			ErrOut: &errOut,
		}
		fullArgs := append([]string{"--direct", "--data", dataDir}, args...)
		err := runner.Run(ctx, fullArgs)
		return out.String(), err
	}

	// 1. Default status is disabled.
	out, err := runCLI("", "--json", "sync", "relay")
	if err != nil {
		t.Fatalf("sync relay status: %v", err)
	}
	var st syncfolder.RelayStatus
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("decode relay status: %v (%s)", err, out)
	}
	if st.Enabled {
		t.Fatalf("expected disabled initially, got %+v", st)
	}

	// 2. Connect using --token-stdin (never echo token to stdout).
	out, err = runCLI(tok+"\n", "--json", "sync", "relay", "set", peerSrv.URL, "--token-stdin", "--mode", "merge")
	if err != nil {
		t.Fatalf("sync relay set: %v", err)
	}
	if strings.Contains(out, tok) {
		t.Fatalf("CLI output must never contain relay token")
	}
	var connRes syncfolder.RelayConnectResult
	if err := json.Unmarshal([]byte(out), &connRes); err != nil {
		t.Fatalf("decode connect result: %v (%s)", err, out)
	}
	if !connRes.Status.Enabled || connRes.Status.Endpoint != peerSrv.URL {
		t.Fatalf("unexpected connect result: %+v", connRes)
	}

	// 3. Sync now.
	if _, err := runCLI("", "sync", "relay", "now"); err != nil {
		t.Fatalf("sync relay now: %v", err)
	}

	// 4. Disconnect.
	if _, err := runCLI("", "sync", "relay", "off"); err != nil {
		t.Fatalf("sync relay off: %v", err)
	}
	out, err = runCLI("", "--json", "sync", "relay", "status")
	if err != nil {
		t.Fatalf("sync relay status after off: %v", err)
	}
	_ = json.Unmarshal([]byte(out), &st)
	if st.Enabled {
		t.Fatalf("expected disabled after off, got %+v", st)
	}
}
