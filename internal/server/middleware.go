package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"time"
)

type ctxKey string

const (
	ctxKeyRequestID ctxKey = "request_id"
)

// RequestIDFromContext retrieves the request ID attached by RequestIDMiddleware.
func RequestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(ctxKeyRequestID).(string)
	return id
}

// RecoverMiddleware prevents panics from crashing the server.
func RecoverMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					if logger != nil {
						logger.Error("http panic recovered",
							"panic", rec,
							"path", r.URL.Path,
							"stack", string(debug.Stack()),
						)
					}
					writeErrorJSON(w, http.StatusInternalServerError, "internal_error", "internal server error")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// RequestIDMiddleware attaches a unique X-Request-Id header and context value.
func RequestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := strings.TrimSpace(r.Header.Get("X-Request-Id"))
		if reqID == "" {
			var b [8]byte
			_, _ = rand.Read(b[:])
			reqID = hex.EncodeToString(b[:])
		}
		w.Header().Set("X-Request-Id", reqID)
		ctx := context.WithValue(r.Context(), ctxKeyRequestID, reqID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

func (sr *statusRecorder) Flush() {
	if f, ok := sr.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// LoggingMiddleware records structured HTTP access logs.
func LoggingMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)
			if logger != nil && r.URL.Path != "/healthz" {
				logger.Info("http request",
					"method", r.Method,
					"path", r.URL.Path,
					"status", rec.status,
					"duration_ms", time.Since(start).Milliseconds(),
					"request_id", RequestIDFromContext(r.Context()),
				)
			}
		})
	}
}

// HostGuardMiddleware blocks DNS Rebinding attacks when Mote is bound to a loopback address
// by permitting only Host headers resolving to localhost, 127.0.0.1, or ::1.
func HostGuardMiddleware(enforceLoopback bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if !enforceLoopback {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !isAllowedLoopbackHost(r.Host) {
				writeErrorJSON(w, http.StatusForbidden, "invalid_host", "host header not allowed for loopback listener")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func isAllowedLoopbackHost(hostHeader string) bool {
	h := strings.TrimSpace(hostHeader)
	if h == "" {
		return false
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.Trim(strings.ToLower(h), "[]")
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// CORSMiddleware permits same-origin requests, loopback dev origins (http://localhost:*,
// http://127.0.0.1:*, http://[::1]:*), and explicitly configured MOTE_CORS_ORIGINS.
// Rejects foreign browser origins with 403 and never emits Access-Control-Allow-Origin: *.
func CORSMiddleware(allowedOrigins []string) func(http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		norm := normalizeOrigin(o)
		if norm != "" && norm != "*" {
			allowed[norm] = struct{}{}
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := strings.TrimSpace(r.Header.Get("Origin"))
			if origin == "" {
				if r.Method == http.MethodOptions {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			normOrigin := normalizeOrigin(origin)
			isAllowed := isSameOrigin(normOrigin, r.Host) || isLoopbackOrigin(normOrigin)
			if !isAllowed {
				_, isAllowed = allowed[normOrigin]
			}

			if !isAllowed {
				writeErrorJSON(w, http.StatusForbidden, "origin_not_allowed", "origin is not in CORS allowlist")
				return
			}

			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Mote-Token, Last-Event-ID, Range, Mcp-Session-Id")
			w.Header().Set("Access-Control-Expose-Headers", "ETag, Content-Range, Accept-Ranges, X-Request-Id, Mcp-Session-Id, Content-Disposition, X-Mote-Backup-Revision-Id")
			w.Header().Set("Access-Control-Max-Age", "600")

			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// SessionTokenMiddleware enforces an optional per-launch bearer secret (MOTE_SESSION_TOKEN)
// on all /api/v1/* endpoints so rogue local processes cannot read or mutate a running desktop
// sidecar. Accepts constant-time match via `X-Mote-Token` header or `?token=` query param
// (required for EventSource SSE and <img src> blob URLs). No-op when token is empty.
func SessionTokenMiddleware(token string) func(http.Handler) http.Handler {
	expected := []byte(strings.TrimSpace(token))
	return func(next http.Handler) http.Handler {
		if len(expected) == 0 {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodOptions || !strings.HasPrefix(r.URL.Path, "/api/v1/") {
				next.ServeHTTP(w, r)
				return
			}
			// One-time capability-signed upload URLs authenticate via their single-use ticket.
			if (r.Method == http.MethodPut || r.Method == http.MethodPost) && strings.HasPrefix(r.URL.Path, "/api/v1/blobs/upload/") {
				next.ServeHTTP(w, r)
				return
			}
			got := strings.TrimSpace(r.Header.Get("X-Mote-Token"))
			if got == "" {
				got = strings.TrimSpace(r.URL.Query().Get("token"))
			}
			if len(got) != len(expected) || subtle.ConstantTimeCompare([]byte(got), expected) != 1 {
				writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing or invalid session token")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// MCPContentTypeMiddleware enforces Content-Type: application/json on POST /mcp
// to guard against simple cross-site HTML form POSTs.
func MCPContentTypeMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp" && r.Method == http.MethodPost {
			mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || !strings.EqualFold(mediaType, "application/json") {
				writeErrorJSON(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "POST /mcp requires Content-Type: application/json")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func normalizeOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

func isSameOrigin(normOrigin, reqHost string) bool {
	if normOrigin == "" || reqHost == "" {
		return false
	}
	u, err := url.Parse(normOrigin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, strings.TrimSpace(reqHost))
}

func isLoopbackOrigin(normOrigin string) bool {
	if normOrigin == "" {
		return false
	}
	u, err := url.Parse(normOrigin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeErrorJSON(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error":   code,
		"message": message,
	})
}
