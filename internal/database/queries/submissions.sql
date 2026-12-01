-- name: CreateSubmission :one
INSERT INTO submissions (account_id, template_id, docuseal_id)
VALUES ($1, $2, $3)
RETURNING *;

-- name: CreateSubmitter :one
INSERT INTO submitters (submission_id, docuseal_id, slug, external_id, name, email, role)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: ListSubmitters :many
SELECT *
FROM submitters
WHERE submission_id = ANY(sqlc.arg(submission_ids)::bigint[])
ORDER BY id;

-- name: GetPublicSubmitter :one
SELECT
    sqlc.embed(sr),
    su.docuseal_id AS submission_docuseal_id,
    t.name AS document_name,
    a.name AS organizer_name,
    e.slug AS event_slug,
    e.name AS event_name,
    e.kind AS event_kind,
    e.starts_on AS event_starts_on
FROM submitters sr
JOIN submissions su ON su.id = sr.submission_id
JOIN templates t ON t.id = su.template_id
JOIN accounts a ON a.id = su.account_id
LEFT JOIN attendees at ON at.submitter_id = sr.id
LEFT JOIN events e ON e.id = at.event_id
WHERE sr.slug = $1;

-- A time that is already set is kept.
-- name: RecordSubmitterEvent :one
UPDATE submitters
SET
    opened_at = COALESCE(opened_at, sqlc.narg(opened_at)),
    started_at = COALESCE(started_at, sqlc.narg(started_at)),
    declined_at = COALESCE(declined_at, sqlc.narg(declined_at)),
    completed_at = COALESCE(completed_at, sqlc.narg(completed_at)),
    updated_at = now()
WHERE external_id = $1 AND docuseal_id = $2
RETURNING *;

-- name: LockSubmission :exec
SELECT id FROM submissions WHERE id = $1 FOR UPDATE;

-- name: CompleteSubmission :exec
UPDATE submissions su
SET completed_at = COALESCE(su.completed_at, $2), updated_at = now()
WHERE su.id = $1
    AND NOT EXISTS (
        SELECT 1 FROM submitters sr WHERE sr.submission_id = su.id AND sr.completed_at IS NULL
    );

-- name: ExpireSubmission :exec
UPDATE submissions su
SET expired_at = $2, updated_at = now()
WHERE su.docuseal_id = $1
    AND EXISTS (
        SELECT 1
        FROM submitters sr
        WHERE sr.submission_id = su.id AND sr.external_id = ANY(sqlc.arg(external_ids)::text[])
    );
