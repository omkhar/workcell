#!/usr/bin/env node
// A small bundle shaped like the Gemini CLI bundle, for the env extractor.
import node_process from "node:process";
import { createRequire } from "node:module";
// packages/core/src/utils/logger.ts
function openLogStream() {
  if (node_process.env.LOG_STREAM) {
    return node_process.env.LOG_TOKENS === "1";
  }
  return false;
}
// node_modules/minimatch/dist/esm/index.js
var defaultPlatform = typeof process === "object" && process ? process.env?.__MINIMATCH_TESTING_PLATFORM__ || process.platform : "posix";
// node_modules/lru-cache/dist/esm/index.js
var PROCESS = typeof process === "object" && process ? process : {};
var printACPolyfillWarning = PROCESS.env?.LRU_CACHE_IGNORE_AC_WARNING !== "1";
// packages/cli/src/config/settings.ts
var GEMINI_SANDBOX_KEY = "GEMINI_SANDBOX";
function sandboxSetting() {
  return process2.env[GEMINI_SANDBOX_KEY] ?? process2.env["SEATBELT_PROFILE"];
}
function childEnv(extra) {
  return { ...process.env, ...extra };
}
