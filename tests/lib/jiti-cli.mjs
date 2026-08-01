import { spawnSync } from 'node:child_process';

// eval.mjs's compileFunction(importModuleDynamically) and vm.SourceTextModule
// usage need --experimental-vm-modules. Static imports of anything that
// touches vm.SourceTextModule hoist above any runtime flag check we could do
// in this same process, so the only reliable way to guarantee the flag is
// on is to check argv and, if missing, re-exec this same script with it
// added before importing anything else.
if (!process.execArgv.includes('--experimental-vm-modules')) {
  const result = spawnSync(
    process.execPath,
    ['--experimental-vm-modules', ...process.argv.slice(1)],
    { stdio: 'inherit', env: { ...process.env, NODE_NO_WARNINGS: '1' } },
  );
  process.exit(result.status === null ? 1 : result.status);
}

import path from 'node:path';
import process from 'node:process';

import { createJiti } from '../../adapter/facade.mjs';

// Upstream's dist CLI entry, reimplemented against the facade. The frozen
// tests/original/fixtures.test.ts resolves `../lib/jiti-cli.mjs` from its
// own directory and spawns `node <that path> <fixture entry>`, so no
// resolver alias can stand in for it. tests/original/ mirrors upstream's
// test/, which makes tests/ the mirror of upstream's repo root — hence
// tests/lib/.
const entry = process.argv[2];
if (entry === undefined) {
  process.stderr.write('usage: jiti-cli.mjs <entry>\n');
  process.exitCode = 1;
} else {
  const entryPath = path.resolve(process.cwd(), entry);
  // The entry's own directory is the root: daemon resolution is
  // root-contained, and fixtures are self-contained directories.
  const jiti = createJiti(entryPath, { fsCache: process.env.JITI_CACHE !== 'false' });

  try {
    await jiti.import(entryPath);
  } catch (error) {
    process.exitCode = 1;
    process.stderr.write(`${error?.stack ?? String(error)}\n`);
  } finally {
    jiti.close();
  }
}
