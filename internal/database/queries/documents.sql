-- name: GetDocument :one
SELECT
    sqlc.embed(d),
    sqlc.embed(t),
    s.docuseal_id AS submission_docuseal_id,
    s.completed_at AS submission_completed_at,
    s.expired_at AS submission_expired_at,
    e.id AS event_id,
    e.name AS event_name
FROM documents d
JOIN templates t ON t.id = d.template_id
LEFT JOIN submissions s ON s.id = d.submission_id
LEFT JOIN attendees a ON a.id = d.attendee_id
LEFT JOIN events e ON e.id = a.event_id
WHERE d.id = $1 AND d.account_id = $2;

-- name: ListDocuments :many
SELECT
    sqlc.embed(d),
    sqlc.embed(t),
    s.docuseal_id AS submission_docuseal_id,
    s.completed_at AS submission_completed_at,
    s.expired_at AS submission_expired_at,
    e.id AS event_id,
    e.name AS event_name
FROM documents d
JOIN templates t ON t.id = d.template_id
LEFT JOIN submissions s ON s.id = d.submission_id
LEFT JOIN attendees a ON a.id = d.attendee_id
LEFT JOIN events e ON e.id = a.event_id
WHERE d.account_id = $1
    AND CASE sqlc.arg(tab)::text
        WHEN 'registrations' THEN d.archived_at IS NULL AND d.attendee_id IS NOT NULL
        WHEN 'one-off' THEN d.archived_at IS NULL AND d.attendee_id IS NULL
        WHEN 'archived' THEN d.archived_at IS NOT NULL
        ELSE d.archived_at IS NULL
    END
ORDER BY d.created_at DESC, d.id DESC
LIMIT $2 OFFSET $3;

-- name: CountDocuments :one
SELECT
    count(*) FILTER (WHERE archived_at IS NULL) AS "all",
    count(*) FILTER (WHERE archived_at IS NULL AND attendee_id IS NOT NULL) AS registrations,
    count(*) FILTER (WHERE archived_at IS NULL AND attendee_id IS NULL) AS one_off,
    count(*) FILTER (WHERE archived_at IS NOT NULL) AS archived
FROM documents
WHERE account_id = $1;

-- name: CreateDocument :one
INSERT INTO documents (account_id, template_id, submission_id, attendee_id)
VALUES ($1, $2, $3, $4)
RETURNING id;

-- name: SetDocumentSubmission :execrows
UPDATE documents SET submission_id = $3, updated_at = now()
WHERE id = $1 AND account_id = $2 AND submission_id IS NULL AND archived_at IS NULL;

-- name: ArchiveDocument :exec
UPDATE documents
SET archived_at = now(), updated_at = now()
WHERE id = $1 AND account_id = $2 AND archived_at IS NULL;
