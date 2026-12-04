"use client";

import { formatEventJson, formatJsonBody } from "@/spx/api/ingest/event-json";
import { useState } from "react";

import Link from "next/link";

import { useQuery } from "@tanstack/react-query";
import { useFormatter, useTranslations } from "next-intl";
import { z } from "zod";

import { permissions } from "@/auth/permissions.gen";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Spinner } from "@/components/ui/spinner";
import { type EventEvidenceQuery, getEventEvidence, getRawEvidence } from "@/spx/api/ingest/event-evidence";

import { getInput } from "@/spx/api/ingest/inputs";
import { getParsingRule, previewParsingRule } from "@/spx/api/ingest/parsing-rules";
import type { RulePreview } from "@/spx/api/ingest/schemas";

import { AccessDenied, useCan } from "../components/access";
import { PageHeader } from "../components/page-header";
import { RuleSamplePreview } from "./rule-sample-preview";
import { useParsingRuleRequest } from "./use-parsing-rule-request";

const httpMessage = z.object({
  http_headers: z.array(z.object({ name: z.string(), value: z.string() })).optional(),
  body_length: z.number().optional(),
});
const eventMetadata = z.object({
  http_request: httpMessage.optional(),
  http_response: httpMessage.optional(),
  metadata: z.object({
    product: z.object({ name: z.string().optional(), vendor_name: z.string().optional() }).optional(),
    transformation_info_list: z.array(z.object({ name: z.string().optional(), uid: z.uuid().optional() })).optional(),
    spx: z
      .object({
        http_evidence: z
          .object({
            request_body_path: z.string().nullish(),
            response_body_path: z.string().nullish(),
            request_body_status: z.enum(["truncated", "summary"]).optional(),
            response_body_status: z.enum(["truncated", "summary"]).optional(),
          })
          .optional(),
      })
      .optional(),
  }),
});

export function EventEvidence({ id, range }: { id: string; range: EventEvidenceQuery }) {
  const t = useTranslations("EventEvidence");
  const canRead = useCan(permissions.IngestEventsRead);
  const event = useQuery({
    queryKey: ["ingest", "events", id, range],
    queryFn: ({ signal }) => getEventEvidence(id, range, signal),
    enabled: canRead,
  });
  if (!canRead) return <AccessDenied />;
  const document = eventMetadata.safeParse(event.data).data;
  const source = document?.metadata;
  const details = [
    [t("vendor"), source?.product?.vendor_name],
    [t("product"), source?.product?.name],
    [t("rule"), source?.transformation_info_list?.[0]?.name],
  ];
  return (
    <div className="grid min-w-0 gap-4">
      <PageHeader title={t("event")} />
      {event.isPending && <Spinner aria-label={t("loading")} />}
      {event.isError && (
        <Alert variant="destructive">
          <AlertDescription>{t("failed")}</AlertDescription>
        </Alert>
      )}
      {event.data && (
        <>
          <Card>
            <CardContent className="grid gap-4">
              <dl className="grid gap-3 sm:grid-cols-3">
                {details.map(([label, value]) => (
                  <div key={label} className="min-w-0">
                    <dt className="text-muted-foreground text-sm">{label}</dt>
                    <dd className="mt-1 break-words font-medium">{value || "—"}</dd>
                  </div>
                ))}
              </dl>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="font-semibold">{t("standardEvent")}</h2>
                <Button asChild variant="outline" size="sm">
                  <a href={`/api/v1/ingest/events/${encodeURIComponent(id)}?${new URLSearchParams({ ...range, format: "ocsf" })}`} download>
                    {t("downloadOcsf")}
                  </a>
                </Button>
              </div>
              <pre className="max-h-96 overflow-auto rounded-md border bg-muted/30 p-4 text-sm">
                {formatEventJson(event.data, true)}
              </pre>
            </CardContent>
          </Card>
          <RawEvidence
            key={id + range.from + range.to}
            path={`/api/v1/ingest/events/${id}/raw-data`}
            params={range}
            document={document}
            ruleId={source?.transformation_info_list?.[0]?.uid}
          />
        </>
      )}
    </div>
  );
}

export function SourceEvidence({ input, record, receivedAt }: { input: string; record: string; receivedAt: number }) {
  const t = useTranslations("EventEvidence");
  const canRead = useCan(permissions.IngestInputRead);
  if (!canRead) return <AccessDenied />;
  return (
    <div className="grid min-w-0 gap-4">
      <PageHeader
        title={t("sourceRecord")}
        trailingAction={
          <Button variant="outline" asChild>
            <Link href={`/ingest/inputs/${input}`}>{t("backToInput")}</Link>
          </Button>
        }
      />
      <RawEvidence
        path={`/api/v1/ingest/inputs/${input}/source-records/${record}`}
        params={{ received_at: receivedAt }}
        inputId={input}
      />
    </div>
  );
}

function RawEvidence({
  path,
  params,
  document,
  ruleId,
  inputId,
}: {
  path: string;
  params: EventEvidenceQuery | { received_at: number };
  document?: z.infer<typeof eventMetadata>;
  ruleId?: string;
  inputId?: string;
}) {
  const t = useTranslations("EventEvidence");
  const formatter = useFormatter();
  const canRead = useCan(permissions.IngestEventsReadRaw);
  const canDownload = useCan(permissions.IngestEventsDownloadRaw);
  const [visible, setVisible] = useState(false);
  const evidence = useQuery({
    queryKey: ["ingest", "raw-data", path, params],
    queryFn: ({ signal }) => getRawEvidence(path, params, signal),
    enabled: visible && canRead,
    gcTime: 0,
    retry: false,
  });
  if (!canRead && !canDownload) return null;
  const raw = evidence.data;
  const downloadURL = `${path}/download?${new URLSearchParams(Object.entries(params).map(([key, value]) => [key, String(value)]))}`;
  return (
    <Card>
      <CardContent className="grid min-w-0 gap-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 className="font-semibold">{t("rawData")}</h2>
          <div className="flex flex-wrap gap-2">
            {canRead && (!visible || evidence.isError || raw?.status === "pending") && (
              <Button
                variant="outline"
                onClick={() => (visible ? void evidence.refetch() : setVisible(true))}
                disabled={evidence.isFetching}
              >
                {t(visible ? "retry" : "view")}
              </Button>
            )}
            {canDownload && (!raw || raw.status === "available" || raw.status === "binary") && (
              <Button asChild variant="outline">
                <a href={downloadURL} download>
                  {t("download")}
                </a>
              </Button>
            )}
          </div>
        </div>
        {visible && evidence.isPending && <Spinner aria-label={t("loading")} />}
        {visible && evidence.isError && (
          <Alert variant="destructive">
            <AlertDescription>{t("failed")}</AlertDescription>
          </Alert>
        )}
        {visible && raw && (
          <>
            {raw.status !== "available" && (
              <p role="status" className="text-muted-foreground text-sm">
                {t(raw.status)}
              </p>
            )}
            {raw.size_bytes !== null && (
              <p className="text-muted-foreground text-sm">{t("size", { bytes: formatter.number(raw.size_bytes) })}</p>
            )}
            {document && <HttpEvidence document={document} raw={raw.raw_data} />}
            {raw.raw_data !== null && (
              <>
                <pre className="max-h-[32rem] overflow-auto whitespace-pre rounded-md border bg-muted/30 p-4 text-sm">
                  {raw.raw_data}
                </pre>
                {(ruleId ?? inputId) && (
                  <EvidenceTrial key={path} sample={raw.raw_data} ruleId={ruleId} inputId={inputId} />
                )}
              </>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}

function EvidenceTrial({ sample, ruleId, inputId }: { sample: string; ruleId?: string; inputId?: string }) {
  const t = useTranslations("EventEvidence");
  const canReadRaw = useCan(permissions.IngestEventsReadRaw);
  const canReadRule = useCan(permissions.IngestParsingRuleRead);
  const canPreview = useCan(permissions.IngestParsingRuleWrite);
  const trial = useParsingRuleRequest<RulePreview>(sample);
  if (!canReadRaw || !canReadRule || !canPreview) return null;

  return (
    <section className="grid gap-2 border-t pt-3" aria-label={t("trial")}>
      <div className="flex flex-wrap gap-2">
        <Button type="button" variant="outline" size="sm" disabled={trial.isPending} onClick={() => {
          void trial.run(sample, async (signal) => {
            const id = ruleId ?? (inputId ? (await getInput(inputId, signal)).parsing_rule_id : undefined);
            if (!id) throw new Error("Source has no parsing rule");
            const { name, vendor_name, product_name, definition } = await getParsingRule(id, signal);
            return previewParsingRule({
              phase: "events", name, vendor_name, product_name, definition, samples: [sample],
            }, signal);
          });
        }}>
          {t("trial")}
        </Button>
        {(trial.isPending || trial.data || trial.isError) && (
          <Button type="button" variant="ghost" size="sm" onClick={trial.reset}>{t("clearTrial")}</Button>
        )}
      </div>
      {trial.isPending && <Spinner aria-label={t("loading")} />}
      {trial.isError && <Alert variant="destructive"><AlertDescription>{t("trialFailed")}</AlertDescription></Alert>}
      {trial.data && <RuleSamplePreview result={trial.data} index={0} />}
    </section>
  );
}

function HttpEvidence({ document, raw }: { document: z.infer<typeof eventMetadata>; raw: string | null }) {
  const t = useTranslations("EventEvidence");
  const evidence = document.metadata.spx?.http_evidence;
  const parts = [
    { title: "request", path: evidence?.request_body_path, status: evidence?.request_body_status,
      headers: document.http_request?.http_headers },
    { title: "response", path: evidence?.response_body_path, status: evidence?.response_body_status,
      headers: document.http_response?.http_headers },
  ] as const;
  const visible = parts.filter(({ path, status, headers }) => path != null || status || headers?.length);
  if (!visible.length) return null;
  return (
    <div className="grid gap-2">
      {visible.map(({ title, path, headers, status }) => {
        const body = raw == null ? undefined : formatJsonBody(raw, path);
        const note = status === "truncated" ? "bodyTruncated"
          : status === "summary" ? "bodySummary"
          : body === undefined ? (path != null ? "bodyUnavailable" : "bodyMissing") : undefined;
        return (
          <details className="min-w-0 rounded-md border p-3" key={title}>
            <summary className="cursor-pointer font-medium">{t(title)}</summary>
            {headers?.length ? (
              <dl className="mt-3 grid gap-x-4 gap-y-1 text-sm sm:grid-cols-[max-content_minmax(0,1fr)]">
                {headers.map(({ name, value }, index) => (
                  <div className="contents" key={index}>
                    <dt className="break-all font-medium">{name}</dt>
                    <dd className="break-all">{value}</dd>
                  </div>
                ))}
              </dl>
            ) : null}
            {note && <p className="mt-3 text-muted-foreground text-sm">{t(note)}</p>}
            {body !== undefined && (
              <pre className="mt-3 max-h-64 overflow-auto whitespace-pre bg-muted/30 p-3 text-sm">{body}</pre>
            )}
          </details>
        );
      })}
    </div>
  );
}
