-- name: ActiveHTTPInput :one
SELECT i.id, i.name, i.revision, i.configuration,
    r.id AS rule_id, r.version AS rule_version, r.name AS rule_name,
    r.vendor_name, r.product_name, r.rule_definition
FROM ingest.inputs AS i
JOIN ingest.parsing_rules AS r ON i.parsing_rule_id = r.id
WHERE i.enabled AND i.protocol = 'http' AND i.id = sqlc.arg(input_id);
