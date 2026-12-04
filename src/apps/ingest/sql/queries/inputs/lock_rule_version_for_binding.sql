SELECT version FROM ingest.parsing_rules
WHERE id = $1 AND (input_protocol IS NULL OR input_protocol = $2)
FOR SHARE
