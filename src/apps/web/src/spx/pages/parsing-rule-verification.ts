import type { SampleResult } from "../api/ingest/schemas";

type Preview = NonNullable<SampleResult["previews"]>[number];
type MappingTarget = { target: string };
type BranchTargets = { id: string; fields: MappingTarget[] };

export type SampleIssue = {
  index: number;
  code: string;
  branchID?: string;
  target?: string;
  path?: string;
};

/** Attach normalizer diagnostics to the mapping that produced the value, across all submitted samples. */
export function mappingSampleIssues(
  previews: Pick<Preview, "index" | "status" | "branch_id" | "issues">[],
  shared: MappingTarget[],
  branches: BranchTargets[],
) {
  const feedback: SampleIssue[] = [];
  for (const sample of previews) {
    if (sample.status === "ok") continue;
    const branch = branches.find((item) => item.id === sample.branch_id);
    const targets = [...(branch?.fields ?? []), ...shared];
    const reported = new Map<string | undefined, Set<string>>();
    const issues = sample.issues?.length ? sample.issues : [{ code: "preview_failed" }];
    for (const { code, path } of issues) {
      const paths = path?.split("|") ?? [];
      const withinGroup = (target: string) =>
        paths.some((member) => target === member || target.startsWith(member + "."));
      // A rejected value can also leave its enclosing required object empty.
      if (
        code === "required_field_missing" &&
        issues.some((issue) => issue.code !== code && issue.path && withinGroup(issue.path))
      )
        continue;
      const row = targets.find((row) => row.target === path) ?? targets.find((row) => withinGroup(row.target));
      const location = row?.target ?? path;
      const codes = reported.get(location) ?? new Set<string>();
      if (codes.has(code)) continue;
      codes.add(code);
      reported.set(location, codes);
      feedback.push(
        row
          ? {
              index: sample.index,
              code,
              target: row.target,
              branchID: branch?.fields.includes(row) ? branch.id : undefined,
            }
          : { index: sample.index, code, path },
      );
    }
  }
  return feedback;
}

/** Compile errors identify the scope before any sample runs. */
export function compileMappingField(
  issue: SampleResult["compile_issue"],
  branches: BranchTargets[],
  fields: { path: string }[],
) {
  if (!issue?.path) return;
  const path = issue.path;
  const branch = branches.find((entry) => path.startsWith(`branches.${entry.id}.`));
  const prefix = branch ? `branches.${branch.id}.` : "shared.";
  if (!path.startsWith(prefix)) return;
  const target = path.slice(prefix.length);
  if (fields.some((field) => field.path === target)) return { branchID: branch?.id, target, code: issue.code };
}
