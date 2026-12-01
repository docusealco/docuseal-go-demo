package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/docusealco/esignature-go-demo/internal/database"
	"github.com/docusealco/esignature-go-demo/internal/demo"
)

const sessionAccountID = "accountID"

var (
	errIncorrectLogin  = invalid("The email or password is incorrect.")
	errDemoUnavailable = invalid("This demo account is not available.")

	// unknownAccountHash is compared against when no account has the email, so that the answer takes as long as
	// for a wrong password and does not reveal which emails have an account.
	unknownAccountHash = sync.OnceValue(func() []byte {
		hash, err := bcrypt.GenerateFromPassword([]byte("no account has this password"), bcrypt.DefaultCost)
		if err != nil {
			panic(err)
		}

		return hash
	})
)

type accountKey struct{}

type accountResponse struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type sessionResponse struct {
	Account *accountResponse `json:"account"`
}

func newAccountResponse(account database.Account) *accountResponse {
	return &accountResponse{ID: account.ID, Name: account.Name, Email: account.Email}
}

// requireAccount lets only a signed-in account through and puts the account into the request context.
func (s *Server) requireAccount(next handlerFunc) handlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		account, err := s.accountFromSession(r.Context())
		if err != nil {
			return err
		}
		if account == nil {
			return errUnauthorized
		}

		return next(w, r.WithContext(context.WithValue(r.Context(), accountKey{}, *account)))
	}
}

// accountFrom returns the account that requireAccount put into the context. It panics for a route that is not
// behind requireAccount, which is a programming error.
func accountFrom(ctx context.Context) database.Account {
	return ctx.Value(accountKey{}).(database.Account)
}

// registrationKey is the session key of the signing slug that this browser registered with for an event.
func registrationKey(eventID int64) string {
	return "registration:" + strconv.FormatInt(eventID, 10)
}

func (s *Server) accountFromSession(ctx context.Context) (*database.Account, error) {
	id := s.sessions.GetInt64(ctx, sessionAccountID)
	if id == 0 {
		return nil, nil
	}

	account, err := s.queries.GetAccount(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return &account, nil
}

// startSession signs the account in under a new session token, which keeps the registrations this browser has
// made.
func (s *Server) startSession(ctx context.Context, account database.Account) error {
	if err := s.sessions.RenewToken(ctx); err != nil {
		return err
	}
	s.sessions.Put(ctx, sessionAccountID, account.ID)

	return nil
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) error {
	account, err := s.accountFromSession(r.Context())
	if err != nil {
		return err
	}

	response := sessionResponse{}
	if account != nil {
		response.Account = newAccountResponse(*account)
	}
	writeJSON(w, http.StatusOK, response)

	return nil
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) error {
	var input struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnprocessableEntity {
			return errIncorrectLogin
		}
		return err
	}

	account, err := s.queries.GetAccountByEmail(r.Context(), normalizeEmail(input.Email))
	if errors.Is(err, pgx.ErrNoRows) {
		_ = bcrypt.CompareHashAndPassword(unknownAccountHash(), []byte(input.Password))

		return errIncorrectLogin
	}
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(account.PasswordHash), []byte(input.Password)) != nil {
		return errIncorrectLogin
	}

	if err := s.startSession(r.Context(), account); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, sessionResponse{Account: newAccountResponse(account)})

	return nil
}

func (s *Server) loginAsDemo(w http.ResponseWriter, r *http.Request) error {
	var input struct {
		Email string `json:"email"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		return err
	}

	if !slices.Contains(demo.Emails(), input.Email) {
		return errDemoUnavailable
	}

	account, err := s.queries.GetAccountByEmail(r.Context(), input.Email)
	if errors.Is(err, pgx.ErrNoRows) {
		return errDemoUnavailable
	}
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(account.PasswordHash), []byte(demo.Password)) != nil {
		return errDemoUnavailable
	}

	if err := s.startSession(r.Context(), account); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, sessionResponse{Account: newAccountResponse(account)})

	return nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) error {
	if err := s.sessions.Destroy(r.Context()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)

	return nil
}

func (s *Server) signup(w http.ResponseWriter, r *http.Request) error {
	var input struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		return err
	}

	name, email := strings.TrimSpace(input.Name), normalizeEmail(input.Email)

	var v validation
	if name == "" {
		v.add("name", "Please enter the organization name.")
	}
	if !isEmail(email) {
		v.add("email", "Please enter a valid email address.")
	}
	if utf8.RuneCountInString(input.Password) < 6 {
		v.add("password", "The password must be at least 6 characters long.")
	}
	if err := v.err(); err != nil {
		return err
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
	if errors.Is(err, bcrypt.ErrPasswordTooLong) {
		return invalidField("password", "The password can be at most 72 bytes long.")
	}
	if err != nil {
		return err
	}

	account, err := s.queries.CreateAccount(r.Context(), database.CreateAccountParams{
		Name:         name,
		Email:        email,
		PasswordHash: string(hash),
	})
	if isUniqueViolation(err) {
		return invalidField("email", "An account with this email already exists.")
	}
	if err != nil {
		return err
	}

	if err := s.startSession(r.Context(), account); err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, sessionResponse{Account: newAccountResponse(account)})

	return nil
}
