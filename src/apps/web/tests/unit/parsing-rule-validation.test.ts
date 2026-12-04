import { expect, test } from "vitest";

import cases from "../../../../../docs/plans/ingest-rule-validation/validation-cases.json";
import { zParsingRuleBody, zRulePreview } from "../../src/spx/api/ingest/schemas";

const definition = {
  parser: { type: "vrl", source: ". = parse_json!(.message)" },
  match_conditions: null,
  additional_fields: [],
  event_contract_version: "v1",
  output_mappings: [],
};

test.each(cases)("parses rule metadata $field with $code", ({ field, value, repeat, normalized, code }) => {
  const input = value.repeat(repeat ?? 1);
  const path = [field];
  const payload = {
    name: "Example rule",
    vendor_name: "Test",
    product_name: "Edge",
    description: "Network parsing",
    definition,
    samples: ["{}"],
    [field]: input,
  };
  const result = zParsingRuleBody.safeParse(payload);
  if (code) {
    expect(result.error?.issues).toEqual(expect.arrayContaining([expect.objectContaining({ path, message: code })]));
    return;
  }
  expect(result.data).toMatchObject(
    { [field]: normalized ?? input },
  );
});

test("accepts fifty ordered samples and rejects fifty-one", () => {
  const body = {
    name: "Network",
    vendor_name: "Test",
    product_name: "Test",
    description: "Network",
    definition,
    samples: Array(50).fill("{}"),
  };
  expect(zParsingRuleBody.safeParse(body).success).toBe(true);
  expect(zParsingRuleBody.safeParse({ ...body, samples: [...body.samples, "{}"] }).success).toBe(false);
});

test("accepts multiple OCSF events and output diagnostics in original sample groups", () => {
  const result = zRulePreview.parse({
    verified: false,
    uncovered_class_uids: [],
    compile_diagnostics: [],
    samples: [
      {
        skipped: false,
        events: [{ class_uid: 4004 }, { class_uid: 4002 }],
        candidates: [
          { index: 0, class_uid: 4004, fields: [] },
          { index: 1, class_uid: 4002, fields: [] },
        ],
        diagnostics: [],
      },
      {
        skipped: false,
        events: [],
        candidates: [{ index: 0, class_uid: 4004, fields: [] }],
        diagnostics: [{ index: 0, issue: { code: "missing_field", field: "time" } }],
      },
    ],
  });
  expect(result.samples[0].events.map((event) => event.class_uid)).toEqual([4004, 4002]);
  expect(result.samples[1].diagnostics).toEqual([{ index: 0, issue: { code: "missing_field", field: "time" } }]);
});
