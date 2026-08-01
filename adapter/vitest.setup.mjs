// Imported once per Vitest worker (setupFiles), before any test file runs.
// Importing the facade here triggers its own anti-cheat assertion
// (require.resolve('jiti') must land back on this exact file) immediately,
// in every worker, rather than lazily on whichever fixture happens to
// import it first — a broken resolution should fail loudly and early.
import '../adapter/facade.mjs';
