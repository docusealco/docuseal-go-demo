package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"runtime/debug"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/docusealco/esignature-go-demo/internal/docuseal"
)

const (
	serviceUnavailable = "We could not reach the document service. Please try again."

	// How long the body of a request may take to arrive. An upload has to leave time for the response within the
	// write timeout of the server.
	bodyTimeout   = 30 * time.Second
	uploadTimeout = 5 * time.Minute
)

// apiError is an error with a status and a message that are safe to send to the client.
type apiError struct {
	Status  int                 `json:"-"`
	Message string              `json:"message"`
	Errors  map[string][]string `json:"errors,omitempty"`
}

func (e *apiError) Error() string { return e.Message }

var (
	errNotJSON      = &apiError{Status: http.StatusBadRequest, Message: "The request body is not valid JSON."}
	errUnauthorized = &apiError{Status: http.StatusUnauthorized, Message: "Please sign in."}
	errForbidden    = &apiError{Status: http.StatusForbidden, Message: "Cross-site requests are not allowed."}
	errNotFound     = &apiError{Status: http.StatusNotFound, Message: "Not Found"}
	errBodyTimeout  = &apiError{Status: http.StatusRequestTimeout, Message: "The request took too long to arrive."}
	errInternal     = &apiError{Status: http.StatusInternalServerError, Message: "Something went wrong. Please try again."}
	errUnavailable  = &apiError{Status: http.StatusBadGateway, Message: serviceUnavailable}
)

// invalid is a 422 with a message for the user.
func invalid(message string) *apiError {
	return &apiError{Status: http.StatusUnprocessableEntity, Message: message}
}

// invalidField is a 422 with a message for the user that belongs to one field of the form.
func invalidField(field, message string) *apiError {
	return &apiError{
		Status:  http.StatusUnprocessableEntity,
		Message: message,
		Errors:  map[string][]string{field: {message}},
	}
}

// validation collects the messages of a form per field, in the order they were found.
type validation struct {
	message string
	errors  map[string][]string
}

func (v *validation) add(field, message string) {
	if v.errors == nil {
		v.message = message
		v.errors = map[string][]string{}
	}
	if !slices.Contains(v.errors[field], message) {
		v.errors[field] = append(v.errors[field], message)
	}
}

func (v *validation) err() error {
	if v.errors == nil {
		return nil
	}

	return &apiError{Status: http.StatusUnprocessableEntity, Message: v.message, Errors: v.errors}
}

type handlerFunc func(w http.ResponseWriter, r *http.Request) error

// handle adapts a handler that returns an error to http.Handler, and turns a panic into the same 500 as any
// other unexpected error.
func (s *Server) handle(next handlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				if err, ok := recovered.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(recovered)
				}
				s.respondError(w, r, fmt.Errorf("panic: %v\n%s", recovered, debug.Stack()))
			}
		}()

		if err := next(w, r); err != nil {
			s.respondError(w, r, err)
		}
	})
}

// limitBodyTime bounds how long the request body may take to arrive and returns a function that lifts the bound
// once the body is read. The bound must not outlive the reading: when a read deadline passes, net/http cancels
// the context of the request, and with it the work that follows.
func limitBodyTime(w http.ResponseWriter, timeout time.Duration) (lift func()) {
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(timeout))

	return func() { _ = controller.SetReadDeadline(time.Time{}) }
}

// bodyTimedOut reports whether reading the request body failed because it did not arrive in time. It closes the
// body then: otherwise net/http waits for the rest of it before sending the response.
func bodyTimedOut(r *http.Request, err error) bool {
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		return false
	}
	_ = r.Body.Close()

	return true
}

func (s *Server) respondError(w http.ResponseWriter, r *http.Request, err error) {
	var (
		apiErr      *apiError
		docusealErr *docuseal.Error
		tooLarge    *http.MaxBytesError
	)

	switch {
	case errors.As(err, &apiErr):
	case errors.Is(err, context.Canceled) && r.Context().Err() != nil:
		// The client went away; there is nobody to answer.
		return
	case errors.As(err, &docusealErr):
		s.logger.ErrorContext(r.Context(), "DocuSeal request failed", "error", err)
		apiErr = errUnavailable
	case errors.As(err, &tooLarge):
		apiErr = &apiError{Status: http.StatusRequestEntityTooLarge, Message: "The request is too large."}
	default:
		s.logger.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		apiErr = errInternal
	}

	writeJSON(w, apiErr.Status, apiErr)
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError

	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
