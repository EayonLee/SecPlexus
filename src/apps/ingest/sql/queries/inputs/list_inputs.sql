SELECT i.id, i.name, r.vendor_name AS "vendor_name?", r.product_name AS "product_name?",
    i.protocol, i.parsing_rule_id, i.configuration, i.enabled, i.revision, i.credential_generation, i.created_at, i.updated_at
FROM ingest.inputs AS i
LEFT JOIN ingest.parsing_rules AS r ON i.parsing_rule_id = r.id
WHERE ($2::uuid IS NULL OR parsing_rule_id = $2)
  AND (strpos(i.name_normalized, lower($1)) > 0
       OR strpos(lower(r.vendor_name), lower($1)) > 0
       OR strpos(lower(r.product_name), lower($1)) > 0)
  AND ($3::text IS NULL OR i.protocol = $3)
  AND ($4::boolean IS NULL OR enabled = $4)
  AND ($5::text IS NULL OR i.name_normalized = lower(btrim($5)))
  AND ($6::text IS NULL OR (i.protocol = 'syslog' AND configuration->>'port' = $6))
ORDER BY i.name_normalized, i.id LIMIT $7 OFFSET $8
