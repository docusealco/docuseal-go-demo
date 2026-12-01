-- name: CreateAttendee :one
INSERT INTO attendees (account_id, event_id, submitter_id, name, email)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: AttendeeExists :one
SELECT EXISTS (SELECT 1 FROM attendees WHERE event_id = $1 AND email = $2);

-- name: ListAttendees :many
SELECT
    sqlc.embed(a),
    sqlc.embed(sr),
    su.completed_at AS submission_completed_at,
    su.expired_at AS submission_expired_at,
    d.id AS document_id,
    d.archived_at AS document_archived_at
FROM attendees a
JOIN submitters sr ON sr.id = a.submitter_id
JOIN submissions su ON su.id = sr.submission_id
LEFT JOIN documents d ON d.attendee_id = a.id
WHERE a.event_id = $1 AND a.account_id = $2
ORDER BY a.created_at DESC, a.id DESC
LIMIT $3 OFFSET $4;

-- name: GetRegistration :one
SELECT a.name, sr.slug, sr.completed_at
FROM attendees a
JOIN submitters sr ON sr.id = a.submitter_id
WHERE a.event_id = $1 AND sr.slug = $2;
