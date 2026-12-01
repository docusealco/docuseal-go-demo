package docuseal

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	sdk "github.com/docusealco/docuseal-go"
	"github.com/golang-jwt/jwt/v5"
)

var testTime = time.Date(2026, 1, 31, 12, 0, 0, 0, time.UTC)

// newTestClient returns a client that talks to handler instead of DocuSeal.
func newTestClient(t *testing.T, cfg Config, handler http.HandlerFunc) *Client {
	t.Helper()

	if handler == nil {
		handler = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	return &Client{
		api:     sdk.NewClient(cfg.APIKey, sdk.WithBaseURL(server.URL), sdk.WithoutRetries()),
		uploads: server.Client(),
		cfg:     cfg,
		now:     func() time.Time { return testTime },
	}
}

func TestCreateTemplate(t *testing.T) {
	var request map[string]any
	client := newTestClient(t, Config{APIKey: "key"}, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/templates/pdf" || r.Header.Get("X-Auth-Token") != "key" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		_, _ = io.WriteString(w, `{"id": 7, "slug": "abc", "submitters": [{"name": "First Party"}, {"name": "Second Party"}]}`)
	})

	file := File{Name: "waiver.pdf", Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("pdf")), nil }}

	template, err := client.CreateTemplate(context.Background(), "Waiver", "Lakeshore", []File{file})
	if err != nil {
		t.Fatal(err)
	}

	if template.ID != 7 || template.Slug != "abc" || strings.Join(template.Roles, ",") != "First Party,Second Party" {
		t.Errorf("unexpected template %+v", template)
	}
	if request["name"] != "Waiver" || request["folder_name"] != "Lakeshore" || request["shared_link"] != false {
		t.Errorf("unexpected request %v", request)
	}
	if request["external_id"] != template.ExternalID || template.ExternalID == "" {
		t.Errorf("external_id %v does not match %q", request["external_id"], template.ExternalID)
	}
	document := request["documents"].([]any)[0].(map[string]any)
	if document["name"] != "waiver.pdf" || document["file"] != "cGRm" {
		t.Errorf("unexpected document %v", document)
	}
}

func TestCreateSubmission(t *testing.T) {
	var request struct {
		TemplateID int    `json:"template_id"`
		SendEmail  *bool  `json:"send_email"`
		ExpireAt   string `json:"expire_at"`
		Message    *struct {
			Subject string `json:"subject"`
		} `json:"message"`
		Submitters []struct {
			Name       string         `json:"name"`
			Email      string         `json:"email"`
			Role       string         `json:"role"`
			ExternalID string         `json:"external_id"`
			Values     map[string]any `json:"values"`
			Metadata   map[string]any `json:"metadata"`
		} `json:"submitters"`
	}
	client := newTestClient(t, Config{APIKey: "key"}, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/submissions/init" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&request)

		// DocuSeal may answer in another order; submitters are matched by external id.
		_, _ = fmt.Fprintf(w, `{"id": 5, "submitters": [
			{"id": 12, "slug": "second", "external_id": %q},
			{"id": 11, "slug": "first", "external_id": %q}
		]}`, request.Submitters[1].ExternalID, request.Submitters[0].ExternalID)
	})

	submission, err := client.CreateSubmission(context.Background(), CreateSubmissionParams{
		TemplateID: 3,
		Signers: []Signer{
			{Name: "Ann", Email: "ann@example.com", Values: map[string]any{"Full Name": "Ann"}, Metadata: map[string]any{"event_id": 9}},
			{Name: "Bob", Role: "Manager"},
		},
		Message: &Message{Subject: "Hello"},
	})
	if err != nil {
		t.Fatal(err)
	}

	if request.TemplateID != 3 || request.SendEmail == nil || *request.SendEmail || request.Message.Subject != "Hello" {
		t.Errorf("unexpected request %+v", request)
	}
	if request.ExpireAt != "2026-03-03 12:00:00 UTC" {
		t.Errorf("expire_at = %q", request.ExpireAt)
	}
	if request.Submitters[0].Values["Full Name"] != "Ann" || request.Submitters[0].Metadata["event_id"] != float64(9) {
		t.Errorf("unexpected first submitter %+v", request.Submitters[0])
	}
	if request.Submitters[1].Role != "Manager" || request.Submitters[1].Email != "" {
		t.Errorf("unexpected second submitter %+v", request.Submitters[1])
	}

	first, second := submission.Submitters[0], submission.Submitters[1]
	if submission.ID != 5 || first.ID != 11 || first.Slug != "first" || second.ID != 12 || second.Signer.Name != "Bob" {
		t.Errorf("unexpected submission %+v", submission)
	}
	if first.ExternalID == "" || first.ExternalID == second.ExternalID {
		t.Errorf("external ids are not unique: %q, %q", first.ExternalID, second.ExternalID)
	}
}

func TestCreateSubmissionErrors(t *testing.T) {
	t.Run("template without fields", func(t *testing.T) {
		client := newTestClient(t, Config{APIKey: "key"}, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"error": "Template does not contain fields"}`)
		})

		_, err := client.CreateSubmission(context.Background(), CreateSubmissionParams{TemplateID: 3, Signers: []Signer{{Name: "Ann"}}})
		if !errors.Is(err, ErrTemplateHasNoFields) {
			t.Errorf("err = %v, want ErrTemplateHasNoFields", err)
		}
	})

	t.Run("rejected request", func(t *testing.T) {
		client := newTestClient(t, Config{APIKey: "key"}, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		})

		_, err := client.CreateSubmission(context.Background(), CreateSubmissionParams{TemplateID: 3, Signers: []Signer{{Name: "Ann"}}})
		if docusealErr := new(Error); !errors.As(err, &docusealErr) {
			t.Errorf("err = %v, want *Error", err)
		}
	})

	t.Run("unreachable service", func(t *testing.T) {
		client := newTestClient(t, Config{APIKey: "key"}, nil)
		client.api = sdk.NewClient("key", sdk.WithBaseURL("http://127.0.0.1:1"), sdk.WithoutRetries())

		_, err := client.TemplateRoles(context.Background(), 3)
		if docusealErr := new(Error); !errors.As(err, &docusealErr) {
			t.Errorf("err = %v, want *Error", err)
		}
	})
}

func TestFileURLs(t *testing.T) {
	client := newTestClient(t, Config{APIKey: "key"}, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/submissions/1/documents" && r.URL.Query().Get("merge") == "true":
			_, _ = io.WriteString(w, `{"id": 1, "documents": [{"name": "waiver", "url": "https://files.example/waiver.pdf"}]}`)
		case r.URL.Path == "/submissions/2/documents":
			_, _ = io.WriteString(w, `{"id": 2, "documents": []}`)
		case r.URL.Path == "/submissions/1":
			_, _ = io.WriteString(w, `{"id": 1, "audit_log_url": "https://files.example/audit.pdf"}`)
		case r.URL.Path == "/submissions/2":
			_, _ = io.WriteString(w, `{"id": 2, "audit_log_url": null}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	ctx := context.Background()

	if url, err := client.SignedDocumentURL(ctx, 1); err != nil || url != "https://files.example/waiver.pdf" {
		t.Errorf("SignedDocumentURL(1) = %q, %v", url, err)
	}
	if url, err := client.SignedDocumentURL(ctx, 2); err != nil || url != "" {
		t.Errorf("SignedDocumentURL(2) = %q, %v", url, err)
	}
	if url, err := client.AuditLogURL(ctx, 1); err != nil || url != "https://files.example/audit.pdf" {
		t.Errorf("AuditLogURL(1) = %q, %v", url, err)
	}
	if url, err := client.AuditLogURL(ctx, 2); err != nil || url != "" {
		t.Errorf("AuditLogURL(2) = %q, %v", url, err)
	}
}

func TestTokens(t *testing.T) {
	client := newTestClient(t, Config{APIKey: "key", UserEmail: "owner@example.com"}, nil)
	exp := float64(testTime.Add(5 * time.Hour).Unix())

	tests := []struct {
		name  string
		token func() (string, error)
		want  jwt.MapClaims
	}{
		{
			name:  "builder",
			token: func() (string, error) { return client.BuilderToken("account@example.com", 7) },
			want: jwt.MapClaims{
				"user_email": "owner@example.com", "integration_email": "account@example.com", "template_id": float64(7), "exp": exp,
			},
		},
		{
			name:  "document preview",
			token: func() (string, error) { return client.DocumentPreviewToken("slug") },
			want:  jwt.MapClaims{"slug": "slug", "preview": true, "exp": exp},
		},
		{
			name:  "template preview",
			token: func() (string, error) { return client.TemplatePreviewToken("slug", "Manager") },
			want:  jwt.MapClaims{"slug": "slug", "role": "Manager", "dry_run": true, "exp": exp},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			token, err := test.token()
			if err != nil {
				t.Fatal(err)
			}

			claims := jwt.MapClaims{}
			parser := jwt.NewParser(jwt.WithValidMethods([]string{"HS256"}), jwt.WithoutClaimsValidation())
			if _, err := parser.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) { return []byte("key"), nil }); err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(claims) != fmt.Sprint(test.want) {
				t.Errorf("claims = %v, want %v", claims, test.want)
			}
		})
	}

	t.Run("not configured", func(t *testing.T) {
		client := newTestClient(t, Config{APIKey: "key"}, nil)

		_, err := client.BuilderToken("account@example.com", 7)
		if docusealErr := new(Error); !errors.As(err, &docusealErr) {
			t.Errorf("err = %v, want *Error", err)
		}
	})
}

func TestVerifyWebhook(t *testing.T) {
	body := []byte(`{"event_type":"form.viewed","data":{"external_id":"ü"}}`)
	sign := func(timestamp string, secret string, body []byte) string {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(timestamp + "."))
		mac.Write(body)

		return timestamp + "." + hex.EncodeToString(mac.Sum(nil))
	}
	at := func(offset time.Duration) string { return strconv.FormatInt(testTime.Add(offset).Unix(), 10) }

	both := Config{WebhookSecret: "secret", WebhookHMACSecret: "whsec"}
	tests := []struct {
		name      string
		cfg       Config
		secret    string
		signature string
		want      bool
	}{
		{name: "nothing configured", cfg: Config{}, want: true},
		{name: "secret matches", cfg: Config{WebhookSecret: "secret"}, secret: "secret", want: true},
		{name: "secret differs", cfg: Config{WebhookSecret: "secret"}, secret: "other"},
		{name: "secret missing", cfg: Config{WebhookSecret: "secret"}},
		{name: "both match", cfg: both, secret: "secret", signature: sign(at(0), "whsec", body), want: true},
		{name: "signature without the secret header", cfg: both, signature: sign(at(0), "whsec", body)},
		{name: "secret header without the signature", cfg: both, secret: "secret"},
		{name: "signed with another secret", cfg: both, secret: "secret", signature: sign(at(0), "other", body)},
		{name: "signed another body", cfg: both, secret: "secret", signature: sign(at(0), "whsec", []byte("{}"))},
		{name: "within tolerance", cfg: both, secret: "secret", signature: sign(at(-4*time.Minute), "whsec", body), want: true},
		{name: "stale", cfg: both, secret: "secret", signature: sign(at(-6*time.Minute), "whsec", body)},
		{name: "from the future", cfg: both, secret: "secret", signature: sign(at(6*time.Minute), "whsec", body)},
		{name: "timestamp is not a number", cfg: both, secret: "secret", signature: sign("abc", "whsec", body)},
		{name: "timestamp in exponent form", cfg: both, secret: "secret", signature: sign("1e99", "whsec", body)},
		{name: "timestamp out of range", cfg: both, secret: "secret", signature: sign(strings.Repeat("9", 30), "whsec", body)},
		{name: "no dot", cfg: both, secret: "secret", signature: "deadbeef"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := &Client{cfg: test.cfg, now: func() time.Time { return testTime }}
			header := http.Header{}
			if test.secret != "" {
				header.Set("X-Webhook-Secret", test.secret)
			}
			if test.signature != "" {
				header.Set("X-Docuseal-Signature", test.signature)
			}

			if got := client.VerifyWebhook(header, body); got != test.want {
				t.Errorf("VerifyWebhook() = %v, want %v", got, test.want)
			}
		})
	}
}
