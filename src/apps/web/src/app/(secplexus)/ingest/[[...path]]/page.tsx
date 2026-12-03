import { notFound } from "next/navigation";

import { z } from "zod";

import { eventEvidenceQuery } from "@/spx/api/ingest/event-evidence";
import { EventEvidence, SourceEvidence } from "@/spx/pages/event-evidence";
import { IngestWorkspace } from "@/spx/pages/ingest-workspace";

export default async function Page({ params, searchParams }: {
  params: Promise<{ path?: string[] }>;
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  const { path = [] } = await params;
  const [section, id] = path;
  if (section === "events" && path.length === 2 && z.uuid().safeParse(id).success && id) {
    const range = eventEvidenceQuery.safeParse(await searchParams);
    if (!range.success) notFound();
    return <EventEvidence id={id} range={range.data} />;
  }
  if (section === "inputs" && path.length === 4 && path[2] === "source-records") {
    const [, input, , record] = path;
    const receivedAt = Number((await searchParams).received_at);
    if (!z.uuid().safeParse(input).success || !z.uuid().safeParse(record).success || !Number.isSafeInteger(receivedAt)) notFound();
    return <SourceEvidence input={input} record={record} receivedAt={receivedAt} />;
  }
  if (path.length > 2 || (section && section !== "inputs" && section !== "parsing-rules")) notFound();
  return <IngestWorkspace section={section} id={id} />;
}
