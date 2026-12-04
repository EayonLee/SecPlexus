"use client";

import { useLayoutEffect, useMemo, useState } from "react";

import dynamic from "next/dynamic";

import { ArrowLeftIcon, PlusIcon, Trash2Icon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useFieldArray, useForm, useWatch } from "react-hook-form";

import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { APIError } from "@/spx/api/client";
import { maxParsingRuleSamples, parsingRuleTextLimits } from "@/spx/api/ingest/parsing-rule-validation";
import { createParsingRule, previewParsingRule, updateParsingRule } from "@/spx/api/ingest/parsing-rules";
import {
  type ApiParsingRuleDetail,
  type RuleDefinition,
  type RulePreview,
  type RulePreviewInput,
  zParsingRuleBody,
} from "@/spx/api/ingest/schemas";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ValueTypeBadge } from "@/spx/components/value-type-badge";

import { PageHeader } from "../components/page-header";
import { SamplePage } from "../components/sample-page";
import { useParsingRuleRequest, useStoredRulePreview } from "./use-parsing-rule-request";
import { RuleSamplePreview } from "./rule-sample-preview";
import { LiteralEditor, RuleMapping } from "./rule-mapping";

const VrlCodeEditor = dynamic(() => import("../components/vrl-code-editor").then((module) => module.VrlCodeEditor), {
  ssr: false,
});

export function ParsingRuleEditor({
  parsingRule,
  copyRequested,
  readOnly,
  canWrite,
  onClose,
  onSave,
  onCopy,
  onEdit,
}: {
  parsingRule?: ApiParsingRuleDetail;
  copyRequested: boolean;
  readOnly: boolean;
  canWrite: boolean;
  onClose: () => void;
  onSave: (saved: ApiParsingRuleDetail) => void;
  onCopy: () => void;
  onEdit: () => void;
}) {
  const t = useTranslations("ParsingRules");
  const wizard = useTranslations("ParsingSamples");
  const shared = useTranslations("Ingest");
  const previewText = useTranslations("RuleSamplePreview");
  const workbench = useTranslations("RuleWorkbench");
  const form = useForm({
    defaultValues: {
      name: parsingRule ? (copyRequested ? t("copyName", { name: parsingRule.name }) : parsingRule.name) : "",
      vendor_name: parsingRule?.vendor_name ?? "",
      product_name: parsingRule?.product_name ?? "",
      description: parsingRule?.description ?? "",
      samples: (parsingRule?.samples ?? [""]).map((value) => ({ value })),
    },
  });
  const entries = useFieldArray({ control: form.control, name: "samples" });
  const values = useWatch({ control: form.control });
  const [source, setSource] = useState(parsingRule?.definition.parser.source ?? "");
  const [mappings, setMappings] = useState<RuleDefinition["output_mappings"]>(
    parsingRule?.definition.output_mappings ?? [],
  );
  const [additional, setAdditional] = useState<RuleDefinition["additional_fields"]>(
    parsingRule?.definition.additional_fields ?? [],
  );
  const [match, setMatch] = useState<RuleDefinition["match_conditions"]>(
    parsingRule?.definition.match_conditions ?? null,
  );
  const [scriptFocus, setScriptFocus] = useState<{ line: number; column: number }>();
  const [candidateIndex, setCandidateIndex] = useState(0);
  const [selected, setSelected] = useState(0);
  const [sampleFocus, setSampleFocus] = useState<{ index: number }>();
  const { setFocus } = form;
  const [saveProblem, setSaveProblem] = useState<"conflict" | "failed">();
  const samples = (values.samples ?? []).map(({ value }) => value ?? "");
  const definition: RuleDefinition = {
    parser: { type: "vrl", source },
    match_conditions: match,
    event_contract_version: parsingRule?.definition.event_contract_version ?? "v1",
    additional_fields: additional,
    output_mappings: mappings.map((mapping) => ({
      ...mapping,
      fields: mapping.fields
        .filter((entry) => entry.source_path || entry.default)
        .map((entry) => ({ ...entry, source_path: entry.source_path || undefined })),
    })),
  };
  const previewInput: RulePreviewInput = {
    phase: "events",
    name: values.name?.trim() ?? "",
    vendor_name: values.vendor_name?.trim() ?? "",
    product_name: values.product_name?.trim() ?? "",
    definition,
    samples,
  };
  const fieldsInput: RulePreviewInput = {
    phase: "fields",
    match_conditions: match,
    parser: definition.parser,
    additional_fields: additional,
    samples,
  };
  const fieldsKey = JSON.stringify(fieldsInput);
  const fields = useParsingRuleRequest<RulePreview>(fieldsKey);
  const selectedSample = samples[selected] ?? "";
  const matchInput: RulePreviewInput = {
    phase: "match",
    match_conditions: match,
    samples: [selectedSample],
  };
  const matchKey = JSON.stringify([selected, matchInput]);
  const trial = useParsingRuleRequest<RulePreview>(matchKey);
  const matchProblem = trial.data?.invalid_field?.match(/^match_conditions\.conditions\.(\d+)\./);
  const matchProblemRow = matchProblem ? Number(matchProblem[1]) : undefined;
  const matchResult = trial.data?.samples[0];
  const matchDiagnostic = matchResult?.diagnostics[0];
  const snapshot = JSON.stringify(previewInput);
  const preview = useParsingRuleRequest<RulePreview>(snapshot);
  const stored = useStoredRulePreview(parsingRule, readOnly);
  const result = readOnly ? stored.data : preview.data;
  const eventSample = result?.samples[selected];
  const diagnostic = eventSample?.diagnostics.find((entry) => "issue" in entry);
  const mappingError = result?.invalid_field?.match(/^definition\.output_mappings\.(\d+)(?:\.fields\.(\d+))?/);
  const invalidMapping = mappingError && definition.output_mappings[Number(mappingError[1])];
  const mappingIssue = invalidMapping
    ? { classUid: invalidMapping.class_uid, path: invalidMapping.fields[Number(mappingError?.[2])]?.target_path }
    : diagnostic && "issue" in diagnostic
      ? { classUid: eventSample?.candidates.find(({ index }) => index === diagnostic.index)?.class_uid, path: diagnostic.issue.field }
      : undefined;
  const parsedResult = readOnly ? stored.data : fields.data;
  const candidates = parsedResult?.samples[selected]?.candidates ?? [];
  const candidate = candidates.find((option) => option.index === candidateIndex) ?? candidates[0];
  const sources = candidate?.fields ?? [];
  const sourceOptions = useMemo(() => {
    const paths = new Map<string, (typeof sources)[number]>();
    for (const sample of parsedResult?.samples ?? []) {
      for (const entry of sample.candidates) {
        for (const field of entry.fields) {
          if (paths.size < 512 && !paths.has(field.path)) paths.set(field.path, field);
        }
      }
    }
    return paths;
  }, [parsedResult]);
  const visibleSources = new Map(sourceOptions);
  for (const field of sources) visibleSources.set(field.path, field);
  const currentValues = new Map(sources.map((field) => [field.path, field]));
  const hasSamples = samples.length > 0 && samples.every((value) => value.trim());
  const canParse = !!source.trim() && hasSamples;
  const saving = form.formState.isSubmitting;
  const sampleIssues = (fields.data ?? result)?.samples.map((sample) => sample.diagnostics[0]);

  useLayoutEffect(() => {
    if (sampleFocus) {
      // A sample on another page becomes focusable only after SamplePage mounts it.
      setFocus(`samples.${sampleFocus.index}.value`);
    }
  }, [sampleFocus, setFocus]);

  function focusSample(index: number) {
    setSelected(index);
    setSampleFocus({ index });
  }

  async function parseSamples() {
    const next = await fields.run(fieldsKey, (signal) =>
      previewParsingRule(fieldsInput, signal),
    );
    const index = next?.samples.findIndex((sample) => sample.diagnostics.length > 0);
    if (index !== undefined && index >= 0) focusSample(index);
  }

  async function previewEvents() {
    const next = await preview.run(snapshot, (signal) =>
      previewParsingRule(previewInput, signal),
    );
    const index = next?.samples.findIndex((sample) => sample.diagnostics.length > 0);
    if (index !== undefined && index >= 0) focusSample(index);
  }

  function focusDiagnostic(line: number, column: number) {
    setScriptFocus({ line, column });
  }

  const editor = (
    <VrlCodeEditor
      label={workbench("vrlScript")}
      value={source}
      onChange={setSource}
      readOnly={readOnly}
      diagnostics={fields.data?.compile_diagnostics ?? result?.compile_diagnostics ?? []}
      focus={scriptFocus}
    />
  );
  return (
    <form
      className="grid min-w-0 gap-5"
      noValidate
      onSubmit={form.handleSubmit(async (formData) => {
        if (readOnly || !preview.data?.verified) return;
        setSaveProblem(undefined);
        const parsed = zParsingRuleBody.safeParse({
          ...formData,
          definition,
          samples: formData.samples.map(({ value }) => value),
        });
        if (!parsed.success) {
          for (const field of ["name", "vendor_name", "product_name", "description"] as const) {
            if (parsed.error.issues.some((issue) => issue.path[0] === field)) {
              form.setError(
                field,
                { message: workbench("checkField", { limit: parsingRuleTextLimits[field] }) },
                { shouldFocus: true },
              );
            }
          }
          return;
        }
        try {
          const saved =
            parsingRule && !copyRequested
              ? await updateParsingRule(parsingRule.id, parsed.data, parsingRule.version)
              : await createParsingRule(parsed.data);
          onSave(saved);
        } catch (error) {
          setSaveProblem(error instanceof APIError && error.status === 409 ? "conflict" : "failed");
        }
      })}
    >
      <PageHeader
        title={
          readOnly
            ? (parsingRule?.name ?? t("title"))
            : t(copyRequested ? "copyParsingRule" : parsingRule ? "edit" : "createParsingRule")
        }
        actions={
          readOnly && canWrite ? (
            <>
              <Button type="button" variant="outline" onClick={onCopy}>
                {t("copyParsingRule")}
              </Button>
              {!parsingRule?.builtin && (
                <Button type="button" onClick={onEdit}>
                  {t("edit")}
                </Button>
              )}
            </>
          ) : undefined
        }
        trailingAction={
          <Button type="button" variant="outline" onClick={onClose}>
            <ArrowLeftIcon />
            {workbench("back")}
          </Button>
        }
      />

      <Card>
        <CardContent className="grid gap-5">
          <h2 className="text-base font-semibold">{workbench("basic")}</h2>
          <div className="grid min-w-0 gap-4 md:grid-cols-3">
            {(["name", "vendor_name", "product_name"] as const).map((field) => (
              <Field key={field} data-invalid={!!form.formState.errors[field]}>
                <FieldLabel required htmlFor={`rule-${field}`}>
                  {t(field === "vendor_name" ? "vendor" : field === "product_name" ? "product" : "name")}
                </FieldLabel>
                <Input
                  id={`rule-${field}`}
                  required
                  readOnly={readOnly}
                  autoComplete="off"
                  aria-invalid={!!form.formState.errors[field]}
                  {...form.register(field)}
                />
                <FieldError errors={[form.formState.errors[field]]} />
              </Field>
            ))}
          </div>
          <Field data-invalid={!!form.formState.errors.description}>
            <FieldLabel htmlFor="rule-description">{workbench("description")}</FieldLabel>
            <Textarea
              id="rule-description"
              readOnly={readOnly}
              autoComplete="off"
              aria-invalid={!!form.formState.errors.description}
              {...form.register("description")}
            />
            <FieldError errors={[form.formState.errors.description]} />
          </Field>
        </CardContent>
      </Card>

      <div className="grid min-w-0 items-start gap-5 xl:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
        <Card>
          <CardContent className="grid gap-5">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <h2 className="text-base font-semibold">{workbench("configuration")}</h2>
              <div className="flex items-center gap-2 text-sm">
                <span className="text-muted-foreground">{workbench("parser")}</span>
                <code>VRL</code>
              </div>
            </div>
            <section aria-labelledby="rule-match-heading" className="grid gap-2">
              <details>
                <summary id="rule-match-heading" className="cursor-pointer text-sm font-medium">
                  {workbench("match")}
                  {match?.conditions.length ? ` · ${match.conditions.length}` : ""}
                </summary>
                <div className="mt-3 grid gap-2">
                  {(match?.conditions.length ?? 0) > 1 && (
                    <Select
                      value={match?.mode ?? "all"}
                      disabled={readOnly}
                      onValueChange={(mode) => match && setMatch({ ...match, mode: mode === "any" ? "any" : "all" })}
                    >
                      <SelectTrigger aria-label={workbench("matchMode")}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="all">{workbench("all")}</SelectItem>
                        <SelectItem value="any">{workbench("any")}</SelectItem>
                      </SelectContent>
                    </Select>
                  )}
                  {match?.conditions.map((condition, index) => (
                    <div key={index} className="grid grid-cols-[auto_minmax(0,1fr)_auto] items-start gap-2">
                      <Select
                        value={condition.operator}
                        disabled={readOnly}
                        onValueChange={(operator) =>
                          setMatch({
                            ...match,
                            conditions: match.conditions.map((row, rowIndex) =>
                              rowIndex === index
                                ? {
                                    ...row,
                                    operator:
                                      operator === "regex" || operator === "not_contains" ? operator : "contains",
                                  }
                                : row,
                            ),
                          })
                        }
                      >
                        <SelectTrigger aria-label={workbench("matchOperator")}>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {(["contains", "not_contains", "regex"] as const).map((key) => (
                            <SelectItem key={key} value={key}>
                              {workbench(key)}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                      <Textarea
                        aria-label={workbench("matchValues")}
                        readOnly={readOnly}
                        value={condition.values.join("\n")}
                        aria-describedby={index === matchProblemRow ? "rule-match-error rule-match-syntax" : "rule-match-syntax"}
                        aria-invalid={index === matchProblemRow || undefined}
                        onChange={(event) =>
                          setMatch({
                            ...match,
                            conditions: match.conditions.map((row, rowIndex) =>
                              rowIndex === index ? { ...row, values: event.target.value.split("\n") } : row,
                            ),
                          })
                        }
                      />
                      {!readOnly && (
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-sm"
                          aria-label={workbench("removeCondition")}
                          onClick={() => {
                            const conditions = match.conditions.filter((_, rowIndex) => rowIndex !== index);
                            setMatch(conditions.length ? { ...match, conditions } : null);
                          }}
                        >
                          <Trash2Icon />
                        </Button>
                      )}
                    </div>
                  ))}
                  {!!match?.conditions.length && (
                    <p id="rule-match-syntax" className="text-xs text-muted-foreground">
                      {workbench("matchSyntax")}
                    </p>
                  )}
                  {!readOnly && (
                    <div className="flex flex-wrap items-center gap-2">
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={(match?.conditions.length ?? 0) >= 20}
                        onClick={() =>
                          setMatch({
                            mode: match?.mode ?? "all",
                            conditions: [...(match?.conditions ?? []), { operator: "contains", values: [""] }],
                          })
                        }
                      >
                        <PlusIcon />
                        {workbench("addCondition")}
                      </Button>
                      {!!match?.conditions.length && (
                        <Button
                          type="button"
                          size="sm"
                          variant="outline"
                          disabled={!selectedSample.trim() || trial.isPending}
                          onClick={() =>
                            void trial.run(matchKey, (signal) =>
                              previewParsingRule(matchInput, signal),
                            )
                          }
                        >
                          {workbench("testMatch")}
                        </Button>
                      )}
                      {matchResult && !matchDiagnostic && (
                        <span className="text-sm text-muted-foreground" role="status">
                          {workbench(matchResult.skipped ? "skipped" : "matched")}
                        </span>
                      )}
                    </div>
                  )}
                  {trial.data?.invalid_field && (
                    <FieldError id="rule-match-error">{workbench("checkMatchCondition")}</FieldError>
                  )}
                  {matchDiagnostic && (
                    <FieldError>
                      {"actual" in matchDiagnostic && matchDiagnostic.actual != null && matchDiagnostic.limit != null
                        ? previewText("sampleTooLarge", { actual: matchDiagnostic.actual, limit: matchDiagnostic.limit })
                        : shared("operationFailed")}
                    </FieldError>
                  )}
                  {trial.isError && <FieldError>{shared("operationFailed")}</FieldError>}
                </div>
              </details>
            </section>
            <section aria-labelledby="rule-samples-heading" className="grid gap-3">
              <h2 id="rule-samples-heading" className="text-base font-semibold">
                {t("samples")}
              </h2>
              <div className="max-h-[27rem] overflow-y-auto p-0.5">
                <SamplePage items={entries.fields} selected={selected} onSelect={setSelected}>
                  {(field, index) => {
                    const issue = sampleIssues?.[index];
                    const error =
                      issue &&
                      "code" in issue &&
                      issue.code === "message_too_large" &&
                      issue.actual !== undefined &&
                      issue.limit !== undefined
                        ? previewText("sampleTooLarge", { actual: issue.actual, limit: issue.limit })
                        : undefined;
                    return (
                      <Field
                        key={field.id}
                        data-active={index === selected}
                        data-invalid={!!issue}
                        className="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-2"
                      >
                        <Textarea
                          className="font-mono data-active:border-primary"
                          variant="three-lines"
                          data-active={index === selected}
                          onFocus={() => setSelected(index)}
                          readOnly={readOnly}
                          aria-label={t("sampleNumber", { number: index + 1 })}
                          placeholder={wizard("samplePlaceholder")}
                          aria-invalid={!!issue}
                          aria-describedby={error ? `rule-sample-error-${index}` : undefined}
                          autoComplete="off"
                          spellCheck={false}
                          {...form.register(`samples.${index}.value`)}
                        />
                        {!readOnly && entries.fields.length > 1 && (
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            aria-label={wizard("removeSample", { number: index + 1 })}
                            onClick={() => {
                              entries.remove(index);
                              const next = selected > index ? selected - 1 : selected;
                              focusSample(Math.min(next, entries.fields.length - 2));
                            }}
                          >
                            <Trash2Icon />
                          </Button>
                        )}
                        {error && (
                          <FieldError id={`rule-sample-error-${index}`} className="col-span-full">
                            {error}
                          </FieldError>
                        )}
                      </Field>
                    );
                  }}
                </SamplePage>
              </div>
              {!readOnly && (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  className="justify-self-start"
                  disabled={entries.fields.length >= maxParsingRuleSamples}
                  onClick={() => {
                    entries.append({ value: "" }, { shouldFocus: false });
                    focusSample(entries.fields.length);
                  }}
                >
                  <PlusIcon />
                  {wizard("addSample")}
                </Button>
              )}
            </section>
            {readOnly ? (
              <Collapsible className="grid gap-2">
                <CollapsibleTrigger asChild>
                  <Button type="button" variant="outline" className="justify-self-start">
                    {workbench("vrlScript")}
                  </Button>
                </CollapsibleTrigger>
                <CollapsibleContent>{editor}</CollapsibleContent>
              </Collapsible>
            ) : (
              <Field>
                <FieldLabel htmlFor="rule-vrl">{workbench("vrlScript")}</FieldLabel>
                {editor}
              </Field>
            )}
          </CardContent>
        </Card>
        <Card role="region" aria-labelledby="rule-fields-heading" aria-busy={fields.isPending}>
          <CardContent className="grid min-w-0 gap-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 id="rule-fields-heading" className="text-base font-semibold">
                {workbench("parsedFields")}
              </h2>
              {!readOnly && (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={!canParse || fields.isPending || !!fields.data || saving}
                  onClick={() => void parseSamples()}
                >
                  {wizard("parseSampleLogs")}
                </Button>
              )}
            </div>
            {!parsedResult && !fields.isPending && (
              <p className="text-sm text-muted-foreground">{workbench("fieldsEmpty")}</p>
            )}
            {!readOnly && (
              <Button
                type="button"
                size="sm"
                variant="ghost"
                className="justify-self-start"
                onClick={() => setAdditional([...additional, { name: "", value: { type: "string", value: "" } }])}
              >
                <PlusIcon />
                {workbench("addField")}
              </Button>
            )}
            {fields.isError && (
              <Alert variant="destructive">
                <AlertDescription>{shared("operationFailed")}</AlertDescription>
              </Alert>
            )}
            {fields.isStale && (
              <p role="status" className="text-sm text-muted-foreground">
                {workbench("stale")}
              </p>
            )}
            {fields.data?.invalid_field && (
              <code role="alert" className="text-sm text-destructive">
                {fields.data.invalid_field}
              </code>
            )}
            {fields.data?.samples[selected]?.skipped && (
              <p role="status" className="text-sm text-muted-foreground">
                {workbench("skipped")}
              </p>
            )}
            {fields.data &&
              (fields.data.compile_diagnostics.length > 0 || !!fields.data.samples[selected]?.diagnostics.length) && (
                <RuleSamplePreview result={fields.data} index={selected} onDiagnostic={focusDiagnostic} />
              )}
            {candidates.length > 1 && (
              <Select value={String(candidate?.index)} onValueChange={(index) => setCandidateIndex(Number(index))}>
                <SelectTrigger aria-label={workbench("candidate")}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {candidates.map((entry) => (
                    <SelectItem key={entry.index} value={String(entry.index)}>
                      {workbench("candidateNumber", { number: entry.index + 1 })}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
            {(visibleSources.size > 0 || additional.length > 0) && (
              <div className="max-h-[28rem] min-w-0 overflow-auto rounded-lg border">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{workbench("sourceField")}</TableHead>
                      <TableHead>{workbench("sourceValue")}</TableHead>
                      <TableHead>{workbench("valueType")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {Array.from(visibleSources.values())
                      .filter(
                        (value) =>
                          !additional.some(
                            (row) => value.path === `/${row.name.replaceAll("~", "~0").replaceAll("/", "~1")}`,
                          ),
                      )
                      .map((item) => (
                        <TableRow key={item.path}>
                          <TableCell>
                            <code>{item.path}</code>
                          </TableCell>
                          <TableCell className="max-w-48 truncate" title={currentValues.get(item.path)?.display}>
                            {currentValues.has(item.path) ? item.display || '""' : "—"}
                          </TableCell>
                          <TableCell>
                            <ValueTypeBadge kind={item.value_type} />
                          </TableCell>
                        </TableRow>
                      ))}
                    {additional.map((item, index) => (
                      <TableRow key={index}>
                        <TableCell>
                          <Input
                            aria-label={workbench("additionalField")}
                            value={item.name}
                            readOnly={readOnly}
                            onChange={(event) =>
                              setAdditional(
                                additional.map((row, i) => (i === index ? { ...row, name: event.target.value } : row)),
                              )
                            }
                          />
                        </TableCell>
                        <TableCell>
                          <LiteralEditor
                            value={item.value}
                            readOnly={readOnly}
                            onChange={(value) => {
                              if (value && value.type !== "received_at")
                                setAdditional(additional.map((row, i) => (i === index ? { ...row, value } : row)));
                            }}
                          />
                        </TableCell>
                        <TableCell className="space-y-1">
                          <ValueTypeBadge kind={item.value.type} />
                          {!readOnly && (
                            <Button
                              type="button"
                              size="icon-sm"
                              variant="ghost"
                              aria-label={workbench("removeField")}
                              onClick={() => setAdditional(additional.filter((_, i) => i !== index))}
                            >
                              <Trash2Icon />
                            </Button>
                          )}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            )}
          </CardContent>
        </Card>
      </div>
      <Card>
        <CardContent className="grid min-w-0 gap-5">
          <RuleMapping
            mappings={mappings}
            onChange={setMappings}
            readOnly={readOnly}
            sources={sources}
            sourceOptions={Array.from(visibleSources.values())}
            candidateClass={candidate?.class_uid}
            problem={mappingIssue}
          />
          <section
            className="grid min-w-0 gap-3 border-t pt-4"
            aria-labelledby="rule-preview-heading"
            aria-busy={preview.isPending || stored.isFetching}
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 id="rule-preview-heading" className="text-base font-semibold">
                {t("preview")}
              </h2>
              {!readOnly && (
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => void previewEvents()}
                  disabled={!canParse || !mappings.length || preview.isPending || !!preview.data}
                >
                  {workbench("previewEvents")}
                </Button>
              )}
            </div>
            {(preview.isError || stored.isError) && (
              <Alert variant="destructive">
                <AlertDescription>{shared("operationFailed")}</AlertDescription>
              </Alert>
            )}
            {result?.invalid_field && (
              <code role="alert" className="text-sm text-destructive">
                {result.invalid_field}
              </code>
            )}
            {result?.samples[selected]?.skipped && (
              <p role="status" className="text-sm text-muted-foreground">
                {workbench("skipped")}
              </p>
            )}
            <RuleSamplePreview
              result={result}
              index={selected}
              showCoverage
              onDiagnostic={readOnly ? undefined : focusDiagnostic}
            />
          </section>
        </CardContent>
      </Card>
      {saveProblem && (
        <Alert variant="destructive">
          <AlertDescription>
            {saveProblem === "conflict" ? workbench("conflict") : shared("operationFailed")}
          </AlertDescription>
        </Alert>
      )}
      {!readOnly && (
        <Button type="submit" className="justify-self-end" disabled={!result?.verified || saving}>
          {t("save")}
        </Button>
      )}
    </form>
  );
}
