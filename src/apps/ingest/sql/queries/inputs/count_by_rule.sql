SELECT parsing_rule_id AS "rule_id!", count(*) AS "count!"
FROM ingest.inputs
WHERE parsing_rule_id = ANY($1::uuid[])
GROUP BY parsing_rule_id
