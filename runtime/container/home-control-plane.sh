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
if [[ "${PATH}" != '/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin' ]]; then
  PATH='/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin'
fi
readonly PATH
export PATH

# shellcheck source=runtime/container/assurance.sh
source /usr/local/libexec/workcell/assurance.sh

workcell_managed_session_root_for_path() {
  local path="$1"

  case "${path}" in
    /state/agent-home | /state/agent-home/*)
      printf '/state/agent-home\n'
      ;;
    /state/injected | /state/injected/*)
      printf '/state/injected\n'
      ;;
    *)
      workcell_die "Workcell session target is outside the managed session roots: ${path}"
      ;;
  esac
}

workcell_assert_no_symlink_path_components() {
  local path="$1"
  local label="$2"
  local include_target="${3:-1}"
  local root=""
  local current=""

  root="$(workcell_managed_session_root_for_path "${path}")"
  if [[ "${include_target}" == "1" ]]; then
    current="${path}"
  else
    current="$(dirname "${path}")"
  fi
  while :; do
    if [[ -L "${current}" ]]; then
      workcell_die "Workcell refused ${label}: symlinked session path component ${current}"
    fi
    if [[ "${current}" == "${root}" ]]; then
      return 0
    fi
    current="$(dirname "${current}")"
  done
}

workcell_prepare_session_parent() {
  local target_path="$1"
  local label="$2"
  local parent_path=""

  workcell_assert_no_symlink_path_components "${target_path}" "${label}" 0
  parent_path="$(dirname "${target_path}")"
  mkdir -p "${parent_path}"
  workcell_assert_no_symlink_path_components "${target_path}" "${label}" 0
}

workcell_prepare_session_directory() {
  local target_path="$1"
  local label="$2"

  workcell_prepare_session_parent "${target_path}" "${label}"
  if [[ -e "${target_path}" ]] && [[ ! -d "${target_path}" ]]; then
    rm -rf "${target_path}"
  fi
  mkdir -p "${target_path}"
  workcell_assert_no_symlink_path_components "${target_path}" "${label}"
  workcell_file_trace_log_path_state "prepare-directory" "${target_path}" "label=$(printf '%q' "${label}")"
}

workcell_reset_session_target() {
  local target_path="$1"
  local label="$2"

  workcell_prepare_session_parent "${target_path}" "${label}"
  if [[ -L "${target_path}" ]]; then
    workcell_file_trace_log_path_state "reset-remove" "${target_path}" "label=$(printf '%q' "${label}")"
    rm -f "${target_path}"
  elif [[ -e "${target_path}" ]]; then
    workcell_file_trace_log_path_state "reset-remove" "${target_path}" "label=$(printf '%q' "${label}")"
    rm -rf "${target_path}"
  fi
  workcell_assert_no_symlink_path_components "${target_path}" "${label}"
  workcell_file_trace_emit \
    "event=reset-complete" \
    "path=$(printf '%q' "${target_path}")" \
    "label=$(printf '%q' "${label}")"
}

workcell_link_control_plane_path() {
  local source_path="$1"
  local target_path="$2"

  workcell_reset_session_target "${target_path}" "control-plane link"
  ln -s "${source_path}" "${target_path}"
  workcell_file_trace_log_path_state "link-control-plane" "${target_path}" "source=$(printf '%q' "${source_path}")"
}

workcell_copy_control_plane_tree() {
  local source_path="$1"
  local target_path="$2"
  local file_mode="$3"
  local dir_mode="$4"

  workcell_reset_session_target "${target_path}" "control-plane tree"
  mkdir -p "${target_path}"
  cp -R "${source_path}/." "${target_path}"
  find "${target_path}" -type d -exec chmod "${dir_mode}" {} +
  find "${target_path}" -type f -exec chmod "${file_mode}" {} +
  chmod "${dir_mode}" "${target_path}"
  workcell_file_trace_log_path_state "copy-control-plane-tree" "${target_path}" "source=$(printf '%q' "${source_path}")"
}

workcell_copy_control_plane_file() {
  local source_path="$1"
  local target_path="$2"
  local file_mode="$3"

  workcell_reset_session_target "${target_path}" "control-plane file"
  cp "${source_path}" "${target_path}"
  chmod "${file_mode}" "${target_path}"
  workcell_file_trace_log_path_state "copy-control-plane-file" "${target_path}" "source=$(printf '%q' "${source_path}")"
}

WORKCELL_FILE_TRACE_PATH="${WORKCELL_FILE_TRACE_PATH:-}"
WORKCELL_FILE_TRACE_INTERVAL_SEC="${WORKCELL_FILE_TRACE_INTERVAL_SEC:-1}"
WORKCELL_FILE_TRACE_WATCH_PID=""
WORKCELL_FILE_TRACE_WATCH_ROOT=""
WORKCELL_FILE_TRACE_WATCH_STATE_FILE=""

workcell_file_trace_enabled() {
  [[ -n "${WORKCELL_FILE_TRACE_PATH}" ]]
}

workcell_file_trace_emit() {
  local field=""

  workcell_file_trace_enabled || return 0
  mkdir -p "$(dirname "${WORKCELL_FILE_TRACE_PATH}")"
  : >>"${WORKCELL_FILE_TRACE_PATH}"
  chmod 0600 "${WORKCELL_FILE_TRACE_PATH}" 2>/dev/null || true
  printf '%s' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >>"${WORKCELL_FILE_TRACE_PATH}"
  for field in "$@"; do
    printf '\t%s' "${field}" >>"${WORKCELL_FILE_TRACE_PATH}"
  done
  printf '\n' >>"${WORKCELL_FILE_TRACE_PATH}"
}

workcell_file_trace_path_is_sensitive() {
  local path="$1"
  local candidate=""
  local -a sensitive_exact_paths=(
    "${HOME}/.claude.json"
    "${HOME}/.mcp.json"
    "${HOME}/.npmrc"
    "${HOME}/.pypirc"
  )
  local -a sensitive_prefixes=(
    "${HOME}/.aws"
    "${HOME}/.azure"
    "${HOME}/.codex"
    "${HOME}/.claude"
    "${HOME}/.copilot"
    "${HOME}/.cache/github-copilot"
    "${HOME}/.config/aws"
    "${HOME}/.config/azure"
    "${HOME}/.config/claude-code"
    "${HOME}/.config/github-copilot"
    "${HOME}/.config/docker"
    "${HOME}/.gemini"
    "${HOME}/.config/gcloud"
    "${HOME}/.config/gh"
    "${HOME}/.docker"
    "${HOME}/.gnupg"
    "${HOME}/.kube"
    "${HOME}/.npm"
    "${HOME}/.ssh"
    "${HOME}/.terraform.d"
  )

  for candidate in "${sensitive_exact_paths[@]}"; do
    if [[ "${path}" == "${candidate}" ]]; then
      return 0
    fi
  done

  for candidate in "${sensitive_prefixes[@]}"; do
    if [[ "${path}" == "${candidate}" ]] || [[ "${path}" == "${candidate}/"* ]]; then
      return 0
    fi
  done

  return 1
}

workcell_file_trace_snapshot_row() {
  local path="$1"
  local kind="missing"
  local mode="-"
  local size="-"
  local mtime="-"
  local target="-"

  workcell_file_trace_path_is_sensitive "${path}" && return 1

  if [[ -L "${path}" ]]; then
    kind="symlink"
    target="$(readlink "${path}" 2>/dev/null || true)"
  elif [[ -d "${path}" ]]; then
    kind="dir"
  elif [[ -f "${path}" ]]; then
    kind="file"
  elif [[ -e "${path}" ]]; then
    kind="other"
  fi

  if [[ "${kind}" != "missing" ]]; then
    mode="$(stat -c '%a' -- "${path}" 2>/dev/null || true)"
    size="$(stat -c '%s' -- "${path}" 2>/dev/null || true)"
    mtime="$(stat -c '%Y' -- "${path}" 2>/dev/null || true)"
  fi

  printf '%q\t%s\t%s\t%s\t%s\t%q\n' "${path}" "${kind}" "${mode:-?}" "${size:-?}" "${mtime:-?}" "${target}"
}

workcell_file_trace_collect_snapshot() {
  local root_path="$1"
  local output_path="$2"
  local candidate=""
  local row=""

  : >"${output_path}"
  [[ -d "${root_path}" ]] || return 0
  while IFS= read -r -d '' candidate; do
    row="$(workcell_file_trace_snapshot_row "${candidate}")" || continue
    printf '%s\n' "${row}" >>"${output_path}"
  done < <(find "${root_path}" -xdev \( -type d -o -type f -o -type l \) -print0 | LC_ALL=C sort -z)
}

workcell_file_trace_diff_snapshots() {
  local phase="$1"
  local before_path="$2"
  local after_path="$3"
  local path_key=""
  local state=""
  local -A before_map=()
  local -A after_map=()

  [[ -f "${before_path}" ]] || : >"${before_path}"
  [[ -f "${after_path}" ]] || : >"${after_path}"

  while IFS=$'\t' read -r path_key state; do
    [[ -n "${path_key}" ]] || continue
    before_map["${path_key}"]="${state}"
  done <"${before_path}"

  while IFS=$'\t' read -r path_key state; do
    [[ -n "${path_key}" ]] || continue
    after_map["${path_key}"]="${state}"
  done <"${after_path}"

  for path_key in "${!before_map[@]}"; do
    if [[ -z "${after_map[${path_key}]+x}" ]]; then
      workcell_file_trace_emit \
        "event=delete" \
        "phase=${phase}" \
        "path=${path_key}" \
        "previous=${before_map[${path_key}]}"
    elif [[ "${before_map[${path_key}]}" != "${after_map[${path_key}]}" ]]; then
      workcell_file_trace_emit \
        "event=modify" \
        "phase=${phase}" \
        "path=${path_key}" \
        "previous=${before_map[${path_key}]}" \
        "current=${after_map[${path_key}]}"
    fi
  done

  for path_key in "${!after_map[@]}"; do
    if [[ -z "${before_map[${path_key}]+x}" ]]; then
      workcell_file_trace_emit \
        "event=create" \
        "phase=${phase}" \
        "path=${path_key}" \
        "current=${after_map[${path_key}]}"
    fi
  done
}

workcell_file_trace_log_path_state() {
  local event="$1"
  local path="$2"
  local detail="${3:-}"
  local kind="missing"
  local mode="-"
  local size="-"
  local mtime="-"
  local sha256="-"
  local target="-"

  workcell_file_trace_enabled || return 0
  workcell_file_trace_path_is_sensitive "${path}" && return 0

  if [[ -L "${path}" ]]; then
    kind="symlink"
    target="$(readlink "${path}" 2>/dev/null || true)"
  elif [[ -d "${path}" ]]; then
    kind="dir"
  elif [[ -f "${path}" ]]; then
    kind="file"
  elif [[ -e "${path}" ]]; then
    kind="other"
  fi

  if [[ "${kind}" != "missing" ]]; then
    mode="$(stat -c '%a' -- "${path}" 2>/dev/null || true)"
    size="$(stat -c '%s' -- "${path}" 2>/dev/null || true)"
    mtime="$(stat -c '%Y' -- "${path}" 2>/dev/null || true)"
  fi
  if [[ "${kind}" == "file" ]]; then
    sha256="$(sha256sum "${path}" 2>/dev/null | awk '{print $1}' || true)"
    [[ -n "${sha256}" ]] || sha256="-"
  fi

  workcell_file_trace_emit \
    "event=${event}" \
    "path=$(printf '%q' "${path}")" \
    "kind=${kind}" \
    "mode=${mode:-?}" \
    "size=${size:-?}" \
    "mtime=${mtime:-?}" \
    "sha256=${sha256}" \
    "target=$(printf '%q' "${target}")" \
    "${detail}"
}

workcell_file_trace_watch_session_root() {
  local root_path="$1"
  local state_path="$2"
  local next_state=""

  while :; do
    sleep "${WORKCELL_FILE_TRACE_INTERVAL_SEC}"
    next_state="$(mktemp /tmp/workcell-file-trace.snapshot.XXXXXX)"
    workcell_file_trace_collect_snapshot "${root_path}" "${next_state}"
    workcell_file_trace_diff_snapshots "watch" "${state_path}" "${next_state}"
    mv "${next_state}" "${state_path}"
  done
}

workcell_file_trace_start_watcher() {
  local root_path="$1"

  workcell_file_trace_enabled || return 0
  [[ -n "${WORKCELL_FILE_TRACE_WATCH_PID}" ]] && return 0

  WORKCELL_FILE_TRACE_WATCH_ROOT="${root_path}"
  WORKCELL_FILE_TRACE_WATCH_STATE_FILE="$(mktemp /tmp/workcell-file-trace.state.XXXXXX)"
  workcell_file_trace_collect_snapshot "${root_path}" "${WORKCELL_FILE_TRACE_WATCH_STATE_FILE}"
  workcell_file_trace_emit \
    "event=watch-start" \
    "root=$(printf '%q' "${root_path}")" \
    "interval_sec=${WORKCELL_FILE_TRACE_INTERVAL_SEC}"
  workcell_file_trace_watch_session_root "${root_path}" "${WORKCELL_FILE_TRACE_WATCH_STATE_FILE}" &
  WORKCELL_FILE_TRACE_WATCH_PID="$!"
}

workcell_file_trace_stop_watcher() {
  local final_state=""

  workcell_file_trace_enabled || return 0
  [[ -n "${WORKCELL_FILE_TRACE_WATCH_PID}" ]] || return 0

  kill "${WORKCELL_FILE_TRACE_WATCH_PID}" >/dev/null 2>&1 || true
  wait "${WORKCELL_FILE_TRACE_WATCH_PID}" >/dev/null 2>&1 || true
  final_state="$(mktemp /tmp/workcell-file-trace.final.XXXXXX)"
  workcell_file_trace_collect_snapshot "${WORKCELL_FILE_TRACE_WATCH_ROOT}" "${final_state}"
  workcell_file_trace_diff_snapshots "final" "${WORKCELL_FILE_TRACE_WATCH_STATE_FILE}" "${final_state}"
  mv "${final_state}" "${WORKCELL_FILE_TRACE_WATCH_STATE_FILE}"
  workcell_file_trace_emit \
    "event=watch-stop" \
    "root=$(printf '%q' "${WORKCELL_FILE_TRACE_WATCH_ROOT}")"
  rm -f "${WORKCELL_FILE_TRACE_WATCH_STATE_FILE}"
  WORKCELL_FILE_TRACE_WATCH_PID=""
  WORKCELL_FILE_TRACE_WATCH_ROOT=""
  WORKCELL_FILE_TRACE_WATCH_STATE_FILE=""
}

WORKCELL_WORKSPACE_IMPORT_ROOT="${WORKCELL_WORKSPACE_IMPORT_ROOT:-/opt/workcell/workspace-control-plane}"
WORKCELL_CODEX_RULES_MUTABILITY="${WORKCELL_CODEX_RULES_MUTABILITY:-readonly}"
WORKCELL_CONTROL_PLANE_MANIFEST="/usr/local/libexec/workcell/control-plane-manifest.json"

workcell_session_assurance() {
  workcell_runtime_state_value WORKCELL_SESSION_ASSURANCE || true
}

workcell_current_agent_autonomy() {
  workcell_runtime_state_value WORKCELL_AGENT_AUTONOMY || printf '%s\n' "${WORKCELL_AGENT_AUTONOMY:-yolo}"
}

workcell_assert_session_regular_writable_file() {
  local target_path="$1"
  local label="$2"

  if [[ ! -f "${target_path}" ]]; then
    workcell_die "Workcell failed to seed ${label}: missing file ${target_path}"
  fi
  if [[ -L "${target_path}" ]]; then
    workcell_die "Workcell failed to seed ${label}: expected a session-local copy, not a symlink: ${target_path}"
  fi
  if [[ ! -w "${target_path}" ]]; then
    workcell_die "Workcell failed to seed ${label}: file is not writable: ${target_path}"
  fi
}

workcell_codex_rules_mutability() {
  case "${WORKCELL_CODEX_RULES_MUTABILITY:-readonly}" in
    readonly | session)
      printf '%s\n' "${WORKCELL_CODEX_RULES_MUTABILITY:-readonly}"
      ;;
    *)
      workcell_die "Unsupported Workcell Codex rules mutability: ${WORKCELL_CODEX_RULES_MUTABILITY}"
      ;;
  esac
}

workcell_codex_rules_effective_reason() {
  local configured_mutability=""
  local autonomy=""
  local assurance=""

  configured_mutability="$(workcell_codex_rules_mutability)"
  autonomy="$(workcell_current_agent_autonomy)"
  assurance="$(workcell_session_assurance)"

  if [[ "${configured_mutability}" == "session" ]]; then
    printf 'operator-opt-in\n'
    return 0
  fi
  if [[ "${autonomy}" == "prompt" ]]; then
    printf 'prompt-autonomy\n'
    return 0
  fi
  if [[ "${assurance}" == "lower-assurance-package-mutation" ]]; then
    printf 'package-mutation\n'
    return 0
  fi

  printf 'managed-default\n'
}

workcell_current_effective_codex_rules_mutability() {
  workcell_effective_codex_rules_mutability \
    "$(workcell_codex_rules_mutability)" \
    "$(workcell_current_agent_autonomy)" \
    "$(workcell_session_assurance)"
}

# The launcher mounts the session bundle read-only here. Set in this file, not
# from the environment, so an agent cannot move it.
WORKCELL_SESSION_INJECTION_MANIFEST="/opt/workcell/host-injections/manifest.json"

workcell_manifest_active() {
  [[ -n "${WORKCELL_INJECTION_MANIFEST:-}" ]]
}

workcell_manifest_path() {
  printf '%s\n' "${WORKCELL_INJECTION_MANIFEST:-}"
}

workcell_manifest_root() {
  dirname "$(workcell_manifest_path)"
}

workcell_control_plane_manifest_path() {
  printf '%s\n' "${WORKCELL_CONTROL_PLANE_MANIFEST}"
}

workcell_ensure_control_plane_manifest() {
  if [[ ! -f "$(workcell_control_plane_manifest_path)" ]]; then
    workcell_die "Workcell control-plane manifest is missing: $(workcell_control_plane_manifest_path)"
  fi
}

workcell_control_plane_expected_sha() {
  local runtime_path="$1"

  workcell_ensure_control_plane_manifest
  jq -r --arg runtime_path "${runtime_path}" \
    '.runtime_artifacts[] | select(.runtime_path == $runtime_path) | .sha256' \
    "$(workcell_control_plane_manifest_path)" | head -n 1
}

workcell_verify_control_plane_parent_paths() {
  local runtime_path="$1"
  local current_path="/"
  local parent_path=""
  local component=""
  local -a path_components=()

  parent_path="$(dirname "${runtime_path}")"
  if [[ "${parent_path}" == "/" ]]; then
    return 0
  fi

  IFS='/' read -r -a path_components <<<"${parent_path#/}"
  for component in "${path_components[@]}"; do
    [[ -n "${component}" ]] || continue
    current_path="${current_path%/}/${component}"
    if [[ -L "${current_path}" ]]; then
      workcell_die "Workcell control-plane artifact parent must not be a symlink: ${current_path}"
    fi
  done
}

workcell_verify_control_plane_path() {
  local runtime_path="$1"
  local expected_sha=""
  local actual_sha=""

  expected_sha="$(workcell_control_plane_expected_sha "${runtime_path}")"
  if [[ -z "${expected_sha}" ]] || [[ "${expected_sha}" == "null" ]]; then
    workcell_die "Workcell control-plane manifest has no entry for ${runtime_path}"
  fi
  workcell_verify_control_plane_parent_paths "${runtime_path}"
  if [[ -L "${runtime_path}" ]]; then
    workcell_die "Workcell control-plane artifact must not be a symlink: ${runtime_path}"
  fi
  if [[ ! -f "${runtime_path}" ]]; then
    workcell_die "Workcell control-plane artifact is missing: ${runtime_path}"
  fi
  actual_sha="$(sha256sum "${runtime_path}" | awk '{print $1}')"
  if [[ "${actual_sha}" != "${expected_sha}" ]]; then
    workcell_die "Workcell control-plane manifest mismatch for ${runtime_path}: ${actual_sha} != ${expected_sha}"
  fi
}

workcell_verify_control_plane_prefix() {
  local runtime_prefix="$1"
  local runtime_path=""
  local matched=0

  workcell_ensure_control_plane_manifest
  while IFS= read -r runtime_path; do
    [[ -n "${runtime_path}" ]] || continue
    matched=1
    workcell_verify_control_plane_path "${runtime_path}"
  done < <(
    jq -r --arg runtime_prefix "${runtime_prefix}" \
      '.runtime_artifacts[] | select(.runtime_path | startswith($runtime_prefix)) | .runtime_path' \
      "$(workcell_control_plane_manifest_path)"
  )
  if [[ "${matched}" -eq 0 ]]; then
    workcell_die "Workcell control-plane manifest has no entries for prefix ${runtime_prefix}"
  fi
}

workcell_ensure_manifest() {
  if ! workcell_manifest_active; then
    return 1
  fi

  if [[ ! -f "$(workcell_manifest_path)" ]]; then
    workcell_die "Workcell injection manifest is missing: $(workcell_manifest_path)"
  fi
}

workcell_manifest_string() {
  local filter="$1"

  workcell_ensure_manifest || return 1
  jq -r "${filter}" "$(workcell_manifest_path)"
}

workcell_manifest_source_path() {
  local relative_path="$1"

  case "${relative_path}" in
    "" | /* | *".."*)
      workcell_die "Invalid Workcell injection source path: ${relative_path}"
      ;;
  esac

  printf '%s/%s\n' "$(workcell_manifest_root)" "${relative_path}"
}

# workcell_egress_ca_file_path prints the bundle file that the injection
# manifest lists under .metadata.<key>, and nothing when it lists none. The
# launcher writes the session CA (egress_ca_cert) and the CA bundle
# (egress_ca_bundle) into the bundle when the session brokers a credential. A
# listed file that is missing stops the launch, because the brokered provider
# cannot connect. The agent can set WORKCELL_INJECTION_MANIFEST for a provider
# it starts, so only the read-only bundle mount counts; any other path stops,
# or an agent-written manifest could name an agent-written trust root.
workcell_egress_ca_file_path() {
  local key="$1"
  local relative_path=""
  local ca_path=""

  workcell_manifest_active || return 0
  if [[ "$(workcell_manifest_path)" != "${WORKCELL_SESSION_INJECTION_MANIFEST}" ]]; then
    workcell_die "Workcell refused an injection manifest that is not the session bundle: $(workcell_manifest_path)"
  fi
  relative_path="$(workcell_manifest_string ".metadata.${key} // empty")" || return 1
  [[ -n "${relative_path}" ]] || return 0
  ca_path="$(workcell_manifest_source_path "${relative_path}")" || return 1
  if [[ -L "${ca_path}" ]] || [[ ! -f "${ca_path}" ]]; then
    workcell_die "Workcell expected the session CA file that the injection manifest lists: ${ca_path}"
  fi
  printf '%s\n' "${ca_path}"
}

# workcell_export_egress_ca_cert makes the provider trust the session CA, in
# addition to the system roots. Claude and Gemini read NODE_EXTRA_CA_CERTS,
# which adds to the system roots. Codex reads CODEX_CA_CERTIFICATE, so it names
# the CA bundle, which holds the system roots of the image and the session CA
# whether Codex adds the file to its roots or replaces them. SSL_CERT_FILE is
# not used: the exec guard refuses to start a provider from a wrapper that
# sets it (runtime/container/rust/src/lib.rs). Call it after
# sanitize_provider_env, which clears all three.
workcell_export_egress_ca_cert() {
  local ca_path=""
  local bundle_path=""

  ca_path="$(workcell_egress_ca_file_path egress_ca_cert)" || return 1
  [[ -n "${ca_path}" ]] || return 0
  bundle_path="$(workcell_egress_ca_file_path egress_ca_bundle)" || return 1
  [[ -n "${bundle_path}" ]] || workcell_die "Workcell expected the injection manifest to list the session CA bundle."
  export NODE_EXTRA_CA_CERTS="${ca_path}"
  export CODEX_CA_CERTIFICATE="${bundle_path}"
}

workcell_validate_direct_mount_path() {
  local mount_path="$1"
  case "${mount_path}" in
    /opt/workcell/host-inputs/*) ;;
    *)
      workcell_die "Workcell direct input mount path is outside the managed host-input root: ${mount_path}"
      ;;
  esac
}

workcell_manifest_direct_mount_path() {
  local filter="$1"
  local mount_path=""

  workcell_ensure_manifest || return 1
  mount_path="$(jq -r "${filter}" "$(workcell_manifest_path)")"
  [[ -n "${mount_path}" ]] || return 0
  workcell_validate_direct_mount_path "${mount_path}"
  printf '%s\n' "${mount_path}"
}

workcell_resolve_manifest_input_path() {
  local source_ref="$1"
  local mount_path="$2"

  if [[ -n "${mount_path}" ]]; then
    workcell_validate_direct_mount_path "${mount_path}"
    printf '%s\n' "${mount_path}"
    return 0
  fi

  workcell_manifest_source_path "${source_ref}"
}

workcell_copy_manifest_credential_file() {
  local key="$1"
  local target_path="$2"
  local source_path=""

  source_path="$(workcell_manifest_direct_mount_path ".credentials[\"${key}\"].mount_path // empty" || true)"
  [[ -n "${source_path}" ]] || return 1

  workcell_reset_session_target "${target_path}" "credential copy"
  if [[ ! -f "${source_path}" ]]; then
    workcell_die "Workcell expected mounted credential file for ${key}: ${source_path}"
  fi
  cp "${source_path}" "${target_path}"
  chmod 0600 "${target_path}"
  workcell_file_trace_log_path_state "copy-credential" "${target_path}" "key=${key}"$'\t'"source=$(printf '%q' "${source_path}")"
  return 0
}

workcell_manifest_copy_rows() {
  jq -r '
    .copies[]? |
    [
      (if (.source | type) == "object" then (.source.source // "") else .source end | if . == null then "null" else tostring end),
      (if (.source | type) == "object" then (.source.mount_path // "") else "" end | if . == null then "" else tostring end),
      (.target | if . == null then "null" else tostring end),
      (.kind | if . == null then "null" else tostring end),
      (.file_mode | if . == null then "null" else tostring end),
      (.dir_mode | if . == null then "null" else tostring end)
    ] | join("\u001f")
  ' "$(workcell_manifest_path)"
}

workcell_manifest_ssh_config_rows() {
  jq -r '
    (.ssh // {}) as $ssh
    | if ($ssh.config | type) == "object" then
        ["config", ($ssh.config.source // ""), ($ssh.config.mount_path // "")] | map(tostring) | join("\u001f")
      elif $ssh.config != null then
        ["config", $ssh.config, ""] | map(tostring) | join("\u001f")
      else empty end,
      if ($ssh.known_hosts | type) == "object" then
        ["known_hosts", ($ssh.known_hosts.source // ""), ($ssh.known_hosts.mount_path // "")] | map(tostring) | join("\u001f")
      elif $ssh.known_hosts != null then
        ["known_hosts", $ssh.known_hosts, ""] | map(tostring) | join("\u001f")
      else empty end
  ' "$(workcell_manifest_path)"
}

workcell_manifest_ssh_identity_rows() {
  jq -r '
    (.ssh.identities // [])[]? |
    ["identity", (.source // ""), (.mount_path // ""), (.target_name // "null")] | map(tostring) | join("\u001f")
  ' "$(workcell_manifest_path)"
}

workcell_trim_leading_whitespace() {
  local value="$1"

  printf '%s' "${value#"${value%%[![:space:]]*}"}"
}

workcell_trim_trailing_whitespace() {
  local value="$1"

  printf '%s' "${value%"${value##*[![:space:]]}"}"
}

# The host Go check runs before credentials cross into this container.
# No Go policy binary ships here. This immutable script rechecks copied bytes
# before provider launch. Fixed jq decodes values. The extracted Bash harness
# checks parity and redaction.
workcell_gemini_env_strip_comment() {
  local raw_value="$1"
  local value=""
  local character=""
  local quote=""
  local backslash="\\"
  local escaped=0
  local index=0

  while [[ "${index}" -lt "${#raw_value}" ]]; do
    character="${raw_value:${index}:1}"
    if [[ "${escaped}" == "1" ]]; then
      value+="${character}"
      escaped=0
    elif [[ "${character}" == "${backslash}" && "${quote}" == '"' ]]; then
      value+="${character}"
      escaped=1
    elif [[ "${character}" == "'" || "${character}" == '"' ]]; then
      if [[ -z "${quote}" ]]; then
        quote="${character}"
      elif [[ "${quote}" == "${character}" ]]; then
        quote=""
      fi
      value+="${character}"
    elif [[ "${character}" == "#" && -z "${quote}" ]]; then
      break
    else
      value+="${character}"
    fi
    index=$((index + 1))
  done

  value="$(workcell_trim_trailing_whitespace "$(workcell_trim_leading_whitespace "${value}")")"
  printf '%s\n' "${value}"
}

workcell_gemini_env_double_quote_escapes_are_safe() {
  local value="$1"
  local value_length="${#value}"
  local character=""
  local next_character=""
  local unicode_escape=""
  local index=1

  while [[ "${index}" -lt "$((value_length - 1))" ]]; do
    character="${value:${index}:1}"
    if [[ "${character}" == "\\" ]]; then
      index=$((index + 1))
      [[ "${index}" -lt "$((value_length - 1))" ]] || return 0
      next_character="${value:${index}:1}"
      case "${next_character}" in
        /)
          return 1
          ;;
        u)
          unicode_escape="${value:$((index + 1)):4}"
          case "${unicode_escape}" in
            0000 | [Dd][89A-Fa-f][0-9A-Fa-f][0-9A-Fa-f])
              return 1
              ;;
          esac
          index=$((index + 4))
          ;;
      esac
    fi
    index=$((index + 1))
  done

  return 0
}

workcell_gemini_env_assignment_value() {
  local env_path="$1"
  local line_number="$2"
  local raw_value="$3"
  local value=""
  local value_length=0

  value="$(workcell_gemini_env_strip_comment "${raw_value}")"
  [[ -n "${value}" ]] || {
    printf '\n'
    return 0
  }

  value_length="${#value}"
  case "${value:0:1}" in
    '"')
      if [[ "${value_length}" -lt "2" ]] || [[ "${value:${value_length}-1:1}" != '"' ]]; then
        workcell_die "Malformed Gemini auth env file ${env_path} at line ${line_number}. Use KEY=value assignments."
      fi
      # Use the common Go and JSON escape grammar. JSON accepts `\/`, but Go
      # rejects it. Reject other Go-only escapes rather than reinterpret them.
      # Bash command substitution removes NUL bytes. Reject them before jq
      # decodes one, or a selector such as tr\\u0000ue becomes true.
      # Reject JSON-only slash escapes and all surrogate escapes. The scanner
      # consumes backslash pairs, so valid literal backslash text stays valid.
      if ! workcell_gemini_env_double_quote_escapes_are_safe "${value}"; then
        workcell_die "Malformed Gemini auth env file ${env_path} at line ${line_number}. Use KEY=value assignments."
      fi
      # Reject jq's invalid-byte replacement before decoding. A literal U+FFFD
      # is deliberately stricter than the host parser. An escaped U+FFFD works.
      if ! value="$(printf '%s' "${value}" | jq -Rer 'select((explode | index(65533)) == null) | fromjson' 2>/dev/null)"; then
        workcell_die "Malformed Gemini auth env file ${env_path} at line ${line_number}. Use KEY=value assignments."
      fi
      ;;
    "'")
      if [[ "${value_length}" -lt "2" ]] || [[ "${value:${value_length}-1:1}" != "'" ]]; then
        workcell_die "Malformed Gemini auth env file ${env_path} at line ${line_number}. Use KEY=value assignments."
      fi
      value="${value:1:$((value_length - 2))}"
      ;;
    *)
      if [[ "${value:${value_length}-1:1}" == "'" || "${value:${value_length}-1:1}" == '"' ]]; then
        workcell_die "Malformed Gemini auth env file ${env_path} at line ${line_number}. Use KEY=value assignments."
      fi
      ;;
  esac

  printf '%s\n' "${value}"
}

workcell_gemini_env_value_is_blank() {
  local value="$1"

  # Keep this set equal to Go strings.TrimSpace: ASCII whitespace, U+0085,
  # U+00A0, U+1680, U+2000 through U+200A, U+2028, U+2029, U+202F, U+205F,
  # and U+3000.
  printf '%s' "${value}" | jq -Rse '
    explode | all(
      . == 9 or . == 10 or . == 11 or . == 12 or . == 13 or . == 32 or
      . == 133 or . == 160 or . == 5760 or
      (. >= 8192 and . <= 8202) or
      . == 8232 or . == 8233 or . == 8239 or . == 8287 or . == 12288
    )
  ' >/dev/null
}

workcell_env_file_assignment_value() {
  local env_path="$1"
  local expected_key="$2"
  local line=""
  local parsed_key=""
  local value=""
  local line_number=0

  [[ -f "${env_path}" ]] || return 1

  # shellcheck disable=SC2094 # The loop never writes the input file.
  while IFS= read -r line || [[ -n "${line}" ]]; do
    line_number=$((line_number + 1))
    line="${line%$'\r'}"
    line="$(workcell_trim_leading_whitespace "${line}")"
    [[ -n "${line}" ]] || continue
    [[ "${line}" == \#* ]] && continue

    if [[ "${line}" == "export "* ]]; then
      line="${line#export}"
      line="$(workcell_trim_leading_whitespace "${line}")"
    fi

    if [[ "${line}" =~ ^([A-Za-z_][A-Za-z0-9_]*)[[:space:]]*=[[:space:]]*(.*)$ ]]; then
      parsed_key="${BASH_REMATCH[1]}"
      value="${BASH_REMATCH[2]}"
      [[ "${parsed_key}" == "${expected_key}" ]] || continue

      # shellcheck disable=SC2094 # The helper reads arguments and writes only stdout.
      value="$(workcell_gemini_env_assignment_value "${env_path}" "${line_number}" "${value}")" || return 1

      printf '%s\n' "${value}"
      return 0
    fi
  done <"${env_path}"

  return 1
}

workcell_env_file_has_assignment_key() {
  local env_path="$1"
  local expected_key="$2"
  local line=""
  local parsed_key=""

  [[ -f "${env_path}" ]] || return 1

  while IFS= read -r line || [[ -n "${line}" ]]; do
    line="${line%$'\r'}"
    line="$(workcell_trim_leading_whitespace "${line}")"
    [[ -n "${line}" ]] || continue
    [[ "${line}" == \#* ]] && continue

    if [[ "${line}" == "export "* ]]; then
      line="${line#export}"
      line="$(workcell_trim_leading_whitespace "${line}")"
    fi

    if [[ "${line}" =~ ^([A-Za-z_][A-Za-z0-9_]*)[[:space:]]*= ]]; then
      parsed_key="${BASH_REMATCH[1]}"
      [[ "${parsed_key}" == "${expected_key}" ]] || continue
      return 0
    fi
  done <"${env_path}"

  return 1
}

workcell_env_file_boolean_value() {
  local env_path="$1"
  local expected_key="$2"
  local value=""

  workcell_env_file_has_assignment_key "${env_path}" "${expected_key}" || return 1
  value="$(workcell_env_file_assignment_value "${env_path}" "${expected_key}")" || return 1
  value="$(printf '%s' "${value}" | tr '[:upper:]' '[:lower:]')"

  case "${value}" in
    true | false)
      printf '%s\n' "${value}"
      return 0
      ;;
    *)
      workcell_die "Invalid boolean in Gemini auth env file ${env_path} for ${expected_key}. Use true or false."
      ;;
  esac
}

workcell_gemini_env_has_project_config() {
  local env_path="$1"
  local env_value=""

  env_value="$(workcell_env_file_assignment_value "${env_path}" "GOOGLE_CLOUD_PROJECT" || true)"
  [[ -n "${env_value}" ]] && return 0
  env_value="$(workcell_env_file_assignment_value "${env_path}" "GOOGLE_CLOUD_PROJECT_ID" || true)"
  [[ -n "${env_value}" ]]
}

workcell_gemini_env_has_location_config() {
  local env_path="$1"
  local env_value=""

  env_value="$(workcell_env_file_assignment_value "${env_path}" "GOOGLE_CLOUD_LOCATION" || true)"
  [[ -n "${env_value}" ]] && return 0
  env_value="$(workcell_env_file_assignment_value "${env_path}" "GOOGLE_CLOUD_REGION" || true)"
  [[ -n "${env_value}" ]] && return 0
  env_value="$(workcell_env_file_assignment_value "${env_path}" "CLOUD_ML_REGION" || true)"
  [[ -n "${env_value}" ]] && return 0
  env_value="$(workcell_env_file_assignment_value "${env_path}" "VERTEX_LOCATION" || true)"
  [[ -n "${env_value}" ]] && return 0
  env_value="$(workcell_env_file_assignment_value "${env_path}" "VERTEX_AI_LOCATION" || true)"
  [[ -n "${env_value}" ]]
}

workcell_gemini_env_key_is_supported() {
  case "$1" in
    GEMINI_API_KEY | GOOGLE_API_KEY | GOOGLE_GENAI_USE_GCA | GOOGLE_GENAI_USE_VERTEXAI | GOOGLE_CLOUD_PROJECT | GOOGLE_CLOUD_PROJECT_ID | GOOGLE_CLOUD_LOCATION | GOOGLE_CLOUD_REGION | CLOUD_ML_REGION | VERTEX_LOCATION | VERTEX_AI_LOCATION)
      return 0
      ;;
    *)
      return 1
      ;;
  esac
}

workcell_validate_gemini_env_file_syntax() {
  local env_path="$1"
  local line=""
  local parsed_key=""
  local value=""
  local line_number=0
  # Keep duplicate-key tracking compatible with host-side Bash 3.2 invariant runs.
  local seen_keys=$'\n'

  [[ -f "${env_path}" ]] || return 0

  # Bash read drops NUL bytes. Reject them before it processes the file.
  if ! jq -n -e --rawfile env_file "${env_path}" '$env_file | explode | index(0) == null' >/dev/null 2>&1; then
    workcell_die "Malformed Gemini auth env file ${env_path}. Use KEY=value assignments."
  fi

  # shellcheck disable=SC2094 # The loop never writes the input file.
  while IFS= read -r line || [[ -n "${line}" ]]; do
    line_number=$((line_number + 1))
    line="${line%$'\r'}"
    line="$(workcell_trim_leading_whitespace "${line}")"
    [[ -n "${line}" ]] || continue
    [[ "${line}" == \#* ]] && continue

    if [[ "${line}" == "export "* ]]; then
      line="${line#export}"
      line="$(workcell_trim_leading_whitespace "${line}")"
    fi

    if ! [[ "${line}" =~ ^([A-Za-z_][A-Za-z0-9_]*)[[:space:]]*=[[:space:]]*(.*)$ ]]; then
      workcell_die "Malformed Gemini auth env file ${env_path} at line ${line_number}. Use KEY=value assignments."
    fi

    parsed_key="${BASH_REMATCH[1]}"
    value="${BASH_REMATCH[2]}"
    if ! workcell_gemini_env_key_is_supported "${parsed_key}"; then
      workcell_die "Unsupported key in Gemini auth env file ${env_path} at line ${line_number}."
    fi

    case "${seen_keys}" in
      *$'\n'"${parsed_key}"$'\n'*)
        workcell_die "Gemini auth env file ${env_path} configures ${parsed_key} more than once at line ${line_number}."
        ;;
    esac
    seen_keys+="${parsed_key}"$'\n'

    # shellcheck disable=SC2094 # The helper reads arguments and writes only stdout.
    value="$(workcell_gemini_env_assignment_value "${env_path}" "${line_number}" "${value}")" || return 1

    case "${parsed_key}" in
      GEMINI_API_KEY | GOOGLE_API_KEY | GOOGLE_CLOUD_PROJECT | GOOGLE_CLOUD_PROJECT_ID | GOOGLE_CLOUD_LOCATION | GOOGLE_CLOUD_REGION | CLOUD_ML_REGION | VERTEX_LOCATION | VERTEX_AI_LOCATION)
        if workcell_gemini_env_value_is_blank "${value}"; then
          workcell_die "Gemini auth env file ${env_path} sets ${parsed_key} but leaves it empty."
        fi
        ;;
    esac
  done <"${env_path}"
}

workcell_validate_gemini_env_auth_config() {
  local env_path="$1"
  local gca_value=""
  local vertex_value=""
  local gemini_api_key=""
  local google_api_key=""
  local has_project=0
  local has_location=0

  [[ -f "${env_path}" ]] || return 0

  workcell_validate_gemini_env_file_syntax "${env_path}" || return 1
  if workcell_env_file_has_assignment_key "${env_path}" "GOOGLE_GENAI_USE_GCA"; then
    gca_value="$(workcell_env_file_boolean_value "${env_path}" "GOOGLE_GENAI_USE_GCA")" || return 1
  fi
  if workcell_env_file_has_assignment_key "${env_path}" "GOOGLE_GENAI_USE_VERTEXAI"; then
    vertex_value="$(workcell_env_file_boolean_value "${env_path}" "GOOGLE_GENAI_USE_VERTEXAI")" || return 1
  fi
  if workcell_env_file_has_assignment_key "${env_path}" "GEMINI_API_KEY"; then
    gemini_api_key="$(workcell_env_file_assignment_value "${env_path}" "GEMINI_API_KEY")" || return 1
  fi
  if workcell_env_file_has_assignment_key "${env_path}" "GOOGLE_API_KEY"; then
    google_api_key="$(workcell_env_file_assignment_value "${env_path}" "GOOGLE_API_KEY")" || return 1
  fi

  if [[ "${gca_value}" == "true" ]] && [[ "${vertex_value}" == "true" ]]; then
    workcell_die "Gemini auth env file ${env_path} enables both GOOGLE_GENAI_USE_GCA and GOOGLE_GENAI_USE_VERTEXAI. Choose exactly one auth selector."
  fi

  if workcell_gemini_env_has_project_config "${env_path}"; then
    has_project=1
  fi
  if workcell_gemini_env_has_location_config "${env_path}"; then
    has_location=1
  fi

  if [[ "${has_location}" == "1" ]] && [[ "${has_project}" != "1" ]]; then
    workcell_die "Gemini auth env file ${env_path} sets a Google Cloud location without a project."
  fi

  if [[ "${vertex_value}" == "true" ]]; then
    if [[ -n "${google_api_key}" ]] || { [[ "${has_project}" == "1" ]] && [[ "${has_location}" == "1" ]]; }; then
      return 0
    fi
    workcell_die "Gemini auth env file ${env_path} enables GOOGLE_GENAI_USE_VERTEXAI=true without either GOOGLE_API_KEY or both GOOGLE_CLOUD_PROJECT and GOOGLE_CLOUD_LOCATION."
  fi

  if [[ -n "${google_api_key}" ]]; then
    workcell_die "Gemini auth env file ${env_path} sets GOOGLE_API_KEY without GOOGLE_GENAI_USE_VERTEXAI=true."
  fi

  if [[ "${gca_value}" == "true" ]] || [[ -n "${gemini_api_key}" ]]; then
    return 0
  fi

  workcell_die "Gemini auth env file ${env_path} does not configure a supported Gemini auth mode. Use GEMINI_API_KEY, GOOGLE_GENAI_USE_GCA=true, or GOOGLE_GENAI_USE_VERTEXAI=true with GOOGLE_API_KEY or both GOOGLE_CLOUD_PROJECT and GOOGLE_CLOUD_LOCATION."
}

workcell_validate_json_object_file() {
  local json_path="$1"
  local label="$2"

  [[ -f "${json_path}" ]] || return 0

  if ! jq -e 'type == "object"' "${json_path}" >/dev/null 2>&1; then
    workcell_die "${label} must contain a JSON object: ${json_path}"
  fi
}

workcell_validate_gemini_oauth_config() {
  local oauth_path="$1"

  workcell_validate_json_object_file "${oauth_path}" "Gemini OAuth config"
}

workcell_validate_gcloud_adc_config() {
  local adc_path="$1"

  [[ -f "${adc_path}" ]] || return 0

  if ! jq -e 'type == "object" and (.type | type == "string") and (.type | length > 0)' "${adc_path}" >/dev/null 2>&1; then
    workcell_die "Google ADC config must contain a JSON object with a non-empty string type: ${adc_path}"
  fi
}

workcell_validate_gemini_projects_config() {
  local projects_path="$1"

  [[ -f "${projects_path}" ]] || return 0

  if ! jq -e 'type == "object" and (.projects | type == "object")' "${projects_path}" >/dev/null 2>&1; then
    workcell_die "Gemini projects config must contain a JSON object with an object-valued projects field: ${projects_path}"
  fi
}

workcell_render_gemini_trusted_folders() {
  local target_path="$1"
  local workspace_root="$2"
  local target_dir=""
  local target_name=""
  local rendered_path=""

  target_dir="$(dirname "${target_path}")"
  target_name="$(basename "${target_path}")"
  rendered_path="$(mktemp "${target_dir}/${target_name}.tmp.XXXXXX")"

  jq -n --arg workspace_root "${workspace_root}" \
    '{($workspace_root): "TRUST_FOLDER"}' >"${rendered_path}" || {
    rm -f "${rendered_path}"
    return 1
  }
  mv "${rendered_path}" "${target_path}"

  return 0
}

workcell_env_file_value_is_true() {
  local env_path="$1"
  local expected_key="$2"
  local value=""

  workcell_env_file_has_assignment_key "${env_path}" "${expected_key}" || return 1
  value="$(workcell_env_file_boolean_value "${env_path}" "${expected_key}")" || return 1
  [[ "${value}" == "true" ]]
}

workcell_gemini_selected_auth_type_from_env_file() {
  local env_path="$1"
  local env_value=""

  [[ -f "${env_path}" ]] || return 1

  workcell_validate_gemini_env_auth_config "${env_path}" || return 1

  if workcell_env_file_value_is_true "${env_path}" "GOOGLE_GENAI_USE_GCA"; then
    printf 'oauth-personal\n'
    return 0
  fi
  if workcell_env_file_value_is_true "${env_path}" "GOOGLE_GENAI_USE_VERTEXAI"; then
    printf 'vertex-ai\n'
    return 0
  fi
  if workcell_env_file_has_assignment_key "${env_path}" "GEMINI_API_KEY"; then
    env_value="$(workcell_env_file_assignment_value "${env_path}" "GEMINI_API_KEY")" || return 1
  fi
  if [[ -n "${env_value}" ]]; then
    printf 'gemini-api-key\n'
    return 0
  fi

  return 1
}

workcell_gemini_selected_auth_type() {
  local env_path="$1"
  local oauth_path="$2"
  local selected_auth_type=""

  if [[ -f "${env_path}" ]]; then
    selected_auth_type="$(workcell_gemini_selected_auth_type_from_env_file "${env_path}")" || return 1
  fi
  if [[ -z "${selected_auth_type}" ]] && [[ -f "${oauth_path}" ]]; then
    selected_auth_type="oauth-personal"
  fi
  [[ -n "${selected_auth_type}" ]] || return 1
  printf '%s\n' "${selected_auth_type}"
}

workcell_set_gemini_selected_auth_type() {
  local settings_path="$1"
  local selected_auth_type="$2"
  local settings_dir=""
  local settings_name=""
  local rendered_path=""

  [[ -n "${selected_auth_type}" ]] || return 0
  settings_dir="$(dirname "${settings_path}")"
  settings_name="$(basename "${settings_path}")"
  rendered_path="$(mktemp "${settings_dir}/${settings_name}.tmp.XXXXXX")"
  jq --arg selected_auth_type "${selected_auth_type}" \
    '.security.auth.selectedType = $selected_auth_type' \
    "${settings_path}" >"${rendered_path}" || {
    rm -f "${rendered_path}"
    return 1
  }
  mv "${rendered_path}" "${settings_path}"
  chmod 0600 "${settings_path}"
}

workcell_set_gemini_folder_trust_enabled() {
  local settings_path="$1"
  local enabled="$2"
  local settings_dir=""
  local settings_name=""
  local rendered_path=""

  settings_dir="$(dirname "${settings_path}")"
  settings_name="$(basename "${settings_path}")"
  rendered_path="$(mktemp "${settings_dir}/${settings_name}.tmp.XXXXXX")"
  jq --argjson enabled "${enabled}" \
    '.security.folderTrust.enabled = $enabled' \
    "${settings_path}" >"${rendered_path}" || {
    rm -f "${rendered_path}"
    return 1
  }
  mv "${rendered_path}" "${settings_path}"
  chmod 0600 "${settings_path}"
}

workcell_set_gemini_tool_sandbox() {
  local settings_path="$1"
  local enabled="$2"
  local settings_dir=""
  local settings_name=""
  local rendered_path=""

  settings_dir="$(dirname "${settings_path}")"
  settings_name="$(basename "${settings_path}")"
  rendered_path="$(mktemp "${settings_dir}/${settings_name}.tmp.XXXXXX")"
  jq --argjson enabled "${enabled}" \
    '.tools.sandbox = $enabled' \
    "${settings_path}" >"${rendered_path}" || {
    rm -f "${rendered_path}"
    return 1
  }
  mv "${rendered_path}" "${settings_path}"
  chmod 0600 "${settings_path}"
}

workcell_workspace_import_path() {
  local relative_path="$1"
  local import_path="${WORKCELL_WORKSPACE_IMPORT_ROOT}/${relative_path}"

  [[ -f "${import_path}" ]] || return 1
  printf '%s\n' "${import_path}"
}

workcell_render_claude_settings() {
  local baseline_path="${ADAPTER_ROOT}/claude/.claude/settings.json"
  local target_path="${HOME}/.claude/settings.json"
  local api_key_source=""
  local helper_dir=""
  local helper_script=""

  api_key_source="$(workcell_manifest_direct_mount_path '.credentials["claude_api_key"].mount_path // empty' || true)"
  if [[ -z "${api_key_source}" ]]; then
    workcell_link_control_plane_path "${baseline_path}" "${target_path}"
    return 0
  fi

  helper_dir="${HOME}/.claude/workcell"
  helper_script="${helper_dir}/api-key-helper.sh"

  workcell_prepare_session_directory "${helper_dir}" "Claude helper directory"
  if [[ ! -f "${api_key_source}" ]]; then
    workcell_die "Workcell expected mounted credential file for claude_api_key: ${api_key_source}"
  fi
  workcell_reset_session_target "${helper_script}" "Claude helper script"
  printf '#!/bin/sh\nset -eu\ncat %s\n' "${api_key_source@Q}" >"${helper_script}"
  chmod 0700 "${helper_script}"
  workcell_file_trace_log_path_state "render-claude-helper" "${helper_script}" "source=$(printf '%q' "${api_key_source}")"
  workcell_reset_session_target "${target_path}" "Claude settings"
  jq --arg helper "${helper_script}" '.apiKeyHelper = $helper' "${baseline_path}" >"${target_path}"
  chmod 0600 "${target_path}"
  workcell_file_trace_log_path_state "render-claude-settings" "${target_path}" "baseline=$(printf '%q' "${baseline_path}")"
}

workcell_target_is_allowed() {
  local target_path="$1"

  case "${target_path}" in
    *"/../"* | *"/.." | *"/./"* | *"/.")
      return 1
      ;;
  esac

  case "${target_path}" in
    /state/agent-home | /state/agent-home/* | /state/injected | /state/injected/*) ;;
    *)
      return 1
      ;;
  esac

  case "${target_path}" in
    /state/agent-home/.codex | \
      /state/agent-home/.codex/* | \
      /state/agent-home/.claude | \
      /state/agent-home/.claude/* | \
      /state/agent-home/.copilot | \
      /state/agent-home/.copilot/* | \
      /state/agent-home/.cache/github-copilot | \
      /state/agent-home/.cache/github-copilot/* | \
      /state/agent-home/.config/github-copilot | \
      /state/agent-home/.config/github-copilot/* | \
      /state/agent-home/.config/claude-code | \
      /state/agent-home/.config/claude-code/* | \
      /state/agent-home/.gemini | \
      /state/agent-home/.gemini/* | \
      /state/agent-home/.config/gcloud | \
      /state/agent-home/.config/gcloud/* | \
      /state/agent-home/.config/gh | \
      /state/agent-home/.config/gh/* | \
      /state/agent-home/.claude.json | \
      /state/agent-home/.mcp.json | \
      /state/agent-home/.ssh | \
      /state/agent-home/.ssh/*)
      return 1
      ;;
  esac

  return 0
}

workcell_copy_manifest_entry() {
  local source_path="$1"
  local target_path="$2"
  local kind="$3"
  local file_mode="$4"
  local dir_mode="$5"

  if ! workcell_target_is_allowed "${target_path}"; then
    workcell_die "Workcell injection target is not allowed: ${target_path}"
  fi

  case "${kind}" in
    file)
      workcell_reset_session_target "${target_path}" "injected copy"
      workcell_assert_no_symlink_path_components "${target_path}" "injected copy" 0
      cp "${source_path}" "${target_path}"
      chmod "${file_mode}" "${target_path}"
      workcell_file_trace_log_path_state "copy-injected-file" "${target_path}" "source=$(printf '%q' "${source_path}")"
      ;;
    dir)
      workcell_reset_session_target "${target_path}" "injected copy"
      workcell_assert_no_symlink_path_components "${target_path}" "injected copy" 0
      mkdir -p "${target_path}"
      cp -R "${source_path}/." "${target_path}"
      find "${target_path}" -type d -exec chmod "${dir_mode}" {} +
      find "${target_path}" -type f -exec chmod "${file_mode}" {} +
      chmod "${dir_mode}" "${target_path}"
      workcell_file_trace_log_path_state "copy-injected-dir" "${target_path}" "source=$(printf '%q' "${source_path}")"
      ;;
    *)
      workcell_die "Unsupported Workcell injection kind: ${kind}"
      ;;
  esac
}

workcell_render_provider_doc() {
  local baseline_path="$1"
  local target_path="$2"
  local provider_key="$3"
  local common_rel=""
  local provider_rel=""
  local workspace_common_doc=""
  local workspace_provider_doc=""

  if workcell_manifest_active; then
    common_rel="$(workcell_manifest_string '.documents.common // empty')"
    provider_rel="$(workcell_manifest_string ".documents.${provider_key} // empty")"
  fi

  case "${provider_key}" in
    codex)
      workspace_common_doc="$(workcell_workspace_import_path 'AGENTS.md' || true)"
      ;;
    claude)
      workspace_common_doc="$(workcell_workspace_import_path 'AGENTS.md' || true)"
      workspace_provider_doc="$(workcell_workspace_import_path 'CLAUDE.md' || true)"
      ;;
    gemini)
      workspace_common_doc="$(workcell_workspace_import_path 'AGENTS.md' || true)"
      workspace_provider_doc="$(workcell_workspace_import_path 'GEMINI.md' || true)"
      ;;
  esac

  if [[ -z "${workspace_common_doc}" ]] && [[ -z "${workspace_provider_doc}" ]] &&
    [[ -z "${common_rel}" ]] && [[ -z "${provider_rel}" ]]; then
    workcell_link_control_plane_path "${baseline_path}" "${target_path}"
    return 0
  fi

  workcell_reset_session_target "${target_path}" "provider document"
  {
    cat "${baseline_path}"
    if [[ -n "${workspace_common_doc}" ]]; then
      printf '\n\n<!-- Workcell imported workspace %s -->\n\n' "$(basename "${workspace_common_doc}")"
      cat "${workspace_common_doc}"
    fi
    if [[ -n "${workspace_provider_doc}" ]]; then
      printf '\n\n<!-- Workcell imported workspace %s -->\n\n' "$(basename "${workspace_provider_doc}")"
      cat "${workspace_provider_doc}"
    fi
    if [[ -n "${common_rel}" ]]; then
      printf '\n\n<!-- Workcell injected common instructions -->\n\n'
      cat "$(workcell_manifest_source_path "${common_rel}")"
    fi
    if [[ -n "${provider_rel}" ]]; then
      printf '\n\n<!-- Workcell injected %s instructions -->\n\n' "${provider_key}"
      cat "$(workcell_manifest_source_path "${provider_rel}")"
    fi
  } >"${target_path}"
  chmod 0444 "${target_path}"
  workcell_file_trace_log_path_state "render-provider-doc" "${target_path}" "provider=${provider_key}"$'\t'"baseline=$(printf '%q' "${baseline_path}")"
}

workcell_seed_codex_rules() {
  local baseline_rules="${ADAPTER_ROOT}/codex/.codex/rules"
  local rules_target="${CODEX_HOME}/rules"
  local default_rules_target="${rules_target}/default.rules"
  local rules_mutability=""

  rules_mutability="$(workcell_current_effective_codex_rules_mutability)"
  case "${rules_mutability}" in
    readonly)
      workcell_link_control_plane_path "${baseline_rules}" "${rules_target}"
      ;;
    session)
      if [[ ! -d "${rules_target}" ]] || [[ -L "${rules_target}" ]] || [[ ! -f "${default_rules_target}" ]]; then
        workcell_copy_control_plane_tree "${baseline_rules}" "${rules_target}" 0600 0700
      fi
      workcell_assert_session_regular_writable_file "${default_rules_target}" "Codex execpolicy session rules"
      ;;
  esac
}

workcell_apply_manifest_copies() {
  local source_rel=""
  local mount_path=""
  local target_path=""
  local kind=""
  local file_mode=""
  local dir_mode=""

  workcell_ensure_manifest || return 0
  mkdir -p /state/injected
  chmod 0755 /state/injected 2>/dev/null || true

  while IFS=$'\x1f' read -r source_rel mount_path target_path kind file_mode dir_mode; do
    [[ -n "${source_rel}${mount_path}" ]] || continue
    workcell_copy_manifest_entry \
      "$(workcell_resolve_manifest_input_path "${source_rel}" "${mount_path}")" \
      "${target_path}" \
      "${kind}" \
      "${file_mode}" \
      "${dir_mode}"
  done < <(workcell_manifest_copy_rows)
}

workcell_apply_manifest_ssh() {
  local config_source=""
  local config_mount_path=""
  local known_hosts_source=""
  local known_hosts_mount_path=""
  local row_type=""
  local row_source=""
  local row_mount_path=""
  local row_target_name=""
  local -a identity_rows=()

  workcell_ensure_manifest || return 0
  while IFS=$'\x1f' read -r row_type row_source row_mount_path row_target_name; do
    case "${row_type}" in
      config)
        config_source="${row_source}"
        config_mount_path="${row_mount_path}"
        ;;
      known_hosts)
        known_hosts_source="${row_source}"
        known_hosts_mount_path="${row_mount_path}"
        ;;
    esac
  done < <(workcell_manifest_ssh_config_rows)

  while IFS=$'\x1f' read -r row_type row_source row_mount_path row_target_name; do
    [[ "${row_type}" == "identity" ]] || continue
    identity_rows+=("${row_source}"$'\x1f'"${row_mount_path}"$'\x1f'"${row_target_name}")
  done < <(workcell_manifest_ssh_identity_rows)

  if [[ -z "${config_source}" ]] && [[ -z "${known_hosts_source}" ]] &&
    [[ "${#identity_rows[@]}" -eq 0 ]]; then
    return 0
  fi

  workcell_prepare_session_directory "${HOME}/.ssh" "SSH home"
  chmod 0700 "${HOME}/.ssh"

  if [[ -n "${config_source}${config_mount_path}" ]]; then
    workcell_reset_session_target "${HOME}/.ssh/config" "SSH config"
    cp "$(workcell_resolve_manifest_input_path "${config_source}" "${config_mount_path}")" "${HOME}/.ssh/config"
    chmod 0600 "${HOME}/.ssh/config"
  fi

  if [[ -n "${known_hosts_source}${known_hosts_mount_path}" ]]; then
    workcell_reset_session_target "${HOME}/.ssh/known_hosts" "known_hosts"
    cp "$(workcell_resolve_manifest_input_path "${known_hosts_source}" "${known_hosts_mount_path}")" "${HOME}/.ssh/known_hosts"
    chmod 0600 "${HOME}/.ssh/known_hosts"
  fi

  while IFS=$'\x1f' read -r row_source row_mount_path row_target_name; do
    [[ -n "${row_source}${row_mount_path}" ]] || continue
    case "${row_target_name}" in
      "" | "." | ".." | */* | *\\*)
        workcell_die "Workcell SSH identity target name is not allowed: ${row_target_name}"
        ;;
    esac
    workcell_reset_session_target "${HOME}/.ssh/${row_target_name}" "SSH identity"
    cp "$(workcell_resolve_manifest_input_path "${row_source}" "${row_mount_path}")" "${HOME}/.ssh/${row_target_name}"
    chmod 0600 "${HOME}/.ssh/${row_target_name}"
  done < <(
    printf '%s\n' "${identity_rows[@]}"
  )
}

seed_codex_home() {
  workcell_verify_control_plane_prefix "${ADAPTER_ROOT}/codex/"
  workcell_verify_control_plane_path "/etc/codex/requirements.toml"
  workcell_prepare_session_directory "${CODEX_HOME}" "Codex home"
  workcell_prepare_session_directory "${CODEX_HOME}/mcp" "Codex MCP directory"
  workcell_render_provider_doc "${ADAPTER_ROOT}/codex/.codex/AGENTS.md" "${CODEX_HOME}/AGENTS.md" codex
  workcell_copy_control_plane_file "${ADAPTER_ROOT}/codex/.codex/config.toml" "${CODEX_HOME}/config.toml" 0600
  workcell_assert_session_regular_writable_file "${CODEX_HOME}/config.toml" "Codex config"
  local codex_profile=""
  for codex_profile in strict development build breakglass; do
    workcell_copy_control_plane_file \
      "${ADAPTER_ROOT}/codex/.codex/${codex_profile}.config.toml" \
      "${CODEX_HOME}/${codex_profile}.config.toml" 0600
    workcell_assert_session_regular_writable_file \
      "${CODEX_HOME}/${codex_profile}.config.toml" "Codex ${codex_profile} profile"
  done
  workcell_link_control_plane_path "${ADAPTER_ROOT}/codex/managed_config.toml" "${CODEX_HOME}/managed_config.toml"
  workcell_link_control_plane_path "${ADAPTER_ROOT}/codex/requirements.toml" "${CODEX_HOME}/requirements.toml"
  workcell_link_control_plane_path "${ADAPTER_ROOT}/codex/.codex/agents" "${CODEX_HOME}/agents"
  workcell_seed_codex_rules
  workcell_link_control_plane_path "${ADAPTER_ROOT}/codex/mcp/config.toml" "${CODEX_HOME}/mcp/config.toml"
  workcell_copy_manifest_credential_file codex_auth "${CODEX_HOME}/auth.json" || true
}

seed_claude_home() {
  workcell_verify_control_plane_prefix "${ADAPTER_ROOT}/claude/"
  workcell_verify_control_plane_path "/etc/claude-code/managed-settings.json"
  workcell_prepare_session_directory "${HOME}/.claude" "Claude home"
  workcell_render_claude_settings
  workcell_render_provider_doc "${ADAPTER_ROOT}/claude/CLAUDE.md" "${HOME}/.claude/CLAUDE.md" claude
  workcell_prepare_session_directory "${HOME}/.config/claude-code" "Claude auth directory"
  workcell_copy_manifest_credential_file claude_auth "${HOME}/.claude/.claude.json" || true
  workcell_copy_manifest_credential_file claude_auth "${HOME}/.claude.json" || true
  workcell_copy_manifest_credential_file claude_auth "${HOME}/.config/claude-code/auth.json" || true
  workcell_copy_manifest_credential_file claude_auth "${HOME}/.claude/.credentials.json" || true
  if ! workcell_copy_manifest_credential_file claude_mcp "${HOME}/.mcp.json"; then
    workcell_link_control_plane_path "${ADAPTER_ROOT}/claude/mcp-template.json" "${HOME}/.mcp.json"
  fi
}

seed_copilot_home() {
  workcell_verify_control_plane_prefix "${ADAPTER_ROOT}/copilot/"
  workcell_prepare_session_directory "${COPILOT_HOME}" "Copilot home"
  workcell_prepare_session_directory "${COPILOT_HOME}/logs" "Copilot logs directory"
  workcell_prepare_session_directory "${COPILOT_CACHE_HOME}" "Copilot cache directory"
  workcell_prepare_session_directory "${HOME}/.config/github-copilot" "Copilot config directory"
}

seed_gemini_home() {
  local workspace_root="${WORKSPACE:-/workspace}"
  local selected_auth_type=""

  workcell_verify_control_plane_prefix "${ADAPTER_ROOT}/gemini/"
  workcell_verify_control_plane_path "/etc/gemini-cli/settings.json"
  workcell_verify_control_plane_path "/etc/gemini-cli/policies/workcell.toml"
  workcell_prepare_session_directory "${HOME}/.gemini" "Gemini home"
  workcell_reset_session_target "${HOME}/.gemini/settings.json" "Gemini settings"
  cp "${ADAPTER_ROOT}/gemini/.gemini/settings.json" "${HOME}/.gemini/settings.json"
  chmod 0600 "${HOME}/.gemini/settings.json"
  # Keep Gemini's nested sandbox explicitly off until Workcell validates a
  # stronger managed posture for it inside the existing runtime boundary.
  workcell_set_gemini_tool_sandbox "${HOME}/.gemini/settings.json" false
  if [[ "${WORKCELL_MODE:-strict}" == "breakglass" ]]; then
    workcell_set_gemini_folder_trust_enabled "${HOME}/.gemini/settings.json" true
    workcell_reset_session_target "${HOME}/.gemini/trustedFolders.json" "Gemini trusted folders"
    rm -f "${HOME}/.gemini/trustedFolders.json"
  else
    workcell_set_gemini_folder_trust_enabled "${HOME}/.gemini/settings.json" false
    workcell_reset_session_target "${HOME}/.gemini/trustedFolders.json" "Gemini trusted folders"
    workcell_render_gemini_trusted_folders "${HOME}/.gemini/trustedFolders.json" "${workspace_root}"
    chmod 0600 "${HOME}/.gemini/trustedFolders.json"
  fi
  workcell_render_provider_doc "${ADAPTER_ROOT}/gemini/GEMINI.md" "${HOME}/.gemini/GEMINI.md" gemini
  workcell_copy_manifest_credential_file gemini_env "${HOME}/.gemini/.env" || true
  workcell_validate_gemini_env_auth_config "${HOME}/.gemini/.env"
  workcell_copy_manifest_credential_file gemini_oauth "${HOME}/.gemini/oauth_creds.json" || true
  workcell_validate_gemini_oauth_config "${HOME}/.gemini/oauth_creds.json"
  workcell_prepare_session_directory "${HOME}/.config/gcloud" "Google ADC directory"
  workcell_copy_manifest_credential_file gcloud_adc "${HOME}/.config/gcloud/application_default_credentials.json" || true
  workcell_validate_gcloud_adc_config "${HOME}/.config/gcloud/application_default_credentials.json"
  selected_auth_type="$(workcell_gemini_selected_auth_type \
    "${HOME}/.gemini/.env" \
    "${HOME}/.gemini/oauth_creds.json" || true)"
  workcell_set_gemini_selected_auth_type "${HOME}/.gemini/settings.json" "${selected_auth_type}"
  if ! workcell_copy_manifest_credential_file gemini_projects "${HOME}/.gemini/projects.json"; then
    workcell_reset_session_target "${HOME}/.gemini/projects.json" "Gemini projects"
    printf '{\n  "projects": {}\n}\n' >"${HOME}/.gemini/projects.json"
    chmod 0600 "${HOME}/.gemini/projects.json"
  fi
  workcell_validate_gemini_projects_config "${HOME}/.gemini/projects.json"
}

# provider-wrapper.sh passes the managed OpenCode configuration. Workcell
# stages no OpenCode credential.
seed_opencode_home() {
  workcell_verify_control_plane_prefix "${ADAPTER_ROOT}/opencode/"
  workcell_prepare_session_directory "${HOME}/.config/opencode" "OpenCode config directory"
}

# Workcell stages no Amp credential. The Amp device login in the session
# stores the account key in the session home.
seed_amp_home() {
  workcell_verify_control_plane_prefix "${ADAPTER_ROOT}/amp/"
  workcell_prepare_session_directory "${HOME}/.config/amp" "Amp config directory"
}

# Workcell stages no goose credential. goose configure in the session stores
# the provider key in the session home: provider-wrapper.sh turns off the
# keyring, so goose writes ~/.config/goose/secrets.yaml.
seed_goose_home() {
  workcell_verify_control_plane_prefix "${ADAPTER_ROOT}/goose/"
  workcell_prepare_session_directory "${HOME}/.config/goose" "goose config directory"
}

workcell_seed_shared_credentials() {
  workcell_prepare_session_directory "${HOME}/.config/gh" "GitHub CLI config directory"
  workcell_copy_manifest_credential_file github_config "${HOME}/.config/gh/config.yml" || true
  workcell_copy_manifest_credential_file github_hosts "${HOME}/.config/gh/hosts.yml" || true
}

seed_agent_home() {
  case "$1" in
    codex)
      seed_codex_home
      ;;
    claude)
      seed_claude_home
      ;;
    copilot)
      seed_copilot_home
      ;;
    gemini)
      seed_gemini_home
      ;;
    opencode)
      seed_opencode_home
      ;;
    amp)
      seed_amp_home
      ;;
    goose)
      seed_goose_home
      ;;
    *)
      workcell_die "Unsupported agent: $1"
      ;;
  esac

  if [[ "$1" != "copilot" ]]; then
    workcell_seed_shared_credentials
  fi
  workcell_apply_manifest_copies
  workcell_apply_manifest_ssh
}
