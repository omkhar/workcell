// packages/core/src/telemetry/config.ts
var { env: env2 } = process18;
var proxy2 = opts.proxy || process?.env?.HTTPS_PROXY || process?.env?.https_proxy || env2.NO_PROXY;
var headers = getStringFromEnv(`OTEL_EXPORTER_OTLP_${signal}_HEADERS`);
var savedEnv = process.env;
