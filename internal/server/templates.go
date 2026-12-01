package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/docusealco/esignature-go-demo/internal/database"
	"github.com/docusealco/esignature-go-demo/internal/docuseal"
)

type templateResponse struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Slug       string     `json:"slug"`
	Roles      []string   `json:"roles"`
	Reusable   bool       `json:"reusable"`
	ArchivedAt *time.Time `json:"archivedAt"`
	CreatedAt  time.Time  `json:"createdAt"`
}

func newTemplateResponse(template database.Template) templateResponse {
	return templateResponse{
		ID:   template.ID,
		Name: template.Name,
		Slug: template.Slug,
		// A copy that is never nil, so that no roles is [] in JSON rather than null.
		Roles:      append([]string{}, template.Roles...),
		Reusable:   template.Reusable,
		ArchivedAt: utcPtr(template.ArchivedAt),
		CreatedAt:  template.CreatedAt.UTC(),
	}
}

type templatePage struct {
	page[templateResponse]
	Counts archiveCounts `json:"counts"`
}

type templateWithTokenResponse struct {
	templateResponse
	BuilderToken string `json:"builderToken"`
}

type templatePreviewResponse struct {
	Template templateResponse `json:"template"`
	Role     string           `json:"role"`
	Token    string           `json:"token"`
}

// loadTemplate loads the template of the path for the signed-in account, reusable or not.
func (s *Server) loadTemplate(r *http.Request) (database.Template, error) {
	id, err := pathID(r)
	if err != nil {
		return database.Template{}, err
	}

	template, err := s.queries.GetTemplate(r.Context(), database.GetTemplateParams{
		ID:        id,
		AccountID: accountFrom(r.Context()).ID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return template, errNotFound
	}

	return template, err
}

func (s *Server) loadActiveTemplate(r *http.Request) (database.Template, error) {
	template, err := s.loadTemplate(r)
	if err == nil && template.ArchivedAt != nil {
		return template, errNotFound
	}

	return template, err
}

// newTemplateParams describes a template that DocuSeal created, for storing it.
func newTemplateParams(
	account database.Account, name string, created docuseal.Template, reusable bool,
) database.CreateTemplateParams {
	return database.CreateTemplateParams{
		AccountID:  account.ID,
		Name:       name,
		DocusealID: created.ID,
		Slug:       created.Slug,
		ExternalID: created.ExternalID,
		Reusable:   reusable,
		Roles:      created.Roles,
	}
}

// withRoles fills in the party names from DocuSeal when they are not known locally yet.
func (s *Server) withRoles(ctx context.Context, template database.Template) (database.Template, error) {
	if len(template.Roles) > 0 {
		return template, nil
	}

	roles, err := s.docuseal.TemplateRoles(ctx, template.DocusealID)
	template.Roles = roles

	return template, err
}

func (s *Server) listTemplates(w http.ResponseWriter, r *http.Request) error {
	ctx, account := r.Context(), accountFrom(r.Context())

	number, err := pageParam(r)
	if err != nil {
		return err
	}

	counts, err := s.queries.CountTemplates(ctx, account.ID)
	if err != nil {
		return err
	}

	templates, err := s.queries.ListTemplates(ctx, database.ListTemplatesParams{
		AccountID: account.ID,
		Archived:  r.URL.Query().Get("archived") == "true",
		Limit:     pageSize + 1,
		Offset:    (number - 1) * pageSize,
	})
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, templatePage{
		page:   newPage(templates, number, newTemplateResponse),
		Counts: archiveCounts(counts),
	})

	return nil
}

func (s *Server) createTemplate(w http.ResponseWriter, r *http.Request) error {
	ctx, account := r.Context(), accountFrom(r.Context())

	uploaded, err := readUpload(w, r)
	if err != nil {
		return err
	}
	defer uploaded.remove()

	created, err := s.docuseal.CreateTemplate(ctx, uploaded.Name, account.Name, uploaded.Files)
	if err != nil {
		return err
	}

	template, err := s.queries.CreateTemplate(ctx, newTemplateParams(account, uploaded.Name, created, true))
	if err != nil {
		s.discardTemplate(ctx, created.ID)

		return err
	}
	writeJSON(w, http.StatusCreated, newTemplateResponse(template))

	return nil
}

func (s *Server) getTemplate(w http.ResponseWriter, r *http.Request) error {
	template, err := s.loadActiveTemplate(r)
	if err != nil {
		return err
	}
	if template, err = s.withRoles(r.Context(), template); err != nil {
		return err
	}

	token, err := s.docuseal.BuilderToken(accountFrom(r.Context()).Email, template.DocusealID)
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, templateWithTokenResponse{
		templateResponse: newTemplateResponse(template),
		BuilderToken:     token,
	})

	return nil
}

// updateTemplate stores the name and the party names after a save in the embedded builder.
func (s *Server) updateTemplate(w http.ResponseWriter, r *http.Request) error {
	template, err := s.loadActiveTemplate(r)
	if err != nil {
		return err
	}

	var input struct {
		Name  string   `json:"name"`
		Roles []string `json:"roles"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		return err
	}

	var v validation
	if input.Name = strings.TrimSpace(input.Name); input.Name == "" {
		v.add("name", "Please enter the template name.")
	}
	if input.Roles == nil {
		v.add("roles", "Please list the parties of the template.")
	}
	if err := v.err(); err != nil {
		return err
	}

	updated, err := s.queries.UpdateTemplate(r.Context(), database.UpdateTemplateParams{
		ID:        template.ID,
		AccountID: template.AccountID,
		Name:      input.Name,
		Roles:     input.Roles,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// The template was archived in the meantime.
		return errNotFound
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, newTemplateResponse(updated))

	return nil
}

func (s *Server) getTemplatePreview(w http.ResponseWriter, r *http.Request) error {
	template, err := s.loadActiveTemplate(r)
	if err != nil {
		return err
	}
	if template, err = s.withRoles(r.Context(), template); err != nil {
		return err
	}

	role := r.URL.Query().Get("role")
	if !slices.Contains(template.Roles, role) {
		role = ""
		if len(template.Roles) > 0 {
			role = template.Roles[0]
		}
	}

	token, err := s.docuseal.TemplatePreviewToken(template.Slug, role)
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, templatePreviewResponse{Template: newTemplateResponse(template), Role: role, Token: token})

	return nil
}

// archiveTemplate archives the template in DocuSeal, then here, and detaches it from its events. A template that
// is already archived is left as it is.
func (s *Server) archiveTemplate(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()

	template, err := s.loadTemplate(r)
	if err != nil {
		return err
	}

	if template.ArchivedAt == nil {
		if err := s.docuseal.ArchiveTemplate(ctx, template.DocusealID); err != nil {
			return err
		}

		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			queries := s.queries.WithTx(tx)

			// Archiving first takes the lock on the template, so an event that is taking this template at the
			// same moment is either seen by the detach below or finds the template archived.
			archived, err := queries.ArchiveTemplate(ctx, database.ArchiveTemplateParams{
				ID:        template.ID,
				AccountID: template.AccountID,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				// Another request archived it in the meantime.
				template, err = queries.GetTemplate(ctx, database.GetTemplateParams{
					ID:        template.ID,
					AccountID: template.AccountID,
				})

				return err
			}
			if err != nil {
				return err
			}
			template = archived

			return queries.DetachTemplateFromEvents(ctx, database.DetachTemplateFromEventsParams{
				TemplateID: &template.ID,
				AccountID:  template.AccountID,
			})
		})
		if err != nil {
			return err
		}
	}
	writeJSON(w, http.StatusOK, newTemplateResponse(template))

	return nil
}
