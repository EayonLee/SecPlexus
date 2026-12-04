import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test } from 'node:test';

function buildWorkspace(t, configuration, overrides = {}) {
  const root = mkdtempSync(path.join(tmpdir(), 'spx-build-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  mkdirSync(path.join(root, 'scripts'));
  mkdirSync(path.join(root, 'tools'));
  for (const file of ['build.mjs', 'build-ingest.mjs', 'environment.mjs', 'endpoints.mjs']) {
    copyFileSync(fileURLToPath(new URL(file, import.meta.url)), path.join(root, 'scripts', file));
  }
  copyFileSync(fileURLToPath(new URL('../.env.example', import.meta.url)),path.join(root,'.env.example'));
  if (configuration !== undefined) writeFileSync(path.join(root, '.env'), configuration);
  const fixture = `
require('node:fs').writeFileSync('web-build.json', JSON.stringify({
  trustedOrigin: process.env.SPX_WEB_ORIGIN,
  iamHost: process.env.SPX_IAM_HOST,
  iamPort: process.env.SPX_IAM_PORT,
  databasePassword: process.env.SPX_POSTGRESQL_PASSWORD,
  internalToken: process.env.SPX_CONSOLE_IAM_TOKEN,
}));
`;
  mkdirSync(path.join(root, 'src/apps/ingest'), { recursive: true });
  const cargoFixture = `
const fs = require('node:fs');
const path = require('node:path');
const target = process.argv[process.argv.indexOf('--target-dir') + 1];
fs.mkdirSync(path.join(target, 'release'), { recursive: true });
fs.writeFileSync(path.join(target, 'release', process.platform === 'win32' ? 'ingest.exe' : 'ingest'), 'Rust Ingest');
`;
  // Cargo is launched as a native executable, even on Windows. Node runs the
  // fixture named "build" when the launcher passes Cargo's first argument.
  writeFileSync(path.join(root, 'build'), cargoFixture);
  if (process.platform === 'win32') {
    writeFileSync(path.join(root, 'tools/go.cmd'), '@exit /b 0\r\n');
    copyFileSync(process.execPath, path.join(root, 'tools/cargo.exe'));
    writeFileSync(path.join(root, 'tools/pnpm-fixture.cjs'), fixture);
    writeFileSync(path.join(root, 'tools/pnpm.cmd'), `@echo off\r\n"${process.execPath}" "%~dp0pnpm-fixture.cjs"\r\n`);
  } else {
    writeFileSync(path.join(root, 'tools/go'), `#!${process.execPath}\n`, { mode: 0o755 });
    symlinkSync(process.execPath, path.join(root, 'tools/cargo'));
    writeFileSync(path.join(root, 'tools/pnpm'), `#!${process.execPath}\n${fixture}`, { mode: 0o755 });
  }
  const environment = { PATH: path.join(root, 'tools'), ...overrides };
  if (process.platform === 'win32') {
    Object.assign(environment, {
      SystemRoot: process.env.SystemRoot,
      ComSpec: process.env.ComSpec,
      PATHEXT: process.env.PATHEXT,
    });
  }
  const result = spawnSync(process.execPath, [path.join(root, 'scripts/build.mjs')], {
    env: environment, encoding: 'utf8',
  });
  assert.equal(result.status, 0, result.stderr);
  assert.equal(readFileSync(path.join(root, 'bin', process.platform === 'win32' ? 'ingest.exe' : 'ingest'), 'utf8'), 'Rust Ingest');
  return { root, web: JSON.parse(readFileSync(path.join(root, 'web-build.json'), 'utf8')) };
}

test('root build passes public configuration to Web and excludes backend credentials', (t) => {
  const configuration = 'SPX_WEB_ORIGIN=https://spx.example\nSPX_IAM_HOST=iam.corp\nSPX_IAM_PORT=18081\nSPX_POSTGRESQL_PASSWORD=database-only\nSPX_CONSOLE_IAM_TOKEN=internal-only\n';
  const { root, web } = buildWorkspace(t, configuration);
  assert.deepEqual(web, { iamHost: 'iam.corp', iamPort: '18081' });
  assert.equal(readFileSync(path.join(root, '.env'), 'utf8'), configuration);
});

test('root build excludes authentication origin from Web because metadata needs no absolute URL', (t) => {
 const {web}=buildWorkspace(t,'SPX_WEB_ORIGIN=https://file.example\n',{SPX_WEB_ORIGIN:'https://process.example'});
 assert.equal(web.trustedOrigin,undefined);
});

test('root build works without creating development configuration', (t) => {
  const { root, web } = buildWorkspace(t);
  assert.equal(web.iamHost, '127.0.0.1');
  assert.equal(existsSync(path.join(root, '.env')), false);
});
