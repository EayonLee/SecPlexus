// 在建立测试资源前汇报全部不可达依赖，避免浪费磁盘或误连开发环境。
import { Socket } from "node:net";
import { spawnSync } from "node:child_process";
import { parseArgs } from "node:util";
import { resolve } from "node:path";
import { testDependencies } from "../integration/dependencies.mjs";

async function probe(name, host, port) {
  return new Promise((done) => {
    const connection = new Socket();
    const finish = (code) => { connection.destroy(); done(code ? name + " " + code : ""); };
    connection.setTimeout(2000, () => finish("timeout"));
    connection.once("error", (error) => finish(error.code));
    connection.connect(Number(port), host.replace(/^\[|\]$/g, ""), () => finish(""));
  });
}

async function main() {
  const { values } = parseArgs({ options: { records: { type: "string", default: "1000" } } });
  const records = Number(values.records);
  if (!Number.isInteger(records) || records < 1000 || records > 25000) throw Error("--records must be an integer from 1000 to 25000.");
  if (!["linux", "darwin"].includes(process.platform)) throw Error("Process tree RSS measurement requires Linux or macOS.");
  const deps = testDependencies({ withClickHouse: true });
  if (!deps.SPX_TEST_CLICKHOUSE_URL) throw Error("SPX_TEST_CLICKHOUSE_URL is required.");
  const endpoints = [["PostgreSQL", new URL(deps.SPX_TEST_POSTGRESQL_URL), 5432], ["Redis", new URL(deps.SPX_TEST_REDIS_URL), 6379],
    ["ClickHouse", new URL(deps.SPX_TEST_CLICKHOUSE_URL), 8123],
    ...deps.SPX_TEST_KAFKA_BROKERS.split(",").map((broker) => ["Kafka", new URL("tcp://" + broker), 9092])];
  const failures = (await Promise.all(endpoints.map(([name, url, fallback]) => probe(name, url.hostname, url.port || fallback)))).filter(Boolean);
  if (failures.length) throw Error("Capacity dependencies unavailable: " + failures.join(", "));
  const bins = {};
  for (const key of ["SPX_BENCH_BASELINE", "SPX_BENCH_CANDIDATE", "SPX_TEST_VRL_RUNNER", "SPX_BENCH_IAM"]) {
    if (!process.env[key]) throw Error(key + " must point to a release executable.");
    bins[key] = resolve(process.env[key]);
  }
  const test = spawnSync("go", ["test", "-tags", "capacity,integration,ingest_vrl_runner", "-timeout=30m", "-count=1", "-v",
    "./src/apps/ingest/internal/router", "-run", "^TestHTTPServiceCapacity$", "-ingest.records=" + records], { env: { ...process.env, ...deps, ...bins }, stdio: "inherit" });
  if (test.error) throw test.error;
  process.exitCode = test.status ?? 1;
}
main().catch((error) => { console.error(error.message); process.exitCode = 1; });
