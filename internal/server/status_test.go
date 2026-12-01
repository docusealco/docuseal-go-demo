package server

import (
	"testing"
	"time"

	"github.com/docusealco/esignature-go-demo/internal/database"
)

func TestSubmitterStatus(t *testing.T) {
	now := time.Now()

	tests := []struct {
		want      status
		submitter database.Submitter
	}{
		{statusAwaiting, database.Submitter{}},
		{statusOpened, database.Submitter{OpenedAt: &now}},
		{statusStarted, database.Submitter{OpenedAt: &now, StartedAt: &now}},
		{statusDeclined, database.Submitter{OpenedAt: &now, StartedAt: &now, DeclinedAt: &now}},
		{statusCompleted, database.Submitter{OpenedAt: &now, DeclinedAt: &now, CompletedAt: &now}},
	}

	for _, test := range tests {
		t.Run(string(test.want), func(t *testing.T) {
			if got := submitterStatus(test.submitter); got != test.want {
				t.Errorf("submitterStatus() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestSubmissionStatus(t *testing.T) {
	now := time.Now()
	awaiting := database.Submitter{}
	opened := database.Submitter{OpenedAt: &now}
	started := database.Submitter{StartedAt: &now}
	declined := database.Submitter{DeclinedAt: &now}
	completed := database.Submitter{CompletedAt: &now}

	tests := []struct {
		name        string
		completedAt *time.Time
		expiredAt   *time.Time
		submitters  []database.Submitter
		want        status
	}{
		{name: "least advanced signer", submitters: []database.Submitter{completed, started, opened}, want: statusOpened},
		{name: "one signer still awaiting", submitters: []database.Submitter{completed, awaiting}, want: statusAwaiting},
		{name: "declined wins", submitters: []database.Submitter{completed, declined, awaiting}, want: statusDeclined},
		{name: "all completed", completedAt: &now, submitters: []database.Submitter{completed, completed}, want: statusCompleted},
		{name: "expired", expiredAt: &now, submitters: []database.Submitter{opened}, want: statusExpired},
		{name: "completed before it expired", completedAt: &now, expiredAt: &now, submitters: []database.Submitter{completed}, want: statusCompleted},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := submissionStatus(test.completedAt, test.expiredAt, test.submitters); got != test.want {
				t.Errorf("submissionStatus() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestRegistrationOpen(t *testing.T) {
	now := time.Now()
	templateID := int64(1)
	yesterday, tomorrow := today().AddDate(0, 0, -1), today().AddDate(0, 0, 1)

	tests := []struct {
		name  string
		event database.Event
		want  bool
	}{
		{name: "today with a template", event: database.Event{TemplateID: &templateID, StartsOn: today()}, want: true},
		{name: "upcoming with a template", event: database.Event{TemplateID: &templateID, StartsOn: tomorrow}, want: true},
		{name: "no template", event: database.Event{StartsOn: tomorrow}},
		{name: "past", event: database.Event{TemplateID: &templateID, StartsOn: yesterday}},
		{name: "archived", event: database.Event{TemplateID: &templateID, StartsOn: tomorrow, ArchivedAt: &now}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := registrationOpen(test.event); got != test.want {
				t.Errorf("registrationOpen() = %v, want %v", got, test.want)
			}
		})
	}
}
