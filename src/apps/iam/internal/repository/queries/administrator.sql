-- name: AdministratorInitialized :one
SELECT EXISTS (SELECT 1 FROM iam.users WHERE configured);

-- name: EnsureUserRole :exec
INSERT INTO iam.user_roles(user_id, role_id, created_by)
VALUES (sqlc.arg('user_id')::uuid, sqlc.arg('role_id')::uuid, sqlc.arg('user_id')::uuid)
ON CONFLICT DO NOTHING;
