SELECT id, name, vendor_name, product_name, description, version, builtin, input_protocol, created_at, updated_at,
    ARRAY(SELECT (mapping->>'class_uid')::bigint
          FROM jsonb_array_elements(rule_definition->'output_mappings') AS mapping) AS "event_class_uids!"
FROM ingest.parsing_rules
WHERE (strpos(name_normalized, lower($1)) > 0
       OR strpos(lower(vendor_name), lower($1)) > 0
       OR strpos(lower(product_name), lower($1)) > 0)
  AND (NOT $4::boolean OR (builtin AND input_protocol IS NOT NULL))
  AND (cardinality($5::uuid[]) = 0 OR id = ANY($5))
ORDER BY name_normalized, id
LIMIT $2 OFFSET $3
