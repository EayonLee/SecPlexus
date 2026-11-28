import { expect, request, test } from "@playwright/test";
import { z } from "zod";

import { execFileSync } from "node:child_process";
import { randomBytes } from "node:crypto";

const environment = z
  .object({
    SPX_E2E_BASE_URL: z.url(),
    SPX_E2E_USERNAME: z.string().min(1),
    SPX_E2E_PASSWORD: z.string().min(1),
    SPX_E2E_KAFKA_BROKERS: z.string().min(1),
    SPX_E2E_EVENT_TOPIC: z.string().min(1),
  })
  .parse(process.env);
const baseURL = environment.SPX_E2E_BASE_URL;
const clickhouseURL = process.env.SPX_E2E_CLICKHOUSE_URL;
const clickhouseDatabase = process.env.SPX_E2E_CLICKHOUSE_DATABASE ?? "secplexus";

const cases = [
  {
    name: "HTTP 薄日志",
    eventClass: "HTTP 活动",
    classUID: 4002,
    sample: { method: "GET" },
    fields: [["http_request.http_method", "method", "string"]],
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
      ["src_endpoint.ip", "src", "string"],
      ["query.hostname", "query", "string"],
      ["answers", "records", "array"],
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
      await main.getByLabel("数据源厂商", { exact: true }).fill("Field QA");
      await main.getByLabel("数据源产品", { exact: true }).fill("Isolated");
      await main.getByLabel("规则描述", { exact: true }).fill(scenario.name);
      await main.getByRole("combobox", { name: "事件类型", exact: true }).click();
      await page.getByRole("option", { name: scenario.eventClass, exact: true }).click();
      await main.getByRole("textbox", { name: "日志样本", exact: true }).fill(sample);
      await main.getByRole("button", { name: "提取字段", exact: true }).last().click();
      await main.getByRole("button", { name: "字段映射", exact: true }).last().click();
      await expect(main.locator('[data-mapping-path="activity_id"]')).toBeVisible();
      for (const [target, source, type] of scenario.fields) {
        let row = main.locator(`[data-mapping-path="${target}"]`);
        if (!(await row.count())) {
          await main.getByRole("button", { name: "添加字段映射", exact: true }).click();
          const picker = main.getByRole("combobox", { name: "搜索标准字段", exact: true });
          await picker.fill(target);
          await page.getByRole("option", { name: new RegExp(target.replaceAll(".", "\\.")) }).click();
          row = main.locator(`[data-mapping-path="${target}"]`);
        }
        const picker = row.getByRole("combobox").first();
        await picker.fill(source);
        await page.getByRole("option", { name: `${source} ${type}`, exact: true }).click();
      }
      await main.getByRole("button", { name: "验证输出", exact: true }).click();
      await expect(main.getByText("解析成功", { exact: true })).toBeVisible();
      await main.getByRole("button", { name: "新建", exact: true }).click();
      const savedRule = main.getByRole("link", { name: ruleName, exact: true });
      await expect(savedRule).toBeVisible();
      if (scenario.classUID === 4002) {
        const href = await savedRule.getAttribute("href");
        if (!href) throw new Error("Saved rule link has no target");
        const detail = await page.context().newPage();
        await detail.goto(href);
        const detailMain = detail.getByRole("main");
        await expect(detailMain.getByLabel("名称", { exact: true })).toHaveValue(ruleName);
        await detailMain.getByRole("list", { name: "解析规则" }).getByRole("button", { name: "字段映射" }).click();
        const method = detailMain.locator('[data-mapping-path="http_request.http_method"]');
        await expect(method.getByRole("combobox").first()).toHaveValue("method");
        await expect(method.getByRole("combobox").first()).toBeDisabled();
        await detailMain.getByRole("button", { name: "编辑", exact: true }).click();
        await detailMain.getByRole("textbox", { name: "日志样本", exact: true }).fill(sample);
        await detailMain.getByRole("button", { name: "提取字段", exact: true }).last().click();
        await detailMain.getByRole("button", { name: "字段映射", exact: true }).last().click();
        await expect(method.getByRole("combobox").first()).toHaveValue("method");
        await expect(method.getByRole("combobox").first()).toBeEnabled();
        await detail.setViewportSize({ width: 1000, height: 800 });
        await expect(method).toBeVisible();
        expect(await detail.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(1000);
        await detailMain.getByRole("button", { name: "语言", exact: true }).click();
        await expect(detailMain.getByRole("button", { name: "Language", exact: true })).toBeVisible();
        await expect(method).toContainText("HTTP Method");
        await expect(method.getByRole("combobox").first()).toHaveValue("method");
        await detailMain.getByRole("button", { name: "Language", exact: true }).click();
        await expect(detailMain.getByRole("button", { name: "语言", exact: true })).toBeVisible();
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
      await expect(main.getByRole("region", { name: "事件预览" })).toContainText("解析成功");
      await main.getByRole("button", { name: "下一步" }).click();
      await main.getByRole("button", { name: "创建并启用" }).click();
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
        metadata: { spx: { input_id: input.id, parsing_rule_id: rule.id, "parse.outcome": "ok" } },
      });
      expect(Number.isSafeInteger(event.time)).toBe(true);
      if (!clickhouseURL) {
        test.info().annotations.push({ type: "ClickHouse", description: "未启用 ClickHouse 回读" });
        return;
      }
      expect(clickhouseDatabase).toMatch(/^[a-zA-Z_][a-zA-Z0-9_]*$/);
      let stored: string | undefined;
      await expect
        .poll(
          async () => {
            const sql = `SELECT event_json FROM ${clickhouseDatabase}.events FINAL WHERE event_time = fromUnixTimestamp64Milli(${event.time}) AND event_id='${event.metadata.uid}' FORMAT JSONEachRow`;
            const response = await fetch(clickhouseURL, { method: "POST", body: sql });
            if (!response.ok) throw new Error(`ClickHouse query failed: ${response.status}`);
            const text = await response.text();
            stored = text.trim() ? JSON.parse(text.trim()).event_json : undefined;
            return Boolean(stored);
          },
          { timeout: 30000, intervals: [250, 500, 1000] },
        )
        .toBe(true);
      if (!stored) throw new Error("Event not found in ClickHouse");
      expect(JSON.parse(stored)).toEqual(event);
    } finally {
      await device.dispose();
      await admin.dispose();
    }
  });
}
