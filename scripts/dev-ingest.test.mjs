import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { cpSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { test } from 'node:test';

test('development reload runs receiving and archiving from the same build', {
  skip: process.platform === 'win32',
  timeout: 15000,
}, async () => {
  const root = mkdtempSync(path.join(tmpdir(), 'spx-dev-ingest-'));
  let dev;
  try {
    cpSync(new URL('.', import.meta.url), path.join(root, 'scripts'), { recursive: true });
    for (const directory of ['tools', 'src/apps/ingest', 'src/packages/rust']) {
      mkdirSync(path.join(root, directory), { recursive: true });
    }
    writeFileSync(path.join(root, '.env'), '', { mode: 0o600 });
    writeFileSync(path.join(root, 'src/apps/ingest/config.yaml'), '');
    const source = path.join(root, 'src/apps/ingest/version.rs');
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
if (command === 'serve') {
  require('node:http').createServer((_, response) => response.end()).listen(port, '127.0.0.1', () => {
    console.log(command, 'VERSION', process.pid);
  });
}
if (command === 'store-events') {
  console.log(command, 'VERSION', process.pid);
  setInterval(() => {}, 1000);
}
`;
    writeFileSync(path.join(root, 'tools/cargo'), `#!${process.execPath}
const fs = require('node:fs');
fs.mkdirSync('target/debug', { recursive: true });
const executable = ${JSON.stringify(executable)};
const version = fs.readFileSync(${JSON.stringify(source)}, 'utf8');
fs.writeFileSync('target/debug/ingest', executable.replaceAll('VERSION', version), { mode: 0o755 });
`, { mode: 0o755 });

    const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.startsWith('SPX_')));
    dev = spawn(process.execPath, ['scripts/start.mjs', 'dev', 'ingest'], {
      cwd: root, env: { ...env, PATH: path.join(root, 'tools'), CARGO_TARGET_DIR: 'target' },
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    let output = '';
    for (const stream of [dev.stdout, dev.stderr]) stream.on('data', (data) => { output += data; });
    async function waitForBuild(version) {
      const deadline = Date.now() + 4000;
      while (Date.now() < deadline && dev.exitCode === null) {
        if (output.includes('serve ' + version) && output.includes('store-events ' + version)
          && output.includes('started. Dependencies')) return;
        await new Promise((resolve) => setTimeout(resolve, 25));
      }
      assert.fail('Both Ingest roles did not load ' + version + '\n' + output);
    }
    await waitForBuild('v1');
    writeFileSync(source, 'v2');
    await waitForBuild('v2');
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
