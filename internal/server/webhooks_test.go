package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/docusealco/esignature-go-demo/internal/docuseal"
)

// These requests are answered before the database is touched, so the server needs none.
func TestReceiveDocusealWebhook(t *testing.T) {
	cfg := docuseal.Config{WebhookSecret: "secret", WebhookHMACSecret: "whsec"}
	s := &Server{docuseal: docuseal.NewClient(cfg), logger: slog.New(slog.DiscardHandler)}
	handler := s.handle(s.receiveDocusealWebhook)

	sign := func(at time.Time, body string) string {
		timestamp := strconv.FormatInt(at.Unix(), 10)
		mac := hmac.New(sha256.New, []byte(cfg.WebhookHMACSecret))
		mac.Write([]byte(timestamp + "." + body))

		return timestamp + "." + hex.EncodeToString(mac.Sum(nil))
	}
	now := time.Now()
	unknown := `{"event_type": "template.created", "data": {"id": 1}}`

	tests := []struct {
		name      string
		body      string
		secret    string
		signature string
		want      int
	}{
		{name: "unknown event", body: unknown, secret: "secret", signature: sign(now, unknown), want: http.StatusOK},
		{name: "upper-case signature", body: unknown, secret: "secret", signature: strings.ToUpper(sign(now, unknown)), want: http.StatusOK},
		{name: "another shape", body: `{"data": []}`, secret: "secret", signature: sign(now, `{"data": []}`), want: http.StatusOK},
		{name: "no id", body: `{"event_type": "form.viewed"}`, secret: "secret", signature: sign(now, `{"event_type": "form.viewed"}`), want: http.StatusOK},
		{name: "not JSON", body: `{"data": `, secret: "secret", signature: sign(now, `{"data": `), want: http.StatusBadRequest},
		{name: "wrong secret", body: unknown, secret: "other", signature: sign(now, unknown), want: http.StatusUnauthorized},
		{name: "no signature", body: unknown, secret: "secret", want: http.StatusUnauthorized},
		{name: "signature of another body", body: unknown, secret: "secret", signature: sign(now, "{}"), want: http.StatusUnauthorized},
		{name: "stale", body: unknown, secret: "secret", signature: sign(now.Add(-10*time.Minute), unknown), want: http.StatusUnauthorized},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/webhooks/docuseal", strings.NewReader(test.body))
			if test.secret != "" {
				request.Header.Set("X-Webhook-Secret", test.secret)
			}
			if test.signature != "" {
				request.Header.Set("X-Docuseal-Signature", test.signature)
			}
			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			if recorder.Code != test.want {
				t.Errorf("status = %d, want %d", recorder.Code, test.want)
			}
		})
	}
}

func TestHandleRecoversFromPanic(t *testing.T) {
	s := &Server{logger: slog.New(slog.DiscardHandler)}
	handler := s.handle(func(http.ResponseWriter, *http.Request) error { panic("boom") })
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/health", nil))

	if recorder.Code != http.StatusInternalServerError || !strings.Contains(recorder.Body.String(), `"message"`) {
		t.Errorf("response = %d %s, want a JSON 500", recorder.Code, recorder.Body)
	}
}
