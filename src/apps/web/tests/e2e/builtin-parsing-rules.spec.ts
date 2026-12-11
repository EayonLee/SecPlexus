import { expect, request, test } from "@playwright/test";
import { z } from "zod";

import { execFileSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import { createSocket } from "node:dgram";
import { createConnection, createServer } from "node:net";

const environment = z
  .object({
    SPX_E2E_BASE_URL: z.url(),
    SPX_E2E_ROOT: z.string().min(1),
    SPX_E2E_KAFKA_BROKERS: z.string().min(1),
    SPX_E2E_INPUT_TOPIC: z.string().min(1),
    SPX_E2E_EVENT_TOPIC: z.string().min(1),
    SPX_E2E_VERIFY_EVENT_STORE: z.literal("1").optional(),
    SPX_E2E_USERNAME: z.string().min(1),
    SPX_E2E_PASSWORD: z.string().min(1),
  })
  .parse(process.env);

test("内置天眼流量探针规则可从模板创建接入并独立复制", async ({ page }) => {
  const ruleID = "fd834b21-9f44-48c3-83cf-ddcaaa49dec3";
  test.setTimeout(120_000);
  const baseURL = environment.SPX_E2E_BASE_URL;
  const admin = await request.newContext({ baseURL });
  const csrf = async () => (await (await admin.get("/api/v1/iam/auth/context")).json()).data.csrf_token as string;
  const login = await admin.post("/api/v1/iam/auth/login", {
    data: { username: environment.SPX_E2E_USERNAME, password: environment.SPX_E2E_PASSWORD },
    headers: { Origin: baseURL, "X-CSRF-Token": await csrf() },
  });
  expect(login.status()).toBe(200);
  await page.context().addCookies((await admin.storageState()).cookies);
  const rule = await admin.get(`/api/v1/ingest/parsing-rules/${ruleID}`);
  expect(rule.status()).toBe(200);
  const original = z
    .object({
      name: z.string(),
      product_name: z.string(),
      samples: z.array(z.string()).min(5),
      definition: z.object({ parser: z.object({ source: z.string().min(1) }) }).passthrough(),
    })
    .parse((await rule.json()).data);
  const { samples } = original;
  const sample = samples[0];
  const name = `builtin-copy-${randomBytes(6).toString("hex")}`;
  const main = page.getByRole("main");
  let ownedInputID: string | undefined;
  let ownedRuleID: string | undefined;
  try {
    await page.goto("/ingest/inputs/new");
    await main.getByRole("combobox", { name: "接入模板" }).click();
    await expect(page.getByRole("option", { name: /SIP/i })).toHaveCount(0);
    await page.getByRole("option", { name: `${original.name} · Kafka`, exact: true }).click();
    await main.getByLabel("名称", { exact: true }).fill(name);
    await expect(main.getByText("奇安信", { exact: true }).first()).toBeVisible();
    await expect(main.getByText(original.product_name, { exact: true }).first()).toBeVisible();
    await main.getByRole("button", { name: "下一步", exact: true }).click();
    await expect(main.getByRole("radio", { name: "Kafka" })).toBeChecked();
    await main.getByLabel("引导服务器").fill(environment.SPX_E2E_KAFKA_BROKERS);
    await main.getByLabel("主题", { exact: true }).fill(environment.SPX_E2E_INPUT_TOPIC);
    await main.getByLabel("首次消费位置").click();
    await page.getByRole("option", { name: "从接入创建时间开始" }).click();
    await main.getByRole("button", { name: "下一步", exact: true }).click();
    await expect(main.getByRole("link", { name: /查看规则/ })).toHaveAttribute(
      "href",
      `/ingest/parsing-rules/${ruleID}`,
    );
    await main.getByRole("button", { name: "使用规则样本", exact: true }).click();
    await expect(main.getByRole("textbox", { name: "日志样本", exact: true })).toHaveValue(sample);
    await main.getByRole("button", { name: "验证样本" }).click();
    await expect(main.getByRole("button", { name: "HTTP 活动" })).toBeVisible();
    await main.getByRole("button", { name: "下一步", exact: true }).click();
    await expect(main.getByText(original.name, { exact: true })).toBeVisible();
    const createdResponse = page.waitForResponse(
      (response) => response.url().endsWith("/api/v1/ingest/inputs") && response.request().method() === "POST",
    );
    await main.getByRole("button", { name: "下一步", exact: true }).click();
    const response = await createdResponse;
    expect(response.status()).toBe(201);
    const { input } = (await response.json()).data;
    ownedInputID = z.uuid().parse(input.id);
    expect(input).toMatchObject({
      protocol: "kafka",
      parsing_rule_id: ruleID,
      vendor_name: "奇安信",
      product_name: "天眼流量探针",
    });
    expect(input.kafka_topic).toBe(environment.SPX_E2E_INPUT_TOPIC);
    await page.goto(`/ingest/inputs/${input.id}`);
    await expect(main.getByLabel("名称", { exact: true })).not.toBeEditable();
    await main.getByRole("button", { name: "下一步", exact: true }).click();
    await expect(main.getByRole("radio", { name: "Kafka", exact: true })).toBeDisabled();
    await main.getByRole("button", { name: "下一步", exact: true }).click();
    await expect(main.getByRole("textbox", { name: "样本 3", exact: true })).toHaveValue(samples[2]);
    await expect(main.getByRole("button", { name: "HTTP 活动" })).toBeVisible();
    await main.getByRole("button", { name: "下一步", exact: true }).click();
    await expect(main.getByRole("button", { name: "下一步", exact: true })).toHaveCount(0);

    const options = { cwd: environment.SPX_E2E_ROOT, encoding: "utf8", timeout: 60000 } as const;
    execFileSync(
      "go",
      [
        "run",
        "./tests/integration/kafka-send",
        "-brokers",
        environment.SPX_E2E_KAFKA_BROKERS,
        "-topic",
        environment.SPX_E2E_INPUT_TOPIC,
        "-message",
        sample,
      ],
      options,
    );
    const raw = execFileSync(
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
        "35s",
      ],
      options,
    );
    const event = JSON.parse(raw);
    expect(event).toMatchObject({
      class_uid: 4002,
      category_uid: 4,
      type_uid: 400206,
      activity_id: 6,
      severity_id: 0,
      src_endpoint: { ip: "2001:db8::10" },
      http_request: { http_method: "POST", url: { path: "/p%2Fq", hostname: "example.test" } },
      http_response: { code: 200 },
      metadata: {
        product: { name: "天眼流量探针", vendor_name: "奇安信" },
        transformation_info_list: [{ uid: ruleID }],
        spx: { "parse.outcome": "ok" },
      },
    });
    expect(event.time).toBe(event.metadata.spx.received_at);
    expect(event.http_response).not.toHaveProperty("body_length");
    if (environment.SPX_E2E_VERIFY_EVENT_STORE) {
      const uid = z.uuid().parse(event.metadata.uid);
      const params = { from: new Date(event.time).toISOString(), to: new Date(event.time + 1).toISOString() };
      await expect
        .poll(
          async () => {
            const response = await admin.get(`/api/v1/ingest/events/${uid}`, { params });
            if (response.status() === 404) return null;
            expect(response.status()).toBe(200);
            return (await response.json()).data;
          },
          { timeout: 30000 },
        )
        .toEqual(event);
    }
    await page.goto(`/ingest/parsing-rules/${ruleID}`);
    await main.getByRole("button", { name: "样本原文", exact: true }).click();
    const rawSample = main.locator('pre[data-slot="code-block-content"]');
    await expect.poll(() => rawSample.textContent()).toBe(sample);
    expect(await rawSample.evaluate((node: HTMLElement) => node.isContentEditable)).toBe(false);
    await main.getByRole("combobox", { name: "日志样本", exact: true }).click();
    await page.getByRole("option", { name: /^样本 2(?: ·|$)/ }).click();
    const preview = main.getByRole("region", { name: "事件预览" });
    const json = preview.getByText("OCSF JSON", { exact: true });
    await json.click();
    await expect(json.locator("..").locator("pre")).toContainText('"class_uid": 4003');
    await main.getByRole("button", { name: "复制为自定义规则", exact: true }).click();
    await expect(page).toHaveURL(/\?copy=1$/);
    await main.getByLabel("名称", { exact: true }).fill(name);
    await main.getByRole("textbox", { name: "样本 1", exact: true }).fill(sample);
    const parseLogs = main.getByRole("button", { name: "解析样例日志", exact: true });
    await parseLogs.click();
    await expect(parseLogs).toBeDisabled();
    await main.getByRole("button", { name: "预览标准事件" }).click();
    await json.click();
    await expect(json.locator("..").locator("pre")).toContainText("/p%2Fq");
    await expect(main.getByRole("button", { name: "保存", exact: true })).toBeEnabled();
    const savedResponse = page.waitForResponse(
      (response) => response.url().endsWith("/api/v1/ingest/parsing-rules") && response.request().method() === "POST",
    );
    await main.getByRole("button", { name: "保存", exact: true }).click();
    const createdRule = await savedResponse;
    expect(createdRule.status()).toBe(201);
    const saved = (await createdRule.json()).data;
    ownedRuleID = z.uuid().parse(saved.id);
    await expect(page.getByRole("link", { name, exact: true })).toBeVisible();
    expect(saved.builtin).toBe(false);
    const detail = await admin.get(`/api/v1/ingest/parsing-rules/${saved.id}`);
    expect(detail.status()).toBe(200);
    const storedCopy = (await detail.json()).data;
    expect(storedCopy.samples).toEqual(samples);
    expect(storedCopy.samples[0]).toBe(sample);
    await page.goto(`/ingest/parsing-rules/${saved.id}`);
    await main.getByRole("button", { name: "样本原文", exact: true }).click();
    await expect.poll(() => rawSample.textContent()).toBe(sample);
    expect(storedCopy.definition).toMatchObject(original.definition);
  } finally {
    try {
      if (ownedInputID) {
        const response = await admin.delete(`/api/v1/ingest/inputs/${ownedInputID}`, {
          headers: { Origin: baseURL, "X-CSRF-Token": await csrf() },
        });
        expect.soft(response.status(), "Clean up the created input").toBe(204);
      }
      if (ownedRuleID) {
        const response = await admin.delete(`/api/v1/ingest/parsing-rules/${ownedRuleID}`, {
          params: { version: 1 },
          headers: { Origin: baseURL, "X-CSRF-Token": await csrf() },
        });
        expect.soft(response.status(), "Clean up the copied parsing rule").toBe(204);
      }
    } finally {
      await admin.dispose();
    }
  }
});

test("NDS V4 模板接收同一设备的流量和登录日志", async ({ page }) => {
  test.setTimeout(120_000);
  const ruleID = "d441554c-7730-45c5-b9e7-90d917723df3";
  const name = `skyeye-syslog-${randomBytes(6).toString("hex")}`;
  const admin = page.request;
  const baseURL = environment.SPX_E2E_BASE_URL;
  async function headers() {
    const result = await admin.get("/api/v1/iam/auth/context");
    return { Origin: baseURL, "X-CSRF-Token": (await result.json()).data.csrf_token as string };
  }
  const login = await admin.post("/api/v1/iam/auth/login", {
    data: { username: environment.SPX_E2E_USERNAME, password: environment.SPX_E2E_PASSWORD },
    headers: await headers(),
  });
  expect(login.status()).toBe(200);
  const rule = await admin.get(`/api/v1/ingest/parsing-rules/${ruleID}`);
  expect(rule.status()).toBe(200);
  const { samples, name: ruleName } = z
    .object({ name: z.string(), samples: z.tuple([z.string(), z.string(), z.string()]).rest(z.string()) })
    .parse((await rule.json()).data);
  const [http, loginSample, tls] = samples;
  const listener = createServer();
  await new Promise<void>((resolve) => listener.listen(0, "127.0.0.1", resolve));
  const port = z.object({ port: z.number() }).parse(listener.address()).port;
  await new Promise<void>((resolve) => listener.close(() => resolve()));
  const main = page.getByRole("main");
  await page.goto("/ingest/inputs/new");
  await main.getByRole("combobox", { name: "接入模板" }).click();
  await page.getByRole("option", { name: `${ruleName} · Syslog`, exact: true }).click();
  await main.getByLabel("名称", { exact: true }).fill(name);
  const next = main.getByRole("button", { name: "下一步", exact: true });
  await next.click();
  await expect(main.getByRole("radio", { name: "Syslog", exact: true })).toBeChecked();
  await main.getByLabel("端口", { exact: true }).fill(String(port));
  await next.click();
  await main.getByRole("button", { name: "添加样本" }).click();
  await main.getByRole("textbox", { name: "样本 1", exact: true }).fill(http);
  await main.getByRole("textbox", { name: "样本 2", exact: true }).fill(loginSample);
  await main.getByRole("button", { name: "验证样本" }).click();
  await expect(next).toBeEnabled();
  await next.click();
  const created = page.waitForResponse(
    (r) => r.url().endsWith("/api/v1/ingest/inputs") && r.request().method() === "POST",
  );
  await next.click();
  const response = await created;
  expect(response.status()).toBe(201);
  const input = (await response.json()).data.input;
  try {
    expect(input).toMatchObject({ protocol: "syslog", syslog_port: port, parsing_rule_id: ruleID });
    // 在同一 TCP 连接上发送两份带 PRI 的原始设备记录。
    const frames = [http, loginSample].map((s) => `${s}\n`).join("");
    await expect(async () => {
      await new Promise<void>((resolve, reject) => {
        const sock = createConnection({ host: "127.0.0.1", port });
        sock.once("error", reject);
        sock.once("connect", () => sock.end(frames, resolve));
      });
    }).toPass({ timeout: 25000 });
    const udp = createSocket("udp4");
    try {
      const frame = Buffer.from(tls);
      await new Promise<void>((resolve, reject) =>
        udp.send(frame, port, "127.0.0.1", (err) => (err ? reject(err) : resolve())),
      );
    } finally {
      udp.close();
    }
    const raw = execFileSync(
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
        "-count",
        "3",
        "-timeout",
        "35s",
      ],
      { cwd: environment.SPX_E2E_ROOT, encoding: "utf8", timeout: 60000 },
    );
    const events = JSON.parse(raw);
    expect(events).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ class_uid: 4001, activity_id: 6 }),
        expect.objectContaining({ class_uid: 3002, activity_id: 1 }),
        expect.objectContaining({ class_uid: 4002, http_response: { code: 200 } }),
      ]),
    );
    if (environment.SPX_E2E_VERIFY_EVENT_STORE) {
      for (const event of events) {
        const params = { from: new Date(event.time).toISOString(), to: new Date(event.time + 1).toISOString() };
        await expect
          .poll(
            async () => {
              const res = await admin.get(`/api/v1/ingest/events/${event.metadata.uid}`, { params });
              if (res.status() === 404) return null;
              expect(res.status()).toBe(200);
              return (await res.json()).data;
            },
            { timeout: 30000 },
          )
          .toEqual(event);
      }
    }
  } finally {
    expect((await admin.delete(`/api/v1/ingest/inputs/${input.id}`, { headers: await headers() })).status()).toBe(204);
  }
});
