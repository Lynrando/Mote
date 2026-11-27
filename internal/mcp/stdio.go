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

var (
	errHTTPTransport    = errors.New("mcp http transport unreachable")
	errSessionNotFound  = errors.New("mcp session not found")
)

// StdioConfig configures the `mote mcp` stdio-to-Streamable-HTTP bridge.
type StdioConfig struct {
	ServerURL  string
	Token      string
	HTTPClient *http.Client
}

// StdioAutoConfig configures `mote mcp` automatic dual-mode routing:
// forward to a live local HTTP /mcp server when running (for live SSE desktop sync),
// or lazily open an in-process SQLite WAL Engine when offline (including mid-session app shutdown).
type StdioAutoConfig struct {
	ResolveServerURL func(ctx context.Context) (string, bool)
	OpenDirectEngine func(ctx context.Context) (*Engine, func(), error)
	Token            string
	HTTPClient       *http.Client
}

// RunStdioDirect reads newline-delimited JSON-RPC 2.0 messages from in, processes them in-process
// via engine.HandleMessage (zero HTTP/network dependency), and writes single-line responses to out.
func RunStdioDirect(ctx context.Context, engine *Engine, in io.Reader, out io.Writer, errOut io.Writer) error {
	if engine == nil {
		return fmt.Errorf("mcp engine is required")
	}
	reader := bufio.NewReaderSize(in, 64*1024)
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		line, readErr := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			respBytes := engine.HandleMessage(ctx, trimmed)
			if len(respBytes) > 0 {
				if err := writeCompactJSONLine(out, respBytes); err != nil {
					return err
				}
			}
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			if errOut != nil {
				_, _ = fmt.Fprintf(errOut, "mote mcp: read error: %v\n", readErr)
			}
			return readErr
		}
	}
}

// RunStdioAuto reads newline-delimited JSON-RPC 2.0 messages from in and routes each message:
// 1. If a local Mote HTTP server is reachable, forwards to <server>/mcp (live SSE sync).
// 2. If no local server is running (or it stops mid-session), lazily opens a local SQLite WAL
//    Engine via OpenDirectEngine and handles the message in-process.
// All opened resources (HTTP MCP session and direct SQLite handle) are released cleanly on exit.
func RunStdioAuto(ctx context.Context, cfg StdioAutoConfig, in io.Reader, out io.Writer, errOut io.Writer) error {
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}

	reader := bufio.NewReaderSize(in, 64*1024)
	var (
		activeURL     string
		sessionID     string
		directEngine  *Engine
		directCleanup func()
	)

	defer func() {
		if directCleanup != nil {
			directCleanup()
		}
		if sessionID != "" && activeURL != "" {
			closeHTTPSession(client, activeURL+"/mcp", cfg.Token, sessionID)
		}
	}()

	ensureDirect := func() (*Engine, error) {
		if directEngine != nil {
			return directEngine, nil
		}
		if cfg.OpenDirectEngine == nil {
			return nil, fmt.Errorf("local direct engine opener is not configured")
		}
		eng, cleanup, err := cfg.OpenDirectEngine(ctx)
		if err != nil {
			return nil, err
		}
		directEngine = eng
		directCleanup = cleanup
		return directEngine, nil
	}

	tryForward := func(payload []byte) (handled bool, respLine []byte, hardErr error) {
		if activeURL == "" && cfg.ResolveServerURL != nil {
			if resolved, ok := cfg.ResolveServerURL(ctx); ok {
				activeURL = strings.TrimRight(strings.TrimSpace(resolved), "/")
				sessionID = ""
			}
		}
		if activeURL == "" {
			return false, nil, nil
		}

		resp, newSID, err := forwardLine(ctx, client, activeURL+"/mcp", cfg.Token, sessionID, payload)
		if err == nil {
			if newSID != "" {
				sessionID = newSID
			}
			return true, resp, nil
		}

		if errors.Is(err, errSessionNotFound) {
			sessionID = ""
			resp, newSID, err = forwardLine(ctx, client, activeURL+"/mcp", cfg.Token, "", payload)
			if err == nil {
				if newSID != "" {
					sessionID = newSID
				}
				return true, resp, nil
			}
		}

		if errors.Is(err, errHTTPTransport) {
			prevURL := activeURL
			activeURL = ""
			sessionID = ""
			// Re-probe once in case the local desktop server restarted on a new port.
			if cfg.ResolveServerURL != nil {
				if resolved, ok := cfg.ResolveServerURL(ctx); ok {
					nextURL := strings.TrimRight(strings.TrimSpace(resolved), "/")
					if nextURL != "" && nextURL != prevURL {
						resp, newSID, retryErr := forwardLine(ctx, client, nextURL+"/mcp", cfg.Token, "", payload)
						if retryErr == nil {
							activeURL = nextURL
							if newSID != "" {
								sessionID = newSID
							}
							return true, resp, nil
						}
					}
				}
			}
			return false, nil, nil
		}

		// Server is reachable but returned a hard non-transport error (e.g., 401/500).
		return true, nil, err
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		line, readErr := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			handled, respLine, fwdErr := tryForward(trimmed)
			if handled {
				if fwdErr != nil {
					if err := writeBridgeError(out, errOut, trimmed, fwdErr); err != nil {
						return err
					}
				} else if len(respLine) > 0 {
					if err := writeCompactJSONLine(out, respLine); err != nil {
						return err
					}
				}
			} else {
				eng, err := ensureDirect()
				if err != nil {
					if wErr := writeBridgeError(out, errOut, trimmed, err); wErr != nil {
						return wErr
					}
				} else if respBytes := eng.HandleMessage(ctx, trimmed); len(respBytes) > 0 {
					if wErr := writeCompactJSONLine(out, respBytes); wErr != nil {
						return wErr
					}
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

// RunStdioBridge reads newline-delimited JSON-RPC 2.0 messages from in, forwards them to
// `<ServerURL>/mcp`, and writes single-line JSON-RPC responses to out.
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
		closeHTTPSession(client, endpoint, cfg.Token, sessionID)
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
			respLine, newSID, fwdErr := forwardLine(ctx, client, endpoint, cfg.Token, sessionID, trimmed)
			if newSID != "" {
				sessionID = newSID
			}
			if fwdErr != nil {
				if err := writeBridgeError(out, errOut, trimmed, fwdErr); err != nil {
					return err
				}
			} else if len(respLine) > 0 {
				if err := writeCompactJSONLine(out, respLine); err != nil {
					return err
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

func closeHTTPSession(client *http.Client, endpoint, token, sessionID string) {
	delCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(delCtx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return
	}
	req.Header.Set(HeaderSessionID, sessionID)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}

func writeCompactJSONLine(out io.Writer, raw []byte) error {
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err == nil {
		raw = compact.Bytes()
	}
	_, err := out.Write(append(raw, '\n'))
	return err
}

func writeBridgeError(out, errOut io.Writer, rawReq []byte, fwdErr error) error {
	if errOut != nil {
		_, _ = fmt.Fprintf(errOut, "mote mcp: %v\n", fwdErr)
	}
	var probe struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(rawReq, &probe) == nil && len(probe.ID) > 0 && string(probe.ID) != "null" {
		errPayload, _ := json.Marshal(errorResp(probe.ID, ErrCodeInternalError, fwdErr.Error()))
		_, wErr := out.Write(append(errPayload, '\n'))
		return wErr
	}
	return nil
}

func forwardLine(
	ctx context.Context,
	client *http.Client,
	endpoint, token, sessionID string,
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
	if sessionID != "" {
		req.Header.Set(HeaderSessionID, sessionID)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("%w: request to %s failed: %v", errHTTPTransport, endpoint, err)
	}
	defer resp.Body.Close()

	nextSessionID = strings.TrimSpace(resp.Header.Get(HeaderSessionID))
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMCPBodyBytes))
	if err != nil {
		return nil, nextSessionID, fmt.Errorf("%w: read response from %s failed: %v", errHTTPTransport, endpoint, err)
	}

	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		return nil, nextSessionID, nil
	}
	if resp.StatusCode == http.StatusNotFound && bytes.Contains(body, []byte(`"session_not_found"`)) {
		return nil, "", errSessionNotFound
	}
	if resp.StatusCode >= 400 {
		trimmed := bytes.TrimSpace(body)
		if len(trimmed) > 0 && trimmed[0] == '{' && bytes.Contains(trimmed, []byte(`"jsonrpc"`)) {
			return trimmed, nextSessionID, nil
		}
		return nil, nextSessionID, fmt.Errorf("server returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(trimmed)))
	}
	return bytes.TrimSpace(body), nextSessionID, nil
}
