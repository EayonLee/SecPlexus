import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { test } from "node:test";

function build(t, setup = () => {}) {
  const root = mkdtempSync(path.join(tmpdir(), "spx-cargo-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const cargoHome = path.join(root, "cargo-home");
  mkdirSync(path.join(cargoHome, "bin"), { recursive: true });
  setup(cargoHome);
  const script = new URL("./build-ingest.mjs", import.meta.url);
  const run = `import { buildIngest } from ${JSON.stringify(script.href)};
try { buildIngest(process.cwd(), "result", { release: false }); }
catch (error) { console.error(error.message); process.exitCode = 1; }`;
  const result = spawnSync(process.execPath, ["--input-type=module", "-e", run], {
    cwd: root,
    env: { ...process.env, PATH: root, CARGO_HOME: cargoHome, CARGO_TARGET_DIR: "target" },
    encoding: "utf8",
  });
  return { root, result };
}

test("a missing Cargo installation has an actionable diagnostic", (t) => {
  const { result } = build(t);
  assert.equal(result.status, 1);
  assert.match(result.stderr, /Cargo was not found.*rustup\.rs/);
});

test("source builds can find Cargo installed by rustup outside PATH", {
  skip: process.platform === "win32",
}, (t) => {
  const { root, result } = build(t, (cargoHome) => {
    writeFileSync(path.join(cargoHome, "bin", "cargo"), `#!${process.execPath}
const fs = require("node:fs");
fs.mkdirSync("target/debug", { recursive: true });
fs.writeFileSync("target/debug/ingest", "debug binary");
`, { mode: 0o755 });
  });
  assert.equal(result.status, 0, result.stderr);
  assert.equal(readFileSync(path.join(root, "result"), "utf8"), "debug binary");
});
