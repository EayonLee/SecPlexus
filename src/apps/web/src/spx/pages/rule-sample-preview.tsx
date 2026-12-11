"use client";

import { isLosslessNumber } from "lossless-json";

import { formatEventJson } from "@/spx/api/ingest/event-json";
import { useQuery } from "@tanstack/react-query";
import { useFormatter, useLocale, useTranslations } from "next-intl";

import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { listEventClasses } from "@/spx/api/ingest/event-schema";
import type { RulePreview } from "@/spx/api/ingest/schemas";

export function RuleSamplePreview({
  result,
  index,
  showCoverage = false,
  detailView,
  onDiagnostic,
}: {
  result?: RulePreview;
  index: number;
  showCoverage?: boolean;
  detailView?: { candidateIndex?: number };
  onDiagnostic?: (line: number, column: number) => void;
}) {
  const translations = useTranslations("RuleSamplePreview");
  const locale = useLocale();
  const format = useFormatter();
  const uncovered = showCoverage ? (result?.uncovered_class_uids ?? []) : [];
  const classes = useQuery({
    queryKey: ["ingest", "event-schema"],
    queryFn: ({ signal }) => listEventClasses(signal),
    enabled: !!result?.samples[index]?.events.length || uncovered.length > 0,
  });
  const sample = result?.samples[index];
  const rejectedCandidates = new Set(
    sample?.diagnostics.flatMap((diagnostic) => ("issue" in diagnostic ? [diagnostic.index] : [])),
  );
  // 正常事件数组保持顺序，失败项的原始位置由候选与诊断提供。
  const eventCandidates = sample?.candidates.filter((candidate) => !rejectedCandidates.has(candidate.index)) ?? [];
  const multiple = (sample?.events.length ?? 0) + rejectedCandidates.size > 1;
  const activeIndex = detailView?.candidateIndex ?? eventCandidates[0]?.index;
  const coverageText = uncovered.length > 0 && translations("uncoveredClasses", {
    names: format.list(uncovered.map(
      (uid) => classes.data?.classes.find((entry) => entry.class_uid === uid)?.name[locale] ?? String(uid),
    )),
  });

  if (!result) return <p className="text-sm text-muted-foreground">{translations("noResult")}</p>;

  return (
    <div className="min-w-0 space-y-3" aria-live="polite">
      {coverageText && (
        detailView ? <p className="text-muted-foreground text-sm" role="status">{coverageText}</p> : (
          <Alert variant="warning" role="status">
            <AlertDescription>{coverageText}</AlertDescription>
          </Alert>
        )
      )}
      {result.compile_diagnostics.map((diagnostic) => (
        <Alert
          key={`${diagnostic.code}:${diagnostic.line}:${diagnostic.column}:${diagnostic.message}`}
          variant="destructive"
        >
          <AlertDescription className="break-words">
            {onDiagnostic ? (
              <Button
                type="button"
                variant="link"
                className="h-auto p-0"
                onClick={() => onDiagnostic(diagnostic.line, diagnostic.column)}
              >
                {translations("location", diagnostic)}
              </Button>
            ) : (
              translations("location", diagnostic)
            )}
            <span className="block">{diagnostic.message}</span>
          </AlertDescription>
        </Alert>
      ))}
      {sample?.diagnostics.map((diagnostic) => {
        const issue = "issue" in diagnostic ? diagnostic.issue : diagnostic;
        return (
          <Alert key={"issue" in diagnostic ? diagnostic.index : issue.code} variant="destructive">
            <AlertDescription className="break-words">
              {"issue" in diagnostic && translations("candidateNumber", { number: diagnostic.index + 1 }) + " · "}
              {"actual" in issue && issue.actual !== undefined && issue.limit !== undefined ? (
                translations("sampleTooLarge", { actual: issue.actual, limit: issue.limit })
              ) : (
                <>
                  {translations("invalidEvent")} <code>{issue.code}</code>
                </>
              )}
              {"field" in issue && typeof issue.field === "string" && <code className="block">{issue.field}</code>}
            </AlertDescription>
          </Alert>
        );
      })}
      {sample?.events.length ? (
        <Accordion
          type="multiple"
          defaultValue={activeIndex == null ? [] : [String(activeIndex)]}
          key={`${index}:${detailView?.candidateIndex ?? ""}`}
          className="min-w-0"
        >
          {sample.events.map((event, position) => {
            const uid = event.class_uid;
            const name = classes.data?.classes.find((entry) => entry.class_uid === uid)?.name[locale];
            const candidateIndex = eventCandidates[position].index;
            const number = candidateIndex + 1;
            let title = translations("eventNumber", { number });
            if (name) title = multiple ? translations("eventWithName", { name, number }) : name;
            return (
              <AccordionItem value={String(candidateIndex)} key={candidateIndex}>
                <AccordionTrigger className="text-left">{title}</AccordionTrigger>
                <AccordionContent>
                  <div className="max-h-72 overflow-auto rounded-lg border">
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead>{translations("field")}</TableHead>
                          <TableHead>{translations("value")}</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {Object.entries(event).map(([field, value]) => (
                          <TableRow key={field}>
                            <TableCell className="align-top font-mono text-xs">{field}</TableCell>
                            <TableCell className="max-w-0 w-3/4 whitespace-normal break-all font-mono text-xs">
                              {detailView && value !== null && typeof value === "object" && !isLosslessNumber(value) ? (
                              <details>
                                <summary className="text-primary cursor-pointer">{translations("structuredValue")}</summary>
                                <pre className="bg-muted mt-2 max-h-60 overflow-auto rounded-md p-2 text-xs">
                                  {formatEventJson(value, true)}
                                </pre>
                              </details>
                            ) : (
                              typeof value === "string" ? value : formatEventJson(value)
                            )}
                            </TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  </div>
                  <details className="mt-2 text-sm">
                    <summary className="cursor-pointer py-2 font-medium">OCSF JSON</summary>
                    <pre className="max-h-[32rem] overflow-auto rounded-lg bg-muted p-3 text-xs">
                      {formatEventJson(event, true)}
                    </pre>
                  </details>
                </AccordionContent>
              </AccordionItem>
            );
          })}
        </Accordion>
      ) : null}
    </div>
  );
}
