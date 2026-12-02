# DocuSeal E-signature Go Demo App

This is a small multi-tenant app that shows how to embed [DocuSeal](https://www.docuseal.com) document signing into your
own product. Organizers sign in to their account, create events and attach waivers and agreements. Attendees open
a shared link, register and sign the documents without leaving the app.

Event registration is just the example used here. If your product has customers with their own data and users
who need to sign documents, similar implementation details apply, whether it serves lending, insurance,
healthcare, real estate, HR, legal or any other industry.

This is a reference implementation, not a production service. Use it as a starting point for your own integration.

**[Live demo](https://embed.docuseal.tech/)**

| Form builder inside the app | Signing on the registration page |
|---|---|
| ![Embedded form builder](docs/screenshots/builder.png) | ![Embedded signing form](docs/screenshots/signing.png) |

## How it works

1. Sign in with one of the demo accounts on the sign-in page, or create your own account.
2. Create an event and upload one or more PDFs, or reuse a document the account already has.
3. Mark the fields in the form builder. Changes are saved automatically.
4. Share the registration link.
5. An attendee opens the link, enters a name and an email, signs the document and downloads a signed copy.
6. The event page lists the attendees with their status: awaiting signature, opened or signed. For signed
   attendees the organizer can view the document in the app or download the PDF.

This multi-tenant app uses a single DocuSeal API key and a single DocuSeal user account. Access control between
tenants is implemented on the application side, while all documents created through the API and the embedded
builder and signing form are managed by that one DocuSeal account.

## Getting started

Requires Go 1.26+, PostgreSQL, and Node.js 26+ to build the single-page app. The app has two parts:

- a JSON API in Go on the standard library `net/http`, with [pgx](https://github.com/jackc/pgx) and
  [sqlc](https://sqlc.dev) for the database, [goose](https://github.com/pressly/goose) for migrations and
  [scs](https://github.com/alexedwards/scs) for sessions, in `cmd/` and `internal/`. DocuSeal is called through
  the official [Go SDK](https://github.com/docusealco/docuseal-go);
- a React single-page app built with Vite, React Router and Tailwind CSS v4, in `client/`. The builder and the
  signing form are the [`@docuseal/react`](https://github.com/docusealco/docuseal-react) components.

The server serves the built single-page app next to the API, so everything runs on one port.

```sh
cp .env.example .env           # fill in the database URL and the DocuSeal settings
createdb esignature_go_demo    # the database named in DATABASE_URL
go run ./cmd/migrate           # creates the tables
go run ./cmd/seed              # creates the demo accounts
npm --prefix client ci         # installs the packages of the single-page app
npm --prefix client run build  # builds it into client/dist
go run ./cmd/server            # http://localhost:8080
```

The commands read `.env` from the current directory when it exists; variables that are already set in the
environment win.

The seed creates three demo accounts, listed on the sign-in page, all with the password `password`:
`northside@example.com`, `lakeshore@example.com` and `summit@example.com`. Without the seed the first visit opens
the sign-up page.

The app needs the [webhook](#webhook) to work correctly: without it documents never change their status. On your machine that means running a tunnel.

Uploads are PDF files, up to 10 per request and 50 MB each (`internal/server/upload.go`). The DocuSeal API takes
the files base64-encoded inside one JSON request, so an upload at these limits needs well over a gigabyte of
memory; lower the limits for a small server.

The SQL lives in `migrations/` and `internal/database/queries/`; the Go code in `internal/database` is generated
from it. After changing either, run `go generate ./...`. Run the linters with `golangci-lint run`
(`.golangci.yml`).

To work on the single-page app itself, also run `API_URL=http://localhost:8080 npm run dev` in `client/`: the
Vite dev server proxies `/api` to that address. `API_URL` can also be set in `client/.env.local`.

### Docker

```sh
docker build -t esignature-go-demo .
docker run --env-file .env -p 8080:8080 esignature-go-demo    # applies the migrations, then starts
docker run --env-file .env esignature-go-demo ./seed          # creates the demo accounts
```

`DATABASE_URL` must be reachable from inside the container.

## Configuration

| Variable | Description |
|---|---|
| `DOCUSEAL_API_KEY` | API key from the DocuSeal console. Used for API calls and to sign the embed tokens (JWT, HS256) on the server |
| `DOCUSEAL_USER_EMAIL` | Email of the DocuSeal user that owns the API key, sent as `user_email` in the builder token |
| `DOCUSEAL_HOST` | DocuSeal domain, see below. Default: `docuseal.com` |
| `DOCUSEAL_WEBHOOK_SECRET` | Optional. Value of the `X-Webhook-Secret` header sent with webhooks |
| `DOCUSEAL_WEBHOOK_HMAC_SECRET` | Optional. Signing secret (`whsec_...`) of the webhook, used to verify the `X-Docuseal-Signature` header |
| `DATABASE_URL` | PostgreSQL connection URL |
| `PORT` | Port the server listens on. Default: `8080` |
| `SESSION_COOKIE_SECURE` | Set to `true` when the app is served over HTTPS, so the session cookie is only sent over HTTPS. Default: `false` |
| `CLIENT_DIR` | Folder with the built single-page app. Default: `client/dist` |

| Environment | `DOCUSEAL_HOST` | API key |
|---|---|---|
| Global | `docuseal.com` | https://console.docuseal.com/api |
| EU | `docuseal.eu` | https://console.docuseal.eu/api |
| On-Premises | `docuseal.yourdomain.com` | `https://docuseal.yourdomain.com/settings/api` |

The API URL and the embed and form URLs are derived from `DOCUSEAL_HOST` (`internal/docuseal/config.go`). All
DocuSeal calls, the embed tokens and the webhook verification are in `internal/docuseal`.

Sessions are kept in PostgreSQL and identified by a random token in an `HttpOnly`, `SameSite=Lax` cookie, so
there is no session secret to configure. Requests that change something are also rejected when another site
makes the browser send them (`http.CrossOriginProtection`).

### Webhook

The webhook is required: it is the only way the app learns that a signer opened, started, signed or declined a
document, or that it expired.

In the DocuSeal console add a webhook for the `form.viewed`, `form.started`, `form.completed`, `form.declined` and
`submission.expired` events with the URL `https://your-app.example.com/api/webhooks/docuseal`, then secure it under
**Security** with one or both of:

- **Secret**: a header with the key `X-Webhook-Secret` and the value of `DOCUSEAL_WEBHOOK_SECRET`.
- **HMAC**: copy the signing secret (`whsec_...`) into `DOCUSEAL_WEBHOOK_HMAC_SECRET`. The app then checks the
  `X-Docuseal-Signature` header (`<timestamp>.<HMAC-SHA256 of "<timestamp>.<raw body>">`) and rejects requests
  signed more than 5 minutes ago. See [Use webhooks](https://www.docuseal.com/resources/use-webhooks).

Each secret that is set is verified. Both are optional: webhooks only change records matched by the random
`external_id` the app assigns to each submitter, which isn't guessable, but setting a secret is still recommended.

## API

The single-page app talks to the server through one typed client, `client/src/api/client.ts`, built on
[`openapi-fetch`](https://openapi-ts.dev/openapi-fetch/). The request and response types are in
`client/src/api/schema.d.ts`; update them together with the server when an endpoint changes.

## Documentation

- [Embedded form builder](https://www.docuseal.com/docs/embedded/builder/react)
- [Embedded signing form](https://www.docuseal.com/docs/embedded/form/react)
- [API reference](https://www.docuseal.com/docs/api?lang=go)
- [All documentation](https://www.docuseal.com/docs)

## License

[MIT](LICENSE)
