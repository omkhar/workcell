// provider-wrapper.sh loads this module with --import before Gemini runs, and
// through NODE_OPTIONS in each worker thread or Node child that Gemini starts.
// Gemini copies each key of a .env file that it finds into process.env when
// the key is not already set, and the agent can write those files. So this
// module puts process.env behind a proxy that keeps the set of names fixed:
// a name that was not set when Gemini started can never be added, whichever
// file, loader or API tries. Names set at start can still change, except the
// Gemini auth names and the names that the wrapper pins to an empty value,
// which keep their start value. Node's own ways to write the environment
// without process.env go through the proxy too, or are refused.
import { readFileSync } from 'node:fs';
import { createRequire, syncBuiltinESMExports } from 'node:module';
import process from 'node:process';
import { parseEnv } from 'node:util';

// The keys that a Gemini auth env file may hold
// (workcell_gemini_env_key_is_supported). The wrapper sets each one from the
// mounted credential, or to an empty value.
const AUTH_NAMES = [
  'GEMINI_API_KEY', 'GOOGLE_API_KEY', 'GOOGLE_GENAI_USE_GCA',
  'GOOGLE_GENAI_USE_VERTEXAI', 'GOOGLE_CLOUD_PROJECT', 'GOOGLE_CLOUD_PROJECT_ID',
  'GOOGLE_CLOUD_LOCATION', 'GOOGLE_CLOUD_REGION', 'CLOUD_ML_REGION',
  'VERTEX_LOCATION', 'VERTEX_AI_LOCATION',
];
// Gemini writes these itself, so the wrapper sets them empty and they stay
// writable.
const SELF_WRITTEN = new Set(['GEMINI_CLI_WORKTREE_HANDLED', 'NODE_DEBUG']);
// The wrapper sets NODE_OPTIONS to load this guard in each Node that Gemini
// starts, and Gemini's children find their programs and home by PATH and
// HOME: each keeps its start value. Gemini sets HOME to the value that Node
// already reports, which the dropped write keeps.
const PINNED = ['NODE_OPTIONS', 'PATH', 'HOME'];

const env = process.env;
const known = new Set(Object.keys(env));
const fixed = new Set([...AUTH_NAMES, ...PINNED]);
for (const name of known) {
  if (env[name] === '' && !SELF_WRITTEN.has(name)) {
    fixed.add(name);
  }
}
for (const name of AUTH_NAMES) {
  if (!known.has(name)) {
    throw new Error(`Workcell expected the wrapper to set ${name}.`);
  }
}
const writable = (name) => typeof name === 'string' && known.has(name) && !fixed.has(name);

// A dropped write still reports success, so strict-mode code goes on as if
// the variable were unset or unchanged, as it would with a pinned value.
const guarded = new Proxy(env, {
  set(target, name, value) {
    if (writable(name)) {
      target[name] = value;
    }
    return true;
  },
  defineProperty(target, name, descriptor) {
    return writable(name) ? Reflect.defineProperty(target, name, descriptor) : true;
  },
  deleteProperty() {
    return true;
  },
  // A new prototype would add inherited names that a read still finds.
  setPrototypeOf() {
    return false;
  },
  // Node's own env object refuses this too, and the proxy keeps it that way.
  preventExtensions() {
    return false;
  },
});
Object.defineProperty(process, 'env', {
  value: guarded,
  writable: false,
  enumerable: true,
  configurable: false,
});

// process.loadEnvFile writes the real environment directly. Like Node's, this
// one keeps a name that is already set, and it writes through the proxy.
process.loadEnvFile = function loadEnvFile(file = '.env') {
  for (const [name, value] of Object.entries(parseEnv(readFileSync(file, 'utf8')))) {
    if (!Object.hasOwn(process.env, name)) {
      process.env[name] = value;
    }
  }
};

// A worker started with env: SHARE_ENV writes the real environment directly.
// A worker loads this guard only from its execArgv or from the NODE_OPTIONS
// of its own env, and one that runs a string loads neither, so each worker
// gets the guard in its execArgv and none may run a string.
const workerThreads = createRequire(import.meta.url)('node:worker_threads');
const { SHARE_ENV, Worker } = workerThreads;
workerThreads.Worker = class extends Worker {
  constructor(file, options) {
    if (options?.env === SHARE_ENV) {
      throw new Error('Workcell does not let a Gemini worker share the environment.');
    }
    if (options?.eval) {
      throw new Error('Workcell does not let a Gemini worker run a string.');
    }
    const execArgv = [`--import=${import.meta.url}`, ...(options?.execArgv ?? process.execArgv)];
    super(file, { ...options, execArgv });
  }
};

// The ESM exports of node:process and node:worker_threads keep the old
// objects until this call.
syncBuiltinESMExports();
