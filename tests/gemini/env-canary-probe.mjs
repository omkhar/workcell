// Test-only probe for scripts/container-smoke.sh. Node loads it with --import
// after runtime/container/gemini-env-guard.mjs, before the real Gemini bundle.
// It sets planted names through each way that code can write process.env,
// changes and deletes GEMINI_API_KEY, and changes a pinned empty name and
// NODE_DEBUG, which Gemini writes itself. Then it calls each copy of Gemini's
// own settings loader in the bundle on each directory in
// WORKCELL_CANARY_DIRS, each a new cache key, so each call misses the
// settings cache and reads the .env files there again. Gemini then starts
// with its own arguments. At exit the probe writes the names in process.env
// to WORKCELL_CANARY_OUT, and whether the guard holds process.env.
import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';
import * as namespace from 'node:process';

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
report.kept = env.GEMINI_API_KEY === key && env.GEMINI_SYSTEM_MD === '' && namespace.env === env;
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
