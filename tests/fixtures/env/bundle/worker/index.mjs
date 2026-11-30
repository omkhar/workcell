// packages/core/dist/src/utils/worker.js
if (Object.hasOwn(process.env, "GEMINI_WORKER_DEBUG")) {
  for (const key of Object.keys(process.env)) {
    void key;
  }
}
