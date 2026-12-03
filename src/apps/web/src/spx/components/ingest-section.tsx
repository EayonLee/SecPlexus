import type { ReactNode } from "react";

import { cn } from "cn";

import { useTranslations } from "next-intl";
import type { FieldError, UseFormRegisterReturn } from "react-hook-form";

import { FieldGroup } from "@/components/ui/field";
import { Separator } from "@/components/ui/separator";

import { FormInput } from "./forms";

export function IngestSection({
  title,
  action,
  children,
  required,
}: {
  title: string;
  action?: ReactNode;
  children: ReactNode;
  required?: boolean;
}) {
  return (
    <section className="@container/ingest-section flex min-w-0 flex-col gap-4" aria-label={title}>
      <div className="flex min-h-8 flex-wrap items-center justify-between gap-x-3 gap-y-2">
        <h2 className="min-w-0 font-heading text-base font-semibold wrap-anywhere">
          {title}
          {required && <span aria-hidden="true" className="ms-2 text-destructive before:content-['*']" />}
        </h2>
        {action}
      </div>
      <Separator />
      {children}
    </section>
  );
}

export function SourceIdentityFields({
  vendor,
  product,
  errors,
  errorText,
  maxLength,
  required,
  readOnly,
  className,
}: {
  vendor: UseFormRegisterReturn;
  product: UseFormRegisterReturn;
  errors?: Partial<Record<"vendor" | "product", FieldError>>;
  errorText?: Partial<Record<"vendor" | "product", string>>;
  maxLength?: number;
  required?: boolean;
  readOnly?: boolean;
  className?: string;
}) {
  const t = useTranslations("ParsingRules");
  return (
    <FieldGroup className={cn("grid min-w-0 gap-4 @min-[28rem]/field-group:grid-cols-2", className)}>
      {(
        [
          ["vendor", vendor],
          ["product", product],
        ] as const
      ).map(([key, registration]) => (
        <FormInput
          key={key}
          label={t(key)}
          registration={registration}
          error={errors?.[key]}
          errorText={errorText?.[key]}
          maxLength={maxLength}
          required={required}
          readOnly={readOnly}
        />
      ))}
    </FieldGroup>
  );
}
