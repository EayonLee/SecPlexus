import { type APIRequestContext, expect, request, test } from "@playwright/test";
import { z } from "zod";

import { randomBytes } from "node:crypto";
import { readFile } from "node:fs/promises";

const environment = z
  .object({
    SPX_E2E_BASE_URL: z.url(),
    SPX_E2E_USERNAME: z.string().min(1),
    SPX_E2E_PASSWORD: z.string().min(1),
    SPX_E2E_INGEST_LOG: z.string().min(1),
  })
  .parse(process.env);
const baseURL = environment.SPX_E2E_BASE_URL;
async function csrf(api: APIRequestContext) {
  const response = await api.get("/api/v1/iam/auth/context");
  expect(response.status()).toBe(200);

  return (await response.json()).data.csrf_token as string;
}

async function login(username: string, password: string) {
  const api = await request.newContext({ baseURL });
  const response = await api.post("/api/v1/iam/auth/login", {
    data: { username, password },
    headers: { Origin: baseURL, "X-CSRF-Token": await csrf(api) },
  });
  expect(response.status()).toBe(200);

  return api;
}

test("单页 VRL 先解析字段再设置 OCSF 映射", async ({ page }) => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  await page.context().addCookies((await admin.storageState()).cookies);
  const name = `vrl-network-${randomBytes(6).toString("hex")}`;
  const script = 'log = parse_json!(.message)\n. = {"fields":{"source_ip":log.src}}';
  try {
    await page.goto("/ingest/parsing-rules/new");
    const main = page.getByRole("main");
    await main.getByLabel("名称", { exact: true }).fill(name);
    await main.getByLabel("厂商", { exact: true }).fill("Fixture");
    await main.getByLabel("产品", { exact: true }).fill("Wire transport");
    const sample = main.getByRole("textbox", { name: "样本 1", exact: true });
    await sample.fill('{"src":"192.0.2.7"}');
    await main.getByText("匹配条件", { exact: true }).click();
    await main.getByRole("button", { name: "添加条件", exact: true }).click();
    await main.getByRole("textbox", { name: "每行一个值", exact: true }).fill('"src"');
    await main.getByRole("button", { name: "测试匹配", exact: true }).click();
    await expect(main.getByRole("status").filter({ hasText: /^匹配$/ })).toBeVisible();
    const editor = main.getByRole("textbox", { name: "VRL 脚本", exact: true });
    const parse = main.getByRole("button", { name: "解析样例日志" });
    const save = main.getByRole("button", { name: "保存", exact: true });
    await editor.focus();
    await page.keyboard.insertText(". =");
    await parse.click();
    await expect(save).toBeDisabled();
    await main.getByRole("button", { name: /第 1 行，第/ }).click();
    await expect(editor).toBeFocused();

    await editor.press("Home");
    await editor.press("Shift+End");
    await page.keyboard.insertText(script);
    await expect(parse).toBeEnabled();
    const preview = page.waitForResponse(
      (response) =>
        response.url().endsWith("/api/v1/ingest/parsing-rules/preview") && response.request().method() === "POST",
    );
    await parse.click();
    const parsed = await preview;
    expect(parsed.status()).toBe(200);
    expect(parsed.request().postDataJSON()).toMatchObject({
      phase: "fields",
      parser: { type: "vrl" },
    });
    const result = (await parsed.json()).data;
    expect(result.samples[0].candidates[0].fields).toMatchObject([
      { path: "/source_ip", value_type: "string", display: "192.0.2.7" },
    ]);
    await expect(parse).toBeDisabled();
    await expect(save).toBeDisabled();
    await sample.fill('{"src":"192.0.2.8"}');
    await expect(parse).toBeEnabled();
    await expect(save).toBeDisabled();
    await sample.fill('{"src":"192.0.2.7"}');
    await expect(parse).toBeDisabled();
    const addType = main.getByRole("combobox", { name: "添加事件类型" });
    await addType.fill("4001");
    await expect(page.getByRole("option", { name: "网络活动", exact: true })).toBeVisible();
    await addType.press("ArrowDown");
    await addType.press("Enter");
    await expect(main.getByRole("button", { name: "网络活动", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(main.getByRole("table").last().getByRole("columnheader", { name: "默认值" })).toBeVisible();
    await main
      .getByRole("row")
      .filter({ hasText: "src_endpoint.ip" })
      .getByRole("combobox", { name: "源字段" })
      .fill("/source_ip");
    await page.getByRole("option", { name: /source_ip/ }).click();
    await expect(main.getByRole("row").filter({ hasText: "src_endpoint.ip" })).toContainText("192.0.2.7");
    await main.getByRole("row").filter({ hasText: "activity_id" }).getByRole("combobox", { name: "默认值" }).click();
    await page.getByRole("option", { name: "流量", exact: true }).click();
    const severity = main.getByRole("row").filter({ hasText: "severity_id" }).getByRole("combobox", { name: "默认值" });
    await severity.click();
    await page.getByRole("option", { name: "未知", exact: true }).click();
    await expect(severity).toContainText("未知");
    await severity.click();
    await expect(page.getByRole("option", { name: "未知", exact: true })).toHaveAttribute("aria-selected", "true");
    await page.keyboard.press("Escape");
    await main
      .getByRole("row")
      .filter({ has: page.locator("code").filter({ hasText: /^time$/ }) })
      .getByRole("combobox", { name: "类型", exact: true })
      .click();
    await page.getByRole("option", { name: "接收时间", exact: true }).click();
    await main.getByRole("button", { name: "预览标准事件" }).click();
    await expect(save).toBeEnabled();
    const createRequest = page.waitForResponse(
      (response) =>
        response.url().endsWith("/api/v1/ingest/parsing-rules") && response.request().method() === "POST",
    );
    await save.click();
    const created = await createRequest;
    expect(created.status()).toBe(201);
    const receipt = z.object({ request_id: z.string(), data: z.object({ id: z.uuid() }) }).parse(await created.json());
    await expect(page.getByRole("link", { name, exact: true })).toBeVisible();
    await expect.poll(async () => {
      const entries = (await readFile(environment.SPX_E2E_INGEST_LOG, "utf8")).split("\n").slice(0, -1);
      const records = z.array(z.looseObject({ event: z.string().optional(), request_id: z.string().optional() })).parse(
        entries.map((entry) => JSON.parse(entry)),
      );
      return records.filter((entry) => entry.event === "ingest.management.completed" && entry.request_id === receipt.request_id);
    }).toEqual([expect.objectContaining({
      service: "ingest",
      event: "ingest.management.completed",
      outcome: "success",
      operation: "create",
      target_type: "parsing_rule",
      target_id: receipt.data.id,
    })]);
  } finally {
    await admin.dispose();
  }
});

test("新增第六条样本和删除尾页最后一条均定位到可编辑的报文", async ({ page }) => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  try {
    await page.context().addCookies((await admin.storageState()).cookies);
    await page.goto("/ingest/parsing-rules/new");
    const main = page.getByRole("main");
    await main.getByLabel("名称", { exact: true }).fill("Pagination");
    await main.getByLabel("厂商", { exact: true }).fill("Example");
    await main.getByLabel("产品", { exact: true }).fill("Edge");
    await main.getByLabel("规则描述", { exact: true }).fill("Sample pagination");
    const samples = page.getByRole("region", { name: "日志样本", exact: true });
    const add = samples.getByRole("button", { name: "添加样本", exact: true });
    const pager = samples.getByRole("navigation", { name: "分页导航" });
    for (let number = 1; number <= 6; number++) {
      if (number > 1) await add.click();
      const field = samples.getByRole("textbox", { name: `样本 ${number}`, exact: true });
      if (number > 1) await expect(field).toBeFocused();
      await field.fill(JSON.stringify({ number }));
    }
    await expect(samples.getByRole("textbox")).toHaveCount(1);
    await pager.getByRole("button", { name: "上一页" }).click();
    await expect(samples.getByRole("textbox")).toHaveCount(5);
    await pager.getByRole("button", { name: "下一页" }).click();
    await expect(samples.getByRole("textbox", { name: "样本 6", exact: true })).toHaveValue('{"number":6}');
    await samples.getByRole("button", { name: "移除样本 6", exact: true }).click();
    await expect(pager).toHaveCount(0);
    await expect(samples.getByRole("textbox", { name: "样本 5", exact: true })).toBeFocused();
    for (let number = 1; number <= 5; number++) {
      const row = samples.getByRole("textbox", { name: `样本 ${number}`, exact: true });
      await expect(row).toHaveValue(JSON.stringify({ number }));
    }
  } finally {
    await admin.dispose();
  }
});

test("已安装的天眼模板可选择、重放并复制 50 条样本", async ({ page }) => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  await page.context().addCookies((await admin.storageState()).cookies);
  const name = `skyeye-samples-${randomBytes(6).toString("hex")}`;
  const main = page.getByRole("main");
  const parseLogsButton = main.getByRole("button", { name: "解析样例日志", exact: true });
  const headers = { Origin: baseURL, "X-CSRF-Token": await csrf(admin) };
  let owned: string | undefined;
  let copyID: string | undefined;
  try {
    const catalog = await admin.get("/api/v1/ingest/parsing-rules", {
      params: { template: true, q: "天眼", limit: 20 },
    });
    const template = (await catalog.json()).data.items.find(
      (item: { input_protocol?: string }) => item.input_protocol === "kafka",
    );
    expect(template).toBeDefined();
    await page.goto("/ingest/inputs/new");
    await main.getByRole("combobox", { name: "接入模板" }).click();
    await page.getByRole("option", { name: template.name + " · Kafka", exact: true }).click();
    await expect(main.getByText(template.product_name, { exact: true }).first()).toBeVisible();
    const data = (await (await admin.get(`/api/v1/ingest/parsing-rules/${template.id}`)).json()).data;
    await page.goto(`/ingest/parsing-rules/${template.id}`);
    await expect(main.getByRole("textbox", { name: "样本 1", exact: true })).toHaveValue(data.samples[0]);
    await expect(main.getByRole("region", { name: "事件预览" })).toContainText("HTTP 活动");
    await main.screenshot({ path: test.info().outputPath("skyeye-workbench-desktop.png") });
    await page.getByRole("button", { name: "切换到深色模式" }).click();
    await expect(page.locator("html")).toHaveClass(/dark/);
    await main.screenshot({ path: test.info().outputPath("skyeye-workbench-dark.png") });
    await page.getByRole("button", { name: "切换到浅色模式" }).click();
    await page.setViewportSize({ width: 1000, height: 800 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(1000);
    await main.screenshot({ path: test.info().outputPath("skyeye-workbench-narrow.png") });
    await page.setViewportSize({ width: 1440, height: 1000 });
    const samples = Array.from({ length: 50 }, (_, index) => data.samples[index % data.samples.length] as string);
    const reply = await admin.post("/api/v1/ingest/parsing-rules", {
      headers,
      data: {
        name,
        vendor_name: data.vendor_name,
        product_name: data.product_name,
        description: data.description,
        definition: data.definition,
        samples,
      },
    });
    expect(reply.status()).toBe(201);
    owned = (await reply.json()).data.id as string;
    await page.goto(`/ingest/parsing-rules/${owned}?copy=1`);
    await main.getByLabel("名称", { exact: true }).fill(name + "-copy");
    await expect(main.getByRole("button", { name: "添加样本" })).toBeDisabled();
    await expect(main.getByRole("textbox", { name: "样本 1", exact: true })).toHaveValue(samples[0]);
    const pager = main.getByRole("navigation", { name: "分页导航" });
    for (let pageNumber = 2; pageNumber <= 5; pageNumber++) await pager.getByRole("button", { name: "下一页" }).click();
    await expect(main.getByRole("textbox", { name: "样本 25", exact: true })).toHaveValue(samples[24]);
    await pager.getByRole("button", { name: "末页", exact: true }).click();
    await expect(main.getByRole("textbox", { name: "样本 50", exact: true })).toHaveValue(samples[49]);
    const last = main.getByRole("textbox", { name: "样本 50", exact: true });
    await last.fill("好".repeat(22000));
    await pager.getByRole("button", { name: "首页", exact: true }).click();
    await expect(last).toHaveCount(0);
    await parseLogsButton.click();
    await expect(last).toBeFocused();
    await expect(last).toHaveAccessibleDescription(/66000|66,000/);
    await last.fill(samples[49]);
    await parseLogsButton.click();
    await expect(parseLogsButton).toBeDisabled();
    await main.getByRole("button", { name: "预览标准事件" }).click();
    await expect(main.getByText("OCSF JSON", { exact: true }).first()).toBeVisible();
    const save = page.waitForResponse(
      (response) => response.url().endsWith("/api/v1/ingest/parsing-rules") && response.request().method() === "POST",
    );
    await main.getByRole("button", { name: "保存", exact: true }).click();
    const response = await save;
    expect(response.status()).toBe(201);
    const saved = (await response.json()).data;
    copyID = saved.id;
    expect(saved.samples).toEqual(samples);
    expect(saved.definition).toEqual(data.definition);
  } finally {
    for (const id of [copyID, owned])
      if (id)
        expect(
          (
            await admin.delete(`/api/v1/ingest/parsing-rules/${id}?version=1`, {
              headers: { Origin: baseURL, "X-CSRF-Token": await csrf(admin) },
            })
          ).status(),
        ).toBe(204);
    await admin.dispose();
  }
});

test("NDS Syslog 样例可在工作台解析、编辑与保存", async ({ page }) => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  await page.context().addCookies((await admin.storageState()).cookies);
  const main = page.getByRole("main");
  let id: string | undefined;
  try {
    const list = await admin.get("/api/v1/ingest/parsing-rules", {
      params: { template: true, q: "网络流量采集与威胁检测系统", limit: 20 },
    });
    const template = (await list.json()).data.items.find(
      (item: { input_protocol?: string }) => item.input_protocol === "syslog",
    );
    expect(template).toBeDefined();
    await page.goto("/ingest/inputs/new");
    await main.getByRole("combobox", { name: "接入模板" }).click();
    await page.getByRole("option", { name: template.name + " · Syslog", exact: true }).click();
    await expect(main.getByText(template.product_name, { exact: true }).first()).toBeVisible();
    await page.goto(`/ingest/parsing-rules/${template.id}?copy=1`);
    const script = main.getByRole("textbox", { name: "VRL 脚本", exact: true });
    const original = (await (await admin.get(`/api/v1/ingest/parsing-rules/${template.id}`)).json()).data.definition
      .parser.source;
    await main.getByLabel("名称", { exact: true }).fill(`nds-rule-${randomBytes(6).toString("hex")}`);
    await script.focus();
    await page.keyboard.insertText("# Validated for NDS Syslog\n");
    const parseLogs = main.getByRole("button", { name: "解析样例日志", exact: true });
    await parseLogs.click();
    await expect(parseLogs).toBeDisabled();
    await main.getByRole("button", { name: "预览标准事件" }).click();
    await expect(main.getByRole("region", { name: "事件预览" }).getByRole("table").first()).toBeVisible();
    const commit = page.waitForResponse(
      (response) => response.request().method() === "POST" && response.url().endsWith("/api/v1/ingest/parsing-rules"),
    );
    await main.getByRole("button", { name: "保存", exact: true }).click();
    const response = await commit;
    expect(response.status()).toBe(201);
    const saved = (await response.json()).data;
    id = saved.id;
    expect(saved.definition.parser.source).toBe("# Validated for NDS Syslog\n" + original);
    await page.goto(`/ingest/parsing-rules/${saved.id}?edit=1`);
    await expect(script).toBeVisible();
    await expect(main.locator(".view-lines")).toContainText("# Validated for NDS Syslog");
  } finally {
    if (id)
      expect(
        (
          await admin.delete(`/api/v1/ingest/parsing-rules/${id}?version=1`, {
            headers: { Origin: baseURL, "X-CSRF-Token": await csrf(admin) },
          })
        ).status(),
      ).toBe(204);
    await admin.dispose();
  }
});

test("模板请求完成前可识别加载状态，当前菜单随后显示已安装模板", async ({ page }) => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  const pending = Promise.withResolvers<void>();
  await page.context().addCookies((await admin.storageState()).cookies);
  await page.context().addCookies([{ name: "spx-locale", value: "en", url: baseURL, httpOnly: true, sameSite: "Lax" }]);
  await page.route(
    (url) => url.pathname.endsWith("/parsing-rules") && url.searchParams.get("template") === "true",
    async (route) => {
      await pending.promise;
      await route.continue();
    },
  );
  try {
    await page.goto("/ingest/inputs/new");
    await page.getByRole("combobox", { name: "Input template" }).click();
    await expect(page.getByRole("option", { name: "Manual setup" })).toBeEnabled();
    await expect(page.getByRole("status", { name: "Loading input templates" })).toBeVisible();
    pending.resolve();
    await expect(
      page.getByRole("option", { name: "奇安信-网络流量采集与威胁检测系统（NDS V4 Syslog） · Syslog" }),
    ).toBeVisible();
    await expect(page.getByRole("status", { name: "Loading input templates" })).toHaveCount(0);
    await expect(page.getByRole("option", { name: "奇安信-天眼流量探针（JSON） · Kafka", exact: true })).toBeVisible();
    await expect(page.getByRole("option", { name: /FortiGate|NGINX/i })).toHaveCount(0);

    const catalog = await admin.get("/api/v1/ingest/parsing-rules", { params: { template: true, limit: 20 } });
    const templates = (await catalog.json()).data.items as {
      name: string;
      description: string;
      product_name: string;
    }[];
    const skyeye = templates.filter((rule) =>
      ["奇安信-天眼流量探针（JSON）", "奇安信-网络流量采集与威胁检测系统（NDS V4 Syslog）"].includes(rule.name),
    );
    expect(skyeye).toHaveLength(2);
    for (const locale of ["en", "zh-CN"]) {
      await page.context().addCookies([{ name: "spx-locale", value: locale, url: baseURL }]);
      await page.goto("/ingest/parsing-rules");
      for (const rule of skyeye) {
        const row = page.getByRole("row").filter({ has: page.getByRole("link", { name: rule.name, exact: true }) });
        await expect(row).toContainText("奇安信");
        await expect(row).toContainText(rule.product_name);
        await expect(row).toContainText(rule.description);
      }
    }
  } finally {
    pending.resolve();
    await admin.dispose();
  }
});
