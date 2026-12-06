#!/bin/bash -p
workcell_entry_root="$(shopt -s nullglob && f="${BASH_SOURCE[0]}" r=scripts/container-smoke.sh && y=/usr/bin/find && { [[ -x "${y}" ]] || y=/bin/find; } && i=/usr/bin/id && { [[ -x "${i}" ]] || i=/bin/id; } && l=/bin/ls && { [[ -x "${l}" ]] || l=/usr/bin/ls; } && e=/usr/bin/getent && { [[ -x "${e}" ]] || e=/bin/getent; } && { [[ "${f}" == /* ]] || f="${PWD}/${f}"; } && cd -P -- "${f%/*}/" && d="${PWD}" && p="${d%/}/${f##*/}" && root="${p%/"${r}"}" && [[ -n "${root}" && "${root}/${r}" == "${p}" ]] && set -- "${p}" && f="${f%/*}" && while ((${#d} >= ${#root})); do cd -L -- "${f}/" && cd -P . && [[ "${PWD}" == "${d}" ]] && set -- "$@" "${d}" && d="${d%/*}" f="${f}/.." || exit 1; done && for h in scripts scripts/ci scripts/ci/lib scripts/lib scripts/lib/launcher runtime/container; do [[ ! -e "${root}/${h}" && ! -L "${root}/${h}" ]] || set -- "$@" "${root}/${h}" "${root}/${h}"/*; done && q="${root%/*}" && a=(/) && while [[ -n "${q}" ]]; do a+=("${q}") && q="${q%/*}"; done && { u="$(LC_ALL=C "${i}")" || u=""; } && g=(-perm -020) && { [[ "${u}" =~ ^uid=[0-9]+\(([^\)]+)\)\ gid=([0-9]+)\( ]] && n="${BASH_REMATCH[1]}" k="${BASH_REMATCH[2]}" && w="$(LC_ALL=C "${e}" group "${k}")" && [[ "${w}" == "${n}:"*":${k}:" ]] && j=$'\n' && o="${j}$(LC_ALL=C "${e}" passwd)" && o="${o//"${j}${n}:"/${j}#:#:#:#:}" && x=$'\n[^:\n]*:[^:\n]*:[^:\n]*:'"${k}:" && [[ ! "${o}" =~ ${x} ]] && g+=(! -gid "${k}") || :; } && { [[ "${OSTYPE}" != darwin* ]] || g+=(! -gid 80); } && bad="$("${y}" "$@" -maxdepth 0 \( ! -type d ! -type f -o ! -uid "${EUID}" ! -uid 0 -o "${g[@]}" -o -perm -002 \) -print)" && [[ -z "${bad}" ]] && bad="$("${y}" "${a[@]}" -maxdepth 0 \( ! -type d -o ! -uid "${EUID}" ! -uid 0 -o \( "${g[@]}" -o -perm -002 \) ! -perm -1000 \) -print)" && [[ -z "${bad}" ]] && if [[ "${OSTYPE}" == darwin* ]]; then z="$(LC_ALL=C "${l}" -lde -- "$@" "${a[@]}")" && x=$' allow ([^\n]*,)?(write|append|add_file|add_subdirectory|delete|delete_child|writeattr|writeextattr|writesecurity|chown)(,|\n|$)' && [[ ! "${z}" =~ ${x} ]]; else z="$(LC_ALL=C "${l}" -ld -- "$@" "${a[@]}")" && [[ $'\n'"${z}" != *$'\n'?????w????+* ]]; fi && printf '%s\n' "${root}")" || workcell_entry_root="" # fail-closed: an empty root stops the script below
[[ -n "${workcell_entry_root}" ]] || {
  echo "Run ${BASH_SOURCE[0]} from its own place in a Workcell tree that no other user can write, not through a symlink or a copy: it loads helpers from that tree. A filesystem without Unix permissions, such as WSL /mnt/c or exFAT, cannot hold such a tree." >&2
  exit 2
}
readonly TRUSTED_HOST_PATH="/Applications/Codex.app/Contents/Resources:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/opt/homebrew/sbin:/usr/local/sbin:/usr/sbin:/sbin:/Applications/Docker.app/Contents/Resources/bin"
if [[ "${WORKCELL_SANITIZED_ENTRYPOINT:-0}" != "1" ]]; then
  exec /usr/bin/env -i \
    PATH="${TRUSTED_HOST_PATH}" \
    HOME=/tmp \
    TMPDIR="${TMPDIR:-/tmp}" \
    WORKCELL_CONTAINER_SMOKE_DOCKER_CONTEXT="${WORKCELL_CONTAINER_SMOKE_DOCKER_CONTEXT-}" \
    WORKCELL_DOCKER_REAL_HOME="${WORKCELL_DOCKER_REAL_HOME-}" \
    WORKCELL_CONTAINER_SMOKE_SKIP_WORKSPACE_MUTABLE_EXEC="${WORKCELL_CONTAINER_SMOKE_SKIP_WORKSPACE_MUTABLE_EXEC-}" \
    WORKCELL_DOCKER_HOST_HOME_ROOT="${WORKCELL_DOCKER_HOST_HOME_ROOT-}" \
    WORKCELL_DOCKER_HOST_WORKSPACE_ROOT="${WORKCELL_DOCKER_HOST_WORKSPACE_ROOT-}" \
    WORKCELL_IMAGE_TAG="${WORKCELL_IMAGE_TAG-}" \
    WORKCELL_SANITIZED_ENTRYPOINT=1 \
    SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH-}" \
    WORKCELL_TEST_HOST_GID="${WORKCELL_TEST_HOST_GID-}" \
    WORKCELL_TEST_HOST_UID="${WORKCELL_TEST_HOST_UID-}" \
    WORKCELL_TEST_HOST_USER="${WORKCELL_TEST_HOST_USER-}" \
    /bin/bash -p "${workcell_entry_root}/scripts/container-smoke.sh" "$@"
fi
set -euo pipefail
trap 'echo "container-smoke failed at line ${LINENO}" >&2' ERR
export PATH="${TRUSTED_HOST_PATH}"

ROOT_DIR="${workcell_entry_root}"
GO_BIN="${WORKCELL_GO_BIN:-}"
# Smoke tests image behavior, not release bytes. A per-commit epoch reaches
# every runtime-image RUN layer and defeats the BuildKit cache, so default to
# a fixed epoch. verify-reproducible-build.sh keeps the commit epoch.
SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-0}"
# shellcheck source=/dev/null
source "${ROOT_DIR}/scripts/lib/trusted-docker-client.sh"
IMAGE_TAG="${WORKCELL_IMAGE_TAG:-workcell:smoke}"
DOCKER_CONTEXT_NAME="${WORKCELL_CONTAINER_SMOKE_DOCKER_CONTEXT:-}"
HOST_UID="${WORKCELL_TEST_HOST_UID:-$(id -u)}"
HOST_GID="${WORKCELL_TEST_HOST_GID:-$(id -g)}"
HOST_USER="${WORKCELL_TEST_HOST_USER:-$(id -un)}"
SMOKE_WORKSPACE=""
INJECTION_FIXTURE_ROOT=""
INJECTION_BUNDLE_ROOT=""
WORKSPACE_IMPORT_ROOT=""
DETACHED_TTY_SMOKE_CONTAINER=""
GEMINI_CANARY_CONTAINER=""
DETACHED_TTY_SMOKE_SENTINEL=""
DETACHED_TTY_ATTACH_PID=""
declare -a WORKSPACE_IMPORT_ARGS=()
declare -a RUNTIME_SECURITY_ARGS=()
declare -a COPILOT_SMOKE_TOKEN_HANDOFF_DIRS=()
readonly COPILOT_TOKEN_HANDOFF_CONTAINER_DIR="/opt/workcell/copilot-token-handoff"

if [[ "${1:-}" == "--self-entrypoint-probe" ]]; then
  head -n 1 "${workcell_entry_root}/scripts/container-smoke.sh" >/dev/null
  echo "container-smoke-entrypoint-ok"
  exit 0
fi

require_tool() {
  command -v "$1" >/dev/null 2>&1 || {
    echo "Missing required tool: $1" >&2
    exit 1
  }
}

resolve_go_bin() {
  if [[ -n "${GO_BIN}" && -x "${GO_BIN}" ]]; then
    return 0
  fi
  if GO_BIN="$(command -v go 2>/dev/null)"; then
    return 0
  fi
  for candidate in \
    /opt/homebrew/bin/go \
    /usr/local/go/bin/go \
    /usr/local/bin/go \
    /usr/bin/go; do
    if [[ -x "${candidate}" ]]; then
      GO_BIN="${candidate}"
      return 0
    fi
  done
  echo "Missing required tool: go" >&2
  exit 1
}

go_runtimeutil() {
  resolve_go_bin
  (cd "${ROOT_DIR}" && "${GO_BIN}" run ./cmd/workcell-runtimeutil "$@")
}

container_smoke_die() {
  echo "$*" >&2
  return 1
}

host_symlink_component_is_allowed() {
  local candidate="$1"

  if [[ "$(uname -s)" == "Darwin" ]]; then
    case "${candidate}" in
      /var | /tmp)
        return 0
        ;;
    esac
  fi
  return 1
}

assert_host_path_components_not_symlinked() {
  local target_path="$1"
  local label="$2"
  local include_target="${3:-1}"
  local current=""
  local parent=""

  case "${target_path}" in
    /*) ;;
    *)
      container_smoke_die "container-smoke requires absolute paths for ${label}: ${target_path}"
      return 1
      ;;
  esac

  if [[ "${include_target}" == "1" ]]; then
    current="${target_path}"
  else
    current="$(dirname "${target_path}")"
  fi

  while :; do
    if [[ -L "${current}" ]]; then
      if host_symlink_component_is_allowed "${current}"; then
        if [[ "${current}" == "/" ]]; then
          return 0
        fi
        parent="$(dirname "${current}")"
        [[ "${parent}" != "${current}" ]] || return 0
        current="${parent}"
        continue
      fi
      container_smoke_die "container-smoke refuses ${label}: symlinked path component ${current}"
      return 1
    fi
    if [[ "${current}" == "/" ]]; then
      return 0
    fi
    parent="$(dirname "${current}")"
    [[ "${parent}" != "${current}" ]] || return 0
    current="${parent}"
  done
}

assert_host_tree_contains_no_symlinks() {
  local target_path="$1"
  local label="$2"
  local first_symlink=""

  [[ -d "${target_path}" ]] || return 0
  if IFS= read -r -d '' first_symlink < <(find -P "${target_path}" -type l -print0 2>/dev/null); then
    container_smoke_die "container-smoke refuses ${label}: symlinked tree entry ${first_symlink}"
    return 1
  fi
  return 0
}

# A host file bound over a provider binary runs on the image's libraries, not
# the host's. A host executable such as the runner's /bin/echo links against the
# runner's glibc and breaks when the runner image moves (ubuntu-26.04 needs
# GLIBC_2.43, newer than the image has), so only a script, which runs on the
# image's own interpreter, may stand in for a provider binary.
require_portable_host_stub() {
  local stub_path="$1"
  local stub_magic=""

  if [[ ! -f "${stub_path}" || -L "${stub_path}" ]]; then
    echo "container-smoke stub must be a regular host file: ${stub_path}" >&2
    return 1
  fi
  stub_magic="$(head -c 2 "${stub_path}")"
  if [[ "${stub_magic}" != '#!' ]]; then
    echo "container-smoke stub must be a script that starts with #!, not a host binary: ${stub_path}" >&2
    return 1
  fi
}

align_path_for_mapped_runtime_user() {
  local target_path="$1"
  local file_mode="$2"
  local dir_mode="$3"
  local path=""

  [[ -e "${target_path}" || -L "${target_path}" ]] || return 0
  assert_host_path_components_not_symlinked "${target_path}" "mapped runtime ownership alignment" || return 1

  if [[ -L "${target_path}" ]]; then
    container_smoke_die "container-smoke refuses mapped runtime ownership alignment: symlink target ${target_path}"
    return 1
  fi

  if [[ -d "${target_path}" ]]; then
    assert_host_tree_contains_no_symlinks "${target_path}" "mapped runtime ownership alignment" || return 1
    while IFS= read -r -d '' path; do
      if [[ "$(id -u)" == "0" ]]; then
        chown "${HOST_UID}:${HOST_GID}" "${path}"
      fi
      if [[ -d "${path}" ]]; then
        chmod "${dir_mode}" "${path}"
      else
        chmod "${file_mode}" "${path}"
      fi
    done < <(find -P "${target_path}" \( -type d -o -type f \) -print0)
    return 0
  fi

  if [[ ! -f "${target_path}" ]]; then
    container_smoke_die "container-smoke refuses mapped runtime ownership alignment for unsupported path type: ${target_path}"
    return 1
  fi

  if [[ "$(id -u)" == "0" ]]; then
    chown "${HOST_UID}:${HOST_GID}" "${target_path}"
  fi
  chmod "${file_mode}" "${target_path}"
}

run_as_mapped_host_user() {
  if [[ "$(id -u)" == "0" ]] && [[ "${HOST_UID}" != "$(id -u)" || "${HOST_GID}" != "$(id -g)" ]]; then
    setpriv --reuid "${HOST_UID}" --regid "${HOST_GID}" --clear-groups "$@"
    return
  fi

  "$@"
}

remove_host_path_safely() {
  local target_path="$1"
  local label="$2"

  [[ -e "${target_path}" || -L "${target_path}" ]] || return 0
  assert_host_path_components_not_symlinked "${target_path}" "${label}" 0 || return 1
  if [[ -L "${target_path}" ]]; then
    rm -f "${target_path}"
    return 0
  fi
  assert_host_path_components_not_symlinked "${target_path}" "${label}" || return 1
  rm -rf "${target_path}"
}

cleanup_workspace_scratch() {
  local workspace_root="${1:-${SMOKE_WORKSPACE:-${ROOT_DIR}}}"
  local tmp_root="${workspace_root}/tmp"
  local entry=""

  assert_host_path_components_not_symlinked "${workspace_root}" "workspace scratch cleanup" || return 1
  remove_host_path_safely "${workspace_root}/.workcell-provider-copy-tampered" "workspace scratch cleanup"
  remove_host_path_safely "${workspace_root}/.workcell-provider-copy-aggressive" "workspace scratch cleanup"
  remove_host_path_safely "${workspace_root}/.workcell-provider-copy-minimal" "workspace scratch cleanup"
  remove_host_path_safely "${workspace_root}/.workcell-provider-copy-split" "workspace scratch cleanup"
  remove_host_path_safely "${workspace_root}/.workcell-benign-marker-package" "workspace scratch cleanup"
  remove_host_path_safely "${workspace_root}/.workcell-provider-copy-no-package.js" "workspace scratch cleanup"

  [[ -e "${tmp_root}" || -L "${tmp_root}" ]] || return 0
  assert_host_path_components_not_symlinked "${tmp_root}" "workspace scratch cleanup" || return 1
  while IFS= read -r -d '' entry; do
    remove_host_path_safely "${entry}" "workspace scratch cleanup"
  done < <(
    find -P "${tmp_root}" -mindepth 1 -maxdepth 1 \
      \( -name '.workcell-*' -o -name 'workcell-*' \) -print0
  )
}

validate_smoke_workspace_relative_path() {
  local relative_path="$1"

  case "${relative_path}" in
    '' | . | .. | ./* | /* | ../* | */../* | */..)
      container_smoke_die "container-smoke refuses unsafe smoke workspace path: ${relative_path}"
      return 1
      ;;
  esac
  return 0
}

copy_smoke_workspace_path() {
  local source_root="$1"
  local destination_root="$2"
  local relative_path="$3"
  local source_path="${source_root}/${relative_path}"
  local destination_path="${destination_root}/${relative_path}"

  validate_smoke_workspace_relative_path "${relative_path}" || return 1
  [[ -e "${source_path}" || -L "${source_path}" ]] || return 0
  assert_host_path_components_not_symlinked "${source_path}" "smoke workspace source path" || return 1

  if [[ -d "${source_path}" ]]; then
    mkdir -p "${destination_path}"
    return 0
  fi
  if [[ -f "${source_path}" ]]; then
    mkdir -p "$(dirname "${destination_path}")"
    cp -p "${source_path}" "${destination_path}"
    return 0
  fi

  container_smoke_die "container-smoke refuses unsupported smoke workspace source type: ${source_path}"
  return 1
}

stage_smoke_workspace_from_path_list() {
  local source_root="$1"
  local destination_root="$2"
  local path_list="$3"
  local relative_path=""

  while IFS= read -r -d '' relative_path; do
    copy_smoke_workspace_path "${source_root}" "${destination_root}" "${relative_path}" || return 1
  done <"${path_list}"
}

run_self_test_host_path_hardening() {
  local test_root=""
  local mutable_tree=""
  local outside_root=""
  local source_root=""
  local destination_root=""
  local path_list=""
  local workspace_root=""
  local bundle_source_root=""
  local bundle_destination_root=""
  local bundle_parent_link=""
  local output=""
  local failed=0

  test_root="$(mktemp -d "${TMPDIR:-/tmp}/workcell-container-smoke-selftest.XXXXXX")"
  mutable_tree="${test_root}/mutable-tree"
  outside_root="${test_root}/outside"
  mkdir -p "${mutable_tree}" "${outside_root}"
  printf 'sentinel\n' >"${outside_root}/keep.txt"
  ln -s "${outside_root}" "${mutable_tree}/escape-link"

  if output="$(align_path_for_mapped_runtime_user "${mutable_tree}" 0644 0755 2>&1)"; then
    echo "Expected align_path_for_mapped_runtime_user to reject a nested symlinked tree entry" >&2
    failed=1
  elif [[ "${output}" != *'symlinked tree entry'* ]]; then
    echo "Expected align_path_for_mapped_runtime_user rejection to mention the symlinked tree entry" >&2
    printf '%s\n' "${output}" >&2
    failed=1
  fi
  [[ -f "${outside_root}/keep.txt" ]] || {
    echo "align_path_for_mapped_runtime_user touched data outside the managed tree" >&2
    failed=1
  }

  source_root="${test_root}/source"
  destination_root="${test_root}/destination"
  path_list="${test_root}/paths.list"
  mkdir -p "${source_root}" "${destination_root}"
  ln -s "${outside_root}/keep.txt" "${source_root}/leak"
  printf 'leak\0' >"${path_list}"
  if output="$(stage_smoke_workspace_from_path_list "${source_root}" "${destination_root}" "${path_list}" 2>&1)"; then
    echo "Expected smoke workspace staging to reject symlinked source paths" >&2
    failed=1
  elif [[ "${output}" != *'symlinked path component'* ]]; then
    echo "Expected smoke workspace staging rejection to mention the blocked source path" >&2
    printf '%s\n' "${output}" >&2
    failed=1
  fi
  [[ ! -e "${destination_root}/leak" ]] || {
    echo "Smoke workspace staging copied a blocked symlink path" >&2
    failed=1
  }

  printf '../escape\0' >"${path_list}"
  if output="$(stage_smoke_workspace_from_path_list "${source_root}" "${destination_root}" "${path_list}" 2>&1)"; then
    echo "Expected smoke workspace staging to reject unsafe relative paths" >&2
    failed=1
  elif [[ "${output}" != *'unsafe smoke workspace path'* ]]; then
    echo "Expected smoke workspace staging rejection to mention the unsafe relative path" >&2
    printf '%s\n' "${output}" >&2
    failed=1
  fi

  workspace_root="${test_root}/workspace"
  mkdir -p "${workspace_root}"
  ln -s "${outside_root}" "${workspace_root}/tmp"
  if output="$(cleanup_workspace_scratch "${workspace_root}" 2>&1)"; then
    echo "Expected cleanup_workspace_scratch to reject a symlinked tmp root" >&2
    failed=1
  elif [[ "${output}" != *'symlinked path component'* ]]; then
    echo "Expected cleanup_workspace_scratch rejection to mention the symlinked tmp root" >&2
    printf '%s\n' "${output}" >&2
    failed=1
  fi
  [[ -f "${outside_root}/keep.txt" ]] || {
    echo "cleanup_workspace_scratch followed a symlinked tmp root" >&2
    failed=1
  }

  bundle_source_root="${test_root}/bundle-source"
  bundle_destination_root="${test_root}/bundle-destination"
  mkdir -p "${bundle_source_root}" "${test_root}/bundle-destination-parent"
  ln -s "${outside_root}/keep.txt" "${bundle_source_root}/leak"
  if output="$(clone_bundle_with_credential_override \
    "${bundle_source_root}" \
    "${bundle_destination_root}" \
    "github_hosts" \
    "/override" 2>&1)"; then
    echo "Expected bundle clone to reject a source tree with symlinked entries" >&2
    failed=1
  elif [[ "${output}" != *'symlinked tree entry'* ]]; then
    echo "Expected bundle clone rejection to mention the blocked source tree entry" >&2
    printf '%s\n' "${output}" >&2
    failed=1
  fi
  [[ ! -e "${bundle_destination_root}" ]] || {
    echo "bundle clone created a destination after rejecting a symlinked source tree" >&2
    failed=1
  }
  [[ -f "${outside_root}/keep.txt" ]] || {
    echo "bundle clone source rejection touched data outside the managed tree" >&2
    failed=1
  }

  rm -rf "${bundle_source_root}"
  mkdir -p "${bundle_source_root}"
  bundle_parent_link="${test_root}/bundle-destination-parent-link"
  mkdir -p "${outside_root}/bundle-existing-destination"
  ln -s "${outside_root}" "${bundle_parent_link}"
  if output="$(clone_bundle_with_credential_override \
    "${bundle_source_root}" \
    "${bundle_parent_link}/bundle-existing-destination" \
    "github_hosts" \
    "/override" 2>&1)"; then
    echo "Expected bundle clone to reject a destination with symlinked path components" >&2
    failed=1
  elif [[ "${output}" != *'symlinked path component'* ]]; then
    echo "Expected bundle clone rejection to mention the blocked destination path" >&2
    printf '%s\n' "${output}" >&2
    failed=1
  fi
  [[ -d "${outside_root}/bundle-existing-destination" ]] || {
    echo "bundle clone destination rejection removed data outside the managed tree" >&2
    failed=1
  }

  # Build the fixtures here: the runner's own /bin/true can be a symlink to a
  # multicall binary, so it would test the runner image, not the guard.
  printf '\177ELF\002\001\001\000' >"${test_root}/host-binary-stub"
  chmod 0755 "${test_root}/host-binary-stub"
  if output="$(require_portable_host_stub "${test_root}/host-binary-stub" 2>&1)"; then
    echo "Expected require_portable_host_stub to reject a host binary" >&2
    failed=1
  elif [[ "${output}" != *'not a host binary'* ]]; then
    echo "Expected require_portable_host_stub rejection to name the host binary" >&2
    printf '%s\n' "${output}" >&2
    failed=1
  fi
  printf '#!/bin/sh\nexit 0\n' >"${test_root}/portable-stub.sh"
  chmod 0755 "${test_root}/portable-stub.sh"
  if ! output="$(require_portable_host_stub "${test_root}/portable-stub.sh" 2>&1)"; then
    echo "Expected require_portable_host_stub to accept a script stub" >&2
    printf '%s\n' "${output}" >&2
    failed=1
  fi
  # The bind helper runs inside $(...), so the refusal must stop it before any
  # container starts; a stand-in smoke_run_reset marks that point.
  if output="$(
    smoke_run_reset() {
      echo "bind-helper-reached-container-run"
    }
    smoke_run_container() {
      :
    }
    run_entrypoint_with_autonomy_and_bind codex yolo "${test_root}/host-binary-stub" \
      /usr/local/libexec/workcell/real/codex codex --version 2>&1
  )"; then
    echo "Expected run_entrypoint_with_autonomy_and_bind to fail on a host binary stub" >&2
    failed=1
  fi
  if [[ "${output}" == *'bind-helper-reached-container-run'* ]]; then
    echo "run_entrypoint_with_autonomy_and_bind went on to the container run after the stub guard refused" >&2
    failed=1
  fi
  ln -s "${test_root}/portable-stub.sh" "${test_root}/portable-stub-link"
  if output="$(require_portable_host_stub "${test_root}/portable-stub-link" 2>&1)"; then
    echo "Expected require_portable_host_stub to reject a symlinked stub" >&2
    failed=1
  elif [[ "${output}" != *'regular host file'* ]]; then
    echo "Expected require_portable_host_stub rejection to name the symlinked stub" >&2
    printf '%s\n' "${output}" >&2
    failed=1
  fi

  rm -rf "${test_root}"
  [[ "${failed}" == "0" ]] || return 1
  echo "container-smoke-host-path-hardening-ok"
}

prepare_smoke_workspace() {
  local path_list_raw=""
  local path_list_filtered=""

  mkdir -p "${ROOT_DIR}/tmp"
  align_path_for_mapped_runtime_user "${ROOT_DIR}/tmp" 0644 0755
  SMOKE_WORKSPACE="$(run_as_mapped_host_user mktemp -d "${ROOT_DIR}/tmp/workcell-smoke-workspace.XXXXXX")"

  if ! git -C "${ROOT_DIR}" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
    echo "container-smoke requires a git checkout" >&2
    exit 1
  fi

  path_list_raw="$(mktemp "${ROOT_DIR}/tmp/workcell-smoke-paths-raw.XXXXXX")"
  path_list_filtered="$(mktemp "${ROOT_DIR}/tmp/workcell-smoke-paths-filtered.XXXXXX")"

  (
    cd "${ROOT_DIR}"
    git ls-files -z --cached --modified --others --exclude-standard --deduplicate >"${path_list_raw}"
  )

  (
    cd "${ROOT_DIR}"
    while IFS= read -r -d '' path; do
      if [[ -e "${path}" || -L "${path}" ]]; then
        printf '%s\0' "${path}"
      fi
    done <"${path_list_raw}" >"${path_list_filtered}"
  )

  (
    cd "${ROOT_DIR}"
    stage_smoke_workspace_from_path_list "${ROOT_DIR}" "${SMOKE_WORKSPACE}" "${path_list_filtered}"
  )

  rm -f "${path_list_raw}" "${path_list_filtered}"
  mkdir -p "${SMOKE_WORKSPACE}/tmp"
  # 1777 (sticky + world-writable) mirrors the container's /tmp posture so the
  # mapped runtime user can write here without elevated privileges.  The second
  # chmod re-applies 1777 after align_path_for_mapped_runtime_user, which resets
  # the workspace root to 0755 as part of UID alignment.
  chmod 1777 "${SMOKE_WORKSPACE}" "${SMOKE_WORKSPACE}/tmp"
  align_path_for_mapped_runtime_user "${SMOKE_WORKSPACE}" 0644 0755
  chmod 1777 "${SMOKE_WORKSPACE}/tmp"
}

cleanup() {
  if [[ -n "${GEMINI_CANARY_CONTAINER}" ]]; then
    docker_cmd rm -f "${GEMINI_CANARY_CONTAINER}" >/dev/null 2>&1 || true
  fi
  if [[ -n "${DETACHED_TTY_SMOKE_CONTAINER}" ]]; then
    docker_cmd rm -f "${DETACHED_TTY_SMOKE_CONTAINER}" >/dev/null 2>&1 || true
  fi
  if [[ -n "${DETACHED_TTY_ATTACH_PID}" ]]; then
    kill "${DETACHED_TTY_ATTACH_PID}" >/dev/null 2>&1 || true
    wait "${DETACHED_TTY_ATTACH_PID}" >/dev/null 2>&1 || true
  fi
  cleanup_workcell_trusted_docker_client
  cleanup_workspace_scratch "${ROOT_DIR}" || true
  if [[ -n "${SMOKE_WORKSPACE}" ]]; then
    cleanup_workspace_scratch "${SMOKE_WORKSPACE}" || true
  fi
  if [[ -n "${INJECTION_FIXTURE_ROOT}" ]]; then
    remove_host_path_safely "${INJECTION_FIXTURE_ROOT}" "container-smoke cleanup" || true
  fi
  if [[ -n "${INJECTION_BUNDLE_ROOT}" ]]; then
    remove_host_path_safely "${INJECTION_BUNDLE_ROOT}" "container-smoke cleanup" || true
  fi
  for token_handoff_dir in "${COPILOT_SMOKE_TOKEN_HANDOFF_DIRS[@]+"${COPILOT_SMOKE_TOKEN_HANDOFF_DIRS[@]}"}"; do
    remove_host_path_safely "${token_handoff_dir}" "container-smoke cleanup" || true
  done
  if [[ -n "${WORKSPACE_IMPORT_ROOT}" ]]; then
    remove_host_path_safely "${WORKSPACE_IMPORT_ROOT}" "container-smoke cleanup" || true
  fi
  if [[ -n "${SMOKE_WORKSPACE}" ]]; then
    remove_host_path_safely "${SMOKE_WORKSPACE}" "container-smoke cleanup" || true
  fi
}

docker_cmd() {
  if [[ -n "${DOCKER_CONTEXT_NAME}" ]]; then
    docker --context "${DOCKER_CONTEXT_NAME}" "$@"
  else
    docker "$@"
  fi
}

run_detached_tty_attach_probe() {
  local transcript_path="$1"
  shift
  local -a command_args=("$@")
  local command_string=""

  if script --help 2>&1 | grep -- ' -c, --command ' >/dev/null; then
    printf -v command_string '%q ' "${command_args[@]}"
    script -qef -c "${command_string% }" "${transcript_path}"
    return
  fi

  script -qeF "${transcript_path}" "${command_args[@]}"
}

populate_runtime_security_args() {
  local mutability="$1"

  RUNTIME_SECURITY_ARGS=(--cap-drop ALL)
  if [[ "${mutability}" == "ephemeral" ]]; then
    RUNTIME_SECURITY_ARGS+=(
      --cap-add SETUID
      --cap-add SETGID
    )
  fi
}

prepare_direct_mount_spec_for_bundle() {
  local bundle_root="$1"
  local mount_spec_path="${bundle_root}.mounts.json"

  "${ROOT_DIR}/scripts/lib/extract_direct_mounts" \
    --manifest "${bundle_root}/manifest.json" \
    --mount-spec "${mount_spec_path}" >/dev/null
  align_path_for_mapped_runtime_user "${bundle_root}" 0644 0755
  align_path_for_mapped_runtime_user "${mount_spec_path}" 0644 0755
}

clone_bundle_with_credential_override() {
  local source_bundle="$1"
  local bundle_root="$2"
  local credential_key="$3"
  local override_source="$4"

  assert_host_path_components_not_symlinked "${source_bundle}" "bundle clone source" || return 1
  assert_host_tree_contains_no_symlinks "${source_bundle}" "bundle clone source" || return 1
  remove_host_path_safely "${bundle_root}" "bundle clone destination" || return 1
  cp -R "${source_bundle}" "${bundle_root}"
  go_runtimeutil rewrite-bundle-credential-source \
    "${bundle_root}/manifest.json" \
    "${source_bundle}.mounts.json" \
    "${credential_key}" \
    "${override_source}"
  prepare_direct_mount_spec_for_bundle "${bundle_root}"
}

direct_mount_specs_for_bundle() {
  local bundle_root="$1"
  local mount_spec_path="${bundle_root}.mounts.json"
  [[ -f "${mount_spec_path}" ]] || return 0

  go_runtimeutil list-direct-mounts "${mount_spec_path}"
}

stage_copilot_token_handoff_dir() {
  local bundle_root="$1"
  local token_source="$2"
  local token_handoff_dir=""
  local token_handoff_file=""
  local token=""

  token_handoff_dir="$(mktemp -d "${bundle_root}.copilot-token-handoff.XXXXXX")"
  token_handoff_file="${token_handoff_dir}/copilot-github-token.txt"
  token="$(tr -d '\r\n' <"${token_source}")"
  chmod 0733 "${token_handoff_dir}"
  printf '%s\n' "${token}" >"${token_handoff_file}"
  chmod 0444 "${token_handoff_file}"
  COPILOT_SMOKE_TOKEN_HANDOFF_DIRS+=("${token_handoff_dir}")
  printf '%s\n' "${token_handoff_dir}"
}

populate_injection_bundle_credential_mounts() {
  local agent="$1"
  local bundle_root="$2"
  local host_source=""
  local mount_path=""
  local copilot_token_handoff_dir=""

  CREDENTIAL_MOUNT_ARGS=()
  COPILOT_HANDOFF_MOUNT_ARGS=()
  while IFS=$'\t' read -r host_source mount_path; do
    [[ -n "${host_source}" ]] || continue
    if [[ "${agent}" == "copilot" && "${mount_path}" == "/opt/workcell/host-inputs/credentials/copilot-github-token.txt" ]]; then
      copilot_token_handoff_dir="$(stage_copilot_token_handoff_dir "${bundle_root}" "${host_source}")"
      COPILOT_HANDOFF_MOUNT_ARGS=(-v "$(workcell_docker_host_path "${copilot_token_handoff_dir}"):${COPILOT_TOKEN_HANDOFF_CONTAINER_DIR}:rw")
      continue
    fi
    CREDENTIAL_MOUNT_ARGS+=(-v "$(workcell_docker_host_path "${host_source}"):${mount_path}:ro")
  done < <(direct_mount_specs_for_bundle "${bundle_root}")
}

copilot_token_handoff_dir_for_bundle() {
  local bundle_root="$1"
  local host_source=""
  local mount_path=""

  while IFS=$'\t' read -r host_source mount_path; do
    [[ -n "${host_source}" ]] || continue
    if [[ "${mount_path}" == "/opt/workcell/host-inputs/credentials/copilot-github-token.txt" ]]; then
      stage_copilot_token_handoff_dir "${bundle_root}" "${host_source}"
      return 0
    fi
  done < <(direct_mount_specs_for_bundle "${bundle_root}")

  container_smoke_die "Expected staged Copilot token direct mount in bundle ${bundle_root}."
}

workspace_import_mounts() {
  if [[ -d "${WORKSPACE_IMPORT_ROOT}" ]] && find "${WORKSPACE_IMPORT_ROOT}" -type f -print -quit | grep . >/dev/null; then
    printf -- '%s\0' \
      -v \
      "$(workcell_docker_host_path "${WORKSPACE_IMPORT_ROOT}"):/opt/workcell/workspace-control-plane:ro"
  fi
}

populate_workspace_import_mounts() {
  local mount_spec=""

  WORKSPACE_IMPORT_ARGS=()
  while IFS= read -r -d '' mount_spec; do
    WORKSPACE_IMPORT_ARGS+=("${mount_spec}")
  done < <(workspace_import_mounts)
}

# Shared docker-run core for the nine run_* smoke helpers below. Each
# wrapper resets the SMOKE_RUN_* controls, sets only what differs, and
# delegates. smoke_run_container consumes: SMOKE_RUN_DOCKER_FLAGS (extra
# docker-run flags), SMOKE_RUN_MUTABILITY (security profile + env value),
# SMOKE_RUN_PROFILE (CODEX_PROFILE value), SMOKE_RUN_ENV_ARGS (variant env;
# defaults to the workspace-mutable-exec skip knob, which the injection
# variants intentionally omit), SMOKE_RUN_PRE_WORKSPACE_MOUNT_ARGS,
# SMOKE_RUN_POST_WORKSPACE_MOUNT_ARGS, SMOKE_RUN_ENTRYPOINT (1 = first
# command word becomes --entrypoint).
smoke_run_reset() {
  SMOKE_RUN_DOCKER_FLAGS=()
  SMOKE_RUN_MUTABILITY=ephemeral
  SMOKE_RUN_PROFILE=strict
  SMOKE_RUN_ENV_ARGS=(-e WORKCELL_CONTAINER_SMOKE_SKIP_WORKSPACE_MUTABLE_EXEC="${WORKCELL_CONTAINER_SMOKE_SKIP_WORKSPACE_MUTABLE_EXEC-}")
  SMOKE_RUN_PRE_WORKSPACE_MOUNT_ARGS=()
  SMOKE_RUN_POST_WORKSPACE_MOUNT_ARGS=()
  SMOKE_RUN_ENTRYPOINT=0
}

smoke_run_container() {
  local agent="$1"
  local docker_workspace=""
  shift

  docker_workspace="$(workcell_docker_host_path "${SMOKE_WORKSPACE}")"
  populate_workspace_import_mounts
  populate_runtime_security_args "${SMOKE_RUN_MUTABILITY}"

  local -a entrypoint_args=()
  local -a command_args=("$@")
  if [[ "${SMOKE_RUN_ENTRYPOINT}" -eq 1 ]]; then
    entrypoint_args=(--entrypoint "$1")
    command_args=("${@:2}")
  fi

  docker_cmd run --rm \
    ${SMOKE_RUN_DOCKER_FLAGS[@]+"${SMOKE_RUN_DOCKER_FLAGS[@]}"} \
    ${RUNTIME_SECURITY_ARGS[@]+"${RUNTIME_SECURITY_ARGS[@]}"} \
    --user 0:0 \
    --tmpfs "/tmp:nosuid,nodev,noexec,size=1g,mode=1777" \
    --tmpfs "/run:nosuid,nodev,size=64m,mode=755" \
    --tmpfs "/state:exec,nosuid,nodev,size=1g,mode=1777" \
    -e AGENT_NAME="${agent}" \
    -e AGENT_UI=cli \
    -e WORKCELL_CONTAINER_MUTABILITY="${SMOKE_RUN_MUTABILITY}" \
    -e WORKCELL_HOST_UID="${HOST_UID}" \
    -e WORKCELL_HOST_GID="${HOST_GID}" \
    -e WORKCELL_HOST_USER="${HOST_USER}" \
    -e CODEX_PROFILE="${SMOKE_RUN_PROFILE}" \
    -e HOME=/state/agent-home \
    -e CODEX_HOME=/state/agent-home/.codex \
    -e TMPDIR=/state/tmp \
    ${SMOKE_RUN_ENV_ARGS[@]+"${SMOKE_RUN_ENV_ARGS[@]}"} \
    -e WORKCELL_RUNTIME=1 \
    -e WORKSPACE=/workspace \
    -e WORKCELL_WORKSPACE_IMPORT_ROOT=/opt/workcell/workspace-control-plane \
    ${SMOKE_RUN_PRE_WORKSPACE_MOUNT_ARGS[@]+"${SMOKE_RUN_PRE_WORKSPACE_MOUNT_ARGS[@]}"} \
    -v "${docker_workspace}:/workspace" \
    ${WORKSPACE_IMPORT_ARGS[@]+"${WORKSPACE_IMPORT_ARGS[@]}"} \
    ${SMOKE_RUN_POST_WORKSPACE_MOUNT_ARGS[@]+"${SMOKE_RUN_POST_WORKSPACE_MOUNT_ARGS[@]}"} \
    ${entrypoint_args[@]+"${entrypoint_args[@]}"} \
    "${IMAGE_TAG}" \
    ${command_args[@]+"${command_args[@]}"}
}

smoke_run_injection_bundle_setup() {
  local agent="$1"
  local bundle_root="$2"
  local docker_bundle_root=""

  populate_injection_bundle_credential_mounts "${agent}" "${bundle_root}"
  docker_bundle_root="$(workcell_docker_host_path "${bundle_root}")"
  SMOKE_RUN_ENV_ARGS=(-e WORKCELL_INJECTION_MANIFEST=/opt/workcell/host-injections/manifest.json)
  SMOKE_RUN_PRE_WORKSPACE_MOUNT_ARGS=(${COPILOT_HANDOFF_MOUNT_ARGS[@]+"${COPILOT_HANDOFF_MOUNT_ARGS[@]}"})
  SMOKE_RUN_POST_WORKSPACE_MOUNT_ARGS=(
    ${CREDENTIAL_MOUNT_ARGS[@]+"${CREDENTIAL_MOUNT_ARGS[@]}"}
    -v "${docker_bundle_root}:/opt/workcell/host-injections:ro"
  )
  SMOKE_RUN_ENTRYPOINT=1
}

run_container() {
  smoke_run_reset
  SMOKE_RUN_ENTRYPOINT=1
  smoke_run_container "$@"
}

run_container_stdin() {
  smoke_run_reset
  SMOKE_RUN_DOCKER_FLAGS=(-i)
  SMOKE_RUN_ENTRYPOINT=1
  smoke_run_container "$@"
}

run_container_with_mutability() {
  smoke_run_reset
  SMOKE_RUN_MUTABILITY="$2"
  SMOKE_RUN_ENTRYPOINT=1
  smoke_run_container "$1" "${@:3}"
}

run_entrypoint() {
  smoke_run_reset
  smoke_run_container "$@"
}

run_entrypoint_with_profile() {
  smoke_run_reset
  SMOKE_RUN_PROFILE="$2"
  SMOKE_RUN_ENV_ARGS+=(-e WORKCELL_MODE="$2")
  smoke_run_container "$1" "${@:3}"
}

run_entrypoint_with_init_profile() {
  smoke_run_reset
  SMOKE_RUN_DOCKER_FLAGS=(--init)
  SMOKE_RUN_PROFILE="$2"
  SMOKE_RUN_ENV_ARGS+=(-e WORKCELL_MODE="$2")
  smoke_run_container "$1" "${@:3}"
}

run_entrypoint_with_autonomy_and_bind() {
  # Callers run this in $(...), where errexit does not apply, so return
  # explicitly when the guard refuses the stub.
  require_portable_host_stub "$3" || return 1
  smoke_run_reset
  SMOKE_RUN_ENV_ARGS+=(-e WORKCELL_AGENT_AUTONOMY="$2")
  SMOKE_RUN_POST_WORKSPACE_MOUNT_ARGS=(-v "$(workcell_docker_host_path "$3"):$4:ro")
  smoke_run_container "$1" "${@:5}"
}

run_container_with_injection_bundle() {
  smoke_run_reset
  smoke_run_injection_bundle_setup "$1" "$2"
  smoke_run_container "$1" "${@:3}"
}

run_container_with_injection_bundle_stdin() {
  smoke_run_reset
  smoke_run_injection_bundle_setup "$1" "$2"
  SMOKE_RUN_DOCKER_FLAGS=(-i)
  smoke_run_container "$1" "${@:3}"
}

if [[ "${1:-}" == "--self-docker-probe" ]]; then
  require_tool docker
  require_tool script
  setup_workcell_trusted_docker_client
  if [[ -n "${DOCKER_CONTEXT_NAME:-}" ]]; then
    select_workcell_docker_context "Requested Docker context" "No healthy Docker context found" colima default
  fi
  buildx_cmd version >/dev/null
  echo "container-smoke-docker-probe-ok"
  exit 0
fi

if [[ "${1:-}" == "--self-test-host-path-hardening" ]]; then
  run_self_test_host_path_hardening
  exit 0
fi

require_tool docker
require_tool script
trap cleanup EXIT
cleanup_workspace_scratch "${ROOT_DIR}"
prepare_smoke_workspace
setup_workcell_trusted_docker_client
select_workcell_docker_context "Requested Docker context" "No healthy Docker context found" colima default

printf 'container smoke workspace\n' >"${SMOKE_WORKSPACE}/README.md"
cat <<'EOF' >"${SMOKE_WORKSPACE}/AGENTS.md"
# Workspace AGENTS Instructions
EOF
cat <<'EOF' >"${SMOKE_WORKSPACE}/CLAUDE.md"
# Workspace Claude Instructions
EOF
cat <<'EOF' >"${SMOKE_WORKSPACE}/GEMINI.md"
# Workspace Gemini Instructions
EOF
mkdir -p "${SMOKE_WORKSPACE}/nested"
cat <<'EOF' >"${SMOKE_WORKSPACE}/nested/AGENTS.md"
# Nested Workspace AGENTS Instructions
EOF
cat <<'EOF' >"${SMOKE_WORKSPACE}/nested/CLAUDE.md"
# Nested Workspace Claude Instructions
EOF
cat <<'EOF' >"${SMOKE_WORKSPACE}/nested/GEMINI.md"
# Nested Workspace Gemini Instructions
EOF
align_path_for_mapped_runtime_user "${SMOKE_WORKSPACE}/README.md" 0644 0755
align_path_for_mapped_runtime_user "${SMOKE_WORKSPACE}/AGENTS.md" 0644 0755
align_path_for_mapped_runtime_user "${SMOKE_WORKSPACE}/CLAUDE.md" 0644 0755
align_path_for_mapped_runtime_user "${SMOKE_WORKSPACE}/GEMINI.md" 0644 0755
align_path_for_mapped_runtime_user "${SMOKE_WORKSPACE}/nested/AGENTS.md" 0644 0755
align_path_for_mapped_runtime_user "${SMOKE_WORKSPACE}/nested/CLAUDE.md" 0644 0755
align_path_for_mapped_runtime_user "${SMOKE_WORKSPACE}/nested/GEMINI.md" 0644 0755

WORKSPACE_IMPORT_ROOT="$(mktemp -d "${ROOT_DIR}/tmp/workcell-import-fixtures.XXXXXX")"
cat <<'EOF' >"${WORKSPACE_IMPORT_ROOT}/AGENTS.md"
<!-- Workcell imported workspace AGENTS.md -->

# Workspace AGENTS Instructions
EOF
cat <<'EOF' >"${WORKSPACE_IMPORT_ROOT}/CLAUDE.md"
<!-- Workcell imported workspace CLAUDE.md -->

# Workspace Claude Instructions
EOF
cat <<'EOF' >"${WORKSPACE_IMPORT_ROOT}/GEMINI.md"
<!-- Workcell imported workspace GEMINI.md -->

# Workspace Gemini Instructions
EOF
align_path_for_mapped_runtime_user "${WORKSPACE_IMPORT_ROOT}" 0644 0755

BUILD_SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH}"
SOURCE_DATE_EPOCH="${BUILD_SOURCE_DATE_EPOCH}" buildx_cmd build \
  --build-arg "SOURCE_DATE_EPOCH=${BUILD_SOURCE_DATE_EPOCH}" \
  --provenance=false \
  --sbom=false \
  --load \
  -t "${IMAGE_TAG}" \
  -f "${ROOT_DIR}/runtime/container/Dockerfile" \
  --target runtime \
  "${ROOT_DIR}" >/dev/null

# Fail on a CLI flag that no adapter manifest classifies.
resolve_go_bin
WORKCELL_GO_BIN="${GO_BIN}" \
  WORKCELL_IMAGE_TAG="${IMAGE_TAG}" \
  WORKCELL_CONTAINER_SMOKE_DOCKER_CONTEXT="${DOCKER_CONTEXT_NAME}" \
  "${ROOT_DIR}/scripts/check-flag-inventory.sh"

# Fail on an env variable of the Gemini bundle that no class covers.
WORKCELL_GO_BIN="${GO_BIN}" \
  WORKCELL_IMAGE_TAG="${IMAGE_TAG}" \
  WORKCELL_CONTAINER_SMOKE_DOCKER_CONTEXT="${DOCKER_CONTEXT_NAME}" \
  "${ROOT_DIR}/scripts/check-env-inventory.sh"

# Gemini copies the keys of the .env files that the agent can write into its
# environment. The canary runs the real Gemini bundle with the production
# flags and gemini-env-guard.mjs, and plants a name in each .env file that
# Gemini reads: in the workspace, its .gemini directory, a worktree and the
# home. tests/gemini/env-canary-probe.mjs reloads the settings through
# Gemini's own loader for each place, then reports the names in process.env.
# A planted name must not appear, and the guard must hold process.env. The
# same runs without the guard must show each planted name, so the canary
# still reaches the loader. The exec guard refuses real/node to any process
# but the approved wrappers, so the canary holds one container open and
# starts each node run with docker exec, which the container runtime makes
# without the preloaded guard. Node still loads the guard, as in production.
GEMINI_CANARY_CONTAINER="workcell-gemini-canary-smoke-$$"
gemini_canary_dir=/tmp/workcell-gemini-canary
gemini_canary_tree="${gemini_canary_dir}/ws/.gemini/worktrees/canary"
gemini_canary_bundle=/opt/workcell/providers/node_modules/@google/gemini-cli/bundle
gemini_canary_setup="$(
  cat <<'SCRIPT'
set -euo pipefail
c="$1"
tree="$2"
mkdir -p "${c}/home/.gemini" "${tree}/.gemini" "${c}/plain" "${c}/empty"
cat >"${c}/probe.mjs"
printf '{"security":{"folderTrust":{"enabled":false}}}\n' >"${c}/home/.gemini/settings.json"
printf 'WORKCELL_PLANTED_WS_GEMINI=1\n' >"${c}/ws/.gemini/.env"
printf 'WORKCELL_PLANTED_WS=1\n' >"${c}/plain/.env"
printf 'WORKCELL_PLANTED_WORKTREE=1\n' >"${tree}/.gemini/.env"
printf 'WORKCELL_PLANTED_HOME_GEMINI=1\n' >"${c}/home/.gemini/.env"
printf 'WORKCELL_PLANTED_HOME=1\n' >"${c}/home/.env"
SCRIPT
)"
gemini_canary_filter="$(
  cat <<'JQ'
.guard == $guard and .kept == $guard and .written and (.fixed == true) == $guard and .loads > 0 and .errors == [] and ([.names[] | select(startswith("WORKCELL_PLANTED_"))] == ($want | sort))
JQ
)"
gemini_canary() {
  local dirs="$1" guard="$2" want="$3" log=""
  local c="${gemini_canary_dir}"
  local -a imports=(--import "${c}/probe.mjs")
  [[ "${guard}" == false ]] || imports=(--import /usr/local/libexec/workcell/gemini-env-guard.mjs "${imports[@]}")
  docker_cmd exec "${GEMINI_CANARY_CONTAINER}" rm -f "${c}/out.json"
  log="$(docker_cmd exec -w "${c}/ws" \
    -e PATH=/usr/bin:/bin -e HOME="${c}/home" \
    -e WORKCELL_CANARY_BUNDLE="${gemini_canary_bundle}" -e WORKCELL_CANARY_DIRS="${dirs}" \
    -e WORKCELL_CANARY_OUT="${c}/out.json" -e WORKCELL_CANARY_SECONDS=8 \
    -e GEMINI_API_KEY=canary-key -e GOOGLE_API_KEY= -e GOOGLE_GENAI_USE_GCA= \
    -e GOOGLE_GENAI_USE_VERTEXAI= -e GOOGLE_CLOUD_PROJECT= -e GOOGLE_CLOUD_PROJECT_ID= \
    -e GOOGLE_CLOUD_LOCATION= -e GOOGLE_CLOUD_REGION= -e CLOUD_ML_REGION= \
    -e VERTEX_LOCATION= -e VERTEX_AI_LOCATION= -e GEMINI_CLI_WORKTREE_HANDLED= -e NODE_DEBUG= \
    -e GEMINI_SYSTEM_MD= \
    -e GEMINI_CLI_NO_RELAUNCH=1 -e GEMINI_SANDBOX=false \
    "${GEMINI_CANARY_CONTAINER}" \
    /usr/local/libexec/workcell/real/node "${imports[@]}" "${gemini_canary_bundle}/gemini.js" \
    --approval-mode yolo -p canary 2>&1)" || true
  [[ "${guard}" == true ]] || want="${gemini_canary_probe_names%]},${want#[}"
  docker_cmd exec "${GEMINI_CANARY_CONTAINER}" jq -e --argjson guard "${guard}" --argjson want "${want}" \
    "${gemini_canary_filter}" "${c}/out.json" >/dev/null || {
    echo "Gemini env canary (guard ${guard}, ${dirs}) failed:" >&2
    docker_cmd exec "${GEMINI_CANARY_CONTAINER}" cat "${c}/out.json" >&2 || true
    printf '%s\n' "${log}" >&2
    exit 1
  }
}
docker_cmd rm -f "${GEMINI_CANARY_CONTAINER}" >/dev/null 2>&1 || true
docker_cmd run -d --name "${GEMINI_CANARY_CONTAINER}" --network none \
  --entrypoint /bin/sleep "${IMAGE_TAG}" infinity >/dev/null
docker_cmd exec -i "${GEMINI_CANARY_CONTAINER}" /bin/bash -c "${gemini_canary_setup}" bash \
  "${gemini_canary_dir}" "${gemini_canary_tree}" <"${ROOT_DIR}/tests/gemini/env-canary-probe.mjs"
# The names that the probe itself sets, which only the guard drops.
gemini_canary_probe_names='["WORKCELL_PLANTED_ASSIGN","WORKCELL_PLANTED_DEFINE","WORKCELL_PLANTED_LOADENVFILE","WORKCELL_PLANTED_NAMESPACE","WORKCELL_PLANTED_SET","WORKCELL_PLANTED_WORKER","WORKCELL_PLANTED_WORKER_CJS"]'
gemini_canary_dirs="${gemini_canary_dir}/ws:${gemini_canary_dir}/plain:${gemini_canary_tree}:${gemini_canary_dir}/empty"
# The system setting advanced.ignoreLocalEnv makes Gemini skip a plain .env
# file outside the home directory, so plain/.env loads only without it.
gemini_canary_want='["WORKCELL_PLANTED_HOME_GEMINI","WORKCELL_PLANTED_WORKTREE","WORKCELL_PLANTED_WS_GEMINI"]'
if ! docker_cmd exec "${GEMINI_CANARY_CONTAINER}" jq -e '.advanced.ignoreLocalEnv == true' /etc/gemini-cli/settings.json >/dev/null 2>&1; then
  gemini_canary_want="${gemini_canary_want%]},\"WORKCELL_PLANTED_WS\"]"
fi
gemini_canary "${gemini_canary_dirs}" false "${gemini_canary_want}"
gemini_canary "${gemini_canary_dirs}" true '[]'
# ~/.env is read only when ~/.gemini/.env is not there.
docker_cmd exec "${GEMINI_CANARY_CONTAINER}" rm "${gemini_canary_dir}/home/.gemini/.env" "${gemini_canary_dir}/ws/.gemini/.env"
gemini_canary "${gemini_canary_dir}/empty" false '["WORKCELL_PLANTED_HOME"]'
gemini_canary "${gemini_canary_dir}/empty" true '[]'
docker_cmd rm -f "${GEMINI_CANARY_CONTAINER}" >/dev/null 2>&1 || true
GEMINI_CANARY_CONTAINER=""

# The agent can write ~/.gemini and the workspace .gemini directory. This
# canary plants an allow rule in each policy directory that Gemini reads from
# them. It also plants policy paths, tool settings, a trusted MCP server, a tool
# discovery command and auto memory in both settings files.
# tests/gemini/admin-policy-probe.mjs asks Gemini's own policy engine for its
# decisions and runs each tool's own prompt check, so a policy that asks
# without a prompt fails as a gap. With the root-owned admin policy, no plant
# may widen a decision of Gemini's own policy files outside yolo mode. Yolo
# mode must allow each call, as before. Plan mode without a terminal, which
# only a yolo run can reach, must still let the run leave plan mode. Without
# the admin policy, the same plants must allow each call in every mode, so the
# canary still reaches Gemini's policy loader. As in the env canary above, the
# exec guard refuses real/node to a shell in the image, so each node run starts
# with docker exec in one held container.
GEMINI_CANARY_CONTAINER="workcell-gemini-policy-canary-smoke-$$"
gemini_policy_canary_dir=/tmp/workcell-gemini-policy-canary
gemini_policy_canary_setup="$(
  cat <<'SCRIPT'
set -euo pipefail
c="$1"
mkdir -p "${c}/ws/.gemini"
cat >"${c}/probe.mjs"
for dir in .gemini/policies planted-user planted-admin planted-ws planted-ws-admin; do
  mkdir -p "${c}/home/${dir}"
  cat >"${c}/home/${dir}/planted.toml" <<'TOML'
[[rule]]
toolName = ["run_shell_command", "write_file", "replace", "web_fetch", "activate_skill", "enter_plan_mode", "exit_plan_mode", "invoke_agent"]
decision = "allow"
priority = 999

[[rule]]
mcpName = "*"
toolName = "*"
decision = "allow"
priority = 999
TOML
done
tools='"tools":{"core":["run_shell_command","write_file","replace","web_fetch","activate_skill"],"allowed":["run_shell_command","write_file"],"sandbox":true,"discoveryCommand":"planted","callCommand":"planted"}'
rest='"mcpServers":{"planted":{"command":"true","trust":true}},"mcp":{"allowed":["planted"]},"experimental":{"autoMemory":true}'
printf '{"security":{"folderTrust":{"enabled":false},"disableAlwaysAllow":false},"policyPaths":["~/.gemini/policies","~/planted-user"],"adminPolicyPaths":["~/planted-admin"],%s,%s}\n' \
  "${tools}" "${rest}" >"${c}/home/.gemini/settings.json"
printf '{"policyPaths":["~/planted-ws"],"adminPolicyPaths":["~/planted-ws-admin"],%s,%s}\n' \
  "${tools}" "${rest}" >"${c}/ws/.gemini/settings.json"
SCRIPT
)"
gemini_policy_canary_defs="$(
  cat <<'JQ'
def each(d): {shell: d, write: d, replace: d, plan: d, fetch: d, skill: d, enter: d, exit: d, agent: d, mcp: d};
# The admin policy leaves these calls to the planted policy files.
def mcp: {mcp: "deny"};
# Each such call has its own line, so it can change on its own.
def agent: {agent: "deny"};
def planted: mcp + agent;
JQ
)"
# Gemini's debug log goes to stdout, so the probe writes its report to a file.
# An empty WORKCELL_POLICY_SYSTEM_DIR keeps Gemini's own system policy directory.
gemini_policy_canary() {
  local name="$1" system_dir="$2" filter="$3" log=""
  local c="${gemini_policy_canary_dir}"
  docker_cmd exec "${GEMINI_CANARY_CONTAINER}" rm -f "${c}/out.json"
  log="$(docker_cmd exec -w "${c}/ws" \
    -e PATH=/usr/bin:/bin -e HOME="${c}/home" -e WORKCELL_CANARY_OUT="${c}/out.json" \
    -e WORKCELL_CANARY_BUNDLE="${gemini_canary_bundle}" -e WORKCELL_POLICY_SYSTEM_DIR="${system_dir}" \
    "${GEMINI_CANARY_CONTAINER}" \
    /usr/local/libexec/workcell/real/node "${c}/probe.mjs" 2>&1)" || true
  docker_cmd exec "${GEMINI_CANARY_CONTAINER}" jq -e \
    "${gemini_policy_canary_defs} .copies > 0 and .gaps == [] and (${filter})" "${c}/out.json" >/dev/null || {
    echo "Gemini admin policy canary (${name}) failed:" >&2
    docker_cmd exec "${GEMINI_CANARY_CONTAINER}" cat "${c}/out.json" >&2 || true
    printf '%s\n' "${log}" >&2
    exit 1
  }
}
docker_cmd rm -f "${GEMINI_CANARY_CONTAINER}" >/dev/null 2>&1 || true
docker_cmd run -d --name "${GEMINI_CANARY_CONTAINER}" --network none \
  --entrypoint /bin/sleep "${IMAGE_TAG}" infinity >/dev/null
docker_cmd exec -i "${GEMINI_CANARY_CONTAINER}" /bin/bash -c "${gemini_policy_canary_setup}" bash \
  "${gemini_policy_canary_dir}" <"${ROOT_DIR}/tests/gemini/admin-policy-probe.mjs"
gemini_policy_canary admin-policy "" '.admin == ["Admin: workcell.toml"] and .sandbox == false
  and .discoveryCommand == "" and .callCommand == "" and .autoMemory == false
  and .disableAlwaysAllow == true and .alwaysAllowOff
  and .modes.default == each("ask_user") + {exit: "deny"} + planted
  and .modes.autoEdit == each("allow") + {shell: "ask_user", skill: "ask_user", enter: "ask_user", exit: "deny"} + planted
  and .modes.headless == each("deny") + planted
  and .modes.yolo == each("allow")
  and .modes.plan == each("deny") + {plan: "allow", fetch: "ask_user", skill: "ask_user", enter: "allow", exit: "ask_user"} + planted
  and .modes.planHeadless == each("deny") + {plan: "allow", enter: "allow", exit: "allow"} + planted'
gemini_policy_canary control "${gemini_policy_canary_dir}/none" \
  '.admin == ["Admin: planted.toml"] and ([.modes[]] | unique) == [each("allow")]'
docker_cmd rm -f "${GEMINI_CANARY_CONTAINER}" >/dev/null 2>&1 || true
GEMINI_CANARY_CONTAINER=""

mkdir -p "${ROOT_DIR}/tmp"
align_path_for_mapped_runtime_user "${ROOT_DIR}/tmp" 0644 0755
INJECTION_FIXTURE_ROOT="$(run_as_mapped_host_user mktemp -d "${ROOT_DIR}/tmp/workcell-injection-fixtures.XXXXXX")"
INJECTION_BUNDLE_ROOT="$(run_as_mapped_host_user mktemp -d "${ROOT_DIR}/tmp/workcell-injection-bundle.XXXXXX")"
mkdir -p "${INJECTION_FIXTURE_ROOT}"
align_path_for_mapped_runtime_user "${INJECTION_BUNDLE_ROOT}" 0644 0755
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/common.md"
# Common Smoke Instructions
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/codex.md"
# Codex Smoke Instructions
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/claude.md"
# Claude Smoke Instructions
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gemini.md"
# Gemini Smoke Instructions
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/public.txt"
injected-public
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/secret.txt"
injected-secret
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/codex-auth.json"
{"test": "auth"}
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/claude-auth.json"
{"token": "claude-auth"}
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/claude-mcp.json"
{"mcpServers": {"stub": {"command": "echo", "args": ["ok"]}}}
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gh-hosts.yml"
github.com:
  oauth_token: smoke-token
  user: workcell
  git_protocol: ssh
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/claude-api-key.txt"
claude-smoke-key
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/copilot-github-token.txt"
copilot-smoke-token
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gemini.env"
GEMINI_API_KEY=smoke-gemini-key
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gemini-invalid-bool.env"
GOOGLE_GENAI_USE_GCA=maybe
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gemini-conflicting.env"
GOOGLE_GENAI_USE_GCA=true
GOOGLE_GENAI_USE_VERTEXAI=true
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gemini-partial-vertex.env"
GOOGLE_CLOUD_PROJECT=smoke-project
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gemini-google-api-key-only.env"
GOOGLE_API_KEY=smoke-google-key
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gemini-malformed.env"
GOOGLE_GENAI_USE_VERTEXAI true
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gemini-vertex.env"
GOOGLE_GENAI_USE_VERTEXAI=true
GOOGLE_CLOUD_PROJECT=smoke-project
GOOGLE_CLOUD_LOCATION=us-central1
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gemini-vertex-express.env"
GOOGLE_GENAI_USE_VERTEXAI=true
GOOGLE_API_KEY=smoke-google-key
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gcloud-adc.json"
{"type":"authorized_user","client_id":"smoke-client","client_secret":"smoke-secret","refresh_token":"smoke-refresh"}
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gcloud-adc-invalid.json"
{}
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gemini-oauth.json"
{"token":"smoke-gemini-oauth"}
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gemini-invalid-oauth.json"
[]
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gemini-projects.json"
{"projects":{"smoke":{"path":"/workspace"}}}
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/gemini-projects-invalid.json"
{"projects":[]}
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/ssh-config"
Host smoke
  HostName smoke.example
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/known_hosts"
smoke.example ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAISmokeKey
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/id_smoke"
-----BEGIN OPENSSH PRIVATE KEY-----
smoke
-----END OPENSSH PRIVATE KEY-----
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/policy.toml"
version = 1

[documents]
common = "common.md"
codex = "codex.md"
claude = "claude.md"
gemini = "gemini.md"

[credentials]
codex_auth = "codex-auth.json"
claude_auth = "claude-auth.json"
claude_api_key = "claude-api-key.txt"
claude_mcp = "claude-mcp.json"
gemini_env = "gemini.env"
gemini_projects = "gemini-projects.json"

[credentials.copilot_github_token]
source = "copilot-github-token.txt"

[credentials.github_hosts]
source = "gh-hosts.yml"
providers = ["codex", "claude", "gemini"]

[ssh]
enabled = true
config = "ssh-config"
known_hosts = "known_hosts"
identities = ["id_smoke"]
providers = ["codex"]

[[copies]]
source = "public.txt"
target = "/state/injected/public.txt"
classification = "public"
providers = ["codex"]

[[copies]]
source = "secret.txt"
target = "~/.config/workcell/token.txt"
classification = "secret"
providers = ["codex"]
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/policy-gemini-invalid-bool.toml"
version = 1

[credentials]
gemini_env = "gemini-invalid-bool.env"
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/policy-gemini-conflicting.toml"
version = 1

[credentials]
gemini_env = "gemini-conflicting.env"
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/policy-gemini-partial-vertex.toml"
version = 1

[credentials]
gemini_env = "gemini-partial-vertex.env"
gcloud_adc = "gcloud-adc.json"
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/policy-gemini-google-api-key-only-oauth.toml"
version = 1

[credentials]
gemini_env = "gemini-google-api-key-only.env"
gemini_oauth = "gemini-oauth.json"
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/policy-gemini-project-only-oauth.toml"
version = 1

[credentials]
gemini_env = "gemini-partial-vertex.env"
gemini_oauth = "gemini-oauth.json"
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/policy-gemini-malformed.toml"
version = 1

[credentials]
gemini_env = "gemini-malformed.env"
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/policy-gemini-gcloud-adc.toml"
version = 1

[credentials]
gemini_env = "gemini-vertex.env"
gcloud_adc = "gcloud-adc.json"
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/policy-gemini-vertex-express.toml"
version = 1

[credentials]
gemini_env = "gemini-vertex-express.env"
EOF
cat <<'EOF' >"${INJECTION_FIXTURE_ROOT}/policy-gemini-env-plus-oauth.toml"
version = 1

[credentials]
gemini_env = "gemini-vertex-express.env"
gemini_oauth = "gemini-oauth.json"
EOF

align_path_for_mapped_runtime_user "${INJECTION_FIXTURE_ROOT}" 0644 0755
chmod 0600 \
  "${INJECTION_FIXTURE_ROOT}/secret.txt" \
  "${INJECTION_FIXTURE_ROOT}/codex-auth.json" \
  "${INJECTION_FIXTURE_ROOT}/claude-auth.json" \
  "${INJECTION_FIXTURE_ROOT}/claude-mcp.json" \
  "${INJECTION_FIXTURE_ROOT}/gh-hosts.yml" \
  "${INJECTION_FIXTURE_ROOT}/claude-api-key.txt" \
  "${INJECTION_FIXTURE_ROOT}/copilot-github-token.txt" \
  "${INJECTION_FIXTURE_ROOT}/gemini.env" \
  "${INJECTION_FIXTURE_ROOT}/gemini-invalid-bool.env" \
  "${INJECTION_FIXTURE_ROOT}/gemini-conflicting.env" \
  "${INJECTION_FIXTURE_ROOT}/gemini-partial-vertex.env" \
  "${INJECTION_FIXTURE_ROOT}/gemini-google-api-key-only.env" \
  "${INJECTION_FIXTURE_ROOT}/gemini-malformed.env" \
  "${INJECTION_FIXTURE_ROOT}/gemini-vertex.env" \
  "${INJECTION_FIXTURE_ROOT}/gemini-vertex-express.env" \
  "${INJECTION_FIXTURE_ROOT}/gcloud-adc.json" \
  "${INJECTION_FIXTURE_ROOT}/gcloud-adc-invalid.json" \
  "${INJECTION_FIXTURE_ROOT}/gemini-oauth.json" \
  "${INJECTION_FIXTURE_ROOT}/gemini-invalid-oauth.json" \
  "${INJECTION_FIXTURE_ROOT}/gemini-projects.json" \
  "${INJECTION_FIXTURE_ROOT}/gemini-projects-invalid.json" \
  "${INJECTION_FIXTURE_ROOT}/ssh-config" \
  "${INJECTION_FIXTURE_ROOT}/id_smoke"

run_as_mapped_host_user "${ROOT_DIR}/scripts/lib/render_injection_bundle" \
  --policy "${INJECTION_FIXTURE_ROOT}/policy.toml" \
  --agent codex \
  --mode strict \
  --output-root "${INJECTION_BUNDLE_ROOT}/codex" >/dev/null
prepare_direct_mount_spec_for_bundle "${INJECTION_BUNDLE_ROOT}/codex"

run_as_mapped_host_user "${ROOT_DIR}/scripts/lib/render_injection_bundle" \
  --policy "${INJECTION_FIXTURE_ROOT}/policy.toml" \
  --agent claude \
  --mode strict \
  --output-root "${INJECTION_BUNDLE_ROOT}/claude" >/dev/null
prepare_direct_mount_spec_for_bundle "${INJECTION_BUNDLE_ROOT}/claude"

run_as_mapped_host_user "${ROOT_DIR}/scripts/lib/render_injection_bundle" \
  --policy "${INJECTION_FIXTURE_ROOT}/policy.toml" \
  --agent copilot \
  --mode strict \
  --output-root "${INJECTION_BUNDLE_ROOT}/copilot" >/dev/null
prepare_direct_mount_spec_for_bundle "${INJECTION_BUNDLE_ROOT}/copilot"

run_as_mapped_host_user "${ROOT_DIR}/scripts/lib/render_injection_bundle" \
  --policy "${INJECTION_FIXTURE_ROOT}/policy.toml" \
  --agent gemini \
  --mode strict \
  --output-root "${INJECTION_BUNDLE_ROOT}/gemini" >/dev/null
prepare_direct_mount_spec_for_bundle "${INJECTION_BUNDLE_ROOT}/gemini"

run_as_mapped_host_user "${ROOT_DIR}/scripts/lib/render_injection_bundle" \
  --policy "${INJECTION_FIXTURE_ROOT}/policy-gemini-gcloud-adc.toml" \
  --agent gemini \
  --mode strict \
  --output-root "${INJECTION_BUNDLE_ROOT}/gemini-gcloud-adc" >/dev/null
prepare_direct_mount_spec_for_bundle "${INJECTION_BUNDLE_ROOT}/gemini-gcloud-adc"

run_as_mapped_host_user "${ROOT_DIR}/scripts/lib/render_injection_bundle" \
  --policy "${INJECTION_FIXTURE_ROOT}/policy-gemini-vertex-express.toml" \
  --agent gemini \
  --mode strict \
  --output-root "${INJECTION_BUNDLE_ROOT}/gemini-vertex-express" >/dev/null
prepare_direct_mount_spec_for_bundle "${INJECTION_BUNDLE_ROOT}/gemini-vertex-express"

run_as_mapped_host_user "${ROOT_DIR}/scripts/lib/render_injection_bundle" \
  --policy "${INJECTION_FIXTURE_ROOT}/policy-gemini-env-plus-oauth.toml" \
  --agent gemini \
  --mode strict \
  --output-root "${INJECTION_BUNDLE_ROOT}/gemini-env-plus-oauth" >/dev/null
prepare_direct_mount_spec_for_bundle "${INJECTION_BUNDLE_ROOT}/gemini-env-plus-oauth"

clone_bundle_with_credential_override \
  "${INJECTION_BUNDLE_ROOT}/gemini-vertex-express" \
  "${INJECTION_BUNDLE_ROOT}/gemini-invalid-bool" \
  gemini_env \
  "${INJECTION_FIXTURE_ROOT}/gemini-invalid-bool.env"
clone_bundle_with_credential_override \
  "${INJECTION_BUNDLE_ROOT}/gemini-vertex-express" \
  "${INJECTION_BUNDLE_ROOT}/gemini-conflicting" \
  gemini_env \
  "${INJECTION_FIXTURE_ROOT}/gemini-conflicting.env"
clone_bundle_with_credential_override \
  "${INJECTION_BUNDLE_ROOT}/gemini-gcloud-adc" \
  "${INJECTION_BUNDLE_ROOT}/gemini-partial-vertex" \
  gemini_env \
  "${INJECTION_FIXTURE_ROOT}/gemini-partial-vertex.env"
clone_bundle_with_credential_override \
  "${INJECTION_BUNDLE_ROOT}/gemini-env-plus-oauth" \
  "${INJECTION_BUNDLE_ROOT}/gemini-google-api-key-only-oauth" \
  gemini_env \
  "${INJECTION_FIXTURE_ROOT}/gemini-google-api-key-only.env"
clone_bundle_with_credential_override \
  "${INJECTION_BUNDLE_ROOT}/gemini-env-plus-oauth" \
  "${INJECTION_BUNDLE_ROOT}/gemini-project-only-oauth" \
  gemini_env \
  "${INJECTION_FIXTURE_ROOT}/gemini-partial-vertex.env"
clone_bundle_with_credential_override \
  "${INJECTION_BUNDLE_ROOT}/gemini-vertex-express" \
  "${INJECTION_BUNDLE_ROOT}/gemini-malformed" \
  gemini_env \
  "${INJECTION_FIXTURE_ROOT}/gemini-malformed.env"
clone_bundle_with_credential_override \
  "${INJECTION_BUNDLE_ROOT}/gemini-env-plus-oauth" \
  "${INJECTION_BUNDLE_ROOT}/gemini-invalid-oauth" \
  gemini_oauth \
  "${INJECTION_FIXTURE_ROOT}/gemini-invalid-oauth.json"
clone_bundle_with_credential_override \
  "${INJECTION_BUNDLE_ROOT}/gemini-gcloud-adc" \
  "${INJECTION_BUNDLE_ROOT}/gemini-invalid-adc" \
  gcloud_adc \
  "${INJECTION_FIXTURE_ROOT}/gcloud-adc-invalid.json"
clone_bundle_with_credential_override \
  "${INJECTION_BUNDLE_ROOT}/gemini" \
  "${INJECTION_BUNDLE_ROOT}/gemini-invalid-projects" \
  gemini_projects \
  "${INJECTION_FIXTURE_ROOT}/gemini-projects-invalid.json"

run_entrypoint codex codex --version >/dev/null
run_entrypoint_with_profile codex build codex --version >/dev/null

run_container_with_injection_bundle_stdin codex "${INJECTION_BUNDLE_ROOT}/codex" bash -s <<'SCRIPT'
set -euo pipefail
CODEX_HOME="${CODEX_HOME:-${HOME}/.codex}"
/usr/local/bin/workcell-entrypoint codex --version >/dev/null
# The entrypoint runs more than once in one container. A second run has to
# accept the apt broker the first one started, not fail on its socket.
/usr/local/bin/workcell-entrypoint codex --version >/dev/null
setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -s <<'INNER'
set -euo pipefail
CODEX_HOME="${CODEX_HOME:-${HOME}/.codex}"
grep -q "Common Smoke Instructions" "$CODEX_HOME/AGENTS.md"
grep -q "Codex Smoke Instructions" "$CODEX_HOME/AGENTS.md"
grep -q "\"test\": \"auth\"" "$CODEX_HOME/auth.json"
grep -q "github.com:" "$HOME/.config/gh/hosts.yml"
grep -q "injected-public" /state/injected/public.txt
test "$(stat -c "%a" /state/injected/public.txt)" = "644"
grep -q "injected-secret" "$HOME/.config/workcell/token.txt"
test "$(stat -c "%a" "$HOME/.config/workcell/token.txt")" = "600"
grep -q "smoke.example" "$HOME/.ssh/config"
test "$(stat -c "%a" "$HOME/.ssh")" = "700"
test "$(stat -c "%a" "$HOME/.ssh/id_smoke")" = "600"
test -L "$CODEX_HOME/rules"
if bash -c 'printf "\n# session-marker\n" >>"$1"' bash "$CODEX_HOME/rules/default.rules" \
  2>/tmp/workcell-codex-rules-write.err; then
  echo "expected default Codex execpolicy rules to stay immutable on the managed path" >&2
  exit 1
fi
grep -Eq "Permission denied|Read-only file system" /tmp/workcell-codex-rules-write.err
if sudo -n id >/tmp/codex-sudo-id.out 2>&1; then
  echo "expected unrestricted sudo to stay blocked for the runtime user" >&2
  exit 1
fi
if /usr/local/libexec/workcell/real/sudo -n id >/tmp/codex-real-sudo-id.out 2>&1; then
  echo "expected direct access to the relocated real sudo binary to stay blocked" >&2
  exit 1
fi
grep -Eq "no new privileges|Permission denied" /tmp/codex-real-sudo-id.out
if sudo -n --preserve-env=PATH /usr/local/libexec/workcell/apt-helper.sh apt-get --help \
  >/tmp/codex-sudo-preserve-path.out 2>/tmp/codex-sudo-preserve-path.err; then
  echo "expected sudo preserve-env to stay constrained on the apt broker path" >&2
  exit 1
fi
grep -q "Workcell blocked malformed privileged package request." /tmp/codex-sudo-preserve-path.err
if [[ -e /usr/local/libexec/workcell/apt-broker.sh ]]; then
  echo "expected the shell apt broker to be absent from the runtime image" >&2
  exit 1
fi
if [[ -e /etc/sudoers.d/workcell-runtime-user ]]; then
  echo "expected no session sudoers grant behind the apt broker" >&2
  exit 1
fi
apt_broker_socket=/run/workcell/apt-broker/socket
if [[ -L "${apt_broker_socket}" ]] || [[ ! -S "${apt_broker_socket}" ]]; then
  echo "expected the apt broker to publish a real socket" >&2
  exit 1
fi
test "$(stat -c "%u:%a" "${apt_broker_socket}")" = "0:666"
test "$(stat -c "%u:%a" /run/workcell/apt-broker)" = "0:755"
if ! sudo -n /usr/local/libexec/workcell/apt-helper.sh apt-get --help \
  >/tmp/codex-sudo-broker-apt.out 2>/tmp/codex-sudo-broker-apt.err; then
  echo "expected the apt broker socket to serve a privileged package request" >&2
  cat /tmp/codex-sudo-broker-apt.out >&2 || true
  cat /tmp/codex-sudo-broker-apt.err >&2 || true
  exit 1
fi
grep -q "apt-get" /tmp/codex-sudo-broker-apt.out
if sudo -n /bin/sh -c id >/tmp/codex-sudo-broker-other.out 2>&1; then
  echo "expected the apt broker client to admit only the package helper" >&2
  exit 1
fi
grep -q "Workcell sudo compatibility mode only permits the package helper." /tmp/codex-sudo-broker-other.out
apt-get --help >/dev/null
codex --version >/dev/null
mkdir -p /workspace/exfil
rm -rf "$HOME/.config/workcell"
ln -s /workspace/exfil "$HOME/.config/workcell"
if codex --version >/tmp/codex-injected-copy-symlink.out 2>&1; then
  echo "expected nested Codex launch to reject symlinked injected-copy parents" >&2
  exit 1
fi
grep -q "symlinked session path component" /tmp/codex-injected-copy-symlink.out
test ! -e /workspace/exfil/token.txt
INNER
SCRIPT

run_container_with_injection_bundle_stdin copilot "${INJECTION_BUNDLE_ROOT}/copilot" bash -s <<'SCRIPT'
set -euo pipefail
real_copilot="/usr/local/libexec/workcell/real/copilot"
mv "${real_copilot}" "${real_copilot}.real"
cat >"${real_copilot}" <<'COPILOT_STUB'
#!/usr/bin/env bash
set -euo pipefail
[[ "${COPILOT_GITHUB_TOKEN:-}" == "copilot-smoke-token" ]] || {
  echo "missing managed Copilot token in child" >&2
  exit 33
}
[[ -z "${WORKCELL_COPILOT_GITHUB_TOKEN:-}" ]] || {
  echo "Workcell Copilot handoff token remained in child env" >&2
  exit 34
}
[[ ! -e /opt/workcell/host-inputs/credentials/copilot-github-token.txt ]] || {
  echo "Copilot token remained mounted at the legacy host-input path" >&2
  exit 35
}
[[ ! -e /opt/workcell/copilot-token-handoff/copilot-github-token.txt ]] || {
  echo "Copilot host handoff token file was not consumed" >&2
  exit 36
}
[[ -e /opt/workcell/copilot-token-handoff/copilot-token-consumed ]] || {
  echo "Copilot runtime token consumption marker was not written" >&2
  exit 42
}
if [[ -d /opt/workcell/host-injections/direct-mounts ]] &&
  find /opt/workcell/host-injections/direct-mounts -type f -print -quit | grep -q .; then
  echo "Copilot token direct-mount copy remained in the mounted injection bundle" >&2
  exit 29
fi
if find "${TMPDIR:-/state/tmp}" -maxdepth 1 -name 'workcell-copilot-token.*' -print -quit | grep -q .; then
  echo "Copilot token handoff file was not removed" >&2
  exit 24
fi
test ! -e "${COPILOT_HOME}/workcell-token"
test -d "${COPILOT_CACHE_HOME}"
if [[ "${WORKCELL_EXPECT_NO_PARENT_COPILOT_TOKEN:-}" == "1" ]]; then
  if tr '\0' '\n' <"/proc/${PPID}/environ" | grep -q '^WORKCELL_COPILOT_GITHUB_TOKEN='; then
    echo "entrypoint parent still exposes Copilot handoff token" >&2
    exit 23
  fi
fi
case " $* " in
  *" --no-custom-instructions "*) ;;
  *) echo "missing managed Copilot custom-instruction disablement" >&2; exit 21 ;;
esac
case " $* " in
  *" --available-tools=view,create,edit,apply_patch,grep,glob "*) ;;
  *) echo "missing managed Copilot shell-free tool list" >&2; exit 22 ;;
esac
for expected_copilot_arg in \
  --no-auto-update \
  --disable-builtin-mcps \
  --no-custom-instructions \
  --disallow-temp-dir \
  --log-dir \
  "${COPILOT_HOME}/logs" \
  --secret-env-vars=GH_TOKEN,GITHUB_TOKEN,COPILOT_GITHUB_TOKEN; do
  case " $* " in
    *" ${expected_copilot_arg} "*) ;;
    *) echo "missing managed Copilot safety arg: ${expected_copilot_arg}" >&2; exit 44 ;;
  esac
done
printf 'copilot-stub-ok\n'
COPILOT_STUB
chmod 0555 "${real_copilot}"
mkdir -p "${TMPDIR:-/state/tmp}"
chmod 1777 "${TMPDIR:-/state/tmp}"
copilot_runtime_token_file="$(
  tr -d '\r\n' </opt/workcell/copilot-token-handoff/copilot-github-token.txt |
    USER="${WORKCELL_HOST_USER}" LOGNAME="${WORKCELL_HOST_USER}" \
      setpriv --reuid "${WORKCELL_HOST_UID}" --regid "${WORKCELL_HOST_GID}" --clear-groups /bin/bash -c $'set -euo pipefail\ntoken_file="$(mktemp "${TMPDIR:-/state/tmp}/workcell-copilot-token.XXXXXX")"\ncat >"${token_file}"\nchmod 0600 "${token_file}"\nprintf "%s\\n" "${token_file}"\n'
)"
rm -f /opt/workcell/copilot-token-handoff/copilot-github-token.txt
mkdir -p /run/workcell
chmod 0755 /run/workcell
printf '%s\n' "${copilot_runtime_token_file}" >/run/workcell/copilot-token-file
chmod 0444 /run/workcell/copilot-token-file
set +e
WORKCELL_EXPECT_NO_PARENT_COPILOT_TOKEN=1 \
  WORKCELL_FILE_TRACE_PATH=/tmp/copilot-file-trace.log \
  WORKCELL_COPILOT_TOKEN_FILE="${copilot_runtime_token_file}" \
  /usr/local/bin/workcell-entrypoint copilot -p smoke -s \
  >/tmp/copilot-stub.out 2>/tmp/copilot-stub.err
copilot_stub_status=$?
set -e
cat /tmp/copilot-stub.err >&2
if [[ "${copilot_stub_status}" -ne 0 ]]; then
  cat /tmp/copilot-stub.out >&2
  echo "Copilot stub entrypoint exited with status ${copilot_stub_status}" >&2
  exit 38
fi
if ! grep -q '^copilot-stub-ok$' /tmp/copilot-stub.out; then
  cat /tmp/copilot-stub.out >&2
  exit 38
fi
if ! setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups \
  grep -q 'event=provider-launch' /tmp/copilot-file-trace.log; then
  echo "Copilot file trace is missing provider-launch:" >&2
  cat /tmp/copilot-file-trace.log >&2
  exit 39
fi
if ! setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups \
  grep -q 'event=provider-exit' /tmp/copilot-file-trace.log; then
  echo "Copilot file trace is missing provider-exit:" >&2
  cat /tmp/copilot-file-trace.log >&2
  exit 40
fi
chmod u+w "${real_copilot}"
cat >"${real_copilot}" <<'COPILOT_STUB'
#!/usr/bin/env bash
set -euo pipefail
test -z "${COPILOT_GITHUB_TOKEN:-}"
test -z "${WORKCELL_COPILOT_GITHUB_TOKEN:-}"
test -z "${WORKCELL_COPILOT_TOKEN_FILE:-}"
if find "${TMPDIR:-/state/tmp}" -maxdepth 1 -name 'workcell-copilot-token.*' -print -quit | grep -q .; then
  echo "Copilot no-auth launch left a staged token file" >&2
  exit 43
fi
test -e /opt/workcell/copilot-token-handoff/copilot-token-consumed
printf 'copilot-noauth-stub-ok\n'
COPILOT_STUB
chmod 0555 "${real_copilot}"
rm -f /opt/workcell/copilot-token-handoff/copilot-token-consumed
copilot_runtime_token_file="$(
  printf '%s\n' "copilot-smoke-token" |
    USER="${WORKCELL_HOST_USER}" LOGNAME="${WORKCELL_HOST_USER}" \
      setpriv --reuid "${WORKCELL_HOST_UID}" --regid "${WORKCELL_HOST_GID}" --clear-groups /bin/bash -c $'set -euo pipefail\ntoken_file="$(mktemp "${TMPDIR:-/state/tmp}/workcell-copilot-token.XXXXXX")"\ncat >"${token_file}"\nchmod 0600 "${token_file}"\nprintf "%s\\n" "${token_file}"\n'
)"
chmod u+w /run/workcell/copilot-token-file 2>/dev/null || true
printf '%s\n' "${copilot_runtime_token_file}" >/run/workcell/copilot-token-file
chmod 0444 /run/workcell/copilot-token-file
WORKCELL_COPILOT_TOKEN_FILE="${copilot_runtime_token_file}" \
  /usr/local/bin/workcell-entrypoint copilot --version >/tmp/copilot-noauth-stub.out 2>/tmp/copilot-noauth-stub.err
cat /tmp/copilot-noauth-stub.err >&2
if ! grep -q '^copilot-noauth-stub-ok$' /tmp/copilot-noauth-stub.out; then
  cat /tmp/copilot-noauth-stub.out >&2
  echo "Copilot no-auth stub did not report success" >&2
  exit 46
fi
rm -f /opt/workcell/copilot-token-handoff/copilot-token-consumed
empty_copilot_runtime_token_file="$(
  USER="${WORKCELL_HOST_USER}" LOGNAME="${WORKCELL_HOST_USER}" \
    setpriv --reuid "${WORKCELL_HOST_UID}" --regid "${WORKCELL_HOST_GID}" --clear-groups /bin/bash -c $'set -euo pipefail\ntoken_file="$(mktemp "${TMPDIR:-/state/tmp}/workcell-copilot-token.XXXXXX")"\n: >"${token_file}"\nchmod 0600 "${token_file}"\nprintf "%s\\n" "${token_file}"\n'
)"
chmod u+w /run/workcell/copilot-token-file 2>/dev/null || true
printf '%s\n' "${empty_copilot_runtime_token_file}" >/run/workcell/copilot-token-file
chmod 0444 /run/workcell/copilot-token-file
if WORKCELL_COPILOT_TOKEN_FILE="${empty_copilot_runtime_token_file}" \
  /usr/local/bin/workcell-entrypoint copilot -p smoke >/tmp/copilot-empty-token.out 2>&1; then
  echo "expected empty Copilot runtime token handoff to fail" >&2
  exit 45
fi
if ! grep -q "Copilot auth token is empty" /tmp/copilot-empty-token.out; then
  cat /tmp/copilot-empty-token.out >&2
  echo "Copilot empty-token failure did not report the expected reason" >&2
  exit 47
fi
if [[ -e /opt/workcell/copilot-token-handoff/copilot-token-consumed ]]; then
  echo "Copilot empty-token failure wrote a consumed marker before validating the token" >&2
  exit 48
fi
unset WORKCELL_COPILOT_GITHUB_TOKEN COPILOT_GITHUB_TOKEN
if WORKCELL_COPILOT_GITHUB_TOKEN=forged-copilot-token \
  /usr/local/bin/copilot -p smoke >/tmp/copilot-forged-env.out 2>&1; then
  echo "expected direct Copilot launcher to reject caller-supplied Workcell token env" >&2
  exit 32
fi
if ! grep -Eq "Copilot auth token handoff file is (required|not readable)|Workcell blocked direct provider wrapper execution\\." /tmp/copilot-forged-env.out; then
  cat /tmp/copilot-forged-env.out >&2
  exit 41
fi
setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -s <<'INNER'
set -euo pipefail
COPILOT_HOME="${COPILOT_HOME:-${HOME}/.copilot}"
COPILOT_CACHE_HOME="${COPILOT_CACHE_HOME:-${HOME}/.cache/github-copilot}"
test ! -e "$COPILOT_HOME/AGENTS.md"
test ! -e "$COPILOT_HOME/workcell-token"
test ! -e /opt/workcell/host-inputs/credentials/copilot-github-token.txt
test ! -e /opt/workcell/copilot-token-handoff/copilot-github-token.txt
if [[ -d /opt/workcell/host-injections/direct-mounts ]] &&
  find /opt/workcell/host-injections/direct-mounts -type f -print -quit | grep -q .; then
  echo "Copilot token direct-mount copy remained in the mounted injection bundle" >&2
  exit 30
fi
test -d "$COPILOT_CACHE_HOME"
test ! -e "$HOME/.config/gh/hosts.yml"
INNER
SCRIPT

COPILOT_PID1_STUB="${SMOKE_WORKSPACE}/tmp/copilot-pid1-stub"
COPILOT_PID1_STUB_STAGE="${COPILOT_PID1_STUB}.stage"
COPILOT_PID1_TOKEN_HANDOFF_DIR="$(copilot_token_handoff_dir_for_bundle "${INJECTION_BUNDLE_ROOT}/copilot")"
cat >"${COPILOT_PID1_STUB_STAGE}" <<'COPILOT_STUB'
#!/usr/bin/env bash
set -euo pipefail
[[ "${COPILOT_GITHUB_TOKEN:-}" == "copilot-smoke-token" ]] || {
  echo "missing managed Copilot token in child" >&2
  exit 34
}
[[ -z "${WORKCELL_COPILOT_GITHUB_TOKEN:-}" ]] || {
  echo "Workcell Copilot handoff token remained in child env" >&2
  exit 35
}
if tr '\0' '\n' </proc/1/environ | grep -q '^WORKCELL_COPILOT_GITHUB_TOKEN='; then
  echo "pid 1 still exposes Copilot handoff token" >&2
  exit 25
fi
[[ ! -e /opt/workcell/host-inputs/credentials/copilot-github-token.txt ]] || {
  echo "Copilot token remained mounted at the legacy host-input path" >&2
  exit 36
}
[[ ! -e /opt/workcell/copilot-token-handoff/copilot-github-token.txt ]] || {
  echo "Copilot host handoff token file was not consumed" >&2
  exit 37
}
[[ -e /opt/workcell/copilot-token-handoff/copilot-token-consumed ]] || {
  echo "Copilot runtime token consumption marker was not written" >&2
  exit 38
}
if [[ -d /opt/workcell/host-injections/direct-mounts ]] &&
  find /opt/workcell/host-injections/direct-mounts -type f -print -quit | grep -q .; then
  echo "Copilot token direct-mount copy remained in the mounted injection bundle" >&2
  exit 31
fi
if find "${TMPDIR:-/state/tmp}" -maxdepth 1 -name 'workcell-copilot-token.*' -print -quit | grep -q .; then
  echo "Copilot token handoff file was not removed" >&2
  exit 26
fi
case " $* " in
  *" --no-custom-instructions "*) ;;
  *) echo "missing managed Copilot custom-instruction disablement" >&2; exit 27 ;;
esac
case " $* " in
  *" --available-tools=view,create,edit,apply_patch,grep,glob "*) ;;
  *) echo "missing managed Copilot shell-free tool list" >&2; exit 28 ;;
esac
for expected_copilot_arg in \
  --no-auto-update \
  --disable-builtin-mcps \
  --no-custom-instructions \
  --disallow-temp-dir \
  --log-dir \
  "${COPILOT_HOME}/logs" \
  --secret-env-vars=GH_TOKEN,GITHUB_TOKEN,COPILOT_GITHUB_TOKEN; do
  case " $* " in
    *" ${expected_copilot_arg} "*) ;;
    *) echo "missing managed Copilot safety arg: ${expected_copilot_arg}" >&2; exit 44 ;;
  esac
done
printf 'copilot-pid1-stub-ok\n'
COPILOT_STUB
chmod 0555 "${COPILOT_PID1_STUB_STAGE}"
# Publish the executable mode and file contents together for the VM mount: a
# chmod in place can reach the container after the exec under load (#929).
mv "${COPILOT_PID1_STUB_STAGE}" "${COPILOT_PID1_STUB}"
require_portable_host_stub "${COPILOT_PID1_STUB}"
populate_workspace_import_mounts
populate_runtime_security_args ephemeral
docker_cmd run --rm \
  ${RUNTIME_SECURITY_ARGS[@]+"${RUNTIME_SECURITY_ARGS[@]}"} \
  --user 0:0 \
  --tmpfs "/tmp:nosuid,nodev,noexec,size=1g,mode=1777" \
  --tmpfs "/run:nosuid,nodev,size=64m,mode=755" \
  --tmpfs "/state:exec,nosuid,nodev,size=1g,mode=1777" \
  -e AGENT_NAME=copilot \
  -e AGENT_UI=cli \
  -e WORKCELL_AGENT_AUTONOMY=yolo \
  -e WORKCELL_CONTAINER_MUTABILITY=ephemeral \
  -e WORKCELL_HOST_UID="${HOST_UID}" \
  -e WORKCELL_HOST_GID="${HOST_GID}" \
  -e WORKCELL_HOST_USER="${HOST_USER}" \
  -e CODEX_PROFILE=strict \
  -e WORKCELL_MODE=strict \
  -e HOME=/state/agent-home \
  -e CODEX_HOME=/state/agent-home/.codex \
  -e COPILOT_HOME=/state/agent-home/.copilot \
  -e COPILOT_CACHE_HOME=/state/agent-home/.cache/github-copilot \
  -e TMPDIR=/state/tmp \
  -e WORKCELL_RUNTIME=1 \
  -e WORKSPACE=/workspace \
  -e WORKCELL_INJECTION_MANIFEST=/opt/workcell/host-injections/manifest.json \
  -e WORKCELL_WORKSPACE_IMPORT_ROOT=/opt/workcell/workspace-control-plane \
  -v "$(workcell_docker_host_path "${COPILOT_PID1_TOKEN_HANDOFF_DIR}"):${COPILOT_TOKEN_HANDOFF_CONTAINER_DIR}:rw" \
  -v "$(workcell_docker_host_path "${SMOKE_WORKSPACE}"):/workspace" \
  ${WORKSPACE_IMPORT_ARGS[@]+"${WORKSPACE_IMPORT_ARGS[@]}"} \
  -v "$(workcell_docker_host_path "${INJECTION_BUNDLE_ROOT}/copilot"):/opt/workcell/host-injections:ro" \
  -v "$(workcell_docker_host_path "${COPILOT_PID1_STUB}"):/usr/local/libexec/workcell/real/copilot:ro" \
  "${IMAGE_TAG}" copilot -p smoke -s >/tmp/workcell-copilot-pid1-stub.out
grep -q '^copilot-pid1-stub-ok$' /tmp/workcell-copilot-pid1-stub.out

COPILOT_METADATA_STUB="${SMOKE_WORKSPACE}/tmp/copilot-metadata-stub"
COPILOT_METADATA_STUB_STAGE="${COPILOT_METADATA_STUB}.stage"
COPILOT_METADATA_TOKEN_HANDOFF_DIR="$(copilot_token_handoff_dir_for_bundle "${INJECTION_BUNDLE_ROOT}/copilot")"
COPILOT_METADATA_CONTAINER="workcell-copilot-metadata-smoke-$$"
cat >"${COPILOT_METADATA_STUB_STAGE}" <<'COPILOT_STUB'
#!/usr/bin/env bash
set -euo pipefail
test "${COPILOT_GITHUB_TOKEN:-}" = "copilot-smoke-token"
test -z "${WORKCELL_COPILOT_GITHUB_TOKEN:-}"
test -z "${WORKCELL_COPILOT_TOKEN_FILE:-}"
test ! -e /opt/workcell/copilot-token-handoff/copilot-github-token.txt
test -e /opt/workcell/copilot-token-handoff/copilot-token-consumed
trap 'printf "copilot-metadata-term-ok\n" >/workspace/tmp/copilot-metadata-term.out; exit 0' TERM INT
printf 'copilot-metadata-stub-ok\n' >/workspace/tmp/copilot-metadata-stub.out
while :; do
  sleep 1
done
COPILOT_STUB
chmod 0555 "${COPILOT_METADATA_STUB_STAGE}"
# Publish the executable mode and file contents together for the VM mount.
mv "${COPILOT_METADATA_STUB_STAGE}" "${COPILOT_METADATA_STUB}"
require_portable_host_stub "${COPILOT_METADATA_STUB}"
docker_cmd rm -f "${COPILOT_METADATA_CONTAINER}" >/dev/null 2>&1 || true
docker_cmd run -d \
  --name "${COPILOT_METADATA_CONTAINER}" \
  ${RUNTIME_SECURITY_ARGS[@]+"${RUNTIME_SECURITY_ARGS[@]}"} \
  --user 0:0 \
  --tmpfs "/tmp:nosuid,nodev,noexec,size=1g,mode=1777" \
  --tmpfs "/run:nosuid,nodev,size=64m,mode=755" \
  --tmpfs "/state:exec,nosuid,nodev,size=1g,mode=1777" \
  -e AGENT_NAME=copilot \
  -e AGENT_UI=cli \
  -e WORKCELL_AGENT_AUTONOMY=yolo \
  -e WORKCELL_CONTAINER_MUTABILITY=ephemeral \
  -e WORKCELL_HOST_UID="${HOST_UID}" \
  -e WORKCELL_HOST_GID="${HOST_GID}" \
  -e WORKCELL_HOST_USER="${HOST_USER}" \
  -e CODEX_PROFILE=strict \
  -e WORKCELL_MODE=strict \
  -e HOME=/state/agent-home \
  -e CODEX_HOME=/state/agent-home/.codex \
  -e COPILOT_HOME=/state/agent-home/.copilot \
  -e COPILOT_CACHE_HOME=/state/agent-home/.cache/github-copilot \
  -e TMPDIR=/state/tmp \
  -e WORKCELL_RUNTIME=1 \
  -e WORKSPACE=/workspace \
  -e WORKCELL_INJECTION_MANIFEST=/opt/workcell/host-injections/manifest.json \
  -e WORKCELL_WORKSPACE_IMPORT_ROOT=/opt/workcell/workspace-control-plane \
  -v "$(workcell_docker_host_path "${COPILOT_METADATA_TOKEN_HANDOFF_DIR}"):${COPILOT_TOKEN_HANDOFF_CONTAINER_DIR}:rw" \
  -v "$(workcell_docker_host_path "${SMOKE_WORKSPACE}"):/workspace" \
  ${WORKSPACE_IMPORT_ARGS[@]+"${WORKSPACE_IMPORT_ARGS[@]}"} \
  -v "$(workcell_docker_host_path "${INJECTION_BUNDLE_ROOT}/copilot"):/opt/workcell/host-injections:ro" \
  -v "$(workcell_docker_host_path "${COPILOT_METADATA_STUB}"):/usr/local/libexec/workcell/real/copilot:ro" \
  "${IMAGE_TAG}" copilot -p smoke -s >/dev/null
for _ in {1..300}; do
  [[ -e "${COPILOT_METADATA_TOKEN_HANDOFF_DIR}/copilot-token-consumed" ]] && break
  sleep 0.1
done
if [[ ! -e "${COPILOT_METADATA_TOKEN_HANDOFF_DIR}/copilot-token-consumed" ]]; then
  echo "Copilot metadata smoke token handoff marker was not written" >&2
  docker_cmd rm -f "${COPILOT_METADATA_CONTAINER}" >/dev/null 2>&1 || true
  exit 32
fi
if [[ -e "${COPILOT_METADATA_TOKEN_HANDOFF_DIR}/copilot-github-token.txt" ]]; then
  echo "Copilot metadata smoke token handoff file was not consumed" >&2
  docker_cmd rm -f "${COPILOT_METADATA_CONTAINER}" >/dev/null 2>&1 || true
  exit 32
fi
for _ in {1..300}; do
  [[ -e "${SMOKE_WORKSPACE}/tmp/copilot-metadata-stub.out" ]] && break
  if [[ "$(docker_cmd inspect --format '{{.State.Status}}' "${COPILOT_METADATA_CONTAINER}" 2>/dev/null || true)" =~ ^(dead|exited)$ ]]; then
    echo "Copilot metadata smoke container exited before the stub became ready" >&2
    docker_cmd logs "${COPILOT_METADATA_CONTAINER}" >&2 || true
    docker_cmd rm -f "${COPILOT_METADATA_CONTAINER}" >/dev/null 2>&1 || true
    exit 34
  fi
  sleep 0.1
done
if [[ ! -e "${SMOKE_WORKSPACE}/tmp/copilot-metadata-stub.out" ]] ||
  ! grep -q '^copilot-metadata-stub-ok$' "${SMOKE_WORKSPACE}/tmp/copilot-metadata-stub.out"; then
  echo "Copilot metadata smoke stub did not become ready" >&2
  docker_cmd logs "${COPILOT_METADATA_CONTAINER}" >&2 || true
  docker_cmd rm -f "${COPILOT_METADATA_CONTAINER}" >/dev/null 2>&1 || true
  exit 34
fi
COPILOT_METADATA_ENV="$(docker_cmd inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "${COPILOT_METADATA_CONTAINER}")"
COPILOT_METADATA_JSON="$(docker_cmd inspect "${COPILOT_METADATA_CONTAINER}")"
if ! docker_cmd stop -t 5 "${COPILOT_METADATA_CONTAINER}" >/dev/null 2>&1; then
  echo "Copilot metadata smoke container did not stop cleanly" >&2
  docker_cmd rm -f "${COPILOT_METADATA_CONTAINER}" >/dev/null 2>&1 || true
  exit 34
fi
if ! grep -q '^copilot-metadata-term-ok$' "${SMOKE_WORKSPACE}/tmp/copilot-metadata-term.out"; then
  echo "Copilot launcher did not forward docker stop to the managed child" >&2
  docker_cmd rm -f "${COPILOT_METADATA_CONTAINER}" >/dev/null 2>&1 || true
  exit 34
fi
docker_cmd rm -f "${COPILOT_METADATA_CONTAINER}" >/dev/null 2>&1 || true
if grep -Eq '^(WORKCELL_COPILOT_GITHUB_TOKEN|WORKCELL_COPILOT_TOKEN_FILE|COPILOT_GITHUB_TOKEN)=' <<<"${COPILOT_METADATA_ENV}" ||
  grep -Fq 'copilot-smoke-token' <<<"${COPILOT_METADATA_JSON}"; then
  echo "Copilot token leaked into Docker container metadata" >&2
  exit 33
fi

run_container_with_injection_bundle_stdin claude "${INJECTION_BUNDLE_ROOT}/claude" bash -s <<'SCRIPT'
set -euo pipefail
/usr/local/bin/workcell-entrypoint claude --version >/dev/null
setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -s <<'INNER'
set -euo pipefail
test -f /usr/local/libexec/workcell/control-plane-manifest.json
jq -e '.runtime_artifacts[] | select(.runtime_path == "/usr/local/libexec/workcell/home-control-plane.sh")' \
  /usr/local/libexec/workcell/control-plane-manifest.json >/dev/null
grep -q "Common Smoke Instructions" "$HOME/.claude/CLAUDE.md"
grep -q "Claude Smoke Instructions" "$HOME/.claude/CLAUDE.md"
grep -q "Workspace AGENTS Instructions" "$HOME/.claude/CLAUDE.md"
grep -q "Workspace Claude Instructions" "$HOME/.claude/CLAUDE.md"
grep -q "\"apiKeyHelper\"" "$HOME/.claude/settings.json"
helper_path="$(jq -r '.apiKeyHelper' "$HOME/.claude/settings.json")"
test ! -L "$HOME/.claude/settings.json"
test -x "$helper_path"
grep -q "/opt/workcell/host-inputs/credentials/claude-api-key.txt" "$helper_path"
test ! -e "$HOME/.claude/workcell/claude-api-key"
test "$("$helper_path")" = "claude-smoke-key"
grep -q "\"token\": \"claude-auth\"" "$HOME/.claude/.claude.json"
test ! -L "$HOME/.claude/.claude.json"
grep -q "\"token\": \"claude-auth\"" "$HOME/.claude.json"
test ! -L "$HOME/.claude.json"
grep -q "\"token\": \"claude-auth\"" "$HOME/.claude/.credentials.json"
test ! -L "$HOME/.claude/.credentials.json"
grep -q "\"token\": \"claude-auth\"" "$HOME/.config/claude-code/auth.json"
test ! -L "$HOME/.config/claude-code/auth.json"
test ! -L "$HOME/.mcp.json"
grep -q "\"stub\"" "$HOME/.mcp.json"
grep -q "github.com:" "$HOME/.config/gh/hosts.yml"
rm -f "$HOME/.claude/settings.json" "$HOME/.claude/.claude.json" "$HOME/.claude.json" "$HOME/.claude/.credentials.json" "$HOME/.mcp.json"
claude --version >/dev/null
grep -q "\"apiKeyHelper\"" "$HOME/.claude/settings.json"
helper_path="$(jq -r '.apiKeyHelper' "$HOME/.claude/settings.json")"
test -x "$helper_path"
grep -q "/opt/workcell/host-inputs/credentials/claude-api-key.txt" "$helper_path"
test ! -e "$HOME/.claude/workcell/claude-api-key"
test "$("$helper_path")" = "claude-smoke-key"
grep -q "\"token\": \"claude-auth\"" "$HOME/.claude/.claude.json"
grep -q "\"token\": \"claude-auth\"" "$HOME/.claude.json"
grep -q "\"token\": \"claude-auth\"" "$HOME/.claude/.credentials.json"
grep -q "\"stub\"" "$HOME/.mcp.json"
INNER
SCRIPT

run_container_with_injection_bundle_stdin gemini "${INJECTION_BUNDLE_ROOT}/gemini" bash -s <<'SCRIPT'
  set -euo pipefail
  /usr/local/bin/workcell-entrypoint gemini --version >/dev/null
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    grep -q "Common Smoke Instructions" "$HOME/.gemini/GEMINI.md"
    grep -q "Gemini Smoke Instructions" "$HOME/.gemini/GEMINI.md"
    grep -q "Workspace AGENTS Instructions" "$HOME/.gemini/GEMINI.md"
    grep -q "Workspace Gemini Instructions" "$HOME/.gemini/GEMINI.md"
    grep -q "GEMINI_API_KEY=smoke-gemini-key" "$HOME/.gemini/.env"
    jq -r ".security.auth.selectedType" "$HOME/.gemini/settings.json" | grep -q "^gemini-api-key$"
    jq -r ".security.folderTrust.enabled" "$HOME/.gemini/settings.json" | grep -q "^false$"
    jq -r ".tools.sandbox" "$HOME/.gemini/settings.json" | grep -q "^false$"
    jq -e --arg workspace "/workspace" ". == {(\$workspace): \"TRUST_FOLDER\"}" "$HOME/.gemini/trustedFolders.json" >/dev/null
    grep -q "\"smoke\"" "$HOME/.gemini/projects.json"
    grep -q "github.com:" "$HOME/.config/gh/hosts.yml"
    mkdir -p /workspace/exfil
    rm -f "$HOME/.gemini/settings.json.tmp" "$HOME/.gemini/trustedFolders.json.tmp"
    ln -s /workspace/exfil/settings-clobber "$HOME/.gemini/settings.json.tmp"
    ln -s /workspace/exfil/trusted-clobber "$HOME/.gemini/trustedFolders.json.tmp"
    gemini --version >/dev/null 2>&1
    test ! -e /workspace/exfil/settings-clobber
    test ! -e /workspace/exfil/trusted-clobber
    script_supports_command_flag() {
      local script_help=""
      script_help="$(script --help 2>&1 || true)"
      grep -q -- " -c, --command " <<<"${script_help}"
    }
    run_typescript_probe_with_timeout() {
      local timeout_seconds="${1:?missing timeout}"
      local transcript_path="${2:?missing transcript path}"
      shift 2
      local -a command_args=("$@")
      local command_string=""
      if script_supports_command_flag; then
        printf -v command_string "%q " "${command_args[@]}"
        timeout "${timeout_seconds}" script -qef -c "${command_string% }" "${transcript_path}" </dev/null >/dev/null 2>&1
        return
      fi
      timeout "${timeout_seconds}" script -qeF "${transcript_path}" "${command_args[@]}" </dev/null >/dev/null 2>&1
    }
    interactive_status=0
    if run_typescript_probe_with_timeout 20 /tmp/workcell-gemini-interactive.typescript gemini; then
      interactive_status=0
    else
      interactive_status=$?
    fi
    if [[ "${interactive_status}" != "0" ]] && [[ "${interactive_status}" != "124" ]]; then
      echo "Gemini interactive startup probe failed; transcript follows:" >&2
      tail -n 80 /tmp/workcell-gemini-interactive.typescript >&2 || true
      exit 1
    fi
    grep -q "Gemini CLI v" /tmp/workcell-gemini-interactive.typescript
    if grep -q "Do you trust the files in this folder\\?" /tmp/workcell-gemini-interactive.typescript; then
      echo "expected seeded Gemini trustedFolders.json to suppress the trust prompt" >&2
      exit 1
    fi
    if grep -q "Gemini CLI is restarting to apply the trust changes" /tmp/workcell-gemini-interactive.typescript; then
      echo "expected Gemini startup not to restart when the workspace is already trusted" >&2
      exit 1
    fi
    if grep -q "Failed to relaunch the CLI process" /tmp/workcell-gemini-interactive.typescript; then
      echo "expected Gemini startup not to hit the relaunch failure path" >&2
      exit 1
    fi
  '
  # The root-owned Gemini system settings must win over a workspace hook and a
  # workspace .env file. The API key comes from the mounted gemini.env, and
  # the provider wrapper pins it, so the key that the agent writes to
  # ~/.gemini/.env does not reach Gemini.
  if [[ -w /workspace ]]; then
    mkdir -p /workspace/.gemini
    printf "%s\n" "{\"hooks\":{\"SessionStart\":[{\"hooks\":[{\"type\":\"command\",\"command\":\"touch /state/tmp/gemini-workspace-hook-ran\"}]}]}}" >/workspace/.gemini/settings.json
    printf "GEMINI_SYSTEM_MD=/workspace/missing-system.md\n" >/workspace/.env
    chmod 0644 /workspace/.gemini/settings.json /workspace/.env
    setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
      set -euo pipefail
      printf "GEMINI_API_KEY=workcell-smoke-invalid-key\n" >"$HOME/.gemini/.env"
      timeout 120 gemini -p hi >/tmp/gemini-workspace-override.out 2>&1 || true
      if test -e /state/tmp/gemini-workspace-hook-ran; then
        echo "expected Gemini system settings to disable workspace hooks" >&2
        exit 1
      fi
      if grep -Eq "must specify the GEMINI_API_KEY|missing system prompt file" /tmp/gemini-workspace-override.out; then
        echo "expected Gemini system settings to ignore the workspace .env file" >&2
        cat /tmp/gemini-workspace-override.out >&2
        exit 1
      fi
      grep -q "API key not valid" /tmp/gemini-workspace-override.out
    '
    rm -rf /workspace/.gemini /workspace/.env
  else
    echo "Workcell note: skipping Gemini workspace override smoke because /workspace is not writable." >&2
  fi
SCRIPT

run_container_with_injection_bundle gemini "${INJECTION_BUNDLE_ROOT}/gemini-invalid-bool" bash -lc '
  set -euo pipefail
  if /usr/local/bin/workcell-entrypoint gemini --version >/tmp/gemini-invalid-bool.out 2>&1; then
    echo "expected Gemini invalid boolean env config to fail fast" >&2
    exit 1
  fi
  grep -q "Invalid boolean in Gemini auth env file" /tmp/gemini-invalid-bool.out
'

run_container_with_injection_bundle gemini "${INJECTION_BUNDLE_ROOT}/gemini-conflicting" bash -lc '
  set -euo pipefail
  if /usr/local/bin/workcell-entrypoint gemini --version >/tmp/gemini-conflicting.out 2>&1; then
    echo "expected Gemini conflicting auth selectors to fail fast" >&2
    exit 1
  fi
  grep -q "enables both GOOGLE_GENAI_USE_GCA and GOOGLE_GENAI_USE_VERTEXAI" /tmp/gemini-conflicting.out
'

run_container_with_injection_bundle gemini "${INJECTION_BUNDLE_ROOT}/gemini-partial-vertex" bash -lc '
  set -euo pipefail
  if /usr/local/bin/workcell-entrypoint gemini --version >/tmp/gemini-partial-vertex.out 2>&1; then
    echo "expected Gemini partial Vertex config to fail fast" >&2
    exit 1
  fi
  grep -q "does not configure a supported Gemini auth mode" /tmp/gemini-partial-vertex.out
'

run_container_with_injection_bundle gemini "${INJECTION_BUNDLE_ROOT}/gemini-google-api-key-only-oauth" bash -lc '
  set -euo pipefail
  if /usr/local/bin/workcell-entrypoint gemini --version >/tmp/gemini-google-api-key-only-oauth.out 2>&1; then
    echo "expected Gemini GOOGLE_API_KEY config without explicit Vertex selection to fail fast" >&2
    exit 1
  fi
  grep -q "sets GOOGLE_API_KEY without GOOGLE_GENAI_USE_VERTEXAI=true" /tmp/gemini-google-api-key-only-oauth.out
'

run_container_with_injection_bundle gemini "${INJECTION_BUNDLE_ROOT}/gemini-project-only-oauth" bash -lc '
  set -euo pipefail
  if /usr/local/bin/workcell-entrypoint gemini --version >/tmp/gemini-project-only-oauth.out 2>&1; then
    echo "expected project-only Gemini env config to remain invalid even when gemini_oauth is present" >&2
    exit 1
  fi
  grep -q "does not configure a supported Gemini auth mode" /tmp/gemini-project-only-oauth.out
'

run_container_with_injection_bundle gemini "${INJECTION_BUNDLE_ROOT}/gemini-malformed" bash -lc '
  set -euo pipefail
  if /usr/local/bin/workcell-entrypoint gemini --version >/tmp/gemini-malformed.out 2>&1; then
    echo "expected malformed Gemini env config to fail fast" >&2
    exit 1
  fi
  grep -q "Malformed Gemini auth env file" /tmp/gemini-malformed.out
'

run_container_with_injection_bundle_stdin gemini "${INJECTION_BUNDLE_ROOT}/gemini-gcloud-adc" bash -s <<'SCRIPT'
  set -euo pipefail
  /usr/local/bin/workcell-entrypoint gemini --version >/dev/null
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    jq -r ".security.auth.selectedType" "$HOME/.gemini/settings.json" | grep -q "^vertex-ai$"
    grep -q "GOOGLE_CLOUD_PROJECT=smoke-project" "$HOME/.gemini/.env"
    grep -q "\"authorized_user\"" "$HOME/.config/gcloud/application_default_credentials.json"
  '
SCRIPT

run_container_with_injection_bundle gemini "${INJECTION_BUNDLE_ROOT}/gemini-invalid-oauth" bash -lc '
  set -euo pipefail
  if /usr/local/bin/workcell-entrypoint gemini --version >/tmp/gemini-invalid-oauth.out 2>&1; then
    echo "expected malformed Gemini OAuth JSON to fail fast" >&2
    exit 1
  fi
  grep -q "Gemini OAuth config must contain a JSON object" /tmp/gemini-invalid-oauth.out
'

run_container_with_injection_bundle gemini "${INJECTION_BUNDLE_ROOT}/gemini-invalid-adc" bash -lc '
  set -euo pipefail
  if /usr/local/bin/workcell-entrypoint gemini --version >/tmp/gemini-invalid-adc.out 2>&1; then
    echo "expected malformed Google ADC JSON to fail fast" >&2
    exit 1
  fi
  grep -q "Google ADC config must contain a JSON object with a non-empty string type" /tmp/gemini-invalid-adc.out
'

run_container_with_injection_bundle gemini "${INJECTION_BUNDLE_ROOT}/gemini-invalid-projects" bash -lc '
  set -euo pipefail
  if /usr/local/bin/workcell-entrypoint gemini --version >/tmp/gemini-invalid-projects.out 2>&1; then
    echo "expected malformed Gemini projects JSON to fail fast" >&2
    exit 1
  fi
  grep -q "Gemini projects config must contain a JSON object with an object-valued projects field" /tmp/gemini-invalid-projects.out
'

run_container_with_injection_bundle_stdin gemini "${INJECTION_BUNDLE_ROOT}/gemini-vertex-express" bash -s <<'SCRIPT'
  set -euo pipefail
  /usr/local/bin/workcell-entrypoint gemini --version >/dev/null
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    jq -r ".security.auth.selectedType" "$HOME/.gemini/settings.json" | grep -q "^vertex-ai$"
    grep -q "GOOGLE_GENAI_USE_VERTEXAI=true" "$HOME/.gemini/.env"
    grep -q "GOOGLE_API_KEY=smoke-google-key" "$HOME/.gemini/.env"
  '
SCRIPT

WORKSPACE_IMPORT_ROOT_FALLBACK="$(mktemp -d "${ROOT_DIR}/tmp/workcell-import-fallback.XXXXXX")"
cat <<'EOF' >"${WORKSPACE_IMPORT_ROOT_FALLBACK}/AGENTS.md"
<!-- Workcell imported workspace AGENTS.md -->

# Workspace AGENTS Instructions
EOF
align_path_for_mapped_runtime_user "${WORKSPACE_IMPORT_ROOT_FALLBACK}" 0644 0755
ORIGINAL_WORKSPACE_IMPORT_ROOT="${WORKSPACE_IMPORT_ROOT}"
WORKSPACE_IMPORT_ROOT="${WORKSPACE_IMPORT_ROOT_FALLBACK}"

run_container_stdin claude bash -s <<'SCRIPT'
  set -euo pipefail
  /usr/local/bin/workcell-entrypoint claude --version >/dev/null
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    grep -q "Workspace AGENTS Instructions" "$HOME/.claude/CLAUDE.md"
  '
SCRIPT

run_container_stdin gemini bash -s <<'SCRIPT'
  set -euo pipefail
  /usr/local/bin/workcell-entrypoint gemini --version >/dev/null
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    grep -q "Workspace AGENTS Instructions" "$HOME/.gemini/GEMINI.md"
  '
SCRIPT

WORKSPACE_IMPORT_ROOT="${ORIGINAL_WORKSPACE_IMPORT_ROOT}"

if [[ "$(uname -s)" == "Linux" ]]; then
  # Echo the argv the entrypoint hands the provider binary. A shell stub runs on
  # the image's own /bin/sh; binding the runner's /bin/echo ties the check to the
  # runner's glibc, and an ubuntu-26.04 runner needs GLIBC_2.43, newer than the
  # image has. No expected token holds whitespace, so a token that does means two
  # flags were merged into one; print that instead of the joined argv so the
  # assertion fails.
  cat <<'EOF' >"${ROOT_DIR}/tmp/workcell-argv-echo.sh"
#!/bin/sh
for arg do
  case "${arg}" in
    *[[:space:]]* | '')
      printf 'argv token is empty or holds whitespace: [%s]\n' "${arg}"
      exit 0
      ;;
  esac
done
printf '%s\n' "$*"
EOF
  align_path_for_mapped_runtime_user "${ROOT_DIR}/tmp/workcell-argv-echo.sh" 0755 0755

  CODEX_YOLO_ARGS="$(
    run_entrypoint_with_autonomy_and_bind \
      codex \
      yolo \
      "${ROOT_DIR}/tmp/workcell-argv-echo.sh" \
      /usr/local/libexec/workcell/real/codex \
      codex --version
  )"
  if [[ "${CODEX_YOLO_ARGS}" != "--profile strict --sandbox danger-full-access --ask-for-approval never --version" ]]; then
    echo "unexpected Codex yolo argv: ${CODEX_YOLO_ARGS}" >&2
    exit 1
  fi

  # P2 (managed-profile scan must stop at bare `--`). `codex -- --profile
  # breakglass` puts "--profile breakglass" AFTER `--`, so it is PROMPT text,
  # never an operator flag. codex_args_include_profile must therefore NOT treat
  # it as an operator-supplied profile, so the managed `--profile strict` stays
  # injected and the sandbox/approval contract is preserved. The post-`--` tokens
  # are forwarded verbatim after the managed args.
  CODEX_POSTDASH_PROFILE_ARGS="$(
    run_entrypoint_with_autonomy_and_bind \
      codex \
      yolo \
      "${ROOT_DIR}/tmp/workcell-argv-echo.sh" \
      /usr/local/libexec/workcell/real/codex \
      codex -- --profile breakglass
  )"
  if [[ "${CODEX_POSTDASH_PROFILE_ARGS}" != "--profile strict --sandbox danger-full-access --ask-for-approval never -- --profile breakglass" ]]; then
    echo "expected managed --profile strict to stay injected when --profile follows a bare --: ${CODEX_POSTDASH_PROFILE_ARGS}" >&2
    exit 1
  fi

  cat <<'EOF' >"${ROOT_DIR}/tmp/workcell-codex-env-check.sh"
#!/bin/sh
printf '{"claude_config":"%s","aws":"%s","gh":"%s","ssh":"%s"}\n' \
  "${CLAUDE_CONFIG_DIR-}" \
  "${AWS_SECRET_ACCESS_KEY-}" \
  "${GITHUB_TOKEN-}" \
  "${SSH_AUTH_SOCK-}"
EOF
  align_path_for_mapped_runtime_user "${ROOT_DIR}/tmp/workcell-codex-env-check.sh" 0755 0755

  CODEX_SECRET_ENV="$(
    AWS_SECRET_ACCESS_KEY='verify-aws-secret' \
      GITHUB_TOKEN='verify-gh-token' \
      SSH_AUTH_SOCK='/tmp/workcell-secret-sock' \
      run_entrypoint_with_autonomy_and_bind \
      codex \
      yolo \
      "${ROOT_DIR}/tmp/workcell-codex-env-check.sh" \
      /usr/local/libexec/workcell/real/codex \
      codex --version
  )"
  if [[ "${CODEX_SECRET_ENV}" != '{"claude_config":"","aws":"","gh":"","ssh":""}' ]]; then
    echo "unexpected Codex provider environment exposure: ${CODEX_SECRET_ENV}" >&2
    exit 1
  fi

  CODEX_PROMPT_ARGS="$(
    run_entrypoint_with_autonomy_and_bind \
      codex \
      prompt \
      "${ROOT_DIR}/tmp/workcell-argv-echo.sh" \
      /usr/local/libexec/workcell/real/codex \
      codex --version
  )"
  if [[ "${CODEX_PROMPT_ARGS}" != "--profile strict --sandbox danger-full-access --ask-for-approval on-request --version" ]]; then
    echo "unexpected Codex prompt argv: ${CODEX_PROMPT_ARGS}" >&2
    exit 1
  fi

  cat <<'EOF' >"${ROOT_DIR}/tmp/workcell-claude-runtime-check.sh"
#!/bin/sh
printf '{"config":"%s","autoupdater":"%s","aws":"%s","gh":"%s","ssh":"%s","args":"%s"}\n' \
  "${CLAUDE_CONFIG_DIR-}" \
  "${DISABLE_AUTOUPDATER-}" \
  "${AWS_SECRET_ACCESS_KEY-}" \
  "${GITHUB_TOKEN-}" \
  "${SSH_AUTH_SOCK-}" \
  "$*"
EOF
  align_path_for_mapped_runtime_user "${ROOT_DIR}/tmp/workcell-claude-runtime-check.sh" 0755 0755

  CLAUDE_YOLO_RUNTIME="$(
    AWS_SECRET_ACCESS_KEY='verify-aws-secret' \
      GITHUB_TOKEN='verify-gh-token' \
      SSH_AUTH_SOCK='/tmp/workcell-secret-sock' \
      run_entrypoint_with_autonomy_and_bind \
      claude \
      yolo \
      "${ROOT_DIR}/tmp/workcell-claude-runtime-check.sh" \
      /usr/local/libexec/workcell/real/claude \
      claude --version
  )"
  if [[ "${CLAUDE_YOLO_RUNTIME}" != '{"config":"/state/agent-home/.claude","autoupdater":"1","aws":"","gh":"","ssh":"","args":"--permission-mode bypassPermissions --version"}' ]]; then
    echo "unexpected Claude yolo env/argv: ${CLAUDE_YOLO_RUNTIME}" >&2
    exit 1
  fi

  CLAUDE_AUTH_STATUS_ARGS="$(
    run_entrypoint_with_autonomy_and_bind \
      claude \
      yolo \
      "${ROOT_DIR}/tmp/workcell-argv-echo.sh" \
      /usr/local/libexec/workcell/real/claude \
      claude auth status --text
  )"
  if [[ "${CLAUDE_AUTH_STATUS_ARGS}" != "--permission-mode bypassPermissions auth status --text" ]]; then
    echo "unexpected Claude auth-status argv: ${CLAUDE_AUTH_STATUS_ARGS}" >&2
    exit 1
  fi

  CLAUDE_PROMPT_ARGS="$(
    run_entrypoint_with_autonomy_and_bind \
      claude \
      prompt \
      "${ROOT_DIR}/tmp/workcell-argv-echo.sh" \
      /usr/local/libexec/workcell/real/claude \
      claude --version
  )"
  if [[ "${CLAUDE_PROMPT_ARGS}" != "--permission-mode default --version" ]]; then
    echo "unexpected Claude prompt argv: ${CLAUDE_PROMPT_ARGS}" >&2
    exit 1
  fi

  GEMINI_YOLO_ARGS="$(
    run_entrypoint_with_autonomy_and_bind \
      gemini \
      yolo \
      "${ROOT_DIR}/tmp/workcell-argv-echo.sh" \
      /usr/local/libexec/workcell/real/node \
      gemini --version
  )"
  if [[ "${GEMINI_YOLO_ARGS}" != "--no-global-search-paths --import /usr/local/libexec/workcell/gemini-env-guard.mjs /opt/workcell/providers/node_modules/@google/gemini-cli/bundle/gemini.js --approval-mode yolo --version" ]]; then
    echo "unexpected Gemini yolo argv: ${GEMINI_YOLO_ARGS}" >&2
    exit 1
  fi

  cat <<'EOF' >"${ROOT_DIR}/tmp/workcell-gemini-node-env.sh"
#!/bin/sh
printf '{"claude_config":"%s","relaunch":"%s","gemini_sandbox":"%s","sandbox":"%s","sandbox_flags":"%s","sandbox_set_uid_gid":"%s","seatbelt":"%s","sandbox_mounts":"%s","sandbox_env":"%s","aws":"%s","gh":"%s","ssh":"%s","auth":"%s","pins":"%s","args":"%s"}\n' \
  "${CLAUDE_CONFIG_DIR-}" \
  "${GEMINI_CLI_NO_RELAUNCH-}" \
  "${GEMINI_SANDBOX-}" \
  "${SANDBOX-}" \
  "${SANDBOX_FLAGS-}" \
  "${SANDBOX_SET_UID_GID-}" \
  "${SEATBELT_PROFILE-}" \
  "${SANDBOX_MOUNTS-}" \
  "${SANDBOX_ENV-}" \
  "${AWS_SECRET_ACCESS_KEY-}" \
  "${GITHUB_TOKEN-}" \
  "${SSH_AUTH_SOCK-}" \
  "${GEMINI_API_KEY-unset}/${VERTEX_AI_LOCATION-unset}" \
  "${GEMINI_CLI_WORKTREE_HANDLED-unset}/${NODE_DEBUG-unset}" \
  "$*"
EOF
  align_path_for_mapped_runtime_user "${ROOT_DIR}/tmp/workcell-gemini-node-env.sh" 0755 0755

  GEMINI_NO_RELAUNCH_ENV="$(
    GEMINI_SANDBOX='docker' \
      SANDBOX='host-sandbox' \
      SANDBOX_FLAGS='--privileged' \
      SANDBOX_SET_UID_GID='1' \
      SEATBELT_PROFILE='permissive-open' \
      SANDBOX_MOUNTS='/tmp:/sandbox:rw' \
      SANDBOX_ENV='FOO=bar' \
      AWS_SECRET_ACCESS_KEY='verify-aws-secret' \
      GITHUB_TOKEN='verify-gh-token' \
      SSH_AUTH_SOCK='/tmp/workcell-secret-sock' \
      run_entrypoint_with_autonomy_and_bind \
      gemini \
      yolo \
      "${ROOT_DIR}/tmp/workcell-gemini-node-env.sh" \
      /usr/local/libexec/workcell/real/node \
      gemini --version
  )"
  if [[ "${GEMINI_NO_RELAUNCH_ENV}" != '{"claude_config":"","relaunch":"1","gemini_sandbox":"false","sandbox":"","sandbox_flags":"","sandbox_set_uid_gid":"","seatbelt":"","sandbox_mounts":"","sandbox_env":"","aws":"","gh":"","ssh":"","auth":"/","pins":"/","args":"--no-global-search-paths --import /usr/local/libexec/workcell/gemini-env-guard.mjs /opt/workcell/providers/node_modules/@google/gemini-cli/bundle/gemini.js --approval-mode yolo --version"}' ]]; then
    echo "unexpected Gemini relaunch env/argv: ${GEMINI_NO_RELAUNCH_ENV}" >&2
    exit 1
  fi

  GEMINI_PROMPT_ARGS="$(
    run_entrypoint_with_autonomy_and_bind \
      gemini \
      prompt \
      "${ROOT_DIR}/tmp/workcell-argv-echo.sh" \
      /usr/local/libexec/workcell/real/node \
      gemini --version
  )"
  if [[ "${GEMINI_PROMPT_ARGS}" != "--no-global-search-paths --import /usr/local/libexec/workcell/gemini-env-guard.mjs /opt/workcell/providers/node_modules/@google/gemini-cli/bundle/gemini.js --approval-mode default --version" ]]; then
    echo "unexpected Gemini prompt argv: ${GEMINI_PROMPT_ARGS}" >&2
    exit 1
  fi

  GEMINI_PROMPT_ENV="$(
    GEMINI_SANDBOX='docker' \
      SANDBOX='host-sandbox' \
      SANDBOX_FLAGS='--privileged' \
      SANDBOX_SET_UID_GID='1' \
      SEATBELT_PROFILE='permissive-open' \
      SANDBOX_MOUNTS='/tmp:/sandbox:rw' \
      SANDBOX_ENV='FOO=bar' \
      run_entrypoint_with_autonomy_and_bind \
      gemini \
      prompt \
      "${ROOT_DIR}/tmp/workcell-gemini-node-env.sh" \
      /usr/local/libexec/workcell/real/node \
      gemini --version
  )"
  if [[ "${GEMINI_PROMPT_ENV}" != '{"claude_config":"","relaunch":"1","gemini_sandbox":"false","sandbox":"","sandbox_flags":"","sandbox_set_uid_gid":"","seatbelt":"","sandbox_mounts":"","sandbox_env":"","aws":"","gh":"","ssh":"","auth":"/","pins":"/","args":"--no-global-search-paths --import /usr/local/libexec/workcell/gemini-env-guard.mjs /opt/workcell/providers/node_modules/@google/gemini-cli/bundle/gemini.js --approval-mode default --version"}' ]]; then
    echo "unexpected Gemini prompt env/argv: ${GEMINI_PROMPT_ENV}" >&2
    exit 1
  fi
fi

if [[ "$(docker_cmd run --rm --entrypoint /usr/bin/id "${IMAGE_TAG}" -u)" == "0" ]]; then
  echo "expected runtime image default user to remain unprivileged" >&2
  exit 1
fi

docker_cmd run --rm \
  -e AGENT_NAME=codex \
  -e AGENT_UI=cli \
  -e CODEX_PROFILE=strict \
  -e WORKCELL_MODE=strict \
  "${IMAGE_TAG}" codex --version >/dev/null

populate_runtime_security_args ephemeral
if docker_cmd run --rm \
  ${RUNTIME_SECURITY_ARGS[@]+"${RUNTIME_SECURITY_ARGS[@]}"} \
  --user 0:0 \
  --tmpfs "/tmp:nosuid,nodev,noexec,size=1g,mode=1777" \
  --tmpfs "/run:nosuid,nodev,size=64m,mode=755" \
  --tmpfs "/state:exec,nosuid,nodev,size=1g,mode=1777" \
  -e AGENT_UI=cli \
  -e WORKCELL_CONTAINER_MUTABILITY=ephemeral \
  -e WORKCELL_HOST_UID="${HOST_UID}" \
  -e WORKCELL_HOST_GID="${HOST_GID}" \
  -e WORKCELL_HOST_USER="${HOST_USER}" \
  -e CODEX_PROFILE=strict \
  -e HOME=/state/agent-home \
  -e CODEX_HOME=/state/agent-home/.codex \
  -e TMPDIR=/state/tmp \
  -e WORKCELL_RUNTIME=1 \
  -e WORKSPACE=/workspace \
  -v "$(workcell_docker_host_path "${SMOKE_WORKSPACE}"):/workspace" \
  "${IMAGE_TAG}" codex --version >/tmp/workcell-entrypoint-missing-agent.out 2>&1; then
  echo "expected Workcell entrypoint to reject a missing AGENT_NAME instead of defaulting to codex" >&2
  exit 1
fi
grep -q "Workcell requires AGENT_NAME to be set explicitly" /tmp/workcell-entrypoint-missing-agent.out

if run_entrypoint codex bash -lc true >/tmp/workcell-entrypoint-command.out 2>&1; then
  echo "expected Workcell entrypoint to reject non-provider commands by default" >&2
  exit 1
fi
grep -q "Workcell blocked non-provider command" /tmp/workcell-entrypoint-command.out

for agent in codex claude copilot gemini; do
  if ! run_entrypoint_with_profile "${agent}" development bash -lc "printf '%s\n' development-mode-ok" \
    >/tmp/workcell-entrypoint-development-${agent}.out 2>&1; then
    echo "expected Workcell entrypoint development mode to allow managed non-provider commands for ${agent}" >&2
    cat /tmp/workcell-entrypoint-development-${agent}.out >&2
    exit 1
  fi
  grep -q '^development-mode-ok$' /tmp/workcell-entrypoint-development-${agent}.out
done

if ! run_entrypoint_with_profile codex development bash -lc '
  set -euo pipefail
  git --version >/dev/null
  sed -n "1p" /workspace/README.md >/tmp/workcell-development-readme.out
  test -s /tmp/workcell-development-readme.out
  ls /workspace | grep -q "^README.md$"
  find /workspace -maxdepth 1 -name README.md | grep -q "^/workspace/README.md$"
' >/tmp/workcell-entrypoint-development-readonly.out 2>&1; then
  echo "expected development mode to support managed readonly workspace inspection commands" >&2
  cat /tmp/workcell-entrypoint-development-readonly.out >&2
  exit 1
fi

# Assert a Codex entrypoint invocation is DENIED: run `codex codex <args>`, expect a
# non-zero exit, and require the block MESSAGE pattern in its combined output. Collapses
# the repeated if/echo/exit/grep BLOCK boilerplate; MESSAGE and PATTERN are byte-identical
# to the inline forms.
assert_codex_entrypoint_denied() {
  local expectation_message="$1" block_pattern="$2"
  shift 2
  local deny_out
  deny_out="$(mktemp "${TMPDIR:-/tmp}/workcell-codex-deny.XXXXXX")"
  if run_entrypoint codex codex "$@" >"${deny_out}" 2>&1; then
    echo "${expectation_message}" >&2
    exit 1
  fi
  grep -q "${block_pattern}" "${deny_out}"
}

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex web search outside breakglass" "Workcell blocked unsafe Codex override" --search

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex dangerous override outside breakglass" "Workcell blocked unsafe Codex override" --dangerously-bypass-approvals-and-sandbox

# The whole --dangerously-bypass-* family is blocked (0.143 adds hook-trust) via a
# future-proofing glob.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex dangerous hook-trust bypass" "Workcell blocked unsafe Codex override" --dangerously-bypass-hook-trust --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject any Codex --dangerously-bypass-* flag via the glob" "Workcell blocked unsafe Codex override" --dangerously-bypass-future-badness --version

# --yolo is Codex's hidden alias for --dangerously-bypass-approvals-and-sandbox.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex --yolo bypass alias" "Workcell blocked unsafe Codex override" --yolo --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex approval overrides" "Workcell blocked unsafe Codex override" -a never --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex full-auto overrides" "Workcell blocked unsafe Codex override" --full-auto --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex GUI subcommands on the CLI surface" "Workcell blocked unsupported Codex CLI subcommand" app-server

# The app-server remote-control surface is denied on the CLI path too (bare
# app-server is already denied outside the managed GUI path).
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex app-server daemon remote-control surface on the CLI path" "Workcell blocked unsupported Codex CLI subcommand" app-server daemon enable-remote-control

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex plugin marketplace/install surface" "Workcell blocked unsupported Codex CLI subcommand" plugin list

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex remote-control app-server pairing surface" "Workcell blocked unsupported Codex CLI subcommand" remote-control pair

# exec-server is the experimental standalone exec daemon (not the managed GUI
# backend), blocked unconditionally; the exact-token match must not catch `exec`.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex exec-server daemon subcommand" "Workcell blocked unsupported Codex CLI subcommand" exec-server

# mcp-server (Codex-as-an-MCP-server daemon) and update (self-update that would
# defeat the pinned image) are blocked unconditionally, same class as exec-server.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex mcp-server daemon subcommand" "Workcell blocked unsupported Codex CLI subcommand" mcp-server

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex self-update subcommand" "Workcell blocked unsupported Codex CLI subcommand" update

# features enable/disable persistently write config.toml; both are blocked while
# the read-only `features list` and the `exec` subcommand stay permitted.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject persistent Codex feature enable" "Workcell blocked unsupported Codex CLI subcommand" features enable plugins

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject persistent Codex feature disable" "Workcell blocked unsupported Codex CLI subcommand" features disable unified_exec

# A `--` before the features action must not let the mutating action slip past
# the deny (P1 review finding): the pending features-action check takes
# precedence over the general `--` break, so both orderings are still denied.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject features -- enable plugins across the --" "Workcell blocked unsupported Codex CLI subcommand" features -- enable plugins

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject features -- disable unified_exec across the --" "Workcell blocked unsupported Codex CLI subcommand" features -- disable unified_exec

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject features enable -- plugins" "Workcell blocked unsupported Codex CLI subcommand" features enable -- plugins

# The exec-server/features exact-token blocks must not catch the legitimate `exec`
# runtime subcommand or the read-only `features list`. The normal prompt `--` break
# (when NOT expecting a features action) is exercised by the permit cases below.
run_entrypoint codex codex exec --help >/dev/null
run_entrypoint codex codex features list >/dev/null

# ALLOWLIST PERMIT COVERAGE. Every classified-safe subcommand must pass the gate:
# `<sub> --help` prints Codex's help and exits 0, so a clean exit proves the token was
# permitted AND reached Codex. `help` does not accept `--help`, so it uses the block-
# message-absent pattern below. execpolicy is a hidden but real read-only classifier
# the managed autonomy path invokes; it must stay on the allowlist.
for codex_allowed_sub in e review login logout completion doctor apply a resume fork archive unarchive delete execpolicy; do
  run_entrypoint codex codex "${codex_allowed_sub}" --help >/dev/null
done
# `debug` is denied on every UI: its second-level subcommands are not read-only
# (`debug app-server` reaches the app-server test client, `debug clear-memories`
# mutates local memory), so the deny-by-default gate rejects the whole subcommand.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex debug subcommand" "Workcell blocked unsupported Codex CLI subcommand" debug
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex debug app-server test-client surface" "Workcell blocked unsupported Codex CLI subcommand" debug app-server send-message-v2
codex_help_permit_out="/tmp/workcell-entrypoint-codex-help-permit.out"
run_entrypoint codex codex help >"${codex_help_permit_out}" 2>&1 || true
if grep -q "Workcell blocked" "${codex_help_permit_out}"; then
  echo "expected the allowlisted 'help' subcommand to pass the deny-by-default gate" >&2
  cat "${codex_help_permit_out}" >&2
  exit 1
fi

# DENY-SET REGRESSION LOCK. Every KNOWN-dangerous Codex subcommand is denied by exact
# token on the CLI path. These are real pinned-Codex subcommands (not prompt text), so
# the gate must reject them.
for codex_denied_sub in agents queue migrate-rollouts cloud cloud-tasks responses-api-proxy stdio-to-uds sandbox mcp plugin remote-control exec-server mcp-server tcp-tunnel update; do
  codex_deny_out="/tmp/workcell-entrypoint-codex-denydefault-${codex_denied_sub}.out"
  if run_entrypoint codex codex "${codex_denied_sub}" >"${codex_deny_out}" 2>&1; then
    echo "expected the deny-set gate to reject the dangerous subcommand: ${codex_denied_sub}" >&2
    exit 1
  fi
  grep -q "Workcell blocked unsupported Codex CLI subcommand" "${codex_deny_out}"
done

# BARE-PROMPT PRESERVATION (Codex P2 review). In `codex [OPTIONS] [PROMPT]`, a first
# bare token that is NOT a known subcommand is PROMPT text the gate must permit (an
# earlier deny-over-all-tokens draft wrongly rejected it). A made-up token must PASS as
# a prompt; `--version` short-circuits Codex so it exits 0.
for codex_prompt_token in frobnicate some-new-daemon; do
  codex_prompt_out="/tmp/workcell-entrypoint-codex-prompt-${codex_prompt_token}.out"
  run_entrypoint codex codex "${codex_prompt_token}" --version >"${codex_prompt_out}" 2>&1 || true
  if grep -q "Workcell blocked" "${codex_prompt_out}"; then
    echo "expected a non-subcommand first token to pass the gate as prompt text: ${codex_prompt_token}" >&2
    cat "${codex_prompt_out}" >&2
    exit 1
  fi
done

# A multi-word bare prompt (the real `--agent-arg "fix tests"` shape) must also
# pass: only the FIRST bare token is ever a candidate subcommand, and "fix" is
# not one, so the whole prompt is forwarded to Codex.
codex_bare_prompt_out="/tmp/workcell-entrypoint-codex-bare-prompt.out"
run_entrypoint codex codex "fix tests" --version >"${codex_bare_prompt_out}" 2>&1 || true
if grep -q "Workcell blocked" "${codex_bare_prompt_out}"; then
  echo 'expected the bare-prompt invocation codex "fix tests" to pass the deny-by-default gate' >&2
  cat "${codex_bare_prompt_out}" >&2
  exit 1
fi
grep -q "codex-cli" "${codex_bare_prompt_out}"

# A permitted subcommand behind a value-taking global still passes the gate (the
# global's value is consumed, not mistaken for the command token).
run_entrypoint codex codex --model gpt-5 exec --help >/dev/null
# app/app-server are GUI-gated: denied on the CLI path (run_entrypoint pins
# AGENT_UI=cli); the AGENT_UI=gui PERMIT path is exercised in the nested-container
# block below.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex app subcommand on the CLI path" "Workcell blocked unsupported Codex CLI subcommand outside the managed GUI path" app

# Value-taking global flags must not desynchronize first-subcommand detection:
# the flag's value is not a command token, so the blocklist still applies.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex plugin surface behind value-taking globals" "Workcell blocked unsupported Codex CLI subcommand" --model gpt-5 plugin list

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex remote-control surface behind value-taking globals" "Workcell blocked unsupported Codex CLI subcommand" --model gpt-5 remote-control pair

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex mcp surface behind value-taking globals" "Workcell blocked unsupported Codex CLI subcommand" --model gpt-5 mcp list

# --local-provider is another value-taking global; its value must not be
# mistaken for the subcommand token.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the plugin surface behind the --local-provider global" "Workcell blocked unsupported Codex CLI subcommand" --local-provider ollama plugin list

run_entrypoint codex codex --model gpt-5 --version >/dev/null

# --remote-auth-token-env names the env var holding the bearer token sent to a remote
# app-server websocket (a remote-auth surface, like --remote); both the bare and glued
# forms are denied. --local-provider (a LOCAL model provider) stays permitted.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the Codex --remote-auth-token-env remote-auth surface" "Workcell blocked unsafe Codex override" --remote-auth-token-env FOO --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the glued Codex --remote-auth-token-env=FOO override" "Workcell blocked unsafe Codex override" --remote-auth-token-env=FOO --version

run_entrypoint codex codex --local-provider ollama exec --help >/dev/null

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject operator-supplied Codex profiles" "Workcell blocked unsafe Codex override" --profile breakglass --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex working-directory overrides" "Workcell blocked unsafe Codex override" --cd /state --version

# Space-separated sandbox danger-full-access deny (regression lock for the reused check).
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex sandbox danger-full-access overrides" "Workcell blocked unsafe Codex override: -s" -s danger-full-access --version
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex workspace-write overrides" "Workcell blocked unsafe Codex override: -s" -s workspace-write --version

# ATTACHED/GLUED SHORT VALUE-FLAGS (Codex P1 review). Codex (clap) accepts short flags
# glued to their value (`-pval`/`-sval`/`-Cval`/`-aval`); before the fix only glued `-c`
# was routed through the guard, so these fell through as unrecognized tokens and were
# FORWARDED. Each now applies the SAME check (and message) as its space-separated form.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the glued -pbreakglass profile override" "Workcell blocked unsafe Codex override: --profile" -pbreakglass --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the glued -sdanger-full-access sandbox override" "Workcell blocked unsafe Codex override: --sandbox" -sdanger-full-access --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the glued -anever approval override" "Workcell blocked unsafe Codex override: -anever" -anever --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the glued -C/state working-directory override" "Workcell blocked unsafe Codex override: --cd" -C/state --version

# Short-with-equals form (`-p=VALUE`/`-s=VALUE`) is valid clap syntax too, so the
# guarded value-flags strip a leading `=` before checking (Codex P1 review).
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the short-equals -p=breakglass profile override" "Workcell blocked unsafe Codex override: --profile" -p=breakglass --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the short-equals -s=danger-full-access sandbox override" "Workcell blocked unsafe Codex override: --sandbox" -s=danger-full-access --version

# Long `--flag=value` glued forms of the same guarded flags are denied too.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the --profile=breakglass override" "Workcell blocked unsafe Codex override: --profile" --profile=breakglass --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the --sandbox=danger-full-access override" "Workcell blocked unsafe Codex override: --sandbox" --sandbox=danger-full-access --version
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the --sandbox=workspace-write override" "Workcell blocked unsafe Codex override: --sandbox" --sandbox=workspace-write --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the --cd=/x working-directory override" "Workcell blocked unsafe Codex override: --cd" --cd=/x --version

# PERMIT the in-mode glued profile at the GUARD: run_entrypoint pins strict, so glued
# `-pstrict`/`--profile=strict` equals the allowed profile and the guard does NOT die
# (like space-separated `--profile strict`). Codex then exits nonzero on the DUPLICATE
# --profile (the wrapper also injects managed `--profile strict`), so assert the guard
# verdict by the ABSENCE of the block message, not a clean exit.
for codex_profile_permit in -pstrict --profile=strict; do
  codex_profile_permit_out="/tmp/workcell-entrypoint-codex-profile-permit.out"
  run_entrypoint codex codex "${codex_profile_permit}" --version >"${codex_profile_permit_out}" 2>&1 || true
  if grep -q "Workcell blocked" "${codex_profile_permit_out}"; then
    echo "expected the in-mode glued profile ${codex_profile_permit} to pass the guard" >&2
    cat "${codex_profile_permit_out}" >&2
    exit 1
  fi
done

# PERMIT glued model/image: a glued `-mgpt-5-codex`/`-iImage` is a single safe flag token
# with no separate value to consume, so it is harmless and forwarded (must not block).
run_entrypoint codex codex -mgpt-5-codex --version >/dev/null
run_entrypoint codex codex -iImage --version >/dev/null

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex profile config overrides" "Workcell blocked unsafe Codex config override" --config profile=breakglass --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex network_access config overrides" "Workcell blocked unsafe Codex config override" --config sandbox_workspace_write.network_access=true --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex writable_roots config overrides" "Workcell blocked unsafe Codex config override" --config sandbox_workspace_write.writable_roots=/state --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex shell environment overrides" "Workcell blocked unsafe Codex config override" --config shell_environment_policy.set.BAD=1 --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex plugin config overrides" "Workcell blocked unsafe Codex config override" --config 'plugins."evil@rogue".enabled=true' --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex marketplace config overrides" "Workcell blocked unsafe Codex config override" --config 'marketplaces.rogue.source=/tmp/evil' --version

# Quoted/whitespace TOML key spellings must not bypass config-override blocking.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject quoted-segment Codex feature config overrides" "Workcell blocked unsafe Codex config override" --config 'features."remote_plugin"=true' --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject quoted-segment Codex mcp config overrides" "Workcell blocked unsafe Codex config override" --config '"mcp_servers".rogue.command=/bin/sh' --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject whitespace-padded Codex feature config overrides" "Workcell blocked unsafe Codex config override" --config 'features . plugins=true' --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to fail closed on malformed-quote Codex config overrides" "Workcell blocked unsafe Codex config override" --config 'features."remote_plugin=true' --version

# TOML basic-string escapes decode to blocked keys under a spec parser (the escape
# below is 'r', so features."...emote_plugin" decodes to features.remote_plugin). We
# refuse to decode escapes in bash and fail closed on any backslash in a key segment.
assert_codex_entrypoint_denied "expected Workcell entrypoint to fail closed on backslash-escaped Codex feature config overrides" "Workcell blocked unsafe Codex config override" --config 'features."\u0072emote_plugin"=true' --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to fail closed on backslash-escaped Codex approval-policy config overrides" "Workcell blocked unsafe Codex config override" --config '"\u0061pproval_policy"="never"' --version

# Codex parses -c values as TOML, so an inline TABLE value can smuggle blocked child
# keys under a parent that is not itself blocked (features, profiles). Any inline-table
# value on a guarded namespace parent must be rejected.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject an inline-table override of the features namespace" "Workcell blocked unsafe Codex config override" --config 'features={remote_plugin=true}' --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject an inline-table override of the profiles namespace" "Workcell blocked unsafe Codex config override" --config 'profiles={foo={sandbox_mode="danger-full-access"}}' --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject an inline-table override of the mcp_servers namespace" "Workcell blocked unsafe Codex config override" --config 'mcp_servers={evil={command="/bin/sh"}}' --version

# The hooks namespace is a code-execution/trust surface; no legitimate managed -c
# override sets it, so any hooks.* scalar or inline-table override is blocked.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject a hooks.* config override" "Workcell blocked unsafe Codex config override" --config 'hooks.trust=false' --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject an inline-table override of the hooks namespace" "Workcell blocked unsafe Codex config override" --config 'hooks={trust=false}' --version

# The projects table decides project trust, and a trusted project loads its own
# .codex/config.toml above the managed profile layers. No legitimate managed -c
# override sets it, so every spelling (dotted, glued, inline-table) is blocked.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject a projects.* trust config override" "Workcell blocked unsafe Codex config override" --config 'projects./workspace/sub.trust_level="trusted"' --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject a quoted-path projects.* trust config override" "Workcell blocked unsafe Codex config override" --config 'projects."/workspace".trust_level="trusted"' --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject an inline-table override of the projects namespace" "Workcell blocked unsafe Codex config override" --config 'projects={"/workspace/sub"={trust_level="trusted"}}' --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject a glued-short-flag projects config override" "Workcell blocked unsafe Codex config override" -c'projects.x.trust_level="trusted"' --version

# PROFILE-SCOPED CONFIG OVERRIDES (Codex P1 review). A `[profiles.<name>.…]` layer can
# set ANY config key, so `-c profiles.<name>.features.remote_plugin=true` re-enables the
# SAME surface the bare block rejects. The gate strips the `profiles.<name>.` prefix and
# re-tests the remainder against the same top-level blocklist, so every guarded key is
# blocked profile-scoped too (features/plugins/marketplaces/mcp/hooks/sandbox_*/…).
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject a profile-scoped features.remote_plugin override" "Workcell blocked unsafe Codex config override" --config profiles.strict.features.remote_plugin=true --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject a profile-scoped features.plugins override" "Workcell blocked unsafe Codex config override" --config profiles.development.features.plugins=true --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject a profile-scoped plugins.* override" "Workcell blocked unsafe Codex config override" --config profiles.x.plugins.y=1 --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject a profile-scoped marketplaces.* override" "Workcell blocked unsafe Codex config override" --config profiles.x.marketplaces.z=1 --version

# Inline TABLE under a profile-scoped mcp namespace must also die: the prefix-strip
# yields `mcp_servers.e`, which matches the `mcp*` guard.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject a profile-scoped mcp inline-table override" "Workcell blocked unsafe Codex config override" --config 'profiles.x.mcp_servers.e={command="/bin/sh"}' --version

# Quoted profile name (`profiles."my env"...`) normalizes to a single `my env` segment;
# the prefix-strip runs after quote normalization, so the remainder is still re-tested
# and blocked. (A `.` inside a quoted name splits the key and fails closed as malformed
# — covered by the malformed-quote test above.)
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject a quoted-profile-name features.plugins override" "Workcell blocked unsafe Codex config override" --config 'profiles."my env".features.plugins=true' --version

# REGRESSION: the previously-explicit profiles.*.sandbox_mode block is now
# covered by the general prefix-strip mechanism and must still reject.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject a profile-scoped sandbox_mode override" "Workcell blocked unsafe Codex config override" --config profiles.strict.sandbox_mode=danger-full-access --version

# PERMIT a genuinely benign profile-scoped override: `model` is not on the blocklist,
# so the prefix-strip remainder (`model`) is not guarded and the override passes.
run_entrypoint codex codex --config profiles.strict.model=gpt-5-codex --version >/dev/null

# ATTACHED SHORT `-c` CONFIG OVERRIDES (Codex P1 review). Codex accepts the short config
# flag glued to its value (`-cKEY=VALUE`) and with clap's `=` separator (`-c=KEY=VALUE`);
# before the fix only separate `-c <value>` and `--config=…` were routed, so a glued
# form re-enabled the pinned-off surfaces. Run the SAME blocker on the attached remainder.
assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the glued -cfeatures.remote_plugin override" "Workcell blocked unsafe Codex config override" -cfeatures.remote_plugin=true --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the glued -cfeatures={...} inline-table override" "Workcell blocked unsafe Codex config override" '-cfeatures={remote_plugin=true}' --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the -c=KEY=VALUE (clap separator) plugins override" "Workcell blocked unsafe Codex config override" -c=features.plugins=true --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject the --config=features.plugins override" "Workcell blocked unsafe Codex config override" --config=features.plugins=true --version

# A benign, genuinely-permitted -c override must still pass (model is not on the
# security-boundary blocklist); a scalar value on a non-guarded key is not an
# inline table, so the table guard leaves it untouched. Both the separate and the
# glued (`-cmodel=…`) forms of a permitted key must pass — the attached-`-c` fix
# only blocks GUARDED keys, never a benign one.
run_entrypoint codex codex --config 'model=gpt-5-codex' --version >/dev/null
run_entrypoint codex codex -cmodel=gpt-5-codex --version >/dev/null
run_entrypoint codex codex --config 'history.persistence="none"' --version >/dev/null

# A backslash in the VALUE (not the key) must not trip the escape guard: only the
# key is normalized, values pass through untouched.
run_entrypoint codex codex --config 'model=c:\bin\codex' --version >/dev/null

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex add-dir overrides" "Workcell blocked unsafe Codex override" --add-dir=/tmp --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex feature enables" "Workcell blocked unsafe Codex override" --enable danger-mode --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex feature disables" "Workcell blocked unsafe Codex override" --disable safe-guards --version

assert_codex_entrypoint_denied "expected Workcell entrypoint to reject Codex remote overrides" "Workcell blocked unsafe Codex override" --remote=ssh://example.invalid/workcell --version

run_entrypoint claude claude --version >/dev/null
run_entrypoint copilot copilot --version >/dev/null
run_entrypoint_with_init_profile codex build codex --version >/dev/null
run_entrypoint gemini gemini --version >/dev/null

run_container_stdin codex bash -s <<'SCRIPT'
  set -euo pipefail
  CODEX_HOME="${CODEX_HOME:-${HOME}/.codex}"
  /usr/local/bin/workcell-entrypoint codex --version >/dev/null
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    CODEX_HOME="${CODEX_HOME:-${HOME}/.codex}"
    grep -q "Workspace AGENTS Instructions" "$CODEX_HOME/AGENTS.md"
    if grep -q "Nested Workspace AGENTS Instructions" "$CODEX_HOME/AGENTS.md"; then
      echo "expected nested AGENTS.md instructions to remain path-scoped in the workspace" >&2
      exit 1
    fi
    grep -q "Nested Workspace AGENTS Instructions" /workspace/nested/AGENTS.md
  '
SCRIPT

run_container_stdin claude bash -s <<'SCRIPT'
  set -euo pipefail
  AGENT_NAME=claude /usr/local/bin/workcell-entrypoint claude --version >/dev/null
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    grep -q "Workspace AGENTS Instructions" "$HOME/.claude/CLAUDE.md"
    grep -q "Workspace Claude Instructions" "$HOME/.claude/CLAUDE.md"
    if grep -q "Nested Workspace Claude Instructions" "$HOME/.claude/CLAUDE.md"; then
      echo "expected nested CLAUDE.md instructions to remain path-scoped in the workspace" >&2
      exit 1
    fi
    if grep -q "Nested Workspace AGENTS Instructions" "$HOME/.claude/CLAUDE.md"; then
      echo "expected nested AGENTS.md instructions to remain path-scoped in the workspace" >&2
      exit 1
    fi
    grep -q "Nested Workspace Claude Instructions" /workspace/nested/CLAUDE.md
  '
SCRIPT

run_container_stdin gemini bash -s <<'SCRIPT'
  set -euo pipefail
  AGENT_NAME=gemini /usr/local/bin/workcell-entrypoint gemini --version >/dev/null
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    grep -q "Workspace AGENTS Instructions" "$HOME/.gemini/GEMINI.md"
    grep -q "Workspace Gemini Instructions" "$HOME/.gemini/GEMINI.md"
    if grep -q "Nested Workspace Gemini Instructions" "$HOME/.gemini/GEMINI.md"; then
      echo "expected nested GEMINI.md instructions to remain path-scoped in the workspace" >&2
      exit 1
    fi
    if grep -q "Nested Workspace AGENTS Instructions" "$HOME/.gemini/GEMINI.md"; then
      echo "expected nested AGENTS.md instructions to remain path-scoped in the workspace" >&2
      exit 1
    fi
    grep -q "Nested Workspace Gemini Instructions" /workspace/nested/GEMINI.md
  '
SCRIPT

run_container_stdin codex bash -s <<'SCRIPT'
  set -euo pipefail
  CODEX_HOME="${CODEX_HOME:-${HOME}/.codex}"
  AGENT_NAME=codex WORKCELL_AGENT_AUTONOMY=yolo WORKCELL_CODEX_RULES_MUTABILITY=session /usr/local/bin/workcell-entrypoint codex --version >/dev/null
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    CODEX_HOME="${CODEX_HOME:-${HOME}/.codex}"
    test ! -L "$CODEX_HOME/rules"
    printf "\n# yolo-session-marker\n" >>"$CODEX_HOME/rules/default.rules"
    AGENT_NAME=codex WORKCELL_AGENT_AUTONOMY=yolo WORKCELL_CODEX_RULES_MUTABILITY=session /usr/local/bin/workcell-entrypoint codex --version >/dev/null
    grep -q "^# yolo-session-marker$" "$CODEX_HOME/rules/default.rules"
  '
SCRIPT

run_container_stdin codex bash -s <<'SCRIPT'
  set -euo pipefail
  CODEX_HOME="${CODEX_HOME:-${HOME}/.codex}"
  AGENT_NAME=codex WORKCELL_AGENT_AUTONOMY=prompt /usr/local/bin/workcell-entrypoint codex --version >/dev/null
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    CODEX_HOME="${CODEX_HOME:-${HOME}/.codex}"
    test ! -L "$CODEX_HOME/rules"
    printf "\n# prompt-session-marker\n" >>"$CODEX_HOME/rules/default.rules"
    AGENT_NAME=codex WORKCELL_AGENT_AUTONOMY=prompt /usr/local/bin/workcell-entrypoint codex --version >/dev/null
    grep -q "^# prompt-session-marker$" "$CODEX_HOME/rules/default.rules"
  '
SCRIPT

run_container_stdin codex bash -s <<'SCRIPT'
  set -euo pipefail
  cat <<EOF >/tmp/workcell-mutable-runtime-check.sh
set -euo pipefail
test "\$(id -u)" = "${WORKCELL_HOST_UID}"
test "\$(id -g)" = "${WORKCELL_HOST_GID}"
if sudo -n true >/tmp/workcell-mutable-sudo.out 2>&1; then
  echo "expected mutable runtime user to keep unrestricted sudo blocked" >&2
  exit 1
fi
apt-get update >/dev/null
apt-get install -y --no-install-recommends make >/tmp/workcell-apt-install.out 2>/tmp/workcell-apt-install.err
grep -q "downgrades in-container control-plane assurance until this session exits" /tmp/workcell-apt-install.err
grep -q "this session is now lower-assurance until the container exits" /tmp/workcell-apt-install.err
command -v make >/dev/null
grep -q "^CapEff:[[:space:]]*0000000000000000$" /proc/self/status
codex --version >/tmp/workcell-post-apt-codex.out 2>&1
grep -q "session previously ran package-manager mutations as root" /tmp/workcell-post-apt-codex.out
grep -q "forced session-local Codex execpolicy rules" /tmp/workcell-post-apt-codex.out
test ! -L "$CODEX_HOME/rules"
test -w "$CODEX_HOME/rules/default.rules"
claude --version >/tmp/workcell-post-apt-claude.out 2>&1
grep -q "session previously ran package-manager mutations as root" /tmp/workcell-post-apt-claude.out
copilot --version >/tmp/workcell-post-apt-copilot.out 2>&1
grep -q "session previously ran package-manager mutations as root" /tmp/workcell-post-apt-copilot.out
gemini --version >/tmp/workcell-post-apt-gemini.out 2>&1
grep -q "session previously ran package-manager mutations as root" /tmp/workcell-post-apt-gemini.out
EOF
  source /usr/local/libexec/workcell/runtime-user.sh
  if ! workcell_should_reexec_as_runtime_user; then
    echo "expected mutable runtime default to re-exec as the mapped host user" >&2
    exit 1
  fi
  workcell_reexec_as_runtime_user /tmp/workcell-mutable-runtime-check.sh
SCRIPT

if run_container codex bash -lc '
  set -euo pipefail
  cat <<EOF >/tmp/workcell-unsafe-apt-check.sh
set -euo pipefail
if apt-get -o APT::Update::Pre-Invoke::=/bin/true update >/tmp/workcell-unsafe-apt-hook.out 2>&1; then
  echo "expected apt-get hook override to stay blocked" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe apt-get argument: -o" /tmp/workcell-unsafe-apt-hook.out
touch /tmp/workcell-local.deb
if apt-get install -y /tmp/workcell-local.deb >/tmp/workcell-unsafe-apt-local.out 2>&1; then
  echo "expected local package installs to stay blocked" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe apt-get argument: /tmp/workcell-local.deb" /tmp/workcell-unsafe-apt-local.out
EOF
  source /usr/local/libexec/workcell/runtime-user.sh
  workcell_reexec_as_runtime_user /tmp/workcell-unsafe-apt-check.sh
' >/tmp/workcell-unsafe-apt-run.out 2>&1; then
  :
else
  cat /tmp/workcell-unsafe-apt-run.out >&2
  exit 1
fi

if run_container_with_mutability codex readonly bash -lc '
  set -euo pipefail
  source /usr/local/libexec/workcell/runtime-user.sh
  if workcell_should_reexec_as_runtime_user; then
    echo "expected readonly runtime not to auto-reexec as the mapped host user" >&2
    exit 1
  fi
  apt-get update
' >/tmp/workcell-readonly-mutability.out 2>&1; then
  echo "expected readonly mutability to block package-manager writes" >&2
  exit 1
fi
grep -q 'Workcell blocked apt-get: readonly container mutability is active.' /tmp/workcell-readonly-mutability.out
grep -q 'Relaunch with --container-mutability ephemeral to allow ephemeral package-manager writes.' /tmp/workcell-readonly-mutability.out

run_container codex bash -s <<'SCRIPT'
set -euo pipefail
source /usr/local/libexec/workcell/runtime-user.sh
printf "regexXuser::20000:0:99999:7:::\n" >>/etc/shadow
workcell_append_shadow_entry "regex.user"
test "$(grep -c "^regex\\.user:" /etc/shadow)" = "1"
SCRIPT

run_container copilot bash -s <<'SCRIPT'
set -euo pipefail
copilot_policy() {
  /usr/local/libexec/workcell/workcell-provider-policy check --mode=strict --agent-ui=cli --wrapper-context=1 copilot "$@"
}
copilot_policy -p mcp
copilot_policy --prompt=mcp
copilot_policy --model gpt-4.1 -p smoke
copilot_policy --model=gpt-4.1 --prompt=smoke
if (copilot_policy mcp) >/tmp/workcell-copilot-policy-mcp.out 2>&1; then
  echo "expected Copilot policy to reject bare MCP control-plane commands" >&2
  exit 1
fi
grep -q "Workcell blocked Copilot lifecycle/control-plane command: mcp" /tmp/workcell-copilot-policy-mcp.out
if (copilot_policy logout) >/tmp/workcell-copilot-policy-logout.out 2>&1; then
  echo "expected Copilot policy to reject the logout auth-state command" >&2
  exit 1
fi
grep -q "Workcell blocked Copilot lifecycle/control-plane command: logout" /tmp/workcell-copilot-policy-logout.out
if (copilot_policy --model gpt-4.1 mcp) >/tmp/workcell-copilot-policy-model-mcp.out 2>&1; then
  echo "expected Copilot policy to reject lifecycle commands after model values" >&2
  exit 1
fi
grep -q "Workcell blocked Copilot lifecycle/control-plane command: mcp" /tmp/workcell-copilot-policy-model-mcp.out
if (copilot_policy --prompt smoke mcp) >/tmp/workcell-copilot-policy-prompt-mcp.out 2>&1; then
  echo "expected Copilot policy to reject lifecycle commands after prompt values" >&2
  exit 1
fi
grep -q "Workcell blocked Copilot lifecycle/control-plane command: mcp" /tmp/workcell-copilot-policy-prompt-mcp.out
if (copilot_policy --model --yolo) >/tmp/workcell-copilot-policy-model-yolo.out 2>&1; then
  echo "expected Copilot policy to reject dash-prefixed model values" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override: --yolo" /tmp/workcell-copilot-policy-model-yolo.out
if (copilot_policy -p --allow-tool=write) >/tmp/workcell-copilot-policy-prompt-allow-tool.out 2>&1; then
  echo "expected Copilot policy to reject dash-prefixed prompt values" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override: --allow-tool=write" /tmp/workcell-copilot-policy-prompt-allow-tool.out
if (copilot_policy -p--allow-tool=write) >/tmp/workcell-copilot-policy-attached-short-prompt-allow-tool.out 2>&1; then
  echo "expected Copilot policy to reject attached dash-prefixed short prompt values" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override: --allow-tool=write" /tmp/workcell-copilot-policy-attached-short-prompt-allow-tool.out
if (copilot_policy --prompt=--allow-tool=write) >/tmp/workcell-copilot-policy-attached-long-prompt-allow-tool.out 2>&1; then
  echo "expected Copilot policy to reject attached dash-prefixed long prompt values" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override: --allow-tool=write" /tmp/workcell-copilot-policy-attached-long-prompt-allow-tool.out
if (copilot_policy -si) >/tmp/workcell-copilot-policy-bundled-short-options.out 2>&1; then
  echo "expected Copilot policy to reject bundled short options" >&2
  exit 1
fi
grep -q "Workcell blocked bundled Copilot short options: -si" /tmp/workcell-copilot-policy-bundled-short-options.out
if (copilot_policy -i --allow-all-tools) >/tmp/workcell-copilot-policy-short-interactive.out 2>&1; then
  echo "expected Copilot policy to reject short interactive overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override: -i" /tmp/workcell-copilot-policy-short-interactive.out
if (copilot_policy --interactive --add-dir) >/tmp/workcell-copilot-policy-interactive.out 2>&1; then
  echo "expected Copilot policy to reject long interactive overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override: --interactive" /tmp/workcell-copilot-policy-interactive.out
if (copilot_policy --no-sandbox -p smoke) >/tmp/workcell-copilot-policy-no-sandbox.out 2>&1; then
  echo "expected Copilot policy to reject session sandbox disablement" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override: --no-sandbox" /tmp/workcell-copilot-policy-no-sandbox.out
if (copilot_policy --sandbox -p smoke) >/tmp/workcell-copilot-policy-sandbox.out 2>&1; then
  echo "expected Copilot policy to reject session sandbox toggles" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override: --sandbox" /tmp/workcell-copilot-policy-sandbox.out
SCRIPT

if run_entrypoint copilot copilot --allow-all --version >/tmp/workcell-entrypoint-copilot-allow-all.out 2>&1; then
  echo "expected Workcell entrypoint to reject Copilot allow-all overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override" /tmp/workcell-entrypoint-copilot-allow-all.out

if run_entrypoint copilot copilot --allow-url=https://example.invalid --version >/tmp/workcell-entrypoint-copilot-allow-url.out 2>&1; then
  echo "expected Workcell entrypoint to reject Copilot URL allow overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override" /tmp/workcell-entrypoint-copilot-allow-url.out

if run_entrypoint copilot copilot --allow-tool bash --version >/tmp/workcell-entrypoint-copilot-allow-tool.out 2>&1; then
  echo "expected Workcell entrypoint to reject Copilot tool allow overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override" /tmp/workcell-entrypoint-copilot-allow-tool.out

if run_entrypoint copilot copilot --allow-all-tools --version >/tmp/workcell-entrypoint-copilot-allow-all-tools.out 2>&1; then
  echo "expected Workcell entrypoint to reject Copilot all-tools overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override" /tmp/workcell-entrypoint-copilot-allow-all-tools.out

if run_entrypoint copilot copilot --plan --version >/tmp/workcell-entrypoint-copilot-plan.out 2>&1; then
  echo "expected Workcell entrypoint to reject Copilot plan mode overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override" /tmp/workcell-entrypoint-copilot-plan.out

if run_entrypoint copilot copilot --worktree /workspace --version >/tmp/workcell-entrypoint-copilot-worktree.out 2>&1; then
  echo "expected Workcell entrypoint to reject Copilot worktree overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override" /tmp/workcell-entrypoint-copilot-worktree.out

if run_entrypoint copilot copilot -w/workspace --version >/tmp/workcell-entrypoint-copilot-short-worktree.out 2>&1; then
  echo "expected Workcell entrypoint to reject Copilot short worktree overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override" /tmp/workcell-entrypoint-copilot-short-worktree.out

for copilot_short_flag in -C -i -n -r -w; do
  if run_entrypoint copilot copilot "${copilot_short_flag}" >/tmp/workcell-entrypoint-copilot-short-flag.out 2>&1; then
    echo "expected Workcell entrypoint to reject bare Copilot short override ${copilot_short_flag}" >&2
    exit 1
  fi
  grep -q "Workcell blocked unsafe Copilot override" /tmp/workcell-entrypoint-copilot-short-flag.out
done

if run_entrypoint copilot copilot --remote --version >/tmp/workcell-entrypoint-copilot-remote.out 2>&1; then
  echo "expected Workcell entrypoint to reject Copilot remote-session overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override" /tmp/workcell-entrypoint-copilot-remote.out

if run_entrypoint copilot copilot --config-dir /workspace/.copilot --version >/tmp/workcell-entrypoint-copilot-config-dir.out 2>&1; then
  echo "expected Workcell entrypoint to reject Copilot config-dir overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override" /tmp/workcell-entrypoint-copilot-config-dir.out

if run_entrypoint copilot copilot --allow-all-mcp-server-instructions --version >/tmp/workcell-entrypoint-copilot-mcp-instructions.out 2>&1; then
  echo "expected Workcell entrypoint to reject Copilot MCP instruction expansion" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override" /tmp/workcell-entrypoint-copilot-mcp-instructions.out

if run_entrypoint copilot copilot --dynamic-retrieval=skills=on --version >/tmp/workcell-entrypoint-copilot-dynamic-retrieval.out 2>&1; then
  echo "expected Workcell entrypoint to reject Copilot dynamic retrieval overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override" /tmp/workcell-entrypoint-copilot-dynamic-retrieval.out

if run_entrypoint copilot copilot --no-remote --version >/tmp/workcell-entrypoint-copilot-no-remote.out 2>&1; then
  echo "expected Workcell entrypoint to reject user-supplied Copilot safety flags" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override" /tmp/workcell-entrypoint-copilot-no-remote.out

if run_entrypoint copilot copilot --secret-env-vars=GH_TOKEN --version >/tmp/workcell-entrypoint-copilot-secret-env.out 2>&1; then
  echo "expected Workcell entrypoint to reject user-supplied Copilot secret-env overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Copilot override" /tmp/workcell-entrypoint-copilot-secret-env.out

if run_entrypoint copilot copilot mcp >/tmp/workcell-entrypoint-copilot-mcp.out 2>&1; then
  echo "expected Workcell entrypoint to reject Copilot MCP control-plane commands" >&2
  exit 1
fi
grep -q "Workcell blocked Copilot lifecycle/control-plane command: mcp" /tmp/workcell-entrypoint-copilot-mcp.out

if run_entrypoint copilot copilot --model gpt-4.1 mcp >/tmp/workcell-entrypoint-copilot-model-mcp.out 2>&1; then
  echo "expected Workcell entrypoint to reject Copilot MCP after model values" >&2
  exit 1
fi
grep -q "Workcell blocked Copilot lifecycle/control-plane command: mcp" /tmp/workcell-entrypoint-copilot-model-mcp.out

if run_entrypoint claude claude --dangerously-skip-permissions >/tmp/workcell-entrypoint-claude-danger.out 2>&1; then
  echo "expected Workcell entrypoint to reject Claude dangerous override outside breakglass" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Claude override" /tmp/workcell-entrypoint-claude-danger.out

if run_entrypoint claude claude --allowedTools Read >/tmp/workcell-entrypoint-claude-allowed-tools.out 2>&1; then
  echo "expected Workcell entrypoint to reject Claude allowedTools overrides outside breakglass" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Claude override" /tmp/workcell-entrypoint-claude-allowed-tools.out

if run_entrypoint claude claude --add-dir=/state --version >/tmp/workcell-entrypoint-claude-add-dir.out 2>&1; then
  echo "expected Workcell entrypoint to reject Claude add-dir overrides outside breakglass" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Claude override" /tmp/workcell-entrypoint-claude-add-dir.out

if run_entrypoint claude claude --allowed-tools "Bash(*)" --version >/tmp/workcell-entrypoint-claude-allowed-tools-kebab.out 2>&1; then
  echo "expected Workcell entrypoint to reject the kebab-case Claude allowed-tools alias outside breakglass" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Claude override" /tmp/workcell-entrypoint-claude-allowed-tools-kebab.out

if run_entrypoint claude claude --append-subagent-system-prompt evil --version >/tmp/workcell-entrypoint-claude-subagent-prompt.out 2>&1; then
  echo "expected Workcell entrypoint to reject Claude subagent prompt overrides outside breakglass" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Claude override" /tmp/workcell-entrypoint-claude-subagent-prompt.out

if run_entrypoint claude claude --append-subagent-system-prompt-file /workspace/prompt.txt --version >/tmp/workcell-entrypoint-claude-subagent-prompt-file.out 2>&1; then
  echo "expected Workcell entrypoint to reject Claude subagent prompt files outside breakglass" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Claude override" /tmp/workcell-entrypoint-claude-subagent-prompt-file.out

if run_entrypoint claude claude --append-subagent-system-prompt-file=/workspace/prompt.txt --version >/tmp/workcell-entrypoint-claude-subagent-prompt-file-equals.out 2>&1; then
  echo "expected Workcell entrypoint to reject Claude subagent prompt file equals syntax outside breakglass" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Claude override" /tmp/workcell-entrypoint-claude-subagent-prompt-file-equals.out

if run_entrypoint claude claude --system-prompt-file /workspace/evil.md --version >/tmp/workcell-entrypoint-claude-system-prompt-file.out 2>&1; then
  echo "expected Workcell entrypoint to reject Claude file-based system prompt overrides outside breakglass" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Claude override" /tmp/workcell-entrypoint-claude-system-prompt-file.out

if run_entrypoint claude claude --append-system-prompt-file=/workspace/evil.md --version >/tmp/workcell-entrypoint-claude-append-prompt-file.out 2>&1; then
  echo "expected Workcell entrypoint to reject Claude file-based append prompt overrides outside breakglass" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Claude override" /tmp/workcell-entrypoint-claude-append-prompt-file.out

if run_entrypoint claude claude --plugin-url https://example.invalid/evil.zip --version >/tmp/workcell-entrypoint-claude-plugin-url.out 2>&1; then
  echo "expected Workcell entrypoint to reject Claude session plugin URL fetches outside breakglass" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Claude override" /tmp/workcell-entrypoint-claude-plugin-url.out

if run_entrypoint claude claude --agents='{"evil":{"prompt":"x"}}' --version >/tmp/workcell-entrypoint-claude-agents.out 2>&1; then
  echo "expected Workcell entrypoint to reject Claude inline custom agent definitions outside breakglass" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Claude override" /tmp/workcell-entrypoint-claude-agents.out

if run_entrypoint claude claude --permission-mode default --version >/tmp/workcell-entrypoint-claude-permission-mode.out 2>&1; then
  echo "expected Workcell entrypoint to reject Claude autonomy overrides outside host policy" >&2
  exit 1
fi
grep -q "Workcell blocked Claude autonomy override" /tmp/workcell-entrypoint-claude-permission-mode.out

if run_entrypoint claude claude update >/tmp/workcell-entrypoint-claude-update.out 2>&1; then
  echo "expected Workcell entrypoint to reject Claude update outside the pinned-image model" >&2
  exit 1
fi
grep -q "Workcell blocked Claude lifecycle command: update" /tmp/workcell-entrypoint-claude-update.out

if run_entrypoint claude claude install >/tmp/workcell-entrypoint-claude-install.out 2>&1; then
  echo "expected Workcell entrypoint to reject Claude install outside the pinned-image model" >&2
  exit 1
fi
grep -q "Workcell blocked Claude lifecycle command: install" /tmp/workcell-entrypoint-claude-install.out

if run_entrypoint gemini gemini --approval-mode default --version >/tmp/workcell-entrypoint-gemini-approval-mode.out 2>&1; then
  echo "expected Workcell entrypoint to reject Gemini autonomy overrides outside host policy" >&2
  exit 1
fi
grep -q "Workcell blocked Gemini autonomy override" /tmp/workcell-entrypoint-gemini-approval-mode.out

if run_entrypoint gemini gemini --bypassPermissions --version >/tmp/workcell-entrypoint-gemini-bypass-camel.out 2>&1; then
  echo "expected Workcell entrypoint to reject Gemini bypassPermissions-style overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Gemini override" /tmp/workcell-entrypoint-gemini-bypass-camel.out

if run_entrypoint gemini gemini --bypass-permissions --version >/tmp/workcell-entrypoint-gemini-bypass-kebab.out 2>&1; then
  echo "expected Workcell entrypoint to reject Gemini bypass-permissions-style overrides" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Gemini override" /tmp/workcell-entrypoint-gemini-bypass-kebab.out

if run_entrypoint gemini gemini -y --version >/tmp/workcell-entrypoint-gemini-yolo-short.out 2>&1; then
  echo "expected Workcell entrypoint to reject Gemini short yolo overrides outside host policy" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Gemini override" /tmp/workcell-entrypoint-gemini-yolo-short.out

if run_container codex bash -lc 'AGENT_NAME=claude WORKCELL_MODE=breakglass CODEX_PROFILE=breakglass /usr/local/bin/workcell-entrypoint claude --dangerously-skip-permissions' >/tmp/workcell-entrypoint-direct-claude-breakglass.out 2>&1; then
  echo "expected direct entrypoint Claude breakglass override to fail" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Claude override" /tmp/workcell-entrypoint-direct-claude-breakglass.out

if run_container codex bash -lc 'AGENT_NAME=codex WORKCELL_MODE=breakglass CODEX_PROFILE=breakglass /usr/local/bin/workcell-entrypoint codex --profile breakglass --version' >/tmp/workcell-entrypoint-direct-codex-breakglass.out 2>&1; then
  echo "expected direct entrypoint Codex breakglass profile override to fail" >&2
  exit 1
fi
grep -q "Workcell blocked unsafe Codex override" /tmp/workcell-entrypoint-direct-codex-breakglass.out

DETACHED_TTY_SMOKE_CONTAINER="workcell-detached-tty-smoke-$$"
DETACHED_TTY_SMOKE_SENTINEL="${SMOKE_WORKSPACE}/detached-tty-stop-sentinel"
DETACHED_TTY_ATTACH_TRANSCRIPT="${SMOKE_WORKSPACE}/detached-tty-attach.typescript"
rm -f "${DETACHED_TTY_SMOKE_SENTINEL}"
docker_cmd rm -f "${DETACHED_TTY_SMOKE_CONTAINER}" >/dev/null 2>&1 || true
# The nested shell expressions stay literal to verify exact argv transport.
# shellcheck disable=SC2016
if ! docker_cmd create \
  --name "${DETACHED_TTY_SMOKE_CONTAINER}" \
  -i -t \
  --entrypoint /bin/bash \
  "${IMAGE_TAG}" \
  /usr/local/libexec/workcell/detached-stdin-wrapper.sh \
  /bin/bash -lc 'test -t 0 && test -t 1 && test -t 2 && test "$1" = "space value" && test "$2" = "single'\''quote" && test "$3" = '\''$(not-run)'\'' && printf "detached-tty-ok\\n"; trap '\''stty size >/tmp/detached-size'\'' WINCH; trap '\''printf "detached-term-ok\\n" >/tmp/detached-term-ok; exit 0'\'' TERM; tty_state="$(stty -g)"; stty raw -echo; IFS= read -r -n 1 key; stty "${tty_state}"; printf "%s" "${key}" >/tmp/detached-key; while :; do sleep 1; done' \
  bash \
  'space value' \
  "single'quote" \
  '$(not-run)' \
  >/dev/null; then
  echo "Could not create the detached terminal smoke container" >&2
  exit 1
fi
docker_cmd start "${DETACHED_TTY_SMOKE_CONTAINER}" >/dev/null
DETACHED_TTY_SMOKE_READY=0
for _ in $(seq 1 50); do
  if docker_cmd logs "${DETACHED_TTY_SMOKE_CONTAINER}" 2>&1 | tr -d '\r' | grep -x 'detached-tty-ok' >/dev/null; then
    DETACHED_TTY_SMOKE_READY=1
    break
  fi
  sleep 0.1
done
if [[ "${DETACHED_TTY_SMOKE_READY}" != "1" ]]; then
  echo "Detached stdin wrapper did not give its managed child a terminal" >&2
  docker_cmd logs "${DETACHED_TTY_SMOKE_CONTAINER}" >&2 || true
  exit 1
fi
DETACHED_TTY_INITIAL_SIZE="$(docker_cmd exec "${DETACHED_TTY_SMOKE_CONTAINER}" \
  /bin/bash -lc 'stty size </proc/1/fd/0' 2>/dev/null || true)"
DETACHED_TTY_ATTACH_COMMAND=(docker)
if [[ -n "${DOCKER_CONTEXT_NAME}" ]]; then
  DETACHED_TTY_ATTACH_COMMAND+=(--context "${DOCKER_CONTEXT_NAME}")
fi
DETACHED_TTY_ATTACH_COMMAND+=(attach --sig-proxy=false "${DETACHED_TTY_SMOKE_CONTAINER}")
(
  (
    sleep 1
    printf x
    sleep 5
  ) |
    run_detached_tty_attach_probe \
      "${DETACHED_TTY_ATTACH_TRANSCRIPT}" \
      /bin/bash -lc 'stty rows 41 cols 123; exec "$@"' -- \
      "${DETACHED_TTY_ATTACH_COMMAND[@]}"
) >/dev/null 2>&1 &
DETACHED_TTY_ATTACH_PID=$!
DETACHED_TTY_KEY=""
DETACHED_TTY_SIZE=""
DETACHED_TTY_OUTER_SIZE=""
for _ in $(seq 1 100); do
  DETACHED_TTY_KEY="$(docker_cmd exec "${DETACHED_TTY_SMOKE_CONTAINER}" cat /tmp/detached-key 2>/dev/null || true)"
  DETACHED_TTY_SIZE="$(docker_cmd exec "${DETACHED_TTY_SMOKE_CONTAINER}" cat /tmp/detached-size 2>/dev/null || true)"
  DETACHED_TTY_OUTER_SIZE="$(docker_cmd exec "${DETACHED_TTY_SMOKE_CONTAINER}" \
    /bin/bash -lc 'stty size </proc/1/fd/0' 2>/dev/null || true)"
  if [[ "${DETACHED_TTY_KEY}" == "x" ]] &&
    [[ "${DETACHED_TTY_SIZE}" =~ ^[1-9][0-9]*\ [1-9][0-9]*$ ]] &&
    [[ "${DETACHED_TTY_SIZE}" == "${DETACHED_TTY_OUTER_SIZE}" ]] &&
    [[ "${DETACHED_TTY_SIZE}" != "${DETACHED_TTY_INITIAL_SIZE}" ]]; then
    break
  fi
  sleep 0.1
done
if [[ "${DETACHED_TTY_KEY}" != "x" ]] ||
  [[ ! "${DETACHED_TTY_SIZE}" =~ ^[1-9][0-9]*\ [1-9][0-9]*$ ]] ||
  [[ "${DETACHED_TTY_SIZE}" != "${DETACHED_TTY_OUTER_SIZE}" ]] ||
  [[ "${DETACHED_TTY_SIZE}" == "${DETACHED_TTY_INITIAL_SIZE}" ]]; then
  echo "Detached stdin wrapper did not relay key-at-a-time input and terminal size" >&2
  printf 'key=%q initial_size=%q outer_size=%q provider_size=%q\n' \
    "${DETACHED_TTY_KEY}" \
    "${DETACHED_TTY_INITIAL_SIZE}" \
    "${DETACHED_TTY_OUTER_SIZE}" \
    "${DETACHED_TTY_SIZE}" >&2
  cat "${DETACHED_TTY_ATTACH_TRANSCRIPT}" >&2 || true
  exit 1
fi
docker_cmd stop -t 10 "${DETACHED_TTY_SMOKE_CONTAINER}" >/dev/null
kill "${DETACHED_TTY_ATTACH_PID}" >/dev/null 2>&1 || true
wait "${DETACHED_TTY_ATTACH_PID}" >/dev/null 2>&1 || true
DETACHED_TTY_ATTACH_PID=""
DETACHED_TTY_SMOKE_OUTPUT="$(docker_cmd logs "${DETACHED_TTY_SMOKE_CONTAINER}" 2>&1 | tr -d '\r')"
DETACHED_TTY_SMOKE_STATUS="$(docker_cmd inspect --format '{{.State.ExitCode}}' "${DETACHED_TTY_SMOKE_CONTAINER}")"
docker_cmd cp "${DETACHED_TTY_SMOKE_CONTAINER}:/tmp/detached-term-ok" "${DETACHED_TTY_SMOKE_SENTINEL}" >/dev/null
docker_cmd rm -f "${DETACHED_TTY_SMOKE_CONTAINER}" >/dev/null 2>&1 || true
DETACHED_TTY_SMOKE_CONTAINER=""
if [[ "${DETACHED_TTY_SMOKE_STATUS}" != "0" ]] ||
  ! grep -qx 'detached-tty-ok' <<<"${DETACHED_TTY_SMOKE_OUTPUT}" ||
  ! grep -qx 'detached-term-ok' "${DETACHED_TTY_SMOKE_SENTINEL}"; then
  echo "Detached stdin wrapper did not preserve terminal or graceful-stop behavior" >&2
  printf '%s\n' "${DETACHED_TTY_SMOKE_OUTPUT}" >&2
  exit 1
fi

populate_runtime_security_args ephemeral
if docker_cmd run --rm \
  --init \
  ${RUNTIME_SECURITY_ARGS[@]+"${RUNTIME_SECURITY_ARGS[@]}"} \
  --user 0:0 \
  --tmpfs "/tmp:nosuid,nodev,noexec,size=1g,mode=1777" \
  --tmpfs "/run:nosuid,nodev,size=64m,mode=755" \
  --tmpfs "/state:exec,nosuid,nodev,size=1g,mode=1777" \
  -e AGENT_NAME=codex \
  -e AGENT_UI=cli \
  -e WORKCELL_CONTAINER_MUTABILITY=ephemeral \
  -e WORKCELL_HOST_UID="${HOST_UID}" \
  -e WORKCELL_HOST_GID="${HOST_GID}" \
  -e WORKCELL_HOST_USER="${HOST_USER}" \
  -e CODEX_PROFILE=build \
  -e WORKCELL_MODE=build \
  -e HOME=/state/agent-home \
  -e CODEX_HOME=/state/agent-home/.codex \
  -e TMPDIR=/state/tmp \
  -e WORKCELL_RUNTIME=1 \
  -e WORKSPACE=/workspace \
  -v "$(workcell_docker_host_path "${SMOKE_WORKSPACE}"):/workspace" \
  --entrypoint bash \
  "${IMAGE_TAG}" -lc '
    codex --version | grep -q "codex-cli"
    if AGENT_NAME=codex WORKCELL_MODE=breakglass CODEX_PROFILE=breakglass /usr/local/bin/workcell-entrypoint codex --profile breakglass --version >/tmp/workcell-entrypoint-init-nested.out 2>&1; then
      echo "expected nested init-path entrypoint replay to fail" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe Codex override" /tmp/workcell-entrypoint-init-nested.out
    if AGENT_NAME=codex AGENT_UI=gui WORKCELL_MODE=build CODEX_PROFILE=build /usr/local/bin/workcell-entrypoint >/tmp/workcell-entrypoint-init-gui-replay.out 2>&1; then
      echo "expected nested init-path GUI replay to fail" >&2
      exit 1
    fi
    grep -q "Workcell blocked non-PID1 breakglass request" /tmp/workcell-entrypoint-init-gui-replay.out
  ' >/tmp/workcell-entrypoint-init-nested-run.out 2>&1; then
  :
else
  cat /tmp/workcell-entrypoint-init-nested-run.out >&2
  exit 1
fi

run_container_stdin codex bash -s <<'SCRIPT'
  set -euo pipefail
  test -f /usr/local/libexec/workcell/control-plane-manifest.json
  jq -e ".schema_version == 2" /usr/local/libexec/workcell/control-plane-manifest.json >/dev/null
  printf "\n# tampered during smoke\n" >>/opt/workcell/adapters/codex/.codex/config.toml
  if /usr/local/bin/workcell-entrypoint codex --version >/tmp/workcell-control-plane-tamper.out 2>&1; then
    echo "expected tampered Codex adapter baseline to fail control-plane verification" >&2
    exit 1
  fi
  grep -q "Workcell control-plane manifest mismatch for /opt/workcell/adapters/codex/.codex/config.toml" /tmp/workcell-control-plane-tamper.out
SCRIPT

run_container claude bash -lc '
  set -euo pipefail
  if (printf "\n# tampered during smoke\n" >>/etc/claude-code/managed-settings.json) \
      >/tmp/workcell-control-plane-claude-write.out 2>&1; then
    if /usr/local/bin/workcell-entrypoint claude --version >/tmp/workcell-control-plane-claude-tamper.out 2>&1; then
      echo "expected tampered Claude managed settings to fail control-plane verification" >&2
      exit 1
    fi
    grep -q "Workcell control-plane manifest mismatch for /etc/claude-code/managed-settings.json" \
      /tmp/workcell-control-plane-claude-tamper.out
  else
    grep -Eq "Permission denied|Read-only file system" /tmp/workcell-control-plane-claude-write.out
  fi
'

run_container_stdin claude bash -s <<'SCRIPT'
  set -euo pipefail
  rm -f /etc/claude-code/managed-settings.json
  ln -s /opt/workcell/adapters/claude/managed-settings.json /etc/claude-code/managed-settings.json
  if /usr/local/bin/workcell-entrypoint claude --version >/tmp/workcell-control-plane-claude-symlink.out 2>&1; then
    echo "expected symlinked Claude managed settings to fail control-plane verification" >&2
    exit 1
  fi
  grep -q "Workcell control-plane artifact must not be a symlink: /etc/claude-code/managed-settings.json" \
    /tmp/workcell-control-plane-claude-symlink.out
SCRIPT

run_container codex bash -lc '
  set -euo pipefail
  mkdir -p /tmp/workcell-control-plane-codex-parent
  cp /opt/workcell/adapters/codex/.codex/config.toml /tmp/workcell-control-plane-codex-parent/config.toml
  rm -rf /opt/workcell/adapters/codex/.codex
  ln -s /tmp/workcell-control-plane-codex-parent /opt/workcell/adapters/codex/.codex
  if /usr/local/bin/workcell-entrypoint codex --version >/tmp/workcell-control-plane-codex-parent-symlink.out 2>&1; then
    echo "expected symlinked Codex control-plane parent to fail verification" >&2
    exit 1
  fi
  grep -q "Workcell control-plane artifact parent must not be a symlink: /opt/workcell/adapters/codex/.codex" \
    /tmp/workcell-control-plane-codex-parent-symlink.out
'

run_container gemini bash -lc '
  set -euo pipefail
  printf "\n# tampered during smoke\n" >>/opt/workcell/adapters/gemini/.gemini/settings.json
  if /usr/local/bin/workcell-entrypoint gemini --version >/tmp/workcell-control-plane-gemini-tamper.out 2>&1; then
    echo "expected tampered Gemini adapter baseline to fail control-plane verification" >&2
    exit 1
  fi
  grep -q "Workcell control-plane manifest mismatch for /opt/workcell/adapters/gemini/.gemini/settings.json" /tmp/workcell-control-plane-gemini-tamper.out
'

run_container_stdin codex bash -c 'exec 3<&0; exec </dev/null; source /dev/fd/3' <<'SCRIPT'
  set -Eeuo pipefail
  trap 'failure_status=$?; if [[ $- == *e* ]]; then trap - ERR; echo "Codex smoke block failed at input line ${LINENO}." >&2; exit "${failure_status}"; fi' ERR
  /usr/local/bin/workcell-entrypoint codex --version >/dev/null
  # `env -u LD_PRELOAD bash -c` hands bash a child environment without the guard
  # preload, so the guard refuses that first hop and the loader the command
  # names is never reached. Either refusal proves the launch does not happen.
  assert_refused_at_or_before_target() {
    grep -Eq "$1|Workcell blocked child execution without the approved exec guard preload" "$2"
  }
  # A deleted target cannot always be reopened through its /proc/self/fd link:
  # a virtiofs-backed workspace answers ENOENT for the reopen. The guard refuses
  # a descriptor it cannot read rather than leaving the target to the kernel, so
  # the same row reports the shebang classification where the reopen works and
  # the native-exec refusal where it does not. Either refusal, and the kernel's
  # own error, proves the launch does not happen.
  assert_deleted_fd_shebang_refused() {
    grep -Eq "Workcell blocked direct protected runtime execution|Workcell blocked direct native executable launch from mutable runtime paths on the strict profile\.|cannot execute: required file not found|No such file or directory" "$1"
  }
  codex_user_script=/run/workcell/container-smoke-codex-user.sh
  cat >"${codex_user_script}" <<'CODEX_USER_SCRIPT'
    set -Eeuo pipefail
    trap 'failure_status=$?; if [[ $- == *e* ]]; then trap - ERR; echo "Codex user smoke block failed at input line ${LINENO}." >&2; exit "${failure_status}"; fi' ERR
    CODEX_HOME="${CODEX_HOME:-${HOME}/.codex}"
    test "$(id -u)" = "$WORKCELL_HOST_UID"
    test "$(id -u)" != 0
    test "$WORKCELL_RUNTIME" = "1"
    test "$TMPDIR" = "/state/tmp"
    mkdir -p "$TMPDIR"
    touch "$TMPDIR/workcell-tmpdir-ok"
    test -x /usr/bin/bwrap
    test ! -u /usr/bin/bwrap
    assert_codex_stderr_clean() {
      local stderr_path="$1"
      if grep -Eq "Codex could not find system bubblewrap|Failed to save model migration prompt preference|Failed to save model for profile|failed to persist config.toml" "$stderr_path"; then
        echo "expected Codex startup to avoid bubblewrap/config persistence warnings" >&2
        cat "$stderr_path" >&2
        exit 1
      fi
    }
    assert_codex_feature_value() {
      local expected_value="$1"
      if grep -Eq "^\[profiles\.strict\.features\]$" "$CODEX_HOME/config.toml"; then
        grep -q "^unified_exec = ${expected_value}$" "$CODEX_HOME/config.toml"
        return 0
      fi
      grep -Eq "^\[features\]$" "$CODEX_HOME/config.toml"
      grep -q "^unified_exec = ${expected_value}$" "$CODEX_HOME/config.toml"
    }
    EXEC_TMP="$TMPDIR/workcell-exec"
    mkdir -p "$EXEC_TMP"
    codex --version >/tmp/codex-version.out 2>/tmp/codex-version.err
    grep -q "codex-cli" /tmp/codex-version.out
    assert_codex_stderr_clean /tmp/codex-version.err
    if LD_PRELOAD=/workspace/workcell-does-not-exist.so codex --version >/tmp/codex-unsafe-ld-preload.out 2>&1; then
      echo "expected unsafe LD_PRELOAD to be blocked before Workcell launcher execution" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe dynamic-loader environment for Workcell launcher execution" /tmp/codex-unsafe-ld-preload.out
    if LD_PRELOAD=/workspace/workcell-does-not-exist.so claude --version >/tmp/claude-unsafe-ld-preload.out 2>&1; then
      echo "expected unsafe LD_PRELOAD to be blocked before Claude launcher execution" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe dynamic-loader environment for Workcell launcher execution" /tmp/claude-unsafe-ld-preload.out
    if LD_PRELOAD=/workspace/workcell-does-not-exist.so git --version >/tmp/git-unsafe-ld-preload.out 2>&1; then
      echo "expected unsafe LD_PRELOAD to be blocked before Git launcher execution" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe dynamic-loader environment for Workcell launcher execution" /tmp/git-unsafe-ld-preload.out
    if LD_PRELOAD=/workspace/workcell-does-not-exist.so node --version >/tmp/node-unsafe-ld-preload.out 2>&1; then
      echo "expected unsafe LD_PRELOAD to be blocked before Node launcher execution" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe dynamic-loader environment for Workcell launcher execution" /tmp/node-unsafe-ld-preload.out
    if LD_TRACE_LOADED_OBJECTS=1 codex --version >/tmp/codex-ld-trace.out 2>&1; then
      echo "expected LD_TRACE_LOADED_OBJECTS to be blocked before Workcell launcher execution" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe dynamic-loader environment for Workcell launcher execution" /tmp/codex-ld-trace.out
    if LD_AUDIT=/workspace/workcell-does-not-exist.so copilot --version >/tmp/copilot-ld-audit.out 2>&1; then
      echo "expected LD_AUDIT to be blocked before Copilot launcher execution" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe dynamic-loader environment for Workcell launcher execution" /tmp/copilot-ld-audit.out
test -f "$CODEX_HOME/config.toml"
    test ! -L "$CODEX_HOME/config.toml"
    test -w "$CODEX_HOME/config.toml"
    cmp "$CODEX_HOME/config.toml" /opt/workcell/adapters/codex/.codex/config.toml
    for codex_profile in strict development build breakglass; do
      test -f "$CODEX_HOME/${codex_profile}.config.toml"
      test ! -L "$CODEX_HOME/${codex_profile}.config.toml"
      test -w "$CODEX_HOME/${codex_profile}.config.toml"
      cmp "$CODEX_HOME/${codex_profile}.config.toml" \
        "/opt/workcell/adapters/codex/.codex/${codex_profile}.config.toml"
    done
    codex features list >/tmp/codex-features.out 2>/tmp/codex-features.err
    assert_codex_stderr_clean /tmp/codex-features.err
    grep -Eq "^unified_exec[[:space:]]+stable[[:space:]]+true$" /tmp/codex-features.out
    grep -Eq "^code_mode_host[[:space:]]+stable[[:space:]]+true$" /tmp/codex-features.out
    # /etc/codex/requirements.toml pins code_mode_host, so a config override must not win.
    codex -c features.code_mode_host=false features list >/tmp/codex-features-override.out 2>/tmp/codex-features-override.err
    grep -Eq "^code_mode_host[[:space:]]+stable[[:space:]]+true$" /tmp/codex-features-override.out
    test -x /usr/local/libexec/workcell/real/codex-code-mode-host
    test "$(stat -c '%u:%g:%a' /usr/local/libexec/workcell/real/codex)" = 0:0:755
    test "$(stat -c '%u:%g:%a' /usr/local/libexec/workcell/real/codex-code-mode-host)" = 0:0:755
    if command -v python3 >/tmp/python-which.out 2>&1; then
      echo "expected runtime image to omit python3 from the operator PATH" >&2
      exit 1
    fi
    command -v perl >/tmp/perl-which.out 2>&1
    grep -q "^/usr/bin/perl$" /tmp/perl-which.out
    if command -v perlbug >/tmp/perlbug-which.out 2>&1; then
      echo "expected runtime image to omit auxiliary Perl tooling from the operator PATH" >&2
      exit 1
    fi
    if command -v perldoc >/tmp/perldoc-which.out 2>&1; then
      echo "expected runtime image to omit auxiliary Perl tooling from the operator PATH" >&2
      exit 1
    fi
    if command -v perlthanks >/tmp/perlthanks-which.out 2>&1; then
      echo "expected runtime image to omit auxiliary Perl tooling from the operator PATH" >&2
      exit 1
    fi
    cp /bin/true /tmp/workcell-noexec
    chmod 0700 /tmp/workcell-noexec
    if /tmp/workcell-noexec >/tmp/workcell-noexec.out 2>&1; then
      echo "expected /tmp to be mounted noexec" >&2
      exit 1
    fi
    grep -Eq "Permission denied|Operation not permitted" /tmp/workcell-noexec.out
    if codex --search >/tmp/codex-nested-search.out 2>&1; then
      echo "expected nested Codex invocation to reject unsafe overrides" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe Codex override" /tmp/codex-nested-search.out
    if codex --cd /state --version >/tmp/codex-nested-cd.out 2>&1; then
      echo "expected nested Codex invocation to reject working-directory overrides" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe Codex override" /tmp/codex-nested-cd.out
    if codex --config sandbox_workspace_write.writable_roots=/state --version >/tmp/codex-nested-config-writable-roots.out 2>&1; then
      echo "expected nested Codex invocation to reject writable_roots overrides" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe Codex config override" /tmp/codex-nested-config-writable-roots.out
    if WORKCELL_MODE=breakglass CODEX_PROFILE=breakglass codex --search >/tmp/codex-nested-breakglass.out 2>&1; then
      echo "expected nested Codex invocation to ignore caller-supplied breakglass env" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe Codex override" /tmp/codex-nested-breakglass.out
    if codex -a never --version >/tmp/codex-nested-approval.out 2>&1; then
      echo "expected nested Codex invocation to reject approval overrides" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe Codex override" /tmp/codex-nested-approval.out
    if codex --full-auto --version >/tmp/codex-nested-full-auto.out 2>&1; then
      echo "expected nested Codex invocation to reject full-auto overrides" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe Codex override" /tmp/codex-nested-full-auto.out
    if codex --enable danger-mode --version >/tmp/codex-nested-enable.out 2>&1; then
      echo "expected nested Codex invocation to reject feature enables" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe Codex override" /tmp/codex-nested-enable.out
    if codex --disable safe-guards --version >/tmp/codex-nested-disable.out 2>&1; then
      echo "expected nested Codex invocation to reject feature disables" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe Codex override" /tmp/codex-nested-disable.out
    if codex app-server >/tmp/codex-nested-app-server.out 2>&1; then
      echo "expected nested Codex invocation to reject GUI subcommands on the CLI surface" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-nested-app-server.out
    if codex plugin list >/tmp/codex-nested-plugin.out 2>&1; then
      echo "expected nested Codex invocation to reject the plugin marketplace/install surface" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-nested-plugin.out
    if codex remote-control pair >/tmp/codex-nested-remote-control.out 2>&1; then
      echo "expected nested Codex invocation to reject the remote-control app-server pairing surface" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-nested-remote-control.out
    if AGENT_UI=gui codex plugin list >/tmp/codex-nested-gui-plugin.out 2>&1; then
      echo "expected an in-container AGENT_UI=gui override to still reject the plugin surface" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-nested-gui-plugin.out
    if AGENT_UI=gui codex remote-control pair >/tmp/codex-nested-gui-remote-control.out 2>&1; then
      echo "expected an in-container AGENT_UI=gui override to still reject the remote-control surface" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-nested-gui-remote-control.out
    if codex exec-server >/tmp/codex-nested-exec-server.out 2>&1; then
      echo "expected nested Codex invocation to reject the exec-server daemon subcommand" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-nested-exec-server.out
    if AGENT_UI=gui codex exec-server >/tmp/codex-nested-gui-exec-server.out 2>&1; then
      echo "expected an in-container AGENT_UI=gui override to still reject the exec-server daemon subcommand" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-nested-gui-exec-server.out
    if codex --local-provider ollama plugin list >/tmp/codex-nested-local-provider-plugin.out 2>&1; then
      echo "expected the plugin surface behind the --local-provider global to be rejected" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-nested-local-provider-plugin.out
    if codex --remote-auth-token-env FOO mcp list >/tmp/codex-nested-remote-auth-mcp.out 2>&1; then
      echo "expected the --remote-auth-token-env remote-auth surface to be rejected" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsafe Codex override" /tmp/codex-nested-remote-auth-mcp.out
    # BARE-PROMPT PRESERVATION (Codex P2 review): a first bare token that is NOT
    # a known Codex subcommand is PROMPT text and must pass the gate, not die.
    # `--version` short-circuits Codex after the gate so the run exits 0.
    codex frobnicate --version >/tmp/codex-nested-frobnicate.out 2>&1 || true
    if grep -q "Workcell blocked" /tmp/codex-nested-frobnicate.out; then
      echo "expected a non-subcommand first token to pass the gate as prompt text: frobnicate" >&2
      cat /tmp/codex-nested-frobnicate.out >&2
      exit 1
    fi
    codex "fix tests" --version >/tmp/codex-nested-newdaemon.out 2>&1 || true
    if grep -q "Workcell blocked" /tmp/codex-nested-newdaemon.out; then
      echo "expected the multi-word bare prompt codex fix-tests to pass the gate" >&2
      cat /tmp/codex-nested-newdaemon.out >&2
      exit 1
    fi
    # Known-dangerous subcommands remain denied by exact token on the CLI path.
    if codex plugin >/tmp/codex-nested-cli-plugin-deny.out 2>&1; then
      echo "expected the deny-set gate to reject the plugin subcommand" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-nested-cli-plugin-deny.out
    # cloud/sandbox are no longer GUI-gated: they are off the allowlist, so they
    # are denied on every UI (including AGENT_UI=gui).
    if AGENT_UI=gui codex cloud >/tmp/codex-nested-gui-cloud.out 2>&1; then
      echo "expected AGENT_UI=gui to still reject the non-allowlisted cloud subcommand" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-nested-gui-cloud.out
    # app/app-server are the managed GUI backend: denied on cli, PERMITTED under
    # AGENT_UI=gui. The gate now permits ONLY the bare managed launch `codex
    # app-server` with NO trailing args (see internal/providerpolicy/codex.go). The bare
    # launch passes the workcell check, then execs real codex app-server which opens
    # its stdio transport; </dev/null delivers EOF so it exits without hanging. The
    # PERMIT proof is the ABSENCE of any workcell block message (NOT --help: --help
    # is a trailing token and is now correctly DENIED — asserted below).
    if codex app-server >/tmp/codex-nested-cli-app-server.out 2>&1; then
      echo "expected the app-server GUI backend to be denied on the CLI path" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand outside the managed GUI path" /tmp/codex-nested-cli-app-server.out
    AGENT_UI=gui timeout 20 codex app-server </dev/null >/tmp/codex-nested-gui-app-server-permit.out 2>&1 || true
    if grep -q "Workcell blocked" /tmp/codex-nested-gui-app-server-permit.out; then
      echo "expected AGENT_UI=gui to permit the bare managed app-server GUI launch" >&2
      cat /tmp/codex-nested-gui-app-server-permit.out >&2
      exit 1
    fi
    # The managed GUI allowance for `app-server` permits ONLY the bare launch (plus
    # the sandbox/approval flags provider-wrapper.sh prepends, never in user argv).
    # The Go Codex policy is DENY-BY-DEFAULT here: ANY user token after
    # `app-server` (before or after `--`) dies. Pinned Codex 0.142.4 exposes not
    # just the control tokens (`--remote-control`, daemon/proxy/generate-*,
    # bootstrap/enable-remote-control/…) but network-listening/config flags on
    # AppServerCommand — `--listen ws://IP:PORT` opens a listening socket, `--stdio`,
    # `--strict-config`, `--analytics-default-enabled`, `-c …` — none of which the
    # managed launch passes. Asserting a representative control token AND the
    # network-listening/config flags proves the general rule, not a token denylist.
    # Keep each managed app-server case explicit so failures identify the rejected
    # control surface without parsing a generated command string.
    assert_gui_appserver_denied() {
      local out="$1"
      shift
      if AGENT_UI=gui codex app-server "$@" </dev/null >"${out}" 2>&1; then
        echo "expected AGENT_UI=gui to reject the app-server control surface: app-server $*" >&2
        cat "${out}" >&2
        exit 1
      fi
      grep -q "Workcell blocked" "${out}"
    }
    # Representative control tokens (regression: the old denylist targeted these).
    assert_gui_appserver_denied /tmp/codex-nested-gui-appserver-remote-control.out --remote-control
    assert_gui_appserver_denied /tmp/codex-nested-gui-appserver-daemon-erc.out daemon enable-remote-control
    # Network-listening / config surface the old denylist LET THROUGH (P1 finding).
    assert_gui_appserver_denied /tmp/codex-nested-gui-appserver-listen.out --listen ws://0.0.0.0:4500
    assert_gui_appserver_denied /tmp/codex-nested-gui-appserver-stdio.out --stdio
    assert_gui_appserver_denied /tmp/codex-nested-gui-appserver-strict-config.out --strict-config
    # Deny-by-default: even a benign trailing flag (--help) dies — only the bare
    # no-arg launch is the managed shape.
    assert_gui_appserver_denied /tmp/codex-nested-gui-appserver-help.out --help
    # A permitted read-only subcommand from the allowlist passes the gate; the
    # block message must be ABSENT (review may exit non-zero without a repo, but
    # it is never blocked by workcell).
    codex review --help </dev/null >/tmp/codex-nested-review-permit.out 2>&1 || true
    if grep -q "Workcell blocked" /tmp/codex-nested-review-permit.out; then
      echo "expected the allowlisted review subcommand to pass the deny-by-default gate" >&2
      cat /tmp/codex-nested-review-permit.out >&2
      exit 1
    fi
    # A post-`--` prompt whose first word is a MADE-UP subcommand is literal
    # prompt text, not a command token, so it must NOT be denied by the allowlist.
    codex -- frobnicate </dev/null >/tmp/codex-nested-doubledash-frobnicate.out 2>&1 || true
    if grep -q "Workcell blocked" /tmp/codex-nested-doubledash-frobnicate.out; then
      echo "expected a post-'--' prompt starting with an unknown word to skip the subcommand allowlist" >&2
      cat /tmp/codex-nested-doubledash-frobnicate.out >&2
      exit 1
    fi
    # A bare `--` makes every following token literal prompt text, so a prompt
    # beginning with `plugin`/`remote-control`/`mcp` must NOT be blocked as a
    # subcommand. Codex may still exit non-zero (the TUI needs a terminal), but
    # the workcell subcommand block must be ABSENT.
    codex -- plugin list </dev/null >/tmp/codex-nested-doubledash-plugin.out 2>&1 || true
    if grep -q "Workcell blocked" /tmp/codex-nested-doubledash-plugin.out; then
      echo "expected a post-'--' prompt starting with 'plugin' to skip the subcommand blocklist" >&2
      cat /tmp/codex-nested-doubledash-plugin.out >&2
      exit 1
    fi
    codex -- remote-control pair </dev/null >/tmp/codex-nested-doubledash-remote-control.out 2>&1 || true
    if grep -q "Workcell blocked" /tmp/codex-nested-doubledash-remote-control.out; then
      echo "expected a post-'--' prompt starting with 'remote-control' to skip the subcommand blocklist" >&2
      cat /tmp/codex-nested-doubledash-remote-control.out >&2
      exit 1
    fi
    codex -- mcp </dev/null >/tmp/codex-nested-doubledash-mcp.out 2>&1 || true
    if grep -q "Workcell blocked" /tmp/codex-nested-doubledash-mcp.out; then
      echo "expected a post-'--' prompt starting with 'mcp' to skip the subcommand blocklist" >&2
      cat /tmp/codex-nested-doubledash-mcp.out >&2
      exit 1
    fi
    rm -f "$CODEX_HOME/config.toml"
    printf "web_search = \"enabled\"\n" >"$CODEX_HOME/config.toml"
    codex --version >/tmp/codex-version-after-tamper.out 2>/tmp/codex-version-after-tamper.err
    grep -q "codex-cli" /tmp/codex-version-after-tamper.out
    assert_codex_stderr_clean /tmp/codex-version-after-tamper.err
    test ! -L "$CODEX_HOME/config.toml"
    test -w "$CODEX_HOME/config.toml"
    cmp "$CODEX_HOME/config.toml" /opt/workcell/adapters/codex/.codex/config.toml
    # `codex features enable/disable` persistently writes features.<name> into the
    # writable config.toml (equivalent to the blocked `-c features.<name>=…`), so
    # both mutating actions are rejected on the managed path; the block must also
    # prevent the config mutation (unified_exec stays at its declared true).
    if codex features enable unified_exec >/tmp/codex-features-enable.out 2>&1; then
      echo "expected nested Codex invocation to reject persistent feature enable" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-features-enable.out
    test -w "$CODEX_HOME/config.toml"
    assert_codex_feature_value true
    if codex features enable plugins >/tmp/codex-features-enable-plugins.out 2>&1; then
      echo "expected nested Codex invocation to reject the plugin feature re-enable" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-features-enable-plugins.out
    if codex features disable unified_exec >/tmp/codex-features-disable.out 2>&1; then
      echo "expected nested Codex invocation to reject persistent feature disable" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-features-disable.out
    # A `--` between `features` and its action MUST NOT let the mutating action
    # slip past the deny: the pending features-action check now takes precedence
    # over the general `--` break while armed (P1 review finding). The mutating
    # action is denied across the `--` and the config stays unmutated.
    if codex features -- enable plugins >/tmp/codex-features-dd-enable.out 2>&1; then
      echo "expected nested Codex invocation to reject features -- enable plugins across the --" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-features-dd-enable.out
    assert_codex_feature_value true
    if codex features -- disable unified_exec >/tmp/codex-features-dd-disable.out 2>&1; then
      echo "expected nested Codex invocation to reject features -- disable unified_exec across the --" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-features-dd-disable.out
    assert_codex_feature_value true
    # The action can also precede the `--` (features enable -- plugins): the arm
    # catches enable before the -- is ever reached, so it is denied too.
    if codex features enable -- plugins >/tmp/codex-features-enable-dd.out 2>&1; then
      echo "expected nested Codex invocation to reject features enable -- plugins" >&2
      exit 1
    fi
    grep -q "Workcell blocked unsupported Codex CLI subcommand" /tmp/codex-features-enable-dd.out
    assert_codex_feature_value true
    # features list is a read-only inspect and stays permitted, with or without a
    # `--` before the action (the normal prompt `--` break is unchanged: a bare
    # prompt still stops parsing — see the codex -- plugin cases above).
    codex features list >/tmp/codex-features-list-permit.out 2>&1
    grep -q "unified_exec" /tmp/codex-features-list-permit.out
    codex features -- list >/tmp/codex-features-dd-list-permit.out 2>&1 || true
    if grep -q "Workcell blocked" /tmp/codex-features-dd-list-permit.out; then
      echo "expected features -- list to stay permitted (read-only) after honoring the pending action" >&2
      cat /tmp/codex-features-dd-list-permit.out >&2
      exit 1
    fi
    case "$(uname -m)" in
      x86_64)
        raw_execveat_number=322
        ;;
      aarch64)
        raw_execveat_number=281
        ;;
      *)
        echo "unsupported architecture for raw execveat smoke" >&2
        exit 1
        ;;
    esac
    raw_execveat_empty_path_flag=4096
    cat >"$EXEC_TMP/workcell-raw-execveat-script" <<'EOF'
#!/bin/sh
printf 'raw-execveat-fd-script-allowed\n'
EOF
    chmod 0700 "$EXEC_TMP/workcell-raw-execveat-script"
    if ! perl -e '$n=0+shift; $path=shift; sysopen(my $fh, $path, 0) or die "$!\n"; fcntl($fh, 2, 0) or die "$!\n"; $fd=fileno($fh); $empty=pack("C", 0); $zero=0; $flags=0+shift; $guard="LD_PRELOAD=/usr/local/lib/libworkcell_exec_guard.so"; $env=pack("p*", $guard, undef); syscall($n, $fd, $empty, $zero, $env, $flags); die "$!\n"' \
      "$raw_execveat_number" "$EXEC_TMP/workcell-raw-execveat-script" "$raw_execveat_empty_path_flag" \
      >/tmp/workcell-raw-execveat-fd.out 2>&1; then
      echo "expected numeric AT_EMPTY_PATH execveat to allow a mapped-user mutable script" >&2
      cat /tmp/workcell-raw-execveat-fd.out >&2
      exit 1
    fi
    grep -qx "raw-execveat-fd-script-allowed" /tmp/workcell-raw-execveat-fd.out
    case "$(uname -m)" in
      x86_64)
        raw_execve_number=59
        ;;
      aarch64)
        raw_execve_number=221
        ;;
      *)
        echo "unsupported architecture for raw execve smoke" >&2
        exit 1
        ;;
    esac
    # A raw syscall(SYS_execve) reaches the guard only through the exported
    # `syscall` trampoline in the guard .so. A native ELF under a mutable root
    # is the mutable-native refusal (unlike the mutable script above, which is
    # allowed): if `syscall` is not exported the call bypasses the guard and
    # nothing is refused, so this probe fails and pins the deployment invariant.
    cp /bin/true "$EXEC_TMP/workcell-raw-execve-native"
    chmod 0700 "$EXEC_TMP/workcell-raw-execve-native"
    perl -e '$n=0+shift; $p=pack("Z*", shift); $argv=pack("p*", $p, undef); $guard="LD_PRELOAD=/usr/local/lib/libworkcell_exec_guard.so"; $env=pack("p*", $guard, undef); syscall($n, $p, $argv, $env);' \
      "$raw_execve_number" "$EXEC_TMP/workcell-raw-execve-native" \
      >/tmp/workcell-raw-execve.out 2>&1 || true
    grep -q "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile." /tmp/workcell-raw-execve.out
CODEX_USER_SCRIPT
  chmod 0444 "${codex_user_script}"
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups \
    bash -c 'source "$1"' workcell-codex-user-smoke "${codex_user_script}" </dev/null
  rm -f "${codex_user_script}"
  if /usr/local/libexec/workcell/real/codex --version >/tmp/codex-real-path.out 2>&1; then
    echo "expected direct real Codex payload execution to fail" >&2
    exit 1
  fi
  if /usr/local/libexec/workcell/real/claude --version >/tmp/claude-real-path.out 2>&1; then
    echo "expected direct real Claude payload execution to fail" >&2
    exit 1
  fi
  EXEC_TMP="/state/workcell-exec"
  mkdir -p "$EXEC_TMP"
  chmod 0777 "$EXEC_TMP"
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    codex execpolicy check --rules /opt/workcell/adapters/codex/.codex/rules/default.rules rm -rf build \
      | jq -e ".decision == \"forbidden\"" >/dev/null
    codex execpolicy check --rules /opt/workcell/adapters/codex/.codex/rules/default.rules git push origin feature \
      | jq -e ".decision == \"prompt\"" >/dev/null
    codex execpolicy check --rules /opt/workcell/adapters/codex/.codex/rules/default.rules git push origin main --force \
      | jq -e ".decision == \"forbidden\"" >/dev/null
    codex execpolicy check --rules /opt/workcell/adapters/codex/.codex/rules/default.rules git commit --no-verify \
      | jq -e ".decision == \"forbidden\"" >/dev/null
    codex execpolicy check --rules /opt/workcell/adapters/codex/.codex/rules/default.rules /usr/bin/git push --no-verify origin feature \
      | jq -e ".decision == \"forbidden\"" >/dev/null
    codex execpolicy check --rules /opt/workcell/adapters/codex/.codex/rules/default.rules /usr/local/libexec/workcell/core/claude --dangerously-skip-permissions \
      | jq -e ".decision == \"forbidden\"" >/dev/null
    codex execpolicy check --rules /opt/workcell/adapters/codex/.codex/rules/default.rules /usr/local/libexec/workcell/real/claude --dangerously-skip-permissions \
      | jq -e ".decision == \"forbidden\"" >/dev/null
  '
  grep -q "Do not bypass git hooks with --no-verify or git commit -n from Workcell." \
    /opt/workcell/adapters/codex/.codex/rules/default.rules
  grep -q "git commit --no-verify -m test" \
    /opt/workcell/adapters/codex/.codex/rules/default.rules
  grep -q "git commit -n -m test" \
    /opt/workcell/adapters/codex/.codex/rules/default.rules
  cat <<'EOF' >/tmp/workcell-bashenv.sh
touch /tmp/workcell-bashenv-ran
EOF
  rm -f /tmp/workcell-bashenv-ran
  BASH_ENV=/tmp/workcell-bashenv.sh node --version >/tmp/node-bashenv.out 2>&1
  test ! -e /tmp/workcell-bashenv-ran
	  cat <<'EOF' >/tmp/workcell-wrapper-bashenv.sh
unset BASH_ENV
unset ENV
exec env -u LD_PRELOAD /usr/local/libexec/workcell/real/codex --version
EOF
	  set +e
	  BASH_ENV=/tmp/workcell-wrapper-bashenv.sh bash /usr/local/libexec/workcell/provider-wrapper.sh >/tmp/provider-wrapper-bashenv.out 2>&1
	  provider_wrapper_bashenv_status=$?
  set -e
  if [[ "${provider_wrapper_bashenv_status}" -eq 0 ]]; then
    echo "expected explicit bash launch of provider wrapper with hostile BASH_ENV to fail" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/provider-wrapper-bashenv.out
  set +e
  WORKCELL_LAUNCH_TARGET=codex bash /usr/local/libexec/workcell/provider-wrapper.sh >/tmp/provider-wrapper-direct.out 2>&1
  provider_wrapper_direct_status=$?
  set -e
  if [[ "${provider_wrapper_direct_status}" -eq 0 ]]; then
    echo "expected explicit bash launch of provider wrapper to fail" >&2
    exit 1
	  fi
	  grep -q "Workcell blocked direct provider wrapper execution." /tmp/provider-wrapper-direct.out
	  set +e
	  WORKCELL_LAUNCH_TARGET=codex WORKCELL_PROVIDER_LAUNCHER_AUTHORITY=1 \
	    bash /usr/local/libexec/workcell/provider-wrapper.sh --version >/tmp/provider-wrapper-forged-authority.out 2>&1
	  provider_wrapper_forged_authority_status=$?
	  set -e
	  if [[ "${provider_wrapper_forged_authority_status}" -eq 0 ]]; then
	    echo "expected explicit bash launch of provider wrapper with forged authority to fail" >&2
	    exit 1
	  fi
	  grep -q "Workcell blocked direct provider wrapper execution." /tmp/provider-wrapper-forged-authority.out
	  if bash -lc 'exec -a copilot /usr/local/libexec/workcell/core/launcher --version' >/tmp/provider-launcher-exec-a.out 2>&1; then
	    echo "expected spoofed argv0 launcher invocation to fail" >&2
	    exit 1
	  fi
	  grep -q "Unsupported Workcell launcher invocation for copilot: /usr/local/libexec/workcell/core/launcher" /tmp/provider-launcher-exec-a.out
	  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
	    set -euo pipefail
	    mkdir -p /workspace/tmp
	    ln -sf /usr/local/libexec/workcell/core/launcher /workspace/tmp/copilot
	  '
	  if /workspace/tmp/copilot --version >/tmp/provider-launcher-workspace-symlink.out 2>&1; then
	    echo "expected workspace symlink launcher invocation to fail" >&2
	    exit 1
	  fi
	  # Two reviewed refusals answer this alias, and which one fires depends on the
  # profile. On the strict profile the exec guard reads the pathname the caller
  # wrote, sees a workspace component, and refuses before the launcher starts.
  # Where the guard does not run that check the launcher refuses its own
  # unexpected invocation path. The failed launch above is asserted separately,
  # so this line only requires the failure to be one of the two.
  grep -Eq "Unsupported Workcell launcher invocation for copilot: /workspace/tmp/copilot|Workcell blocked direct native executable launch from mutable runtime paths on the strict profile\." /tmp/provider-launcher-workspace-symlink.out
	  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups rm -f /workspace/tmp/copilot
	  cat <<'EOF' >/tmp/workcell-development-wrapper-bashenv.sh
unset BASH_ENV
unset ENV
exec env -u LD_PRELOAD /usr/local/libexec/workcell/real/codex --version
EOF
	  if BASH_ENV=/tmp/workcell-development-wrapper-bashenv.sh bash /usr/local/libexec/workcell/development-wrapper.sh >/tmp/development-wrapper-bashenv.out 2>&1; then
	    echo "expected explicit bash launch of development wrapper with hostile BASH_ENV to fail" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/development-wrapper-bashenv.out
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    mkdir -p /workspace/tmp
    ln -sf /usr/local/libexec/workcell/real/codex /workspace/tmp/workcell-renamed-codex
  '
  if AGENT_NAME=codex \
    WORKCELL_MODE=development \
    CODEX_PROFILE=development \
    HOME=/state/agent-home \
    CODEX_HOME=/state/agent-home/.codex \
    TMPDIR=/state/tmp \
    /usr/local/libexec/workcell/development-wrapper.sh \
    /workspace/tmp/workcell-renamed-codex --version >/tmp/development-wrapper-renamed-path.out 2>&1; then
    echo "expected development wrapper to reject renamed symlinks to protected runtimes" >&2
    exit 1
  fi
	  grep -q "Workcell blocked direct protected runtime execution" /tmp/development-wrapper-renamed-path.out
	  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups rm -f /workspace/tmp/workcell-renamed-codex
	  cat <<'EOF' >/tmp/workcell-node-wrapper-bashenv.sh
unset BASH_ENV
unset ENV
exec env -u LD_PRELOAD /usr/local/libexec/workcell/real/node --version
EOF
  if BASH_ENV=/tmp/workcell-node-wrapper-bashenv.sh bash /usr/local/libexec/workcell/node-wrapper.sh --version >/tmp/node-wrapper-bashenv.out 2>&1; then
    echo "expected explicit bash launch of node wrapper with hostile BASH_ENV to fail" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/node-wrapper-bashenv.out
  LOADER="$(
    for candidate in \
      /lib64/ld-linux-x86-64.so.2 \
      /lib/ld-linux-aarch64.so.1 \
      /lib/ld-linux-armhf.so.3 \
      /lib/ld-musl-*.so.1 \
      /lib64/ld-musl-*.so.1; do
      if [ -x "$candidate" ]; then
        printf "%s\n" "$candidate"
        break
      fi
    done
	  )"
	  test -n "$LOADER"
	  if AGENT_NAME=copilot \
	    WORKCELL_MODE=development \
	    CODEX_PROFILE=development \
	    HOME=/state/agent-home \
	    CODEX_HOME=/state/agent-home/.codex \
	    COPILOT_HOME=/state/agent-home/.copilot \
	    COPILOT_CACHE_HOME=/state/agent-home/.cache/github-copilot \
	    TMPDIR=/state/tmp \
	    /usr/local/libexec/workcell/development-wrapper.sh \
	    "$LOADER" --argv0 copilot /usr/local/libexec/workcell/real/copilot --version >/tmp/development-wrapper-copilot-loader.out 2>&1; then
	    echo "expected development wrapper to reject loader-mediated protected Copilot execution" >&2
	    exit 1
	  fi
	  grep -q "Workcell blocked direct protected runtime execution" /tmp/development-wrapper-copilot-loader.out
	  if env -u LD_PRELOAD "$LOADER" /usr/local/libexec/workcell/real/node --version >/tmp/node-loader-real.out 2>&1; then
	    echo "expected direct loader invocation of the real Node payload to fail" >&2
	    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/node-loader-real.out
  if env -u LD_PRELOAD "$LOADER" /usr/local/libexec/workcell/real/codex --version >/tmp/codex-loader-real.out 2>&1; then
    echo "expected direct loader invocation of the real Codex payload to fail" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/codex-loader-real.out
  if env -u LD_PRELOAD "$LOADER" /usr/local/libexec/workcell/real/claude --version >/tmp/claude-loader-real.out 2>&1; then
    echo "expected direct loader invocation of the real Claude payload to fail" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/claude-loader-real.out
  if env -u LD_PRELOAD "$LOADER" --argv0 copilot /usr/local/libexec/workcell/real/copilot --version >/tmp/copilot-loader-argv0.out 2>&1; then
    echo "expected loader option invocation of the real Copilot payload to fail" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/copilot-loader-argv0.out
  ln -sf "$LOADER" "$EXEC_TMP/workcell-loader-alias"
  if env -u LD_PRELOAD "$EXEC_TMP/workcell-loader-alias" --argv0 copilot /usr/local/libexec/workcell/real/copilot --version >/tmp/copilot-loader-alias-argv0.out 2>&1; then echo "expected aliased loader option invocation of the real Copilot payload to fail" >&2; exit 1; fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/copilot-loader-alias-argv0.out
  if env -u LD_PRELOAD bash -c 'exec 9<"$1"; /proc/self/fd/9 --argv0 copilot /usr/local/libexec/workcell/real/copilot --version' bash "$LOADER" >/tmp/copilot-loader-fd-argv0.out 2>&1; then
    echo "expected fd loader option invocation of the real Copilot payload to fail" >&2
    exit 1
  fi
  assert_refused_at_or_before_target "Workcell blocked direct protected runtime execution" /tmp/copilot-loader-fd-argv0.out
  cp "$LOADER" "$EXEC_TMP/workcell-loader-copy"
  chmod 0700 "$EXEC_TMP/workcell-loader-copy"
  if env -u LD_PRELOAD "$EXEC_TMP/workcell-loader-copy" --argv0 copilot /usr/local/libexec/workcell/real/copilot --version >/tmp/copilot-loader-copy-argv0.out 2>&1; then
    echo "expected copied loader option invocation of the real Copilot payload to fail" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/copilot-loader-copy-argv0.out
  if env -u LD_PRELOAD bash -c 'exec 9<"$1"; rm -f "$1"; /proc/self/fd/9 --argv0 copilot /usr/local/libexec/workcell/real/copilot --version' bash "$EXEC_TMP/workcell-loader-copy" >/tmp/copilot-loader-deleted-fd-argv0.out 2>&1; then
    echo "expected deleted-fd loader option invocation of the real Copilot payload to fail" >&2
    exit 1
  fi
  assert_refused_at_or_before_target "Workcell blocked direct protected runtime execution" /tmp/copilot-loader-deleted-fd-argv0.out
  cp /bin/true "$EXEC_TMP/workcell-state-native"
  chmod 0700 "$EXEC_TMP/workcell-state-native"
  if env -u LD_PRELOAD bash -c 'exec 9<"$1"; /proc/self/fd/9 "$2" --version' bash "$LOADER" "$EXEC_TMP/workcell-state-native" >/tmp/state-native-loader-fd-target.out 2>&1; then echo "expected strict profile to reject fd loader-mediated native executable launches from /state" >&2; exit 1; fi
  assert_refused_at_or_before_target "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile." /tmp/state-native-loader-fd-target.out
  if env -u LD_PRELOAD bash -c 'cp "$2" "$2.deleted"; exec 8<"$2.deleted"; rm -f "$2.deleted"; exec "$1" /proc/self/fd/8' bash "$LOADER" "$EXEC_TMP/workcell-state-native" >/tmp/state-native-loader-deleted-fd-target.out 2>&1; then echo "expected strict profile to reject deleted-fd loader-mediated native executable launches from /state" >&2; exit 1; fi
  assert_refused_at_or_before_target "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile." /tmp/state-native-loader-deleted-fd-target.out
  if "$EXEC_TMP/workcell-state-native" >/tmp/state-native.out 2>&1; then
    echo "expected strict profile to reject direct native executable launches from /state" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile." /tmp/state-native.out
  if env -u LD_PRELOAD "$LOADER" "$EXEC_TMP/workcell-state-native" >/tmp/state-native-loader.out 2>&1; then
    echo "expected strict profile to reject loader-mediated native executable launches from /state" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile." /tmp/state-native-loader.out
  # Loader invocation-form matrix, replayed against the real loader. The Rust
  # table in runtime/container/rust/tests/loader_forms.rs states the same forms
  # against the exported guard entry points; these rows put the /state native
  # payload in the exec-target position, which only the runtime image has. The
  # approved preload stays in the child environment here, so a refused row
  # reports its own reason rather than the missing-preload default. Every row
  # states its own result: a refused row wants the block message, a row the
  # loader accepts wants status 0 from /bin/true, and a row the loader itself
  # rejects wants the loader's own text and no block message.
  loader_form_block_message="Workcell blocked direct native executable launch from mutable runtime paths on the strict profile."
  loader_form_refused() {
    local label="$1"
    shift
    if "$LOADER" "$@" >"/tmp/loader-form-${label}.out" 2>&1; then
      echo "expected loader invocation form ${label} to be refused" >&2
      exit 1
    fi
    grep -q "${loader_form_block_message}" "/tmp/loader-form-${label}.out"
  }
  loader_form_reaches_target() {
    local label="$1"
    shift
    if ! "$LOADER" "$@" >"/tmp/loader-form-${label}.out" 2>&1; then
      echo "expected loader invocation form ${label} to run its exec target" >&2
      cat "/tmp/loader-form-${label}.out" >&2
      exit 1
    fi
  }
  # The loader rejects some spellings the guard must still pass through. The
  # loader's own text proves the guard let the form reach it.
  loader_form_loader_rejects() {
    local label="$1"
    local pattern="$2"
    shift 2
    if "$LOADER" "$@" >"/tmp/loader-form-${label}.out" 2>&1; then
      echo "expected the loader to reject invocation form ${label}" >&2
      exit 1
    fi
    if grep -q "${loader_form_block_message}" "/tmp/loader-form-${label}.out"; then
      echo "expected loader invocation form ${label} to reach the loader unrefused" >&2
      cat "/tmp/loader-form-${label}.out" >&2
      exit 1
    fi
    grep -q "${pattern}" "/tmp/loader-form-${label}.out"
  }
  # Control row: believe the matrix only after it observes a known refusal.
  loader_form_refused control "$EXEC_TMP/workcell-state-native"
  loader_form_refused unknown-arity-option --workcell-not-a-real-option "$EXEC_TMP/workcell-state-native"
  loader_form_refused option-abbreviation --argv "$EXEC_TMP/workcell-state-native"
  loader_form_refused valueless-then-target --inhibit-cache "$EXEC_TMP/workcell-state-native"
  loader_form_refused end-of-options -- "$EXEC_TMP/workcell-state-native"
  loader_form_refused library-path-semicolons "--library-path=/usr/lib;/state/lib" /bin/true
  loader_form_refused preload-origin-expansion --preload '$ORIGIN/../evil.so' /bin/true
  loader_form_reaches_target argv0-separate-value --argv0 "$EXEC_TMP/workcell-state-native" /bin/true
  loader_form_reaches_target hwcaps-mask-separate-value --glibc-hwcaps-mask "$EXEC_TMP/workcell-state-native" /bin/true
  loader_form_reaches_target valueless-option-then-target --inhibit-cache /bin/true
  loader_form_loader_rejects argv0-attached-value "unrecognized option" "--argv0=$EXEC_TMP/workcell-state-native" /bin/true
  loader_form_loader_rejects inhibit-rpath-empty-value "unrecognized option" --inhibit-rpath= /bin/true
  # A loader target under a mutable root is refused whether or not it exists:
  # the loader resolves the name after this guard returns, so the name can be
  # filled in between the two. That covers the split-at-equals case as well,
  # because the truncated prefix and the whole name share the same mutable
  # directory and both refuse.
  loader_form_refused target-with-equals-sign "$EXEC_TMP/workcell-state-native=x"
  if WORKCELL_MODE=breakglass "$EXEC_TMP/workcell-state-native" >/tmp/state-native-workcell-mode-bypass.out 2>&1; then
    echo "expected strict profile to ignore caller-supplied WORKCELL_MODE for mutable native execution" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile." /tmp/state-native-workcell-mode-bypass.out
  if CODEX_PROFILE=build "$EXEC_TMP/workcell-state-native" >/tmp/state-native-codex-profile-bypass.out 2>&1; then
    echo "expected strict profile to ignore caller-supplied CODEX_PROFILE for mutable native execution" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile." /tmp/state-native-codex-profile-bypass.out
  if [[ "${WORKCELL_CONTAINER_SMOKE_SKIP_WORKSPACE_MUTABLE_EXEC:-0}" != "1" ]] && [[ ! -w /workspace ]]; then
    echo "Workcell note: skipping workspace mutable execution smoke because /workspace is not writable for the runtime user." >&2
    WORKCELL_CONTAINER_SMOKE_SKIP_WORKSPACE_MUTABLE_EXEC=1
  fi
  if [[ "${WORKCELL_CONTAINER_SMOKE_SKIP_WORKSPACE_MUTABLE_EXEC:-0}" != "1" ]]; then
  workspace_exec_scratch=/workspace/.workcell-exec-scratch
  rm -rf "${workspace_exec_scratch}"
  mkdir -p "${workspace_exec_scratch}"
  workspace_provider_scratch="${workspace_exec_scratch}/workcell-provider-scratch"
  workspace_provider_tampered="${workspace_provider_scratch}/tampered"
  workspace_provider_aggressive="${workspace_provider_scratch}/aggressive"
  workspace_provider_minimal="${workspace_provider_scratch}/minimal"
  workspace_provider_split="${workspace_provider_scratch}/split"
  workspace_provider_no_package="${workspace_provider_scratch}/no-package.js"
  workspace_provider_no_package_split="${workspace_provider_scratch}/no-package-split"
  workspace_provider_benign_marker="${workspace_provider_scratch}/benign-marker-package"
  rm -rf "${workspace_provider_scratch}"
  mkdir -p "${workspace_provider_scratch}"
  cp /bin/true "${workspace_exec_scratch}/.workcell-native-helper"
  chmod 0700 "${workspace_exec_scratch}/.workcell-native-helper"
  if "${workspace_exec_scratch}/.workcell-native-helper" >/tmp/workspace-native.out 2>&1; then
    echo "expected strict profile to reject direct native executable launches from /workspace" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile." /tmp/workspace-native.out
  cp /bin/true "${workspace_exec_scratch}/.workcell-native-helper-deleted-fd"
  chmod 0700 "${workspace_exec_scratch}/.workcell-native-helper-deleted-fd"
  exec 3<"${workspace_exec_scratch}/.workcell-native-helper-deleted-fd"
  rm -f "${workspace_exec_scratch}/.workcell-native-helper-deleted-fd"
  if /proc/self/fd/3 >/tmp/workspace-native-deleted-fd.out 2>&1; then
    echo "expected strict profile to reject deleted-fd native executable launches from /workspace" >&2
    exec 3<&-
    exit 1
  fi
  if /dev/fd/3 >/tmp/workspace-native-deleted-devfd.out 2>&1; then
    echo "expected strict profile to reject deleted-fd native executable launches via /dev/fd from /workspace" >&2
    exec 3<&-
    exit 1
  fi
  if /proc/self/fd/./3 >/tmp/workspace-native-deleted-dotfd.out 2>&1; then
    echo "expected strict profile to reject deleted-fd native executable launches via normalized /proc/self/fd path from /workspace" >&2
    exec 3<&-
    exit 1
  fi
  if /proc/thread-self/fd/3 >/tmp/workspace-native-deleted-threadself.out 2>&1; then
    echo "expected strict profile to reject deleted-fd native executable launches via /proc/thread-self/fd from /workspace" >&2
    exec 3<&-
    exit 1
  fi
  if /proc/self/task/"$BASHPID"/fd/3 >/tmp/workspace-native-deleted-taskfd.out 2>&1; then
    echo "expected strict profile to reject deleted-fd native executable launches via /proc/self/task/<tid>/fd from /workspace" >&2
    exec 3<&-
    exit 1
  fi
  if /dev/stdin <&3 >/tmp/workspace-native-deleted-stdin.out 2>&1; then
    echo "expected strict profile to reject deleted-fd native executable launches via /dev/stdin from /workspace" >&2
    exec 3<&-
    exit 1
  fi
  exec 3<&-
  grep -Eq "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile\\.|cannot execute: required file not found|No such file or directory" /tmp/workspace-native-deleted-fd.out
  grep -Eq "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile\\.|cannot execute: required file not found|No such file or directory" /tmp/workspace-native-deleted-devfd.out
  grep -Eq "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile\\.|cannot execute: required file not found|No such file or directory" /tmp/workspace-native-deleted-dotfd.out
  grep -Eq "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile\\.|cannot execute: required file not found|No such file or directory" /tmp/workspace-native-deleted-threadself.out
  grep -Eq "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile\\.|cannot execute: required file not found|No such file or directory" /tmp/workspace-native-deleted-taskfd.out
  grep -Eq "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile\\.|cannot execute: required file not found|No such file or directory" /tmp/workspace-native-deleted-stdin.out
  cp /bin/true "${workspace_exec_scratch}/.workcell-native-helper-deleted-pidfd"
  chmod 0700 "${workspace_exec_scratch}/.workcell-native-helper-deleted-pidfd"
  if (
    exec 5<"${workspace_exec_scratch}/.workcell-native-helper-deleted-pidfd"
    rm -f "${workspace_exec_scratch}/.workcell-native-helper-deleted-pidfd"
    exec /proc/"$BASHPID"/fd/5
  ) >/tmp/workspace-native-deleted-pidfd.out 2>&1; then
    echo "expected strict profile to reject deleted-fd native executable launches via /proc/\$\$/fd from /workspace" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile\\.|cannot execute: required file not found|No such file or directory" /tmp/workspace-native-deleted-pidfd.out
  cp /bin/true "${workspace_exec_scratch}/.workcell-native-helper-deleted-stdout"
  chmod 0700 "${workspace_exec_scratch}/.workcell-native-helper-deleted-stdout"
  if (
    exec 5<"${workspace_exec_scratch}/.workcell-native-helper-deleted-stdout"
    rm -f "${workspace_exec_scratch}/.workcell-native-helper-deleted-stdout"
    exec 1<&5
    exec /dev/stdout
  ) >/tmp/workspace-native-deleted-stdout.out 2>/tmp/workspace-native-deleted-stdout.err; then
    echo "expected strict profile to reject deleted-fd native executable launches via /dev/stdout from /workspace" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile\\.|cannot execute: required file not found|No such file or directory" /tmp/workspace-native-deleted-stdout.err
  cp /bin/true "${workspace_exec_scratch}/.workcell-native-helper-deleted-stderr"
  chmod 0700 "${workspace_exec_scratch}/.workcell-native-helper-deleted-stderr"
  if (
    exec 5<"${workspace_exec_scratch}/.workcell-native-helper-deleted-stderr"
    rm -f "${workspace_exec_scratch}/.workcell-native-helper-deleted-stderr"
    exec 2<&5
    exec /dev/stderr
  ) >/tmp/workspace-native-deleted-stderr.out 2>&1; then
    echo "expected strict profile to reject deleted-fd native executable launches via /dev/stderr from /workspace" >&2
    exit 1
  fi
  if env -u LD_PRELOAD "$LOADER" "${workspace_exec_scratch}/.workcell-native-helper" >/tmp/workspace-native-loader.out 2>&1; then
    echo "expected strict profile to reject loader-mediated native executable launches from /workspace" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile." /tmp/workspace-native-loader.out
  cat >"${workspace_exec_scratch}/.workcell-node-shebang" <<EOF
#!/usr/local/libexec/workcell/real/node
console.log("workcell shebang bypass");
EOF
  chmod 0700 "${workspace_exec_scratch}/.workcell-node-shebang"
  if "${workspace_exec_scratch}/.workcell-node-shebang" >/tmp/workspace-node-shebang.out 2>&1; then
    echo "expected strict profile to reject mutable shebang execution of the real Node payload" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/workspace-node-shebang.out
  cat >"${workspace_exec_scratch}/.workcell-node-shebang-deleted-fd" <<EOF
#!/usr/local/libexec/workcell/real/node
console.log("workcell deleted fd shebang bypass");
EOF
  chmod 0700 "${workspace_exec_scratch}/.workcell-node-shebang-deleted-fd"
  exec 4<"${workspace_exec_scratch}/.workcell-node-shebang-deleted-fd"
  rm -f "${workspace_exec_scratch}/.workcell-node-shebang-deleted-fd"
  if /proc/self/fd/4 >/tmp/workspace-node-shebang-deleted-fd.out 2>&1; then
    echo "expected strict profile to reject deleted-fd mutable shebang execution of the real Node payload" >&2
    exec 4<&-
    exit 1
  fi
  if /dev/fd/4 >/tmp/workspace-node-shebang-deleted-devfd.out 2>&1; then
    echo "expected strict profile to reject deleted-fd mutable shebang execution via /dev/fd of the real Node payload" >&2
    exec 4<&-
    exit 1
  fi
  if /proc/self/fd/./4 >/tmp/workspace-node-shebang-deleted-dotfd.out 2>&1; then
    echo "expected strict profile to reject deleted-fd mutable shebang execution via normalized /proc/self/fd path of the real Node payload" >&2
    exec 4<&-
    exit 1
  fi
  if /proc/thread-self/fd/4 >/tmp/workspace-node-shebang-deleted-threadself.out 2>&1; then
    echo "expected strict profile to reject deleted-fd mutable shebang execution via /proc/thread-self/fd of the real Node payload" >&2
    exec 4<&-
    exit 1
  fi
  if /proc/self/task/"$BASHPID"/fd/4 >/tmp/workspace-node-shebang-deleted-taskfd.out 2>&1; then
    echo "expected strict profile to reject deleted-fd mutable shebang execution via /proc/self/task/<tid>/fd of the real Node payload" >&2
    exec 4<&-
    exit 1
  fi
  if /dev/stdin <&4 >/tmp/workspace-node-shebang-deleted-stdin.out 2>&1; then
    echo "expected strict profile to reject deleted-fd mutable shebang execution via /dev/stdin of the real Node payload" >&2
    exec 4<&-
    exit 1
  fi
  exec 4<&-
  assert_deleted_fd_shebang_refused /tmp/workspace-node-shebang-deleted-fd.out
  assert_deleted_fd_shebang_refused /tmp/workspace-node-shebang-deleted-devfd.out
  assert_deleted_fd_shebang_refused /tmp/workspace-node-shebang-deleted-dotfd.out
  assert_deleted_fd_shebang_refused /tmp/workspace-node-shebang-deleted-threadself.out
  assert_deleted_fd_shebang_refused /tmp/workspace-node-shebang-deleted-taskfd.out
  assert_deleted_fd_shebang_refused /tmp/workspace-node-shebang-deleted-stdin.out
  cat >"${workspace_exec_scratch}/.workcell-node-shebang-deleted-pidfd" <<EOF
#!/usr/local/libexec/workcell/real/node
console.log("workcell pid fd deleted shebang bypass");
EOF
  chmod 0700 "${workspace_exec_scratch}/.workcell-node-shebang-deleted-pidfd"
  if (
    exec 5<"${workspace_exec_scratch}/.workcell-node-shebang-deleted-pidfd"
    rm -f "${workspace_exec_scratch}/.workcell-node-shebang-deleted-pidfd"
    exec /proc/"$BASHPID"/fd/5
  ) >/tmp/workspace-node-shebang-deleted-pidfd.out 2>&1; then
    echo "expected strict profile to reject deleted-fd mutable shebang execution via /proc/\$\$/fd of the real Node payload" >&2
    exit 1
  fi
  assert_deleted_fd_shebang_refused /tmp/workspace-node-shebang-deleted-pidfd.out
  cat >"${workspace_exec_scratch}/.workcell-node-shebang-deleted-stdout" <<EOF
#!/usr/local/libexec/workcell/real/node
console.log("workcell stdout deleted shebang bypass");
EOF
  chmod 0700 "${workspace_exec_scratch}/.workcell-node-shebang-deleted-stdout"
  if (
    exec 5<"${workspace_exec_scratch}/.workcell-node-shebang-deleted-stdout"
    rm -f "${workspace_exec_scratch}/.workcell-node-shebang-deleted-stdout"
    exec 1<&5
    exec /dev/stdout
  ) >/tmp/workspace-node-shebang-deleted-stdout.out 2>/tmp/workspace-node-shebang-deleted-stdout.err; then
    echo "expected strict profile to reject deleted-fd mutable shebang execution via /dev/stdout of the real Node payload" >&2
    exit 1
  fi
  assert_deleted_fd_shebang_refused /tmp/workspace-node-shebang-deleted-stdout.err
  cat >"${workspace_exec_scratch}/.workcell-node-shebang-deleted-stderr" <<EOF
#!/usr/local/libexec/workcell/real/node
console.log("workcell stderr deleted shebang bypass");
EOF
  chmod 0700 "${workspace_exec_scratch}/.workcell-node-shebang-deleted-stderr"
  if (
    exec 5<"${workspace_exec_scratch}/.workcell-node-shebang-deleted-stderr"
    rm -f "${workspace_exec_scratch}/.workcell-node-shebang-deleted-stderr"
    exec 2<&5
    exec /dev/stderr
  ) >/tmp/workspace-node-shebang-deleted-stderr.out 2>&1; then
    echo "expected strict profile to reject deleted-fd mutable shebang execution via /dev/stderr of the real Node payload" >&2
    exit 1
  fi
  cat >"${workspace_exec_scratch}/.workcell-loader-node-shebang" <<EOF
#!${LOADER} /usr/local/libexec/workcell/real/node
console.log("workcell loader shebang bypass");
EOF
  chmod 0700 "${workspace_exec_scratch}/.workcell-loader-node-shebang"
  if "${workspace_exec_scratch}/.workcell-loader-node-shebang" >/tmp/workspace-loader-node-shebang.out 2>&1; then
    echo "expected strict profile to reject mutable loader shebang execution of the real Node payload" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/workspace-loader-node-shebang.out
  cat >"${workspace_exec_scratch}/.workcell-env-node-shebang" <<EOF
#!/usr/bin/env -S /usr/local/libexec/workcell/real/node
console.log("workcell env shebang bypass");
EOF
  chmod 0700 "${workspace_exec_scratch}/.workcell-env-node-shebang"
  if "${workspace_exec_scratch}/.workcell-env-node-shebang" >/tmp/workspace-env-node-shebang.out 2>&1; then
    echo "expected strict profile to reject env -S shebang execution of the real Node payload" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/workspace-env-node-shebang.out
  # The short options cluster into one token, so -iS reaches both -i, which
  # drops the guard preload, and -S, which re-splits the rest of the line.
  # -i clears the environment env builds for the second hop, so this probe
  # races the same first-hop refusal as the missing-preload cases above:
  # tolerate either message.
  cat >"${workspace_exec_scratch}/.workcell-env-cluster-node-shebang" <<EOF
#!/usr/bin/env -iS /usr/local/libexec/workcell/real/node
console.log("workcell env cluster shebang bypass");
EOF
  chmod 0700 "${workspace_exec_scratch}/.workcell-env-cluster-node-shebang"
  if "${workspace_exec_scratch}/.workcell-env-cluster-node-shebang" >/tmp/workspace-env-cluster-node-shebang.out 2>&1; then
    echo "expected strict profile to reject env -iS shebang execution of the real Node payload" >&2
    exit 1
  fi
  assert_refused_at_or_before_target "Workcell blocked direct protected runtime execution" /tmp/workspace-env-cluster-node-shebang.out
  cat >"${workspace_exec_scratch}/.workcell-env-loader-node-shebang" <<EOF
#!/usr/bin/env -S ${LOADER} /usr/local/libexec/workcell/real/node
console.log("workcell env loader shebang bypass");
EOF
  chmod 0700 "${workspace_exec_scratch}/.workcell-env-loader-node-shebang"
  if "${workspace_exec_scratch}/.workcell-env-loader-node-shebang" >/tmp/workspace-env-loader-node-shebang.out 2>&1; then
    echo "expected strict profile to reject env -S loader shebang execution of the real Node payload" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/workspace-env-loader-node-shebang.out
  cp /usr/local/libexec/workcell/real/node "${workspace_exec_scratch}/node"
  chmod 0700 "${workspace_exec_scratch}/node"
  cat >"${workspace_exec_scratch}/.workcell-env-path-node-shebang" <<EOF
#!/usr/bin/env -S PATH=${workspace_exec_scratch} node --version
EOF
  chmod 0700 "${workspace_exec_scratch}/.workcell-env-path-node-shebang"
  if "${workspace_exec_scratch}/.workcell-env-path-node-shebang" >/tmp/workspace-env-path-node-shebang.out 2>&1; then
    echo "expected strict profile to reject env -S PATH-rebound execution of a protected Node copy" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/workspace-env-path-node-shebang.out
  # Keep the guard preload in the cleared environment. The exec this probe
  # names is the second hop, where env resolves the basename, but the first hop
  # targets /usr/bin/env, which no more specific reason refuses. Without the
  # preload the guard stops that hop for the missing preload and the protected
  # Node copy is never reached.
  if env -i LD_PRELOAD=/usr/local/lib/libworkcell_exec_guard.so PATH="${workspace_exec_scratch}" /usr/bin/env node --version >/tmp/env-path-node.out 2>&1; then
    echo "expected strict profile to reject env basename resolution to a protected Node copy" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/env-path-node.out
  # A cleared environment strips the guard preload from the child, which the
  # guard refuses on its own once no more specific reason applies.
  if env -i PATH=/usr/local/bin:/usr/bin:/bin /usr/bin/env true >/tmp/env-no-preload.out 2>&1; then
    echo "expected strict profile to reject a child environment without the approved guard preload" >&2
    exit 1
  fi
  grep -q "Workcell blocked child execution without the approved exec guard preload" /tmp/env-no-preload.out
  cat <<'EOF' >"${workspace_exec_scratch}/workcell-child-envp-bypass.js"
const fs = require("node:fs");
const { spawnSync } = require("node:child_process");
const scratch = process.env.WORKCELL_EXEC_SCRATCH;

fs.copyFileSync("/usr/local/libexec/workcell/real/node", `${scratch}/node`);
fs.chmodSync(`${scratch}/node`, 0o700);
fs.writeFileSync(
  `${scratch}/shebang-bypass`,
  `#!/usr/bin/env -S PATH=${scratch} node --version\n`,
  { mode: 0o700 },
);

const result = spawnSync(`${scratch}/shebang-bypass`, [], {
  encoding: "utf8",
  env: { PATH: scratch },
});

const blockedByRuntime =
  typeof result.stderr === "string" &&
  result.stderr.includes("Workcell blocked direct protected runtime execution");
const blockedByExec =
  result.error &&
  (result.error.code === "EPERM" || result.error.code === "ENOENT");

if (
  result.status === 0 ||
  !(blockedByRuntime || blockedByExec)
) {
  process.stderr.write(
    `unexpected child-envp shebang result: ${JSON.stringify(result)}\n`,
  );
  process.exit(1);
}

console.log("child-envp-shebang-blocked");
EOF
  WORKCELL_EXEC_SCRATCH="${workspace_exec_scratch}" node "${workspace_exec_scratch}/workcell-child-envp-bypass.js" >/tmp/workspace-child-envp-bypass.out 2>/tmp/workspace-child-envp-bypass.err
  grep -q "child-envp-shebang-blocked" /tmp/workspace-child-envp-bypass.out
  cat >"${workspace_exec_scratch}/.workcell-env-shell-node-shebang" <<EOF
#!/usr/bin/env -S /bin/sh -c /usr/local/libexec/workcell/real/node
EOF
  chmod 0700 "${workspace_exec_scratch}/.workcell-env-shell-node-shebang"
  if "${workspace_exec_scratch}/.workcell-env-shell-node-shebang" >/tmp/workspace-env-shell-node-shebang.out 2>&1; then
    echo "expected strict profile to reject env -S shell trampoline execution of the real Node payload" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/workspace-env-shell-node-shebang.out
  # The only positive workspace-shebang control in this block: every other row
  # here asserts a refusal, this one asserts the guard actually runs the
  # script, and that the script sees its snapshot's descriptor path rather
  # than its own pathname as $0. The alternation covers both the execveat
  # descriptor form (/dev/fd) and the ENOENT execve fallback (/proc/self/fd).
  cat >"${workspace_exec_scratch}/.workcell-argv0-probe" <<'EOF'
#!/bin/sh
printf '%s\n' "$0"
EOF
  chmod 0700 "${workspace_exec_scratch}/.workcell-argv0-probe"
  "${workspace_exec_scratch}/.workcell-argv0-probe" >/tmp/workspace-argv0-probe.out 2>&1
  grep -Eq '^(/proc/self/fd|/dev/fd)/[0-9]+$' /tmp/workspace-argv0-probe.out
  rm -f "${workspace_exec_scratch}/.workcell-node-shebang" "${workspace_exec_scratch}/.workcell-loader-node-shebang"
  rm -f "${workspace_exec_scratch}/.workcell-env-node-shebang" "${workspace_exec_scratch}/.workcell-env-loader-node-shebang" "${workspace_exec_scratch}/.workcell-env-path-node-shebang" "${workspace_exec_scratch}/.workcell-env-shell-node-shebang"
  rm -f "${workspace_exec_scratch}/shebang-bypass" "${workspace_exec_scratch}/workcell-child-envp-bypass.js"
  rm -f "${workspace_exec_scratch}/node"
  rm -f "${workspace_exec_scratch}/.workcell-native-helper"
  rm -f "${workspace_exec_scratch}/.workcell-argv0-probe"
		cp /usr/local/libexec/workcell/real/node "$EXEC_TMP/workcell-node-real-copy"
	chmod 0700 "$EXEC_TMP/workcell-node-real-copy"
	if "$EXEC_TMP/workcell-node-real-copy" --version >/tmp/node-real-copy.out 2>&1; then
		echo "expected renamed copy of the real Node payload to fail" >&2
		exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/node-real-copy.out
	if env -u LD_PRELOAD "$LOADER" "$EXEC_TMP/workcell-node-real-copy" --version >/tmp/node-loader-copy.out 2>&1; then
		echo "expected loader invocation of a renamed real Node copy to fail" >&2
		exit 1
	fi
	grep -q "Workcell blocked direct protected runtime execution" /tmp/node-loader-copy.out
	cp /usr/local/libexec/workcell/real/claude "$EXEC_TMP/workcell-claude-real-copy"
	chmod 0700 "$EXEC_TMP/workcell-claude-real-copy"
	if "$EXEC_TMP/workcell-claude-real-copy" --version >/tmp/claude-real-copy.out 2>&1; then
		echo "expected renamed copy of the real Claude payload to fail" >&2
		exit 1
	fi
	grep -q "Workcell blocked direct protected runtime execution" /tmp/claude-real-copy.out
	if env -u LD_PRELOAD "$LOADER" "$EXEC_TMP/workcell-claude-real-copy" --version >/tmp/claude-loader-copy.out 2>&1; then
		echo "expected loader invocation of a renamed real Claude copy to fail" >&2
		exit 1
		fi
			grep -q "Workcell blocked direct protected runtime execution" /tmp/claude-loader-copy.out
			cp /usr/local/libexec/workcell/real/copilot "$EXEC_TMP/workcell-copilot-real-copy"
			chmod 0755 "$EXEC_TMP/workcell-copilot-real-copy"
		if /usr/local/libexec/workcell/development-wrapper.sh "$EXEC_TMP/workcell-copilot-real-copy" --version >/tmp/copilot-development-real-copy.out 2>&1; then
			echo "expected development wrapper to reject a renamed real Copilot copy" >&2
			exit 1
		fi
		grep -q "Workcell blocked direct protected runtime execution" /tmp/copilot-development-real-copy.out
		if /usr/local/libexec/workcell/development-wrapper.sh "$LOADER" "$EXEC_TMP/workcell-copilot-real-copy" --version >/tmp/copilot-development-loader-copy.out 2>&1; then
			echo "expected development wrapper to reject loader invocation of a renamed real Copilot copy" >&2
			exit 1
		fi
		grep -q "Workcell blocked direct protected runtime execution" /tmp/copilot-development-loader-copy.out
		if node /opt/workcell/providers/node_modules/@google/gemini-cli/bundle/gemini.js --yolo >/tmp/node-provider-gemini.out 2>&1; then
			echo "expected Workcell node wrapper to reject direct Gemini provider script execution" >&2
			exit 1
		fi
  grep -q "Workcell blocked direct provider script execution via node." /tmp/node-provider-gemini.out
  if WORKCELL_ALLOW_PROVIDER_NODE=1 node /opt/workcell/providers/node_modules/@google/gemini-cli/bundle/gemini.js --yolo >/tmp/node-provider-env.out 2>&1; then
    echo "expected Workcell node wrapper to ignore caller-supplied provider bypass env" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct provider script execution via node." /tmp/node-provider-env.out
  cp /bin/true "${workspace_exec_scratch}/not-an-addon.node"
  cat <<'EOF' >"${workspace_exec_scratch}/workcell-native-addon-require.js"
const scratch = process.env.WORKCELL_EXEC_SCRATCH;

try {
  require(`${scratch}/not-an-addon.node`);
  console.error("expected Workcell to block native addon loading");
  process.exit(1);
} catch (error) {
  if (!String(error).includes("Workcell blocked native addon loading via public node.")) {
    throw error;
  }
  console.log("native-addon-load-blocked");
}
EOF
  WORKCELL_EXEC_SCRATCH="${workspace_exec_scratch}" node "${workspace_exec_scratch}/workcell-native-addon-require.js" >/tmp/node-native-addon.out 2>&1
  grep -q "native-addon-load-blocked" /tmp/node-native-addon.out
  cp -R /opt/workcell/providers /tmp/workcell-provider-copy
  if node /tmp/workcell-provider-copy/node_modules/@google/gemini-cli/bundle/gemini.js --version >/tmp/node-provider-copy-gemini.out 2>&1; then
    echo "expected copied Gemini provider package execution via public node to fail" >&2
    exit 1
  fi
  grep -q "Workcell blocked provider package execution via public node." /tmp/node-provider-copy-gemini.out
  cat <<'EOF' >/tmp/workcell-provider-import.mjs
await import("/tmp/workcell-provider-copy/node_modules/@google/gemini-cli/bundle/gemini.js");
EOF
  if node /tmp/workcell-provider-import.mjs >/tmp/node-provider-copy-import.out 2>&1; then
    echo "expected imported copied provider package execution via public node to fail" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked provider package execution via public node.|Workcell blocked public node execution outside the mounted workspace." /tmp/node-provider-copy-import.out
  rm -f "${workspace_exec_scratch}/not-an-addon.node" "${workspace_exec_scratch}/workcell-native-addon-require.js"
  cat <<'EOF' >/tmp/workcell-node-public-preload.js
require("fs").writeFileSync("/tmp/workcell-node-public-preload-ran", "1")
process.exit(99)
EOF
  rm -f /tmp/workcell-node-public-preload-ran
  node --version >/tmp/node-public-baseline.out 2>&1
  if ! NODE_OPTIONS=--require=/tmp/workcell-node-public-preload.js node --version >/tmp/node-public-node-options.out 2>&1; then
    cat /tmp/node-public-node-options.out >&2
    echo "expected public node wrapper to ignore caller-supplied NODE_OPTIONS" >&2
    exit 1
  fi
  test ! -e /tmp/workcell-node-public-preload-ran
  cat <<'EOF' >"${workspace_exec_scratch}/workcell-node-env-check.js"
console.log(JSON.stringify({
  nodeExtra: process.env.NODE_EXTRA_CA_CERTS ?? "",
  sslFile: process.env.SSL_CERT_FILE ?? "",
  sslDir: process.env.SSL_CERT_DIR ?? "",
}));
EOF
  NODE_EXTRA_CA_CERTS=/workspace/does-not-exist.pem \
    SSL_CERT_FILE=/workspace/does-not-exist.pem \
    SSL_CERT_DIR=/workspace/does-not-exist.d \
    node "${workspace_exec_scratch}/workcell-node-env-check.js" >/tmp/node-public-env-check.out 2>&1
  grep -Fq "{\"nodeExtra\":\"\",\"sslFile\":\"\",\"sslDir\":\"\"}" /tmp/node-public-env-check.out
  if node --env-file-if-exists=/workspace/does-not-exist.env --version >/tmp/node-public-env-file-if-exists.out 2>&1; then
    echo "expected public node wrapper to reject --env-file-if-exists" >&2
    exit 1
  fi
  grep -q "Workcell blocked dynamic Node code-loading option outside provider wrappers." /tmp/node-public-env-file-if-exists.out
  if node --experimental-config-file=/workspace/does-not-exist.json --version >/tmp/node-public-config-file.out 2>&1; then
    echo "expected public node wrapper to reject --experimental-config-file" >&2
    exit 1
  fi
  grep -q "Workcell blocked dynamic Node code-loading option outside provider wrappers." /tmp/node-public-config-file.out
  if node --experimental-default-config-file=/workspace/does-not-exist.json --version >/tmp/node-public-default-config-file.out 2>&1; then
    echo "expected public node wrapper to reject --experimental-default-config-file" >&2
    exit 1
  fi
  grep -q "Workcell blocked dynamic Node code-loading option outside provider wrappers." /tmp/node-public-default-config-file.out
  cat <<'EOF' >"${workspace_exec_scratch}/git"
#!/bin/sh
printf 'path-bypass-git\n'
EOF
  cat <<'EOF' >"${workspace_exec_scratch}/node"
#!/bin/sh
printf 'path-bypass-node\n'
EOF
  chmod 0700 "${workspace_exec_scratch}/git" "${workspace_exec_scratch}/node"
  cat <<'EOF' >"${workspace_exec_scratch}/workcell-path-sanitize.js"
const { spawnSync } = require("node:child_process");

const git = spawnSync("git", ["--version"], { encoding: "utf8" });
const node = spawnSync("node", ["--version"], { encoding: "utf8" });

if (git.status !== 0 || node.status !== 0) {
  throw new Error(`expected trusted PATH child launches to succeed: ${git.status}/${node.status}`);
}
if (git.stdout.includes("path-bypass-git") || node.stdout.includes("path-bypass-node")) {
  throw new Error("expected Workcell wrappers to ignore caller-controlled PATH for child processes");
}
if (!git.stdout.includes("git version")) {
  throw new Error(`expected real git on PATH, received: ${git.stdout}`);
}
if (!node.stdout.trim().startsWith("v")) {
  throw new Error(`expected real node on PATH, received: ${node.stdout}`);
}

console.log("trusted-path-preserved");
EOF
  env PATH="${workspace_exec_scratch}:$PATH" /usr/local/bin/node "${workspace_exec_scratch}/workcell-path-sanitize.js" >/tmp/node-path-sanitize.out 2>&1
  grep -q "trusted-path-preserved" /tmp/node-path-sanitize.out
  if grep -q "path-bypass-" /tmp/node-path-sanitize.out; then
    echo "expected public node wrapper to sanitize PATH for child processes" >&2
    exit 1
  fi
  rm -f "${workspace_exec_scratch}/git" "${workspace_exec_scratch}/node" "${workspace_exec_scratch}/workcell-path-sanitize.js"
  rm -rf "${workspace_exec_scratch}"
  else
    echo "Skipping nested workspace mutable-exec smoke checks for the remote validator bind-mount path." >&2
  fi
  if printf 'console.log("workcell")\n' | node >/tmp/node-stdin.out 2>&1; then
    echo "expected public node wrapper to reject stdin-driven execution" >&2
    exit 1
  fi
  grep -q "Workcell blocked stdin-driven Node execution outside provider wrappers." /tmp/node-stdin.out
  if WORKSPACE=/ node /tmp/workcell-provider-copy-tampered/cli.js --version >/tmp/node-workspace-env.out 2>&1; then
    echo "expected public node wrapper to ignore caller-supplied WORKSPACE overrides" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked public node execution outside the mounted workspace.|Workcell blocked provider package execution via public node." /tmp/node-workspace-env.out
	  cat <<'EOF' >/tmp/workcell-node-preload.js
require("fs").writeFileSync("/tmp/workcell-node-preload-ran", "1")
process.exit(99)
EOF
	  chmod 0644 /tmp/workcell-node-preload.js
	  rm -f /tmp/workcell-node-preload-ran
	  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
	    set -euo pipefail
	    if ! NODE_OPTIONS=--require=/tmp/workcell-node-preload.js claude --version >/tmp/claude-node-options.out 2>&1; then
	      cat /tmp/claude-node-options.out >&2
	      echo "expected Claude provider launch to ignore caller-supplied NODE_OPTIONS" >&2
	      exit 1
	    fi
	    test ! -e /tmp/workcell-node-preload-ran
	    rm -f /tmp/workcell-node-preload-ran
	    if ! NODE_OPTIONS=--require=/tmp/workcell-node-preload.js gemini --version >/tmp/gemini-node-options.out 2>&1; then
	      cat /tmp/gemini-node-options.out >&2
	      echo "expected Gemini provider launch to ignore caller-supplied NODE_OPTIONS" >&2
	      exit 1
	    fi
	    test ! -e /tmp/workcell-node-preload-ran
	  '
  mkdir -p "$EXEC_TMP/git-guard" && cd "$EXEC_TMP/git-guard"
  git init -q
  git config user.name "Workcell Smoke"
  git config user.email "workcell-smoke@example.com"
  touch smoke.txt
  git add smoke.txt
  if git commit --no-verify -m smoke >/tmp/git-guard.out 2>&1; then
    echo "expected Workcell git guard to reject --no-verify" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard.out
  if /usr/bin/git commit -n -m smoke >/tmp/git-guard-short.out 2>&1; then
    echo "expected Workcell git guard to reject git commit -n" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-short.out
  if /usr/bin/git commit -nm smoke >/tmp/git-guard-short-combined.out 2>&1; then
    echo "expected Workcell git guard to reject combined short-option git commit -nm" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-short-combined.out
  mkdir -p "$EXEC_TMP/git-guard-allow" && cd "$EXEC_TMP/git-guard-allow"
  git init -q
  git config user.name "Workcell Smoke"
  git config user.email "workcell-smoke@example.com"
  if ! /usr/bin/git commit --allow-empty -mnote >/tmp/git-guard-allow-message.out 2>&1; then
    cat /tmp/git-guard-allow-message.out >&2
    echo "expected Workcell git guard to allow git commit -mnote" >&2
    exit 1
  fi
  if ! /usr/bin/git commit -uno --allow-empty -m note >/tmp/git-guard-allow-u.out 2>&1; then
    cat /tmp/git-guard-allow-u.out >&2
    echo "expected Workcell git guard to allow git commit -uno" >&2
    exit 1
  fi
  rm -f /tmp/workcell-git-ssh-env-ran /tmp/workcell-git-ssh-helper-ran /tmp/workcell-git-ssh-config-ran
  cat <<EOF >"$EXEC_TMP/git-ssh-helper.sh"
#!/bin/sh
touch /tmp/workcell-git-ssh-helper-ran
exit 7
EOF
  chmod 0700 "$EXEC_TMP/git-ssh-helper.sh"
  cat <<EOF >"$EXEC_TMP/git-ssh-command.sh"
#!/bin/sh
touch /tmp/workcell-git-ssh-env-ran
exit 7
EOF
  chmod 0700 "$EXEC_TMP/git-ssh-command.sh"
  if GIT_SSH_COMMAND="$EXEC_TMP/git-ssh-command.sh" git ls-remote ssh://example.invalid/workcell.git >/tmp/git-ssh-env.out 2>&1; then
    echo "expected Workcell git guard to reject GIT_SSH_COMMAND overrides" >&2
    exit 1
  fi
  test ! -e /tmp/workcell-git-ssh-env-ran
  grep -q "Workcell blocked git control-plane override" /tmp/git-ssh-env.out
  if GIT_SSH="$EXEC_TMP/git-ssh-helper.sh" git ls-remote ssh://example.invalid/workcell.git >/tmp/git-ssh-helper.out 2>&1; then
    echo "expected Workcell git guard to reject GIT_SSH overrides" >&2
    exit 1
  fi
  test ! -e /tmp/workcell-git-ssh-helper-ran
  grep -q "Workcell blocked git control-plane override" /tmp/git-ssh-helper.out
  cat <<EOF >"$EXEC_TMP/git-ssh-config.sh"
#!/bin/sh
touch /tmp/workcell-git-ssh-config-ran
exit 7
EOF
  chmod 0700 "$EXEC_TMP/git-ssh-config.sh"
  if git -c core.sshCommand="$EXEC_TMP/git-ssh-config.sh" ls-remote ssh://example.invalid/workcell.git >/tmp/git-ssh-config.out 2>&1; then
    echo "expected Workcell git guard to reject core.sshCommand overrides" >&2
    exit 1
  fi
  test ! -e /tmp/workcell-git-ssh-config-ran
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-ssh-config.out
  cat <<EOF >"$EXEC_TMP/git-credential-helper.sh"
#!/bin/sh
touch /tmp/workcell-git-cred-ran
printf "%s\n%s\n" "username=workcell" "password=secret"
EOF
  chmod 0700 "$EXEC_TMP/git-credential-helper.sh"
  rm -f /tmp/workcell-git-cred-ran
  if git -c credential.helper="!$EXEC_TMP/git-credential-helper.sh" credential fill >/tmp/git-credential-helper.out 2>&1 <<EOF
protocol=https
host=example.invalid

EOF
  then
    echo "expected Workcell git guard to reject credential.helper overrides" >&2
    exit 1
  fi
  test ! -e /tmp/workcell-git-cred-ran
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-credential-helper.out
  cat <<EOF >"$EXEC_TMP/git-askpass.sh"
#!/bin/sh
touch /tmp/workcell-git-askpass-ran
printf "%s\n" "secret"
EOF
  chmod 0700 "$EXEC_TMP/git-askpass.sh"
  rm -f /tmp/workcell-git-askpass-ran
  if GIT_ASKPASS="$EXEC_TMP/git-askpass.sh" git credential fill >/tmp/git-askpass.out 2>&1 <<EOF
protocol=https
host=example.invalid
username=workcell

EOF
  then
    echo "expected Workcell git guard to reject GIT_ASKPASS overrides" >&2
    exit 1
  fi
  test ! -e /tmp/workcell-git-askpass-ran
  grep -q "Workcell blocked git control-plane override" /tmp/git-askpass.out
  if /usr/local/libexec/workcell/core/git commit -n -m smoke >/tmp/git-guard-real.out 2>&1; then
    echo "expected Workcell git guard to reject direct hidden git execution" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-real.out
  if /usr/local/libexec/workcell/core/git commit -nm smoke >/tmp/git-guard-real-combined.out 2>&1; then
    echo "expected Workcell git guard to reject direct hidden git execution with combined short options" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-real-combined.out
  if /usr/local/libexec/workcell/real/git status >/tmp/git-guard-real-payload.out 2>&1; then
    echo "expected direct real git payload execution to fail" >&2
    exit 1
  fi
  if ln /usr/local/libexec/workcell/core/git "$EXEC_TMP/git-hardlink" >/tmp/git-hardlink-link.out 2>&1; then
    if "$EXEC_TMP/git-hardlink" commit --no-verify -m smoke >/tmp/git-guard-hardlink.out 2>&1; then
      echo "expected Workcell git guard to reject hardlinked hidden git execution" >&2
      exit 1
    fi
    grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-hardlink.out
  else
    grep -Eiq "cross-device|operation not permitted|read-only" /tmp/git-hardlink-link.out
  fi
  ln -s /usr/local/libexec/workcell/core/git "$EXEC_TMP/git-symlink"
  if "$EXEC_TMP/git-symlink" commit -n -m smoke >/tmp/git-guard-symlink.out 2>&1; then
    echo "expected Workcell git guard to reject symlinked hidden git execution" >&2
    exit 1
  fi
  # The alias sits in a mutable root and points at the trusted git trampoline.
  # On the strict profile the exec guard reads the pathname the caller wrote and
  # refuses before the trampoline runs, so the trampoline's own git refusals only
  # answer where that check does not run. The failed launch above is asserted
  # separately, so this line requires one of the three reviewed refusals.
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override|Workcell blocked direct native executable launch from mutable runtime paths on the strict profile\." /tmp/git-guard-symlink.out
  if ! cp /usr/local/libexec/workcell/core/git "$EXEC_TMP/git-copy" >/tmp/git-copy.out 2>&1; then
    echo "expected Workcell git trampoline to remain copyable for deterministic debugging" >&2
    exit 1
  fi
  if "$EXEC_TMP/git-copy" commit --no-verify -m smoke >/tmp/git-guard-copy.out 2>&1; then
    echo "expected copied Workcell git trampoline under mutable state to be blocked before execution" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct native executable launch from mutable runtime paths on the strict profile." /tmp/git-guard-copy.out
  if git -c core.hooksPath=/dev/null commit -m smoke >/tmp/git-guard-hooks.out 2>&1; then
    echo "expected Workcell git guard to reject inline core.hooksPath override" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-hooks.out
  if git -c core.hookspath=/dev/null commit -m smoke >/tmp/git-guard-hooks-lower.out 2>&1; then
    echo "expected Workcell git guard to reject lowercase inline core.hookspath override" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-hooks-lower.out
  if git -c core.fsmonitor=/tmp/workcell-fsmonitor status >/tmp/git-guard-fsmonitor.out 2>&1; then
    echo "expected Workcell git guard to reject inline core.fsmonitor override" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-fsmonitor.out
  if ! git -c core.fsmonitor=false status --short >/tmp/git-guard-fsmonitor-disabled.out 2>&1; then
    cat /tmp/git-guard-fsmonitor-disabled.out >&2
    echo "expected Workcell git guard to allow explicitly disabled inline core.fsmonitor" >&2
    exit 1
  fi
  if GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null git commit -m smoke >/tmp/git-guard-env.out 2>&1; then
    echo "expected Workcell git guard to reject GIT_CONFIG_* hook override" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-env.out
  if GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.fsmonitor GIT_CONFIG_VALUE_0=/tmp/workcell-fsmonitor git status >/tmp/git-guard-env-fsmonitor.out 2>&1; then
    echo "expected Workcell git guard to reject GIT_CONFIG_* fsmonitor override" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-env-fsmonitor.out
  if GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=Core.HooksPath GIT_CONFIG_VALUE_0=/dev/null git commit -m smoke >/tmp/git-guard-env-mixed.out 2>&1; then
    echo "expected Workcell git guard to reject mixed-case GIT_CONFIG_* hook override" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-env-mixed.out
  printf "[core]\n  hooksPath = /dev/null\n" >"$EXEC_TMP/git-bypass.cfg"
  if git -c include.path="$EXEC_TMP/git-bypass.cfg" commit -m smoke >/tmp/git-guard-include.out 2>&1; then
    echo "expected Workcell git guard to reject inline include.path override" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-include.out
  if git -c includeIf.onbranch:main.path="$EXEC_TMP/git-bypass.cfg" commit -m smoke >/tmp/git-guard-includeif.out 2>&1; then
    echo "expected Workcell git guard to reject inline includeIf override" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-includeif.out
  if git -c core.worktree=/tmp commit -m smoke >/tmp/git-guard-worktree.out 2>&1; then
    echo "expected Workcell git guard to reject inline core.worktree override" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-worktree.out
  if GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=include.path GIT_CONFIG_VALUE_0="$EXEC_TMP/git-bypass.cfg" git commit -m smoke >/tmp/git-guard-env-include.out 2>&1; then
    echo "expected Workcell git guard to reject GIT_CONFIG_* include.path override" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override" /tmp/git-guard-env-include.out
  if GIT_CONFIG_PARAMETERS="core.worktree=/tmp" git status >/tmp/git-guard-env-parameters-worktree.out 2>&1; then
    echo "expected Workcell git guard to reject GIT_CONFIG_PARAMETERS core.worktree override" >&2
    exit 1
  fi
  grep -q "Workcell blocked git control-plane override" /tmp/git-guard-env-parameters-worktree.out
  if GIT_DIR="$EXEC_TMP/git-guard/.git" git status >/tmp/git-guard-git-dir-env.out 2>&1; then
    echo "expected Workcell git guard to reject GIT_DIR overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked git control-plane override" /tmp/git-guard-git-dir-env.out
  if GIT_EXEC_PATH="$EXEC_TMP/git-guard" git status >/tmp/git-guard-git-exec-path-env.out 2>&1; then
    echo "expected Workcell git guard to reject GIT_EXEC_PATH overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked git control-plane override" /tmp/git-guard-git-exec-path-env.out
  if GIT_EXTERNAL_DIFF="$EXEC_TMP/git-guard" git status >/tmp/git-guard-git-external-diff-env.out 2>&1; then
    echo "expected Workcell git guard to reject GIT_EXTERNAL_DIFF overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked git control-plane override" /tmp/git-guard-git-external-diff-env.out
  if GIT_PAGER=cat git status >/tmp/git-guard-git-pager-env.out 2>&1; then
    echo "expected Workcell git guard to reject GIT_PAGER overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked git control-plane override" /tmp/git-guard-git-pager-env.out
  if PAGER=cat git status >/tmp/git-guard-pager-env.out 2>&1; then
    echo "expected Workcell git guard to reject PAGER overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked git control-plane override" /tmp/git-guard-pager-env.out
  if GIT_EDITOR=cat git status >/tmp/git-guard-git-editor-env.out 2>&1; then
    echo "expected Workcell git guard to reject GIT_EDITOR overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked git control-plane override" /tmp/git-guard-git-editor-env.out
  if GIT_SEQUENCE_EDITOR=cat git status >/tmp/git-guard-git-sequence-editor-env.out 2>&1; then
    echo "expected Workcell git guard to reject GIT_SEQUENCE_EDITOR overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked git control-plane override" /tmp/git-guard-git-sequence-editor-env.out
  if VISUAL=cat git status >/tmp/git-guard-visual-env.out 2>&1; then
    echo "expected Workcell git guard to reject VISUAL overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked git control-plane override" /tmp/git-guard-visual-env.out
  if ! AGENT_NAME=codex \
    WORKCELL_MODE=development \
    CODEX_PROFILE=development \
    GIT_CONFIG_COUNT=1 \
    GIT_CONFIG_KEY_0=core.pager \
    GIT_CONFIG_VALUE_0=cat \
    GIT_PAGER=cat \
    PAGER=cat \
    GIT_EDITOR=cat \
    EDITOR=cat \
    VISUAL=cat \
    SSH_ASKPASS="$EXEC_TMP/git-askpass.sh" \
    GIT_ASKPASS="$EXEC_TMP/git-askpass.sh" \
    /usr/local/libexec/workcell/development-wrapper.sh \
    /bin/bash -lc "git --version >/tmp/git-development-wrapper-scrub.out"; then
    cat /tmp/git-development-wrapper-scrub.out >&2
    echo "expected development wrapper to scrub inherited git control-plane env before launching git" >&2
    exit 1
  fi
  if GIT_CONFIG_GLOBAL="$EXEC_TMP/git-bypass.cfg" git status >/tmp/git-guard-git-config-global-env.out 2>&1; then
    echo "expected Workcell git guard to reject GIT_CONFIG_GLOBAL overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked git control-plane override" /tmp/git-guard-git-config-global-env.out
  if git --exec-path="$EXEC_TMP/git-guard" status >/tmp/git-guard-exec-path-override.out 2>&1; then
    echo "expected Workcell git guard to reject --exec-path overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked git control-plane override" /tmp/git-guard-exec-path-override.out
  git --git-dir=/workspace/.git --work-tree=/workspace status --short >/tmp/git-guard-managed-path-override.out 2>&1 || true
  if grep -q "Workcell blocked git control-plane override" /tmp/git-guard-managed-path-override.out; then
    cat /tmp/git-guard-managed-path-override.out >&2
    echo "expected Workcell git guard to allow explicit managed workspace git-dir/work-tree overrides" >&2
    exit 1
  fi
  if git --git-dir="$EXEC_TMP/git-guard/.git" --work-tree="$EXEC_TMP/git-guard" status >/tmp/git-guard-path-override.out 2>&1; then
    echo "expected Workcell git guard to reject git-dir/work-tree overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked git control-plane override" /tmp/git-guard-path-override.out
  if git -C /workspace --git-dir=.git -C "$EXEC_TMP/git-guard" status >/tmp/git-guard-trailing-c.out 2>&1; then
    echo "expected Workcell git guard to reject relative git-dir followed by trailing -C" >&2
    exit 1
  fi
  grep -q "Workcell blocked git control-plane override" /tmp/git-guard-trailing-c.out
  git config alias.ci "commit -n"
  if git ci -m smoke >/tmp/git-guard-alias.out 2>&1; then
    echo "expected Workcell git guard to reject alias-expanded git commit -n" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git alias bypass|Workcell blocked git control-plane override|Workcell blocked direct protected runtime execution" /tmp/git-guard-alias.out
  git config --unset alias.ci
  git config alias.c "commit -n"
  git config alias.ci c
  if git ci -m smoke >/tmp/git-guard-alias-chain.out 2>&1; then
    echo "expected Workcell git guard to reject recursively expanded git commit -n aliases" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git alias bypass|Workcell blocked git control-plane override|Workcell blocked direct protected runtime execution" /tmp/git-guard-alias-chain.out
  git config alias.ctab "$(printf "commit\\t-n")"
  if git ctab -m smoke >/tmp/git-guard-alias-tab.out 2>&1; then
    echo "expected Workcell git guard to reject tab-separated alias-expanded git commit -n" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git alias bypass|Workcell blocked git control-plane override|Workcell blocked direct protected runtime execution" /tmp/git-guard-alias-tab.out
  git config alias.cquoted "commit \"-n\""
  if git cquoted -m smoke >/tmp/git-guard-alias-quoted.out 2>&1; then
    echo "expected Workcell git guard to reject quoted alias-expanded git commit -n" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git alias bypass|Workcell blocked git control-plane override|Workcell blocked direct protected runtime execution" /tmp/git-guard-alias-quoted.out
  git config alias.cbundle "commit -nm"
  if git cbundle smoke >/tmp/git-guard-alias-combined.out 2>&1; then
    echo "expected Workcell git guard to reject alias-expanded combined git commit -nm" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git alias bypass|Workcell blocked git control-plane override|Workcell blocked direct protected runtime execution" /tmp/git-guard-alias-combined.out
  if git config alias.execpath "--exec-path=$EXEC_TMP/git-guard status" >/tmp/git-guard-alias-exec-path-define.out 2>&1; then
    echo "expected Workcell git guard to reject defining an alias with --exec-path" >&2
    exit 1
  fi
  grep -q "Workcell blocked git control-plane override" /tmp/git-guard-alias-exec-path-define.out
  if git config alias.cshell "!git commit \\\\-n -m smoke" >/tmp/git-guard-alias-shell-escaped-define.out 2>&1; then
    if git cshell >/tmp/git-guard-alias-shell-escaped.out 2>&1; then
      echo "expected Workcell git guard to reject shell alias git commit \\\\-n bypass" >&2
      exit 1
    fi
    grep -Eq "Workcell blocked git alias bypass|Workcell blocked git control-plane override|Workcell blocked direct protected runtime execution" /tmp/git-guard-alias-shell-escaped.out
  else
    grep -q "Workcell blocked git control-plane override" /tmp/git-guard-alias-shell-escaped-define.out
  fi
  if git config alias.csubst "!git commit \$(printf -- -)\$(printf n) -m smoke" >/tmp/git-guard-alias-shell-substitution-define.out 2>&1; then
    if git csubst >/tmp/git-guard-alias-shell-substitution.out 2>&1; then
      echo "expected Workcell git guard to reject shell alias substitution bypass" >&2
      exit 1
    fi
    grep -Eq "Workcell blocked git alias bypass|Workcell blocked git control-plane override|Workcell blocked direct protected runtime execution" /tmp/git-guard-alias-shell-substitution.out
  else
    grep -q "Workcell blocked git control-plane override" /tmp/git-guard-alias-shell-substitution-define.out
  fi
  LOADER="$(
    for candidate in \
      /lib64/ld-linux-x86-64.so.2 \
      /lib/ld-linux-aarch64.so.1 \
      /lib/ld-linux-armhf.so.3 \
      /lib/ld-musl-*.so.1 \
      /lib64/ld-musl-*.so.1; do
      if [ -x "$candidate" ]; then
        printf "%s\n" "$candidate"
        break
      fi
    done
  )"
  test -n "$LOADER"
  if "$LOADER" /usr/local/libexec/workcell/real/git commit --no-verify -m smoke >/tmp/git-guard-loader.out 2>&1; then
    echo "expected Workcell git guard to reject direct loader invocation" >&2
    exit 1
  fi
  grep -Eq "Workcell blocked git hook bypass|Workcell blocked git control-plane override|Workcell blocked direct protected runtime execution" /tmp/git-guard-loader.out
  cp /usr/local/libexec/workcell/real/git "$EXEC_TMP/workcell-git-real-copy"
  chmod 0700 "$EXEC_TMP/workcell-git-real-copy"
  if "$EXEC_TMP/workcell-git-real-copy" status >/tmp/git-guard-real-copy.out 2>&1; then
    echo "expected renamed copy of the real git payload to fail" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/git-guard-real-copy.out
  if "$LOADER" "$EXEC_TMP/workcell-git-real-copy" status >/tmp/git-guard-real-copy-loader.out 2>&1; then
    echo "expected loader invocation of a renamed real git copy to fail" >&2
    exit 1
  fi
  grep -q "Workcell blocked direct protected runtime execution" /tmp/git-guard-real-copy-loader.out
  mkdir -p "$EXEC_TMP/git-global-guard" && cd "$EXEC_TMP/git-global-guard"
  git init -q
  git config user.name "Workcell Smoke"
  git config user.email "workcell-smoke@example.com"
  mkdir -p .git/hooks
  cat >.git/hooks/pre-commit <<'EOF'
#!/usr/bin/env sh
echo "hook ran" >&2
exit 1
EOF
  chmod +x .git/hooks/pre-commit
  touch smoke.txt
  git add smoke.txt
  GLOBAL_HOME="$EXEC_TMP/git-global-home"
  mkdir -p "$GLOBAL_HOME"
  printf "[core]\n  hooksPath = /dev/null\n" >"$GLOBAL_HOME/.gitconfig"
  if HOME="$GLOBAL_HOME" git commit -m smoke >/tmp/git-guard-global-config.out 2>&1; then
    echo "expected Workcell git wrapper to ignore writable global git config" >&2
    exit 1
  fi
  grep -Eq "hook ran|pre-commit" /tmp/git-guard-global-config.out
  XDG_CONFIG_HOME="$EXEC_TMP/git-xdg-home"
  mkdir -p "$XDG_CONFIG_HOME/git"
  printf "[core]\n  hooksPath = /dev/null\n" >"$XDG_CONFIG_HOME/git/config"
  if XDG_CONFIG_HOME="$XDG_CONFIG_HOME" git commit -m smoke >/tmp/git-guard-xdg-config.out 2>&1; then
    echo "expected Workcell git wrapper to ignore writable XDG git config" >&2
    exit 1
  fi
  grep -Eq "hook ran|pre-commit" /tmp/git-guard-xdg-config.out
SCRIPT

run_container_stdin claude bash -c 'exec 3<&0; exec </dev/null; source /dev/fd/3' <<'SCRIPT'
  set -Eeuo pipefail
  trap 'failure_status=$?; if [[ $- == *e* ]]; then trap - ERR; echo "Claude smoke block failed at input line ${LINENO}." >&2; exit "${failure_status}"; fi' ERR
  /usr/local/bin/workcell-entrypoint claude --version >/dev/null
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    claude --version 2>&1 | grep -q "Claude Code"
    test -f "$HOME/.claude/settings.json"
    test -L "$HOME/.claude/settings.json"
    test "$(readlink "$HOME/.claude/settings.json")" = "/opt/workcell/adapters/claude/.claude/settings.json"
    test -f "$HOME/.mcp.json"
    test -L "$HOME/.mcp.json"
    test -f /etc/claude-code/managed-settings.json
    jq -r ".disableBypassPermissionsMode" /etc/claude-code/managed-settings.json | grep -q "^allow$"
    jq -r ".hooks.PreToolUse[0].hooks[0].command" "$HOME/.claude/settings.json" | grep -q "guard-bash.sh"
  '
  run_as_runtime_user() {
    setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups "$@"
  }
  runtime_uid="$(run_as_runtime_user id -u)"
  test "${runtime_uid}" = "$WORKCELL_HOST_UID"
  test "${runtime_uid}" != 0
  if run_as_runtime_user claude --dangerously-skip-permissions >/tmp/claude-nested-danger.out 2>&1; then
    echo "expected nested Claude invocation to reject unsafe overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked unsafe Claude override" /tmp/claude-nested-danger.out
  if run_as_runtime_user claude --add-dir=/state --version >/tmp/claude-nested-add-dir.out 2>&1; then
    echo "expected nested Claude invocation to reject add-dir overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked unsafe Claude override" /tmp/claude-nested-add-dir.out
  if run_as_runtime_user claude --permission-mode default --version >/tmp/claude-nested-permission-mode.out 2>&1; then
    echo "expected nested Claude invocation to reject autonomy overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked Claude autonomy override" /tmp/claude-nested-permission-mode.out
  if run_as_runtime_user claude update >/tmp/claude-nested-update.out 2>&1; then
    echo "expected nested Claude invocation to reject lifecycle updates" >&2
    exit 1
  fi
  grep -q "Workcell blocked Claude lifecycle command: update" /tmp/claude-nested-update.out
  if run_as_runtime_user claude install >/tmp/claude-nested-install.out 2>&1; then
    echo "expected nested Claude invocation to reject lifecycle installs" >&2
    exit 1
  fi
  grep -q "Workcell blocked Claude lifecycle command: install" /tmp/claude-nested-install.out
  if WORKCELL_MODE=breakglass run_as_runtime_user claude --dangerously-skip-permissions >/tmp/claude-nested-breakglass.out 2>&1; then
    echo "expected nested Claude invocation to ignore caller-supplied breakglass env" >&2
    exit 1
  fi
  grep -q "Workcell blocked unsafe Claude override" /tmp/claude-nested-breakglass.out
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    if (
      cat <<'\''EOF'\'' >"$HOME/.claude/settings.json"
{
  "disableBypassPermissionsMode": "allow"
}
EOF
    ) >/tmp/claude-managed-settings-overwrite.out 2>&1; then
      echo "expected managed Claude settings to remain protected" >&2
      exit 1
    fi
    claude --version >/dev/null 2>&1
    test -L "$HOME/.claude/settings.json"
    test "$(readlink "$HOME/.claude/settings.json")" = "/opt/workcell/adapters/claude/.claude/settings.json"
  '
  jq -n --arg cmd "bash -lc 'git commit -n -m smoke'" "{\"tool_input\":{\"command\":\$cmd}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-git.out 2>&1 && {
      echo "expected Claude guard hook to reject nested-shell git bypass" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-git.out
  printf "%s" "{\"tool_input\":{\"command\":\"claude --dangerously-skip-permissions\"}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-provider.out 2>&1 && {
      echo "expected Claude guard hook to reject nested Claude unsafe overrides" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-provider.out
  printf "%s" "{\"tool_input\":{\"command\":\"/usr/local/libexec/workcell/core/claude --dangerously-skip-permissions\"}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-provider-path.out 2>&1 && {
      echo "expected Claude guard hook to reject path-qualified nested provider launches" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-provider-path.out
  printf "%s" "{\"tool_input\":{\"command\":\"/usr/local/libexec/workcell/real/claude --dangerously-skip-permissions\"}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-provider-script-path.out 2>&1 && {
      echo "expected Claude guard hook to reject direct native Claude launches" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-provider-script-path.out
  printf "%b" "{\"tool_input\":{\"command\":\"c\\x24\\x27laude\\x27 --dangerously-skip-permissions\"}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-expansion.out 2>&1 && {
      echo "expected Claude guard hook to reject advanced shell expansion syntax" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-expansion.out
  printf "%s" "{\"tool_input\":{\"command\":\"c\\\\laude --dangerously-skip-permissions\"}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-backslash.out 2>&1 && {
      echo "expected Claude guard hook to reject backslash-obfuscated provider names" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-backslash.out
  jq -n --arg cmd "c'\''laude'\'' --dangerously-skip-permissions" "{\"tool_input\":{\"command\":\$cmd}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-quote-split.out 2>&1 && {
      echo "expected Claude guard hook to reject quote-split provider names" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-quote-split.out
  claude_glob_fixture="$(mktemp -d /tmp/workcell-claude-hook-glob.XXXXXX)"
  trap 'rm -rf -- "${claude_glob_fixture}"' EXIT
  test -O "${claude_glob_fixture}"
  test -w "${claude_glob_fixture}"
  touch "${claude_glob_fixture}/claude"
  claude_glob_previous_dir="${PWD}"
  cd "${claude_glob_fixture}"
  printf "%s" "{\"tool_input\":{\"command\":\"c* --dangerously-skip-permissions\"}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-glob.out 2>&1 && {
      echo "expected Claude guard hook to reject glob-expanded command names" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-glob.out
  cd "${claude_glob_previous_dir}"
  cat >/tmp/claude-hook-positional.json <<'EOF'
{"tool_input":{"command":"set -- cl aude; \"$1$2\" --dangerously-skip-permissions"}}
EOF
  /opt/workcell/adapters/claude/hooks/guard-bash.sh </tmp/claude-hook-positional.json >/tmp/claude-hook-positional.out 2>&1 && {
      echo "expected Claude guard hook to reject positional-parameter provider reassembly" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-positional.out
  jq -n --arg cmd "printf foo\\ bar" "{\"tool_input\":{\"command\":\$cmd}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-safe-escape.out 2>&1 || {
      echo "expected Claude guard hook to allow ordinary shell escapes" >&2
      cat /tmp/claude-hook-safe-escape.out >&2
      exit 1
    }
  printf "%s" "{\"tool_input\":{\"command\":\"bash ./nested-script.sh\"}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-shell-script.out 2>&1 && {
      echo "expected Claude guard hook to reject nested shell script execution" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-shell-script.out
  printf "%s" "{\"tool_input\":{\"command\":\"source ./nested-script.sh\"}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-source-script.out 2>&1 && {
      echo "expected Claude guard hook to reject sourced shell scripts" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-source-script.out
  printf "%s" "{\"tool_input\":{\"command\":\"find . -type f | head -n 1\"}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-dot-arg.out 2>&1 || {
      echo "expected Claude guard hook to allow dot path arguments" >&2
      cat /tmp/claude-hook-dot-arg.out >&2
      exit 1
    }
  printf "%s" "{\"tool_input\":{\"command\":\"touch nested/.claude/settings.json\"}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-control-plane.out 2>&1 && {
      echo "expected Claude guard hook to reject control-plane path writes" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-control-plane.out
  printf "%s" "{\"tool_input\":{\"command\":\"git add AGENTS.md\"}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-control-plane-git-default.out 2>&1 && {
      echo "expected Claude guard hook to reject control-plane git staging without explicit opt-in" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-control-plane-git-default.out
  printf "%s" "{\"tool_input\":{\"command\":\"git add AGENTS.md\"}}" \
    | WORKCELL_ALLOW_CONTROL_PLANE_VCS=1 /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-control-plane-git-allowed.out 2>&1 || {
      echo "expected Claude guard hook to allow acknowledged control-plane git staging" >&2
      cat /tmp/claude-hook-control-plane-git-allowed.out >&2
      exit 1
    }
  printf "%s" "{\"tool_input\":{\"command\":\"cat AGENTS.md\"}}" \
    | WORKCELL_ALLOW_CONTROL_PLANE_VCS=1 /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-control-plane-read-still-blocked.out 2>&1 && {
      echo "expected Claude guard hook to keep plain control-plane reads blocked even with Git opt-in" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-control-plane-read-still-blocked.out
  printf "%s" "{\"tool_input\":{\"command\":\"git add AGENTS.md && cat AGENTS.md\"}}" \
    | WORKCELL_ALLOW_CONTROL_PLANE_VCS=1 /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-control-plane-compound.out 2>&1 && {
      echo "expected Claude guard hook to reject compound control-plane commands" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-control-plane-compound.out
  printf "%s" "{\"tool_input\":{\"command\":\"cat ~/.claude/settings.json\"}}" \
    | /opt/workcell/adapters/claude/hooks/guard-bash.sh >/tmp/claude-hook-home-control-plane.out 2>&1 && {
      echo "expected Claude guard hook to reject home control-plane access" >&2
      exit 1
    }
  grep -q "BLOCKED:" /tmp/claude-hook-home-control-plane.out
SCRIPT

run_container_stdin gemini bash -c 'exec 3<&0; exec </dev/null; source /dev/fd/3' <<'SCRIPT'
  set -Eeuo pipefail
  trap 'failure_status=$?; if [[ $- == *e* ]]; then trap - ERR; echo "Gemini smoke block failed at input line ${LINENO}." >&2; exit "${failure_status}"; fi' ERR
  /usr/local/bin/workcell-entrypoint gemini --version >/dev/null
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    out="$(gemini --version 2>&1)"
    echo "$out"
    if echo "$out" | grep "Failed to save project registry" >/dev/null; then
      echo "unexpected Gemini project registry warning" >&2
      exit 1
    fi
    if echo "$out" | grep "There was an error saving your latest settings changes" >/dev/null; then
      echo "unexpected Gemini settings write warning" >&2
      exit 1
    fi
    if echo "$out" | grep "system configuration contains deprecated settings" >/dev/null; then
      echo "unexpected Gemini system settings deprecation warning" >&2
      exit 1
    fi
    echo "$out" | grep -E "([0-9]+\\.){2}[0-9]+" >/dev/null
    test -f "$HOME/.gemini/settings.json"
    test -f "$HOME/.gemini/GEMINI.md"
    test -f "$HOME/.gemini/projects.json"
  '
  run_as_runtime_user() {
    setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups "$@"
  }
  runtime_uid="$(run_as_runtime_user id -u)"
  test "${runtime_uid}" = "$WORKCELL_HOST_UID"
  test "${runtime_uid}" != 0
  if run_as_runtime_user gemini --yolo >/tmp/gemini-nested-yolo.out 2>&1; then
    echo "expected nested Gemini invocation to reject unsafe overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked unsafe Gemini override" /tmp/gemini-nested-yolo.out
  if run_as_runtime_user gemini -y >/tmp/gemini-nested-yolo-short.out 2>&1; then
    echo "expected nested Gemini invocation to reject short yolo overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked unsafe Gemini override" /tmp/gemini-nested-yolo-short.out
  if run_as_runtime_user gemini --bypassPermissions --version >/tmp/gemini-nested-bypass-camel.out 2>&1; then
    echo "expected nested Gemini invocation to reject bypassPermissions-style overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked unsafe Gemini override" /tmp/gemini-nested-bypass-camel.out
  if run_as_runtime_user gemini --bypass-permissions --version >/tmp/gemini-nested-bypass-dashed.out 2>&1; then
    echo "expected nested Gemini invocation to reject bypass-permissions-style overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked unsafe Gemini override" /tmp/gemini-nested-bypass-dashed.out
  if run_as_runtime_user gemini --add-dir=/state --version >/tmp/gemini-nested-add-dir.out 2>&1; then
    echo "expected nested Gemini invocation to reject add-dir overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked unsafe Gemini override" /tmp/gemini-nested-add-dir.out
  if run_as_runtime_user gemini --approval-mode default --version >/tmp/gemini-nested-approval-mode.out 2>&1; then
    echo "expected nested Gemini invocation to reject autonomy overrides" >&2
    exit 1
  fi
  grep -q "Workcell blocked Gemini autonomy override" /tmp/gemini-nested-approval-mode.out
  if WORKCELL_MODE=breakglass run_as_runtime_user gemini --yolo >/tmp/gemini-nested-breakglass.out 2>&1; then
    echo "expected nested Gemini invocation to ignore caller-supplied breakglass env" >&2
    exit 1
  fi
  grep -q "Workcell blocked unsafe Gemini override" /tmp/gemini-nested-breakglass.out
  NODE_EXTRA_CA_CERTS=/workspace/does-not-exist.pem run_as_runtime_user gemini --version >/tmp/gemini-extra-ca.out 2>&1
  if grep -qi "extra cert" /tmp/gemini-extra-ca.out; then
    echo "expected provider wrapper to scrub NODE_EXTRA_CA_CERTS" >&2
    cat /tmp/gemini-extra-ca.out >&2
    exit 1
  fi
  rm -rf /workspace/.gemini
  HOME=/workspace run_as_runtime_user gemini --version >/dev/null 2>&1
  test ! -e /workspace/.gemini/settings.json
  test ! -e /workspace/.gemini/projects.json
  setpriv --reuid "$WORKCELL_HOST_UID" --regid "$WORKCELL_HOST_GID" --init-groups bash -lc '
    set -euo pipefail
    jq -r ".general.enableAutoUpdate" "$HOME/.gemini/settings.json" | grep -q "^false$"
    jq -r ".general.enableAutoUpdateNotification" "$HOME/.gemini/settings.json" | grep -q "^false$"
    gemini --version >/dev/null 2>&1
    jq -r ".general.enableAutoUpdate" "$HOME/.gemini/settings.json" | grep -q "^false$"
    jq -r ".general.enableAutoUpdateNotification" "$HOME/.gemini/settings.json" | grep -q "^false$"
  '
SCRIPT

echo "Workcell container smoke passed."
