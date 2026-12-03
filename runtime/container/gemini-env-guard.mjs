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
import EventEmitter from 'node:events';
import { readFileSync } from 'node:fs';
import { createRequire, syncBuiltinESMExports } from 'node:module';
import process from 'node:process';
import { fileURLToPath } from 'node:url';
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

// A worker started with env: SHARE_ENV writes the real environment directly,
// and a worker loads this guard only from its execArgv, never when it runs a
// string. So Worker becomes a function that reads each option once, as a
// plain value, refuses SHARE_ENV, a string to run and an option behind a
// getter, and puts this guard first in execArgv. Node's own class is not
// reachable from it: not as its prototype, nor as a constructor property. The
// thread handle under a worker can be taken from any worker and started with
// its own env and code, so its startThread runs only for a handle that Node
// made inside this function. Node's own workers, such as the hooks thread of
// module.register, do not start either.
const workerThreads = createRequire(import.meta.url)('node:worker_threads');
const { SHARE_ENV, Worker: NodeWorker } = workerThreads;
const {
  apply, construct, defineProperty, getOwnPropertyDescriptor, getPrototypeOf, ownKeys, setPrototypeOf,
} = Reflect;
const { isArray } = Array;
const NodeURL = URL;
const urlHref = getOwnPropertyDescriptor(NodeURL.prototype, 'href').get;
const { add: weakAdd, has: weakHas, delete: weakDelete } = WeakSet.prototype;
const refuse = (what) => {
  throw new Error(`Workcell does not let a Gemini worker ${what}.`);
};
const put = (target, key, value) => defineProperty(target, key, {
  __proto__: null, value, writable: true, enumerable: true, configurable: true,
});
const own = (value, key) => {
  const descriptor = getOwnPropertyDescriptor(value, key);
  return descriptor === undefined ? undefined : setPrototypeOf(descriptor, null) && descriptor;
};

// Node's constructor calls EventEmitter.init with the new worker before it
// stores the handle, so that call stays Node's own.
const emitterInit = EventEmitter.init;
const locked = (value) => ({ __proto__: null, value, writable: false, configurable: false });
defineProperty(emitterInit, 'call', locked(Function.prototype.call));
Object.freeze(emitterInit);
defineProperty(EventEmitter, 'init', locked(emitterInit));

// Each option is copied once, from own data properties, into an object
// without a prototype, so Node reads the values that the guard checked.
const plain = (value, name) => {
  const copy = { __proto__: null };
  if ((typeof value !== 'object' && typeof value !== 'function') || value === null) {
    return copy;
  }
  const keys = ownKeys(value);
  for (let i = 0; i < keys.length; i += 1) {
    const descriptor = own(value, keys[i]);
    if (descriptor !== undefined && !('value' in descriptor)) {
      refuse(`read ${name} through a getter`);
    }
    if (descriptor !== undefined && (descriptor.enumerable || name !== 'its env')) {
      put(copy, keys[i], descriptor.value);
    }
  }
  return copy;
};
const list = (value, name, convert) => {
  if (!isArray(value)) {
    refuse(`take ${name} that is not an array`);
  }
  const items = plain(value, name);
  const out = [];
  for (let i = 0; i < items.length; i += 1) {
    put(out, i, convert(items[i]));
  }
  return out;
};
const text = (value) => `${value}`;
const workerOptions = (options) => {
  const copy = plain(options, 'its options');
  if (copy.eval) {
    refuse('run a string');
  }
  if (copy.env === SHARE_ENV) {
    refuse('share the environment');
  }
  if (typeof copy.env === 'object' && copy.env !== null) {
    const env = plain(copy.env, 'its env');
    const keys = ownKeys(env);
    copy.env = { __proto__: null };
    for (let i = 0; i < keys.length; i += 1) {
      if (typeof keys[i] === 'string') {
        copy.env[keys[i]] = text(env[keys[i]]);
      }
    }
  }
  if (copy.argv) {
    copy.argv = list(copy.argv, 'argv', text);
  }
  if (copy.transferList) {
    copy.transferList = list(copy.transferList, 'transferList', (item) => item);
  }
  if (copy.resourceLimits != null) {
    copy.resourceLimits = plain(copy.resourceLimits, 'resourceLimits');
  }
  const execArgv = list(copy.execArgv ?? process.execArgv, 'execArgv', text);
  copy.execArgv = [`--import=${import.meta.url}`];
  for (let i = 0; i < execArgv.length; i += 1) {
    put(copy.execArgv, i + 1, execArgv[i]);
  }
  return copy;
};

// Node's constructor runs on a prototype that answers each read from the
// worker prototypes as they were when the guard loaded, and that lets the
// first handle stored on each worker start, and no other.
const initial = { __proto__: null };
const holders = new WeakSet();
const approved = new WeakSet();
let handleKey;
let handleProto;
const build = function build() {};
build.prototype = new Proxy({ __proto__: null }, {
  get(target, key, receiver) {
    const descriptor = initial[key];
    if (descriptor === undefined || 'value' in descriptor) {
      return descriptor?.value;
    }
    return descriptor.get === undefined ? undefined : apply(descriptor.get, receiver, []);
  },
  set(target, key, value, receiver) {
    if (handleKey === undefined && typeof value?.startThread === 'function') {
      handleKey = key;
      handleProto = getPrototypeOf(value);
    } else if (key === handleKey) {
      if (apply(weakHas, holders, [receiver])) {
        refuse('replace its thread handle');
      }
      apply(weakAdd, holders, [receiver]);
      apply(weakAdd, approved, [value]);
    }
    return put(receiver, key, value);
  },
  has(target, key) {
    return initial[key] !== undefined;
  },
});
function Worker(file, options) {
  if (new.target === undefined) {
    throw new TypeError("Class constructor Worker cannot be invoked without 'new'");
  }
  const path = typeof file === 'string' ? file : new NodeURL(apply(urlHref, file, []));
  const worker = construct(NodeWorker, [path, workerOptions(options)], build);
  return setPrototypeOf(worker, new.target.prototype) && worker;
}
defineProperty(NodeWorker.prototype, 'constructor', {
  __proto__: null, value: Worker, writable: true, enumerable: false, configurable: true,
});
Worker.prototype = NodeWorker.prototype;
for (let proto = NodeWorker.prototype; proto !== null; proto = getPrototypeOf(proto)) {
  const keys = ownKeys(proto);
  for (let i = 0; i < keys.length; i += 1) {
    initial[keys[i]] ??= own(proto, keys[i]);
  }
}
// Node stores the handle before it checks execArgv, so a worker with an
// execArgv that Node refuses shows the guard the handle without a thread.
try {
  const options = { execArgv: ['--workcell-no-such-option'] };
  construct(NodeWorker, [fileURLToPath(import.meta.url), options], build);
} catch {
  // Node refuses the execArgv, as intended.
}
if (handleProto === undefined) {
  throw new Error('Workcell could not find the thread handle of a Gemini worker.');
}
const startThread = handleProto.startThread;
defineProperty(handleProto, 'startThread', {
  __proto__: null,
  value: function start() {
    if (!apply(weakDelete, approved, [this])) {
      refuse('start a thread that Node did not make for it');
    }
    return apply(startThread, this, []);
  },
  writable: false,
  enumerable: true,
  configurable: false,
});
workerThreads.Worker = Worker;

// The ESM exports of node:process and node:worker_threads keep the old
// objects until this call.
syncBuiltinESMExports();
