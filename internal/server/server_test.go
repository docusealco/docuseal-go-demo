package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/docusealco/esignature-go-demo/internal/config"
)

// newTestHandler builds the whole handler on a pool that never connects, for the requests that are answered
// before the database is needed. Building it also checks that the route patterns do not conflict.
func newTestHandler(t *testing.T) http.Handler {
	t.Helper()

	pool, err := pgxpool.New(context.Background(), "postgres://localhost:1/none")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	app := New(config.Config{ClientDir: t.TempDir()}, pool, slog.New(slog.DiscardHandler))
	t.Cleanup(app.Close)

	return app.Handler()
}

func TestHandler(t *testing.T) {
	handler := newTestHandler(t)

	tests := []struct {
		name        string
		method      string
		path        string
		header      http.Header
		wantStatus  int
		wantAllow   string
		wantMessage string
	}{
		{name: "health", method: http.MethodGet, path: "/api/health", wantStatus: http.StatusOK},
		{name: "no session", method: http.MethodGet, path: "/api/events", wantStatus: http.StatusUnauthorized, wantMessage: "Please sign in."},
		{name: "unknown API path", method: http.MethodGet, path: "/api/nothing", wantStatus: http.StatusNotFound, wantMessage: "Not Found"},
		{
			name: "wrong method", method: http.MethodDelete, path: "/api/events",
			wantStatus: http.StatusMethodNotAllowed, wantAllow: "GET, HEAD, POST",
		},
		{
			name: "cross-site", method: http.MethodPost, path: "/api/session",
			header:     http.Header{"Sec-Fetch-Site": {"cross-site"}},
			wantStatus: http.StatusForbidden, wantMessage: "Cross-site requests are not allowed.",
		},
		{
			name: "another origin", method: http.MethodPost, path: "/api/session",
			header:     http.Header{"Origin": {"https://attacker.example"}},
			wantStatus: http.StatusForbidden,
		},
		{
			name: "same origin", method: http.MethodPost, path: "/api/events",
			header:     http.Header{"Sec-Fetch-Site": {"same-origin"}},
			wantStatus: http.StatusUnauthorized,
		},
		{name: "post outside the API", method: http.MethodPost, path: "/", wantStatus: http.StatusMethodNotAllowed, wantAllow: "GET, HEAD"},
		{name: "webhook without browser headers", method: http.MethodPost, path: "/api/webhooks/docuseal", wantStatus: http.StatusOK},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.path, strings.NewReader("{}"))
			for name, values := range test.header {
				request.Header[name] = values
			}
			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			if recorder.Code != test.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, test.wantStatus)
			}
			if got := recorder.Header().Get("Allow"); got != test.wantAllow {
				t.Errorf("Allow = %q, want %q", got, test.wantAllow)
			}
			if test.wantMessage != "" {
				var body apiError
				if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || body.Message != test.wantMessage {
					t.Errorf("body = %s, want the message %q", recorder.Body, test.wantMessage)
				}
			}
		})
	}
}
