package desktop_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/desktop"
)

func TestBaseURLForAddr(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1:5230": "http://127.0.0.1:5230",
		"0.0.0.0:5230":   "http://127.0.0.1:5230",
		":5230":          "http://127.0.0.1:5230",
		"[::1]:5230":     "http://[::1]:5230",
	}
	for in, want := range cases {
		if got := desktop.BaseURLForAddr(in); got != want {
			t.Errorf("BaseURLForAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProbeExistingServer(t *testing.T) {
	// 1. Valid Mote server
	moteTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/meta" {
			_ = json.NewEncoder(w).Encode(map[string]any{"app": "mote", "mode": "local"})
			return
		}
		http.NotFound(w, r)
	}))
	defer moteTS.Close()

	addr := strings.TrimPrefix(moteTS.URL, "http://")
	gotURL, ok := desktop.ProbeExistingServer(context.Background(), addr)
	if !ok || gotURL != moteTS.URL {
		t.Fatalf("expected existing mote server detected, got ok=%v url=%q", ok, gotURL)
	}

	// 2. Non-Mote server on port -> must return false
	otherTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"app": "other"})
	}))
	defer otherTS.Close()

	if _, ok := desktop.ProbeExistingServer(context.Background(), strings.TrimPrefix(otherTS.URL, "http://")); ok {
		t.Fatal("expected non-mote server to return ok=false")
	}
}
