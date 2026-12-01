package server

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/docusealco/esignature-go-demo/internal/database"
)

const pastDate = "The event date cannot be in the past."

type templateSummary struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type eventSummary struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type eventResponse struct {
	ID               int64              `json:"id"`
	Slug             string             `json:"slug"`
	Name             string             `json:"name"`
	Kind             database.EventKind `json:"kind"`
	StartsOn         string             `json:"startsOn"`
	Description      *string            `json:"description"`
	RegistrationOpen bool               `json:"registrationOpen"`
	Template         *templateSummary   `json:"template"`
	AttendeesCount   int64              `json:"attendeesCount"`
	SignedCount      int64              `json:"signedCount"`
	ArchivedAt       *time.Time         `json:"archivedAt"`
	CreatedAt        time.Time          `json:"createdAt"`
}

type archiveCounts struct {
	Active   int64 `json:"active"`
	Archived int64 `json:"archived"`
}

type attendeeResponse struct {
	ID               int64      `json:"id"`
	Name             string     `json:"name"`
	Email            string     `json:"email"`
	Status           status     `json:"status"`
	SignedAt         *time.Time `json:"signedAt"`
	SigningSlug      string     `json:"signingSlug"`
	DocumentID       *int64     `json:"documentId"`
	DocumentArchived bool       `json:"documentArchived"`
	CreatedAt        time.Time  `json:"createdAt"`
}

func newEventResponse(row database.GetEventRow) eventResponse {
	event := row.Event
	response := eventResponse{
		ID:               event.ID,
		Slug:             event.Slug,
		Name:             event.Name,
		Kind:             event.Kind,
		StartsOn:         event.StartsOn.Format(dateLayout),
		Description:      event.Description,
		RegistrationOpen: registrationOpen(event),
		AttendeesCount:   row.AttendeesCount,
		SignedCount:      row.SignedCount,
		ArchivedAt:       utcPtr(event.ArchivedAt),
		CreatedAt:        event.CreatedAt.UTC(),
	}
	if event.TemplateID != nil && row.TemplateName != nil {
		response.Template = &templateSummary{ID: *event.TemplateID, Name: *row.TemplateName}
	}

	return response
}

// newAttendeeResponse reports the status of the attendee's document, which has the attendee as its only signer.
func newAttendeeResponse(row database.ListAttendeesRow) attendeeResponse {
	return attendeeResponse{
		ID:    row.Attendee.ID,
		Name:  row.Attendee.Name,
		Email: row.Attendee.Email,
		Status: submissionStatus(
			row.SubmissionCompletedAt, row.SubmissionExpiredAt, []database.Submitter{row.Submitter},
		),
		SignedAt:         utcPtr(row.Submitter.CompletedAt),
		SigningSlug:      row.Submitter.Slug,
		DocumentID:       row.DocumentID,
		DocumentArchived: row.DocumentArchivedAt != nil,
		CreatedAt:        row.Attendee.CreatedAt.UTC(),
	}
}

type eventPage struct {
	page[eventResponse]
	Counts archiveCounts `json:"counts"`
}

type eventTemplateResponse struct {
	Template     templateResponse `json:"template"`
	BuilderToken string           `json:"builderToken"`
	OtherEvents  []eventSummary   `json:"otherEvents"`
}

// loadEvent loads the event of the path for the signed-in account.
func (s *Server) loadEvent(r *http.Request) (database.GetEventRow, error) {
	id, err := pathID(r)
	if err != nil {
		return database.GetEventRow{}, err
	}

	return s.eventByID(r.Context(), id, accountFrom(r.Context()).ID)
}

func (s *Server) loadActiveEvent(r *http.Request) (database.GetEventRow, error) {
	row, err := s.loadEvent(r)
	if err == nil && row.Event.ArchivedAt != nil {
		return row, errNotFound
	}

	return row, err
}

func (s *Server) eventByID(ctx context.Context, id, accountID int64) (database.GetEventRow, error) {
	row, err := s.queries.GetEvent(ctx, database.GetEventParams{ID: id, AccountID: accountID})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, errNotFound
	}

	return row, err
}

// respondEvent reloads the event after a change, so the response carries the current template and counts.
func (s *Server) respondEvent(w http.ResponseWriter, r *http.Request, code int, id int64) error {
	row, err := s.eventByID(r.Context(), id, accountFrom(r.Context()).ID)
	if err != nil {
		return err
	}
	writeJSON(w, code, newEventResponse(row))

	return nil
}

func (s *Server) listEvents(w http.ResponseWriter, r *http.Request) error {
	ctx, account := r.Context(), accountFrom(r.Context())

	number, err := pageParam(r)
	if err != nil {
		return err
	}

	counts, err := s.queries.CountEvents(ctx, account.ID)
	if err != nil {
		return err
	}

	rows, err := s.queries.ListEvents(ctx, database.ListEventsParams{
		AccountID: account.ID,
		Archived:  r.URL.Query().Get("archived") == "true",
		Limit:     pageSize + 1,
		Offset:    (number - 1) * pageSize,
	})
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, eventPage{
		page: newPage(rows, number, func(row database.ListEventsRow) eventResponse {
			return newEventResponse(database.GetEventRow(row))
		}),
		Counts: archiveCounts(counts),
	})

	return nil
}

type eventInput struct {
	Name        *string        `json:"name"`
	Kind        *string        `json:"kind"`
	StartsOn    *string        `json:"startsOn"`
	Description optionalString `json:"description"`
}

type eventValues struct {
	Name        string
	Kind        database.EventKind
	StartsOn    time.Time
	Description *string
}

// complete makes every property present, so that apply validates all of them: what a new event needs.
func (in eventInput) complete() eventInput {
	empty := ""
	if in.Name == nil {
		in.Name = &empty
	}
	if in.Kind == nil {
		in.Kind = &empty
	}
	if in.StartsOn == nil {
		in.StartsOn = &empty
	}
	in.Description.Set = true

	return in
}

// apply validates the properties that are present and copies them onto the values. A property that is absent
// keeps its value.
func (in eventInput) apply(values *eventValues) error {
	var v validation

	if in.Name != nil {
		values.Name = strings.TrimSpace(*in.Name)
		if values.Name == "" {
			v.add("name", "Please enter the event name.")
		}
	}

	if in.Kind != nil {
		values.Kind = database.EventKind(*in.Kind)
		if !values.Kind.Valid() {
			v.add("kind", "Please choose the event type.")
		}
	}

	if in.StartsOn != nil {
		startsOn, err := time.Parse(dateLayout, *in.StartsOn)
		if err != nil {
			v.add("startsOn", "Please enter the event date.")
		}
		values.StartsOn = startsOn
	}

	if in.Description.Set {
		values.Description = nil
		if description := strings.TrimSpace(deref(in.Description.Value)); description != "" {
			values.Description = &description
		}
	}

	return v.err()
}

func (s *Server) createEvent(w http.ResponseWriter, r *http.Request) error {
	var (
		input  eventInput
		values eventValues
	)
	if err := decodeJSON(w, r, &input); err != nil {
		return err
	}
	if err := input.complete().apply(&values); err != nil {
		return err
	}
	if values.StartsOn.Before(today()) {
		return invalidField("startsOn", pastDate)
	}

	id, err := s.queries.CreateEvent(r.Context(), database.CreateEventParams{
		AccountID:   accountFrom(r.Context()).ID,
		Slug:        strings.ToLower(rand.Text()),
		Name:        values.Name,
		Kind:        values.Kind,
		StartsOn:    values.StartsOn,
		Description: values.Description,
	})
	if err != nil {
		return err
	}

	return s.respondEvent(w, r, http.StatusCreated, id)
}

func (s *Server) getEvent(w http.ResponseWriter, r *http.Request) error {
	row, err := s.loadEvent(r)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, newEventResponse(row))

	return nil
}

// updateEvent checks the date only when it changes, so an event that is already in the past can still be edited.
func (s *Server) updateEvent(w http.ResponseWriter, r *http.Request) error {
	row, err := s.loadActiveEvent(r)
	if err != nil {
		return err
	}
	event := row.Event

	var input eventInput
	if err := decodeJSON(w, r, &input); err != nil {
		return err
	}

	values := eventValues{Name: event.Name, Kind: event.Kind, StartsOn: event.StartsOn, Description: event.Description}
	if err := input.apply(&values); err != nil {
		return err
	}
	if !values.StartsOn.Equal(event.StartsOn) && values.StartsOn.Before(today()) {
		return invalidField("startsOn", pastDate)
	}

	// Only what the request carries is written, and only while the event is still active.
	params := database.UpdateEventParams{
		ID:             event.ID,
		AccountID:      event.AccountID,
		SetDescription: input.Description.Set,
		Description:    values.Description,
	}
	if input.Name != nil {
		params.Name = &values.Name
	}
	if input.Kind != nil {
		params.Kind = &values.Kind
	}
	if input.StartsOn != nil {
		params.StartsOn = &values.StartsOn
	}

	updated, err := s.queries.UpdateEvent(r.Context(), params)
	if err != nil {
		return err
	}
	if updated == 0 {
		return errNotFound
	}

	return s.respondEvent(w, r, http.StatusOK, event.ID)
}

// archiveEvent leaves an event that is already archived as it is.
func (s *Server) archiveEvent(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}

	err = s.queries.ArchiveEvent(r.Context(), database.ArchiveEventParams{ID: id, AccountID: accountFrom(r.Context()).ID})
	if err != nil {
		return err
	}

	return s.respondEvent(w, r, http.StatusOK, id)
}

func (s *Server) listEventAttendees(w http.ResponseWriter, r *http.Request) error {
	row, err := s.loadEvent(r)
	if err != nil {
		return err
	}
	number, err := pageParam(r)
	if err != nil {
		return err
	}

	rows, err := s.queries.ListAttendees(r.Context(), database.ListAttendeesParams{
		EventID:   row.Event.ID,
		AccountID: row.Event.AccountID,
		Limit:     pageSize + 1,
		Offset:    (number - 1) * pageSize,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, newPage(rows, number, newAttendeeResponse))

	return nil
}

// getEventTemplate is what the Fields step needs: the template, a builder token and the other events that share
// the template.
func (s *Server) getEventTemplate(w http.ResponseWriter, r *http.Request) error {
	ctx, account := r.Context(), accountFrom(r.Context())

	row, err := s.loadActiveEvent(r)
	if err != nil {
		return err
	}
	if row.Event.TemplateID == nil {
		return errNotFound
	}

	template, err := s.queries.GetTemplate(ctx, database.GetTemplateParams{ID: *row.Event.TemplateID, AccountID: account.ID})
	if err != nil {
		return err
	}

	token, err := s.docuseal.BuilderToken(account.Email, template.DocusealID)
	if err != nil {
		return err
	}

	others, err := s.queries.ListOtherEventsUsingTemplate(ctx, database.ListOtherEventsUsingTemplateParams{
		AccountID:  account.ID,
		TemplateID: &template.ID,
		ID:         row.Event.ID,
	})
	if err != nil {
		return err
	}
	otherEvents := make([]eventSummary, len(others))
	for i, other := range others {
		otherEvents[i] = eventSummary(other)
	}

	writeJSON(w, http.StatusOK, eventTemplateResponse{
		Template:     newTemplateResponse(template),
		BuilderToken: token,
		OtherEvents:  otherEvents,
	})

	return nil
}

func (s *Server) attachEventTemplate(w http.ResponseWriter, r *http.Request) error {
	ctx, account := r.Context(), accountFrom(r.Context())

	row, err := s.loadActiveEvent(r)
	if err != nil {
		return err
	}

	var input struct {
		TemplateID int64 `json:"templateId"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		return err
	}

	// The statement itself requires an active reusable template of the account.
	attached, err := s.queries.SetEventTemplate(ctx, database.SetEventTemplateParams{
		ID:         row.Event.ID,
		AccountID:  account.ID,
		TemplateID: input.TemplateID,
	})
	if err != nil {
		return err
	}
	if attached == 0 {
		return errNotOwnTemplate
	}

	return s.respondEvent(w, r, http.StatusOK, row.Event.ID)
}

func (s *Server) uploadEventTemplate(w http.ResponseWriter, r *http.Request) error {
	ctx, account := r.Context(), accountFrom(r.Context())

	row, err := s.loadActiveEvent(r)
	if err != nil {
		return err
	}

	uploaded, err := readUpload(w, r)
	if err != nil {
		return err
	}
	defer uploaded.remove()

	created, err := s.docuseal.CreateTemplate(ctx, uploaded.Name, account.Name, uploaded.Files)
	if err != nil {
		return err
	}

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		queries := s.queries.WithTx(tx)

		template, err := queries.CreateTemplate(ctx, newTemplateParams(account, uploaded.Name, created, true))
		if err != nil {
			return err
		}

		attached, err := queries.SetEventTemplate(ctx, database.SetEventTemplateParams{
			ID:         row.Event.ID,
			AccountID:  account.ID,
			TemplateID: template.ID,
		})
		if err == nil && attached == 0 {
			// The event was archived while the template was being created.
			return errNotFound
		}

		return err
	})
	if err != nil {
		s.discardTemplate(ctx, created.ID)

		return err
	}

	return s.respondEvent(w, r, http.StatusCreated, row.Event.ID)
}
