package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/docusealco/esignature-go-demo/internal/database"
)

const maxWebhookBytes = 1 << 20

var errUnverifiedWebhook = &apiError{Status: http.StatusUnauthorized, Message: "The webhook could not be verified."}

type webhookEvent struct {
	EventType string `json:"event_type"`
	Data      struct {
		// json.Number reads the id whether it is sent as a number or as a string of digits.
		ID          json.Number `json:"id"`
		ExternalID  *string     `json:"external_id"`
		OpenedAt    *string     `json:"opened_at"`
		StartedAt   *string     `json:"started_at"`
		DeclinedAt  *string     `json:"declined_at"`
		CompletedAt *string     `json:"completed_at"`
		ExpireAt    *string     `json:"expire_at"`
		Submitters  []struct {
			ExternalID *string `json:"external_id"`
		} `json:"submitters"`
	} `json:"data"`
}

// receiveDocusealWebhook applies status updates from DocuSeal. The signature covers the exact bytes that were
// sent, so the body is read raw and verified before it is parsed. Events that match nothing are accepted and
// ignored: the random external id is what keeps an unauthenticated request from touching arbitrary records.
func (s *Server) receiveDocusealWebhook(w http.ResponseWriter, r *http.Request) error {
	lift := limitBodyTime(w, bodyTimeout)
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBytes))
	lift()
	if bodyTimedOut(r, err) {
		return errBodyTimeout
	}
	if err != nil {
		return err
	}

	if !s.docuseal.VerifyWebhook(r.Header, body) {
		return errUnverifiedWebhook
	}
	var event webhookEvent
	if err := json.Unmarshal(body, &event); err != nil {
		var syntaxErr *json.SyntaxError
		if errors.As(err, &syntaxErr) {
			return errNotJSON
		}

		// A payload of another shape is none of the events handled here.
		return nil
	}
	docusealID, err := strconv.ParseInt(event.Data.ID.String(), 10, 64)
	if err != nil || docusealID <= 0 {
		return nil
	}

	switch event.EventType {
	case "form.viewed", "form.started", "form.declined", "form.completed":
		return s.recordSubmitterEvent(r.Context(), event, docusealID)
	case "submission.expired":
		return s.expireSubmission(r.Context(), event, docusealID)
	}

	return nil
}

func (s *Server) recordSubmitterEvent(ctx context.Context, event webhookEvent, docusealID int64) error {
	data := event.Data
	if data.ExternalID == nil || *data.ExternalID == "" {
		return nil
	}

	params := database.RecordSubmitterEventParams{ExternalID: *data.ExternalID, DocusealID: docusealID}
	switch event.EventType {
	case "form.viewed":
		params.OpenedAt = webhookTime(data.OpenedAt)
	case "form.started":
		params.StartedAt = webhookTime(data.StartedAt)
	case "form.declined":
		params.DeclinedAt = webhookTime(data.DeclinedAt)
	case "form.completed":
		params.CompletedAt = webhookTime(data.CompletedAt)
	}

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		queries := s.queries.WithTx(tx)

		submitter, err := queries.RecordSubmitterEvent(ctx, params)
		if err != nil {
			return err
		}

		// The submission is completed once every one of its submitters is. The lock makes two signers who
		// complete at the same moment take turns, so the second one sees the first as completed.
		if err := queries.LockSubmission(ctx, submitter.SubmissionID); err != nil {
			return err
		}

		return queries.CompleteSubmission(ctx, database.CompleteSubmissionParams{
			ID:          submitter.SubmissionID,
			CompletedAt: submitter.CompletedAt,
		})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}

	return err
}

// expireSubmission finds the submission through the external ids of its submitters and requires the DocuSeal id
// to match.
func (s *Server) expireSubmission(ctx context.Context, event webhookEvent, docusealID int64) error {
	var externalIDs []string
	for _, submitter := range event.Data.Submitters {
		if submitter.ExternalID != nil {
			externalIDs = append(externalIDs, *submitter.ExternalID)
		}
	}
	if len(externalIDs) == 0 {
		return nil
	}

	return s.queries.ExpireSubmission(ctx, database.ExpireSubmissionParams{
		DocusealID:  docusealID,
		ExpiredAt:   webhookTime(event.Data.ExpireAt),
		ExternalIDs: externalIDs,
	})
}

// webhookTime parses a time of the payload and falls back to now when it is missing or unreadable.
func webhookTime(value *string) *time.Time {
	parsed := time.Now().UTC()
	if value != nil {
		if t, err := time.Parse(time.RFC3339, *value); err == nil {
			parsed = t.UTC()
		}
	}

	return &parsed
}
