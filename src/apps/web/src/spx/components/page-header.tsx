import type { ReactNode } from "react";

export function PageTitle({ children }: { children: ReactNode }) {
  return <h1 className="text-2xl font-semibold tracking-tight break-words">{children}</h1>;
}

/** 工作台、设置和业务子页共用页首。标题旁只放当前页面的操作。 */
export function PageHeader({
  title,
  description,
  actions,
  trailingAction,
}: {
  title: string;
  description?: string;
  actions?: ReactNode;
  trailingAction?: ReactNode;
}) {
  const hasTrailingAction = Boolean(trailingAction);
  return (
    <header
      className={
        hasTrailingAction
          ? "grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-3 sm:grid-cols-[minmax(0,1fr)_auto_auto]"
          : "flex min-w-0 flex-col items-start gap-3 sm:flex-row sm:items-center sm:justify-between"
      }
    >
      <div className="flex min-w-0 flex-col gap-1">
        <PageTitle>{title}</PageTitle>
        {description && <p className="text-muted-foreground text-sm">{description}</p>}
      </div>
      {actions && (
        <div
          className={
            hasTrailingAction
              ? "col-span-2 row-start-2 flex flex-wrap items-center gap-2 sm:col-span-1 sm:col-start-2 sm:row-start-1"
              : "flex max-w-full flex-wrap items-center gap-2"
          }
        >
          {actions}
        </div>
      )}
      {hasTrailingAction && (
        <div className="col-start-2 row-start-1 justify-self-end sm:col-start-3">{trailingAction}</div>
      )}
    </header>
  );
}
