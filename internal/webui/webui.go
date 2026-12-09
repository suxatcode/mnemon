// Package webui embeds the built graph viewer and serves it under /ui/.
//
// Only a .keep marker is committed in dist/ so plain go builds never need
// node; make webui (and the Docker server stage) put the real Vite build
// there before compiling. Without a build the handler serves a hint page.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var dist embed.FS

const placeholder = `<!doctype html>
<meta charset="utf-8">
<title>mnemon</title>
<p>UI not built &mdash; run <code>make webui</code> before building this binary.</p>
`

// Built reports whether a real UI build is embedded in this binary.
func Built() bool {
	sub, _ := fs.Sub(dist, "dist")
	_, err := fs.Stat(sub, "index.html")
	return err == nil
}

// Handler serves the embedded single-page app. Unknown extension-less paths
// fall back to index.html so path-style deep links still load the app.
func Handler() http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/ui")
		p = strings.TrimPrefix(p, "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(sub, p); err != nil && p != "index.html" {
			if path.Ext(p) != "" {
				http.NotFound(w, r)
				return
			}
			p = "index.html"
		}
		if p == "index.html" {
			w.Header().Set("Cache-Control", "no-cache")
			// blob: workers run the force layout; data: fonts/images come
			// with the bundled editor theme.
			w.Header().Set("Content-Security-Policy", "default-src 'self'; worker-src 'self' blob:; font-src 'self' data:; img-src 'self' data:; style-src 'self' 'unsafe-inline'")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			// Served directly: http.FileServer would 301 any index.html path.
			body, err := fs.ReadFile(sub, "index.html")
			if err != nil {
				body = []byte(placeholder)
			}
			_, _ = w.Write(body)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/" + p
		files.ServeHTTP(w, r2)
	})
}
