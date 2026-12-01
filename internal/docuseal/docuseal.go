// Package docuseal is the only place that talks to DocuSeal: API calls through the official SDK, the tokens for
// the embedded builder and form, and webhook verification.
package docuseal

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	sdk "github.com/docusealco/docuseal-go"
	"github.com/docusealco/docuseal-go/core"
	"github.com/google/uuid"
)

// ErrTemplateHasNoFields is returned when signers are invited to a template without any field.
var ErrTemplateHasNoFields = errors.New("docuseal: template does not contain fields")

// Error is any failed call to DocuSeal: the service rejected the request or could not be reached.
type Error struct {
	Op  string
	Err error
}

func (e *Error) Error() string { return fmt.Sprintf("docuseal: %s: %v", e.Op, e.Err) }

func (e *Error) Unwrap() error { return e.Err }

const (
	requestTimeout = 60 * time.Second
	// Creating a template sends the files themselves, up to several hundred megabytes.
	uploadTimeout = 5 * time.Minute
)

// Client makes the DocuSeal API calls, signs the embed tokens and verifies the webhooks of one configuration.
type Client struct {
	api     *sdk.Client
	uploads *http.Client
	cfg     Config
	now     func() time.Time
}

// NewClient returns a client for the DocuSeal host of the configuration.
func NewClient(cfg Config) *Client {
	return &Client{
		api: sdk.NewClient(
			cfg.APIKey,
			sdk.WithBaseURL(cfg.APIURL()),
			sdk.WithHTTPClient(&http.Client{Timeout: requestTimeout}),
		),
		uploads: &http.Client{Timeout: uploadTimeout},
		cfg:     cfg,
		now:     time.Now,
	}
}

// Configured reports whether the API key and the user email are set.
func (c *Client) Configured() bool {
	return c.cfg.APIKey != "" && c.cfg.UserEmail != ""
}

// File is a PDF to build a template from. Open is called once, when the file is sent.
type File struct {
	Name string
	Open func() (io.ReadCloser, error)
}

// Template is a template that DocuSeal created. Roles are the names of its parties.
type Template struct {
	ID         int64
	Slug       string
	ExternalID string
	Roles      []string
}

// Signer is a person invited to sign. Values prefill fields by name; Metadata is kept with the submitter.
type Signer struct {
	Name     string
	Email    string
	Role     string
	Values   map[string]any
	Metadata map[string]any
}

// Message replaces the default invitation email.
type Message struct {
	Subject string
	Body    string
}

// Submitter is a signer as DocuSeal stored it, with the external id that was generated for it.
type Submitter struct {
	ID         int64
	Slug       string
	ExternalID string
	Signer     Signer
}

// Submission is one sending of a template, with its submitters in the order of the signers.
type Submission struct {
	ID         int64
	Submitters []Submitter
}

// CreateTemplate uploads the files as one template in the folder of the account.
func (c *Client) CreateTemplate(ctx context.Context, name, folder string, files []File) (Template, error) {
	externalID := uuid.NewString()
	documents := make([]*sdk.CreateTemplateFromPdfDocumentParams, len(files))
	for i, file := range files {
		encoded, err := encodeFile(file)
		if err != nil {
			return Template{}, fmt.Errorf("read %s: %w", file.Name, err)
		}
		documents[i] = &sdk.CreateTemplateFromPdfDocumentParams{Name: file.Name, File: encoded}
	}

	template, err := c.api.CreateTemplateFromPdf(ctx, &sdk.CreateTemplateFromPdfParams{
		Name:       name,
		FolderName: folder,
		ExternalID: externalID,
		SharedLink: sdk.Bool(false),
		Documents:  documents,
	}, sdk.WithoutRetries(), sdk.WithHTTPClient(c.uploads))
	if err != nil {
		return Template{}, &Error{Op: "create template", Err: err}
	}

	return Template{
		ID:         int64(template.ID),
		Slug:       template.Slug,
		ExternalID: externalID,
		Roles:      roleNames(template.Submitters),
	}, nil
}

// TemplateRoles returns the party names of a template.
func (c *Client) TemplateRoles(ctx context.Context, templateID int64) ([]string, error) {
	template, err := c.api.GetTemplate(ctx, int(templateID))
	if err != nil {
		return nil, &Error{Op: "get template", Err: err}
	}

	return roleNames(template.Submitters), nil
}

// ArchiveTemplate archives a template in DocuSeal.
func (c *Client) ArchiveTemplate(ctx context.Context, templateID int64) error {
	if _, err := c.api.ArchiveTemplate(ctx, int(templateID)); err != nil {
		return &Error{Op: "archive template", Err: err}
	}

	return nil
}

// CreateSubmissionParams describes an invitation: who signs which template, and whether DocuSeal emails them.
// Message is optional.
type CreateSubmissionParams struct {
	TemplateID int64
	Signers    []Signer
	SendEmail  bool
	Message    *Message
}

// CreateSubmission invites the signers to a template. Every signer gets a random external id, which is how the
// returned submitters and later the webhooks are matched to local records.
func (c *Client) CreateSubmission(ctx context.Context, invitation CreateSubmissionParams) (Submission, error) {
	signers := invitation.Signers
	submitters := make([]*sdk.CreateSubmissionSubmitterParams, len(signers))
	for i, signer := range signers {
		submitters[i] = &sdk.CreateSubmissionSubmitterParams{
			Name:       signer.Name,
			Email:      signer.Email,
			Role:       signer.Role,
			ExternalID: uuid.NewString(),
			Values:     signer.Values,
			Metadata:   signer.Metadata,
		}
	}

	params := &sdk.CreateSubmissionParams{
		TemplateID: int(invitation.TemplateID),
		SendEmail:  sdk.Bool(invitation.SendEmail),
		ExpireAt:   c.now().UTC().AddDate(0, 1, 0).Format("2006-01-02 15:04:05 UTC"),
		Submitters: submitters,
	}
	if message := invitation.Message; message != nil {
		params.Message = &sdk.CreateSubmissionMessageParams{Subject: message.Subject, Body: message.Body}
	}

	created, err := c.api.CreateSubmission(ctx, params, sdk.WithoutRetries())
	if err != nil {
		if isTemplateWithoutFields(err) {
			return Submission{}, ErrTemplateHasNoFields
		}
		return Submission{}, &Error{Op: "create submission", Err: err}
	}

	submission := Submission{ID: int64(created.ID), Submitters: make([]Submitter, len(signers))}
	for i, invited := range submitters {
		found := false
		for _, submitter := range created.Submitters {
			if submitter.ExternalID != nil && *submitter.ExternalID == invited.ExternalID {
				submission.Submitters[i] = Submitter{
					ID:         int64(submitter.ID),
					Slug:       submitter.Slug,
					ExternalID: invited.ExternalID,
					Signer:     signers[i],
				}
				found = true
				break
			}
		}
		if !found {
			return Submission{}, &Error{Op: "create submission", Err: errors.New("a submitter is missing in the response")}
		}
	}

	return submission, nil
}

// ArchiveSubmission archives a submission in DocuSeal.
func (c *Client) ArchiveSubmission(ctx context.Context, submissionID int64) error {
	if _, err := c.api.ArchiveSubmission(ctx, int(submissionID)); err != nil {
		return &Error{Op: "archive submission", Err: err}
	}

	return nil
}

// SignedDocumentURL returns the URL of the merged document of a submission, or "" when there is none.
func (c *Client) SignedDocumentURL(ctx context.Context, submissionID int64) (string, error) {
	result, err := c.api.GetSubmissionDocuments(ctx, int(submissionID), &sdk.GetSubmissionDocumentsParams{
		Merge: sdk.Bool(true),
	})
	if err != nil {
		return "", &Error{Op: "get submission documents", Err: err}
	}
	if len(result.Documents) == 0 {
		return "", nil
	}

	return result.Documents[0].URL, nil
}

// AuditLogURL returns the URL of the audit log of a submission, or "" until the submission is completed.
func (c *Client) AuditLogURL(ctx context.Context, submissionID int64) (string, error) {
	submission, err := c.api.GetSubmission(ctx, int(submissionID))
	if err != nil {
		return "", &Error{Op: "get submission", Err: err}
	}
	if submission.AuditLogURL == nil {
		return "", nil
	}

	return *submission.AuditLogURL, nil
}

// isTemplateWithoutFields recognizes the one rejection that the user can fix: DocuSeal answers 422 and names the
// reason only in the message.
func isTemplateWithoutFields(err error) bool {
	var apiErr *core.APIError

	return errors.As(err, &apiErr) &&
		apiErr.StatusCode == http.StatusUnprocessableEntity &&
		strings.Contains(apiErr.Error(), "does not contain fields")
}

// encodeFile reads a file straight into the base64 string that the API takes, without holding the raw bytes too.
func encodeFile(file File) (string, error) {
	content, err := file.Open()
	if err != nil {
		return "", err
	}
	defer func() { _ = content.Close() }()

	var encoded strings.Builder
	encoder := base64.NewEncoder(base64.StdEncoding, &encoded)
	if _, err := io.Copy(encoder, content); err != nil {
		return "", err
	}
	if err := encoder.Close(); err != nil {
		return "", err
	}

	return encoded.String(), nil
}

func roleNames(submitters []*sdk.TemplateSubmitter) []string {
	names := make([]string, len(submitters))
	for i, submitter := range submitters {
		names[i] = submitter.Name
	}

	return names
}
