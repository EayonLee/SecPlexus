import { expect, request, test } from "@playwright/test";
import { z } from "zod";

import { execFileSync } from "node:child_process";
import { randomBytes } from "node:crypto";

const environment = z
  .object({
    SPX_E2E_BASE_URL: z.url(),
    SPX_E2E_VERIFY_EVENT_STORE: z.literal("1").optional(),
    SPX_E2E_USERNAME: z.string().min(1),
    SPX_E2E_PASSWORD: z.string().min(1),
    SPX_E2E_KAFKA_BROKERS: z.string().min(1),
    SPX_E2E_EVENT_TOPIC: z.string().min(1),
  })
  .parse(process.env);
const baseURL = environment.SPX_E2E_BASE_URL;
const cases = [
  {
    name: "HTTP 薄日志",
    eventClass: "HTTP 活动",
    classUID: 4002,
    sample: { method: "GET" },
    fields: [["http_request.http_method", "method"]],
    expected: { http_request: { http_method: "GET" } },
  },
  {
    name: "DNS 多应答",
    eventClass: "DNS 活动",
    classUID: 4003,
    sample: {
      src: "192.0.2.9",
      query: "example.test",
      records: [
        { rdata: "192.0.2.10", type: "A", ttl: 60 },
        { rdata: "alias.example.test", type: "CNAME", ttl: 120 },
      ],
    },
    fields: [
      ["src_endpoint.ip", "src"],
      ["query.hostname", "query"],
      ["answers", "records"],
    ],
    expected: {
      src_endpoint: { ip: "192.0.2.9" },
      query: { hostname: "example.test" },
      answers: [
        { rdata: "192.0.2.10", type: "A", ttl: 60 },
        { rdata: "alias.example.test", type: "CNAME", ttl: 120 },
      ],
    },
  },
] as const;

for (const scenario of cases) {
  test(`事件字段覆盖：${scenario.name} 浏览器到 Kafka（启用时回读 ClickHouse）`, async ({ page }) => {
    test.setTimeout(120_000);
    const admin = await request.newContext({ baseURL });
    const csrf = async () => (await (await admin.get("/api/v1/iam/auth/context")).json()).data.csrf_token as string;
    const login = await admin.post("/api/v1/iam/auth/login", {
      data: { username: environment.SPX_E2E_USERNAME, password: environment.SPX_E2E_PASSWORD },
      headers: { Origin: baseURL, "X-CSRF-Token": await csrf() },
    });
    expect(login.status()).toBe(200);
    await page.context().addCookies((await admin.storageState()).cookies);
    const device = await request.newContext({ baseURL });
    const suffix = randomBytes(6).toString("hex");
    const ruleName = `field-${scenario.classUID}-${suffix}`;
    const inputName = `input-${scenario.classUID}-${suffix}`;
    const sample = JSON.stringify(scenario.sample);
    const main = page.getByRole("main");
    try {
      await page.goto("/ingest/parsing-rules/new");
      await main.getByLabel("名称", { exact: true }).fill(ruleName);
      await main.getByLabel("厂商", { exact: true }).fill("Field QA");
      await main.getByLabel("产品", { exact: true }).fill("Isolated");
      await main.getByLabel("规则描述", { exact: true }).fill(scenario.name);
      await main.getByRole("textbox", { name: "样本 1", exact: true }).fill(sample);
      const editor = main.getByRole("textbox", { name: "VRL 脚本", exact: true });
      await editor.focus();
      await page.keyboard.insertText('log = parse_json!(.message)\n. = {"fields": log}');
      const parse = main.getByRole("button", { name: "解析样例日志", exact: true });
      await parse.click();
      await expect(parse).toBeDisabled();
      await main.getByRole("combobox", { name: "添加事件类型", exact: true }).click();
      await page.getByRole("option", { name: new RegExp(`${scenario.eventClass}$`) }).click();
      for (const target of ["activity_id", "severity_id"]) {
        await main.getByRole("row").filter({ hasText: target }).getByRole("combobox", { name: "默认值" }).click();
        await page.getByRole("option", { name: "未知", exact: true }).click();
      }
      await main
        .getByRole("row")
        .filter({ has: page.locator("code").filter({ hasText: /^time$/ }) })
        .getByRole("combobox", { name: "类型", exact: true })
        .click();
      await page.getByRole("option", { name: "接收时间", exact: true }).click();
      for (const [target, source] of scenario.fields) {
        const row = main.getByRole("row").filter({
          has: page.getByText(target, { exact: true }),
        });
        const picker = row.getByRole("combobox", { name: "源字段", exact: true });
        await picker.fill(`/${source}`);
        await page.getByRole("option", { name: new RegExp(`/${source}(?:\\s|$)`) }).click();
        await expect(picker).toHaveValue(`/${source}`);
      }
      await main.getByRole("button", { name: "预览标准事件", exact: true }).click();
      const preview = main.getByRole("region", { name: "事件预览" });
      await preview.getByText("OCSF JSON", { exact: true }).click();
      const eventJson = preview.locator("pre");
      await expect(eventJson).toBeVisible();
      expect(JSON.parse((await eventJson.textContent()) ?? "")).toMatchObject({
        class_uid: scenario.classUID,
        ...scenario.expected,
      });
      await main.getByRole("button", { name: "保存", exact: true }).click();
      const savedRule = main.getByRole("link", { name: ruleName, exact: true });
      await expect(savedRule).toBeVisible();
      if (scenario.classUID === 4002) {
        const href = await savedRule.getAttribute("href");
        if (!href) throw new Error("Saved rule link has no target");
        const detail = await page.context().newPage();
        await detail.goto(href);
        const detailMain = detail.getByRole("main");
        await expect(detailMain.getByRole("heading", { level: 1, name: ruleName, exact: true })).toBeVisible();
        await expect(detailMain.getByRole("textbox", { name: "名称", exact: true })).toHaveCount(0);
        const method = detailMain.getByRole("row").filter({ hasText: "http_request.http_method" });
        await expect(method.getByRole("cell", { name: "/method", exact: true })).toBeVisible();
        await expect(method.getByRole("combobox")).toHaveCount(0);
        await detailMain.getByRole("button", { name: "编辑", exact: true }).click();
        await expect(detailMain.getByRole("textbox", { name: "名称", exact: true })).toHaveValue(ruleName);
        const source = method.getByRole("combobox", { name: "源字段", exact: true });
        await expect(source).toHaveValue("/method");
        await expect(source).toBeEnabled();
        await detail.setViewportSize({ width: 1000, height: 800 });
        await expect(method).toBeVisible();
        expect(await detail.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(1000);
        await detail.getByRole("button", { name: "语言", exact: true }).click();
        await expect(detail.getByRole("button", { name: "Language", exact: true })).toBeVisible();
        await expect(method).toContainText("HTTP Method");
        await expect(method.getByRole("combobox", { name: "Source field", exact: true })).toHaveValue("/method");
        await detail.getByRole("button", { name: "Language", exact: true }).click();
        await expect(detail.getByRole("button", { name: "语言", exact: true })).toBeVisible();
        await detail.close();
      }
      const rules = (await (await admin.get("/api/v1/ingest/parsing-rules", { params: { q: ruleName } })).json()).data
        .items;
      const rule = rules.find((item: { name: string }) => item.name === ruleName);
      expect(rule).toBeTruthy();
      await page.goto("/ingest/inputs/new?via=http");
      await main.getByLabel("名称", { exact: true }).fill(inputName);
      const rulePicker = main.getByRole("combobox", { name: "解析规则", exact: true });
      await rulePicker.fill(ruleName);
      await page.getByRole("option", { name: new RegExp(ruleName) }).click();
      await main.getByRole("button", { name: "下一步" }).click();
      await main.getByRole("button", { name: "下一步" }).click();
      await main.getByRole("textbox", { name: "日志样本", exact: true }).fill(sample);
      await main.getByRole("button", { name: "验证样本" }).click();
      await expect(
        main.getByRole("region", { name: "样本试算" }).getByRole("button", { name: scenario.eventClass, exact: true }),
      ).toBeVisible();
      await expect(main.getByRole("definition").filter({ hasText: /^解析成功$/ })).toBeVisible();
      await main.getByRole("button", { name: "下一步" }).click();
      await main.getByRole("button", { name: "下一步", exact: true }).click();
      const credential = main.getByRole("region", { name: "设备令牌" });
      await expect(credential).toBeVisible();
      const token = (await credential.locator("code").textContent())?.trim();
      expect(token).toBeTruthy();
      const inputs = (await (await admin.get("/api/v1/ingest/inputs", { params: { q: inputName } })).json()).data.items;
      const input = inputs.find((item: { name: string }) => item.name === inputName);
      expect(input).toBeTruthy();
      await expect
        .poll(
          async () =>
            (
              await device.post(`/api/v1/ingest/events/${input.id}`, {
                data: sample,
                headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
              })
            ).status(),
          { timeout: 35000, intervals: [500] },
        )
        .toBe(202);
      const output = execFileSync(
        "go",
        [
          "run",
          "./tests/integration/kafka-read",
          "-brokers",
          environment.SPX_E2E_KAFKA_BROKERS,
          "-topic",
          environment.SPX_E2E_EVENT_TOPIC,
          "-input",
          input.id,
          "-timeout",
          "30s",
        ],
        { cwd: process.env.SPX_E2E_ROOT, encoding: "utf8", timeout: 45000 },
      );
      const event = z
        .object({ time: z.int(), metadata: z.object({ uid: z.uuid() }).passthrough() })
        .passthrough()
        .parse(JSON.parse(output));
      expect(event).toMatchObject({
        class_uid: scenario.classUID,
        ...scenario.expected,
        metadata: {
          spx: { input_id: input.id, "parse.outcome": "ok" },
          transformation_info_list: [expect.objectContaining({ uid: rule.id, name: ruleName })],
        },
      });
      expect(Number.isSafeInteger(event.time)).toBe(true);
      if (!environment.SPX_E2E_VERIFY_EVENT_STORE) {
        test.info().annotations.push({ type: "ClickHouse", description: "未启用 ClickHouse 回读" });
        return;
      }
      const params = { from: new Date(event.time).toISOString(), to: new Date(event.time + 1).toISOString() };
      await expect
        .poll(
          async () => {
            const response = await admin.get(`/api/v1/ingest/events/${event.metadata.uid}`, { params });
            if (response.status() === 404) return null;
            expect(response.status()).toBe(200);
            return (await response.json()).data;
          },
          { timeout: 30_000 },
        )
        .toEqual(event);
    } finally {
      await device.dispose();
      await admin.dispose();
    }
  });
}
