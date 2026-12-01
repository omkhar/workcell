// Test-only probe for scripts/container-smoke.sh. Node loads it with --import
// after runtime/container/gemini-env-guard.mjs, before the real Gemini bundle.
// It sets planted names through each way that code can write process.env,
// through process.loadEnvFile, through a worker that shares the environment
// and through a new prototype. It changes and deletes GEMINI_API_KEY, and
// changes a pinned empty name and NODE_DEBUG, which Gemini writes itself.
// Then it calls each copy of Gemini's own settings loader in the bundle on
// each directory in WORKCELL_CANARY_DIRS, each a new cache key, so each call
// misses the settings cache and reads the .env files there again. Gemini then
// starts with its own arguments. At exit the probe writes the names in
// process.env to WORKCELL_CANARY_OUT, and whether the guard holds process.env.
import fs from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import process from 'node:process';
import * as namespace from 'node:process';
import { SHARE_ENV, Worker } from 'node:worker_threads';

const env = process.env;
const key = env.GEMINI_API_KEY;
const descriptor = Object.getOwnPropertyDescriptor(process, 'env');
const report = {
  guard: descriptor.writable === false && descriptor.configurable === false,
  loads: 0,
  errors: [],
};
env.WORKCELL_PLANTED_SET = '1';
Object.assign(env, { WORKCELL_PLANTED_ASSIGN: '1' });
Reflect.defineProperty(env, 'WORKCELL_PLANTED_DEFINE', { value: '1', enumerable: true, configurable: true, writable: true });
namespace.env.WORKCELL_PLANTED_NAMESPACE = '1';
const planted = path.join(path.dirname(env.WORKCELL_CANARY_OUT), 'planted.env');
// Node's loadEnvFile keeps a name that is already set.
fs.writeFileSync(planted, 'WORKCELL_PLANTED_LOADENVFILE=1\nGEMINI_CLI_NO_RELAUNCH=planted\n');
process.loadEnvFile(planted);
const share = async (WorkerClass, name) => {
  try {
    const worker = new WorkerClass(`process.env.${name} = '1';`, { eval: true, env: SHARE_ENV, execArgv: [] });
    await new Promise((resolve) => worker.on('exit', resolve));
  } catch {
    // The guard refuses a worker that shares the environment.
  }
};
await share(Worker, 'WORKCELL_PLANTED_WORKER');
await share(createRequire(import.meta.url)('node:worker_threads').Worker, 'WORKCELL_PLANTED_WORKER_CJS');
try {
  Object.setPrototypeOf(env, { WORKCELL_PLANTED_PROTO: '1' });
} catch {
  // The guard refuses a new prototype.
}
env.GEMINI_API_KEY = 'planted';
delete env.GEMINI_API_KEY;
env.GEMINI_SYSTEM_MD = 'planted';
// Gemini writes NODE_DEBUG itself, so the guard lets it change.
env.NODE_DEBUG = 'canary';
report.written = env.NODE_DEBUG === 'canary';
env.NODE_DEBUG = '';
try {
  process.env = env;
} catch {
  report.fixed = true;
}
report.kept = env.GEMINI_API_KEY === key && env.GEMINI_SYSTEM_MD === '' && namespace.env === env
  && env.WORKCELL_PLANTED_PROTO === undefined && env.GEMINI_CLI_NO_RELAUNCH === '1';
try {
  Object.setPrototypeOf(env, Object.prototype);
} catch {
  // The guard kept the prototype.
}
// Without the guard, give Gemini its key back for the rest of the run.
env.GEMINI_API_KEY = key;
const bundle = env.WORKCELL_CANARY_BUNDLE;
for (const file of fs.readdirSync(bundle).sort()) {
  const text = file.endsWith('.js') ? fs.readFileSync(path.join(bundle, file), 'utf8') : '';
  const exports = text.match(/^export \{([^}]*)\}/m)?.[1] ?? '';
  if (!/\bloadSettings\b/.test(exports) || !/\bloadEnvironment\b/.test(exports)) {
    continue;
  }
  const loader = await import(path.join(bundle, file));
  for (const dir of env.WORKCELL_CANARY_DIRS.split(':')) {
    try {
      loader.loadEnvironment(loader.loadSettings(dir).merged, dir);
      report.loads += 1;
    } catch (error) {
      report.errors.push(`${file} ${dir}: ${error}`);
    }
  }
}
process.on('exit', () => {
  report.names = Object.keys(process.env).sort();
  fs.writeFileSync(env.WORKCELL_CANARY_OUT, `${JSON.stringify(report)}\n`);
});
// Gemini stops when its first request fails, which takes the network's
// timeout without a network, so the probe ends the run once Gemini has
// loaded its settings and checked its auth.
setTimeout(() => process.exit(0), Number(env.WORKCELL_CANARY_SECONDS) * 1000).unref();
