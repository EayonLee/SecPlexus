import type { ReactNode } from "react";

import { ArrowLeft, ArrowRight, CheckIcon } from "lucide-react";
import { useTranslations } from "next-intl";

import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Spinner } from "@/components/ui/spinner";

import { PageHeader } from "./page-header";

export function IngestWorkflow({
  title,
  actions,
  children,
  onReturn,
  onPrevious,
  onNext,
  nextDisabled = false,
  pending = false,
  submitHint,
}: {
  title: string;
  actions?: ReactNode;
  children: ReactNode;
  onReturn: () => void;
  onPrevious?: () => void;
  onNext?: () => void;
  nextDisabled?: boolean;
  pending?: boolean;
  submitHint?: string;
}) {
  const t = useTranslations("Ingest");
  return (
    <section className="@container flex min-w-0 flex-col gap-6">
      <PageHeader
        title={title}
        actions={actions}
        trailingAction={
          <Button type="button" size="sm" variant="outline" onClick={onReturn} disabled={pending}>
            <ArrowLeft data-icon="inline-start" />
            {t("backToList")}
          </Button>
        }
      />
      <Card className="min-w-0 gap-4 overflow-visible p-4 sm:p-6">
        {children}
        {(onPrevious ?? onNext) && (
          <footer className="sticky bottom-0 z-10 -mb-3 flex flex-wrap items-center justify-end gap-2 border-t bg-card py-3">
            {onPrevious && (
              <Button type="button" variant="outline" disabled={pending} onClick={onPrevious}>
                <ArrowLeft data-icon="inline-start" />
                {t("back")}
              </Button>
            )}
            {onNext && (
              <Button
                type="button"
                onClick={onNext}
                disabled={pending === true || nextDisabled}
                title={submitHint}
                aria-description={submitHint}
                aria-busy={pending}
              >
                {t("next")}
                {pending ? <Spinner data-icon="inline-end" /> : <ArrowRight data-icon="inline-end" />}
              </Button>
            )}
          </footer>
        )}
      </Card>
    </section>
  );
}

export function WizardProgress({
  step,
  onNavigate,
  labels,
  title,
  reachable = step,
}: {
  step: number;
  onNavigate?: (index: number) => void;
  labels: string[];
  title: string;
  reachable?: number;
}) {
  const t = useTranslations("Ingest");
  return (
    <ol aria-label={title} className="grid grid-cols-2 gap-x-3 gap-y-2 @min-[36rem]:grid-cols-4">
      {labels.map((label, index) => {
        const segment = `flex min-h-11 w-full items-center justify-center gap-2 rounded-none border-0 border-b-2 px-2 py-2 text-center text-sm font-medium ${index <= step ? "border-primary text-foreground" : "border-border text-muted-foreground"}`;
        const content = (
          <>
            <span
              aria-hidden
              className={`grid size-6 shrink-0 place-items-center rounded-full text-xs tabular-nums ${index === step ? "bg-primary text-primary-foreground" : "bg-muted"}`}
            >
              {index < step ? <CheckIcon className="size-3.5 text-status-success" strokeWidth={2.5} /> : index + 1}
            </span>
            {label}
          </>
        );
        return (
          <li key={label} aria-current={index === step ? "step" : undefined}>
            {index !== step && index <= reachable && onNavigate ? (
              <Button
                variant="ghost"
                type="button"
                aria-description={index < step ? t("stepCompleted") : undefined}
                onClick={() => onNavigate(index)}
                className={`${segment} h-full whitespace-normal`}
              >
                {content}
              </Button>
            ) : (
              <span className={`${segment} h-full`}>{content}</span>
            )}
          </li>
        );
      })}
    </ol>
  );
}
