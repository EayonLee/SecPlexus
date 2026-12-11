"use client";

import { useState } from "react";

import dynamic from "next/dynamic";

import { useQuery } from "@tanstack/react-query";
import { ArrowLeftIcon, ChevronDownIcon } from "lucide-react";
import { useFormatter, useLocale, useTranslations } from "next-intl";

import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { CodeBlock, CodeBlockActions, CodeBlockContent, CodeBlockCopyButton } from "@/components/ui/code-block";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { listEventClasses } from "@/spx/api/ingest/event-schema";
import type { ApiParsingRuleDetail } from "@/spx/api/ingest/schemas";

import { PageHeader } from "../components/page-header";
import { RuleMapping } from "./rule-mapping";
import { RuleSamplePreview } from "./rule-sample-preview";
import { useStoredRulePreview } from "./use-parsing-rule-request";

const VrlCodeEditor = dynamic(() => import("../components/vrl-code-editor").then((module) => module.VrlCodeEditor), {
  ssr: false,
  loading: () => <Skeleton className="h-64 w-full" />,
});

export function ParsingRuleDetail({
  rule,
  canWrite,
  onClose,
  onCopy,
  onEdit,
}: {
  rule: ApiParsingRuleDetail;
  canWrite: boolean;
  onClose: () => void;
  onCopy: () => void;
  onEdit: () => void;
}) {
  const t = useTranslations("ParsingRules");
  const workbench = useTranslations("RuleWorkbench");
  const detail = useTranslations("RuleDetail");
  const ingest = useTranslations("Ingest");
  const common = useTranslations("Common");
  const format = useFormatter();
  const locale = useLocale() === "zh-CN" ? "zh-CN" : "en";
  const [selection, setSelection] = useState({ sample: 0, candidate: 0 });
  const preview = useStoredRulePreview(rule);
  const classes = useQuery({
    queryKey: ["ingest", "event-schema"],
    queryFn: ({ signal }) => listEventClasses(signal),
  });
  const names = new Map(classes.data?.classes.map((entry) => [entry.class_uid, entry.name[locale]]));
  const sample = preview.data?.samples[selection.sample];
  const candidate = sample?.candidates.find(({ index }) => index === selection.candidate) ?? sample?.candidates[0];
  const raw = rule.samples[selection.sample];
  const mappings = rule.definition.output_mappings;
  const metadata = [
    { label: t("vendor"), value: rule.vendor_name },
    { label: t("product"), value: rule.product_name },
    { label: ingest("protocol"), value: rule.input_protocol ? ingest(rule.input_protocol) : detail("anyProtocol") },
    { label: detail("version"), value: format.number(rule.version, { useGrouping: false }) },
    {
      label: detail("updated"),
      value: format.dateTime(new Date(rule.updated_at), { dateStyle: "medium", timeStyle: "short" }),
    },
  ];

  return (
    <div className="grid min-w-0 gap-5">
      <PageHeader
        title={rule.name}
        actions={
          canWrite && (
            <>
              <Button type="button" variant={rule.builtin ? "default" : "outline"} onClick={onCopy}>
                {t("copyParsingRule")}
              </Button>
              {!rule.builtin && (
                <Button type="button" onClick={onEdit}>
                  {t("edit")}
                </Button>
              )}
            </>
          )
        }
        trailingAction={
          <Button type="button" variant="outline" onClick={onClose}>
            <ArrowLeftIcon />
            {workbench("back")}
          </Button>
        }
      />

      <Card className="min-w-0">
        <CardContent className="grid gap-4">
          <div className="flex flex-wrap items-center gap-3">
            <Badge variant="secondary">{rule.builtin ? t("builtin") : t("custom")}</Badge>
            {rule.description && (
              <p className="text-muted-foreground max-w-prose text-sm break-words">{rule.description}</p>
            )}
          </div>
          <dl className="grid grid-cols-2 gap-x-5 gap-y-3 border-t pt-4 text-sm md:grid-cols-3 xl:grid-cols-6">
            {metadata.map(({ label, value }) => (
              <div key={label} className="min-w-0">
                <dt className="text-muted-foreground text-xs">{label}</dt>
                <dd className="mt-1 font-medium break-words">{value}</dd>
              </div>
            ))}
          </dl>
        </CardContent>
      </Card>

      <Card className="min-w-0">
        <CardContent className="grid min-w-0 gap-5">
          <Collapsible className="grid min-w-0 gap-3 border-b pb-4">
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <Select
                value={String(selection.sample)}
                onValueChange={(value) => setSelection({ sample: Number(value), candidate: 0 })}
              >
                <SelectTrigger className="w-full min-w-0 sm:w-72" aria-label={t("samples")}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent position="popper">
                  {rule.samples.map((_, index) => {
                    const types = new Set(
                      preview.data?.samples[index]?.candidates.flatMap(({ class_uid }) =>
                        class_uid == null ? [] : [names.get(class_uid) ?? String(class_uid)],
                      ),
                    );
                    const label = t("sampleNumber", { number: index + 1 });
                    return (
                      // biome-ignore lint/suspicious/noArrayIndexKey: The sample order is fixed for this saved rule version.
                      <SelectItem key={index} value={String(index)}>
                        {types.size
                          ? detail("sampleWithTypes", { label, names: format.list([...types]) })
                          : label}
                      </SelectItem>
                    );
                  })}
                </SelectContent>
              </Select>
              {sample && sample.candidates.length > 1 && (
                <Select
                  value={String(candidate?.index)}
                  onValueChange={(value) => setSelection({ ...selection, candidate: Number(value) })}
                >
                  <SelectTrigger aria-label={workbench("candidate")}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent position="popper">
                    {sample.candidates.map(({ index, class_uid }) => (
                      <SelectItem key={`sample-${index + 1}`} value={String(index)}>
                        {workbench("candidateNumber", { number: index + 1 })}
                        {class_uid != null && ` · ${names.get(class_uid) ?? class_uid}`}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              )}
              <CollapsibleTrigger asChild>
                <Button type="button" variant="ghost" className="group">
                  {detail("sampleRaw")}
                  <ChevronDownIcon className="group-data-[state=open]:rotate-180" />
                </Button>
              </CollapsibleTrigger>
            </div>
            <CollapsibleContent className="min-w-0">
              <CodeBlock size="sm">
                <CodeBlockActions>
                  <CodeBlockCopyButton value={raw} />
                </CodeBlockActions>
                <CodeBlockContent wrap className="max-h-72">
                  {raw}
                </CodeBlockContent>
              </CodeBlock>
            </CollapsibleContent>
          </Collapsible>

          <RuleMapping
            key={`${selection.sample}:${selection.candidate}`}
            mappings={mappings}
            readOnly
            sources={candidate?.fields ?? []}
            sourceOptions={[]}
            candidateClass={candidate?.class_uid}
            sampleReady={!!sample}
          />

          <section
            className="grid min-w-0 gap-3 border-t pt-4"
            aria-labelledby="rule-preview-heading"
            aria-busy={preview.isPending}
          >
            <h2 id="rule-preview-heading" className="text-base font-semibold">
              {t("preview")}
            </h2>
            {preview.isPending && <Skeleton className="h-24 w-full" />}
            {preview.isError && (
              <Alert variant="destructive">
                <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
                  {detail("previewError")}
                  <Button type="button" variant="outline" size="sm" onClick={() => void preview.refetch()}>
                    {common("retry")}
                  </Button>
                </AlertDescription>
              </Alert>
            )}
            {preview.data && !preview.isError && (
              <>
                <RuleSamplePreview
                  result={preview.data}
                  index={selection.sample}
                  detailView={{ candidateIndex: candidate?.index }}
                  showCoverage
                />
              </>
            )}

            {!!candidate?.fields.length && (
              <details className="min-w-0 text-sm">
                <summary className="cursor-pointer font-medium">{workbench("parsedFields")}</summary>
                <Table className="mt-2">
                  <TableHeader>
                    <TableRow>
                      <TableHead>{workbench("sourceField")}</TableHead>
                      <TableHead>{workbench("sourceValue")}</TableHead>
                      <TableHead>{workbench("valueType")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {candidate.fields.map((field) => (
                      <TableRow key={field.path}>
                        <TableCell className="max-w-60 font-mono text-xs break-all whitespace-normal">
                          {field.path}
                        </TableCell>
                        <TableCell className="max-w-96 font-mono text-xs break-all whitespace-pre-wrap">
                          {field.display || '""'}
                        </TableCell>
                        <TableCell className="text-muted-foreground">{field.value_type}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </details>
            )}
          </section>
        </CardContent>
      </Card>

      <Card className="min-w-0">
        <CardContent className="grid min-w-0 gap-4">
          <h2 className="text-base font-semibold">{workbench("eventParsing")}</h2>
          {rule.definition.additional_fields.length > 0 && (
            <dl className="grid gap-2 text-sm">
              <dt className="font-medium">{workbench("additionalField")}</dt>
              <dd className="grid gap-1 font-mono text-xs">
                {rule.definition.additional_fields.map(({ name, value }) => (
                  <div key={name} className="flex flex-wrap gap-x-2 break-all">
                    <code>{name}</code>
                    <code>{value.type === "string" ? JSON.stringify(value.value) : String(value.value)}</code>
                  </div>
                ))}
              </dd>
            </dl>
          )}
          <Collapsible className="grid min-w-0 gap-2 border-t pt-3">
            <CollapsibleTrigger asChild>
              <Button type="button" variant="ghost" className="group justify-self-start">
                {workbench("vrlScript")}
                <ChevronDownIcon className="group-data-[state=open]:rotate-180" />
              </Button>
            </CollapsibleTrigger>
            <CollapsibleContent className="min-w-0">
              <VrlCodeEditor
                value={rule.definition.parser.source}
                label={workbench("vrlScript")}
                readOnly
                diagnostics={preview.data?.compile_diagnostics ?? []}
              />
            </CollapsibleContent>
          </Collapsible>
        </CardContent>
      </Card>
    </div>
  );
}
