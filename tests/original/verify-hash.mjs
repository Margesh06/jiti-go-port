#!/usr/bin/env node
// Proves tests/original/ hasn't been touched since kickoff: hashes every
// file's content individually, then hashes the sorted (path, hash) manifest
// as a whole. Portable on purpose — `shasum -a 256` (macOS) and
// `sha256sum` (Linux) produce identical file hashes but differ enough in
// output formatting that a shell one-liner isn't reliably reproducible
// across evaluators' machines; Node's crypto module is.
//
// Usage: node tests/original/verify-hash.mjs
// Recorded value (kickoff): see .port-mortem.toml's tests_original_sha256.

import { createHash } from 'node:crypto';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.dirname(fileURLToPath(import.meta.url));

function collectFiles(dir) {
  const out = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    if (entry.name === 'verify-hash.mjs') continue;
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      out.push(...collectFiles(full));
    } else if (entry.isFile()) {
      out.push(full);
    }
  }
  return out;
}

function sha256(buffer) {
  return createHash('sha256').update(buffer).digest('hex');
}

const files = collectFiles(root)
  .map((absPath) => path.relative(root, absPath))
  .sort();

const manifest = files
  .map((relPath) => `${sha256(readFileSync(path.join(root, relPath)))}  ${relPath}`)
  .join('\n');

const combined = sha256(Buffer.from(manifest, 'utf8'));

console.log(`files: ${files.length}`);
console.log(`tests_original_sha256: ${combined}`);
