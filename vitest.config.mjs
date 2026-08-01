import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vitest/config';

const facade = fileURLToPath(new URL('./adapter/facade.mjs', import.meta.url));

export default defineConfig({
  resolve: {
    // The frozen suite reaches jiti through both the bare package name and
    // the built dist entry, never a relative path we could otherwise
    // intercept — both specifiers must land on the facade.
    alias: [
      { find: /^jiti$/, replacement: facade },
      { find: /^\.\.\/lib\/jiti\.mjs$/, replacement: facade },
    ],
    dedupe: ['jiti'],
  },
  test: {
    // Measured slice only. Everything else in tests/original needs jiti's
    // own src/, a runtime this port refuses by design (register/native/Bun
    // hooks), or JITI_ESM_EVAL_TEMP_FILE semantics not implemented here.
    include: [
      'tests/original/virtual-modules.test.ts',
      'tests/original/fixtures.test.ts',
    ],
    setupFiles: ['./adapter/vitest.setup.mjs'],
    // Each fixture spawns the CLI, which spawns the daemon — without a
    // prebuilt bin/jiti-go that spawn is `go run`, which is slower.
    testTimeout: 30_000,
  },
});
