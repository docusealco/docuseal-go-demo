package server

import (
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// clientHandler serves the built single-page app: its static files, and index.html for any other path when HTML
// is accepted, so that deep links load the app. Hashed files under /assets never change and are cached for a year.
func (s *Server) clientHandler() http.Handler {
	if _, err := os.Stat(filepath.Join(s.cfg.ClientDir, "index.html")); err != nil {
		s.logger.Warn("the single-page app is not built, so only the API is served", "dir", s.cfg.ClientDir)

		return http.NotFoundHandler()
	}

	root := os.DirFS(s.cfg.ClientDir)
	files := http.FileServerFS(root)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		isAsset := strings.HasPrefix(name, "assets/")

		if info, err := fs.Stat(root, name); err == nil && !info.IsDir() && name != "index.html" {
			if isAsset {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(w, r)
			return
		}

		if isAsset || !acceptsHTML(r) {
			http.NotFound(w, r)
			return
		}

		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, root, "index.html")
	})
}

func acceptsHTML(r *http.Request) bool {
	accept := r.Header.Get("Accept")

	return accept == "" || strings.Contains(accept, "text/html") || strings.Contains(accept, "*/*")
}
