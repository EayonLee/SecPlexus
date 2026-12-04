"use client";

import { type ReactNode, useEffect, useState } from "react";

import Link from "next/link";
import { useSearchParams } from "next/navigation";

import { useMutation, useQuery } from "@tanstack/react-query";
import { useTranslations } from "next-intl";
import { useForm, useFormState, useWatch } from "react-hook-form";

import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { APIError } from "@/spx/api/client";
import { createInput, listInputPage } from "@/spx/api/ingest/inputs";
import { listParsingRulePage, parsingRuleKey } from "@/spx/api/ingest/parsing-rules";
import type { ApiInput, ApiParsingRuleSummary, UpdateInputBody } from "@/spx/api/ingest/schemas";
import { zCreateInputBody, zRawRetention } from "@/spx/api/ingest/schemas";

import { IngestSection } from "../components/ingest-section";
import { IngestWorkflow, WizardProgress } from "../components/ingest-workflow";
import {
  channelIcons,
  DetailFields,
  protocols,
  ParsingRulePicker,
  SampleTrial,
  StoredRuleSamples,
  unboundParsingRule,
  useParsingRuleDetail,
  useParsingRuleTrial,
} from "./ingest-input-controls";

export function InputWizard({
  canVerify,
  onClose,
  onCreated,
  input,
  readOnly = false,
  actions,
  children,
  onChange,
  onCancelEdit,
  pending = false,
  error,
}: {
  canVerify: boolean;
  onClose: () => void;
  input?: ApiInput;
  readOnly?: boolean;
  actions?: ReactNode;
  children?: ReactNode;
  onChange?: (body: UpdateInputBody) => void;
  onCancelEdit?: () => void;
  pending?: boolean;
  error?: boolean;
  onCreated?: (input: ApiInput, token?: string) => void;
}) {
  const t = useTranslations("Ingest");
  const mixed = useTranslations("IngestSetup");

  const [step, setStep] = useState(0);
  const mt = useTranslations("ParsingRules");
  const channel = useSearchParams().get("via");
  const initialProtocol = protocols.find((value) => value === channel) ?? "http";
  useEffect(() => {
    if (!input || readOnly || pending) return;
    function cancel(event: KeyboardEvent) {
      if (event.key === "Escape" && !event.defaultPrevented) onCancelEdit?.();
    }
    document.addEventListener("keydown", cancel);
    return () => document.removeEventListener("keydown", cancel);
  }, [input, readOnly, pending, onCancelEdit]);
  const defaults = {
    parsingRuleID: input?.parsing_rule_id ?? unboundParsingRule,
    name: input?.name ?? "",
    protocol: input?.protocol ?? initialProtocol,
    port: input?.syslog_port?.toString() ?? "",
    brokers: input?.kafka_brokers?.join(", ") ?? "",
    topic: input?.kafka_topic ?? "",
    startPosition: input?.kafka_start_position ?? "",
    kafkaCredential: input?.kafka_credential ?? "",
    rawEnabled: input?.raw_retention?.enabled ?? false,
    rawDays: String(input?.raw_retention?.days ?? 7),
    rawBytes: String(input?.raw_retention?.max_bytes ?? 262144),
  };
  const form = useForm({
    defaultValues: defaults,
    values: input ? defaults : undefined,
    resetOptions: { keepDirtyValues: true },
  });
  const values = useWatch({ control: form.control });
  const { protocol = initialProtocol, parsingRuleID = unboundParsingRule } = values;
  const { errors } = useFormState({ control: form.control });
  const [conflictField, setConflictField] = useState<"name" | "port" | "kafkaCredential">();
  useEffect(() => {
    if (conflictField) form.setFocus(conflictField);
  }, [conflictField, form]);
  function chooseParsingRule(id: string) {
    form.setValue("parsingRuleID", id, { shouldDirty: true });
  }
  const [templateID, setTemplateID] = useState("manual");
  const templates = useQuery({
    queryKey: [...parsingRuleKey, "input-templates"],
    queryFn: async ({ signal }) => {
      const rules: ApiParsingRuleSummary[] = [];
      for (;;) {
        const page = await listParsingRulePage({ template: true, limit: 100, offset: rules.length }, signal);
        rules.push(...page.items);
        if (!page.items.length || rules.length >= page.total) return rules;
      }
    },
    enabled: !input && canVerify,
  });
  const availableTemplates = (templates.data ?? []).flatMap((rule) =>
    rule.input_protocol ? [{ ruleID: rule.id, protocol: rule.input_protocol, rule }] : [],
  );
  const selectedRule = useParsingRuleDetail(parsingRuleID);
  const selected = selectedRule.data;
  const trial = useParsingRuleTrial(selected, protocol);
  const create = useMutation({
    mutationFn: async (body: Parameters<typeof createInput>[0]) => {
      const result = await createInput(body);
      onCreated?.(result.input, result.token);
    },
    onError: async (error, body) => {
      if (!(error instanceof APIError)) return;
      if (error.fieldErrors.some((entry) => entry.field === "kafka_credential")) {
        setStep(1);
        form.setError("kafkaCredential", { message: t("kafkaCredentialUnavailable") });
        setConflictField("kafkaCredential");
        return;
      }
      if (error.status !== 409) return;
      const sameName = await listInputPage({ limit: 1, name: body.name }).catch(() => undefined);
      const samePort =
        !sameName?.total && body.protocol === "syslog"
          ? await listInputPage({ limit: 1, syslog_port: body.syslog_port }).catch(() => undefined)
          : undefined;
      let field: "name" | "port" | undefined;
      if (sameName?.total) field = "name";
      else if (samePort?.total) field = "port";
      if (!field) return;
      setStep(field === "name" ? 0 : 1);
      form.setError(field, { message: t(field === "name" ? "nameTaken" : "portTaken") });
      setConflictField(field);
    },
  });
  const retention = {
    enabled: values.rawEnabled ?? false,
    days: Number(values.rawDays ?? defaults.rawDays),
    max_bytes: Number(values.rawBytes ?? defaults.rawBytes),
  };
  const retentionChanged =
    retention.enabled !== defaults.rawEnabled ||
    (retention.enabled &&
      (retention.days !== Number(defaults.rawDays) || retention.max_bytes !== Number(defaults.rawBytes)));
  const retentionValid = !retention.enabled || zRawRetention.safeParse(retention).success;
  const changes: UpdateInputBody = {};
  if (input && retentionChanged && retentionValid) {
    changes.raw_retention = retention.enabled
      ? retention
      : { enabled: false, days: Number(defaults.rawDays), max_bytes: Number(defaults.rawBytes) };
  }
  if (input) {
    for (const field of ["name"] as const) {
      const value = (values[field] ?? "").trim();
      if (value !== input[field]) changes[field] = value;
    }
  }
  const bindingChanged = !!input && canVerify && parsingRuleID !== defaults.parsingRuleID;
  const needsTrial = parsingRuleID !== unboundParsingRule && (!input || (canVerify && bindingChanged));
  if (bindingChanged && parsingRuleID === unboundParsingRule) changes.unbind_parsing_rule = true;
  if (input && needsTrial && selected) {
    changes.parsing_rule_id = selected.id;
    changes.expected_parsing_rule_version = selected.version;
  }
  const advance = () => {
    const values = form.getValues();
    form.clearErrors();
    const parsed = zCreateInputBody.safeParse({
      name: values.name,
      raw_retention: retention.enabled ? retention : undefined,
      protocol: values.protocol,
      parsing_rule_id: selected?.id,
      expected_parsing_rule_version: selected?.version,
      syslog_port: Number(values.port),
      kafka_topic: values.topic,
      kafka_credential: values.kafkaCredential.trim() || undefined,
      kafka_start_position: values.startPosition,
      kafka_brokers: values.brokers
        .split(/[,\n]/)
        .map((broker) => broker.trim())
        .filter(Boolean),
    });
    if (!parsed.success) {
      const fieldErrors = {
        name: ["name", "nameRequired"],
        syslog_port: ["port", "portInvalid"],
        kafka_topic: ["topic", "topicRequired"],
        kafka_credential: ["kafkaCredential", "kafkaCredentialInvalid"],
        kafka_brokers: ["brokers", "brokersRequired"],
        kafka_start_position: ["startPosition", "startPositionRequired"],
      } as const;
      for (const [index, issue] of parsed.error.issues.entries()) {
        const key = issue.path[0];
        if (
          key === "name" ||
          key === "syslog_port" ||
          key === "kafka_topic" ||
          key === "kafka_credential" ||
          key === "kafka_brokers" ||
          key === "kafka_start_position"
        ) {
          const [field, message] = fieldErrors[key];
          form.setError(field, { type: "validate", message: t(message) }, { shouldFocus: index === 0 });
        }
      }
      return;
    }
    if (step === 1) setStep(2);
    else if (step === 2) setStep(3);
    else if (parsingRuleID === unboundParsingRule || (selected && trial.verified)) create.mutate(parsed.data);
  };

  const ruleNotice = (
    <Alert variant={selectedRule.isError ? "destructive" : "default"}>
      <AlertDescription>
        {parsingRuleID === unboundParsingRule
          ? mixed("unboundNotice")
          : selectedRule.isError
            ? mt("loadFailed")
            : t(selectedRule.isFetching ? "loadingRule" : "bound")}
        {selectedRule.isError && (
          <Button size="sm" variant="link" onClick={() => void selectedRule.refetch()}>
            {t("retry")}
          </Button>
        )}
      </AlertDescription>
    </Alert>
  );
  const direction = { http: "pushHttp", syslog: "pushSyslog", kafka: "pullKafka" } as const;
  function next() {
    if (create.isError) create.reset();
    setConflictField(undefined);
    if (step === 0) {
      if (!form.getValues("name").trim()) {
        form.setError("name", { message: t("nameRequired") }, { shouldFocus: true });
        return;
      }
      form.clearErrors();
      setStep(1);
      return;
    }
    if (step === 1 && !retentionValid) {
      form.setError("rawDays", { message: t("retentionInvalid") });
      form.setFocus("rawDays");
      return;
    }
    if (input) {
      if (step < 3) setStep(step + 1);
      else if (!readOnly && (!needsTrial || trial.verified)) onChange?.(changes);
      return;
    }
    advance();
  }
  return (
    <>
      <IngestWorkflow
        actions={actions}
        title={input ? (readOnly ? input.name : t("editConfig")) : t("createInput")}
        onReturn={onClose}
        onPrevious={step > 0 ? () => setStep(step - 1) : undefined}
        onNext={readOnly && step === 3 ? undefined : next}
        nextDisabled={
          !readOnly &&
          ((step >= 2 && needsTrial && (selectedRule.isFetching || !trial.verified)) ||
            (step === 3 && !!input && !Object.keys(changes).length))
        }
        pending={create.isPending || pending}
        submitHint={step === 3 ? t(input ? "save" : "createEnable") : undefined}
      >
        <WizardProgress
          step={step}
          title={input ? input.name : t("createInput")}
          labels={[mixed("sourceStep"), mixed("connectionStep"), mixed("sampleWorkspace"), mixed("reviewStep")]}
          onNavigate={
            pending || create.isPending ? undefined : (target) => (readOnly || target < step ? setStep(target) : next())
          }
          reachable={readOnly ? 3 : step + Number(step < 2 || !needsTrial || trial.verified)}
        />
        <div className="grid min-w-0 items-start gap-8 @min-[54rem]:grid-cols-[minmax(0,1.35fr)_minmax(0,0.75fr)]">
          {step === 0 && (
            <IngestSection title={t("logSource")}>
              <FieldGroup>
                {!input && canVerify && (
                  <Field>
                    <FieldLabel htmlFor="input-template">{t("inputTemplate")}</FieldLabel>
                    <Select
                      value={templateID}
                      onValueChange={(id) => {
                        const template = availableTemplates.find((item) => item.ruleID === id);
                        setTemplateID(id);
                        chooseParsingRule(template?.ruleID ?? unboundParsingRule);
                        if (template) form.setValue("protocol", template.protocol);
                      }}
                    >
                      <SelectTrigger id="input-template" aria-busy={templates.isLoading}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="manual">{t("manualInput")}</SelectItem>
                        {templates.isLoading && (
                          <div className="flex items-center gap-2 px-2 py-1.5 text-muted-foreground text-sm">
                            <Spinner aria-label={t("loadingTemplates")} />
                            {t("loadingTemplates")}
                          </div>
                        )}
                        {availableTemplates.map((item) => (
                          <SelectItem key={item.ruleID} value={item.ruleID}>
                            {item.rule.name} · {t(item.protocol)}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    {templates.isError && (
                      <Alert role="alert">
                        <AlertDescription>
                          {t("loadFailed")}
                          <Button variant="link" size="sm" onClick={() => void templates.refetch()}>
                            {t("retry")}
                          </Button>
                        </AlertDescription>
                      </Alert>
                    )}
                  </Field>
                )}
                <Field data-invalid={!!errors.name}>
                  <FieldLabel required htmlFor="wizard-name">
                    {t("name")}
                  </FieldLabel>
                  <Input
                    autoComplete="off"
                    id="wizard-name"
                    readOnly={readOnly}
                    aria-required="true"
                    maxLength={100}
                    aria-invalid={!!errors.name}
                    aria-describedby={errors.name ? "wizard-name-error" : undefined}
                    {...form.register("name")}
                  />
                  <FieldError id="wizard-name-error" errors={[errors.name]} />
                </Field>
                <ParsingRulePicker
                  value={parsingRuleID}
                  selected={selected}
                  onChange={(id) => {
                    setTemplateID("manual");
                    chooseParsingRule(id);
                  }}
                  disabled={!canVerify || readOnly}
                />
                {!input && !canVerify && <p className="text-sm text-muted-foreground">{t("templatePermission")}</p>}
              </FieldGroup>
            </IngestSection>
          )}
          {step === 1 && (
            <div className="grid gap-6">
              <IngestSection title={t("protocol")} required>
                <RadioGroup
                  disabled={!!input}
                  value={protocol}
                  aria-label={t("protocol")}
                  aria-required="true"
                  onValueChange={(value) => {
                    const channel = protocols.find((item) => item === value);
                    if (channel && channel !== protocol) {
                      setTemplateID("manual");
                      form.setValue("protocol", channel);
                    }
                  }}
                  className="grid gap-2 @min-[26rem]/ingest-section:grid-cols-3"
                >
                  {protocols.map((option) => {
                    const Icon = channelIcons[option];
                    return (
                      <label
                        key={option}
                        htmlFor={`via-${option}`}
                        className="flex cursor-pointer flex-col gap-2 rounded-lg border p-3 has-[[data-state=checked]]:border-primary has-[[data-state=checked]]:bg-primary/5 hover:bg-muted/40"
                      >
                        <span className="flex items-center justify-between gap-2">
                          <Icon aria-hidden className="size-4 text-muted-foreground" />
                          <RadioGroupItem id={`via-${option}`} value={option} aria-label={t(option)} />
                        </span>
                        <span className="font-medium">{t(option)}</span>
                        <span className="text-xs text-muted-foreground">{t(direction[option])}</span>
                      </label>
                    );
                  })}
                </RadioGroup>
              </IngestSection>
              <IngestSection title={t("connection")}>
                <FieldGroup>
                  {protocol === "http" && (
                    <DetailFields
                      rows={[
                        { label: t("protocol"), value: "HTTP" },
                        ...(!input ? [{ label: t("tokenLabel"), value: t("afterCreate") }] : []),
                      ]}
                    />
                  )}
                  {protocol === "syslog" && (
                    <Field data-invalid={!!errors.port}>
                      <FieldLabel required htmlFor="wizard-port">
                        {t("port")}
                      </FieldLabel>
                      <Input
                        autoComplete="off"
                        id="wizard-port"
                        readOnly={!!input}
                        aria-required="true"
                        inputMode="numeric"
                        aria-invalid={!!errors.port}
                        aria-describedby={errors.port ? "wizard-port-error" : undefined}
                        {...form.register("port")}
                      />
                      <FieldError id="wizard-port-error" errors={[errors.port]} />
                    </Field>
                  )}
                  {protocol === "kafka" && (
                    <>
                      <Field data-invalid={!!errors.brokers}>
                        <FieldLabel required htmlFor="wizard-brokers">
                          {t("brokers")}
                        </FieldLabel>
                        <Textarea
                          autoComplete="off"
                          id="wizard-brokers"
                          readOnly={!!input}
                          aria-required="true"
                          placeholder="broker.example:9092"
                          aria-invalid={!!errors.brokers}
                          aria-describedby={errors.brokers ? "wizard-brokers-error" : undefined}
                          {...form.register("brokers")}
                        />
                        <FieldError id="wizard-brokers-error" errors={[errors.brokers]} />
                      </Field>
                      <Field data-invalid={!!errors.topic}>
                        <FieldLabel required htmlFor="wizard-topic">
                          {t("topic")}
                        </FieldLabel>
                        <Input
                          autoComplete="off"
                          id="wizard-topic"
                          readOnly={!!input}
                          aria-required="true"
                          maxLength={249}
                          aria-invalid={!!errors.topic}
                          aria-describedby={errors.topic ? "wizard-topic-error" : undefined}
                          {...form.register("topic")}
                        />
                        <FieldError id="wizard-topic-error" errors={[errors.topic]} />
                      </Field>
                      <Field data-invalid={!!errors.kafkaCredential}>
                        <FieldLabel htmlFor="wizard-kafka-credential">{t("kafkaCredential")}</FieldLabel>
                        <Input
                          autoComplete="off"
                          id="wizard-kafka-credential"
                          readOnly={!!input}
                          placeholder={t("kafkaCredentialPlaceholder")}
                          maxLength={64}
                          aria-invalid={!!errors.kafkaCredential}
                          aria-describedby={errors.kafkaCredential ? "wizard-kafka-credential-error" : undefined}
                          {...form.register("kafkaCredential")}
                        />
                        <FieldError id="wizard-kafka-credential-error" errors={[errors.kafkaCredential]} />
                      </Field>
                      <Field data-invalid={!!errors.startPosition}>
                        <FieldLabel required htmlFor="wizard-kafka-start">
                          {t("startPosition")}
                        </FieldLabel>
                        <Select
                          disabled={!!input}
                          value={values.startPosition}
                          onValueChange={(position) => {
                            form.setValue("startPosition", position);
                            form.clearErrors("startPosition");
                          }}
                        >
                          <SelectTrigger
                            id="wizard-kafka-start"
                            ref={form.register("startPosition").ref}
                            aria-required="true"
                            aria-invalid={!!errors.startPosition}
                            aria-describedby={errors.startPosition ? "wizard-kafka-start-error" : undefined}
                            className="w-full"
                          >
                            <SelectValue placeholder={t("startPositionRequired")} />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectItem value="earliest">{t("startEarliest")}</SelectItem>
                            <SelectItem value="since_created">{t("startSinceCreated")}</SelectItem>
                          </SelectContent>
                        </Select>
                        <FieldError id="wizard-kafka-start-error" errors={[errors.startPosition]} />
                      </Field>
                    </>
                  )}
                </FieldGroup>
              </IngestSection>
              <div className="grid gap-3 rounded-lg border p-4">
                <Field orientation="horizontal">
                  <FieldLabel htmlFor="wizard-raw-retention">{t("retainRaw")}</FieldLabel>
                  <Switch
                    id="wizard-raw-retention"
                    checked={retention.enabled}
                    disabled={readOnly}
                    onCheckedChange={(enabled) => {
                      form.setValue("rawEnabled", enabled, { shouldDirty: true });
                      form.clearErrors("rawDays");
                    }}
                  />
                </Field>
                {retention.enabled && (
                  <div className="grid gap-3 sm:grid-cols-2">
                    <Field data-invalid={!!errors.rawDays}>
                      <FieldLabel htmlFor="wizard-raw-days">{t("retentionDays")}</FieldLabel>
                      <Input
                        id="wizard-raw-days"
                        type="number"
                        min={1}
                        max={365}
                        readOnly={readOnly}
                        aria-invalid={!!errors.rawDays}
                        {...form.register("rawDays", { onChange: () => form.clearErrors("rawDays") })}
                      />
                    </Field>
                    <Field data-invalid={!!errors.rawDays}>
                      <FieldLabel htmlFor="wizard-raw-bytes">{t("retentionBytes")}</FieldLabel>
                      <Input
                        id="wizard-raw-bytes"
                        type="number"
                        min={1}
                        max={524288}
                        readOnly={readOnly}
                        aria-invalid={!!errors.rawDays}
                        {...form.register("rawBytes", { onChange: () => form.clearErrors("rawDays") })}
                      />
                    </Field>
                    <FieldError className="sm:col-span-2" errors={[errors.rawDays]} />
                  </div>
                )}
              </div>
            </div>
          )}
          {step === 2 && (
            <IngestSection title={t("verifyStep")}>
              {selected && readOnly ? (
                <StoredRuleSamples key={`${selected.id}:${selected.version}`} rule={selected} />
              ) : selected && canVerify ? (
                <SampleTrial trial={trial} rule={selected} />
              ) : (
                ruleNotice
              )}
            </IngestSection>
          )}
          {step === 3 && (
            <div className="grid gap-6">
              <IngestSection
                title={t("sourceConnection")}
                action={
                  !readOnly && (
                    <Button variant="outline" size="sm" disabled={create.isPending} onClick={() => setStep(0)}>
                      {t("editBasic")}
                    </Button>
                  )
                }
              >
                <DetailFields
                  rows={[
                    { label: t("name"), value: values.name },
                    { label: t("protocol"), value: t(protocol) },
                    { label: mt("vendor"), value: selected?.vendor_name ?? input?.vendor_name ?? "—" },
                    { label: mt("product"), value: selected?.product_name ?? input?.product_name ?? "—" },
                    ...(protocol === "syslog" ? [{ label: t("port"), value: values.port }] : []),
                    ...(protocol === "kafka"
                      ? [
                          { label: t("brokers"), value: values.brokers },
                          { label: t("topic"), value: values.topic },
                          ...(values.kafkaCredential
                            ? [{ label: t("kafkaCredential"), value: values.kafkaCredential }]
                            : []),
                          {
                            label: t("startPosition"),
                            value: t(values.startPosition === "earliest" ? "startEarliest" : "startSinceCreated"),
                          },
                        ]
                      : []),
                  ]}
                />
              </IngestSection>
              {!selected && ruleNotice}
            </div>
          )}
          <IngestSection title={t("parseConfig")}>
            <DetailFields
              rows={[
                ...(step === 3
                  ? []
                  : [
                      { label: t("name"), value: values.name || "—" },
                      { label: t("protocol"), value: t(protocol) },
                    ]),
                ...(step !== 3 && selected
                  ? [
                      { label: mt("vendor"), value: selected.vendor_name },
                      { label: mt("product"), value: selected.product_name },
                    ]
                  : []),
                {
                  label: t("parsingRule"),
                  value: selected ? (
                    <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
                      <span>{selected.name}</span>
                      <Link
                        className="text-primary underline-offset-4 hover:underline"
                        href={`/ingest/parsing-rules/${selected.id}`}
                        target="_blank"
                        rel="noopener"
                      >
                        {t("viewParsingRule")}
                      </Link>
                    </span>
                  ) : (
                    t(parsingRuleID === unboundParsingRule ? "parsingRuleNone" : "bound")
                  ),
                },
                ...(selected && !readOnly
                  ? [
                      {
                        label: t("verifyStep"),
                        value: trial.verified ? mixed("ok") : "—",
                      },
                    ]
                  : []),
              ]}
            />
          </IngestSection>
        </div>
        {(create.isError || error) && (
          <Alert variant="destructive">
            <AlertDescription>
              {input
                ? t("operationFailed")
                : t(create.error instanceof APIError && create.error.status === 409 ? "conflict" : "checkBeforeRetry")}
            </AlertDescription>
          </Alert>
        )}
      </IngestWorkflow>
      {children}
    </>
  );
}
