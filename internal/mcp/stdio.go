package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// StdioConfig configures the `mote mcp` stdio-to-Streamable-HTTP bridge.
type StdioConfig struct {
	ServerURL  string
	Token      string
	DeviceID   string
	HTTPClient *http.Client
}

// RunStdioBridge reads newline-delimited JSON-RPC 2.0 messages from in, forwards them to
// `<ServerURL>/mcp`, and writes single-line JSON-RPC responses to out.
// Diagnostics (if any) are written strictly to errOut so stdout stays clean JSON-RPC.
func RunStdioBridge(ctx context.Context, cfg StdioConfig, in io.Reader, out io.Writer, errOut io.Writer) error {
	serverURL := strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	if serverURL == "" {
		serverURL = "http://127.0.0.1:5230"
	}
	endpoint := serverURL + "/mcp"

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}

	reader := bufio.NewReaderSize(in, 64*1024)
	var sessionID string

	defer func() {
		if sessionID == "" {
			return
		}
		delCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(delCtx, http.MethodDelete, endpoint, nil)
		if err != nil {
			return
		}
		req.Header.Set(HeaderSessionID, sessionID)
		if cfg.Token != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.Token)
		}
		if cfg.DeviceID != "" {
			req.Header.Set("X-Mote-Device-Id", cfg.DeviceID)
		}
		resp, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		line, readErr := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			respLine, newSID, fwdErr := forwardLine(ctx, client, endpoint, cfg.Token, cfg.DeviceID, sessionID, trimmed)
			if newSID != "" {
				sessionID = newSID
			}
			if fwdErr != nil {
				if errOut != nil {
					_, _ = fmt.Fprintf(errOut, "mote mcp: %v\n", fwdErr)
				}
				// If incoming message had a JSON-RPC id, reply with JSON-RPC internal error so client doesn't stall.
				var probe struct {
					ID json.RawMessage `json:"id"`
				}
				if json.Unmarshal(trimmed, &probe) == nil && len(probe.ID) > 0 && string(probe.ID) != "null" {
					errPayload, _ := json.Marshal(errorResp(probe.ID, ErrCodeInternalError, fwdErr.Error()))
					if _, wErr := out.Write(append(errPayload, '\n')); wErr != nil {
						return wErr
					}
				}
			} else if len(respLine) > 0 {
				var compact bytes.Buffer
				if err := json.Compact(&compact, respLine); err == nil {
					respLine = compact.Bytes()
				}
				if _, wErr := out.Write(append(respLine, '\n')); wErr != nil {
					return wErr
				}
			}
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

func forwardLine(
	ctx context.Context,
	client *http.Client,
	endpoint, token, deviceID, sessionID string,
	payload []byte,
) (respBody []byte, nextSessionID string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if deviceID != "" {
		req.Header.Set("X-Mote-Device-Id", deviceID)
	}
	if sessionID != "" {
		req.Header.Set(HeaderSessionID, sessionID)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("request to %s failed: %w", endpoint, err)
	}
	defer resp.Body.Close()

	nextSessionID = strings.TrimSpace(resp.Header.Get(HeaderSessionID))
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMCPBodyBytes))
	if err != nil {
		return nil, nextSessionID, err
	}

	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		return nil, nextSessionID, nil
	}
	if resp.StatusCode >= 400 {
		trimmed := bytes.TrimSpace(body)
		// If server already returned a valid JSON-RPC error object, pass it through cleanly.
		if len(trimmed) > 0 && trimmed[0] == '{' && bytes.Contains(trimmed, []byte(`"jsonrpc"`)) {
			return trimmed, nextSessionID, nil
		}
		return nil, nextSessionID, fmt.Errorf("server returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(trimmed)))
	}
	return bytes.TrimSpace(body), nextSessionID, nil
}
