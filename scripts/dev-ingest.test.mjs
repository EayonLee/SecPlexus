import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { cpSync, existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { test } from 'node:test';

test('development reload keeps both Ingest roles running when the installed runner is incompatible', {
  skip: process.platform === 'win32',
  timeout: 15000,
}, async () => {
  const root = mkdtempSync(path.join(tmpdir(), 'spx-dev-ingest-'));
  let dev;
  try {
    cpSync(new URL('.', import.meta.url), path.join(root, 'scripts'), { recursive: true });
    for (const directory of ['tools', 'src/apps/ingest', 'src/packages/go']) {
      mkdirSync(path.join(root, directory), { recursive: true });
    }
    writeFileSync(path.join(root, '.env'), '', { mode: 0o600 });
    writeFileSync(path.join(root, 'src/apps/ingest/config.yaml'), '');
    const source = path.join(root, 'src/apps/ingest/version.go');
    writeFileSync(source, 'v1');

    // Run real child processes while keeping the build and dependencies local to this fixture.
    const socket = createServer().listen(0, '127.0.0.1');
    await once(socket, 'listening');
    const { port } = socket.address();
    await new Promise((resolve) => socket.close(resolve));
    const executable = `#!${process.execPath}
const command = process.argv[2];
const port = ${port};
if (command === 'check-config') {
  console.log(JSON.stringify({ public_addr: '127.0.0.1:' + port, scheme: 'http' }));
}
if (command === 'check-runner' && 'VERSION' === 'incompatible') {
  console.error('runner-protocol-mismatch');
  process.exit(1);
}
if (command === 'serve') {
  if ('VERSION' === 'incompatible') process.exit(1);
  require('node:http').createServer((_, response) => response.end('VERSION')).listen(port, '127.0.0.1', () => {
    console.log(command, 'VERSION', process.pid);
  });
}
if (command === 'store-events') {
  console.log(command, 'VERSION', process.pid);
  setInterval(() => {}, 1000);
}
`;
    writeFileSync(path.join(root, 'tools/go'), `#!${process.execPath}
const fs = require('node:fs');
const executable = ${JSON.stringify(executable)};
const version = fs.readFileSync(${JSON.stringify(source)}, 'utf8');
fs.writeFileSync(process.argv[process.argv.indexOf('-o')+1], executable.replaceAll('VERSION', version), { mode: 0o755 });
`, { mode: 0o755 });

    const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.startsWith('SPX_')));
    dev = spawn(process.execPath, ['scripts/start.mjs', 'dev', 'ingest'], {
      cwd: root, env: { ...env, PATH: path.join(root, 'tools') },
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    let output = '';
    for (const stream of [dev.stdout, dev.stderr]) stream.on('data', (data) => { output += data; });
    async function waitForOutput(condition, detail) {
      const deadline = Date.now() + 4000;
      while (Date.now() < deadline && dev.exitCode === null) {
        if (condition()) return;
        await new Promise((resolve) => setTimeout(resolve, 25));
      }
      assert.fail(detail + '\n' + output);
    }
    async function waitForBuild(version) {
      await waitForOutput(() => output.includes('serve ' + version) && output.includes('store-events ' + version)
        && output.includes('started. Dependencies'), 'Both Ingest roles did not load ' + version);
    }
    await waitForBuild('v1');
    writeFileSync(source, 'incompatible');
    await waitForOutput(() => output.includes('runner-protocol-mismatch'), 'Ingest did not reject the incompatible runner before restart');
    for (const role of ['serve', 'store-events']) {
      const pid = Number(output.match(new RegExp(role + ' v1 (\\d+)'))?.[1]);
      assert.ok(pid);
      assert.doesNotThrow(() => process.kill(pid, 0));
    }
    assert.equal(await (await fetch('http://127.0.0.1:' + port + '/health/ready')).text(), 'v1');
    writeFileSync(source, 'v2');
    await waitForBuild('v2');
    assert.equal(existsSync(path.join(root, 'target')), false);
    for (const role of ['serve', 'store-events']) {
      const pid = Number(output.match(new RegExp(role + ' v1 (\\d+)'))?.[1]);
      assert.ok(pid);
      assert.throws(() => process.kill(pid, 0), { code: 'ESRCH' });
    }
  } finally {
    if (dev && dev.exitCode === null && dev.signalCode === null) {
      const exited = once(dev, 'exit');
      dev.kill('SIGTERM');
      await exited;
    }
    rmSync(root, { recursive: true, force: true });
  }
});
