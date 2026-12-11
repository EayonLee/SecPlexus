-- name: QueueAudit :exec
INSERT INTO ingest.audit_outbox (id, event) VALUES (sqlc.arg(id), sqlc.arg(event));

-- name: PendingAudit :many
SELECT id, event, queued_at
FROM ingest.audit_outbox
WHERE rejected_at IS NULL
ORDER BY queued_at, id
LIMIT 100;

-- name: RejectAudit :exec
UPDATE ingest.audit_outbox
SET rejected_at = now()
WHERE id = sqlc.arg(id) AND rejected_at IS NULL;

-- name: ConfirmAudit :exec
DELETE FROM ingest.audit_outbox WHERE id = sqlc.arg(id);
