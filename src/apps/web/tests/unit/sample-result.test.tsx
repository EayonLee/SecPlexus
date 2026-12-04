import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { NextIntlClientProvider } from "next-intl";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, test } from "vitest";

import en from "../../messages/en.json";
import { zRulePreview } from "../../src/spx/api/ingest/schemas";
import { RuleSamplePreview } from "../../src/spx/pages/rule-sample-preview";

test("keeps sample and output diagnostics at their original positions", () => {
  const result = zRulePreview.parse({
    verified: false,
    uncovered_class_uids: [4002],
    compile_diagnostics: [],
    samples: [
      {
        skipped: false,
        candidates: [],
        events: [],
        diagnostics: [{ code: "message_too_large", actual: 90000, limit: 65536 }],
      },
      {
        skipped: false,
        events: [{ class_uid: 4001 }],
        candidates: [{ index: 1, class_uid: 4001, fields: [] }],
        diagnostics: [{ index: 0, issue: { code: "invalid_field", field: "src_endpoint.ip" } }],
      },
    ],
  });
  const render = (index: number, showCoverage = false) =>
    renderToStaticMarkup(
      <QueryClientProvider client={new QueryClient()}>
        <NextIntlClientProvider locale="en" timeZone="UTC" messages={en}>
          <RuleSamplePreview index={index} result={result} showCoverage={showCoverage} />
        </NextIntlClientProvider>
      </QueryClientProvider>,
    );
  const tooLarge = render(0);
  expect(tooLarge).toContain("90,000");
  expect(tooLarge).toContain("65,536");
  expect(tooLarge).not.toContain("src_endpoint.ip");
  const partial = render(1);
  expect(partial).toContain("Event 2");
  expect(partial).toContain("src_endpoint.ip");
  expect(partial).toContain("Candidate 1");
  expect(partial).not.toContain("4002");
  expect(render(1, true)).toMatch(/role="status"[^>]*>.*4002/);
});
