"use client";

import { useCallback, useLayoutEffect, useMemo, useRef, useState } from "react";

import dynamic from "next/dynamic";

import { ArrowLeftIcon, PlusIcon, Trash2Icon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useFieldArray, useForm, useWatch } from "react-hook-form";

import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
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
import { SearchField } from "../components/search-field";
import { useParsingRuleRequest } from "./use-parsing-rule-request";
import { RuleSamplePreview } from "./rule-sample-preview";
import { LiteralEditor, RuleMapping } from "./rule-mapping";

const VrlCodeEditor = dynamic(() => import("../components/vrl-code-editor").then((module) => module.VrlCodeEditor), {
  ssr: false,
});

function SampleSelect({
  entries,
  selected,
  onSelect,
}: {
  entries: { id: string }[];
  selected: number;
  onSelect: (index: number) => void;
}) {
  const t = useTranslations("ParsingRules");
  const workbench = useTranslations("RuleWorkbench");
  if (entries.length < 2) return null;

  return (
    <Select value={String(selected)} onValueChange={(value) => onSelect(Number(value))}>
      <SelectTrigger size="sm" aria-label={workbench("selectSample")}>
        <SelectValue />
      </SelectTrigger>
      <SelectContent position="popper">
        {entries.map((entry, index) => (
          <SelectItem key={entry.id} value={String(index)}>
            {t("sampleNumber", { number: index + 1 })}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

export function ParsingRuleEditor({
  parsingRule,
  copyRequested,
  onClose,
  onSave,
}: {
  parsingRule?: ApiParsingRuleDetail;
  copyRequested: boolean;
  onClose: () => void;
  onSave: (saved: ApiParsingRuleDetail) => void;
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
  const sampleValues = useWatch({ control: form.control, name: "samples" });
  const [name, vendorName, productName] = useWatch({
    control: form.control,
    name: ["name", "vendor_name", "product_name"],
  });
  const [source, setSource] = useState(parsingRule?.definition.parser.source ?? "");
  const [mappings, setMappings] = useState<RuleDefinition["output_mappings"]>(
    parsingRule?.definition.output_mappings ?? [],
  );
  const [additional, setAdditional] = useState<RuleDefinition["additional_fields"]>(
    parsingRule?.definition.additional_fields ?? [],
  );
  const [scriptFocus, setScriptFocus] = useState<{ line: number; column: number }>();
  const [candidateIndex, setCandidateIndex] = useState(0);
  const [selected, setSelected] = useState(0);
  const [fieldQuery, setFieldQuery] = useState("");
  const shouldFocusNewField = useRef(false);
  const focusNewField = useCallback((element: HTMLInputElement | null) => {
    if (!element || !shouldFocusNewField.current) return;
    shouldFocusNewField.current = false;
    element.focus();
  }, []);
  const [sampleFocus, setSampleFocus] = useState<{ index: number }>();
  const { setFocus } = form;
  const [saveProblem, setSaveProblem] = useState<"conflict" | "failed">();
  const samples = useMemo(() => sampleValues.map(({ value }) => value), [sampleValues]);
  const parser = useMemo<RuleDefinition["parser"]>(() => ({ type: "vrl", source }), [source]);
  const contractVersion = parsingRule?.definition.event_contract_version ?? "v1";
  const definition = useMemo<RuleDefinition>(() => ({
    parser,
    event_contract_version: contractVersion,
    additional_fields: additional,
    output_mappings: mappings.map((mapping) => ({
      ...mapping,
      fields: mapping.fields
        .filter((entry) => entry.source_path || entry.default)
        .map((entry) => ({ ...entry, source_path: entry.source_path || undefined })),
    })),
  }), [parser, contractVersion, additional, mappings]);
  const previewInput = useMemo<RulePreviewInput>(() => ({
    phase: "events",
    name: name.trim(),
    vendor_name: vendorName.trim(),
    product_name: productName.trim(),
    definition,
    samples,
  }), [name, vendorName, productName, definition, samples]);
  const fieldsInput = useMemo<RulePreviewInput>(() => ({
    phase: "fields",
    parser,
    additional_fields: additional,
    samples,
  }), [parser, additional, samples]);
  // Selection and field search can rerender without serializing up to 50 sample bodies.
  const fieldsKey = useMemo(() => JSON.stringify(fieldsInput), [fieldsInput]);
  const fields = useParsingRuleRequest<RulePreview>(fieldsKey);
  const snapshot = useMemo(() => JSON.stringify(previewInput), [previewInput]);
  const preview = useParsingRuleRequest<RulePreview>(snapshot);
  const result = preview.data;
  const eventSample = result?.samples[selected];
  const diagnostic = eventSample?.diagnostics.find((entry) => "issue" in entry);
  const mappingError = result?.invalid_field?.match(/^definition\.output_mappings\.(\d+)(?:\.fields\.(\d+))?/);
  const invalidMapping = mappingError && definition.output_mappings[Number(mappingError[1])];
  const mappingIssue = invalidMapping
    ? { classUid: invalidMapping.class_uid, path: invalidMapping.fields[Number(mappingError?.[2])]?.target_path }
    : diagnostic && "issue" in diagnostic
      ? { classUid: eventSample?.candidates.find(({ index }) => index === diagnostic.index)?.class_uid ??
        (mappings.length === 1 ? mappings[0]?.class_uid : undefined), path: diagnostic.issue.field }
      : undefined;
  const parsedResult = fields.data;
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
  const additionalPaths = new Set(additional.map(({ name }) => `/${name.replaceAll("~", "~0").replaceAll("/", "~1")}`));
  const query = fieldQuery.trim().toLowerCase();
  const parsedFields = [...visibleSources.values()].filter(({ path }) => !additionalPaths.has(path));
  const filteredFields = parsedFields.filter(({ path }) => path.toLowerCase().includes(query));
  const showPreview = mappings.length > 0;
  const hasSamples = samples.length > 0 && samples.every((value) => value.trim());
  const canParse = !!source.trim() && hasSamples;
  const saving = form.formState.isSubmitting;
  const sampleIssue = (fields.data ?? result)?.samples[selected]?.diagnostics.find((issue) => "code" in issue);
  const sampleError = sampleIssue && "code" in sampleIssue && sampleIssue.code === "message_too_large" &&
    sampleIssue.actual != null && sampleIssue.limit != null
    ? previewText("sampleTooLarge", { actual: sampleIssue.actual, limit: sampleIssue.limit })
    : undefined;
  const sampleName = t("sampleNumber", { number: selected + 1 });

  useLayoutEffect(() => {
    if (sampleFocus) {
      // The selected sample must mount before React Hook Form can focus it.
      setFocus(`samples.${sampleFocus.index}.value`);
    }
  }, [sampleFocus, setFocus]);

  function selectSample(index: number) {
    setSelected(index);
    setCandidateIndex(0);
  }

  function focusSample(index: number) {
    selectSample(index);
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
    const index = next?.samples.findIndex((sample) => sample.diagnostics.length > 0) ?? -1;
    if (index < 0 || !next) return;
    if (next.samples[index]?.diagnostics.some((issue) => "code" in issue)) focusSample(index);
    else selectSample(index);
  }

  function focusDiagnostic(line: number, column: number) {
    setScriptFocus({ line, column });
  }

  return (
    <form
      className="grid min-w-0 gap-5"
      noValidate
      onSubmit={form.handleSubmit(async (formData) => {
        if (!preview.data?.verified) return;
        setSaveProblem(undefined);
        const parsed = zParsingRuleBody.safeParse({
          ...formData,
          definition,
          samples: formData.samples.map(({ value }) => value),
        });
        if (!parsed.success) {
          const invalidFields = (["name", "vendor_name", "product_name", "description"] as const)
            .filter((field) => parsed.error.issues.some((issue) => issue.path[0] === field));
          for (const field of invalidFields) {
            form.setError(
              field,
              { message: workbench("checkField", { limit: parsingRuleTextLimits[field] }) },
              { shouldFocus: field === invalidFields[0] },
            );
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
        title={t(copyRequested ? "copyParsingRule" : parsingRule ? "edit" : "createParsingRule")}
        trailingAction={
          <Button type="button" variant="outline" onClick={onClose}>
            <ArrowLeftIcon />
            {workbench("back")}
          </Button>
        }
      />

      <Card role="region" aria-labelledby="rule-basic-heading">
        <CardContent className="@container grid gap-4">
          <h2 id="rule-basic-heading" className="text-base font-semibold">{workbench("basic")}</h2>
          <div className="grid min-w-0 gap-4 @min-[25rem]:grid-cols-2 @min-[34rem]:grid-cols-3">
            {(["name", "vendor_name", "product_name"] as const).map((field) => (
              <Field
                key={field}
                data-invalid={!!form.formState.errors[field]}
                className={field === "name" ? "@min-[25rem]:col-span-full @min-[34rem]:col-span-1" : undefined}
              >
                <FieldLabel required htmlFor={`rule-${field}`}>
                  {t(field === "vendor_name" ? "vendor" : field === "product_name" ? "product" : "name")}
                </FieldLabel>
                <Input
                  id={`rule-${field}`}
                  required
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
              autoComplete="off"
              aria-invalid={!!form.formState.errors.description}
              {...form.register("description")}
            />
            <FieldError errors={[form.formState.errors.description]} />
          </Field>
        </CardContent>
      </Card>

      <Card role="region" aria-labelledby="rule-parsing-heading">
        <CardContent className="@container grid min-w-0 gap-5">
          <h2 id="rule-parsing-heading" className="text-base font-semibold">
            {workbench("eventParsing")}
          </h2>
          <div className="grid min-w-0 gap-4 [--rule-input-height:clamp(12rem,27dvh,23rem)] @min-[44rem]:grid-cols-2">
            <section aria-labelledby="rule-samples-heading" className="grid min-w-0 content-start gap-2">
              <div className="flex min-h-8 flex-wrap items-center justify-between gap-x-2 gap-y-1">
                <h3 id="rule-samples-heading" className="text-sm font-medium">
                  {t("samples")}
                </h3>
                <div className="flex flex-wrap items-center gap-1">
                  <SampleSelect entries={entries.fields} selected={selected} onSelect={selectSample} />
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    disabled={entries.fields.length >= maxParsingRuleSamples}
                    onClick={() => {
                      entries.append({ value: "" }, { shouldFocus: false });
                      focusSample(entries.fields.length);
                    }}
                  >
                    <PlusIcon />
                    {wizard("addSample")}
                  </Button>
                  {entries.fields.length > 1 && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      aria-label={wizard("removeSample", { number: selected + 1 })}
                      onClick={() => {
                        entries.remove(selected);
                        focusSample(Math.min(selected, entries.fields.length - 2));
                      }}
                    >
                      <Trash2Icon />
                    </Button>
                  )}
                </div>
              </div>
              <div id="rule-sample-inputs" className="h-(--rule-input-height)">
                <Textarea
                  key={entries.fields[selected]?.id}
                  className="field-sizing-fixed size-full resize-none overflow-auto font-mono text-xs/5 md:text-xs/5"
                  aria-label={sampleName}
                  placeholder={wizard("samplePlaceholder")}
                  aria-invalid={!!sampleIssue}
                  aria-describedby={sampleError ? "rule-sample-error" : undefined}
                  autoComplete="off"
                  spellCheck={false}
                  {...form.register(`samples.${selected}.value`)}
                />
              </div>
              {sampleError && <FieldError id="rule-sample-error">{sampleError}</FieldError>}
            </section>
            <VrlCodeEditor
              label={workbench("vrlScript")}
              readOnly={false}
              value={source}
              onChange={setSource}
              diagnostics={fields.data?.compile_diagnostics ?? result?.compile_diagnostics ?? []}
              focus={scriptFocus}
              className="h-(--rule-input-height)"
            />
          </div>
          <section
            className="grid min-w-0 gap-3 border-t pt-4"
            aria-labelledby="rule-fields-heading"
            aria-busy={fields.isPending}
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h3 id="rule-fields-heading" className="text-sm font-medium">
                {workbench("parsedFields")}
              </h3>
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  onClick={() => {
                    shouldFocusNewField.current = true;
                    setFieldQuery("");
                    setAdditional([...additional, { name: "", value: { type: "string", value: "" } }]);
                  }}
                >
                  <PlusIcon />
                  {workbench("addField")}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  disabled={!canParse || fields.isPending || !!fields.data || saving}
                  onClick={() => void parseSamples()}
                >
                  {fields.isPending && <Spinner aria-hidden="true" />}
                  {wizard("parseSampleLogs")}
                </Button>
              </div>
            </div>
            {!parsedResult && !fields.isPending && !fields.isError && !fields.isStale && (
              <p className="text-sm text-muted-foreground">{workbench("fieldsEmpty")}</p>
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
            {fields.data &&
              (fields.data.compile_diagnostics.length > 0 || !!fields.data.samples[selected]?.diagnostics.length) && (
                <RuleSamplePreview result={fields.data} index={selected} onDiagnostic={focusDiagnostic} />
              )}
            {parsedResult && sourceOptions.size > 0 && (
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <SearchField value={fieldQuery} onChange={setFieldQuery} placeholder={workbench("searchSource")} />
                <SampleSelect entries={entries.fields} selected={selected} onSelect={selectSample} />
                {candidates.length > 1 && (
                  <Select value={String(candidate?.index)} onValueChange={(index) => setCandidateIndex(Number(index))}>
                    <SelectTrigger size="sm" aria-label={workbench("candidate")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent position="popper">
                      {candidates.map((entry) => (
                        <SelectItem key={entry.index} value={String(entry.index)}>
                          {workbench("candidateNumber", { number: entry.index + 1 })}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}
              </div>
            )}
            {query && parsedFields.length > 0 && filteredFields.length === 0 && (
              <p role="status" className="text-sm text-muted-foreground">{workbench("noSourceResults")}</p>
            )}
            {filteredFields.length > 0 && (
              <div className="max-h-[28rem] min-w-0 overflow-auto rounded-lg border [&>[data-slot=table-container]]:overflow-visible">
                <Table className="min-w-72 table-fixed">
                  <TableHeader className="sticky top-0 z-10 bg-card">
                    <TableRow>
                      <TableHead className="w-2/5">{workbench("sourceField")}</TableHead>
                      <TableHead className="w-2/5">{workbench("sourceValue")}</TableHead>
                      <TableHead className="whitespace-normal">{workbench("valueType")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filteredFields.map((item) => {
                      const value = currentValues.get(item.path);
                      return (
                        <TableRow key={item.path}>
                          <TableCell className="whitespace-normal">
                            <code className="break-all">{item.path}</code>
                          </TableCell>
                          <TableCell className="truncate" title={value?.display}>
                            {value ? value.display || '""' : "—"}
                          </TableCell>
                          <TableCell>{value ? <ValueTypeBadge kind={value.value_type} /> : "—"}</TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              </div>
            )}
            {additional.length > 0 && (
              <fieldset className="min-w-0 space-y-2 border-t pt-3">
                <legend className="pr-2 text-sm font-medium">{workbench("additionalField")}</legend>
                {additional.map((item, index) => (
                  <div key={index} className="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-2 @min-[34rem]:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto]">
                    <Input
                      ref={index === additional.length - 1 ? focusNewField : undefined}
                      aria-label={workbench("additionalField")}
                      placeholder={workbench("sourceField")}
                      value={item.name}
                      onChange={(event) => setAdditional(
                        additional.map((row, rowIndex) => rowIndex === index ? { ...row, name: event.target.value } : row),
                      )}
                    />
                    <div className="col-start-1 row-start-2 @min-[34rem]:col-start-2 @min-[34rem]:row-start-1">
                      <LiteralEditor
                        value={item.value}
                        readOnly={false}
                        onChange={(value) => {
                          if (value && value.type !== "received_at")
                            setAdditional(additional.map((row, rowIndex) => rowIndex === index ? { ...row, value } : row));
                        }}
                      />
                    </div>
                    <Button
                      type="button"
                      size="icon-sm"
                      variant="ghost"
                      className="col-start-2 row-start-1 @min-[34rem]:col-start-3"
                      aria-label={workbench("removeField")}
                      onClick={() => setAdditional(additional.filter((_, rowIndex) => rowIndex !== index))}
                    >
                      <Trash2Icon />
                    </Button>
                  </div>
                ))}
              </fieldset>
            )}
          </section>
        </CardContent>
      </Card>
      <Card>
        <CardContent className="grid min-w-0 gap-5">
          <RuleMapping
            mappings={mappings}
            onChange={setMappings}
            sources={sources}
            sourceOptions={Array.from(visibleSources.values())}
            candidateClass={candidate?.class_uid}
            problem={mappingIssue}
          />
          {showPreview && (
            <section
              className="grid min-w-0 gap-3 border-t pt-4"
              aria-labelledby="rule-preview-heading"
              aria-busy={preview.isPending}
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 id="rule-preview-heading" className="text-sm font-medium">
                  {t("preview")}
                </h3>
                <div className="flex flex-wrap items-center gap-2">
                  {result && <SampleSelect entries={entries.fields} selected={selected} onSelect={selectSample} />}
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => void previewEvents()}
                    disabled={!canParse || preview.isPending || !!preview.data || saving}
                  >
                    {preview.isPending && <Spinner aria-hidden="true" />}
                    {workbench("previewEvents")}
                  </Button>
                </div>
              </div>
              {preview.isError && (
                <Alert variant="destructive">
                  <AlertDescription>{shared("operationFailed")}</AlertDescription>
                </Alert>
              )}
              {result?.invalid_field && !invalidMapping && (
                <Alert variant="destructive"><AlertDescription>{workbench("mappingIssue")}</AlertDescription></Alert>
              )}
              {preview.isStale && <p role="status" className="text-sm text-muted-foreground">{workbench("previewStale")}</p>}
              {result && <RuleSamplePreview
                result={result}
                index={selected}
                showCoverage
                onDiagnostic={focusDiagnostic}
              />}
            </section>
          )}
        </CardContent>
      </Card>
      {saveProblem && (
        <Alert variant="destructive">
          <AlertDescription>
            {saveProblem === "conflict" ? workbench("conflict") : shared("operationFailed")}
          </AlertDescription>
        </Alert>
      )}
      <Button type="submit" className="justify-self-end" disabled={!result?.verified || saving}>
        {t("save")}
      </Button>
    </form>
  );
}
