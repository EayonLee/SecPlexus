"use client";

import { type ReactNode, useRef } from "react";

import Link from "next/link";
import { useSearchParams } from "next/navigation";

import { useFormatter, useTranslations } from "next-intl";

import { permissions } from "@/auth/permissions.gen";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { CodeBlockCopyButton } from "@/components/ui/code-block";
import type { ApiInput, UpdateInputBody } from "@/spx/api/ingest/schemas";

import { useCan } from "../components/access";
import { CollectionState } from "../components/collection-state";
import { IngestSection } from "../components/ingest-section";
import { DetailFields } from "./ingest-input-controls";
import { InputWizard } from "./ingest-input-wizard";
import { inputEndpoint } from "./ingest-model";

export function InputDetails({
  input,
  refreshFailed,
  token,
  onDismissToken,
  actions,
  onRefresh,
  canWrite,
  pending,
  error,
  onClose,
  onChange,
}: {
  input: ApiInput;
  refreshFailed: boolean;
  token?: string;
  onDismissToken: () => void;
  actions: ReactNode;
  onRefresh: () => void;
  canWrite: boolean;
  pending: boolean;
  error: boolean;
  onClose: () => void;
  onChange: (body: UpdateInputBody, onSuccess?: () => void) => void;
}) {
  const t = useTranslations("Ingest");
  const canReadRaw = useCan(permissions.IngestEventsReadRaw);
  const canDownloadRaw = useCan(permissions.IngestEventsDownloadRaw);
  const mixed = useTranslations("IngestSetup");
  const format = useFormatter();
  const detailParams = useSearchParams();
  const editing = canWrite && detailParams.get("edit") === "1";
  const editButton = useRef<HTMLButtonElement>(null);
  function setEditing(open: boolean) {
    const url = new URL(window.location.href);
    if (open) url.searchParams.set("edit", "1");
    else url.searchParams.delete("edit");
    window.history.replaceState(null, "", url);
    if (!open) requestAnimationFrame(() => editButton.current?.focus());
  }
  const firstMessage = { http: "firstHttp", syslog: "firstSyslog", kafka: "firstKafka" } as const;
  const endpoint = inputEndpoint(input);
  const isSyslog = input.protocol === "syslog";
  const syslogListener =
    isSyslog && input.activation?.state === "applied" ? t(input.enabled ? "syslogListening" : "disabled") : undefined;
  const canReadRules = useCan(permissions.IngestParsingRuleRead);
  const canWriteRules = useCan(permissions.IngestParsingRuleWrite);
  return (
    <InputWizard
      key={editing ? "edit" : "detail"}
      input={input}
      readOnly={!editing}
      canVerify={canReadRules && canWriteRules}
      onClose={onClose}
      onChange={(body) => onChange(body, () => setEditing(false))}
      onCancelEdit={() => setEditing(false)}
      pending={pending}
      error={error}
      actions={
        canWrite &&
        !editing && (
          <>
            <Button ref={editButton} size="sm" onClick={() => setEditing(true)}>
              {t("editConfig")}
            </Button>
            {actions}
          </>
        )
      }
    >
      {!editing && (
        <Card className="@container min-w-0 p-4 sm:p-6">
          <div className="grid min-w-0 items-start gap-8 @min-[54rem]:grid-cols-[minmax(0,1.4fr)_minmax(18rem,1fr)] @min-[54rem]:gap-12">
            <IngestSection title={t("connection")}>
              <DetailFields
                rows={[
                  { label: t("protocol"), value: t(input.protocol) },
                  {
                    label: input.protocol === "kafka" ? t("topicLabel") : t(isSyslog ? "syslogListenPort" : "endpoint"),
                    value: endpoint ? (
                      <span className="inline-flex max-w-full items-center gap-2">
                        <code className="min-w-0 break-all">{endpoint}</code>
                        <CodeBlockCopyButton value={endpoint} />
                      </span>
                    ) : (
                      t("unconfigured")
                    ),
                  },
                  ...(input.protocol === "kafka"
                    ? [
                        { label: t("brokers"), value: input.kafka_brokers?.join(", ") || t("unconfigured") },
                        ...(input.kafka_credential
                          ? [{ label: t("kafkaCredential"), value: input.kafka_credential }]
                          : []),
                        {
                          label: t("startPosition"),
                          value: t(
                            input.kafka_start_position === "since_created" ? "startSinceCreated" : "startEarliest",
                          ),
                        },
                      ]
                    : []),
                ]}
              />
              {token && (
                <section className="flex min-w-0 flex-col gap-2" aria-label={t("tokenLabel")}>
                  <p className="text-sm">{t("tokenOnce")}</p>
                  <div className="flex flex-wrap items-center gap-2">
                    <code className="break-all">{token}</code>
                    <CodeBlockCopyButton value={token} />
                    <Button variant="outline" size="sm" onClick={onDismissToken}>
                      {t("done")}
                    </Button>
                  </div>
                </section>
              )}
              {input.protocol === "http" && (
                <details className="text-sm">
                  <summary className="cursor-pointer font-medium">{t("requestExample")}</summary>
                  <pre className="mt-2 whitespace-pre-wrap break-all border-l pl-3 text-xs leading-5">
                    POST {endpoint}
                    {"\n"}Authorization: Bearer &lt;token&gt;
                  </pre>
                </details>
              )}
              {isSyslog && (
                <details className="text-sm">
                  <summary className="cursor-pointer font-medium">{t("syslogDeviceConnection")}</summary>
                  <p className="text-muted-foreground mt-2">{t("syslogDeviceConnectionHint")}</p>
                </details>
              )}
            </IngestSection>
            <div className="grid min-w-0 gap-8">
              <IngestSection
                title={t("diagnosis")}
                action={
                  <Button size="sm" variant="outline" onClick={onRefresh}>
                    {t("refresh")}
                  </Button>
                }
              >
                {refreshFailed && <CollectionState kind="error" retainContent onRetry={onRefresh} />}
                <DetailFields
                  rows={[
                    {
                      label: t("status"),
                      value: (
                        <Badge variant={input.enabled ? "success" : "outline"}>
                          {t(input.enabled ? "enabled" : "disabled")}
                        </Badge>
                      ),
                    },
                    ...(input.activation
                      ? [
                          {
                            label: t(isSyslog ? "syslogListenerStatus" : "activationStatus"),
                            value: input.activation.reason
                              ? t(`activationReason.${input.activation.reason}`)
                              : (syslogListener ?? t(`activation.${input.activation.state}`)),
                          },
                        ]
                      : []),
                    ...(input.traffic_status && input.traffic_status !== "disabled"
                      ? [{ label: t("trafficStatus"), value: t(`traffic.${input.traffic_status}`) }]
                      : []),
                    {
                      label: t("lastReceived"),
                      value: input.stats?.last_received
                        ? format.dateTime(new Date(input.stats.last_received), {
                            dateStyle: "medium",
                            timeStyle: "medium",
                          })
                        : t(
                            input.enabled
                              ? input.observations_ready
                                ? "awaitFirst"
                                : "observationsUnknown"
                              : "noData",
                          ),
                    },
                    {
                      label: t("lastConfirmed"),
                      value: input.stats?.last_confirmed
                        ? format.dateTime(new Date(input.stats.last_confirmed), {
                            dateStyle: "medium",
                            timeStyle: "medium",
                          })
                        : t(input.enabled && !input.observations_ready ? "observationsUnknown" : "noData"),
                    },
                    ...(input.stats
                      ? [
                          {
                            label: t("received"),
                            value: (
                              <span data-testid="received-count" className="font-medium tabular-nums">
                                {format.number(input.stats.received)}
                              </span>
                            ),
                          },
                          {
                            label: t("confirmedCount"),
                            value: format.number(input.stats.confirmed),
                          },
                          {
                            label: mixed("ok"),
                            value: format.number(input.stats.parsed),
                          },
                          { label: mixed("partial"), value: format.number(input.stats.partial) },
                          {
                            label: t("unclassifiedCount"),
                            value: format.number(input.stats.unclassified),
                          },
                          { label: t("failedParseCount"), value: format.number(input.stats.parse_failed) },
                          ...(input.stats.discarded
                            ? [{ label: t("discardedCount"), value: format.number(input.stats.discarded) }]
                            : []),
                          ...(input.stats.skipped
                            ? [{ label: t("skippedCount"), value: format.number(input.stats.skipped) }]
                            : []),
                          { label: t("outputEventCount"), value: format.number(input.stats.output_events) },
                        ]
                      : []),
                  ]}
                />
                {input.stats || input.enabled ? (
                  <p className="text-muted-foreground text-sm">
                    {input.stats ? mixed("diagnosticWindow") : t(firstMessage[input.protocol])}
                  </p>
                ) : null}
                {!!input.recent_diagnostics?.length && (
                  <section aria-labelledby="recent-diagnostics" className="mt-3 grid gap-2">
                    <h3 id="recent-diagnostics" className="font-medium">
                      {t("recentDiagnostics")}
                    </h3>
                    <ul className="divide-y">
                      {input.recent_diagnostics.map((entry) => (
                        <li key={entry.id} className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 py-2">
                          <div className="flex min-w-0 flex-col gap-1">
                            <time className="text-sm">
                              {format.dateTime(new Date(entry.received_at), {
                                dateStyle: "short",
                                timeStyle: "medium",
                              })}
                            </time>
                            <code className="break-all text-muted-foreground text-xs">{entry.code}</code>
                          </div>
                          {(canReadRaw || canDownloadRaw) && entry.raw_data_status === "queued" && (
                            <Button asChild variant="link" size="sm">
                              <Link
                                href={`/ingest/inputs/${input.id}/source-records/${entry.source_record_id}?received_at=${entry.received_at}`}
                              >
                                {t("openRaw")}
                              </Link>
                            </Button>
                          )}
                        </li>
                      ))}
                    </ul>
                  </section>
                )}
              </IngestSection>
              <IngestSection title={t("basicInfo")}>
                <DetailFields
                  rows={[
                    {
                      label: t("createdTime"),
                      value: format.dateTime(new Date(input.created_at), { dateStyle: "medium", timeStyle: "short" }),
                    },
                    {
                      label: t("updated"),
                      value: format.dateTime(new Date(input.updated_at), { dateStyle: "medium", timeStyle: "short" }),
                    },
                  ]}
                />
              </IngestSection>
            </div>
          </div>
        </Card>
      )}
    </InputWizard>
  );
}
