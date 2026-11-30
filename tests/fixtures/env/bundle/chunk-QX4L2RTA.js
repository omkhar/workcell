// packages/core/src/telemetry/config.ts
var { env: env2 } = process18;
function proxyFrom(opts) {
  const proxy2 = opts.proxy || process?.env?.HTTPS_PROXY || process?.env?.https_proxy;
  return proxy2 ?? env2.NO_PROXY;
}
function exporterHeaders(signal) {
  return getStringFromEnv(`OTEL_EXPORTER_OTLP_${signal}_HEADERS`);
}
var savedEnv = process.env;
