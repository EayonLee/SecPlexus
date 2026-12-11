import { type APIRequestContext, expect, request, test } from "@playwright/test";
import { z } from "zod";

import en from "../../messages/en.json";
import zh from "../../messages/zh-CN.json";
import { execFileSync } from "node:child_process";
import { randomBytes, randomUUID } from "node:crypto";
import { createSocket } from "node:dgram";
import { connect, createServer } from "node:net";
import { once } from "node:events";

const environment = z
  .object({
    SPX_E2E_BASE_URL: z.url(),
    SPX_E2E_USERNAME: z.string().min(1),
    SPX_E2E_PASSWORD: z.string().min(1),
    SPX_E2E_KAFKA_BROKERS: z.string().min(1),
    SPX_E2E_INPUT_TOPIC: z.string().min(1),
    SPX_E2E_EVENT_TOPIC: z.string().min(1),
    SPX_E2E_EVENT_FAILURE_TOPIC: z.string().min(1),
    SPX_E2E_VERIFY_EVENT_STORE: z.literal("1").optional(),
  })
  .parse(process.env);
const baseURL = environment.SPX_E2E_BASE_URL;
// 用例在 web 目录下运行，go run 需要仓库根目录；由 harness 传入。
const repositoryRoot = process.env.SPX_E2E_ROOT ?? process.cwd();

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

async function seedHttpInput(admin: APIRequestContext) {
  const response = await admin.post("/api/v1/ingest/inputs", {
    headers: { Origin: baseURL, "X-CSRF-Token": await csrf(admin) },
    data: { name: `layout-${randomBytes(6).toString("hex")}`, protocol: "http" },
  });
  expect(response.status()).toBe(201);
}

// 多个接入共用事件主题。只验证本用例创建的接入产生的消息。
function readTopic(topic: string, input: string, count = 1): unknown {
  const output = execFileSync(
    "go",
    [
      "run",
      "./tests/integration/kafka-read",
      "-brokers",
      environment.SPX_E2E_KAFKA_BROKERS,
      "-topic",
      topic,
      "-timeout",
      "30s",
      "-input",
      input,
      "-count",
      String(count),
    ],
    { cwd: repositoryRoot, encoding: "utf8", timeout: 120000 },
  );

  return JSON.parse(output);
}

function readEvent(input: string) {
  return z
    .object({
      metadata: z.object({
        product: z.object({ name: z.string(), vendor_name: z.string() }),
        transformation_info_list: z.array(z.object({ uid: z.uuid(), name: z.string() })),
        uid: z.string(),
        version: z.string(),
        spx: z.object({
          input_id: z.string(),

          "parse.outcome": z.string(),

          parsing_rule_version: z.int().positive(),
        }),
      }),
      class_uid: z.number(),
      activity_id: z.number(),
      type_uid: z.number(),
      src_endpoint: z.object({ ip: z.string() }),
    })
    .parse(readTopic(environment.SPX_E2E_EVENT_TOPIC, input));
}

function mapping(class_uid: number, activity: number, paths: Record<string, string>, severityPath?: string) {
  return {
    class_uid,
    fields: [
      { target_path: "time", default: { type: "received_at" } },
      { target_path: "activity_id", default: { type: "integer", value: String(activity) } },
      { target_path: "severity_id", source_path: severityPath, default: { type: "integer", value: "0" } },
      ...Object.entries(paths).map(([target_path, source_path]) => ({ target_path, source_path })),
    ],
  };
}

function definition(source: string, output_mappings: ReturnType<typeof mapping>[]) {
  return {
    parser: { type: "vrl", source },
    additional_fields: [],
    event_contract_version: "v1",
    output_mappings,
  };
}

// 一个流程验证 Web 同源管理、IAM 权限、Ingest 推送和 Kafka 产出。
test("数据接入可在页面完成创建，并真实接收设备推送", async ({ page }) => {
  test.setTimeout(150_000);
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  const device = await request.newContext({ baseURL });
  await page.context().addCookies((await admin.storageState()).cookies);
  const suffix = randomBytes(4).toString("hex");
  const parsingRuleName = `e2e-parsing-rule-${suffix}`;
  const inputName = `e2e-input-${suffix}`;
  const sample = '{"src":"192.0.2.7","host":"  e2e-host  "}';
  const sheet = page.getByRole("main");

  try {
    const catalogPath = "/api/v1/ingest/event-schema";
    expect((await device.get(catalogPath)).status()).toBe(401);
    const catalog = await admin.get(catalogPath);
    expect(catalog.status()).toBe(200);
    expect(await catalog.json()).toMatchObject({
      data: {
        ocsf_version: "1.10.0",
        contract_version: "v1",
        classes: expect.arrayContaining([
          expect.objectContaining({ class_uid: 4001, name: expect.objectContaining({ "zh-CN": "网络活动" }) }),
        ]),
      },
    });
    const classResponse = await admin.get(`${catalogPath}/classes/4001`);
    expect(classResponse.status()).toBe(200);
    expect(await classResponse.json()).toMatchObject({
      data: {
        class_uid: 4001,
        fields: expect.arrayContaining([
          expect.objectContaining({
            path: "src_endpoint.ip",
            logical_type: "ip_t",
            name: expect.objectContaining({ "zh-CN": "源 IP" }),
          }),
          expect.objectContaining({
            path: "activity_id",
            enum: expect.arrayContaining([
              expect.objectContaining({ value: 6, name: expect.objectContaining({ en: "Traffic" }) }),
            ]),
          }),
          expect.objectContaining({
            path: "activity_name",
            condition: expect.objectContaining({ en: expect.stringContaining("99") }),
          }),
        ]),
      },
    });
    expect((await admin.get(`${catalogPath}/classes/6003`)).status()).toBe(200);
    expect((await admin.get(`${catalogPath}/classes/3007`)).status()).toBe(200);
    const allFields = (await (await admin.get(`${catalogPath}/fields`)).json()).data.fields;
    const destinations = allFields.filter((field: { path: string }) => field.path === "dst_endpoint.ip");
    expect(destinations).toHaveLength(1);
    expect(destinations[0].usages).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ class_uid: 3002 }),
        expect.objectContaining({ class_uid: 4001 }),
      ]),
    );
    const script = ["log = parse_json!(.message)", '. = {"fields": {"source": log.src}}'].join("\n");
    const rules = "/api/v1/ingest/parsing-rules";
    expect(
      (
        await device.post(rules + "/preview", {
          data: {
            definition: definition(script, [mapping(4001, 6, { "src_endpoint.ip": "/source" })]),
            samples: [sample],
          },
        })
      ).status(),
    ).toBe(403);
    const headers = { Origin: baseURL, "X-CSRF-Token": await csrf(admin) };
    for (const [path, status, code] of [
      [rules + "/not-an-id", 400, "invalid_request"],
      ["/api/v1/ingest/no-route", 404, "not_found"],
    ] as const) {
      const rejected = await admin.get(path);
      expect(rejected.status()).toBe(status);
      const body = await rejected.json();
      expect(body.code).toBe(code);
      expect(body.request_id).toBe(rejected.headers()["x-request-id"]);
    }
    const method = await admin.put(rules, { headers });
    expect(method.status()).toBe(405);
    expect(method.headers().allow).toContain("GET");
    expect((await method.json()).code).toBe("method_not_allowed");
    const created = await admin.post(rules, {
      data: {
        name: parsingRuleName,
        vendor_name: "E2E Vendor",
        product_name: "E2E Edge",
        description: "Network sample parsing rule",
        samples: [sample],
        definition: definition(script, [mapping(4001, 6, { "src_endpoint.ip": "/source" })]),
      },
      headers,
    });
    expect(created.status()).toBe(201);
    const summary = (await created.json()).data;
    for (const q of [parsingRuleName, "E2E Vendor", "E2E Edge"]) {
      const listing = await admin.get(rules, { params: { q } });
      const payload = (await listing.json()).data;
      expect(payload.total).toBe(1);
      expect(payload.items[0]).toMatchObject({ id: summary.id, version: 1 });
      expect(payload.items[0]).not.toHaveProperty("definition");
      expect(payload.items[0]).not.toHaveProperty("samples");
    }
    const savedPreview = await admin.get(rules + "/" + summary.id + "/preview", { params: { version: 1 } });
    expect(savedPreview.status()).toBe(200);
    expect((await savedPreview.json()).data.verified).toBe(true);
    await page.goto("/ingest/inputs");
    await expect(page.getByRole("combobox", { name: "解析规则", exact: true })).toContainText("全部");
    await page.getByRole("link", { name: "新建接入点", exact: true }).click();
    await sheet.getByLabel("名称", { exact: true }).fill(inputName);
    const picker = sheet.getByRole("combobox", { name: "解析规则" });
    await expect(picker).toBeEnabled();
    await picker.press("ArrowDown");
    await expect(page.getByRole("listbox")).toBeVisible();
    await picker.press("ControlOrMeta+A");
    await picker.pressSequentially("E2E Edge");
    await expect(page.getByRole("option", { name: new RegExp(parsingRuleName) })).toBeVisible();
    await picker.press("ArrowDown");
    await picker.press("Enter");
    await expect(picker).toHaveValue(new RegExp(parsingRuleName));
    await picker.press("ControlOrMeta+A");
    await picker.pressSequentially("no-match-" + suffix);
    await expect(page.getByText("没有匹配的规则")).toBeVisible();
    await expect(page.getByRole("option")).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(picker).toBeFocused();
    await expect(picker).toHaveValue(new RegExp(parsingRuleName));
    await sheet.getByRole("button", { name: "下一步" }).click();
    await sheet.getByRole("button", { name: "下一步" }).click();
    await expect(sheet.getByRole("button", { name: "下一步" })).toBeDisabled();
    await sheet
      .getByRole("textbox", { name: "日志样本", exact: true })
      .fill(JSON.stringify(JSON.parse(sample), null, 2));
    await sheet.getByRole("button", { name: "验证样本" }).click();
    await expect(sheet.getByRole("cell", { name: /192\.0\.2\.7/ })).toBeVisible();
    await sheet.getByRole("button", { name: "下一步" }).click();
    await expect(sheet.getByRole("definition").filter({ hasText: "E2E Vendor" })).toBeVisible();
    await expect(sheet.getByRole("definition").filter({ hasText: "E2E Edge" })).toBeVisible();
    await sheet.getByRole("button", { name: "下一步", exact: true }).click();
    const credential = sheet.getByRole("region", { name: "设备令牌" });
    await expect(credential.getByText("请立即复制该令牌。它只显示一次，之后无法找回。")).toBeVisible();
    const token = (await credential.locator("code").textContent())?.trim();
    await credential.getByRole("button", { name: "完成" }).click();
    await page.reload();
    await expect(credential).toHaveCount(0);
    if (!token) throw new Error("设备令牌未出现");
    const listed = await admin.get("/api/v1/ingest/inputs");
    const input = z
      .object({
        data: z.object({ limit: z.literal(20), items: z.array(z.object({ name: z.string(), id: z.string() })) }),
      })
      .parse(await listed.json())
      .data.items.find((row) => row.name === inputName);
    if (!input) throw new Error("接入点未出现");
    for (const q of [inputName, "E2E Vendor", "E2E Edge"]) {
      const filtered = await admin.get("/api/v1/ingest/inputs", { params: { q, parsing_rule_id: summary.id } });
      expect((await filtered.json()).data).toMatchObject({ limit: 20, items: [{ id: input.id }] });
    }
    const singleInput = await admin.get(`/api/v1/ingest/inputs/${input.id}`);
    expect(singleInput.status()).toBe(200);
    expect((await singleInput.json()).data).toMatchObject({ id: input.id, parsing_rule_id: summary.id });
    const staleBinding = await admin.patch(`/api/v1/ingest/inputs/${input.id}`, {
      data: { parsing_rule_id: summary.id, expected_parsing_rule_version: 2147483647 },
      headers: { Origin: baseURL, "X-CSRF-Token": await csrf(admin) },
    });
    expect(staleBinding.status()).toBe(409);
    expect((await device.get(`/api/v1/ingest/inputs/${input.id}`)).status()).toBe(401);

    const push = async (value: string) =>
      (
        await device.post(`/api/v1/ingest/events/${input.id}`, {
          data: sample,
          headers: { Authorization: `Bearer ${value}`, "Content-Type": "application/json" },
        })
      ).status();
    expect(await push(token)).toBe(202);
    const event = readEvent(input.id);
    expect(event.metadata.spx.input_id).toBe(input.id);
    expect(event.metadata.transformation_info_list[0].uid).toBe(summary.id);
    expect(event.metadata.spx.parsing_rule_version).toBe(summary.version);
    expect(event.metadata.product.vendor_name).toBe("E2E Vendor");
    expect(event.metadata.product.name).toBe("E2E Edge");
    expect(event.metadata.spx["parse.outcome"]).toBe("ok");
    expect(event.metadata.uid).toBeTruthy();
    expect(event.metadata.version).toBe("1.10.0");
    expect(event.type_uid).toBe(event.class_uid * 100 + event.activity_id);
    expect(event.src_endpoint.ip).toBe("192.0.2.7");
    const invalid = await device.post(`/api/v1/ingest/events/${input.id}`, {
      data: '{"src":"invalid-ip"}',
      headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
    });
    expect(invalid.status()).toBe(202);
    const diagnostic = readTopic(environment.SPX_E2E_EVENT_FAILURE_TOPIC, input.id);
    expect(diagnostic).toMatchObject({ input_id: input.id, stage: "normalize", index: 0 });
    expect(JSON.stringify(diagnostic)).not.toContain("invalid-ip");
    await expect
      .poll(async () => {
        const response = await admin.get("/api/v1/iam/audit-events");
        if (!response.ok()) return false;
        const payload = z
          .object({
            data: z.object({
              items: z.array(
                z.object({
                  target_id: z.string().nullish(),
                  action: z.string(),
                  outcome: z.string(),
                }),
              ),
            }),
          })
          .safeParse(await response.json());
        return (
          payload.success &&
          payload.data.data.items.some(
            (item) => item.target_id === input.id && item.action === "ingest.input.write" && item.outcome === "success",
          )
        );
      })
      .toBe(true);

    await expect(page).toHaveURL(new RegExp(`${input.id}$`));
    await expect(page.getByTestId("received-count")).toHaveText(/[1-9]/, { timeout: 15000 });
    await page.goto("/ingest/parsing-rules");
    const row = page.getByRole("row").filter({ has: page.getByRole("link", { name: parsingRuleName, exact: true }) });
    const countsPath = `/api/v1/ingest/inputs/counts-by-parsing-rule?id=${summary.id}`;
    expect((await device.get(countsPath)).status()).toBe(401);
    const counts = await admin.get(countsPath);
    expect(counts.status()).toBe(200);
    expect((await counts.json()).data).toMatchObject({ [summary.id]: 1 });
    await row.getByRole("link", { name: new RegExp(parsingRuleName + " 的 1 个数据接入") }).click();
    await expect(page).toHaveURL(/\/ingest\/inputs\?parsing_rule_id=/);
    await expect(page.getByRole("cell", { name: inputName, exact: true })).toBeVisible();
    const ruleTrigger = page.getByRole("combobox", { name: "解析规则", exact: true });
    const ruleFilter = page.getByRole("combobox", { name: "搜索解析规则", exact: true });
    await expect(ruleTrigger).toContainText(parsingRuleName);
    await ruleTrigger.click();
    await expect(ruleFilter).toHaveValue("");
    await ruleFilter.pressSequentially("E2E sample parser");
    await expect(page.getByRole("option", { name: "E2E sample parser", exact: true })).toBeVisible();
    await page
      .getByRole("option", { name: /^E2E sample parser/ })
      .first()
      .click();
    await expect(page.getByRole("cell", { name: inputName, exact: true })).toHaveCount(0);
    await ruleTrigger.click();
    await expect(ruleFilter).toHaveValue("");
    await ruleFilter.pressSequentially(parsingRuleName);
    await page.getByRole("option", { name: new RegExp(parsingRuleName) }).click();
    await expect(page.getByRole("cell", { name: inputName, exact: true })).toBeVisible();
    const selectedInput = page.getByRole("checkbox", { name: `选择 ${inputName}`, exact: true });
    for (const [action, state] of [
      ["停用", "已停用"],
      ["启用", "已启用"],
    ] as const) {
      await selectedInput.check();
      await page
        .getByText("已选 1 项", { exact: true })
        .locator("..")
        .getByRole("button", { name: action, exact: true })
        .click();
      await page.getByRole("alertdialog").getByRole("button", { name: action, exact: true }).click();
      await expect(
        page.getByRole("row").filter({ has: selectedInput }).getByText(state, { exact: true }),
      ).toBeVisible();
    }
    const actions = page.getByRole("button", { name: `${inputName} 的操作` });
    await actions.click();
    await page.getByRole("menuitem", { name: "编辑配置" }).click();
    await expect(page.getByLabel("名称", { exact: true })).toHaveValue(inputName);
    await page.getByLabel("名称", { exact: true }).fill("Discarded draft");
    await page.keyboard.press("Escape");
    await expect(page.getByLabel("名称", { exact: true })).not.toBeEditable();
    await page.getByRole("button", { name: "编辑配置", exact: true }).click();
    await expect(page.getByLabel("名称", { exact: true })).toHaveValue(inputName);
    await page.getByLabel("名称", { exact: true }).fill(inputName + "-edited");
    const existingRule = (await (await admin.get(`${rules}/${summary.id}`)).json()).data;
    const concurrent = await admin.patch(`${rules}/${summary.id}`, {
      params: { version: existingRule.version },
      data: {
        name: existingRule.name,
        vendor_name: "Updated Vendor",
        product_name: "Updated Product",
        description: existingRule.description,
        definition: existingRule.definition,
        samples: existingRule.samples,
      },
      headers: { Origin: baseURL, "X-CSRF-Token": await csrf(admin) },
    });
    expect(concurrent.status()).toBe(200);
    await expect
      .poll(async () => (await (await admin.get(`/api/v1/ingest/inputs/${input.id}`)).json()).data.product_name)
      .toBe("Updated Product");
    const nextInputStep = page.getByRole("button", { name: "下一步", exact: true });
    for (let step = 0; step < 4; step++) await nextInputStep.click();
    await expect(page.getByLabel("名称", { exact: true })).toHaveValue(inputName + "-edited");
    const binding = page.getByRole("main");
    const editRule = binding.getByRole("combobox", { name: "解析规则", exact: true });
    await page.getByRole("button", { name: "编辑配置", exact: true }).click();
    await expect(editRule).toBeEnabled();
    await editRule.press("ArrowDown");
    await page.getByRole("option", { name: "未绑定规则", exact: true }).click();
    for (let step = 0; step < 3; step++) await nextInputStep.click();
    await binding.getByRole("button", { name: "下一步", exact: true }).click();
    await expect(editRule).toBeDisabled();
    expect((await (await admin.get(`/api/v1/ingest/inputs/${input.id}`)).json()).data.parsing_rule_id).toBeNull();
    await page.getByRole("button", { name: "编辑配置", exact: true }).click();
    await editRule.fill(parsingRuleName);
    await page.getByRole("option", { name: new RegExp(parsingRuleName) }).click();
    await nextInputStep.click();
    await nextInputStep.click();
    await binding.getByRole("textbox", { name: "日志样本", exact: true }).fill(sample);
    await binding.getByRole("button", { name: "验证样本" }).click();
    await nextInputStep.click();
    await binding.getByRole("button", { name: "下一步", exact: true }).click();
    await expect(page.getByRole("button", { name: "编辑配置", exact: true })).toBeVisible();
    expect((await (await admin.get(`/api/v1/ingest/inputs/${input.id}`)).json()).data.parsing_rule_id).toBe(summary.id);
    await page.getByRole("button", { name: "返回列表", exact: true }).click();
    await expect(page).toHaveURL(/\/ingest\/inputs\?parsing_rule_id=/);
    // 解绑时停用。重新绑定后显式启用，避免配置变更自行恢复流量。
    const editedSelection = page.getByRole("checkbox", { name: `选择 ${inputName}-edited`, exact: true });
    const editedActions = page.getByRole("button", { name: `${inputName}-edited 的操作` });
    await editedSelection.check();
    await page
      .getByText("已选 1 项", { exact: true })
      .locator("..")
      .getByRole("button", { name: "启用", exact: true })
      .click();
    await page.getByRole("alertdialog").getByRole("button", { name: "启用", exact: true }).click();
    await expect(
      page.getByRole("row").filter({ has: editedSelection }).getByText("已启用", { exact: true }),
    ).toBeVisible();
    await editedActions.click();
    await page.getByRole("menuitem", { name: "轮换令牌" }).click();
    await page.getByRole("alertdialog").getByRole("button", { name: "轮换令牌" }).click();
    await expect(page.getByRole("dialog").locator("code")).toBeVisible();
    const rotated = (await page.getByRole("dialog").locator("code").textContent())?.trim();
    if (!rotated) throw new Error("新设备令牌未出现");
    expect(rotated !== token).toBe(true);
    await page.getByRole("dialog").getByRole("button", { name: "完成" }).click();
    expect(await push(rotated)).toBe(202);
    expect(await push(token)).toBe(401);

    await editedActions.click();
    await page.getByRole("menuitem", { name: "删除", exact: true }).click();
    await page.getByRole("alertdialog").getByRole("button", { name: "删除", exact: true }).click();
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await expect(page.getByRole("cell", { name: inputName + "-edited", exact: true })).toHaveCount(0);

    await page.goto("/ingest/parsing-rules");
    await expect(page).toHaveURL(/\/ingest\/parsing-rules$/);
    await page.getByRole("button", { name: `${parsingRuleName} 的操作` }).click();
    await page.getByRole("menuitem", { name: "删除", exact: true }).click();
    await page.getByRole("alertdialog").getByRole("button", { name: "删除", exact: true }).click();
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await expect(page.getByRole("cell", { name: parsingRuleName, exact: true })).toHaveCount(0);
  } finally {
    await device.dispose();
    await admin.dispose();
  }
});

test("业务表格的表头与数据列统一左对齐", async ({ page }) => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  try {
    await seedHttpInput(admin);
    await page.context().addCookies((await admin.storageState()).cookies);
    for (const path of [
      "/dashboard",
      "/settings/users",
      "/settings/roles",
      "/settings/audit",
      "/ingest/inputs",
      "/ingest/parsing-rules",
    ]) {
      await page.goto(path);
      const main = page.getByRole("main");
      await expect(main.getByRole("columnheader").first()).toBeVisible();
      const wrong = await main
        .locator("table :is(th, td)")
        .evaluateAll((cells) =>
          cells
            .filter((cell) => cell.getClientRects().length && getComputedStyle(cell).textAlign !== "left")
            .map((cell) => cell.textContent?.trim()),
        );
      expect(wrong, path).toEqual([]);
    }
  } finally {
    await admin.dispose();
  }
});

test("VRL 校验保留坏候选位置并区分失败和缺省值", async () => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  try {
    const script = [
      "log = parse_json!(.message)",
      "severity = if exists(log.severity) { log.severity } else { 0 }",
      '. = [{"class_uid":4001,"fields":{"ip":"192.0.2.5","severity":0}},',
      '{"class_uid":4001,"fields":{"ip":"192.0.2.9","severity":severity}}]',
    ].join("\n");
    const response = await admin.post("/api/v1/ingest/parsing-rules/preview", {
      headers: { Origin: baseURL, "X-CSRF-Token": await csrf(admin) },
      data: {
        phase: "events",
        definition: definition(script, [mapping(4001, 6, { "src_endpoint.ip": "/ip" }, "/severity")]),
        samples: ['{"severity":"bad"}', "{}"],
      },
    });
    expect(response.status()).toBe(200);
    const preview = (await response.json()).data;
    expect(preview.compile_diagnostics).toEqual([]);
    expect(preview.verified).toBe(false);
    expect(preview.samples[0].events).toHaveLength(1);
    expect(preview.samples[0].diagnostics).toMatchObject([{ index: 1, issue: { field: "severity_id" } }]);
    expect(preview.samples[1].events).toHaveLength(2);
    expect(preview.samples[1].events[1].severity_id).toBe(0);
    expect(preview.samples[1].diagnostics).toEqual([]);
  } finally {
    await admin.dispose();
  }
});

test("Ingest 的只读会话可以查看接入和规则预览但不能写入", async ({ page }) => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  const username = `ingest_reader_${randomBytes(6).toString("hex")}`;
  const password = randomBytes(24).toString("hex");
  try {
    await seedHttpInput(admin);
    const user = await admin.post("/api/v1/iam/users", {
      data: { username, display_name: "数据接入观察员", password },
      headers: { Origin: baseURL, "X-CSRF-Token": await csrf(admin) },
    });
    expect(user.status()).toBe(201);
    const reader = await login(username, password);
    try {
      await page.goto("/ingest/inputs");
      await expect(page).toHaveURL(/\/login\?next=/);
      await page.getByRole("textbox", { name: "用户名", exact: true }).fill(username);
      await page.getByLabel("密码", { exact: true }).fill(password);
      await page.getByRole("button", { name: "登录", exact: true }).click();
      await expect(page.getByRole("table")).toBeVisible();
      await expect(page.getByRole("link", { name: "新建接入点", exact: true })).toHaveCount(0);
      await expect(page).toHaveURL(/\/ingest\/inputs$/);
      await page.goto("/ingest/inputs/new");
      await expect(page.getByRole("button", { name: "下一步" })).toHaveCount(0);
      await expect(page.getByText("无权访问", { exact: true })).toBeVisible();
      const rules = await reader.get("/api/v1/ingest/parsing-rules", { params: { q: "E2E sample parser" } });
      expect(rules.status()).toBe(200);
      const [{ id: builtinId, version }] = (await rules.json()).data.items;
      const saved = await reader.get(`/api/v1/ingest/parsing-rules/${builtinId}/preview`, { params: { version } });
      expect(saved.status()).toBe(200);
      expect((await saved.json()).data.verified).toBe(true);
      await page.goto(`/ingest/parsing-rules/${builtinId}?edit=1`);
      await expect(page.getByRole("heading", { name: "E2E sample parser", exact: true })).toBeVisible();
      await expect(page.getByRole("textbox", { name: "名称", exact: true })).toHaveCount(0);
      await expect(page.getByRole("button", { name: "编辑", exact: true })).toHaveCount(0);
      await expect(page.getByRole("region", { name: "事件预览" })).toBeVisible();
      await expect(page.getByRole("button", { name: "保存", exact: true })).toHaveCount(0);
      const draft = await reader.post("/api/v1/ingest/parsing-rules/preview", {
        data: {
          phase: "events",
          definition: definition(". = parse_json!(.message)", []),
          samples: ['{"value":"sample"}'],
        },
        headers: { Origin: baseURL, "X-CSRF-Token": await csrf(reader) },
      });
      expect(draft.status()).toBe(403);
      const rejected = await reader.post("/api/v1/ingest/inputs", {
        data: { name: username, protocol: "http" },
        headers: { Origin: baseURL, "X-CSRF-Token": await csrf(reader) },
      });
      expect(rejected.status()).toBe(403);
    } finally {
      await reader.dispose();
    }
  } finally {
    await admin.dispose();
  }
});

test("接入向导在后续步骤可以回退或直接返回列表", async ({ page }) => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  try {
    await page.context().addCookies((await admin.storageState()).cookies);
    await page.goto("/ingest/inputs/new");
    const main = page.getByRole("main");
    const name = main.getByLabel("名称", { exact: true });
    await name.fill("Navigation draft");
    const next = main.getByRole("button", { name: "下一步", exact: true });
    await next.click();
    await main.getByRole("button", { name: "上一步", exact: true }).click();
    await expect(name).toHaveValue("Navigation draft");
    await next.click();
    await main.locator("header").getByRole("button", { name: "返回列表", exact: true }).click();
    await expect(page).toHaveURL(/\/ingest\/inputs$/);
    await expect(main.getByRole("link", { name: "新建接入点", exact: true })).toBeVisible();
  } finally {
    await admin.dispose();
  }
});

test("Kafka 向导验证连接信息并保存入站配置", async ({ page }) => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  try {
    await page.context().addCookies((await admin.storageState()).cookies);
    await page.goto("/ingest/inputs");
    const sheet = page.getByRole("main");
    await page.getByRole("link", { name: "新建接入点", exact: true }).click();
    await sheet.getByRole("button", { name: "下一步" }).click();
    const name = sheet.getByLabel("名称", { exact: true });
    await expect(name).toBeFocused();
    await expect(name).toHaveAttribute("aria-invalid", "true");
    const inputName = `kafka-input-${randomBytes(4).toString("hex")}`;
    const inputTopic = environment.SPX_E2E_INPUT_TOPIC;
    const publishSample = (timestamp: string) =>
      execFileSync(
        "go",
        [
          "run",
          "./tests/integration/kafka-send",
          "-brokers",
          environment.SPX_E2E_KAFKA_BROKERS,
          "-topic",
          inputTopic,
          "-timestamp",
          timestamp,
          "-message",
          '{"kind":"traffic","source":"192.0.2.10","destination":"192.0.2.20"}',
        ],
        { cwd: repositoryRoot, timeout: 120000 },
      );
    publishSample(new Date(Date.now() - 60_000).toISOString());
    await name.fill(inputName);
    const picker = sheet.getByRole("combobox", { name: "解析规则" });
    await picker.fill("E2E sample parser");
    await page.getByRole("option", { name: /^E2E sample parser/ }).click();
    await sheet.getByRole("button", { name: "下一步" }).click();
    await expect(sheet.getByRole("radio", { name: "HTTP", exact: true })).toBeChecked();
    await sheet.getByRole("radio", { name: "Kafka", exact: true }).click();
    const brokers = sheet.getByLabel("引导服务器");
    const topic = sheet.getByLabel("主题", { exact: true });
    await sheet.getByRole("button", { name: "下一步" }).click();
    await expect(brokers).toBeFocused();
    for (const field of [brokers, topic]) await expect(field).toHaveAttribute("aria-invalid", "true");
    await brokers.fill(environment.SPX_E2E_KAFKA_BROKERS);
    await topic.fill(inputTopic);
    const start = sheet.getByRole("combobox", { name: "首次消费位置" });
    await sheet.getByRole("button", { name: "下一步" }).click();
    await expect(start).toBeFocused();
    await expect(start).toHaveAttribute("aria-invalid", "true");
    await start.press("Enter");
    await page.getByRole("option", { name: "从接入创建时间开始" }).click();

    await sheet.getByRole("button", { name: "下一步" }).click();
    await sheet
      .getByRole("textbox", { name: "日志样本", exact: true })
      .fill('{"kind":"traffic","source":"192.0.2.10","destination":"192.0.2.20"}');
    await sheet.getByRole("button", { name: "验证样本", exact: true }).click();
    await expect(sheet.getByRole("cell", { name: /192\.0\.2\.10/ })).toBeVisible();
    await sheet.getByRole("button", { name: "下一步" }).click();
    const createdResponse = page.waitForResponse(
      (response) => response.url().endsWith("/api/v1/ingest/inputs") && response.request().method() === "POST",
    );
    await sheet.getByRole("button", { name: "下一步", exact: true }).click();
    const created = await createdResponse;
    expect(created.status()).toBe(201);
    const input = (await created.json()).data.input;
    await expect(sheet.getByRole("heading", { name: inputName, exact: true })).toBeVisible();
    await expect(sheet.getByText(inputTopic, { exact: true })).toBeVisible();
    await expect(sheet.getByText("从接入创建时间开始", { exact: true })).toBeVisible();
    // 以数据库记录的创建时间钉住时间边界，避免测试机与数据库的时钟差影响结果。
    publishSample(new Date(Date.parse(input.created_at) + 1).toISOString());
    await expect(sheet.getByTestId("received-count")).toHaveText("1", { timeout: 35000 });
  } finally {
    await admin.dispose();
  }
});

test("控制台布局随偏好切换并在不同路由和刷新后生效", async ({ page }) => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  try {
    await seedHttpInput(admin);
    await page.context().addCookies((await admin.storageState()).cookies);
    await page.setViewportSize({ width: 1440, height: 900 });
    const title = page.getByRole("main").getByRole("heading", { level: 1 });
    const typography = () =>
      title.evaluate((element) => {
        const style = getComputedStyle(element);
        return [style.fontFamily, style.fontSize, style.fontWeight, style.lineHeight, style.letterSpacing];
      });
    await page.goto("/dashboard");
    await expect(title).toBeVisible();
    const reference = await typography();
    for (const path of [
      "/settings/profile",
      "/settings/users",
      "/settings/roles",
      "/settings/audit",
      "/ingest/parsing-rules",
      "/ingest/parsing-rules/new",
      "/ingest/inputs/new",
      "/ingest/inputs",
    ]) {
      await page.goto(path);
      await expect(title).toBeVisible();
      expect(await typography(), path).toEqual(reference);
    }
    const content = page.getByRole("table");
    await expect(content).toBeVisible();
    const width = () => content.evaluate((node) => node.getBoundingClientRect().width);
    await page.getByRole("button", { name: "主题设置" }).click();
    await page.getByLabel("全宽布局", { exact: true }).click();
    const full = await width();
    await page.getByLabel("居中布局", { exact: true }).click();
    await expect.poll(width).toBeLessThan(full - 40);
    await page.keyboard.press("Escape");
    await page.goto("/settings/users");
    await page.reload();
    await expect(page.locator("html")).toHaveAttribute("data-content-layout", "centered");
    const centered = await width();
    await page.getByRole("button", { name: "主题设置" }).click();
    await page.getByLabel("全宽布局", { exact: true }).click();
    await expect.poll(width).toBeGreaterThan(centered + 40);
    await page.keyboard.press("Escape");
    await page.goto("/ingest/inputs/new?via=syslog");
    const progress = page.getByRole("list", { name: "新建接入点" });
    const source = page.getByRole("region", { name: "日志来源", exact: true });
    const summary = page.getByRole("region", { name: "日志解析", exact: true });
    for (const w of [2560, 1440, 390]) {
      await page.setViewportSize({ width: w, height: 900 });
      const left = await source.boundingBox(),
        right = await summary.boundingBox(),
        outer = await progress.boundingBox();
      if (!left || !right || !outer) throw new Error("向导缺少可见分区");
      if (w === 390) expect(right.y).toBeGreaterThan(left.y + left.height);
      else {
        expect(Math.abs(left.y - right.y)).toBeLessThan(2);
        expect(Math.abs(right.x + right.width - outer.x - outer.width)).toBeLessThan(2);
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(w);
      await page.screenshot({ path: test.info().outputPath(`wizard-${w}.png`) });
    }
    await page.getByRole("textbox", { name: "名称", exact: true }).fill("layout-verification");
    await page.getByRole("button", { name: "下一步" }).click();
    await expect(page.getByRole("radio", { name: "Syslog", exact: true })).toBeChecked();
  } finally {
    await admin.dispose();
  }
});

test("控制台共享入口在语言切换与导航后保留翻译和浮层", async ({ page }) => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  try {
    await page
      .context()
      .addCookies([
        ...(await admin.storageState()).cookies,
        { name: "spx-locale", value: "zh-CN", url: baseURL, httpOnly: true, sameSite: "Lax" },
      ]);
    const i18nErrors: string[] = [];
    page.on("console", (message) => {
      if (/MISSING_MESSAGE|MISSING_FORMAT|FORMATTING_ERROR|INVALID_MESSAGE/.test(message.text())) {
        i18nErrors.push(message.text());
      }
    });
    const main = page.getByRole("main");
    const html = page.locator("html");
    const namespaces = Object.keys(en).join("|");
    const untranslated = new RegExp(`\\b(?:${namespaces})\\.[a-z][\\w.]*\\b`);
    await page.goto("/dashboard");

    for (const [locale, messages] of [
      ["zh-CN", zh],
      ["en", en],
    ] as const) {
      await expect(html).toHaveAttribute("lang", locale);
      await expect(main.getByRole("heading", { name: messages.Dashboard.title })).toBeVisible();
      const inputLink = page.getByRole("link", { name: messages.Navigation.inputs, exact: true });
      await inputLink.click();
      await expect(main.getByRole("heading", { name: messages.Navigation.inputs })).toBeVisible();
      const filter = main.getByRole("combobox", { name: messages.Ingest.protocol, exact: true });
      await expect(filter).toContainText(messages.Ingest.protocol);
      await expect(filter).toContainText(messages.Common.allOptions);
      await filter.press("ArrowDown");
      await expect(page.getByRole("option", { name: messages.Ingest.syslog, exact: true })).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(filter).toBeFocused();
      await expect(main).not.toContainText(untranslated);

      await page.getByRole("link", { name: messages.Navigation.parsingRules, exact: true }).click();
      await expect(main.getByRole("heading", { name: messages.Navigation.parsingRules })).toBeVisible();
      await expect(main.getByRole("link", { name: "E2E sample parser", exact: true })).toBeVisible();
      await expect(main).not.toContainText(untranslated);

      await page.getByRole("button", { name: messages.Navigation.accountMenu }).click();
      await page.getByRole("menuitem", { name: messages.Navigation.settings }).click();
      await page.getByRole("button", { name: messages.Account.changeTimeZone }).click();
      const dialog = page.getByRole("dialog", { name: messages.Account.changeTimeZone });
      await expect(dialog.getByRole("button", { name: messages.Common.close, exact: true })).toBeVisible();
      await expect(dialog).not.toContainText(untranslated);
      await page.keyboard.press("Escape");
      for (const name of [messages.Navigation.users, messages.Navigation.roles, messages.Navigation.audit]) {
        await page.getByRole("link", { name, exact: true }).click();
        await expect(main.getByRole("heading", { name, exact: true })).toBeVisible();
        await expect(main.getByRole("table")).toBeVisible();
        await expect(main).not.toContainText(untranslated);
        if (name === messages.Navigation.roles) {
          await main.getByRole("tab", { name: messages.Management.permissionCatalog, exact: true }).click();
          await expect(main.getByRole("tabpanel")).toContainText(messages.PermissionDescriptions.auditRead);
        }
      }
      if (locale === "zh-CN") {
        await page.getByRole("button", { name: messages.Common.language }).click();
        await expect(html).toHaveAttribute("lang", "en");
        await page.goto("/dashboard");
      }
    }
    expect(i18nErrors).toEqual([]);
  } finally {
    await admin.dispose();
  }
});

test("同一接入点产出多种 OCSF 事件并可回查", async () => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  const device = await request.newContext({ baseURL });
  const inputName = `e2e-mixed-${randomBytes(4).toString("hex")}`;
  try {
    const headers = { Origin: baseURL, "X-CSRF-Token": await csrf(admin) };
    const script = [
      "log = parse_json!(.message)",
      'network = {"class_uid":4001,"fields":{"ip":"192.0.2.9"}}',
      'authentication = {"class_uid":3002,"fields":{"user":"test-user","ip":"192.0.2.10","status":1}}',
      'if log.partial == true { . = [network, {"class_uid":99998,"fields":{}}] } else { . = [network, authentication] }',
    ].join("\n");
    const rule = await admin.post("/api/v1/ingest/parsing-rules", {
      headers,
      data: {
        name: inputName + "-rule",
        vendor_name: "Example",
        product_name: "Gateway",
        description: "Packed events",
        definition: definition(script, [
          mapping(4001, 6, { "src_endpoint.ip": "/ip" }),
          mapping(3002, 1, { "user.name": "/user", "dst_endpoint.ip": "/ip", status_id: "/status" }),
        ]),
        samples: ["{}"],
      },
    });
    expect(rule.status(), await rule.text()).toBe(201);
    const { id: ruleId, version } = (await rule.json()).data;
    const created = await admin.post("/api/v1/ingest/inputs", {
      headers,
      data: { name: inputName, protocol: "http", parsing_rule_id: ruleId, expected_parsing_rule_version: version },
    });
    expect(created.status()).toBe(201);
    const { input, token } = (await created.json()).data;
    for (const data of ["{}", '{"partial":true}']) {
      const response = await device.post(`/api/v1/ingest/events/${input.id}`, {
        data,
        headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
      });
      expect(response.status()).toBe(202);
      expect(await response.json()).toMatchObject({ accepted: 1, rejected: 0 });
    }
    const events = z
      .array(
        z.object({
          class_uid: z.int(),
          time: z.number(),
          metadata: z.object({ uid: z.uuid(), spx: z.object({ output_index: z.int() }) }),
        }),
      )
      .parse(readTopic(environment.SPX_E2E_EVENT_TOPIC, input.id, 3));
    expect(events.map(({ class_uid, metadata }) => [class_uid, metadata.spx.output_index])).toEqual(
      expect.arrayContaining([
        [4001, 0],
        [3002, 1],
        [4001, 0],
      ]),
    );
    expect(new Set(events.map(({ metadata }) => metadata.uid)).size).toBe(3);
    expect(readTopic(environment.SPX_E2E_EVENT_FAILURE_TOPIC, input.id)).toMatchObject({
      index: 1,
      stage: "normalize",
    });
    await expect
      .poll(async () => {
        const response = await admin.get(`/api/v1/ingest/inputs/${input.id}`);
        return (await response.json()).data.stats;
      })
      .toMatchObject({ received: 2, parsed: 1, partial: 1, parse_failed: 0, confirmed: 2, output_events: 3 });
    if (environment.SPX_E2E_VERIFY_EVENT_STORE) {
      for (const event of events) {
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
          .toMatchObject(event);
      }
    }
  } finally {
    await device.dispose();
    await admin.dispose();
  }
});

test("原始日志在授权详情按需读取，并按原字节下载", async ({ page }) => {
  test.setTimeout(120_000);
  test.skip(!environment.SPX_E2E_VERIFY_EVENT_STORE, "Requires the isolated archive role");
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  const guest = await request.newContext({ baseURL });
  await page.context().addCookies((await admin.storageState()).cookies);
  const suffix = randomBytes(6).toString("hex");
  const raw = '  {"src":"192.0.2.35","request":{"body":"fixture request"},"response":{"body":"fixture response"}}\r\n';
  let id: string | undefined;
  let ruleId: string | undefined;
  try {
    const headers = { Origin: baseURL, "X-CSRF-Token": await csrf(admin) };
    const rule = await admin.post("/api/v1/ingest/parsing-rules", {
      headers,
      data: {
        name: `raw-evidence-${suffix}`,
        vendor_name: "Fixture",
        product_name: "Gateway",
        definition: definition(
          'log = parse_json!(.message)\n. = {"fields":{"ip":log.src,"path":"/capture"},"http_evidence":{"request_body_path":"/request/body","response_body_path":"/response/body"}}',
          [mapping(4002, 6, { "src_endpoint.ip": "/ip", "http_request.url.path": "/path" })],
        ),
        samples: [raw],
      },
    });
    expect(rule.status()).toBe(201);
    const binding = (await rule.json()).data;
    ruleId = binding.id;
    const created = await admin.post("/api/v1/ingest/inputs", {
      headers,
      data: {
        name: `raw-input-${suffix}`,
        protocol: "http",
        parsing_rule_id: binding.id,
        expected_parsing_rule_version: binding.version,
        raw_retention: { enabled: true, days: 1, max_bytes: 512 },
      },
    });
    expect(created.status()).toBe(201);
    const { input, token } = (await created.json()).data;
    id = input.id;
    const received = await guest.post(`/api/v1/ingest/events/${input.id}`, {
      headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
      data: raw,
    });
    expect(received.status()).toBe(202);
    const event = z
      .object({ time: z.number(), metadata: z.object({ uid: z.uuid() }) })
      .parse(readTopic(environment.SPX_E2E_EVENT_TOPIC, input.id));
    const params = { from: new Date(event.time).toISOString(), to: new Date(event.time + 1000).toISOString() };
    const resource = `/api/v1/ingest/events/${event.metadata.uid}`;
    await expect.poll(async () => (await admin.get(resource, { params })).status(), { timeout: 15000 }).toBe(200);
    expect((await (await admin.get(resource, { params })).json()).data).not.toHaveProperty("raw_data");
    const exported = await admin.get(resource, { params: { ...params, format: "ocsf" } });
    expect(exported.status()).toBe(200);
    expect(exported.headers()["content-disposition"]).toContain("event.json");
    const standard = await exported.json();
    expect(standard.metadata.uid).toBe(event.metadata.uid);
    expect(standard.metadata).not.toHaveProperty("spx");
    expect(standard).not.toHaveProperty("raw_data");
    expect((await guest.get(resource, { params: { ...params, format: "ocsf" } })).status()).toBe(401);
    const denied = await guest.get(resource + "/raw-data", { params });
    expect(denied.status()).toBe(401);
    expect(denied.headers()["cache-control"]).toBe("no-store");
    let requested = false;
    page.on("request", (request) => {
      if (new URL(request.url()).pathname === resource + "/raw-data") requested = true;
    });
    await page.goto(`/ingest/events/${event.metadata.uid}?${new URLSearchParams(params)}`);
    await expect(page.getByText("Fixture", { exact: true })).toBeVisible();
    expect(requested).toBe(false);
    await page.getByRole("button", { name: "查看原始日志", exact: true }).click();
    await expect(page.getByText(raw.trim(), { exact: true })).toBeVisible();
    expect(requested).toBe(true);
    await page.getByText("请求", { exact: true }).click();
    await expect(page.getByText("fixture request", { exact: true })).toBeVisible();
    await page.getByText("响应", { exact: true }).click();
    await expect(page.getByText("fixture response", { exact: true })).toBeVisible();
    await page.getByRole("button", { name: "用当前规则试算", exact: true }).click();
    const trial = page.getByRole("region", { name: "用当前规则试算", exact: true });
    await expect(trial.getByRole("button", { name: /HTTP 活动/ })).toBeVisible();
    await trial.getByRole("button", { name: "清除试算结果", exact: true }).click();
    await expect(trial.getByRole("button", { name: /HTTP 活动/ })).toHaveCount(0);
    const downloaded = await admin.get(resource + "/raw-data/download", { params });
    expect(downloaded.status()).toBe(200);
    expect(downloaded.headers()["cache-control"]).toBe("no-store");
    expect(await downloaded.body()).toEqual(Buffer.from(raw));
    const binary = Buffer.from([0x20, 0xff, 0x0a]);
    const bad = await guest.post(`/api/v1/ingest/events/${input.id}`, {
      headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
      data: binary,
    });
    expect(bad.status()).toBe(202);
    const details = `/api/v1/ingest/inputs/${input.id}`;
    let source: { source_record_id: string; received_at: number } | undefined;
    await expect
      .poll(
        async () => {
          const observed = await admin.get(details);
          source = (await observed.json()).data.recent_diagnostics.find(
            (entry: { code: string }) => entry.code === "invalid_encoding",
          );
          return source?.source_record_id;
        },
        { timeout: 15000 },
      )
      .toBeTruthy();
    if (!source) throw new Error("The confirmed diagnostic is absent");
    await page.goto(`/ingest/inputs/${input.id}`);
    await page.getByRole("link", { name: "原始日志", exact: true }).click();
    await page.getByRole("button", { name: "查看原始日志", exact: true }).click();
    await expect(page.getByText("原始内容含非 UTF-8 字节，请下载原文件。")).toBeVisible();
    const rawBinary = await admin.get(`${details}/source-records/${source.source_record_id}/download`, {
      params: { received_at: source.received_at },
    });
    expect(rawBinary.status()).toBe(200);
    expect(await rawBinary.body()).toEqual(binary);
    const sourceText = await admin.get(`${details}/source-records/${source.source_record_id}`, {
      params: { received_at: source.received_at },
    });
    expect(sourceText.status()).toBe(200);
    expect((await sourceText.json()).data).toMatchObject({
      status: "binary",
      size_bytes: binary.length,
      expires_at: source.received_at + 86_400_000,
    });

    const audits = await admin.get("/api/v1/iam/audit-events", { params: { outcome: "success", limit: 100 } });
    expect(audits.ok()).toBe(true);
    for (const [response, action, target, targetId, metadata] of [
      [downloaded, "ingest.events.download_raw", "event", event.metadata.uid, {}],
      [rawBinary, "ingest.events.download_raw", "input", input.id, { source_record_id: source.source_record_id }],
    ] as const) {
      expect((await audits.json()).data.items).toEqual(expect.arrayContaining([
        expect.objectContaining({
          request_id: z.uuid().parse(response.headers()["x-request-id"]),
          action,
          target_type: target,
          target_id: targetId,
          metadata: expect.objectContaining({
            ...metadata,
            user_id: expect.any(String),
            session_id: expect.any(String),
          }),
        }),
      ]));
    }
  } finally {
    const headers = { Origin: baseURL, "X-CSRF-Token": await csrf(admin) };
    if (id) await admin.delete(`/api/v1/ingest/inputs/${id}`, { headers });
    if (ruleId) await admin.delete(`/api/v1/ingest/parsing-rules/${ruleId}?version=1`, { headers });
    await guest.dispose();
    await admin.dispose();
  }
});

test("NDS Syslog 经 UDP 和 TCP 接收，超长帧进入诊断流", async () => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  const host = "127.0.0.1";
  try {
    const rules = await admin.get("/api/v1/ingest/parsing-rules", {
      params: { template: true, q: "NDS" },
    });
    expect(rules.status()).toBe(200);
    const template = (await rules.json()).data.items.find(
      (rule: { input_protocol: string }) => rule.input_protocol === "syslog",
    );
    expect(template).toBeDefined();
    const detail = await admin.get(`/api/v1/ingest/parsing-rules/${template.id}`);
    const sample = Buffer.from((await detail.json()).data.samples[0].trimEnd());
    const reservation = createServer().listen({ host, port: 0 });
    await once(reservation, "listening");
    const address = reservation.address();
    if (!address || typeof address === "string") throw new Error("Could not reserve a TCP port");
    const { port } = address;
    await new Promise<void>((resolve, reject) => reservation.close((error) => (error ? reject(error) : resolve())));

    const created = await admin.post("/api/v1/ingest/inputs", {
      headers: { Origin: baseURL, "X-CSRF-Token": await csrf(admin) },
      data: {
        name: `e2e-syslog-${randomBytes(6).toString("hex")}`,
        protocol: "syslog",
        syslog_port: port,
        parsing_rule_id: template.id,
        expected_parsing_rule_version: template.version,
      },
    });
    expect(created.status()).toBe(201);
    const { input } = (await created.json()).data;

    await expect
      .poll(
        () =>
          new Promise<boolean>((resolve) => {
            const stream = connect({ host, port });
            stream.once("connect", () => {
              stream.destroy();
              resolve(true);
            });
            stream.once("error", () => resolve(false));
          }),
        { timeout: 15_000 },
      )
      .toBe(true);

    const tcp = connect({ host, port });
    await once(tcp, "connect");
    tcp.write(Buffer.from(`${sample.length} `));
    tcp.end(sample);
    await once(tcp, "close");

    const udp = createSocket("udp4");
    try {
      await new Promise<void>((resolve, reject) =>
        udp.send(sample, port, host, (error) => (error ? reject(error) : resolve())),
      );
    } finally {
      udp.close();
    }
    const tooLarge = connect({ host, port });
    await once(tooLarge, "connect");
    const oversized = Buffer.alloc(70 * 1024, "x");
    tooLarge.end(Buffer.concat([Buffer.from(`${oversized.length} `), oversized, Buffer.from(`${sample.length} `), sample]));
    await once(tooLarge, "close");

    const events = z
      .array(z.object({ class_uid: z.literal(4002), metadata: z.object({ uid: z.uuid() }) }))
      .parse(readTopic(environment.SPX_E2E_EVENT_TOPIC, input.id, 3));
    expect(new Set(events.map((event) => event.metadata.uid)).size).toBe(3);
    expect(readTopic(environment.SPX_E2E_EVENT_FAILURE_TOPIC, input.id)).toMatchObject({
      code: "message_too_large_or_invalid_frame",
      stage: "receive",
    });
  } finally {
    await admin.dispose();
  }
});

test("解析规则创建、更新、删除在 IAM 保留同一目标类型和规则 ID", async () => {
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  const collection = "/api/v1/ingest/parsing-rules";
  const body = {
    name: `audit-rule-${randomBytes(4).toString("hex")}`,
    vendor_name: "Example",
    product_name: "Edge",
    description: "Network traffic",
    definition: definition('log = parse_json!(.message)\n. = {"fields": {"source": log.src}}', [
      mapping(4001, 6, { "src_endpoint.ip": "/source" }),
    ]),
    samples: ['{"src":"192.0.2.18"}'],
  };
  try {
    const headers = { Origin: baseURL, "X-CSRF-Token": await csrf(admin) };
    const denied = await admin.post(collection, { headers: { Origin: baseURL }, data: body });
    expect(denied.status()).toBe(403);
    expect((await denied.json()).code).toBe("iam.csrf_invalid");
    const created = await admin.post(collection, { headers, data: body });
    expect(created.status()).toBe(201);
    const rule = z.object({ id: z.uuid(), version: z.int() }).parse((await created.json()).data);
    const resource = `${collection}/${rule.id}`;
    const updated = await admin.patch(resource, {
      headers,
      params: { version: rule.version },
      data: { ...body, name: `${body.name}-edited` },
    });
    expect(updated.status()).toBe(200);
    const next = z.object({ version: z.int() }).parse((await updated.json()).data);
    const deleted = await admin.delete(resource, { headers, params: { version: next.version } });
    expect(deleted.status()).toBe(204);
    const requests = [created, updated, deleted].map((response) => response.headers()["x-request-id"]);
    expect(new Set(requests).size).toBe(3);
    await expect
      .poll(async () => {
        const response = await admin.get("/api/v1/iam/audit-events", { params: { outcome: "success", limit: 100 } });
        expect(response.status()).toBe(200);
        const entries = z
          .array(
            z.object({
              request_id: z.string(),
              target_id: z.string().nullish(),
              target_type: z.string(),
              action: z.string(),
            }),
          )
          .parse((await response.json()).data.items);
        return entries
          .filter(
            (entry) =>
              entry.target_id === rule.id &&
              entry.target_type === "parsing_rule" &&
              entry.action === "ingest.parsing_rule.write",
          )
          .map((entry) => entry.request_id)
          .sort();
      })
      .toEqual(requests.sort());
  } finally {
    await admin.dispose();
  }
});

test("事件读取失败和拒绝均保留可检索的审计目标", async () => {
  test.skip(!environment.SPX_E2E_VERIFY_EVENT_STORE, "需要事件存储读路径");
  const admin = await login(environment.SPX_E2E_USERNAME, environment.SPX_E2E_PASSWORD);
  const anonymous = await request.newContext({ baseURL });
  const id = randomUUID();
  const path = `/api/v1/ingest/events/${id}`;
  const params = { from: new Date(Date.now() - 60_000).toISOString(), to: new Date().toISOString() };
  let reader: APIRequestContext | undefined;
  try {
    const username = `event_reader_${randomBytes(6).toString("hex")}`;
    const password = randomBytes(24).toString("hex");
    const created = await admin.post("/api/v1/iam/users", {
      data: { username, display_name: "事件权限测试", password },
      headers: { Origin: baseURL, "X-CSRF-Token": await csrf(admin) },
    });
    expect(created.status()).toBe(201);
    reader = await login(username, password);
    for (const [client, status, outcome] of [
      [admin, 404, "failure"],
      [reader, 403, "denied"],
      [anonymous, 401, "denied"],
    ] as const) {
      const response = await client.get(path, { params });
      expect(response.status()).toBe(status);
      const requestID = z
        .string()
        .min(1)
        .parse((await response.json()).request_id);
      const audits = await admin.get("/api/v1/iam/audit-events", { params: { outcome, limit: 100 } });
      expect(audits.ok()).toBe(true);
      expect((await audits.json()).data.items).toEqual(
        expect.arrayContaining([
          expect.objectContaining({
            request_id: requestID,
            action: "ingest.events.read",
            target_type: "event",
            target_id: id,
            outcome,
          }),
        ]),
      );
    }
  } finally {
    await reader?.dispose();
    await anonymous.dispose();
    await admin.dispose();
  }
});
