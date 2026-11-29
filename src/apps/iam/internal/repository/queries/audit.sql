-- name: InsertAuditEvent :exec
INSERT INTO iam.audit_events (
    id, actor_type, actor_id, actor_name, action, target_type, target_id,
    outcome, reason_code, request_id, decision_id, metadata, occurred_at
) VALUES (
    sqlc.arg('id'), sqlc.arg('actor_type'), sqlc.narg('actor_id'), sqlc.arg('actor_name'),
    sqlc.arg('action'), sqlc.arg('target_type'), sqlc.narg('target_id'), sqlc.arg('outcome'),
    sqlc.arg('reason_code'), sqlc.arg('request_id'), sqlc.narg('decision_id'), sqlc.arg('metadata'),
    COALESCE(sqlc.narg('occurred_at')::timestamptz, now())
)
ON CONFLICT (id) DO NOTHING;

-- ListAuditEvents 用 (occurred_at,id) 键集分页：审计行数随时间增长，只提供向前游标。
-- 可空的时间参数表示 UTC 半开区间，NULL 表示该方向不筛选。

-- name: ListAuditEvents :many
SELECT id, occurred_at, actor_type, actor_name, action, target_type, target_id,
       outcome, reason_code, request_id, metadata
FROM iam.audit_events
WHERE (sqlc.arg('actor')::text = '' OR actor_name ILIKE sqlc.arg('actor')::text ESCAPE E'\\')
  AND (sqlc.arg('outcome')::text = '' OR outcome = sqlc.arg('outcome')::text)
  AND occurred_at >= COALESCE(sqlc.narg('from_time')::timestamptz, '-infinity'::timestamptz)
  AND occurred_at < COALESCE(sqlc.narg('to_time')::timestamptz, 'infinity'::timestamptz)
  AND (sqlc.arg('cursor_id')::text = ''
       OR (occurred_at, id) < (sqlc.arg('cursor_at')::timestamptz, sqlc.arg('cursor_id')::text::uuid))
ORDER BY occurred_at DESC, id DESC
LIMIT sqlc.arg('page_limit')::integer;
