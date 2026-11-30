// provider-wrapper.sh loads this module with --import before Gemini runs.
// Gemini copies each key of a .env file that it finds into process.env when
// the key is not already set, and the agent can write those files. So this
// module puts process.env behind a proxy that keeps the set of names fixed:
// a name that was not set when Gemini started can never be added, whichever
// file, loader or API tries. Names set at start can still change, except the
// Gemini auth names and the names that the wrapper pins to an empty value,
// which keep their start value.
import { syncBuiltinESMExports } from 'node:module';
import process from 'node:process';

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

const env = process.env;
const known = new Set(Object.keys(env));
const fixed = new Set(AUTH_NAMES);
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
});
Object.defineProperty(process, 'env', {
  value: guarded,
  writable: false,
  enumerable: true,
  configurable: false,
});
// import * as process from 'node:process' reads env through the module
// namespace, which keeps the old object until this call.
syncBuiltinESMExports();
