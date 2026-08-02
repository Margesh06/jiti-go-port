#!/usr/bin/env node
// Concurrency soak: real usage never has one client talking to one daemon
// in isolation — Vitest itself runs several worker processes in parallel,
// each spawning its own jiti-go daemon, and a single worker's own facade
// routinely has more than one request in flight at once (Promise.all over
// several imports). This harness reproduces both shapes at once and
// verifies more than "didn't crash": every response must be provably
// correlated to the request that produced it — silent request/response
// cross-talk under concurrent load would be data corruption, not a crash,
// and a crash-only check would miss it entirely.
//
// Usage: node bench/concurrency-soak.mjs [seconds] [concurrency]

import { spawnSync } from 'node:child_process';

// Same requirement and same reason as tests/lib/jiti-cli.mjs: eval.mjs's
// compileFunction(importModuleDynamically) and vm.SourceTextModule need
// --experimental-vm-modules, and a static import of anything that touches
// vm.SourceTextModule hoists above any runtime flag check in this same
// process — re-exec with the flag before importing the facade at all.
if (!process.execArgv.includes('--experimental-vm-modules')) {
  const result = spawnSync(
    process.execPath,
    ['--experimental-vm-modules', ...process.argv.slice(1)],
    { stdio: 'inherit', env: { ...process.env, NODE_NO_WARNINGS: '1' } },
  );
  process.exit(result.status === null ? 1 : result.status);
}

import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { rm, writeFile } from 'node:fs/promises';

import { createJiti } from '../adapter/facade.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, '..');

const durationSeconds = Number(process.argv[2]) || 15;
const concurrency = Number(process.argv[3]) || 8;

// A mix of loaders/shapes already proven correct individually by the
// original suite (fixtures.test.ts) — the soak's job is to prove they
// *stay* correct when several workers hit several different daemons at
// once, not to re-prove each fixture's own behavior from scratch.
const fixtureEntries = [
  'tests/original/fixtures/typescript/index.ts',
  'tests/original/fixtures/jsx/index.ts',
  'tests/original/fixtures/json/index.ts',
  'tests/original/fixtures/deps/index.ts',
  'tests/original/fixtures/async/index.js',
  'tests/original/fixtures/circular/index.js',
].map((p) => path.resolve(root, p));

function markerSnippet(workerId, opId) {
  const marker = `w${workerId}-op${opId}-${Math.floor(Math.random() * 1e9)}`;
  return {
    marker,
    source: `const __marker: string = "${marker}";\nexport const marker = __marker;\n`,
  };
}

async function runWorker(workerId, deadline, stats) {
  const jiti = createJiti(root, {});
  let opId = 0;
  try {
    while (Date.now() < deadline) {
      opId++;
      const { marker, source } = markerSnippet(workerId, opId);
      const entry = fixtureEntries[(workerId + opId) % fixtureEntries.length];

      // Two concurrent requests per round on the *same* connection (the
      // in-flight-pipelining shape a real facade caller uses via
      // Promise.all) plus N independent daemon processes across workers
      // (the real Vitest-worker-per-daemon shape) — both concurrency
      // axes exercised in one harness.
      const [transformOutcome, importOutcome] = await Promise.allSettled([
        jiti.transform(source, { filename: `soak-${workerId}-${opId}.ts` }),
        jiti.import(entry),
      ]);

      stats.total++;

      if (transformOutcome.status === 'rejected') {
        stats.transformErrors++;
        recordFailure(stats, { workerId, opId, kind: 'transform-error', error: String(transformOutcome.reason?.message ?? transformOutcome.reason) });
      } else if (!transformOutcome.value.code.includes(marker)) {
        // The single most important assertion in this whole harness: the
        // response we got back for *this* request must contain *this*
        // request's own unique marker. A daemon or adapter that ever
        // returns another in-flight request's answer would still pass
        // every other check and still be silently wrong.
        stats.crossTalk++;
        recordFailure(stats, { workerId, opId, kind: 'transform-cross-talk', marker, gotCode: transformOutcome.value.code });
      }

      if (importOutcome.status === 'rejected') {
        stats.importErrors++;
        recordFailure(stats, { workerId, opId, kind: 'import-error', entry, error: String(importOutcome.reason?.message ?? importOutcome.reason) });
      }
    }
  } finally {
    jiti.close();
  }
}

function recordFailure(stats, failure) {
  if (stats.failures.length < 50) stats.failures.push(failure);
}

async function main() {
  const startedAt = Date.now();
  const deadline = startedAt + durationSeconds * 1000;
  const stats = {
    total: 0,
    crossTalk: 0,
    transformErrors: 0,
    importErrors: 0,
    failures: [],
  };

  await Promise.all(
    Array.from({ length: concurrency }, (_, workerId) => runWorker(workerId, deadline, stats)),
  );

  const elapsed = (Date.now() - startedAt) / 1000;
  const failed = stats.crossTalk + stats.transformErrors + stats.importErrors;
  const summary = [
    `started_at: "${new Date(startedAt).toISOString()}"`,
    `duration_s: ${elapsed.toFixed(1)}`,
    `concurrency: ${concurrency}`,
    `total_rounds: ${stats.total}`,
    `throughput_rounds_per_s: ${(stats.total / elapsed).toFixed(1)}`,
    `cross_talk_failures: ${stats.crossTalk}`,
    `transform_errors: ${stats.transformErrors}`,
    `import_errors: ${stats.importErrors}`,
    failed > 0
      ? `result: ${failed} failure(s) — see concurrency-soak-failures.json`
      : 'result: zero failures across the full soak',
    '',
  ].join('\n');

  process.stdout.write(summary);
  await writeFile(path.join(here, 'concurrency-soak-log.txt'), summary);
  const failuresPath = path.join(here, 'concurrency-soak-failures.json');
  if (stats.failures.length > 0) {
    await writeFile(failuresPath, JSON.stringify(stats.failures, null, 2));
  } else {
    // A clean run must not leave a stale failures file from an earlier,
    // failing one sitting next to a log that now says "zero failures" —
    // that combination is actively misleading, not just untidy.
    await rm(failuresPath, { force: true });
  }
  if (failed > 0) process.exitCode = 1;
}

main().catch((error) => {
  process.stderr.write(`${error?.stack ?? error}\n`);
  process.exitCode = 1;
});
