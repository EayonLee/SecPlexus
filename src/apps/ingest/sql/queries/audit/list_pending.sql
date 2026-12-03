SELECT id, event, queued_at FROM ingest.audit_outbox
WHERE rejected_at IS NULL ORDER BY queued_at, id LIMIT 100
