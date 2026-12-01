-- name: CreateTemplate :one
INSERT INTO templates (account_id, name, docuseal_id, slug, external_id, reusable, roles)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetTemplate :one
SELECT * FROM templates WHERE id = $1 AND account_id = $2;

-- name: ListTemplates :many
SELECT *
FROM templates
WHERE account_id = $1 AND reusable AND (archived_at IS NOT NULL) = sqlc.arg(archived)::boolean
ORDER BY created_at DESC, id DESC
LIMIT $2 OFFSET $3;

-- name: CountTemplates :one
SELECT
    count(*) FILTER (WHERE archived_at IS NULL) AS active,
    count(*) FILTER (WHERE archived_at IS NOT NULL) AS archived
FROM templates
WHERE account_id = $1 AND reusable;

-- name: UpdateTemplate :one
UPDATE templates
SET name = $3, roles = $4, updated_at = now()
WHERE id = $1 AND account_id = $2 AND archived_at IS NULL
RETURNING *;

-- name: ArchiveTemplate :one
UPDATE templates
SET archived_at = now(), updated_at = now()
WHERE id = $1 AND account_id = $2 AND archived_at IS NULL
RETURNING *;

-- Locks the template while a document that uses it is stored, and finds nothing when it was archived in the
-- meantime.
-- name: LockActiveTemplate :one
SELECT id FROM templates WHERE id = $1 AND archived_at IS NULL FOR SHARE;
