import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test } from 'node:test';

import { createJiti } from './facade.mjs';
import { DaemonClient } from './client.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const facadePath = path.join(here, 'facade.mjs');
const cliPath = path.join(here, '..', 'tests', 'lib', 'jiti-cli.mjs');
const fixtureEntry = path.join(
  here, '..', 'tests', 'original', 'fixtures', 'typescript', 'index.ts',
);

test('the jiti package self-reference resolves to the facade', () => {
  const req = createRequire(import.meta.url);
  assert.equal(req.resolve('jiti'), facadePath);
});

test('a separate process still resolves jiti to the facade, not vitest config', () => {
  // The anti-cheat guarantee is Node's own package self-reference
  // (adapter/package.json declares name "jiti"), not anything specific to
  // how the test runner (Vitest, node --test, a forked worker) happens to
  // be configured — a plain child process with no test-runner config at
  // all must get the identical result.
  const output = execFileSync(
    process.execPath,
    ['-e', "console.log(require.resolve('jiti'))"],
    { cwd: here },
  ).toString().trim();
  assert.equal(output, facadePath);
});

test('sync require returns the exact registered virtual module object', () => {
  const marker = { hello: 'world' };
  const jiti = createJiti(here, { virtualModules: { 'virtual:thing': marker } });
  assert.equal(jiti('virtual:thing'), marker);
  jiti.close();
});

test('a dead daemon process fails the client instead of falling back', async () => {
  // facade.mjs always resolves a real binary or `go run` in this repo's
  // own checkout, so there's no injection point to make the *real* daemon
  // unreachable from here. What actually matters — and what every caller
  // of DaemonClient depends on — is this lower-level guarantee: a daemon
  // that dies never leaves a request unanswered or silently substitutes a
  // fallback, it fails loudly.
  const doomedChild = spawn('node', ['-e', 'process.exit(1)'], { stdio: ['pipe', 'pipe', 'inherit'] });
  const client = new DaemonClient(doomedChild, 2000);
  await assert.rejects(() => client.request({ op: 'hello' }, false));
  assert.equal(client.closed, true, 'a dead daemon must close the client, not hang or fall back');
});

test('an async virtual module import never reaches the daemon', async () => {
  const marker = { hello: 'async-world' };
  const jiti = createJiti(here, { virtualModules: { 'virtual:async-thing': marker } });
  const result = await jiti.import('virtual:async-thing');
  assert.equal(result, marker);
  jiti.close();
});

test('the facade transforms TypeScript through the stamped daemon', async () => {
  const jiti = createJiti(here, {});
  const result = await jiti.transform('const x: number = 1\nexport { x }\n', { filename: 'inline.ts' });
  assert.ok(!result.code.includes(': number'), 'type annotation not stripped');
  assert.equal(typeof result.stamp?.build_id, 'string');
  jiti.close();
});

test('import evaluates an on-disk original TypeScript fixture through Go', async () => {
  const jiti = createJiti(fixtureEntry, {});
  const namespace = await jiti.import(fixtureEntry);
  assert.ok(namespace, 'expected a non-empty module namespace');
  jiti.close();
});

test('the CLI entry runs an original fixture end to end', () => {
  const result = execFileSync(process.execPath, [cliPath, fixtureEntry], {
    env: { ...process.env, JITI_CACHE: 'false' },
  }).toString();
  assert.ok(result.length > 0, 'expected fixture stdout');
});

test('a response stamped with a different build kills the session', async () => {
  // A minimal fake daemon: replies to every complete NDJSON line with the
  // matching id, stamping the first reply "build-a" and every reply after
  // that "build-b" — simulating a daemon that got rebuilt mid-session.
  const script = `
    let buffer = '';
    let count = 0;
    process.stdin.on('data', (chunk) => {
      buffer += chunk.toString();
      let idx;
      while ((idx = buffer.indexOf('\\n')) !== -1) {
        const line = buffer.slice(0, idx);
        buffer = buffer.slice(idx + 1);
        const req = JSON.parse(line);
        count += 1;
        const stamp = { esbuild_api: '0.25.0', build_id: count === 1 ? 'build-a' : 'build-b', cache: 'miss' };
        process.stdout.write(JSON.stringify({ id: req.id, ok: true, result: { protocol: 1, stamp }, stamp }) + '\\n');
      }
    });
  `;
  const child = spawn('node', ['-e', script], { stdio: ['pipe', 'pipe', 'inherit'] });
  const client = new DaemonClient(child, 5000);
  const hello = await client.request({ op: 'hello' }, false);
  client.pinnedStamp = Object.freeze({ ...hello.stamp });
  await assert.rejects(
    () => client.request({ op: 'options' }),
    (error) => error.code === 'STAMP_MISMATCH',
  );
  assert.equal(client.closed, true, 'a stamp mismatch must kill the session');
});

test('a request the daemon never answers times out and kills the session', async () => {
  const child = spawn('node', ['-e', 'process.stdin.resume();'], { stdio: ['pipe', 'pipe', 'inherit'] });
  const client = new DaemonClient(child, 200);
  await assert.rejects(() => client.request({ op: 'hello' }, false));
  assert.equal(client.closed, true, 'a timeout must kill the session');
});
