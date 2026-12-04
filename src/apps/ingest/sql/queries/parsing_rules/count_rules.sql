SELECT count(*) AS "count!" FROM ingest.parsing_rules
WHERE (strpos(name_normalized, lower($1)) > 0
       OR strpos(lower(vendor_name), lower($1)) > 0
       OR strpos(lower(product_name), lower($1)) > 0)
  AND (NOT $2::boolean OR (builtin AND input_protocol IS NOT NULL))
  AND (cardinality($3::uuid[]) = 0 OR id = ANY($3))
