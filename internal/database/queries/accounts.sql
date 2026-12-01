-- name: CreateAccount :one
INSERT INTO accounts (name, email, password_hash)
VALUES ($1, $2, $3)
RETURNING *;

-- name: UpsertAccount :exec
INSERT INTO accounts (name, email, password_hash)
VALUES ($1, $2, $3)
ON CONFLICT (lower(email)) DO UPDATE
SET name = EXCLUDED.name, password_hash = EXCLUDED.password_hash, updated_at = now();

-- name: GetAccount :one
SELECT * FROM accounts WHERE id = $1;

-- name: GetAccountByEmail :one
SELECT * FROM accounts WHERE lower(email) = lower(sqlc.arg(email));

-- name: AccountsExist :one
SELECT EXISTS (SELECT 1 FROM accounts);

-- name: ListAccountEmails :many
SELECT email FROM accounts WHERE email = ANY(sqlc.arg(emails)::text[]);
