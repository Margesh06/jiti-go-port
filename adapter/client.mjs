import { spawn } from 'node:child_process';
import { constants, existsSync } from 'node:fs';
import { access } from 'node:fs/promises';
import path from 'node:path';
import { createInterface } from 'node:readline';
import { fileURLToPath } from 'node:url';

const DEFAULT_TIMEOUT_MS = 15_000;
const PROTOCOL_VERSION = 1;
const adapterDirectory = path.dirname(fileURLToPath(import.meta.url));
const projectRoot = path.dirname(adapterDirectory);

// esbuild's own generic "Unexpected <token>" diagnostic text.
const esbuildGenericTokenError = /^Unexpected \S/;

export class DaemonProtocolError extends Error {
  constructor(code, message) {
    // Upstream jiti's parse failures surface as a plain `Error` (default
    // `.name`, no code prefix) whose message is "ParseError: <text>" —
    // verified against the real jiti package across several different
    // malformed sources. Babel's own parser falls back to a generic
    // "Unexpected token" for many (not all — "class name is required",
    // "expected \")\"" stay distinct) syntax errors; esbuild's
    // differently-worded but same-shape generic diagnostic ("Unexpected
    // \"}\"", "Unexpected end of file") maps cleanly onto it. Errors
    // esbuild reports with more specific text pass through unmapped rather
    // than force a false match. `.code` stays the real protocol code
    // either way — only display (`.name`, `.message`) changes, so nothing
    // that branches on `error.code` downstream needs to know about this
    // remapping.
    if (code === 'TRANSFORM_FAILED') {
      const mapped = esbuildGenericTokenError.test(message)
        ? 'Unexpected token '
        : message;
      super(`ParseError: ${mapped} `);
      this.name = 'Error';
    } else {
      super(`${code}: ${message}`);
      this.name = 'DaemonProtocolError';
    }
    this.code = code;
  }
}

export class DaemonClient {
  constructor(child, timeoutMs) {
    this.child = child;
    this.timeoutMs = timeoutMs;
    this.nextID = 0;
    this.pendingRequests = new Map();
    this.pinnedStamp = undefined;
    this.closed = false;
    this.failure = undefined;

    this.output = createInterface({ input: child.stdout });
    this.output.on('line', (line) => this.handleLine(line));

    child.on('error', (error) => this.fail(error));
    child.on('exit', (code, signal) => {
      if (this.closed) return;
      this.fail(
        new Error(`jiti-go daemon exited (code=${code}, signal=${signal})`),
      );
    });

    // A daemon connection idles between requests, sometimes forever: code
    // under evaluation can create its own nested createJiti() (real fixture
    // behavior, not hypothetical — cjs-interop's own fixture does exactly
    // this) and never close it. Unref'd while idle, this connection can't
    // block the process from exiting on its own; ref()/unref() toggle with
    // pendingRequests so a request actually in flight still keeps the
    // event loop alive until its response arrives.
    this.unrefConnection();
  }

  refConnection() {
    this.child.ref();
    this.child.stdout?.ref?.();
    this.child.stdin?.ref?.();
  }

  unrefConnection() {
    this.child.unref();
    this.child.stdout?.unref?.();
    this.child.stdin?.unref?.();
  }

  static async connect(options = {}) {
    const binary = resolveBinary();
    const timeoutMs = options.timeoutMs ?? DEFAULT_TIMEOUT_MS;
    const child = spawn(binary.command, binary.args, {
      stdio: ['pipe', 'pipe', 'inherit'],
    });
    const client = new DaemonClient(child, timeoutMs);
    try {
      const hello = await client.request({ op: 'hello' }, false);
      if (hello.result?.protocol !== PROTOCOL_VERSION) {
        throw new Error(
          `jiti-go protocol mismatch: expected ${PROTOCOL_VERSION}, got ${hello.result?.protocol}`,
        );
      }

      validateStamp(hello.stamp);
      validateStamp(hello.result?.stamp);
      assertSameBuildStamp(hello.result.stamp, hello.stamp);
      client.pinnedStamp = Object.freeze({ ...hello.stamp });
      // createJiti's own option shape is flat (fsCache, aliases, debug
      // alongside unrelated facade-only options like virtualModules) —
      // pick out only what op=options actually understands rather than
      // spreading everything and letting Decode's strict-unknown-fields
      // check reject the request.
      const daemonOptions = {};
      if (options.fsCache !== undefined) daemonOptions.fsCache = Boolean(options.fsCache);
      if (options.aliases !== undefined) daemonOptions.aliases = options.aliases;
      if (options.debug !== undefined) daemonOptions.debug = Boolean(options.debug);
      await client.request({ op: 'options', ...daemonOptions });
      return client;
    } catch (error) {
      client.fail(error);
      throw error;
    }
  }

  request(payload, verifyStamp = true) {
    if (this.closed) {
      return Promise.reject(this.failure ?? new Error('jiti-go daemon client is closed'));
    }

    const id = String(++this.nextID);
    const request = JSON.stringify({ ...payload, id });

    return new Promise((resolve, reject) => {
      const timeout = setTimeout(() => {
        const error = new Error(`jiti-go daemon timed out after ${this.timeoutMs}ms`);
        this.fail(error);
        reject(error);
      }, this.timeoutMs);

      if (this.pendingRequests.size === 0) this.refConnection();
      this.pendingRequests.set(id, { resolve, reject, timeout, verifyStamp });
      this.child.stdin.write(request + '\n');
    });
  }

  handleLine(line) {
    if (this.closed) return;
    let response;
    try {
      response = JSON.parse(line);
    } catch {
      this.fail(new Error('jiti-go daemon returned invalid JSON'));
      return;
    }
    if (!response || typeof response !== 'object' || typeof response.id !== 'string') {
      this.fail(new Error('jiti-go daemon returned an invalid response'));
      return;
    }

    const pending = this.pendingRequests.get(response.id);
    if (!pending) {
      this.fail(new Error('jiti-go daemon returned an unexpected response'));
      return;
    }

    clearTimeout(pending.timeout);
    this.pendingRequests.delete(response.id);
    if (this.pendingRequests.size === 0) this.unrefConnection();

    try {
      validateStamp(response.stamp);
      if (pending.verifyStamp) {
        assertSameBuildStamp(response.stamp, this.pinnedStamp);
      }
      if (!response.ok) {
        throw new DaemonProtocolError(
          response.error?.code ?? 'INTERNAL_ERROR',
          response.error?.message ?? 'daemon request failed',
        );
      }
      pending.resolve(response);
    } catch (error) {
      pending.reject(error);
      if (!(error instanceof DaemonProtocolError) || error.code === 'STAMP_MISMATCH') {
        this.fail(error);
      }
    }
  }

  fail(error) {
    if (this.closed) return;
    this.closed = true;
    this.failure = error;
    for (const pending of this.pendingRequests.values()) {
      clearTimeout(pending.timeout);
      pending.reject(error);
    }
    this.pendingRequests.clear();
    this.output.close();
    if (!this.child.killed) {
      this.child.kill();
    }
  }

  close() {
    if (this.closed) return;
    this.closed = true;
    for (const pending of this.pendingRequests.values()) {
      clearTimeout(pending.timeout);
      pending.reject(new Error('jiti-go daemon client closed'));
    }
    this.pendingRequests.clear();
    this.output.close();
    if (!this.child.killed) {
      this.child.kill();
    }
  }
}

export async function connect(options) {
  return DaemonClient.connect(options);
}

function validateStamp(stamp) {
  if (!stamp || typeof stamp !== 'object') {
    throw new Error('jiti-go daemon response missing a stamp');
  }
  if (typeof stamp.esbuild_api !== 'string' || typeof stamp.build_id !== 'string') {
    throw new Error('jiti-go daemon stamp is malformed');
  }
}

/**
 * Every response after hello must match hello's own esbuild/build
 * provenance — a daemon rebuilt or hot-swapped mid test-run must never
 * silently keep serving answers as if nothing changed.
 */
function assertSameBuildStamp(stamp, pinned) {
  if (!pinned) return;
  if (stamp.esbuild_api !== pinned.esbuild_api || stamp.build_id !== pinned.build_id) {
    throw new DaemonProtocolError(
      'STAMP_MISMATCH',
      `daemon stamp drifted mid-session (expected esbuild_api=${pinned.esbuild_api} build_id=${pinned.build_id}, got esbuild_api=${stamp.esbuild_api} build_id=${stamp.build_id})`,
    );
  }
}

/**
 * Resolves the jiti-go binary: a prebuilt `bin/jiti-go` next to the project
 * root if present (CI/Docker/anyone who ran `make build` first), otherwise
 * `go run ./cmd/jiti-go` — slower per spawn, but requires no separate build
 * step for a first-time `npm test`.
 */
function resolveBinary() {
  const prebuilt = path.join(projectRoot, 'bin', 'jiti-go');
  if (existsSync(prebuilt)) {
    return { command: prebuilt, args: ['daemon'] };
  }
  return { command: 'go', args: ['run', './cmd/jiti-go', 'daemon'] };
}

export async function assertBinaryReachable() {
  const binary = resolveBinary();
  if (binary.command === 'go') return;
  await access(binary.command, constants.X_OK);
}
