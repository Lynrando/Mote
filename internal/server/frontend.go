package server

import (
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strings"
)

const placeholderSPAHTML = `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Mote Server Running</title>
  <style>
    body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; max-width: 560px; margin: 12vh auto; padding: 0 24px; color: #1f2328; line-height: 1.6; }
    code { background: #f3f4f6; padding: 2px 6px; border-radius: 4px; font-size: 0.9em; }
    .card { border: 1px solid #e5e7eb; border-radius: 12px; padding: 24px; background: #fff; }
  </style>
</head>
<body>
  <div class="card">
    <h1>Mote Backend is Running</h1>
    <p>The embedded web UI (<code>web/dist/index.html</code>) has not been built yet.</p>
    <p>Run <code>make build-web &amp;&amp; make build</code> to bundle the SPA into the single binary, or start Vite dev server in <code>web/</code>.</p>
    <p>API status: <a href="/api/v1/meta">/api/v1/meta</a> &middot; <a href="/readyz">/readyz</a></p>
  </div>
</body>
</html>
`

// NewSPAHandler serves embedded frontend static assets from distFS.
//   - /api/* paths never fall back to index.html (return 404 JSON).
//   - /assets/* are served with Cache-Control: public, max-age=31536000, immutable.
//   - Other paths fall back to index.html with Cache-Control: no-cache.
//   - When dist/index.html is not yet built, serves a lightweight status placeholder HTML.
func NewSPAHandler(distFS fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeErrorJSON(w, http.StatusNotFound, "not_found", "API route not found")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeErrorJSON(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}

		if distFS == nil || !fileExists(distFS, "index.html") {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.WriteHeader(http.StatusOK)
			if r.Method != http.MethodHead {
				_, _ = io.WriteString(w, placeholderSPAHTML)
			}
			return
		}

		cleanPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if cleanPath != "" && cleanPath != "." && fileExists(distFS, cleanPath) {
			if strings.HasPrefix(cleanPath, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else if cleanPath == "index.html" || cleanPath == "sw.js" || cleanPath == "manifest.webmanifest" {
				w.Header().Set("Cache-Control", "no-cache")
			} else {
				w.Header().Set("Cache-Control", "public, max-age=3600")
			}
			serveEmbeddedFile(w, r, distFS, cleanPath)
			return
		}

		// SPA client-side route fallback -> index.html with no-cache.
		w.Header().Set("Cache-Control", "no-cache")
		serveEmbeddedFile(w, r, distFS, "index.html")
	})
}

func fileExists(fsys fs.FS, name string) bool {
	info, err := fs.Stat(fsys, name)
	return err == nil && !info.IsDir()
}

func serveEmbeddedFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	f, err := fsys.Open(name)
	if err != nil {
		writeErrorJSON(w, http.StatusNotFound, "not_found", "asset not found")
		return
	}
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "read_failed", err.Error())
		return
	}

	if ct := mime.TypeByExtension(filepath.Ext(name)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
