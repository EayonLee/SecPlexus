

-- name: SyncPermission :exec
INSERT INTO iam.permissions(permission_key,description,risk_level,delegable,requires_recent_auth,status) VALUES($1,$2,$3,$4,$5,'active') ON CONFLICT(permission_key) DO UPDATE SET description=EXCLUDED.description,risk_level=EXCLUDED.risk_level,delegable=EXCLUDED.delegable,requires_recent_auth=EXCLUDED.requires_recent_auth,status='active',updated_at=now()
				WHERE (iam.permissions.description,iam.permissions.risk_level,iam.permissions.delegable,
					iam.permissions.requires_recent_auth,iam.permissions.status)
				IS DISTINCT FROM (EXCLUDED.description,EXCLUDED.risk_level,EXCLUDED.delegable,
					EXCLUDED.requires_recent_auth,EXCLUDED.status);

-- name: RetireMissingPermissions :exec
UPDATE iam.permissions SET status='retired',updated_at=now() WHERE status<>'retired' AND permission_key NOT IN (SELECT jsonb_array_elements_text(sqlc.arg(keys)::jsonb));
