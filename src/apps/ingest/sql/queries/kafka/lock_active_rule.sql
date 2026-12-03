SELECT i.revision, r.id, r.version FROM ingest.inputs AS i JOIN ingest.parsing_rules AS r
    ON i.parsing_rule_id = r.id WHERE i.id = $1 AND i.enabled FOR SHARE OF i, r
