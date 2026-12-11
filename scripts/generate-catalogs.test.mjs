import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { copyFileSync, cpSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import test from "node:test";

for (const [invalid, description, diagnostic] of [
  ["permission", "permission identifier collisions", /Duplicate permission export name/],
  ["result", "result identifier collisions", /Duplicate result export name/],
  ["parser", "an unknown built-in parser type", /Unknown built-in parser type/],
]) {
  test(`catalog generator rejects ${description} without changing exports`, (t) => {
    const root = mkdtempSync(path.join(tmpdir(), "spx-catalog-generator-"));
    t.after(() => rmSync(root, { recursive: true, force: true }));
    cpSync(new URL(".", import.meta.url), path.join(root, "scripts"), { recursive: true });
    const codes = [{ name: "OK", code: "ok", status: 200, message: "成功", module: "common" }];
    const permissions = [{ key: "iam.foo.bar_baz", delegable: true, group: "foo" }];
    const codesPath = path.join(root, "src/packages/contracts/error-codes.json");
    const permissionsPath = path.join(root, "src/apps/iam/internal/authorization/permissions.json");
    for (const [filename, entries] of [
      [codesPath, codes],
      [permissionsPath, permissions],
    ]) {
      mkdirSync(path.dirname(filename), { recursive: true });
      writeFileSync(filename, JSON.stringify(entries));
    }
    const iamKeys = "src/apps/iam/schema/redis-keys.json";
    mkdirSync(path.dirname(path.join(root, iamKeys)), { recursive: true });
    copyFileSync(new URL(`../${iamKeys}`, import.meta.url), path.join(root, iamKeys));
    const ingestSchema = "src/apps/ingest/schema";
    cpSync(new URL(`../${ingestSchema}/`, import.meta.url), path.join(root, ingestSchema), { recursive: true });
    const generate = (...args) =>
      spawnSync(process.execPath, ["scripts/generate-catalogs.mjs", ...args], {
        cwd: root,
        encoding: "utf8",
      });
    const initial = generate();
    assert.equal(initial.status, 0, initial.stderr);
    const manifest = "src/packages/generated-catalogs.json";
    const exports = JSON.parse(readFileSync(path.join(root, manifest), "utf8"));
    const before = [manifest, ...exports].map((filename) => [filename, readFileSync(path.join(root, filename))]);
    if (invalid === "permission") {
      permissions.push({ key: "iam.foo_bar.baz", delegable: true, group: "foo" });
      writeFileSync(permissionsPath, JSON.stringify(permissions));
    } else if (invalid === "result") {
      codes.push({ name: "OK", code: "other", status: 400, message: "失败", module: "common" });
      writeFileSync(codesPath, JSON.stringify(codes));
    } else {
      const rulesPath = path.join(root, ingestSchema, "parsing_rules/builtin.json");
      const rules = JSON.parse(readFileSync(rulesPath, "utf8"));
      rules[0].parser = { type: "unknown", source_file: "unknown.txt" };
      writeFileSync(rulesPath, JSON.stringify(rules));
    }
    for (const args of [[], ["--check"]]) {
      const rejected = generate(...args);
      assert.notEqual(rejected.status, 0, "invalid catalog was accepted");
      assert.match(rejected.stderr, diagnostic);
      for (const [filename, content] of before) {
        assert.deepEqual(readFileSync(path.join(root, filename)), content, `${filename} changed after rejection`);
      }
    }
  });
}

test("the generated inventory only contains bindings used by Go and Web", () => {
  const manifest = JSON.parse(readFileSync(new URL("../src/packages/generated-catalogs.json", import.meta.url)));
  assert.ok(manifest.every((file) => file.endsWith(".go") || file.endsWith(".ts")));
  for (const name of ["src/apps/ingest/internal/enum/input_protocol.gen.go", "src/apps/web/src/spx/api/ingest/protocol.gen.ts",
                      "src/apps/ingest/internal/repository/observation/keys.gen.go", "src/packages/go/redis/key/iam.gen.go"]) {
    assert.ok(manifest.includes(name), name);
  }
});

test("the baseline database accepts the declared Ingest protocol set", () => {
  const base = new URL("../src/apps/ingest/", import.meta.url);
  const protocols = JSON.parse(readFileSync(new URL("schema/input-protocols.json", base)));
  const migration = readFileSync(new URL("migrations/postgresql/202612010001_baseline.sql", base), "utf8");
  const checks = [...migration.matchAll(/CHECK \((?:input_protocol|protocol) IN \(([^)]+)\)\)/g)];
  assert.equal(checks.length, 2);
  for (const check of checks) {
    const accepted = [...check[1].matchAll(/'([^']+)'/g)].map((value) => value[1]);
    assert.deepEqual(accepted.sort(), protocols.map((item) => item.value).sort());
  }
});
