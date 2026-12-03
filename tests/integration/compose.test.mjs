import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('../..', import.meta.url));

function composeConfig(t, settings, services = [], external = false) {
  const directory = mkdtempSync(path.join(tmpdir(), 'spx-compose-config-'));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const envFile = path.join(directory, 'settings.env');
  writeFileSync(envFile, '', { mode: 0o600 });
  const system = Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.startsWith('SPX_')));
  const result = spawnSync('docker', [
    'compose', '--project-directory', root, '--env-file', envFile, '-f', 'deploy/compose/compose.yaml',
    ...(external ? ['-f', 'deploy/compose/compose.external.yaml'] : []),
    'config', '--format', 'json', ...services,
  ], {
    cwd: root, env: { ...system, ...settings }, encoding: 'utf8',
  });
  assert.equal(result.status, 0, result.stderr);
  return JSON.parse(result.stdout).services;
}

test('PostgreSQL and Redis can be configured without IAM credentials', (t) => {
  const services = composeConfig(t, { SPX_REDIS_PASSWORD: '' }, ['postgresql', 'redis']);
  assert.deepEqual(Object.keys(services).sort(), ['postgresql', 'redis']);
  assert.equal(services.redis.environment.REDISCLI_AUTH, '');
});

test('bootstrap credentials are scoped to administrator initialization', (t) => {
  const settings = {
    SPX_IAM_BOOTSTRAP_USERNAME: 'config_admin',
    SPX_IAM_BOOTSTRAP_PASSWORD: 'fixture bootstrap password',
    SPX_IAM_CSRF_KEY: 'c'.repeat(32),
    SPX_CONSOLE_IAM_TOKEN: 'x'.repeat(32),
    SPX_INGEST_IAM_TOKEN: 'y'.repeat(32),
  };
  const services = composeConfig(t, settings);
  const iam = services.iam.environment;
  const initialization = services['iam-initialize'].environment;
  for (const [key, value] of Object.entries(settings)) {
    assert.equal(initialization[key], value);
    assert.equal(services['iam-migrate'].environment[key], undefined);
    assert.equal(iam[key], key.startsWith('SPX_IAM_BOOTSTRAP_') ? undefined : value);
  }
  assert.equal(iam.SPX_IAM_BIND_HOST, '0.0.0.0');
  assert.equal(services.console.environment.SPX_CONSOLE_BIND_HOST, '0.0.0.0');
  assert.equal(services.web.environment.SPX_IAM_HOST, 'iam');
  assert.equal(services.web.environment.SPX_CONSOLE_HOST, 'console');
});

test('each app owns its Dockerfile across both Compose variants', (t) => {
  const builders = { iam: 'iam-migrate', console: 'console', ingest: 'event-topics', web: 'web' };
  for (const external of [false, true]) {
    const settings = external ? {
      SPX_POSTGRESQL_HOST: 'pg.example',
      SPX_REDIS_HOST: 'redis.example',
      SPX_KAFKA_BROKERS: 'kafka.example:9092',
      SPX_CLICKHOUSE_HOST: 'clickhouse.example',
    } : {};
    const services = composeConfig(t, settings, [], external);
    for (const [app, name] of Object.entries(builders)) {
      const { build } = services[name];
      assert.equal(path.resolve(build.context), path.resolve(root));
      assert.equal(build.dockerfile, `src/apps/${app}/Dockerfile`);
      assert.equal(build.args?.APP, undefined);
    }
    for (const [builder, names] of Object.entries({
      'iam-migrate': ['iam', 'iam-initialize'],
      'event-topics': ['ingest', 'ingest-migrate', 'clickhouse-migrate', 'store-events'],
    })) {
      for (const name of names) {
        assert.equal(services[name].image, services[builder].image);
      }
    }
  }
});

test('the Web build can copy its public environment template', () => {
  const result = spawnSync('docker', ['build', '--output=type=cacheonly', '-f', '-', '.'], {
    cwd: root, encoding: 'utf8', input: 'FROM scratch\nCOPY src/apps/web/.env.example /web-env.example\n',
  });
  assert.equal(result.status, 0, result.stderr);
});

test('the full stack waits for Kafka topics, the ClickHouse schema and Ingest', (t) => {
  const services = composeConfig(t, { SPX_KAFKA_RETENTION_DAYS: '3', SPX_WEB_EDGE_TOKEN: 'a'.repeat(64) });
  assert.equal(services['event-topics'].environment.SPX_KAFKA_RETENTION_DAYS, '3');
  assert.equal(services['store-events'].depends_on['clickhouse-migrate'].condition, 'service_completed_successfully');
  assert.equal(services.ingest.depends_on['event-topics'].condition, 'service_completed_successfully');
  assert.equal(services.web.depends_on.ingest.condition, 'service_healthy');
  assert.equal(services.web.environment.SPX_WEB_EDGE_TOKEN, 'a'.repeat(64));
  for (const name of ['ingest', 'store-events', 'clickhouse-migrate']) {
    assert.equal(services[name].environment.SPX_CLICKHOUSE_PASSWORD, services.clickhouse.environment.CLICKHOUSE_PASSWORD);
    assert.equal(services[name].environment.SPX_CLICKHOUSE_USERNAME, 'secplexus');
  }
  for (const name of ['ingest', 'store-events', 'event-topics']) {
    assert.equal(services[name].environment.SPX_KAFKA_PASSWORD, services.kafka.environment.SPX_KAFKA_PASSWORD);
  }
});

test('overridden infrastructure credentials reach each service that connects', (t) => {
  const services = composeConfig(t, {
    SPX_KAFKA_USERNAME: 'platform-client', SPX_KAFKA_PASSWORD: 'override-kafka',
    SPX_CLICKHOUSE_USERNAME: 'platform-store', SPX_CLICKHOUSE_PASSWORD: 'override-clickhouse',
    SPX_CLICKHOUSE_DATABASE: 'customer_events', SPX_KAFKA_NAMESPACE: 'customer',
  });
  for (const name of ['kafka', 'event-topics', 'ingest', 'store-events']) {
    assert.equal(services[name].environment.SPX_KAFKA_USERNAME, 'platform-client');
    assert.equal(services[name].environment.SPX_KAFKA_PASSWORD, 'override-kafka');
  }
  assert.equal(services.clickhouse.environment.CLICKHOUSE_USER, 'platform-store');
  assert.equal(services.clickhouse.environment.CLICKHOUSE_PASSWORD, 'override-clickhouse');
  assert.equal(services.clickhouse.environment.CLICKHOUSE_DB, 'customer_events');
  for (const name of ['clickhouse-migrate', 'ingest', 'store-events']) {
    assert.equal(services[name].environment.SPX_CLICKHOUSE_USERNAME, 'platform-store');
    assert.equal(services[name].environment.SPX_CLICKHOUSE_PASSWORD, 'override-clickhouse');
    assert.equal(services[name].environment.SPX_CLICKHOUSE_DATABASE, 'customer_events');
  }
  for (const name of ['web', 'console', 'iam']) {
    assert.equal(services[name].environment.SPX_CLICKHOUSE_PASSWORD, undefined);
    assert.equal(services[name].environment.SPX_KAFKA_PASSWORD, undefined);
  }
});

test('changing the published Web port also changes the default browser origin', (t) => {
  const services = composeConfig(t, { SPX_WEB_PORT: '15173' });
  assert.equal(services.web.ports[0].published, '15173');
  assert.equal(services.iam.environment.SPX_WEB_ORIGIN, 'http://127.0.0.1:15173');
});

test('Compose applies supported Ingest capacity overrides to its server', (t) => {
  const settings = {
    SPX_INGEST_HTTP_MAX_BODY_BYTES: '2097152',
    SPX_INGEST_HTTP_MAX_CONCURRENT_REQUESTS: '31',
    SPX_INGEST_HTTP_RATE_PER_SEC: '12.5',
    SPX_INGEST_HTTP_RATE_BURST: '30',
    SPX_INGEST_MAX_IN_FLIGHT_BYTES: '4194304',
    SPX_INGEST_INPUT_KAFKA_RELOAD_INTERVAL: '40s',
    SPX_INGEST_SYSLOG_RELOAD_INTERVAL: '15s',
    SPX_INGEST_WORKERS: '0',
    SPX_INGEST_SAMPLE_MAX_BYTES: '32768',
    SPX_INGEST_SYSLOG_FRAME_MAX_BYTES: '131072',
    SPX_INGEST_SYSLOG_HOST: '::',
  };
  const externalDependencies = {
    SPX_POSTGRESQL_HOST: 'pg.example',
    SPX_REDIS_HOST: 'redis.example',
    SPX_KAFKA_BROKERS: 'kafka.example:9092',
    SPX_CLICKHOUSE_HOST: 'clickhouse.example',
  };
  for (const external of [false, true]) {
    const config = external ? { ...externalDependencies, ...settings } : settings;
    const { ingest } = composeConfig(t, config, [], external);
    for (const [key, value] of Object.entries(settings)) assert.equal(ingest.environment[key], value, key);
  }
});

test('the Ingest log level reaches the server and event writer', (t) => {
  const services = composeConfig(t, { SPX_INGEST_LOG_LEVEL: 'warn' });
  for (const service of ['ingest', 'store-events', 'ingest-migrate']) {
    assert.equal(services[service].environment.SPX_INGEST_LOG_LEVEL, 'warn');
  }
});

test('built-in Compose keeps service discovery, TLS termination and container logging', (t) => {
  const services = composeConfig(t, {
    SPX_POSTGRESQL_HOST: 'external.example', SPX_POSTGRESQL_PORT: '15432',
    SPX_REDIS_HOST: 'external.example', SPX_REDIS_PORT: '16379',
    SPX_KAFKA_BROKERS: 'external.example:9093',
    SPX_CLICKHOUSE_HOST: 'external.example',
  });
  const { environment } = services.ingest;
  assert.equal(environment.SPX_POSTGRESQL_HOST, 'postgresql');
  assert.equal(environment.SPX_REDIS_HOST, 'redis');
  assert.equal(environment.SPX_KAFKA_BROKERS, 'kafka:9092');
  assert.equal(environment.SPX_CLICKHOUSE_HOST, 'clickhouse');
  assert.equal(services.postgresql.ports[0].published, '5432');
  assert.equal(services.redis.ports[0].published, '6379');
});

test('IAM authentication policy and the Kafka namespace reach their Compose consumers', (t) => {
  const services = composeConfig(t, {
    SPX_IAM_LOGIN_MAX_FAILURES: '7',
    SPX_IAM_LOGIN_LOCK_DURATION: '20m',
    SPX_KAFKA_NAMESPACE: 'compose-test',
  });
  assert.equal(services.iam.environment.SPX_IAM_LOGIN_MAX_FAILURES, '7');
  assert.equal(services.iam.environment.SPX_IAM_LOGIN_LOCK_DURATION, '20m');
  for (const service of ['event-topics', 'store-events', 'ingest']) {
    assert.equal(services[service].environment.SPX_KAFKA_NAMESPACE, 'compose-test');
  }
});

test('external Compose excludes infrastructure and forwards connection settings to all consumers', (t) => {
  const settings = {
    SPX_POSTGRESQL_HOST: 'pg.example', SPX_POSTGRESQL_PORT: '15432', SPX_POSTGRESQL_SSLMODE: 'verify-full',
    SPX_REDIS_HOST: 'redis.example', SPX_REDIS_PORT: '16379', SPX_REDIS_TLS: 'true',
    SPX_KAFKA_BROKERS: 'a.example:9093,b.example:9093', SPX_KAFKA_SECURITY_PROTOCOL: 'sasl_ssl',
    SPX_CLICKHOUSE_HOST: 'ck.example', SPX_CLICKHOUSE_PORT: '8443', SPX_CLICKHOUSE_TLS: 'true',
    SPX_CLICKHOUSE_DATABASE: 'customer_events',
  };
  const services = composeConfig(t, settings, [], true);
  for (const name of ['postgresql', 'redis', 'kafka', 'clickhouse']) assert.equal(services[name], undefined);
  const consumers = {
    POSTGRESQL: ['iam-migrate', 'iam-initialize', 'iam', 'ingest-migrate', 'ingest'],
    REDIS: ['iam-initialize', 'iam', 'ingest'],
    KAFKA: ['event-topics', 'store-events', 'ingest'],
    CLICKHOUSE: ['clickhouse-migrate', 'store-events', 'ingest'],
  };
  for (const [key, value] of Object.entries(settings)) {
    for (const [name, service] of Object.entries(services)) {
      assert.equal(service.environment[key], consumers[key.split('_')[1]].includes(name) ? value : undefined, name + ' ' + key);
    }
  }
  assert.equal(services.iam.depends_on['iam-initialize'].condition, 'service_completed_successfully');
  assert.equal(services['store-events'].depends_on['clickhouse-migrate'].condition, 'service_completed_successfully');
});

test('the bundled stack preserves explicit empty connection settings', (t) => {
  const settings = {
    SPX_POSTGRESQL_DATABASE: '', SPX_POSTGRESQL_USER: '', SPX_REDIS_USER: '',
    SPX_KAFKA_PASSWORD: '', SPX_CLICKHOUSE_DATABASE: '', SPX_CLICKHOUSE_PASSWORD: '',
  };
  const services = composeConfig(t, settings);
  for (const key of Object.keys(settings)) assert.equal(services.ingest.environment[key], '');
  assert.equal(services.kafka.environment.SPX_KAFKA_PASSWORD, '');
  assert.equal(services.clickhouse.environment.CLICKHOUSE_PASSWORD, '');
});
