import type { ApiInput, ApiParsingRule } from "../api/ingest/schemas";

export function inputTrialKey(parsingRule: Pick<ApiParsingRule, "id" | "version"> | undefined, samples: string[], vendor: string, product: string) {
  return JSON.stringify([parsingRule?.id, parsingRule?.version, vendor, product, samples]);
}

export function inputEndpoint(input: Pick<ApiInput, "protocol" | "id" | "syslog_port" | "kafka_topic">) {
  if (input.protocol === "http") return `/api/v1/ingest/events/${input.id}`;
  if (input.protocol === "syslog") return input.syslog_port ? `UDP/TCP :${input.syslog_port}` : null;
  return input.kafka_topic || null;
}
