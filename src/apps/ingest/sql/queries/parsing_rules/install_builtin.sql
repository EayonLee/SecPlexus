INSERT INTO ingest.parsing_rules
    (id, name, vendor_name, product_name, description, rule_definition, samples, builtin, input_protocol)
VALUES ($1, $2, $3, $4, $5, $6, $7, true, $8)
ON CONFLICT (id) DO UPDATE
SET name = EXCLUDED.name,
    vendor_name = EXCLUDED.vendor_name,
    product_name = EXCLUDED.product_name,
    description = EXCLUDED.description,
    rule_definition = EXCLUDED.rule_definition,
    samples = EXCLUDED.samples,
    input_protocol = EXCLUDED.input_protocol,
    version = parsing_rules.version + 1,
    updated_at = now()
WHERE parsing_rules.builtin
  AND (parsing_rules.name, parsing_rules.vendor_name, parsing_rules.product_name, parsing_rules.description,
       parsing_rules.rule_definition, parsing_rules.samples, parsing_rules.input_protocol)
      IS DISTINCT FROM
      (EXCLUDED.name, EXCLUDED.vendor_name, EXCLUDED.product_name, EXCLUDED.description,
       EXCLUDED.rule_definition, EXCLUDED.samples, EXCLUDED.input_protocol)
