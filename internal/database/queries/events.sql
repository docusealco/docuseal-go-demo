-- name: GetEvent :one
SELECT
    sqlc.embed(e),
    t.name AS template_name,
    (SELECT count(*) FROM attendees a WHERE a.event_id = e.id) AS attendees_count,
    (
        SELECT count(*)
        FROM attendees a
        JOIN submitters s ON s.id = a.submitter_id
        WHERE a.event_id = e.id AND s.completed_at IS NOT NULL
    ) AS signed_count
FROM events e
LEFT JOIN templates t ON t.id = e.template_id
WHERE e.id = $1 AND e.account_id = $2;

-- name: ListEvents :many
SELECT
    sqlc.embed(e),
    t.name AS template_name,
    (SELECT count(*) FROM attendees a WHERE a.event_id = e.id) AS attendees_count,
    (
        SELECT count(*)
        FROM attendees a
        JOIN submitters s ON s.id = a.submitter_id
        WHERE a.event_id = e.id AND s.completed_at IS NOT NULL
    ) AS signed_count
FROM events e
LEFT JOIN templates t ON t.id = e.template_id
WHERE e.account_id = $1 AND (e.archived_at IS NOT NULL) = sqlc.arg(archived)::boolean
ORDER BY e.starts_on, e.id
LIMIT $2 OFFSET $3;

-- name: CountEvents :one
SELECT
    count(*) FILTER (WHERE archived_at IS NULL) AS active,
    count(*) FILTER (WHERE archived_at IS NOT NULL) AS archived
FROM events
WHERE account_id = $1;

-- name: CreateEvent :one
INSERT INTO events (account_id, slug, name, kind, starts_on, description)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id;

-- Only the columns that are given change, so two edits of different fields do not undo each other.
-- name: UpdateEvent :execrows
UPDATE events
SET
    name = COALESCE(sqlc.narg(name), name),
    kind = COALESCE(sqlc.narg(kind), kind),
    starts_on = COALESCE(sqlc.narg(starts_on), starts_on),
    description = CASE WHEN sqlc.arg(set_description)::boolean THEN sqlc.narg(description) ELSE description END,
    updated_at = now()
WHERE id = $1 AND account_id = $2 AND archived_at IS NULL;

-- name: ArchiveEvent :exec
UPDATE events
SET archived_at = now(), updated_at = now()
WHERE id = $1 AND account_id = $2 AND archived_at IS NULL;

-- The template is locked while the event takes it, so that archiving the template, which detaches it from its
-- events, either sees this event or makes this statement find no template.
-- name: SetEventTemplate :execrows
UPDATE events e
SET template_id = t.id, updated_at = now()
FROM (
    SELECT id
    FROM templates
    WHERE templates.id = sqlc.arg(template_id) AND templates.account_id = sqlc.arg(account_id)
        AND reusable AND archived_at IS NULL
    FOR SHARE
) t
WHERE e.id = sqlc.arg(id) AND e.account_id = sqlc.arg(account_id) AND e.archived_at IS NULL;

-- Locks the event while a registration is stored, and finds nothing when the event was archived or lost this
-- template in the meantime.
-- name: LockEventTemplate :one
SELECT id FROM events WHERE id = $1 AND template_id = $2 AND archived_at IS NULL FOR SHARE;

-- name: DetachTemplateFromEvents :exec
UPDATE events SET template_id = NULL, updated_at = now() WHERE template_id = $1 AND account_id = $2;

-- name: ListOtherEventsUsingTemplate :many
SELECT id, name
FROM events
WHERE account_id = $1 AND template_id = $2 AND archived_at IS NULL AND id <> $3
ORDER BY starts_on, id;

-- name: GetPublicEvent :one
SELECT sqlc.embed(e), a.name AS organizer_name, t.name AS template_name
FROM events e
JOIN accounts a ON a.id = e.account_id
LEFT JOIN templates t ON t.id = e.template_id
WHERE e.slug = $1 AND e.archived_at IS NULL;

-- name: GetDemoEventSlug :one
SELECT e.slug
FROM events e
JOIN accounts a ON a.id = e.account_id
WHERE a.email = ANY(sqlc.arg(emails)::text[])
    AND e.template_id IS NOT NULL
    AND e.archived_at IS NULL
    AND e.starts_on >= sqlc.arg(today)::date
ORDER BY e.starts_on, e.id
LIMIT 1;
