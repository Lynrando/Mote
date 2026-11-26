package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
)

type ctxKey string

const (
	ctxKeyRequestID ctxKey = "request_id"
	ctxKeyPrincipal ctxKey = "principal"
)

// Principal represents an authenticated caller identity (reserved for V1 token/proxy_header auth).
type Principal struct {
	Subject  string
	AuthMode string
}

// Authenticator validates an incoming API request.
type Authenticator interface {
	Authenticate(r *http.Request) (*Principal, error)
}

// NoopAuthenticator allows single-user unauthenticated access in MVP (MOTE_AUTH_MODE=none).
type NoopAuthenticator struct{}

func (NoopAuthenticator) Authenticate(_ *http.Request) (*Principal, error) {
	return &Principal{Subject: "local-owner", AuthMode: "none"}, nil
}

// PrincipalFromContext retrieves the authenticated Principal if attached.
func PrincipalFromContext(ctx context.Context) *Principal {
	p, _ := ctx.Value(ctxKeyPrincipal).(*Principal)
	return p
}

// RequestIDFromContext retrieves the request ID attached by RequestIDMiddleware.
func RequestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(ctxKeyRequestID).(string)
	return id
}

// LogSecurityWarningIfNeeded emits a prominent warning box when auth_mode=none on a non-loopback address.
func LogSecurityWarningIfNeeded(logger *slog.Logger, cfg *config.Config) bool {
	if cfg == nil || cfg.AuthMode != "none" || cfg.IsLoopbackAddr() {
		return false
	}
	banner := fmt.Sprintf(`
╔══════════════════════════════════════════════════════════════════════════════╗
║ [SECURITY WARNING] Mote is listening on non-loopback address (%s)
║ with MOTE_AUTH_MODE=none (unauthenticated single-user mode)!
║ Do NOT expose this port directly to the public internet.
║ Put it behind an authenticating reverse proxy (Caddy BasicAuth, Authelia,
║ Cloudflare Access) or a private mesh network (Tailscale / WireGuard).
╚══════════════════════════════════════════════════════════════════════════════╝`, cfg.Addr)
	if logger != nil {
		logger.Warn(banner)
	}
	return true
}

// AuthMiddleware enforces Authenticator on API and MCP routes from Day 1.
func AuthMiddleware(auth Authenticator) func(http.Handler) http.Handler {
	if auth == nil {
		auth = NoopAuthenticator{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/mcp" {
				next.ServeHTTP(w, r)
				return
			}
			// Allow preflight OPTIONS and /api/v1/meta discovery cleanly.
			if r.Method == http.MethodOptions || r.URL.Path == "/api/v1/meta" {
				next.ServeHTTP(w, r)
				return
			}
			principal, err := auth.Authenticate(r)
			if err != nil {
				writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", err.Error())
				return
			}
			ctx := context.WithValue(r.Context(), ctxKeyPrincipal, principal)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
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

// CORSMiddleware enforces a strict Origin allowlist (same-origin + MOTE_CORS_ORIGINS).
// Never returns Access-Control-Allow-Origin: *.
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
			isAllowed := false
			if isSameOrigin(normOrigin, r.Host) {
				isAllowed = true
			} else if _, ok := allowed[normOrigin]; ok {
				isAllowed = true
			}

			if !isAllowed {
				writeErrorJSON(w, http.StatusForbidden, "origin_not_allowed", "origin is not in CORS allowlist")
				return
			}

			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Mote-Device-Id, Last-Event-ID, Range, Mcp-Session-Id")
			w.Header().Set("Access-Control-Expose-Headers", "ETag, Content-Range, Accept-Ranges, X-Request-Id, Mcp-Session-Id")
			w.Header().Set("Access-Control-Max-Age", "600")

			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// CSRFDeviceHeaderMiddleware requires a non-empty X-Mote-Device-Id header on all write requests
// (POST/PUT/PATCH/DELETE, excluding /healthz and /readyz). This triggers browser CORS preflight
// and blocks simple cross-site HTML form CSRF attacks even in unauthenticated loopback mode.
//
// For /mcp (MCP Streamable HTTP): X-Mote-Device-Id is exempted and automatically populated with
// model.SysMCPDeviceID; instead, POST /mcp strictly enforces Content-Type: application/json to
// block simple browser form CSRF attacks.
func CSRFDeviceHeaderMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp" {
			if r.Method == http.MethodPost {
				mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if err != nil || !strings.EqualFold(mediaType, "application/json") {
					writeErrorJSON(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "POST /mcp requires Content-Type: application/json")
					return
				}
			}
			if strings.TrimSpace(r.Header.Get("X-Mote-Device-Id")) == "" {
				r2 := r.Clone(r.Context())
				r2.Header.Set("X-Mote-Device-Id", model.SysMCPDeviceID)
				next.ServeHTTP(w, r2)
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
				next.ServeHTTP(w, r)
				return
			}
			if strings.TrimSpace(r.Header.Get("X-Mote-Device-Id")) == "" {
				writeErrorJSON(w, http.StatusForbidden, "missing_device_id", "X-Mote-Device-Id header is required on write requests")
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
