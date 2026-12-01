package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/docusealco/esignature-go-demo/internal/database"
	"github.com/docusealco/esignature-go-demo/internal/docuseal"
)

const alreadyRegistered = "This email is already registered for this event."

var errRegistrationUnavailable = &apiError{
	Status:  http.StatusBadGateway,
	Message: "Registration is unavailable right now. Please contact the organizer.",
}

type registrationResponse struct {
	Name        string `json:"name"`
	SigningSlug string `json:"signingSlug"`
	Completed   bool   `json:"completed"`
}

type publicEventSummary struct {
	Slug     string             `json:"slug"`
	Name     string             `json:"name"`
	Kind     database.EventKind `json:"kind"`
	StartsOn string             `json:"startsOn"`
}

func (s *Server) loadPublicEvent(r *http.Request) (database.GetPublicEventRow, error) {
	row, err := s.queries.GetPublicEvent(r.Context(), r.PathValue("slug"))
	if errors.Is(err, pgx.ErrNoRows) {
		return row, errNotFound
	}

	return row, err
}

func (s *Server) loadPublicSubmitter(r *http.Request) (database.GetPublicSubmitterRow, error) {
	row, err := s.queries.GetPublicSubmitter(r.Context(), r.PathValue("slug"))
	if errors.Is(err, pgx.ErrNoRows) {
		return row, errNotFound
	}

	return row, err
}

type publicEventResponse struct {
	publicEventSummary
	Description      *string               `json:"description"`
	OrganizerName    string                `json:"organizerName"`
	DocumentName     *string               `json:"documentName"`
	RegistrationOpen bool                  `json:"registrationOpen"`
	Registration     *registrationResponse `json:"registration"`
}

type publicSubmitterResponse struct {
	Slug          string              `json:"slug"`
	Name          string              `json:"name"`
	Email         *string             `json:"email"`
	Status        status              `json:"status"`
	CompletedAt   *time.Time          `json:"completedAt"`
	DocumentName  string              `json:"documentName"`
	OrganizerName string              `json:"organizerName"`
	Event         *publicEventSummary `json:"event"`
}

// getPublicEvent is the registration page, with the registration made earlier from this browser.
func (s *Server) getPublicEvent(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()

	row, err := s.loadPublicEvent(r)
	if err != nil {
		return err
	}
	event := row.Event

	var registration *registrationResponse
	if slug := s.sessions.GetString(ctx, registrationKey(event.ID)); slug != "" {
		found, err := s.queries.GetRegistration(ctx, database.GetRegistrationParams{EventID: event.ID, Slug: slug})
		switch {
		case err == nil:
			registration = &registrationResponse{
				Name:        found.Name,
				SigningSlug: found.Slug,
				Completed:   found.CompletedAt != nil,
			}
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
	}

	writeJSON(w, http.StatusOK, publicEventResponse{
		publicEventSummary: publicEventSummary{
			Slug:     event.Slug,
			Name:     event.Name,
			Kind:     event.Kind,
			StartsOn: event.StartsOn.Format(dateLayout),
		},
		Description:      event.Description,
		OrganizerName:    row.OrganizerName,
		DocumentName:     row.TemplateName,
		RegistrationOpen: registrationOpen(event),
		Registration:     registration,
	})

	return nil
}

// registerForEvent creates the submission in DocuSeal, then the attendee and the document, and remembers the
// registration in the session of this browser.
func (s *Server) registerForEvent(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()

	row, err := s.loadPublicEvent(r)
	if err != nil {
		return err
	}
	event := row.Event

	if !registrationOpen(event) {
		if event.StartsOn.Before(today()) {
			return invalid("Registration is closed for this event.")
		}
		return invalid("Registration is not open yet. Please check back later.")
	}

	var input struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		return err
	}
	name, email := strings.TrimSpace(input.Name), normalizeEmail(input.Email)

	var v validation
	if name == "" {
		v.add("name", "Please enter your full name.")
	}
	if !isEmail(email) {
		v.add("email", "Please enter a valid email address.")
	}
	if err := v.err(); err != nil {
		return err
	}

	exists, err := s.queries.AttendeeExists(ctx, database.AttendeeExistsParams{EventID: event.ID, Email: email})
	if err != nil {
		return err
	}
	if exists {
		return invalidField("email", alreadyRegistered)
	}

	template, err := s.queries.GetTemplate(ctx, database.GetTemplateParams{ID: *event.TemplateID, AccountID: event.AccountID})
	if err != nil {
		return err
	}

	created, err := s.docuseal.CreateSubmission(ctx, docuseal.CreateSubmissionParams{
		TemplateID: template.DocusealID,
		Signers: []docuseal.Signer{{
			Name:     name,
			Email:    email,
			Values:   map[string]any{"Full Name": name},
			Metadata: map[string]any{"event_id": event.ID},
		}},
	})
	if err != nil {
		s.logger.ErrorContext(ctx, "DocuSeal request failed", "error", err)

		return errRegistrationUnavailable
	}

	var slug string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		queries := s.queries.WithTx(tx)

		lock := database.LockEventTemplateParams{ID: event.ID, TemplateID: &template.ID}
		if _, err := queries.LockEventTemplate(ctx, lock); errors.Is(err, pgx.ErrNoRows) {
			// The event was archived or lost its template while the submission was being created.
			return errNotFound
		} else if err != nil {
			return err
		}

		submission, submitters, err := saveSubmission(ctx, queries, template, created)
		if err != nil {
			return err
		}
		slug = submitters[0].Slug

		attendee, err := queries.CreateAttendee(ctx, database.CreateAttendeeParams{
			AccountID:   event.AccountID,
			EventID:     event.ID,
			SubmitterID: submitters[0].ID,
			Name:        name,
			Email:       email,
		})
		if err != nil {
			return err
		}

		_, err = queries.CreateDocument(ctx, database.CreateDocumentParams{
			AccountID:    event.AccountID,
			TemplateID:   template.ID,
			SubmissionID: &submission.ID,
			AttendeeID:   &attendee.ID,
		})

		return err
	})
	if err != nil {
		s.discardSubmission(ctx, created.ID)

		if isUniqueViolation(err) {
			return invalidField("email", alreadyRegistered)
		}
		return err
	}

	s.sessions.Put(ctx, registrationKey(event.ID), slug)

	writeJSON(w, http.StatusCreated, registrationResponse{Name: name, SigningSlug: slug})

	return nil
}

// getPublicSubmitter is a signer, for the signing page and the confirmation page.
func (s *Server) getPublicSubmitter(w http.ResponseWriter, r *http.Request) error {
	row, err := s.loadPublicSubmitter(r)
	if err != nil {
		return err
	}
	submitter := row.Submitter

	var event *publicEventSummary
	if row.EventSlug != nil && row.EventName != nil && row.EventKind != nil && row.EventStartsOn != nil {
		event = &publicEventSummary{
			Slug:     *row.EventSlug,
			Name:     *row.EventName,
			Kind:     *row.EventKind,
			StartsOn: row.EventStartsOn.Format(dateLayout),
		}
	}

	writeJSON(w, http.StatusOK, publicSubmitterResponse{
		Slug:          submitter.Slug,
		Name:          submitter.Name,
		Email:         submitter.Email,
		Status:        submitterStatus(submitter),
		CompletedAt:   utcPtr(submitter.CompletedAt),
		DocumentName:  row.DocumentName,
		OrganizerName: row.OrganizerName,
		Event:         event,
	})

	return nil
}

func (s *Server) downloadSignedCopy(w http.ResponseWriter, r *http.Request) error {
	row, err := s.loadPublicSubmitter(r)
	if err != nil {
		return err
	}

	fileURL, err := s.docuseal.SignedDocumentURL(r.Context(), row.SubmissionDocusealID)
	if err != nil {
		return err
	}

	return s.sendRemoteFile(w, r, fileURL)
}
