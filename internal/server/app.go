package server

import (
	"errors"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/docusealco/esignature-go-demo/internal/database"
	"github.com/docusealco/esignature-go-demo/internal/demo"
)

func (s *Server) getHealth(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})

	return nil
}

type configResponse struct {
	Docuseal      docusealConfig `json:"docuseal"`
	HasAccounts   bool           `json:"hasAccounts"`
	DemoAccounts  []demo.Account `json:"demoAccounts"`
	DemoEventSlug *string        `json:"demoEventSlug"`
}

type docusealConfig struct {
	Configured      bool   `json:"configured"`
	EmbedHost       string `json:"embedHost"`
	FormURL         string `json:"formUrl"`
	TemplateFormURL string `json:"templateFormUrl"`
}

// getConfig is what the single-page app loads before anyone signs in.
func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()

	hasAccounts, err := s.queries.AccountsExist(ctx)
	if err != nil {
		return err
	}

	demoEmails := demo.Emails()
	existing, err := s.queries.ListAccountEmails(ctx, demoEmails)
	if err != nil {
		return err
	}
	demoAccounts := []demo.Account{}
	for _, account := range demo.Accounts {
		if slices.Contains(existing, account.Email) {
			demoAccounts = append(demoAccounts, account)
		}
	}

	var demoEventSlug *string
	slug, err := s.queries.GetDemoEventSlug(ctx, database.GetDemoEventSlugParams{Emails: demoEmails, Today: today()})
	switch {
	case err == nil:
		demoEventSlug = &slug
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}

	writeJSON(w, http.StatusOK, configResponse{
		Docuseal: docusealConfig{
			Configured:      s.docuseal.Configured(),
			EmbedHost:       s.cfg.Docuseal.EmbedHost(),
			FormURL:         s.cfg.Docuseal.FormURL(),
			TemplateFormURL: s.cfg.Docuseal.TemplateFormURL(),
		},
		HasAccounts:   hasAccounts,
		DemoAccounts:  demoAccounts,
		DemoEventSlug: demoEventSlug,
	})

	return nil
}
