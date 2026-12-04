import { spawnSync } from "node:child_process";
import { copyFileSync } from "node:fs";
import { homedir } from "node:os";
import path from "node:path";

export function buildIngest(root, output, { release = true } = {}) {
  const target = path.resolve(root, process.env.CARGO_TARGET_DIR ?? "target");
  const binary = process.platform === "win32" ? "ingest.exe" : "ingest";
  const args = ["build", "--locked", ...(release ? ["--release"] : []), "-p", "spx-ingest", "--bin", "ingest", "--target-dir", target];
  const options = { cwd: root, stdio: "inherit" };
  let build = spawnSync("cargo", args, options);
  if (build.error?.code === "ENOENT") {
    const cargoHome = process.env.CARGO_HOME || path.join(homedir(), ".cargo");
    const cargo = path.resolve(root, cargoHome, "bin", process.platform === "win32" ? "cargo.exe" : "cargo");
    build = spawnSync(cargo, args, options);
  }
  if (build.error?.code === "ENOENT") {
    throw new Error("Cargo was not found. Install Rust with https://rustup.rs/ and run cargo --version from this workspace.");
  }
  if (build.error) throw new Error(`Could not start Cargo (${build.error.code ?? build.error.name}).`);
  if (build.signal) throw new Error(`Ingest build was interrupted (${build.signal}).`);
  if (build.status !== 0) throw new Error(`Cargo could not build Ingest (exit ${build.status}). See the diagnostics above.`);
  copyFileSync(path.join(target, release ? "release" : "debug", binary), output);
}
