package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A download that breaks after the headers were sent must not end like a complete one.
func TestSendRemoteFileAbortsWhenTheSourceBreaks(t *testing.T) {
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("%PDF-1.4 the first part"))
		w.(http.Flusher).Flush()

		connection, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = connection.Close()
	}))
	defer source.Close()

	app := &Server{logger: slog.New(slog.DiscardHandler), downloads: source.Client()}
	server := httptest.NewServer(app.handle(func(w http.ResponseWriter, r *http.Request) error {
		return app.sendRemoteFile(w, r, source.URL+"/signed.pdf")
	}))
	defer server.Close()
	server.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)

	response, err := http.Get(server.URL)
	if err != nil {
		return
	}
	defer func() { _ = response.Body.Close() }()

	if _, err := io.ReadAll(response.Body); err == nil {
		t.Error("the truncated download was read to a clean end")
	}
}
