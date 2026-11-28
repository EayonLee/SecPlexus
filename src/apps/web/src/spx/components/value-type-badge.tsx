import { cn } from "cn";

import { Badge } from "@/components/ui/badge";

export function ValueTypeBadge({ kind, label = kind, className }: { kind: string; label?: string; className?: string }) {
  return (
    <Badge variant="secondary" data-value-type={kind} className={cn("value-type-badge font-sans", className)}>
      {label}
    </Badge>
  );
}
