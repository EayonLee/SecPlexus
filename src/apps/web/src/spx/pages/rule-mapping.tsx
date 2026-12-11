"use client";

import { useEffect, useRef, useState } from "react";

import { useQuery } from "@tanstack/react-query";
import { Trash2Icon } from "lucide-react";
import { useLocale, useTranslations } from "next-intl";

import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Combobox, ComboboxContent, ComboboxInput, ComboboxItem, ComboboxList } from "@/components/ui/combobox";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { getEventClass, listEventClasses, type EventField } from "@/spx/api/ingest/event-schema";
import type { FieldMapping, LiteralValue, RuleDefinition, RulePreview } from "@/spx/api/ingest/schemas";
import { ValueTypeBadge } from "@/spx/components/value-type-badge";

type SourceValue = RulePreview["samples"][number]["candidates"][number]["fields"][number];
type OutputMapping = RuleDefinition["output_mappings"][number];

function Choice({
  label,
  value,
  onChange,
  disabled,
  children,
}: {
  label: string;
  value?: string;
  onChange: (value: string) => void;
  disabled?: boolean;
  children: React.ReactNode;
}) {
  return (
    <Select value={value ?? ""} onValueChange={onChange} disabled={disabled}>
      <SelectTrigger aria-label={label} className="w-full">
        <SelectValue placeholder={label} />
      </SelectTrigger>
      <SelectContent position="popper">{children}</SelectContent>
    </Select>
  );
}

function AddChoice({
  label,
  options,
  onSelect,
}: {
  label: string;
  options: { id: string; label: string; terms: string }[];
  onSelect: (id: string) => void;
}) {
  return (
    <Combobox<(typeof options)[number]>
      items={options}
      value={null}
      itemToStringValue={(option) => option.id}
      itemToStringLabel={(option) => option.label}
      filter={(option, query) => option.terms.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase())}
      openOnInputClick
      onValueChange={(option) => {
        if (option) onSelect(option.id);
      }}
    >
      <ComboboxInput aria-label={label} placeholder={label} className="w-full" />
      <ComboboxContent>
        <ComboboxList>
          {(option: (typeof options)[number]) => (
            <ComboboxItem key={option.id} value={option}>{option.label}</ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  );
}

export function LiteralEditor({
  value,
  onChange,
  readOnly,
  timestamp = false,
}: {
  value: FieldMapping["default"];
  onChange: (value: FieldMapping["default"]) => void;
  readOnly: boolean;
  timestamp?: boolean;
}) {
  const t = useTranslations("RuleWorkbench");
  return (
    <div className="grid min-w-36 gap-1.5">
      <Choice
        label={t("valueType")}
        value={value?.type ?? "unset"}
        disabled={readOnly}
        onChange={(type) => {
          if (type === "unset") onChange(undefined);
          else if (type === "received_at") onChange({ type });
          else if (type === "boolean") onChange({ type, value: false });
          else if (type === "integer" || type === "number") onChange({ type, value: "0" });
          else onChange({ type: "string", value: "" });
        }}
      >
        <SelectItem value="unset">{t("unset")}</SelectItem>
        {["string", "integer", "number", "boolean"].map((kind) => (
          <SelectItem key={kind} value={kind}>
            {kind}
          </SelectItem>
        ))}
        {timestamp && <SelectItem value="received_at">{t("receivedAt")}</SelectItem>}
      </Choice>
      {value?.type === "boolean" ? (
        <Choice
          label={t("value")}
          disabled={readOnly}
          value={String(value.value)}
          onChange={(text) => onChange({ type: "boolean", value: text === "true" })}
        >
          <SelectItem value="true">true</SelectItem>
          <SelectItem value="false">false</SelectItem>
        </Choice>
      ) : (
        value &&
        value.type !== "received_at" && (
          <Input
            aria-label={t("value")}
            className="font-mono"
            value={value.value}
            readOnly={readOnly}
            onChange={(event) => onChange({ type: value.type, value: event.target.value } as LiteralValue)}
          />
        )
      )}
    </div>
  );
}

function SourceEditor({
  sources,
  path,
  onChange,
  readOnly,
}: {
  sources: SourceValue[];
  path?: string | null;
  onChange: (value: string) => void;
  readOnly: boolean;
}) {
  const t = useTranslations("RuleWorkbench");
  if (readOnly) return <code className="break-all">{path ?? "—"}</code>;
  return (
    <Combobox
      modal={false}
      items={sources}
      value={sources.find((item) => item.path === path) ?? null}
      itemToStringValue={(item) => item.path}
      itemToStringLabel={(item) => item.path}
      inputValue={path ?? ""}
      onInputValueChange={(value, details) => {
        if (details.reason === "input-change" || details.reason === "clear-press") onChange(value);
      }}
      onValueChange={(item) => onChange(item?.path ?? "")}
    >
      <ComboboxInput
        className="min-w-40 font-mono"
        aria-label={t("sourceField")}
        placeholder="/field"
        showTrigger={sources.length > 0}
        showClear
      />
      <ComboboxContent>
        <ComboboxList>
          {(item: SourceValue) => (
            <ComboboxItem key={item.path} value={item}>
              <code className="truncate">{item.path}</code>
              <ValueTypeBadge kind={item.value_type} />
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  );
}

function DefaultEditor({
  field,
  value,
  onChange,
  readOnly,
}: {
  field: EventField;
  value: FieldMapping["default"];
  onChange: (value: FieldMapping["default"]) => void;
  readOnly: boolean;
}) {
  const t = useTranslations("RuleWorkbench");
  const locale = useLocale() === "zh-CN" ? "zh-CN" : "en";
  if (readOnly) {
    if (!value) return <span className="text-muted-foreground">—</span>;
    if (value.type === "received_at") return t("receivedAt");
    if (value.type === "integer" && field.enum?.length) {
      return field.enum.find((choice) => String(choice.value) === value.value)?.name[locale] ?? value.value;
    }
    return <code className="break-all">{String(value.value)}</code>;
  }
  if (field.enum?.length) {
    return (
      <Choice
        label={t("defaultValue")}
        value={value?.type === "integer" ? value.value : "unset"}
        disabled={readOnly}
        onChange={(next) => onChange(next === "unset" ? undefined : { type: "integer", value: next })}
      >
        <SelectItem value="unset">{t("unset")}</SelectItem>
        {field.enum.map((option) => (
          <SelectItem key={option.value} value={String(option.value)}>
            {option.name[locale]}
          </SelectItem>
        ))}
      </Choice>
    );
  }
  return <LiteralEditor value={value} readOnly={readOnly} timestamp={field.path === "time"} onChange={onChange} />;
}

export function RuleMapping({
  mappings,
  onChange,
  sources,
  sourceOptions,
  candidateClass,
  readOnly = false,
  sampleReady = false,
  problem,
}: {
  mappings: OutputMapping[];
  onChange?: (mappings: OutputMapping[]) => void;
  sources: SourceValue[];
  sourceOptions: SourceValue[];
  candidateClass?: number | null;
  readOnly?: boolean;
  sampleReady?: boolean;
  problem?: { classUid?: number | null; path?: string };
}) {
  const t = useTranslations("RuleWorkbench");
  const detail = useTranslations("RuleDetail");
  const common = useTranslations("Common");
  const locale = useLocale() === "zh-CN" ? "zh-CN" : "en";
  const [active, setActive] = useState<number>();
  const problemRow = useRef<HTMLTableRowElement>(null);
  const problemClass = problem?.classUid;
  const problemPath = problem?.path;
  useEffect(() => {
    if (problemClass != null) setActive(problemClass);
  }, [problemClass]);
  const selected = mappings.find(({ class_uid }) => class_uid === (active ?? candidateClass)) ?? mappings[0];
  const classes = useQuery({ queryKey: ["ingest", "event-schema"], queryFn: ({ signal }) => listEventClasses(signal) });
  const result = useQuery({
    queryKey: ["ingest", "event-schema", selected?.class_uid],
    queryFn: ({ signal }) => getEventClass(selected.class_uid, signal),
    enabled: selected !== undefined,
  });
  const findClass = (id: number) => classes.data?.classes.find((entry) => entry.class_uid === id);
  const details = result.data;
  const writable = details?.fields.filter((field) => field.owner === "mapping") ?? [];
  const generated = details?.fields.filter((field) => field.owner === "platform" || field.owner === "derived") ?? [];
  useEffect(() => {
    if (details && problemPath && (problemClass == null || selected?.class_uid === problemClass)) {
      const row = problemRow.current;
      row?.scrollIntoView({ block: "nearest" });
      row?.focus({ preventScroll: true });
    }
  }, [problemClass, problemPath, selected?.class_uid, details]);
  const saved = new Map(selected?.fields.map((entry) => [entry.target_path, entry]));
  const configured = selected?.fields.filter((field) => field.source_path || field.default) ?? [];
  const applies = (parent: string) => configured.some(({ target_path }) => target_path.startsWith(parent + "."));
  const conditional = details?.constraints.filter((constraint) => constraint.when) ?? [];
  const required = new Set(
    writable
      .filter(
        (field) =>
          field.requirement === "required" &&
          conditional.every(({ when, mapping_paths }) => !when || !mapping_paths.includes(field.path) || applies(when)),
      )
      .map(({ path }) => path),
  );
  const constraints = details?.constraints.filter((rule) => !rule.when || applies(rule.when)) ?? [];
  const suggested = constraints.flatMap(({ mapping_paths }) => (mapping_paths.length <= 3 ? mapping_paths : []));
  const pinned = new Set([...required, ...(details?.recommended_mapping_paths ?? []), ...suggested]);
  const shown = writable
    .filter(({ path }) => saved.has(path) || (!readOnly &&
      (pinned.has(path) || (path === problemPath && (problemClass == null || selected?.class_uid === problemClass)))))
    .sort((a, b) => Number(required.has(b.path)) - Number(required.has(a.path)));
  const optional = writable.filter(({ path }) => !shown.some((field) => field.path === path));
  const available =
    classes.data?.classes.filter(
      (entry) => !entry.deprecated && !mappings.some(({ class_uid }) => class_uid === entry.class_uid),
    ) ?? [];
  const hasSampleForMapping = candidateClass != null && selected?.class_uid === candidateClass;
  // A sample field with the same path can carry a different meaning in another event class.
  const sourceByPath = new Map((readOnly && !hasSampleForMapping ? [] : sources).map((source) => [source.path, source]));

  function update(field: EventField, patch?: Partial<FieldMapping>) {
    if (!selected) return;
    const entry = { target_path: field.path, ...saved.get(field.path), ...patch };
    const fields = selected.fields.filter(({ target_path }) => target_path !== field.path);
    if (patch) fields.push(entry);
    onChange?.(mappings.map((mapping) => (mapping.class_uid === selected.class_uid ? { ...mapping, fields } : mapping)));
  }

  return (
    <section aria-labelledby="rule-mapping-title" className="grid min-w-0 gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id="rule-mapping-title" className="text-base font-semibold">
          {t("mapping")}
        </h2>
        {!readOnly && available.length > 0 && (
          <div className="w-56">
            <AddChoice
              label={t("addClass")}
              options={available.map((entry) => ({
                id: String(entry.class_uid),
                label: entry.category[locale] === entry.name[locale]
                  ? entry.name[locale]
                  : `${entry.category[locale]} · ${entry.name[locale]}`,
                terms: [entry.name[locale], entry.category[locale], entry.class_uid, ...(entry.aliases?.[locale] ?? [])].join(" "),
              }))}
              onSelect={(id) => {
                const class_uid = Number(id);
                onChange?.([...mappings, { class_uid, fields: [] }]);
                setActive(class_uid);
              }}
            />
          </div>
        )}
      </div>
      {(classes.isError || result.isError) && (
        <Alert variant="destructive">
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            {t("catalogError")}
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => {
                if (classes.isError) void classes.refetch();
                if (result.isError) void result.refetch();
              }}
            >
              {common("retry")}
            </Button>
          </AlertDescription>
        </Alert>
      )}
      {selected && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap gap-1">
            {mappings.map(({ class_uid }) => (
              <Button
                key={class_uid}
                type="button"
                size="sm"
                variant={selected.class_uid === class_uid ? "secondary" : "ghost"}
                aria-pressed={selected.class_uid === class_uid}
                onClick={() => setActive(class_uid)}
              >
                {findClass(class_uid)?.name[locale] ?? class_uid}
              </Button>
            ))}
          </div>
          {!readOnly && (
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              {optional.length > 0 && (
                <div className="w-56 max-w-full">
                  <AddChoice
                    label={t("addMapping")}
                    options={optional.map((field) => ({
                      id: field.path,
                      label: field.name[locale],
                      terms: `${field.name[locale]} ${field.path}`,
                    }))}
                    onSelect={(path) => {
                      const field = optional.find((item) => item.path === path);
                      if (field) update(field, {});
                    }}
                  />
                </div>
              )}
              <Button
                type="button"
                size="sm"
                variant="ghost"
                onClick={() => onChange?.(mappings.filter((entry) => entry !== selected))}
              >
                <Trash2Icon />
                {t("removeClass")}
              </Button>
            </div>
          )}
        </div>
      )}
      {readOnly && sampleReady && selected && !hasSampleForMapping && (
        <p className="text-sm text-muted-foreground" role="status">{detail("sampleDoesNotProduceType")}</p>
      )}
      {readOnly && details && shown.length === 0 && (
        <p className="text-sm text-muted-foreground">{detail("noMappings")}</p>
      )}
      {!readOnly && constraints.some(({ mapping_paths }) => mapping_paths.length > 1) && (
        <div className="grid gap-1 text-xs text-muted-foreground">
          {constraints
            .filter(({ mapping_paths }) => mapping_paths.length > 1)
            .map((rule) => (
              <p key={rule.paths.join("|")}>
                {t(rule.mode === "just_one" ? "exactlyOne" : "atLeastOne", {
                  fields: rule.paths
                    .map((path) => details?.fields.find((field) => field.path === path)?.name[locale] ?? path)
                    .join(" / "),
                })}
              </p>
            ))}
        </div>
      )}
      {shown.length > 0 && (
        <div className="min-w-0 overflow-hidden rounded-lg border">
          <Table className={readOnly ? "min-w-96 table-fixed" : undefined}>
            <TableHeader>
              <TableRow>
                {(["standardField", "sourceField", "sourceValue", "defaultValue", "actions"] as const).map(
                  (key) => (key !== "actions" || !readOnly) && (
                    <TableHead key={key} className={readOnly && key === "standardField" ? "w-1/3" : undefined}>
                      {t(key)}
                    </TableHead>
                  ),
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {shown.map((field) => {
                const entry = saved.get(field.path);
                const value = entry?.source_path ? sourceByPath.get(entry.source_path) : undefined;
                const invalid = problemPath === field.path && (problemClass == null || selected?.class_uid === problemClass);
                return (
                  <TableRow
                    key={field.path}
                    ref={invalid ? problemRow : undefined}
                    tabIndex={invalid ? -1 : undefined}
                    data-invalid={invalid || undefined}
                    className={invalid ? "bg-destructive/5" : undefined}
                  >
                    <TableCell className={readOnly ? "align-top whitespace-normal" : "min-w-44 align-top"}>
                      <div className="flex flex-wrap items-center gap-1.5">
                        {field.name[locale]}
                        <ValueTypeBadge
                          kind={field.array ? "array" : field.json_type}
                          label={field.array ? `${field.logical_type}[]` : field.logical_type}
                        />
                        {!readOnly && required.has(field.path) && <span className="text-xs text-destructive">{t("required")}</span>}
                      </div>
                      <code className="break-all text-xs text-muted-foreground">{field.path}</code>
                      {invalid && <p className="text-xs text-destructive">{t("mappingIssue")}</p>}
                    </TableCell>
                    <TableCell className={readOnly ? "align-top whitespace-normal" : "align-top"}>
                      <SourceEditor
                        sources={sourceOptions}
                        path={entry?.source_path}
                        readOnly={readOnly}
                        onChange={(source_path) => update(field, { source_path })}
                      />
                    </TableCell>
                    <TableCell className={readOnly ? "align-top whitespace-normal" : "min-w-28 max-w-52 align-top"}>
                      {value ? (
                        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                          {value.display.length > 96 ? (
                            <details className="min-w-0">
                              <summary className="text-primary cursor-pointer">{detail("expandValue")}</summary>
                              <pre className="bg-muted mt-2 max-h-52 overflow-auto rounded-md p-2 text-xs break-all whitespace-pre-wrap">
                                {value.display}
                              </pre>
                            </details>
                          ) : (
                            <code className={readOnly ? "break-all whitespace-pre-wrap" : "max-w-full truncate"} title={readOnly ? undefined : value.display}>
                              {value.display || '""'}
                            </code>
                          )}
                          <ValueTypeBadge kind={value.value_type} />
                        </div>
                      ) : (
                        "—"
                      )}
                    </TableCell>
                    <TableCell className={readOnly ? "align-top whitespace-normal" : "align-top"}>
                      <DefaultEditor
                        field={field}
                        value={entry?.default}
                        readOnly={readOnly}
                        onChange={(value) => update(field, { default: value })}
                      />
                    </TableCell>
                    {!readOnly && (
                      <TableCell className="align-top">
                        {!required.has(field.path) && entry && (
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            aria-label={t("removeField")}
                            onClick={() => update(field)}
                          >
                            <Trash2Icon />
                          </Button>
                        )}
                      </TableCell>
                    )}
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}
      {generated.length > 0 && (
        <details className="text-sm">
          <summary className="cursor-pointer font-medium">{t("platformFields")}</summary>
          <ul className="mt-2 grid gap-2 text-muted-foreground sm:grid-cols-2">
            {generated.map((field) => (
              <li key={field.path} className="min-w-0 break-words">
                {field.name[locale]} <code className="text-xs">{field.path}</code>
              </li>
            ))}
          </ul>
        </details>
      )}
    </section>
  );
}
