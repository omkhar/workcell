#!/usr/bin/env -S BASH_ENV= ENV= bash
# The shebang clears BASH_ENV/ENV only when the kernel applies it; these scripts
# also run as plain `/bin/bash <script>`, so clear them for every child bash.
# A startup file that already ran can pin either one readonly, which makes the
# unset fail while errexit is still off, so refuse to run while one survives.
unset BASH_ENV ENV
[[ -z "${BASH_ENV+set}${ENV+set}" ]] || {
  echo 'Workcell refuses a pinned BASH_ENV or ENV startup file.' >&2
  exit 2
}
readonly PATH='/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin'
export PATH
set -euo pipefail

AGENT_NAME="${WORKCELL_LAUNCH_TARGET:-${0##*/}}"
WORKCELL_COPILOT_TOKEN_HANDOFF_CONTAINER_DIR="${WORKCELL_COPILOT_TOKEN_HANDOFF_CONTAINER_DIR:-/opt/workcell/copilot-token-handoff}"
copilot_token_handoff_consumed_file="${WORKCELL_COPILOT_TOKEN_HANDOFF_CONTAINER_DIR}/copilot-token-consumed"
WORKCELL_COPILOT_AUTH_REQUIRED=""
export WORKCELL_WRAPPER_CONTEXT=1
export ADAPTER_ROOT="/opt/workcell/adapters"

pin_runtime_env() {
  local state_mode=""
  local state_profile=""
  local state_autonomy=""
  local state_mutability=""
  local pid1_mode=""
  local pid1_profile=""
  local pid1_autonomy=""
  local pid1_mutability=""

  HOME=/state/agent-home
  CODEX_HOME="${HOME}/.codex"
  COPILOT_HOME="${HOME}/.copilot"
  COPILOT_CACHE_HOME="${HOME}/.cache/github-copilot"
  TMPDIR=/state/tmp
  state_mode="$(workcell_runtime_state_value WORKCELL_MODE || true)"
  state_profile="$(workcell_runtime_state_value CODEX_PROFILE || true)"
  state_autonomy="$(workcell_runtime_state_value WORKCELL_AGENT_AUTONOMY || true)"
  state_mutability="$(workcell_runtime_state_value WORKCELL_CONTAINER_MUTABILITY || true)"
  pid1_mode="$(workcell_pid1_env_value WORKCELL_MODE || true)"
  pid1_profile="$(workcell_pid1_env_value CODEX_PROFILE || true)"
  pid1_autonomy="$(workcell_pid1_env_value WORKCELL_AGENT_AUTONOMY || true)"
  pid1_mutability="$(workcell_pid1_env_value WORKCELL_CONTAINER_MUTABILITY || true)"
  WORKCELL_MODE="${state_mode:-${pid1_mode:-strict}}"
  CODEX_PROFILE="${state_profile:-${pid1_profile:-${WORKCELL_MODE}}}"
  WORKCELL_AGENT_AUTONOMY="${state_autonomy:-${pid1_autonomy:-yolo}}"
  WORKCELL_CONTAINER_MUTABILITY="${state_mutability:-${pid1_mutability:-ephemeral}}"
  WORKCELL_COPILOT_AUTH_REQUIRED="$(workcell_pid1_env_value WORKCELL_COPILOT_AUTH_REQUIRED || true)"
  case "${WORKCELL_COPILOT_AUTH_REQUIRED}" in
    0 | 1 | '') ;;
    *) WORKCELL_COPILOT_AUTH_REQUIRED="" ;;
  esac
  export HOME CODEX_HOME COPILOT_HOME COPILOT_CACHE_HOME TMPDIR WORKCELL_MODE CODEX_PROFILE WORKCELL_AGENT_AUTONOMY WORKCELL_CONTAINER_MUTABILITY WORKCELL_COPILOT_AUTH_REQUIRED
}

sanitize_provider_env() {
  local env_name=""

  unset BASH_ENV
  unset ENV
  unset CLAUDE_CONFIG_DIR
  unset GEMINI_CLI_SYSTEM_SETTINGS_PATH
  unset GH_CONFIG_DIR
  unset GH_HOST
  unset GH_TOKEN
  unset GITHUB_TOKEN
  unset PLAIN_DIFF
  unset USE_BUILTIN_RIPGREP
  for env_name in "${!COPILOT_@}" "${!GITHUB_COPILOT_@}"; do
    unset "${env_name}"
  done
  unset DISABLE_AUTOUPDATER
  unset NODE_OPTIONS
  unset NODE_PATH
  unset NODE_EXTRA_CA_CERTS
  unset npm_config_userconfig
  unset NPM_CONFIG_USERCONFIG
  unset LD_AUDIT
  unset LD_LIBRARY_PATH
  unset SSL_CERT_FILE
  unset SSL_CERT_DIR
  unset CODEX_CA_CERTIFICATE
  unset OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT
  unset OTEL_EXPORTER_OTLP_ENDPOINT
  unset OTEL_EXPORTER_OTLP_HEADERS
  unset OTEL_EXPORTER_OTLP_PROTOCOL
  unset OTEL_EXPORTER_OTLP_TIMEOUT
  unset OTEL_EXPORTER_OTLP_TRACES_ENDPOINT
  unset OTEL_EXPORTER_OTLP_TRACES_HEADERS
  unset OTEL_EXPORTER_OTLP_TRACES_PROTOCOL
  unset OTEL_EXPORTER_OTLP_TRACES_TIMEOUT
  unset OTEL_EXPORTER_OTLP_METRICS_ENDPOINT
  unset OTEL_EXPORTER_OTLP_METRICS_HEADERS
  unset OTEL_EXPORTER_OTLP_METRICS_PROTOCOL
  unset OTEL_EXPORTER_OTLP_METRICS_TIMEOUT
  unset OTEL_EXPORTER_OTLP_LOGS_ENDPOINT
  unset OTEL_EXPORTER_OTLP_LOGS_HEADERS
  unset OTEL_EXPORTER_OTLP_LOGS_PROTOCOL
  unset OTEL_EXPORTER_OTLP_LOGS_TIMEOUT
  unset OTEL_RESOURCE_ATTRIBUTES
  unset OTEL_TRACES_EXPORTER
  unset OTEL_METRICS_EXPORTER
  unset OTEL_LOGS_EXPORTER
  workcell_sanitize_git_runtime_env
  export NODE_NO_WARNINGS=1
  export LD_PRELOAD=/usr/local/lib/libworkcell_exec_guard.so
}

workcell_provider_parent_is_launcher() {
  local parent_exe=""
  local launcher_path=""

  parent_exe="$(readlink "/proc/${PPID}/exe" 2>/dev/null || true)"
  [[ -n "${parent_exe}" ]] || return 1

  for launcher_path in \
    /usr/local/libexec/workcell/core/launcher \
    /usr/local/libexec/workcell/core/git; do
    if [[ -e "${launcher_path}" && "${parent_exe}" -ef "${launcher_path}" ]]; then
      return 0
    fi
  done

  return 1
}

require_managed_provider_launch() {
  if ! workcell_supported_agent "${AGENT_NAME}"; then
    workcell_die "Unsupported provider wrapper target: ${AGENT_NAME}"
  fi

  if [[ "${WORKCELL_PROVIDER_LAUNCHER_AUTHORITY:-0}" != "1" ]] ||
    ! workcell_provider_parent_is_launcher; then
    workcell_die "Workcell blocked direct provider wrapper execution."
  fi
  unset WORKCELL_PROVIDER_LAUNCHER_AUTHORITY
}

emit_codex_rules_mutability_notice() {
  local configured_mutability=""
  local effective_mutability=""
  local effective_reason=""

  if [[ "${AGENT_NAME}" != "codex" ]]; then
    return 0
  fi

  configured_mutability="$(workcell_codex_rules_mutability)"
  effective_mutability="$(workcell_current_effective_codex_rules_mutability)"
  effective_reason="$(workcell_codex_rules_effective_reason)"

  if [[ "${effective_mutability}" == "${configured_mutability}" ]]; then
    return 0
  fi

  case "${effective_reason}" in
    prompt-autonomy)
      echo "Workcell note: Codex prompt autonomy uses session-local execpolicy rules until this container exits." >&2
      echo "WORKCELL_EVENT codex-rules-mutability effective=session reason=prompt-autonomy" >&2
      ;;
    package-mutation)
      echo "Workcell warning: package-manager mutation forced session-local Codex execpolicy rules for the remainder of this already-lower-assurance session." >&2
      echo "WORKCELL_EVENT codex-rules-mutability effective=session reason=package-mutation" >&2
      ;;
  esac
}

workcell_die() {
  echo "$*" >&2
  exit 2
}

# shellcheck source=runtime/container/assurance.sh
source /usr/local/libexec/workcell/assurance.sh
# shellcheck source=runtime/container/generated-adapters.sh
source /usr/local/libexec/workcell/generated-adapters.sh
# shellcheck source=runtime/container/home-control-plane.sh
source /usr/local/libexec/workcell/home-control-plane.sh
# shellcheck source=runtime/container/runtime-user.sh
source /usr/local/libexec/workcell/runtime-user.sh

# workcell_provider_policy_check ID ARGS... runs the provider policy of ID
# over the provider arguments. The wrapper exports WORKCELL_WRAPPER_CONTEXT=1,
# so breakglass never applies here.
workcell_provider_policy_check() {
  /usr/local/libexec/workcell/workcell-provider-policy check --mode="${WORKCELL_MODE:-}" \
    --agent-ui="${AGENT_UI:-}" --wrapper-context="${WORKCELL_WRAPPER_CONTEXT:-}" "$@" || exit 2
}

sanitize_provider_env
pin_runtime_env
mkdir -p "${TMPDIR}"
if workcell_should_reexec_as_runtime_user; then
  workcell_reexec_as_runtime_user /usr/local/libexec/workcell/provider-wrapper.sh "$@"
fi
require_managed_provider_launch "$@"
seed_agent_home "${AGENT_NAME}"
emit_session_assurance_notice
emit_codex_rules_mutability_notice

codex_args_include_profile() {
  local arg=""
  local expect_value=0

  for arg in "$@"; do
    if [[ "${expect_value}" -eq 1 ]]; then
      return 0
    fi
    # A bare `--` ends option parsing: every following token is literal PROMPT
    # text, never an operator flag (e.g. `codex -- --profile breakglass` passes
    # "--profile breakglass" to the session as the prompt). Stop here so a
    # post-`--` `--profile` is NOT mistaken for an operator-supplied profile —
    # otherwise managed-profile injection would be skipped and the sandbox/
    # approval contract dropped. This mirrors codex_first_subcommand (above) and
    # the Codex provider policy (internal/providerpolicy/codex.go), which both
    # return/break at `--`.
    if [[ "${arg}" == "--" ]]; then
      return 1
    fi
    case "${arg}" in
      -p | --profile)
        expect_value=1
        ;;
      --profile=*)
        return 0
        ;;
    esac
  done

  return 1
}

# Resolve the Codex subcommand token from "$@" into CODEX_FIRST_SUBCOMMAND
# (empty for the default TUI: no subcommand, a bare prompt, or everything after
# `--`). Global value-taking flags consume their value so the real subcommand
# token is found, and `--*=*`/boolean flags (e.g. --version/--help) are skipped.
# Both managed-injection decisions below classify this single token.
# This list must cover EVERY value-taking top-level Codex global (from
# `codex --help`), and stay in lockstep with the Codex provider policy
# (internal/providerpolicy/codex.go): the policy must likewise consume or
# reject each of these values before its first-subcommand blocklist, or a flag
# value would be mistaken for the command token (e.g.
# `codex --local-provider ollama plugin`).
codex_first_subcommand() {
  CODEX_FIRST_SUBCOMMAND=""
  local arg="" skip_value=0
  for arg in "$@"; do
    if [[ "${skip_value}" -eq 1 ]]; then
      skip_value=0
      continue
    fi
    case "${arg}" in
      --)
        return 0
        ;;
      -c | --config | -m | --model | -i | --image | -C | --cd | \
        -a | --ask-for-approval | -s | --sandbox | -p | --profile | \
        --add-dir | --remote | --remote-auth-token-env | --local-provider | \
        --enable | --disable)
        skip_value=1
        ;;
      --*=* | -*) ;;
      *)
        CODEX_FIRST_SUBCOMMAND="${arg}"
        return 0
        ;;
    esac
  done
}

# Codex 0.134+ rejects the global --profile flag on non-runtime subcommands
# (e.g. `codex features`, `codex login`, `codex app-server`): it only applies to
# the runtime commands. Inject the managed --profile unless the resolved
# subcommand is a recognized non-runtime one (including aliases `a` for apply and
# `cloud-tasks` for cloud); runtime subcommands, the default TUI (empty token),
# and --version/--help all accept it. Call codex_first_subcommand first.
codex_managed_profile_applies() {
  case "${CODEX_FIRST_SUBCOMMAND}" in
    login | logout | plugin | mcp-server | tcp-tunnel | app-server | remote-control | \
      completion | update | doctor | apply | a | cloud | cloud-tasks | \
      exec-server | execpolicy | migrate-rollouts | features | help | debug)
      return 1
      ;;
    *)
      return 0
      ;;
  esac
}

# Codex 0.139 rejects --profile on `app-server` (the managed GUI backend), so
# codex_managed_profile_applies skips profile injection there. app-server does
# honor `-c` root config overrides. Disable its native sandbox after Workcell
# establishes the outer runtime boundary. The approval policy still comes from
# the injected --ask-for-approval flag. Leave the array empty for other commands.
codex_app_server_sandbox_args() {
  case "${CODEX_FIRST_SUBCOMMAND}" in
    app | app-server)
      MANAGED_CODEX_APP_SERVER_ARGS=(-c 'sandbox_mode="danger-full-access"')
      ;;
  esac
}

sanitize_gemini_sandbox_env() {
  local env_name=""

  # Gemini copies each key of the first .env file it finds (.gemini/.env in
  # the workspace, a parent or a worktree, ~/.gemini/.env, ~/.env) into its
  # environment unless the variable is already set, at start and again when
  # it reloads its settings, and the agent can write those files.
  # gemini-env-guard.mjs keeps any variable that is not set at start from
  # being set. Each variable above the marker line below is set to an empty
  # value, which each of its Gemini reads treats as unset, and the guard keeps
  # it empty. The exec sets GEMINI_SANDBOX=false.
  unset GEMINI_SANDBOX
  export GEMINI_SANDBOX_IMAGE=""
  export GEMINI_SANDBOX_IMAGE_DEFAULT=""
  export GEMINI_SANDBOX_PROXY_COMMAND=""
  export BUILD_SANDBOX=""
  export SANDBOX=""
  export SANDBOX_FLAGS=""
  export SANDBOX_MOUNTS=""
  export SANDBOX_ENV=""
  export SANDBOX_PORTS=""
  export SANDBOX_SET_UID_GID=""
  export SEATBELT_PROFILE=""
  # Each of these widens Gemini folder trust or moves the settings or trust
  # files that Workcell seeds: GEMINI_CLI_TRUST_WORKSPACE=true acts as
  # --skip-trust, and the test variables turn folder trust off.
  export GEMINI_CLI_TRUST_WORKSPACE=""
  export GEMINI_CLI_TRUSTED_FOLDERS_PATH=""
  export GEMINI_CLI_HOME=""
  export GEMINI_CLI_SYSTEM_SETTINGS_PATH=""
  export GEMINI_CLI_SYSTEM_DEFAULTS_PATH=""
  export GEMINI_CLI_INTEGRATION_TEST=""
  export VITEST=""
  # A GEMINI_EXP file can turn off the server-side admin controls experiment.
  export GEMINI_EXP=""
  # An IDE companion connection reports its own workspace trust. Gemini
  # reads only these six names.
  for env_name in "${!GEMINI_CLI_IDE_@}"; do
    unset "${env_name}"
  done
  export GEMINI_CLI_IDE_AUTH_TOKEN=""
  export GEMINI_CLI_IDE_PID=""
  export GEMINI_CLI_IDE_SERVER_PORT=""
  export GEMINI_CLI_IDE_SERVER_STDIO_ARGS=""
  export GEMINI_CLI_IDE_SERVER_STDIO_COMMAND=""
  export GEMINI_CLI_IDE_WORKSPACE_PATH=""
  # The system prompt, experimental agent and extension registry overrides.
  export GEMINI_SYSTEM_MD=""
  export GEMINI_WRITE_SYSTEM_MD=""
  export GEMINI_CLI_EXP_AGENT=""
  export GEMINI_CLI_EXTENSION_REGISTRY_URI=""
  # Gemini deletes this one when it reads it, so it cannot stay set.
  unset GEMINI_CLI_AUTH_OVERRIDE
  # Node reads NODE_OPTIONS only at start, and a worker thread or a child
  # that starts the real node, such as a relaunch, takes it too, whatever
  # execArgv it is given. So each Node that Gemini starts loads the env guard
  # and skips the global search paths, and the guard keeps a .env file or
  # Gemini itself from changing this value.
  export NODE_OPTIONS="--no-global-search-paths --import=/usr/local/libexec/workcell/gemini-env-guard.mjs"
  # Gemini telemetry. Each empty value reads as false or unset. The target
  # and protocol must hold a valid value, so they hold Gemini's defaults.
  export GEMINI_TELEMETRY_ENABLED=""
  export GEMINI_TELEMETRY_TRACES_ENABLED=""
  export GEMINI_TELEMETRY_TARGET="local"
  export GEMINI_TELEMETRY_OTLP_ENDPOINT=""
  export GEMINI_TELEMETRY_OTLP_PROTOCOL="grpc"
  export GEMINI_TELEMETRY_OTLP_HEADERS=""
  export GEMINI_TELEMETRY_LOG_PROMPTS=""
  export GEMINI_TELEMETRY_OUTFILE=""
  export GEMINI_TELEMETRY_USE_COLLECTOR=""
  export GEMINI_TELEMETRY_USE_CLI_AUTH=""
  # The OpenTelemetry variables that the Gemini bundle reads. OpenTelemetry
  # treats an empty value as unset.
  for env_name in "${!OTEL_@}"; do
    unset "${env_name}"
  done
  for env_name in \
    OTEL_ATTRIBUTE_COUNT_LIMIT OTEL_ATTRIBUTE_VALUE_LENGTH_LIMIT \
    OTEL_BLRP_EXPORT_TIMEOUT OTEL_BLRP_MAX_EXPORT_BATCH_SIZE \
    OTEL_BLRP_MAX_QUEUE_SIZE OTEL_BLRP_SCHEDULE_DELAY OTEL_BSP_EXPORT_TIMEOUT \
    OTEL_BSP_MAX_EXPORT_BATCH_SIZE OTEL_BSP_MAX_QUEUE_SIZE \
    OTEL_BSP_SCHEDULE_DELAY OTEL_CONFIG_FILE OTEL_EVENT_ATTRIBUTE_COUNT_LIMIT \
    OTEL_EXPORTER_OTLP_CERTIFICATE OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE \
    OTEL_EXPORTER_OTLP_CLIENT_KEY OTEL_EXPORTER_OTLP_COMPRESSION \
    OTEL_EXPORTER_OTLP_ENDPOINT OTEL_EXPORTER_OTLP_HEADERS \
    OTEL_EXPORTER_OTLP_INSECURE OTEL_EXPORTER_OTLP_LOGS_CERTIFICATE \
    OTEL_EXPORTER_OTLP_LOGS_CLIENT_CERTIFICATE \
    OTEL_EXPORTER_OTLP_LOGS_CLIENT_KEY OTEL_EXPORTER_OTLP_LOGS_COMPRESSION \
    OTEL_EXPORTER_OTLP_LOGS_ENDPOINT OTEL_EXPORTER_OTLP_LOGS_HEADERS \
    OTEL_EXPORTER_OTLP_LOGS_INSECURE OTEL_EXPORTER_OTLP_LOGS_PROTOCOL \
    OTEL_EXPORTER_OTLP_LOGS_TIMEOUT OTEL_EXPORTER_OTLP_METRICS_CERTIFICATE \
    OTEL_EXPORTER_OTLP_METRICS_CLIENT_CERTIFICATE \
    OTEL_EXPORTER_OTLP_METRICS_CLIENT_KEY \
    OTEL_EXPORTER_OTLP_METRICS_COMPRESSION \
    OTEL_EXPORTER_OTLP_METRICS_DEFAULT_HISTOGRAM_AGGREGATION \
    OTEL_EXPORTER_OTLP_METRICS_ENDPOINT OTEL_EXPORTER_OTLP_METRICS_HEADERS \
    OTEL_EXPORTER_OTLP_METRICS_INSECURE OTEL_EXPORTER_OTLP_METRICS_PROTOCOL \
    OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE \
    OTEL_EXPORTER_OTLP_METRICS_TIMEOUT OTEL_EXPORTER_OTLP_PROTOCOL \
    OTEL_EXPORTER_OTLP_TIMEOUT OTEL_EXPORTER_OTLP_TRACES_CERTIFICATE \
    OTEL_EXPORTER_OTLP_TRACES_CLIENT_CERTIFICATE \
    OTEL_EXPORTER_OTLP_TRACES_CLIENT_KEY OTEL_EXPORTER_OTLP_TRACES_COMPRESSION \
    OTEL_EXPORTER_OTLP_TRACES_ENDPOINT OTEL_EXPORTER_OTLP_TRACES_HEADERS \
    OTEL_EXPORTER_OTLP_TRACES_INSECURE OTEL_EXPORTER_OTLP_TRACES_PROTOCOL \
    OTEL_EXPORTER_OTLP_TRACES_TIMEOUT OTEL_EXPORTER_PROMETHEUS_HOST \
    OTEL_EXPORTER_PROMETHEUS_PORT OTEL_EXPORTER_ZIPKIN_ENDPOINT \
    OTEL_LINK_ATTRIBUTE_COUNT_LIMIT OTEL_LOGRECORD_ATTRIBUTE_COUNT_LIMIT \
    OTEL_LOGRECORD_ATTRIBUTE_VALUE_LENGTH_LIMIT OTEL_LOGS_EXPORTER \
    OTEL_LOG_LEVEL OTEL_METRICS_EXEMPLAR_FILTER OTEL_METRICS_EXPORTER \
    OTEL_METRIC_EXPORT_INTERVAL OTEL_METRIC_EXPORT_TIMEOUT \
    OTEL_NODE_EXPERIMENTAL_SDK_METRICS OTEL_NODE_RESOURCE_DETECTORS \
    OTEL_PROPAGATORS OTEL_RESOURCE_ATTRIBUTES OTEL_SDK_DISABLED \
    OTEL_SERVICE_NAME OTEL_SPAN_ATTRIBUTE_COUNT_LIMIT \
    OTEL_SPAN_ATTRIBUTE_PER_EVENT_COUNT_LIMIT \
    OTEL_SPAN_ATTRIBUTE_PER_LINK_COUNT_LIMIT \
    OTEL_SPAN_ATTRIBUTE_VALUE_LENGTH_LIMIT OTEL_SPAN_EVENT_COUNT_LIMIT \
    OTEL_SPAN_LINK_COUNT_LIMIT OTEL_TRACES_EXPORTER OTEL_TRACES_SAMPLER \
    OTEL_TRACES_SAMPLER_ARG; do
    export "${env_name}="
  done
  # A value of 0 or false drops a section of the system prompt.
  export GEMINI_PROMPT_AGENTCONTEXTS=""
  export GEMINI_PROMPT_AGENTSKILLS=""
  export GEMINI_PROMPT_COREMANDATES=""
  export GEMINI_PROMPT_FINALREMINDER=""
  export GEMINI_PROMPT_GIT=""
  export GEMINI_PROMPT_HOOKCONTEXT=""
  export GEMINI_PROMPT_INTERACTIVEYOLOMODE=""
  export GEMINI_PROMPT_OPERATIONALGUIDELINES=""
  export GEMINI_PROMPT_PLANNINGWORKFLOW=""
  export GEMINI_PROMPT_PREAMBLE=""
  export GEMINI_PROMPT_PRIMARYWORKFLOWS=""
  export GEMINI_PROMPT_SANDBOX=""
  # Log and trace files, extra request headers, the choice of authentication
  # and token storage, credential executables, TLS roots and certificates.
  export GEMINI_CLI_ACTIVITY_LOG_TARGET=""
  export GEMINI_DEBUG_LOG_FILE=""
  export GEMINI_CONTEXT_TRACE_DIR=""
  export GEMINI_CLI_CUSTOM_HEADERS=""
  export GEMINI_DEFAULT_AUTH_TYPE=""
  export GEMINI_API_KEY_AUTH_MECHANISM=""
  export GEMINI_CLI_USE_COMPUTE_ADC=""
  export GEMINI_FORCE_FILE_STORAGE=""
  export GEMINI_FORCE_ENCRYPTED_FILE_STORAGE=""
  export GOOGLE_EXTERNAL_ACCOUNT_ALLOW_EXECUTABLES=""
  export GOOGLE_API_CERTIFICATE_CONFIG=""
  export GRPC_DEFAULT_SSL_ROOTS_FILE_PATH=""
  export NODE_TLS_REJECT_UNAUTHORIZED=""
  export GITHUB_TOKEN=""
  # The OAuth callback listener and redirect host of Gemini's sign-ins.
  export OAUTH_CALLBACK_HOST=""
  export OAUTH_CALLBACK_PORT=""
  export GOOGLE_CLOUD_WORKSTATIONS=""
  export WEB_HOST=""
  # A Bazel test variable makes Gemini trust executables under the working
  # directory, and DEV=true connects the terminal UI to React DevTools.
  export TEST_SRCDIR=""
  export TEST_WORKSPACE=""
  export BAZEL_TEST=""
  export RUNFILES_DIR=""
  export DEV=""
  # Cloud Shell turns on compute ADC sign-in when no other auth is staged, and
  # the metadata variables move or assume the metadata server that ADC reads.
  export CLOUD_SHELL=""
  export EDITOR_IN_CLOUD_SHELL=""
  export GCE_METADATA_HOST=""
  export GCE_METADATA_IP=""
  export METADATA_SERVER_DETECTION=""
  # Gemini sets these two itself, so they start empty and stay writable.
  export GEMINI_CLI_WORKTREE_HANDLED=""
  export NODE_DEBUG=""
  # Each name under the marker is unset, as an empty one reads as set to a presence test or ??.
  # New Gemini env names: env-inventory reconcile pins each one below.
  unset -v ConEmuTask
  unset -v GAE_INSTANCE
  unset -v GOOGLE_API_USE_CLIENT_CERTIFICATE
  unset -v GOOGLE_API_USE_MTLS_ENDPOINT
}

# Gemini also reads its auth variables from a .env file, and ~/.gemini/.env,
# the session copy of the auth env file, is the agent's to write. So each
# auth variable comes from the root-owned mount, or is empty, and the guard
# keeps it. These are the names that workcell_gemini_env_key_is_supported
# accepts. workcell_export_egress_ca_cert has already refused an injection
# manifest other than the session bundle.
pin_gemini_auth_env() {
  local env_path=""
  local name=""
  local value=""

  env_path="$(workcell_manifest_direct_mount_path '.credentials["gemini_env"].mount_path // empty' || true)"
  for name in GEMINI_API_KEY GOOGLE_API_KEY GOOGLE_GENAI_USE_GCA \
    GOOGLE_GENAI_USE_VERTEXAI GOOGLE_CLOUD_PROJECT GOOGLE_CLOUD_PROJECT_ID \
    GOOGLE_CLOUD_LOCATION GOOGLE_CLOUD_REGION CLOUD_ML_REGION VERTEX_LOCATION \
    VERTEX_AI_LOCATION; do
    value=""
    if [[ -n "${env_path}" ]] && workcell_env_file_has_assignment_key "${env_path}" "${name}"; then
      value="$(workcell_env_file_assignment_value "${env_path}" "${name}")" ||
        workcell_die "Workcell cannot read ${name} from the Gemini auth env file ${env_path}."
    fi
    export "${name}=${value}"
  done
}

gemini_provider_script_path() {
  # The env inventory scans bundle/ and checks that the package bin is
  # bundle/gemini.js, so the wrapper runs that file and reads no bin.
  local script="/opt/workcell/providers/node_modules/@google/gemini-cli/bundle/gemini.js"

  [[ -f "${script}" && ! -L "${script}" ]] || workcell_die "Unable to find the Gemini provider entrypoint ${script}."
  printf '%s\n' "${script}"
}

workcell_read_copilot_handoff_file() {
  local token_file=""

  if [[ -r "${WORKCELL_RUNTIME_COPILOT_TOKEN_FILE_PATH}" ]]; then
    token_file="$(head -n1 "${WORKCELL_RUNTIME_COPILOT_TOKEN_FILE_PATH}")"
  fi
  unset WORKCELL_COPILOT_TOKEN_FILE
  printf '%s\n' "${token_file}"
}

workcell_mark_copilot_token_consumed() {
  if [[ -d "$(dirname "${copilot_token_handoff_consumed_file}")" ]]; then
    : >"${copilot_token_handoff_consumed_file}" ||
      workcell_die "Copilot auth token handoff consumed marker could not be written."
    chmod 0600 "${copilot_token_handoff_consumed_file}" || true
  fi
}

workcell_load_copilot_github_token() {
  local token=""
  local token_file=""

  token_file="$(workcell_read_copilot_handoff_file)"
  [[ -n "${token_file}" ]] || workcell_die "Copilot auth token handoff file is required."
  [[ -r "${token_file}" ]] || workcell_die "Copilot auth token handoff file is not readable."
  token="$(tr -d '\r\n' <"${token_file}")"
  rm -f -- "${token_file}" || workcell_die "Copilot auth token handoff file could not be removed."
  [[ -n "${token}" ]] || workcell_die "Copilot auth token is empty. Stage a non-empty copilot_github_token."
  workcell_mark_copilot_token_consumed
  printf '%s\n' "${token}"
}

workcell_discard_copilot_github_token() {
  local token_file=""

  token_file="$(workcell_read_copilot_handoff_file)"
  if [[ -n "${token_file}" ]]; then
    rm -f -- "${token_file}" || workcell_die "Copilot auth token handoff file could not be removed."
  fi
  workcell_mark_copilot_token_consumed
}

copilot_no_auth_invocation() {
  local first="${1:-}"
  local second="${2:-}"

  if [[ "${first}" == "copilot" ]]; then
    first="${second}"
  fi

  case "${first}" in
    -h | --help | -v | --version | help | version | completion)
      return 0
      ;;
  esac
  return 1
}

copilot_invocation_requires_auth() {
  case "${WORKCELL_COPILOT_AUTH_REQUIRED}" in
    0)
      return 1
      ;;
    1)
      return 0
      ;;
  esac
  if copilot_no_auth_invocation "$@"; then
    return 1
  fi
  return 0
}

case "${WORKCELL_AGENT_AUTONOMY}" in
  yolo | prompt) ;;
  *)
    workcell_die "Unsupported Workcell agent autonomy mode: ${WORKCELL_AGENT_AUTONOMY}"
    ;;
esac

# Claude Code does not read ~/.mcp.json. Pass the staged claude_mcp file from
# the root-owned mount, so the agent cannot rewrite the session copy. The
# strict flag ignores every other MCP source. A launch with no staged file
# keeps the Claude default.
claude_mcp_args() {
  local mcp_path=""

  workcell_manifest_active || return 0
  # The environment names the manifest, and the agent can change it. Accept
  # only the session manifest that the launcher mounts read-only.
  [[ "$(workcell_manifest_path)" == "${WORKCELL_SESSION_INJECTION_MANIFEST}" ]] ||
    workcell_die "Workcell refuses a claude_mcp injection manifest other than the session manifest."
  # Call jq here, not through workcell_manifest_direct_mount_path: that helper
  # runs under an OR-list, which hides a jq failure and reads as no entry.
  mcp_path="$(jq -r '.credentials["claude_mcp"].mount_path // empty' "$(workcell_manifest_path)")" ||
    workcell_die "Workcell cannot read the claude_mcp entry of the injection manifest."
  [[ -n "${mcp_path}" ]] || return 0
  workcell_validate_direct_mount_path "${mcp_path}"
  case "/${mcp_path}/" in
    */../*) workcell_die "Workcell refuses a claude_mcp mount path with a .. segment: ${mcp_path}" ;;
    *) ;;
  esac
  [[ -f "${mcp_path}" ]] || workcell_die "Workcell expected the mounted claude_mcp file: ${mcp_path}"
  MANAGED_CLAUDE_MCP_ARGS=(--mcp-config "${mcp_path}" --strict-mcp-config)
}

# Managed autonomy flags stay ahead of provider subcommands. User-authored
# autonomy overrides are denied before exec, so there should be no conflicting
# later flag left in "$@" to outvote the host-selected mode.
declare -a MANAGED_AUTONOMY_ARGS=()

case "${AGENT_NAME}:${WORKCELL_AGENT_AUTONOMY}" in
  codex:yolo)
    MANAGED_AUTONOMY_ARGS=(--ask-for-approval never)
    ;;
  codex:prompt)
    MANAGED_AUTONOMY_ARGS=(--ask-for-approval on-request)
    ;;
  claude:yolo)
    MANAGED_AUTONOMY_ARGS=(--permission-mode bypassPermissions)
    ;;
  claude:prompt)
    MANAGED_AUTONOMY_ARGS=(--permission-mode default)
    ;;
  gemini:yolo)
    MANAGED_AUTONOMY_ARGS=(--approval-mode yolo)
    ;;
  gemini:prompt)
    MANAGED_AUTONOMY_ARGS=(--approval-mode default)
    ;;
  copilot:yolo)
    MANAGED_AUTONOMY_ARGS=(
      "--available-tools=view,create,edit,apply_patch,grep,glob"
      "--allow-tool=read"
      "--allow-tool=write"
      --no-ask-user
    )
    ;;
  copilot:prompt)
    MANAGED_AUTONOMY_ARGS=(
      "--available-tools=view,create,edit,apply_patch,grep,glob"
    )
    ;;
  opencode:yolo)
    MANAGED_AUTONOMY_ARGS=(--auto)
    ;;
  amp:yolo)
    MANAGED_AUTONOMY_ARGS=(--dangerously-allow-all)
    ;;
esac

declare -a MANAGED_COPILOT_SAFETY_ARGS=(
  "--no-auto-update"
  "--disable-builtin-mcps"
  "--no-custom-instructions"
  "--disallow-temp-dir"
  "--log-dir"
  "${COPILOT_HOME}/logs"
  "--secret-env-vars=GH_TOKEN,GITHUB_TOKEN,COPILOT_GITHUB_TOKEN"
)

# A session that brokers a credential lists its session CA in the injection
# manifest.
workcell_export_egress_ca_cert

case "${AGENT_NAME}" in
  codex)
    codex_first_subcommand "$@"
    declare -a MANAGED_CODEX_PROFILE_ARGS=()
    declare -a MANAGED_CODEX_SANDBOX_ARGS=()
    if codex_managed_profile_applies; then
      MANAGED_CODEX_SANDBOX_ARGS=(--sandbox danger-full-access)
      if ! codex_args_include_profile "$@"; then
        MANAGED_CODEX_PROFILE_ARGS=(--profile "${CODEX_PROFILE}")
      fi
    fi
    declare -a MANAGED_CODEX_APP_SERVER_ARGS=()
    codex_app_server_sandbox_args
    workcell_provider_policy_check codex "$@"
    exec /usr/local/libexec/workcell/real/codex "${MANAGED_CODEX_PROFILE_ARGS[@]}" "${MANAGED_CODEX_SANDBOX_ARGS[@]}" "${MANAGED_CODEX_APP_SERVER_ARGS[@]}" "${MANAGED_AUTONOMY_ARGS[@]}" "$@"
    ;;
  claude)
    declare -a MANAGED_CLAUDE_MCP_ARGS=()
    claude_mcp_args
    workcell_provider_policy_check claude "$@"
    DISABLE_AUTOUPDATER=1 CLAUDE_CONFIG_DIR="${HOME}/.claude" exec /usr/local/libexec/workcell/real/claude \
      "${MANAGED_AUTONOMY_ARGS[@]}" \
      "${MANAGED_CLAUDE_MCP_ARGS[@]}" \
      "$@"
    ;;
  copilot)
    declare copilot_github_token=""
    workcell_provider_policy_check copilot "$@"
    if copilot_invocation_requires_auth "$@"; then
      copilot_github_token="$(workcell_load_copilot_github_token)"
      unset WORKCELL_COPILOT_GITHUB_TOKEN
      unset WORKCELL_COPILOT_TOKEN_FILE
      COPILOT_GITHUB_TOKEN="${copilot_github_token}" \
        COPILOT_AUTO_UPDATE=false \
        COPILOT_ENABLE_HTTP2=false \
        exec /usr/local/libexec/workcell/real/copilot \
        "${MANAGED_COPILOT_SAFETY_ARGS[@]}" \
        "${MANAGED_AUTONOMY_ARGS[@]}" \
        "$@"
    fi
    workcell_discard_copilot_github_token
    unset WORKCELL_COPILOT_GITHUB_TOKEN
    unset WORKCELL_COPILOT_TOKEN_FILE
    COPILOT_AUTO_UPDATE=false COPILOT_ENABLE_HTTP2=false exec /usr/local/libexec/workcell/real/copilot \
      "${MANAGED_COPILOT_SAFETY_ARGS[@]}" \
      "$@"
    ;;
  gemini)
    sanitize_gemini_sandbox_env
    pin_gemini_auth_env
    workcell_provider_policy_check gemini "$@"
    workcell_verify_control_plane_path "/usr/local/libexec/workcell/gemini-env-guard.mjs"
    # Gemini CLI self-relaunch conflicts with Workcell's protected exec boundary.
    # The bundle's require falls back to $HOME/.node_modules and
    # $HOME/.node_libraries for a module that is not installed, such as the
    # optional bufferutil, and the agent can write HOME, so Node skips them.
    GEMINI_CLI_NO_RELAUNCH=1 GEMINI_SANDBOX=false exec /usr/local/libexec/workcell/real/node \
      --no-global-search-paths \
      --import /usr/local/libexec/workcell/gemini-env-guard.mjs \
      "$(gemini_provider_script_path)" \
      "${MANAGED_AUTONOMY_ARGS[@]}" \
      "$@"
    ;;
  opencode)
    workcell_provider_policy_check opencode "$@"
    for env_name in "${!OPENCODE_@}"; do
      unset "${env_name}"
    done
    # The workspace config and .opencode/ directories are repository input,
    # so OpenCode reads only the session-home and the managed configuration.
    # OPENCODE_CONFIG_CONTENT applies after the session-home file. A snapshot
    # starts git with its own --git-dir, --work-tree and -c options, and that
    # start ended with EPERM in a live session, so snapshots are off. OpenCode
    # refuses --auto before the run command, so the managed autonomy option
    # goes last; the policy refuses --, so no later argument is literal text.
    OPENCODE_CONFIG_CONTENT='{"autoupdate":false,"share":"disabled","snapshot":false}' \
      OPENCODE_DISABLE_PROJECT_CONFIG=1 \
      OPENCODE_DISABLE_AUTOUPDATE=1 \
      OPENCODE_DISABLE_MODELS_FETCH=1 \
      OPENCODE_DISABLE_LSP_DOWNLOAD=1 \
      exec /usr/local/libexec/workcell/real/opencode \
      "$@" \
      "${MANAGED_AUTONOMY_ARGS[@]}"
    ;;
  goose)
    workcell_provider_policy_check goose "$@"
    for env_name in "${!GOOSE_@}"; do
      unset "${env_name}"
    done
    # goose reads its provider, mode, extra config files and recipe sources
    # from GOOSE_* variables, so only the managed ones reach it: no telemetry,
    # no keyring (the container has none; goose keeps the provider key in the
    # session home), and the autonomy mode. goose runs each tool without a
    # prompt when GOOSE_MODE is auto, its default, so prompt autonomy sets
    # approve.
    goose_mode="approve"
    if [[ "${WORKCELL_AGENT_AUTONOMY}" == "yolo" ]]; then
      goose_mode="auto"
    fi
    GOOSE_TELEMETRY_OFF=1 \
      GOOSE_DISABLE_KEYRING=1 \
      GOOSE_MODE="${goose_mode}" \
      exec /usr/local/libexec/workcell/real/goose \
      "$@"
    ;;
  amp)
    workcell_provider_policy_check amp "$@"
    for env_name in "${!AMP_@}"; do
      unset "${env_name}"
    done
    # Amp reads its server URL, API key and settings path from AMP_*
    # variables, so only the managed ones reach it: no update check, and no
    # terminal access from ampcode.com. The managed autonomy option is global,
    # so it goes before a command.
    AMP_SKIP_UPDATE_CHECK=1 \
      AMP_REMOTE_CONTROL_TERMINAL=0 \
      exec /usr/local/libexec/workcell/real/amp \
      "${MANAGED_AUTONOMY_ARGS[@]}" \
      "$@"
    ;;
  *)
    workcell_die "Unsupported provider wrapper target: ${AGENT_NAME}"
    ;;
esac
