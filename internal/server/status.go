package server

import (
	"time"

	"github.com/docusealco/esignature-go-demo/internal/database"
)

// status is where a signer, a submission or a document stands. A submission takes the least advanced status of
// its signers, in the order of submissionOrder.
type status string

const (
	statusDraft     status = "draft"
	statusAwaiting  status = "awaiting"
	statusOpened    status = "opened"
	statusStarted   status = "started"
	statusCompleted status = "completed"
	statusDeclined  status = "declined"
	statusExpired   status = "expired"
)

var submissionOrder = []status{statusDeclined, statusAwaiting, statusOpened, statusStarted, statusCompleted}

func submitterStatus(submitter database.Submitter) status {
	switch {
	case submitter.CompletedAt != nil:
		return statusCompleted
	case submitter.DeclinedAt != nil:
		return statusDeclined
	case submitter.StartedAt != nil:
		return statusStarted
	case submitter.OpenedAt != nil:
		return statusOpened
	default:
		return statusAwaiting
	}
}

func submissionStatus(completedAt, expiredAt *time.Time, submitters []database.Submitter) status {
	if expiredAt != nil && completedAt == nil {
		return statusExpired
	}

	found := map[status]bool{}
	for _, submitter := range submitters {
		found[submitterStatus(submitter)] = true
	}
	for _, candidate := range submissionOrder {
		if found[candidate] {
			return candidate
		}
	}

	return statusAwaiting
}

// registrationOpen: the event has a template, is not archived and its date is today or later.
func registrationOpen(event database.Event) bool {
	return event.TemplateID != nil && event.ArchivedAt == nil && !event.StartsOn.Before(today())
}
