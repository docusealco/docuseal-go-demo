package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/docusealco/esignature-go-demo/internal/database"
	"github.com/docusealco/esignature-go-demo/internal/docuseal"
)

const (
	signerNameRequired = "Please enter a name for every signer."
	discardTimeout     = 30 * time.Second
)

var errNotOwnTemplate = invalidField("templateId", "Please choose one of your templates.")

type signerResponse struct {
	Name        string     `json:"name"`
	Email       *string    `json:"email"`
	Role        *string    `json:"role"`
	Status      status     `json:"status"`
	SigningSlug string     `json:"signingSlug"`
	CompletedAt *time.Time `json:"completedAt"`
}

type documentResponse struct {
	ID          int64            `json:"id"`
	Status      status           `json:"status"`
	Template    templateResponse `json:"template"`
	Event       *eventSummary    `json:"event"`
	Signers     []signerResponse `json:"signers"`
	CompletedAt *time.Time       `json:"completedAt"`
	ArchivedAt  *time.Time       `json:"archivedAt"`
	CreatedAt   time.Time        `json:"createdAt"`
}

type documentCounts struct {
	All           int64 `json:"all"`
	Registrations int64 `json:"registrations"`
	OneOff        int64 `json:"oneOff"`
	Archived      int64 `json:"archived"`
}

type documentPage struct {
	page[documentResponse]
	Counts documentCounts `json:"counts"`
}

type documentWithTokensResponse struct {
	documentResponse
	BuilderToken *string `json:"builderToken"`
	PreviewToken *string `json:"previewToken"`
}

func newDocumentResponse(row database.GetDocumentRow, submitters []database.Submitter) documentResponse {
	response := documentResponse{
		ID:          row.Document.ID,
		Status:      statusDraft,
		Template:    newTemplateResponse(row.Template),
		Signers:     make([]signerResponse, len(submitters)),
		CompletedAt: utcPtr(row.SubmissionCompletedAt),
		ArchivedAt:  utcPtr(row.Document.ArchivedAt),
		CreatedAt:   row.Document.CreatedAt.UTC(),
	}
	if row.Document.SubmissionID != nil {
		response.Status = submissionStatus(row.SubmissionCompletedAt, row.SubmissionExpiredAt, submitters)
	}
	if row.EventID != nil && row.EventName != nil {
		response.Event = &eventSummary{ID: *row.EventID, Name: *row.EventName}
	}
	for i, submitter := range submitters {
		response.Signers[i] = signerResponse{
			Name:        submitter.Name,
			Email:       submitter.Email,
			Role:        submitter.Role,
			Status:      submitterStatus(submitter),
			SigningSlug: submitter.Slug,
			CompletedAt: utcPtr(submitter.CompletedAt),
		}
	}

	return response
}

type signerInput struct {
	Role  *string `json:"role"`
	Name  string  `json:"name"`
	Email *string `json:"email"`
}

// invitationInput is the signers form: who signs, and the invitation email.
type invitationInput struct {
	TemplateID int64         `json:"templateId"`
	Signers    []signerInput `json:"signers"`
	SendEmail  bool          `json:"sendEmail"`
	Message    *struct {
		Subject *string `json:"subject"`
		Body    *string `json:"body"`
	} `json:"message"`
}

// invitation validates the form and converts it for DocuSeal: every signer needs a name, the email is optional.
func (in invitationInput) invitation() (docuseal.CreateSubmissionParams, error) {
	var v validation

	if len(in.Signers) == 0 {
		v.add("signers", signerNameRequired)
	}

	signers := make([]docuseal.Signer, len(in.Signers))
	for i, signer := range in.Signers {
		name, email := strings.TrimSpace(signer.Name), normalizeEmail(deref(signer.Email))
		if name == "" {
			v.add("signers", signerNameRequired)
		}
		if email != "" && !isEmail(email) {
			v.add("signers", "Please enter a valid email address.")
		}
		signers[i] = docuseal.Signer{Name: name, Email: email, Role: strings.TrimSpace(deref(signer.Role))}
	}

	var message *docuseal.Message
	if in.Message != nil {
		subject, body := strings.TrimSpace(deref(in.Message.Subject)), strings.TrimSpace(deref(in.Message.Body))
		if subject != "" || body != "" {
			message = &docuseal.Message{Subject: subject, Body: body}
		}
	}

	return docuseal.CreateSubmissionParams{Signers: signers, SendEmail: in.SendEmail, Message: message}, v.err()
}

// invite creates the submission of a template in DocuSeal.
func (s *Server) invite(
	ctx context.Context, template database.Template, invitation docuseal.CreateSubmissionParams,
) (docuseal.Submission, error) {
	invitation.TemplateID = template.DocusealID

	submission, err := s.docuseal.CreateSubmission(ctx, invitation)
	if errors.Is(err, docuseal.ErrTemplateHasNoFields) {
		return submission, invalid("Please add at least one field before inviting signers.")
	}

	return submission, err
}

// saveSubmission stores a submission that DocuSeal created, with its submitters.
func saveSubmission(
	ctx context.Context, queries *database.Queries, template database.Template, created docuseal.Submission,
) (database.Submission, []database.Submitter, error) {
	submission, err := queries.CreateSubmission(ctx, database.CreateSubmissionParams{
		AccountID:  template.AccountID,
		TemplateID: template.ID,
		DocusealID: created.ID,
	})
	if err != nil {
		return submission, nil, err
	}

	submitters := make([]database.Submitter, len(created.Submitters))
	for i, submitter := range created.Submitters {
		submitters[i], err = queries.CreateSubmitter(ctx, database.CreateSubmitterParams{
			SubmissionID: submission.ID,
			DocusealID:   submitter.ID,
			Slug:         submitter.Slug,
			ExternalID:   submitter.ExternalID,
			Name:         submitter.Signer.Name,
			Email:        nullable(submitter.Signer.Email),
			Role:         nullable(submitter.Signer.Role),
		})
		if err != nil {
			return submission, nil, err
		}
	}

	return submission, submitters, nil
}

// loadDocument loads the document of the path for the signed-in account, with its signers.
func (s *Server) loadDocument(r *http.Request) (database.GetDocumentRow, []database.Submitter, error) {
	id, err := pathID(r)
	if err != nil {
		return database.GetDocumentRow{}, nil, err
	}

	return s.documentByID(r.Context(), id, accountFrom(r.Context()).ID)
}

func (s *Server) documentByID(
	ctx context.Context, id, accountID int64,
) (database.GetDocumentRow, []database.Submitter, error) {
	row, err := s.queries.GetDocument(ctx, database.GetDocumentParams{ID: id, AccountID: accountID})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, nil, errNotFound
	}
	if err != nil || row.Document.SubmissionID == nil {
		return row, nil, err
	}

	submitters, err := s.queries.ListSubmitters(ctx, []int64{*row.Document.SubmissionID})

	return row, submitters, err
}

func (s *Server) respondDocument(w http.ResponseWriter, r *http.Request, code int, id int64) error {
	row, submitters, err := s.documentByID(r.Context(), id, accountFrom(r.Context()).ID)
	if err != nil {
		return err
	}
	writeJSON(w, code, newDocumentResponse(row, submitters))

	return nil
}

func (s *Server) listDocuments(w http.ResponseWriter, r *http.Request) error {
	ctx, account := r.Context(), accountFrom(r.Context())

	number, err := pageParam(r)
	if err != nil {
		return err
	}

	counts, err := s.queries.CountDocuments(ctx, account.ID)
	if err != nil {
		return err
	}

	rows, err := s.queries.ListDocuments(ctx, database.ListDocumentsParams{
		AccountID: account.ID,
		Tab:       r.URL.Query().Get("tab"),
		Limit:     pageSize + 1,
		Offset:    (number - 1) * pageSize,
	})
	if err != nil {
		return err
	}

	var submissionIDs []int64
	for _, row := range rows {
		if row.Document.SubmissionID != nil {
			submissionIDs = append(submissionIDs, *row.Document.SubmissionID)
		}
	}
	submitters, err := s.queries.ListSubmitters(ctx, submissionIDs)
	if err != nil {
		return err
	}
	bySubmission := map[int64][]database.Submitter{}
	for _, submitter := range submitters {
		bySubmission[submitter.SubmissionID] = append(bySubmission[submitter.SubmissionID], submitter)
	}

	writeJSON(w, http.StatusOK, documentPage{
		page: newPage(rows, number, func(row database.ListDocumentsRow) documentResponse {
			var signers []database.Submitter
			if row.Document.SubmissionID != nil {
				signers = bySubmission[*row.Document.SubmissionID]
			}

			return newDocumentResponse(database.GetDocumentRow(row), signers)
		}),
		Counts: documentCounts(counts),
	})

	return nil
}

// createDocument sends one of the account's templates to signers.
func (s *Server) createDocument(w http.ResponseWriter, r *http.Request) error {
	ctx, account := r.Context(), accountFrom(r.Context())

	var input invitationInput
	if err := decodeJSON(w, r, &input); err != nil {
		return err
	}
	invitation, err := input.invitation()
	if err != nil {
		return err
	}
	if input.TemplateID <= 0 {
		return invalidField("templateId", "Please choose a template.")
	}

	template, err := s.queries.GetTemplate(ctx, database.GetTemplateParams{ID: input.TemplateID, AccountID: account.ID})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && template.ArchivedAt != nil {
		return errNotOwnTemplate
	}
	if err != nil {
		return err
	}

	created, err := s.invite(ctx, template, invitation)
	if err != nil {
		return err
	}

	var id int64
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		queries := s.queries.WithTx(tx)

		if _, err := queries.LockActiveTemplate(ctx, template.ID); errors.Is(err, pgx.ErrNoRows) {
			// The template was archived while the signers were being invited.
			return errNotOwnTemplate
		} else if err != nil {
			return err
		}

		submission, _, err := saveSubmission(ctx, queries, template, created)
		if err != nil {
			return err
		}

		id, err = queries.CreateDocument(ctx, database.CreateDocumentParams{
			AccountID:    account.ID,
			TemplateID:   template.ID,
			SubmissionID: &submission.ID,
		})

		return err
	})
	if err != nil {
		s.discardSubmission(ctx, created.ID)

		return err
	}

	return s.respondDocument(w, r, http.StatusCreated, id)
}

// uploadDocument creates a draft with its own template, which is not listed among the reusable templates.
func (s *Server) uploadDocument(w http.ResponseWriter, r *http.Request) error {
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

	var id int64
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		queries := s.queries.WithTx(tx)

		template, err := queries.CreateTemplate(ctx, newTemplateParams(account, uploaded.Name, created, false))
		if err != nil {
			return err
		}

		id, err = queries.CreateDocument(ctx, database.CreateDocumentParams{
			AccountID:  account.ID,
			TemplateID: template.ID,
		})

		return err
	})
	if err != nil {
		s.discardTemplate(ctx, created.ID)

		return err
	}

	return s.respondDocument(w, r, http.StatusCreated, id)
}

// getDocument adds the token its embed needs: the builder for a draft, the first signer's form in preview mode
// once the document is sent.
func (s *Server) getDocument(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()

	row, submitters, err := s.loadDocument(r)
	if err != nil {
		return err
	}

	var builderToken, previewToken *string

	if row.Document.SubmissionID == nil && row.Document.ArchivedAt == nil {
		if row.Template, err = s.withRoles(ctx, row.Template); err != nil {
			return err
		}

		token, err := s.docuseal.BuilderToken(accountFrom(ctx).Email, row.Template.DocusealID)
		if err != nil {
			return err
		}
		builderToken = &token
	}

	if len(submitters) > 0 {
		token, err := s.docuseal.DocumentPreviewToken(submitters[0].Slug)
		if err != nil {
			return err
		}
		previewToken = &token
	}

	writeJSON(w, http.StatusOK, documentWithTokensResponse{
		documentResponse: newDocumentResponse(row, submitters),
		BuilderToken:     builderToken,
		PreviewToken:     previewToken,
	})

	return nil
}

func (s *Server) sendDocument(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()

	row, _, err := s.loadDocument(r)
	if err != nil {
		return err
	}
	if row.Document.SubmissionID != nil || row.Document.ArchivedAt != nil {
		return errNotFound
	}

	var input invitationInput
	if err := decodeJSON(w, r, &input); err != nil {
		return err
	}

	invitation, err := input.invitation()
	if err != nil {
		return err
	}

	created, err := s.invite(ctx, row.Template, invitation)
	if err != nil {
		return err
	}

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		queries := s.queries.WithTx(tx)

		submission, _, err := saveSubmission(ctx, queries, row.Template, created)
		if err != nil {
			return err
		}

		sent, err := queries.SetDocumentSubmission(ctx, database.SetDocumentSubmissionParams{
			ID:           row.Document.ID,
			AccountID:    row.Document.AccountID,
			SubmissionID: &submission.ID,
		})
		if err != nil {
			return err
		}
		if sent == 0 {
			return errNotFound
		}

		return nil
	})
	if err != nil {
		s.discardSubmission(ctx, created.ID)

		return err
	}

	return s.respondDocument(w, r, http.StatusOK, row.Document.ID)
}

// discardSubmission archives a DocuSeal submission that could not be stored here, because the local write failed
// or lost a race with another request, so that it is not left behind without a local record. Every handler that
// creates something in DocuSeal before writing to the database does this. The request context may already be
// cancelled, so it is not used.
func (s *Server) discardSubmission(ctx context.Context, submissionID int64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discardTimeout)
	defer cancel()

	if err := s.docuseal.ArchiveSubmission(ctx, submissionID); err != nil {
		s.logger.ErrorContext(ctx, "could not archive an unused DocuSeal submission", "id", submissionID, "error", err)
	}
}

// discardTemplate does the same for a template.
func (s *Server) discardTemplate(ctx context.Context, templateID int64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discardTimeout)
	defer cancel()

	if err := s.docuseal.ArchiveTemplate(ctx, templateID); err != nil {
		s.logger.ErrorContext(ctx, "could not archive an unused DocuSeal template", "id", templateID, "error", err)
	}
}

// archiveDocument archives the submission in DocuSeal, then the document here.
func (s *Server) archiveDocument(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()

	row, _, err := s.loadDocument(r)
	if err != nil {
		return err
	}

	if row.Document.ArchivedAt == nil {
		if row.SubmissionDocusealID != nil {
			if err := s.docuseal.ArchiveSubmission(ctx, *row.SubmissionDocusealID); err != nil {
				return err
			}
		}
		err := s.queries.ArchiveDocument(ctx, database.ArchiveDocumentParams{
			ID:        row.Document.ID,
			AccountID: row.Document.AccountID,
		})
		if err != nil {
			return err
		}
	}

	return s.respondDocument(w, r, http.StatusOK, row.Document.ID)
}

func (s *Server) downloadDocument(w http.ResponseWriter, r *http.Request) error {
	row, _, err := s.loadDocument(r)
	if err != nil {
		return err
	}
	if row.SubmissionDocusealID == nil {
		return errNotFound
	}

	fileURL, err := s.docuseal.SignedDocumentURL(r.Context(), *row.SubmissionDocusealID)
	if err != nil {
		return err
	}

	return s.sendRemoteFile(w, r, fileURL)
}

func (s *Server) downloadDocumentAuditLog(w http.ResponseWriter, r *http.Request) error {
	row, _, err := s.loadDocument(r)
	if err != nil {
		return err
	}
	if row.SubmissionDocusealID == nil {
		return errNotFound
	}

	fileURL, err := s.docuseal.AuditLogURL(r.Context(), *row.SubmissionDocusealID)
	if err != nil {
		return err
	}

	return s.sendRemoteFile(w, r, fileURL)
}
