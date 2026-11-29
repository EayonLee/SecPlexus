"use client";

import { type ReactNode, useEffect, useRef, useState } from "react";

import Link from "next/link";
import { useSearchParams } from "next/navigation";

import { useFormatter, useTranslations } from "next-intl";
import { useForm, useWatch } from "react-hook-form";

import { permissions } from "@/auth/permissions.gen";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { CodeBlockCopyButton } from "@/components/ui/code-block";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import type { ApiInput, UpdateInputBody } from "@/spx/api/ingest/schemas";

import { useCan } from "../components/access";
import { CollectionState } from "../components/collection-state";
import { IngestSection, SourceIdentityFields } from "../components/ingest-section";
import { IngestWorkflow } from "../components/ingest-workflow";
import {
  DetailFields,
  ParsingRulePicker,
  SampleTrial,
  unboundParsingRule,
  useParsingRuleDetail,
  useParsingRuleTrial,
} from "./ingest-input-controls";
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
  const mixed = useTranslations("ParsingRuleEditor");
  const format = useFormatter();
  const mappingText = useTranslations("ParsingRules");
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
  const unlistedParsingRule = input.parsing_rule_id ? t("bound") : t("parsingRuleNone");
  const { data: boundParsingRule } = useParsingRuleDetail(input.parsing_rule_id ?? undefined);
  const endpoint = inputEndpoint(input);
  const isSyslog = input.protocol === "syslog";
  const syslogListener = isSyslog && input.activation?.state === "applied"
    ? t(input.enabled ? "syslogListening" : "disabled")
    : undefined;
  if (editing) {
    return (
      <InputEditor
        input={input}
        boundParsingRuleName={boundParsingRule?.name ?? unlistedParsingRule}
        pending={pending}
        error={error}
        onReturn={onClose}
        onDetail={() => setEditing(false)}
        onChange={onChange}
      />
    );
  }
  return (
    <IngestWorkflow
      title={input.name}
      onReturn={onClose}
      actions={canWrite && (
        <>
          <Button ref={editButton} size="sm" onClick={() => setEditing(true)}>
            {t("editConfig")}
          </Button>
          {actions}
        </>
      )}
    >
        <div className="grid min-w-0 items-start gap-8 @min-[54rem]:grid-cols-[minmax(0,1.4fr)_minmax(18rem,1fr)] @min-[54rem]:gap-12">
          <div className="grid min-w-0 gap-8">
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
                        { label: t("startPosition"), value: t(input.kafka_start_position === "since_created" ? "startSinceCreated" : "startEarliest") },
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
            <IngestSection title={t("parseConfig")}>
              <DetailFields
                rows={[
                  { label: mappingText("vendor"), value: input.vendor || "—" },
                  { label: mappingText("product"), value: input.product || "—" },
                  {
                    label: t("parsingRule"),
                    value: boundParsingRule ? (
                      <Link className="text-primary hover:underline" href={`/ingest/parsing-rules/${boundParsingRule.id}`}>
                        {boundParsingRule.name}
                      </Link>
                    ) : (
                      unlistedParsingRule
                    ),
                  },
                  ...(boundParsingRule
                    ? [{ label: mappingText("version"), value: format.number(boundParsingRule.version) }]
                    : []),
                ]}
              />
            </IngestSection>
          </div>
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
                    ? [{
                        label: t(isSyslog ? "syslogListenerStatus" : "activationStatus"),
                        value: input.activation.reason
                          ? t(`activationReason.${input.activation.reason}`)
                          : (syslogListener ?? t(`activation.${input.activation.state}`)),
                      }]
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
                      : t(input.enabled ? (input.observations_ready ? "awaitFirst" : "observationsUnknown") : "noData"),
                  },
                  {
                    label: t("lastConfirmed"),
                    value: input.stats?.last_confirmed
                      ? format.dateTime(new Date(input.stats.last_confirmed), { dateStyle: "medium", timeStyle: "medium" })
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
                          value: format.number(input.stats.confirmed ?? 0),
                        },
                        {
                          label: mixed("ok"),
                          value: format.number(input.stats.parsed ?? input.stats.received - input.stats.parse_failed),
                        },
                        { label: mixed("partial"), value: format.number(input.stats.partial ?? 0) },
                        {
                          label: mixed("error"),
                          value: format.number(input.stats.unclassified ?? input.stats.parse_failed),
                        },
                      ]
                    : []),
                ]}
              />
              {input.stats || input.enabled ? (
                <p className="text-muted-foreground text-sm">
                  {input.stats ? mixed("diagnosticWindow") : t(firstMessage[input.protocol])}
                </p>
              ) : null}
              {input.stats && input.stats.parse_failed > 0 && <p className="text-sm">{t("inspectParsingRule")}</p>}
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
        {error && (
          <p role="alert" className="text-destructive text-sm">
            {t("operationFailed")}
          </p>
        )}
    </IngestWorkflow>
  );
}

function InputEditor({
  input,
  boundParsingRuleName,
  pending,
  error,
  onReturn,
  onDetail,
  onChange,
}: {
  input: ApiInput;
  boundParsingRuleName: string;
  pending: boolean;
  error: boolean;
  onReturn: () => void;
  onDetail: () => void;
  onChange: (body: UpdateInputBody, onSuccess?: () => void) => void;
}) {
  const t = useTranslations("Ingest");
  // Keep draft values relative to this edit session even when the detail query refreshes.
  const [initial] = useState(input);
  useEffect(() => {
    function leaveEditor(event: KeyboardEvent) {
      if (event.key === "Escape" && !event.defaultPrevented && !pending) onDetail();
    }
    document.addEventListener("keydown", leaveEditor);
    return () => document.removeEventListener("keydown", leaveEditor);
  }, [onDetail, pending]);
  const [parsingRuleID, setParsingRuleID] = useState(initial.parsing_rule_id ?? unboundParsingRule);
  const form = useForm({ defaultValues: { name: initial.name, vendor: initial.vendor, product: initial.product } });
  const [name, vendor, product] = useWatch({ control: form.control, name: ["name", "vendor", "product"] });
  const canReadParsingRules = useCan(permissions.IngestParsingRuleRead);
  const canWriteParsingRules = useCan(permissions.IngestParsingRuleWrite);
  const canVerify = canReadParsingRules && canWriteParsingRules;
  const { data: selected } = useParsingRuleDetail(parsingRuleID);
  const trial = useParsingRuleTrial(selected);
  const parsingRuleChanged = canVerify && parsingRuleID !== (initial.parsing_rule_id ?? unboundParsingRule);
  const needsTrial = parsingRuleChanged && parsingRuleID !== unboundParsingRule;
  const changes: UpdateInputBody = {};
  if (name.trim() !== initial.name) changes.name = name.trim();
  if (vendor.trim() !== initial.vendor) changes.vendor = vendor.trim();
  if (product.trim() !== initial.product) changes.product = product.trim();
  if (parsingRuleChanged && parsingRuleID === unboundParsingRule) changes.unbind_parsing_rule = true;
  if (needsTrial && selected) {
    changes.parsing_rule_id = selected.id;
    changes.expected_parsing_rule_version = selected.version;
  }
  return (
    <IngestWorkflow
      title={t("editConfig")}
      onReturn={onReturn}
      onNext={() => onChange(changes, onDetail)}
      pending={pending}
      nextDisabled={!name.trim() || !Object.keys(changes).length || (needsTrial && !trial.verified)}
      submitHint={t("save")}
    >
      <div className="grid min-w-0 items-start gap-8 @min-[54rem]:grid-cols-2">
        <IngestSection title={t("logSource")}>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="input-detail-name" required>{t("name")}</FieldLabel>
              <Input id="input-detail-name" aria-required="true" maxLength={100} {...form.register("name")} />
            </Field>
            <SourceIdentityFields maxLength={120} vendor={form.register("vendor")} product={form.register("product")} />
          </FieldGroup>
        </IngestSection>
        <IngestSection title={t("parseConfig")}>
          {canVerify ? (
            <ParsingRulePicker value={parsingRuleID} selected={selected} onChange={setParsingRuleID} disabled={pending} />
          ) : (
            <DetailFields rows={[{ label: t("parsingRule"), value: boundParsingRuleName }]} />
          )}
          {needsTrial && <SampleTrial trial={trial} />}
        </IngestSection>
      </div>
      {error && (
        <p role="alert" className="text-destructive text-sm">
          {t("operationFailed")}
        </p>
      )}
    </IngestWorkflow>
  );
}
