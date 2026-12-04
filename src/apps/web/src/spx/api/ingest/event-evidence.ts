import { z } from "zod";

import { request } from "../client";
import { parseEventResponse } from "./event-json";

const rawData = z.object({
  status: z.enum(["available", "binary", "pending", "disabled", "size_exceeded", "expired", "unavailable"]),
  raw_data: z.string().nullable(),
  size_bytes: z.int().nullable(),
  expires_at: z.int().nullable(),
});

export const eventEvidenceQuery = z.object({
  from: z.iso.datetime({ offset: true }),
  to: z.iso.datetime({ offset: true }),
});
export type EventEvidenceQuery = z.infer<typeof eventEvidenceQuery>;

export function getEventEvidence(id: string, params: EventEvidenceQuery, signal: AbortSignal) {
  return request(
    { url: `/api/v1/ingest/events/${encodeURIComponent(id)}`, params, signal, transformResponse: parseEventResponse },
    z.record(z.string(), z.unknown()),
  );
}

export function getRawEvidence(
  path: string,
  params: EventEvidenceQuery | { received_at: number },
  signal: AbortSignal,
) {
  return request({ url: path, params, signal }, rawData);
}
