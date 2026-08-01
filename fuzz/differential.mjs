#!/usr/bin/env node
// Differential fuzz: mutate a small TypeScript/JS seed corpus and feed each
// variant through both this port's own transform() (facade -> Go daemon ->
// esbuild) and the real npm `jiti` package (Node/Babel), then compare
// crash-parity — does one side accept a source the other refuses?
//
// The oracle is a plain devDependency of a *sibling* directory (default:
// ../oracle/node_modules/jiti next to this repo), never a dependency of
// this port itself: Go never shells out to Node for its own logic (only
// this JS-side fuzz driver, which exists purely to compare two outputs,
// touches both runtimes), and `npm install` here must never pull in real
// jiti — the facade's whole anti-cheat premise is that "jiti" only ever
// resolves to adapter/facade.mjs from inside this repo.
//
// Usage:
//   node fuzz/differential.mjs [seconds] [--oracle=/path/to/oracle/node_modules/jiti/lib/jiti.mjs]
// Env:
//   JITI_ORACLE=/path/to/oracle/node_modules/jiti/lib/jiti.mjs

import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { mkdir, writeFile } from 'node:fs/promises';

import { createJiti } from '../adapter/facade.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, '..');

const durationSeconds = Number(process.argv[2]) || 60;
const oraclePath =
  process.env.JITI_ORACLE ??
  process.argv.find((arg) => arg.startsWith('--oracle='))?.slice('--oracle='.length) ??
  path.resolve(root, '..', 'oracle', 'node_modules', 'jiti', 'lib', 'jiti.mjs');

const findingsDir = path.join(here, 'differential-findings');
const logPath = path.join(here, 'log.txt');

// A small, deliberately varied slice of TypeScript surface area: type
// annotations, interfaces, enums, classes, generics, optional chaining,
// destructuring, generators, decorators, template literals — enough shapes
// that mutating them exercises more than one esbuild/Babel code path.
const seedCorpus = [
  'const total: number = 41 + 1;\nconsole.log(total);',
  'interface Point { x: number; y?: number }\nconst p: Point = { x: 1 };\nconsole.log(p);',
  'enum Direction { Up, Down, Left, Right }\nconsole.log(Direction.Left);',
  'class Vector {\n  constructor(public x: number, public y: number) {}\n  length() { return Math.hypot(this.x, this.y); }\n}\nconsole.log(new Vector(3, 4).length());',
  'async function run() {\n  const v = await Promise.resolve(7);\n  console.log(v);\n}\nrun();',
  'const { a, ...rest } = { a: 1, b: 2, c: 3 };\nconsole.log(a, rest);',
  'const value = null as any;\nconsole.log(value?.foo?.bar ?? "fallback");',
  'type Pair<T> = [T, T];\nconst pair: Pair<string> = ["a", "b"];\nconsole.log(pair);',
  'const label = `count: ${1 + 2}`;\nconsole.log(label);',
  'function* counter() {\n  yield 1;\n  yield 2;\n}\nconsole.log([...counter()]);',
  'export default function greet() { return "hi"; }\nconsole.log(greet());',
  'const doubled = [1, 2, 3].map((n) => n * 2).filter((n) => n > 2);\nconsole.log(doubled);',
  'try {\n  throw new Error("bad");\n} catch (err: any) {\n  console.log(err.message);\n}',
  'function tag(target: any) {}\n@tag\nclass Widget {}\nconsole.log(Widget.name);',
  'const key = Symbol("k");\nconst obj = { [key]: 1 };\nconsole.log(obj[key]);',
];

const mutationAlphabet = '{}()[]<>;:,."\'`=+-*/!?&|~^%$#@ \n\t';

// A small deterministic PRNG (mulberry32) so a fixed seed always replays
// the exact same mutation sequence — a divergence found once must be
// reproducible from the seed alone, not just from the on-disk finding file.
function makeRandom(seed) {
  let state = seed;
  return () => {
    state |= 0;
    state = (state + 0x6d2b79f5) | 0;
    let t = Math.imul(state ^ (state >>> 15), 1 | state);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function mutate(source, random) {
  const chars = [...source];
  const edits = 1 + Math.floor(random() * 3);
  for (let i = 0; i < edits; i++) {
    const kind = Math.floor(random() * 3);
    const pos = Math.floor(random() * (chars.length + 1));
    const glyph = mutationAlphabet[Math.floor(random() * mutationAlphabet.length)];
    if (kind === 0 && chars.length > 0) {
      chars.splice(pos % chars.length, 1); // delete
    } else if (kind === 1) {
      chars.splice(pos, 0, glyph); // insert
    } else if (chars.length > 0) {
      chars[pos % chars.length] = glyph; // replace
    }
  }
  return chars.join('');
}

async function transformWithPort(jiti, source) {
  try {
    const result = await jiti.transform(source, { filename: 'fuzz.ts' });
    return { ok: true, code: result.code, stamp: result.stamp };
  } catch (error) {
    return { ok: false, error: String(error?.message ?? error) };
  }
}

// Upstream jiti doesn't throw synchronously on a parse error — it embeds an
// `exports.__JITI_ERROR__ = {...}` stub in the returned code and defers the
// throw to eval time, so the error carries real module context. jiti-go
// throws synchronously from the daemon's TRANSFORM_FAILED response instead.
// Counting only a thrown oracle exception as "rejected" would make this
// difference in *reporting convention* look like a crash-parity divergence
// on nearly every parse failure; treating an embedded stub as a rejection
// keeps the comparison about actual accept/reject behavior.
function oracleRejected(code) {
  return typeof code === 'string' && code.includes('__JITI_ERROR__');
}

async function transformWithOracle(oracleJiti, source) {
  try {
    const code = await oracleJiti.transform({ source, ts: true, filename: 'fuzz.ts' });
    if (oracleRejected(code)) return { ok: false, error: code };
    return { ok: true, code };
  } catch (error) {
    return { ok: false, error: String(error?.message ?? error) };
  }
}

function oracleVersion() {
  try {
    const pkg = execFileSync(
      process.execPath,
      ['-e', "console.log(JSON.parse(require('node:fs').readFileSync(require.resolve('jiti/package.json'),'utf8')).version)"],
      { cwd: path.dirname(oraclePath).split(`${path.sep}lib`)[0] },
    );
    return pkg.toString().trim();
  } catch {
    return 'unknown';
  }
}

function portSha() {
  try {
    return execFileSync('git', ['rev-parse', '--short', 'HEAD'], { cwd: root }).toString().trim();
  } catch {
    return 'unknown';
  }
}

async function main() {
  let oracleModule;
  try {
    oracleModule = await import(oraclePath);
  } catch (error) {
    process.stderr.write(
      `Cannot load oracle jiti from ${oraclePath}\n` +
        'Set JITI_ORACLE or pass --oracle=<path to oracle lib/jiti.mjs>.\n' +
        `(${error?.message ?? error})\n`,
    );
    process.exitCode = 1;
    return;
  }
  const oracleJiti = oracleModule.createJiti(import.meta.url, {});
  const jiti = createJiti(root, {});

  const random = makeRandom(0xc0ffee);
  const startedAt = Date.now();
  const deadline = startedAt + durationSeconds * 1000;

  let iterations = 0;
  let stamp;
  const divergences = [];

  await mkdir(findingsDir, { recursive: true });

  while (Date.now() < deadline) {
    const seed = seedCorpus[iterations % seedCorpus.length];
    const source = iterations < seedCorpus.length ? seed : mutate(seed, random);

    const [portResult, oracleResult] = await Promise.all([
      transformWithPort(jiti, source),
      transformWithOracle(oracleJiti, source),
    ]);
    iterations++;
    stamp ??= portResult.stamp;

    if (portResult.ok !== oracleResult.ok) {
      const finding = { iteration: iterations, source, port: portResult, oracle: oracleResult };
      divergences.push(finding);
      await writeFile(
        path.join(findingsDir, `divergence-${iterations}.json`),
        JSON.stringify(finding, null, 2),
      );
    }
  }

  jiti.close();

  const elapsed = ((Date.now() - startedAt) / 1000).toFixed(1);
  const log = [
    `started_at: "${new Date(startedAt).toISOString()}"`,
    `duration_s: ${elapsed}`,
    `inputs: ${iterations}`,
    `divergences: ${divergences.length}`,
    `oracle: "node ${process.version} + jiti@${oracleVersion()}"`,
    `port: "jiti-go@${portSha()}"`,
    `stamp_esbuild_api: "${stamp?.esbuild_api ?? 'unknown'}"`,
    `notes: "normalized transform compare; crash-parity only (embedded __JITI_ERROR__ counted as oracle rejection)"`,
    '',
  ].join('\n');

  process.stdout.write(log);
  await writeFile(logPath, log);
}

main().catch((error) => {
  process.stderr.write(`${error?.stack ?? error}\n`);
  process.exitCode = 1;
});
