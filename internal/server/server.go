// Package server is the HTTP layer: the JSON API under /api and the built single-page app for everything else.
package server

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/alexedwards/scs/pgxstore"
	"github.com/alexedwards/scs/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/docusealco/esignature-go-demo/internal/config"
	"github.com/docusealco/esignature-go-demo/internal/database"
	"github.com/docusealco/esignature-go-demo/internal/docuseal"
)

// Server holds what the handlers share: the database, the sessions and the DocuSeal client.
type Server struct {
	cfg          config.Config
	pool         *pgxpool.Pool
	queries      *database.Queries
	sessions     *scs.SessionManager
	sessionStore *pgxstore.PostgresStore
	docuseal     *docuseal.Client
	logger       *slog.Logger
	downloads    *http.Client
}

// New builds a server on an open connection pool. Call Close when it is no longer used.
func New(cfg config.Config, pool *pgxpool.Pool, logger *slog.Logger) *Server {
	s := &Server{
		cfg:          cfg,
		pool:         pool,
		queries:      database.New(pool),
		sessions:     scs.New(),
		sessionStore: pgxstore.New(pool),
		docuseal:     docuseal.NewClient(cfg.Docuseal),
		logger:       logger,
		downloads:    &http.Client{Timeout: 5 * time.Minute},
	}

	s.sessions.Store = s.sessionStore
	s.sessions.Lifetime = 7 * 24 * time.Hour
	s.sessions.Cookie.HttpOnly = true
	s.sessions.Cookie.SameSite = http.SameSiteLaxMode
	s.sessions.Cookie.Secure = cfg.SecureCookie
	s.sessions.ErrorFunc = s.respondError

	return s
}

// Close stops the background cleanup of expired sessions.
func (s *Server) Close() {
	s.sessionStore.StopCleanup()
}

// Handler routes /api to the JSON API and every other GET to the single-page app.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// plain is a route that does not use the session; public is one that needs no account; private is one of
	// the signed-in account.
	plain := func(pattern string, handler handlerFunc) {
		mux.Handle(pattern, s.handle(handler))
	}
	public := func(pattern string, handler handlerFunc) {
		mux.Handle(pattern, s.sessions.LoadAndSave(s.handle(handler)))
	}
	private := func(pattern string, handler handlerFunc) {
		public(pattern, s.requireAccount(handler))
	}

	plain("GET /api/health", s.getHealth)
	public("GET /api/config", s.getConfig)

	public("GET /api/session", s.getSession)
	public("POST /api/session", s.login)
	public("DELETE /api/session", s.logout)
	public("POST /api/session/demo", s.loginAsDemo)
	public("POST /api/accounts", s.signup)

	private("GET /api/events", s.listEvents)
	private("POST /api/events", s.createEvent)
	private("GET /api/events/{id}", s.getEvent)
	private("PATCH /api/events/{id}", s.updateEvent)
	private("POST /api/events/{id}/archive", s.archiveEvent)
	private("GET /api/events/{id}/attendees", s.listEventAttendees)
	private("GET /api/events/{id}/template", s.getEventTemplate)
	private("PUT /api/events/{id}/template", s.attachEventTemplate)
	private("POST /api/events/{id}/template", s.uploadEventTemplate)

	private("GET /api/templates", s.listTemplates)
	private("POST /api/templates", s.createTemplate)
	private("GET /api/templates/{id}", s.getTemplate)
	private("PATCH /api/templates/{id}", s.updateTemplate)
	private("GET /api/templates/{id}/preview", s.getTemplatePreview)
	private("POST /api/templates/{id}/archive", s.archiveTemplate)

	private("GET /api/documents", s.listDocuments)
	private("POST /api/documents", s.createDocument)
	private("POST /api/documents/upload", s.uploadDocument)
	private("GET /api/documents/{id}", s.getDocument)
	private("POST /api/documents/{id}/send", s.sendDocument)
	private("POST /api/documents/{id}/archive", s.archiveDocument)
	private("GET /api/documents/{id}/download", s.downloadDocument)
	private("GET /api/documents/{id}/audit-log", s.downloadDocumentAuditLog)

	public("GET /api/public/events/{slug}", s.getPublicEvent)
	public("POST /api/public/events/{slug}/registrations", s.registerForEvent)
	public("GET /api/public/submitters/{slug}", s.getPublicSubmitter)
	public("GET /api/public/submitters/{slug}/download", s.downloadSignedCopy)

	plain("POST /api/webhooks/docuseal", s.receiveDocusealWebhook)

	// An unknown path under /api is a JSON 404 rather than the single-page app.
	plain("GET /api/", func(http.ResponseWriter, *http.Request) error { return errNotFound })
	mux.Handle("GET /", s.clientHandler())

	// The session cookie is SameSite=Lax; this also rejects unsafe requests that another site makes a browser
	// send. Requests that are not from a browser, such as the DocuSeal webhook, carry neither Sec-Fetch-Site nor
	// Origin and pass.
	crossOrigin := http.NewCrossOriginProtection()
	crossOrigin.SetDenyHandler(s.handle(func(http.ResponseWriter, *http.Request) error { return errForbidden }))

	return s.logRequests(securityHeaders(crossOrigin.Handler(mux)))
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

// statusRecorder remembers the status of a response for the request log. The status stays 0 when nothing was
// written, which is how a request ends when the client went away.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(data []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}

	return r.ResponseWriter.Write(data)
}

// Unwrap lets http.ResponseController reach the connection, for the deadlines.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w}

		// Deferred, so that a request whose handler was aborted is logged too.
		defer func() {
			message := "request"
			if recorder.status == 0 {
				message = "request without a response"
			}
			s.logger.InfoContext(r.Context(), message,
				"method", r.Method,
				"path", r.URL.Path,
				"status", recorder.status,
				"duration", time.Since(started),
			)
		}()

		next.ServeHTTP(recorder, r)
	})
}
