package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/docusealco/esignature-go-demo/internal/config"
)

func newClientDir(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	files := map[string]string{
		"index.html":    "<html>app</html>",
		"icon.svg":      "<svg/>",
		"assets/app.js": "console.log(1)",
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

func TestClientHandler(t *testing.T) {
	s := &Server{cfg: config.Config{ClientDir: newClientDir(t)}, logger: slog.New(slog.DiscardHandler)}
	handler := s.clientHandler()

	tests := []struct {
		name         string
		method       string
		path         string
		accept       string
		wantStatus   int
		wantBody     string
		wantCache    string
		wantNotFound bool
	}{
		{name: "root", path: "/", accept: "text/html", wantStatus: 200, wantBody: "<html>app</html>", wantCache: "no-cache"},
		{name: "deep link", path: "/events/1/edit", accept: "text/html", wantStatus: 200, wantBody: "<html>app</html>", wantCache: "no-cache"},
		{name: "static file", path: "/icon.svg", accept: "image/*", wantStatus: 200, wantBody: "<svg/>"},
		{name: "hashed asset", path: "/assets/app.js", accept: "*/*", wantStatus: 200, wantBody: "console.log(1)", wantCache: "public, max-age=31536000, immutable"},
		{name: "missing asset", path: "/assets/old.js", accept: "text/html", wantStatus: 404},
		{name: "missing file for a script", path: "/nope.json", accept: "application/json", wantStatus: 404},
		{name: "path traversal", path: "/../../etc/passwd", accept: "application/json", wantStatus: 404},
		{name: "directory", path: "/assets/", accept: "application/json", wantStatus: 404},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			method := test.method
			if method == "" {
				method = http.MethodGet
			}
			request := httptest.NewRequest(method, "http://example.com/", nil)
			request.URL.Path = test.path
			request.Header.Set("Accept", test.accept)
			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			response := recorder.Result()
			body, _ := io.ReadAll(response.Body)

			if response.StatusCode != test.wantStatus {
				t.Fatalf("status = %d, want %d", response.StatusCode, test.wantStatus)
			}
			if test.wantBody != "" && strings.TrimSpace(string(body)) != test.wantBody {
				t.Errorf("body = %q, want %q", body, test.wantBody)
			}
			if got := response.Header.Get("Cache-Control"); test.wantCache != "" && got != test.wantCache {
				t.Errorf("Cache-Control = %q, want %q", got, test.wantCache)
			}
		})
	}
}

func TestClientHandlerWithoutBuild(t *testing.T) {
	s := &Server{cfg: config.Config{ClientDir: t.TempDir()}, logger: slog.New(slog.DiscardHandler)}
	recorder := httptest.NewRecorder()

	s.clientHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))

	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", recorder.Code)
	}
}
