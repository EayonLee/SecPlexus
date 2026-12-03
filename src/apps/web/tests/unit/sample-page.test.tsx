import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { NextIntlClientProvider } from "next-intl";
import { expect, test } from "vitest";
import en from "../../messages/en.json";
import { SamplePage } from "../../src/spx/components/sample-page";

test.each([
  { total: 3, active: 1, visible: [1, 2, 3] },
  { total: 50, active: 24, visible: [21, 22, 23, 24, 25] },
  { total: 46, active: 45, visible: [46] },
])("renders the five-sample page containing the active row ($active of $total)", ({ total, active, visible }) => {
  const view = renderToStaticMarkup(
    <NextIntlClientProvider locale="en" messages={en} timeZone="UTC">
      <SamplePage items={Array.from({ length: total }, (_, index) => index + 1)} selected={active} onSelect={() => undefined}>
        {(value) => createElement("textarea", { key: value, readOnly: true, defaultValue: value })}
      </SamplePage>
    </NextIntlClientProvider>,
  );
  expect([...view.matchAll(/<textarea[^>]*>(\d+)<\/textarea>/g)].map((match) => Number(match[1]))).toEqual(visible);
  expect(view.includes("<nav")).toBe(total > 5);
});
