"use client";

import { type ReactNode, useCallback, useState } from "react";

import { useQuery } from "@tanstack/react-query";
import { Globe2, PlusIcon, RadioTower, Trash2Icon, Workflow } from "lucide-react";
import { useTranslations } from "next-intl";
import { useFieldArray, useForm, useWatch } from "react-hook-form";

import { permissions } from "@/auth/permissions.gen";
import { Button } from "@/components/ui/button";
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import {
  getParsingRule,
  listParsingRulePage,
  parsingRuleKey,
  previewParsingRule,
} from "@/spx/api/ingest/parsing-rules";
import { maxParsingRuleSamples } from "@/spx/api/ingest/parsing-rule-validation";
import type { ApiParsingRuleDetail, ApiParsingRuleSummary, RulePreview } from "@/spx/api/ingest/schemas";

import { APIError } from "@/spx/api/client";
import { SamplePage } from "../components/sample-page";
import { useCan } from "../components/access";
import {
  ListSearchContent,
  ListSearchOption,
  ListSearchTrigger,
  useListSearchState,
} from "../components/list-controls";
import { inputTrialKey } from "./ingest-model";
import { useParsingRuleRequest, useStoredRulePreview } from "./use-parsing-rule-request";
import { RuleSamplePreview } from "./rule-sample-preview";

export const channelIcons = { http: Globe2, syslog: RadioTower, kafka: Workflow };
export const protocols = ["http", "syslog", "kafka"] as const;
export const unboundParsingRule = "unbound";
export function useParsingRuleDetail(id?: string) {
  const canRead = useCan(permissions.IngestParsingRuleRead);
  return useQuery({
    queryKey: [...parsingRuleKey, "detail", id],
    queryFn: ({ signal }) => getParsingRule(id ?? "", signal),
    enabled: !!id && id !== unboundParsingRule && canRead,
    staleTime: 0,
  });
}

export function useParsingRuleTrial(parsingRule: ApiParsingRuleDetail | undefined, protocol: string) {
  const form = useForm({ defaultValues: { samples: [{ value: "" }] } });
  const entries = useFieldArray({ control: form.control, name: "samples" });
  const samples = useWatch({ control: form.control, name: "samples" });
  const submitted = samples.flatMap(({ value }, index) => (value.trim() ? [{ value, index }] : []));
  const [sampleIndex, setSampleIndex] = useState(0);
  const key = JSON.stringify([
    protocol,
    inputTrialKey(
      parsingRule,
      submitted.map(({ value }) => value),
      parsingRule?.vendor_name ?? "",
      parsingRule?.product_name ?? "",
    ),
  ]);
  const verify = useParsingRuleRequest<RulePreview>(key);
  const result = verify.data;
  const failedRows = new Set(
    result?.samples.flatMap((sample, index) => (sample.diagnostics.length ? [submitted[index]?.index] : [])),
  );
  function focusSample(index: number) {
    setSampleIndex(index);
    requestAnimationFrame(() => form.setFocus(`samples.${index}.value`));
  }
  return {
    form,
    entries,
    result,
    failedRows,
    sampleIndex,
    setSampleIndex,
    focusSample,
    resultIndex: submitted.findIndex((sample) => sample.index === sampleIndex),
    hasSamples: submitted.length > 0,
    verified: result?.verified === true,
    pending: verify.isPending,
    failed: verify.isError,
    run: async () => {
      if (!parsingRule) return;
      form.clearErrors("samples");
      const reply = await verify.run(
        key,
        (signal) =>
          previewParsingRule(
            {
              phase: "events",
              definition: parsingRule.definition,
              name: parsingRule.name,
              samples: submitted.map(({ value }) => value),
              vendor_name: parsingRule.vendor_name,
              product_name: parsingRule.product_name,
            },
            signal,
          ),
        (error) => {
          if (!(error instanceof APIError)) return;
          const issue = error.fieldErrors.find((item) => /^samples\.\d+$/.test(item.field));
          const row = issue && submitted[Number(issue.field.split(".")[1])];
          if (row) {
            form.setError(`samples.${row.index}.value`, { type: issue.code });
            focusSample(row.index);
          }
        },
      );
      const first = reply?.samples.findIndex((sample) => sample.diagnostics.length);
      if (first !== undefined && submitted[first]) focusSample(submitted[first].index);
    },
  };
}

export function StoredRuleSamples({ rule }: { rule: ApiParsingRuleDetail }) {
  const t = useTranslations("ParsingRules");
  const wizard = useTranslations("ParsingSamples");
  const shared = useTranslations("Ingest");
  const replay = useStoredRulePreview(rule);
  const [sampleIndex, setSampleIndex] = useState(0);
  const samples = rule.samples;
  if (!samples?.length) return <p className="text-sm text-muted-foreground">{wizard("noSample")}</p>;
  return (
    <FieldGroup className="gap-3">
      <FieldLabel>{shared("boundRuleSamples")}</FieldLabel>
      <SamplePage items={samples} selected={sampleIndex} onSelect={setSampleIndex}>
        {(value, index) => {
          return (
            <Field key={index} className="gap-1.5" aria-current={sampleIndex === index || undefined}>
              <div className="flex items-center justify-between gap-2">
                <FieldLabel htmlFor={`stored-sample-${index}`}>{t("sampleNumber", { number: index + 1 })}</FieldLabel>
              </div>
              <Textarea
                autoComplete="off"
                id={`stored-sample-${index}`}
                value={value}
                data-active={sampleIndex === index || undefined}
                onClick={() => setSampleIndex(index)}
                onFocus={() => setSampleIndex(index)}
                readOnly
                variant="three-lines"
                className="font-mono data-active:border-primary"
              />
            </Field>
          );
        }}
      </SamplePage>
      {replay.isLoading && <Skeleton className="h-16 w-full" />}
      {replay.isError && (
        <div role="alert" className="flex items-center gap-2 text-sm">
          {shared("loadFailed")}
          <Button variant="outline" size="sm" onClick={() => void replay.refetch()}>
            {shared("retry")}
          </Button>
        </div>
      )}
      {replay.data && <RuleSamplePreview result={replay.data} index={sampleIndex} />}
    </FieldGroup>
  );
}

export function SampleTrial({
  trial,
  rule,
}: {
  trial: ReturnType<typeof useParsingRuleTrial>;
  rule: ApiParsingRuleDetail;
}) {
  const t = useTranslations("ParsingRules");
  const wizard = useTranslations("ParsingSamples");
  const shared = useTranslations("Ingest");
  const { entries, form } = trial;
  const storedSample = rule.samples?.find((value) => value.trim());
  return (
    <FieldGroup className="gap-3">
      <div className="flex items-center justify-between gap-2">
        <FieldLabel htmlFor={`input-trial-${entries.fields[trial.sampleIndex]?.id}`}>{t("samples")}</FieldLabel>
        <span className="text-xs text-muted-foreground tabular-nums">
          {wizard("sampleCount", { count: entries.fields.length, total: maxParsingRuleSamples })}
        </span>
      </div>
      <SamplePage items={entries.fields} selected={trial.sampleIndex} onSelect={trial.setSampleIndex}>
        {(field, index) => {
          const id = `input-trial-${field.id}`;
          const formError = form.formState.errors.samples?.[index]?.value;
          const errorID = trial.failedRows.has(index) || formError ? `${id}-error` : undefined;
          return (
            <Field
              key={field.id}
              aria-current={index === trial.sampleIndex || undefined}
              orientation="horizontal"
              className="items-start gap-2"
              data-invalid={!!errorID}
            >
              <div className="grid min-w-0 flex-1 gap-1.5">
                {entries.fields.length > 1 && (
                  <div className="flex items-center justify-between gap-2">
                    <FieldLabel htmlFor={id}>{t("sampleNumber", { number: index + 1 })}</FieldLabel>
                  </div>
                )}
                <Textarea
                  autoComplete="off"
                  id={id}
                  aria-label={entries.fields.length === 1 ? t("samples") : t("sampleNumber", { number: index + 1 })}
                  aria-invalid={!!errorID}
                  aria-describedby={errorID}
                  variant="three-lines"
                  className="font-mono"
                  placeholder={wizard("samplePlaceholder")}
                  spellCheck={false}
                  onFocus={() => trial.setSampleIndex(index)}
                  {...form.register(`samples.${index}.value`, {
                    onChange: () => {
                      if (formError) form.clearErrors(`samples.${index}.value`);
                    },
                  })}
                />
                {errorID && <FieldError id={errorID}>{wizard("sampleVerificationFailed")}</FieldError>}
              </div>
              {entries.fields.length > 1 && (
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={wizard("removeSample", { number: index + 1 })}
                  onClick={() => {
                    entries.remove(index);
                    trial.focusSample(Math.min(index, entries.fields.length - 2));
                  }}
                >
                  <Trash2Icon />
                </Button>
              )}
            </Field>
          );
        }}
      </SamplePage>
      <div className="flex flex-wrap gap-2">
        {storedSample && (
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={trial.hasSamples}
            onClick={() => {
              entries.replace([{ value: storedSample }]);
              trial.focusSample(0);
            }}
          >
            {shared("useRuleSample")}
          </Button>
        )}
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={entries.fields.length >= maxParsingRuleSamples}
          onClick={() => {
            entries.append({ value: "" }, { shouldFocus: false });
            trial.focusSample(entries.fields.length);
          }}
        >
          <PlusIcon data-icon="inline-start" />
          {wizard("addSample")}
        </Button>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={!trial.hasSamples || trial.pending}
          onClick={trial.run}
        >
          {t("verify")}
        </Button>
      </div>
      {trial.failed && (
        <p role="alert" className="text-destructive text-sm">
          {shared("operationFailed")}
        </p>
      )}
      {trial.result && <RuleSamplePreview result={trial.result} index={trial.resultIndex} />}
    </FieldGroup>
  );
}

export function ParsingRulePicker({
  value,
  selected,
  onChange,
  disabled,
  filterMode = false,
}: {
  value: string;
  selected?: ApiParsingRuleDetail;
  onChange: (id: string, rule?: ApiParsingRuleSummary) => void;
  disabled?: boolean;
  filterMode?: boolean;
}) {
  const t = useTranslations("Ingest");
  const common = useTranslations("Common");
  const search = useListSearchState();
  const [popupContainer, setPopupContainer] = useState<HTMLElement | null>(null);
  const attachPicker = useCallback((node: HTMLDivElement | null) => {
    if (node) setPopupContainer(node.closest<HTMLElement>('[role="dialog"]'));
  }, []);
  const [lastPicked, setLastPicked] = useState<ApiParsingRuleSummary>();
  const keyword = search.text?.trim() ?? "";
  const page = useQuery({
    queryKey: [...parsingRuleKey, "picker", keyword],
    queryFn: ({ signal }) => listParsingRulePage({ limit: 50, q: keyword }, signal),
    enabled: search.open && !disabled,
  });
  const empty = {
    id: filterMode ? "" : unboundParsingRule,
    name: filterMode ? common("allOptions") : t("parsingRuleNone"),
    meta: "",
  };
  function option(rule: ApiParsingRuleSummary | ApiParsingRuleDetail) {
    return {
      id: rule.id,
      name: rule.name,
      meta: filterMode ? "" : [rule.vendor_name, rule.product_name].filter(Boolean).join(" · "),
    };
  }
  const options = [
    ...(!keyword || empty.name.toLowerCase().includes(keyword.toLowerCase()) ? [empty] : []),
    ...(page.data?.items ?? []).map(option),
  ];
  const known = selected ?? lastPicked;
  let selection = value === empty.id ? empty : options.find((item) => item.id === value);
  if (!selection && known?.id === value) selection = option(known);
  const label = (item: (typeof options)[number]) => item.name;

  const results = (
    <>
      <ComboboxList>
        {(item: (typeof options)[number]) =>
          filterMode ? (
            <ListSearchOption key={item.id} value={item} label={item.name} />
          ) : (
            <ComboboxItem key={item.id} value={item}>
              <span className="grid min-w-0">
                <span className="break-all">{item.name}</span>
                {item.meta && <small className="text-muted-foreground">{item.meta}</small>}
              </span>
            </ComboboxItem>
          )
        }
      </ComboboxList>
      <ComboboxEmpty>{page.isFetching ? common("loading") : t(page.isError ? "loadFailed" : "noRules")}</ComboboxEmpty>
    </>
  );
  return (
    <div ref={attachPicker} className={filterMode ? "min-w-0 max-w-full" : "grid gap-2"}>
      {!filterMode && <FieldLabel htmlFor="input-rule-picker">{t("parsingRule")}</FieldLabel>}
      <Combobox
        items={selection && !options.some((item) => item.id === selection.id) ? [...options, selection] : options}
        filteredItems={options}
        value={selection ?? null}
        inputValue={search.text ?? (!filterMode && selection ? label(selection) : "")}
        disabled={disabled}
        openOnInputClick={!filterMode}
        onOpenChange={search.onOpenChange}
        onInputValueChange={search.onInputValueChange}
        isItemEqualToValue={(item, current) => item.id === current.id}
        itemToStringLabel={label}
        filter={null}
        onValueChange={(item) => {
          if (!item) return;
          const rule = page.data?.items.find((candidate) => candidate.id === item.id);
          if (rule) setLastPicked(rule);
          onChange(item.id, rule);
        }}
      >
        {filterMode ? (
          <>
            <ListSearchTrigger label={t("parsingRule")} value={selection?.name} />
            <ListSearchContent label={t("parsingRule")}>{results}</ListSearchContent>
          </>
        ) : (
          <>
            <ComboboxInput
              autoComplete="off"
              id="input-rule-picker"
              className="w-full"
              placeholder={t("selectParsingRule")}
              disabled={disabled}
              maxLength={255}
            />
            <ComboboxContent container={popupContainer ?? undefined}>{results}</ComboboxContent>
          </>
        )}
      </Combobox>
    </div>
  );
}

export function DetailFields({ rows }: { rows: { label: string; value: ReactNode }[] }) {
  return (
    <dl className="grid min-w-0 gap-x-6 gap-y-4 text-sm @min-[24rem]/ingest-section:grid-cols-2">
      {rows.map((row) => (
        <div key={row.label} className="flex min-w-0 flex-col gap-1">
          <dt className="text-xs text-muted-foreground">{row.label}</dt>
          <dd className="min-w-0 whitespace-pre-line wrap-anywhere">{row.value}</dd>
        </div>
      ))}
    </dl>
  );
}
