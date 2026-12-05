#!/usr/bin/env -S BASH_ENV= ENV= bash
workcell_entry_root="$(shopt -s nullglob && f="${BASH_SOURCE[0]}" r=scripts/check-pr-shape.sh && y=/usr/bin/find && { [[ -x "${y}" ]] || y=/bin/find; } && i=/usr/bin/id && { [[ -x "${i}" ]] || i=/bin/id; } && l=/bin/ls && { [[ -x "${l}" ]] || l=/usr/bin/ls; } && e=/usr/bin/getent && { [[ -x "${e}" ]] || e=/bin/getent; } && { [[ "${f}" == /* ]] || f="${PWD}/${f}"; } && cd -P -- "${f%/*}/" && d="${PWD}" && p="${d%/}/${f##*/}" && root="${p%/"${r}"}" && [[ -n "${root}" && "${root}/${r}" == "${p}" ]] && set -- "${p}" && f="${f%/*}" && while ((${#d} >= ${#root})); do cd -L -- "${f}/" && cd -P . && [[ "${PWD}" == "${d}" ]] && set -- "$@" "${d}" && d="${d%/*}" f="${f}/.." || exit 1; done && for h in scripts scripts/ci scripts/ci/lib scripts/lib scripts/lib/launcher runtime/container; do [[ ! -e "${root}/${h}" && ! -L "${root}/${h}" ]] || set -- "$@" "${root}/${h}" "${root}/${h}"/*; done && q="${root%/*}" && a=(/) && while [[ -n "${q}" ]]; do a+=("${q}") && q="${q%/*}"; done && { u="$(LC_ALL=C "${i}")" || u=""; } && g=(-perm -020) && { [[ "${u}" =~ ^uid=[0-9]+\(([^\)]+)\)\ gid=([0-9]+)\( ]] && n="${BASH_REMATCH[1]}" k="${BASH_REMATCH[2]}" && w="$(LC_ALL=C "${e}" group "${k}")" && [[ "${w}" == "${n}:"*":${k}:" ]] && j=$'\n' && o="${j}$(LC_ALL=C "${e}" passwd)" && o="${o//"${j}${n}:"/${j}#:#:#:#:}" && x=$'\n[^:\n]*:[^:\n]*:[^:\n]*:'"${k}:" && [[ ! "${o}" =~ ${x} ]] && g+=(! -gid "${k}") || :; } && { [[ "${OSTYPE}" != darwin* ]] || g+=(! -gid 80); } && bad="$("${y}" "$@" -maxdepth 0 \( ! -type d ! -type f -o ! -uid "${EUID}" ! -uid 0 -o "${g[@]}" -o -perm -002 \) -print)" && [[ -z "${bad}" ]] && bad="$("${y}" "${a[@]}" -maxdepth 0 \( ! -type d -o ! -uid "${EUID}" ! -uid 0 -o \( "${g[@]}" -o -perm -002 \) ! -perm -1000 \) -print)" && [[ -z "${bad}" ]] && if [[ "${OSTYPE}" == darwin* ]]; then z="$(LC_ALL=C "${l}" -lde -- "$@" "${a[@]}")" && x=$' allow ([^\n]*,)?(write|append|add_file|add_subdirectory|delete|delete_child|writeattr|writeextattr|writesecurity|chown)(,|\n|$)' && [[ ! "${z}" =~ ${x} ]]; else z="$(LC_ALL=C "${l}" -ld -- "$@" "${a[@]}")" && [[ $'\n'"${z}" != *$'\n'?????w????+* ]]; fi && printf '%s\n' "${root}")" || workcell_entry_root="" # fail-closed: an empty root stops the script below
[[ -n "${workcell_entry_root}" ]] || {
  echo "Run ${BASH_SOURCE[0]} from its own place in a Workcell tree that no other user can write, not through a symlink or a copy: it loads helpers from that tree. A filesystem without Unix permissions, such as WSL /mnt/c or exFAT, cannot hold such a tree." >&2
  exit 2
}
set -euo pipefail

ROOT_DIR="${workcell_entry_root}"
REPO_ROOT="${ROOT_DIR}"
BASE_REF=""
HEAD_REF="HEAD"
readonly DEFAULT_MAX_FILES=25
readonly DEFAULT_MAX_LINES=1200
readonly DEFAULT_MAX_AREAS=8
readonly DEFAULT_MAX_BINARY_FILES=0
readonly CERTIFIED_ADAPTER_MAX_FILES=125
readonly CERTIFIED_ADAPTER_MAX_LINES=10000
readonly CERTIFIED_ADAPTER_MAX_AREAS=12
readonly CERTIFIED_ADAPTER_MAX_BINARY_FILES=0
MAX_FILES="${DEFAULT_MAX_FILES}"
MAX_LINES="${DEFAULT_MAX_LINES}"
MAX_AREAS="${DEFAULT_MAX_AREAS}"
MAX_BINARY_FILES="${DEFAULT_MAX_BINARY_FILES}"
MARGIN="1.0"
ALLOW_CERTIFIED_ADAPTER_SHAPE=0
TRUSTED_HOST_PATH=""
HOST_GIT_BIN=""
REAL_HOME=""

build_trusted_host_path() {
  local dir=""
  local path=""

  for dir in /opt/homebrew/bin /usr/local/bin /usr/bin /bin /usr/sbin /sbin; do
    [[ -d "${dir}" ]] || continue
    if [[ -z "${path}" ]]; then
      path="${dir}"
    else
      path="${path}:${dir}"
    fi
  done
  printf '%s\n' "${path}"
}

resolve_fixed_host_tool() {
  local name="$1"
  shift
  local candidate=""

  for candidate in "$@"; do
    if [[ -x "${candidate}" ]]; then
      printf '%s\n' "${candidate}"
      return 0
    fi
  done

  echo "Missing trusted host tool: ${name}" >&2
  exit 1
}

run_clean_host_command_in_dir() {
  local dir="$1"
  shift

  [[ "$#" -gt 0 ]] || return 0
  if [[ ! -d "${dir}" ]]; then
    echo "Missing host working directory: ${dir}" >&2
    exit 2
  fi

  (
    cd "${dir}" &&
      env -i \
        PATH="${TRUSTED_HOST_PATH}" \
        HOME="${REAL_HOME}" \
        LC_ALL=C \
        LANG=C \
        "$@"
  )
}

workspace_is_git_worktree() {
  local workspace="$1"

  run_clean_host_command_in_dir "${workspace}" \
    "${HOST_GIT_BIN}" rev-parse --is-inside-work-tree >/dev/null 2>&1
}

# workspace_git_filter_override_args prints NUL-separated env assignments
# that cancel each filter driver command in the workspace's own Git config.
# They give git each key whole, as GIT_CONFIG_KEY_<n> and GIT_CONFIG_VALUE_<n>.
# A -c word cannot do this: git cuts the -c argument at its first equals sign,
# and a driver name can hold one, so `-c filter.a=b.clean=` cancels nothing.
workspace_git_filter_override_args() {
  local workspace="$1"
  local key=""
  local value=""
  local count=0

  workspace_is_git_worktree "${workspace}" || return 0
  while IFS= read -r key; do
    [[ -n "${key}" ]] || continue
    case "${key}" in
      filter.*.clean | filter.*.smudge | filter.*.process)
        value=""
        ;;
      filter.*.required)
        value="false"
        ;;
      *)
        continue
        ;;
    esac
    printf 'GIT_CONFIG_KEY_%d=%s\0GIT_CONFIG_VALUE_%d=%s\0' "${count}" "${key}" "${count}" "${value}"
    count=$((count + 1))
  done < <(
    run_clean_host_command_in_dir "${workspace}" env \
      GIT_CONFIG_NOSYSTEM=1 \
      GIT_CONFIG_SYSTEM=/dev/null \
      GIT_CONFIG_GLOBAL=/dev/null \
      "${HOST_GIT_BIN}" config --name-only --includes \
      --get-regexp '^filter\..*\.(clean|smudge|process|required)$' 2>/dev/null || true
  )
  if [[ "${count}" -gt 0 ]]; then
    printf 'GIT_CONFIG_COUNT=%d\0' "${count}"
  fi
}

run_workspace_safe_git_command_in_dir() {
  local workspace="$1"
  shift
  local -a filter_overrides=()
  local -a git_command=()
  local override=""

  # shellcheck disable=SC2312 # the helper ends in `|| true`; an empty override set is its designed result
  while IFS= read -r -d '' override; do
    filter_overrides+=("${override}")
  done < <(workspace_git_filter_override_args "${workspace}")

  git_command=(
    env
    GIT_CONFIG_NOSYSTEM=1
    GIT_CONFIG_SYSTEM=/dev/null
    GIT_CONFIG_GLOBAL=/dev/null
    GIT_GRAFT_FILE=/dev/null
  )
  if [[ ${#filter_overrides[@]} -gt 0 ]]; then
    git_command+=("${filter_overrides[@]}")
  fi
  git_command+=(
    "${HOST_GIT_BIN}"
    --no-replace-objects
    -c core.hooksPath=/dev/null
    -c core.fsmonitor=false
    -c core.multiPackIndex=false
    -c core.commitGraph=false
    -c advice.graftFileDeprecated=false
    -c diff.external=
    -c color.ui=false
  )
  git_command+=("$@")

  run_clean_host_command_in_dir "${workspace}" "${git_command[@]}"
}

record_changed_area() {
  local path="$1"
  local area=""

  [[ -n "${path}" ]] || return 0
  if [[ "${path}" == */* ]]; then
    area="${path%%/*}"
  else
    area="repo-root"
  fi
  if ! grep -Fxq -- "${area}" <<<"${changed_areas_text}"; then
    changed_areas_text+="${area}"$'\n'
  fi
}

usage() {
  cat <<'EOF'
Usage: check-pr-shape.sh [options]

Options:
  --repo-root PATH   Repository to inspect (default: script repo root)
  --base-ref REF     Base ref to compare against (default: origin/main or main)
  --head-ref REF     Head ref to compare (default: HEAD)
  --max-files N      Maximum changed files allowed (default: 25)
  --max-lines N      Maximum added+deleted lines allowed (default: 1200)
  --max-areas N      Maximum top-level areas allowed (default: 8)
  --max-binaries N   Maximum binary files allowed (default: 0)
  --margin F         Scale the files, lines, and areas limits by F, 0.01 to
                     1.0 with at most two decimals (default: 1.0). First
                     publication uses 0.66 to leave room for review fixes.
  --allow-certified-adapter-shape
                     Allow a reviewed certified-adapter PR shape up to
                     125 files, 10000 lines, 12 areas, and 0 binaries
  -h, --help         Show this help text
EOF
}

option_value_or_die() {
  local flag="$1"
  local value="${2:-}"

  if [[ -z "${value}" ]]; then
    echo "${flag} requires a value." >&2
    exit 2
  fi
  printf '%s\n' "${value}"
}

require_integer() {
  local label="$1"
  local value="$2"

  if [[ ! "${value}" =~ ^[0-9]+$ ]]; then
    echo "${label} must be a non-negative integer: ${value}" >&2
    exit 2
  fi
}

resolve_commit_or_die() {
  local repo_root="$1"
  local ref="$2"
  local commit=""

  commit="$(run_workspace_safe_git_command_in_dir "${repo_root}" rev-parse --verify --quiet "${ref}^{commit}" || true)"
  if [[ -z "${commit}" ]]; then
    echo "Unable to resolve commit for ref: ${ref}" >&2
    exit 2
  fi
  printf '%s\n' "${commit}"
}

default_base_ref() {
  local repo_root="$1"

  if run_workspace_safe_git_command_in_dir "${repo_root}" rev-parse --verify --quiet "refs/remotes/origin/main^{commit}" >/dev/null 2>&1; then
    printf '%s\n' "refs/remotes/origin/main"
    return 0
  fi
  if run_workspace_safe_git_command_in_dir "${repo_root}" rev-parse --verify --quiet "refs/heads/main^{commit}" >/dev/null 2>&1; then
    printf '%s\n' "refs/heads/main"
    return 0
  fi

  echo "Unable to determine a default base ref. Use --base-ref." >&2
  exit 2
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --repo-root)
      REPO_ROOT="$(option_value_or_die "$1" "${2-}")"
      shift 2
      ;;
    --base-ref)
      BASE_REF="$(option_value_or_die "$1" "${2-}")"
      shift 2
      ;;
    --head-ref)
      HEAD_REF="$(option_value_or_die "$1" "${2-}")"
      shift 2
      ;;
    --max-files)
      MAX_FILES="$(option_value_or_die "$1" "${2-}")"
      shift 2
      ;;
    --max-lines)
      MAX_LINES="$(option_value_or_die "$1" "${2-}")"
      shift 2
      ;;
    --max-areas)
      MAX_AREAS="$(option_value_or_die "$1" "${2-}")"
      shift 2
      ;;
    --max-binaries)
      MAX_BINARY_FILES="$(option_value_or_die "$1" "${2-}")"
      shift 2
      ;;
    --margin)
      MARGIN="$(option_value_or_die "$1" "${2-}")"
      shift 2
      ;;
    --allow-certified-adapter-shape)
      ALLOW_CERTIFIED_ADAPTER_SHAPE=1
      shift
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      echo "Unsupported check-pr-shape option: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

require_integer "--max-files" "${MAX_FILES}"
require_integer "--max-lines" "${MAX_LINES}"
require_integer "--max-areas" "${MAX_AREAS}"
require_integer "--max-binaries" "${MAX_BINARY_FILES}"
if [[ ! "${MARGIN}" =~ ^(1(\.00?)?|0\.(0[1-9]|[1-9][0-9]?))$ ]]; then
  echo "--margin must be 0.01 to 1.0 with at most two decimals: ${MARGIN}" >&2
  exit 2
fi
margin_hundredths=100
if [[ "${MARGIN}" == 0.* ]]; then
  margin_fraction="${MARGIN#0.}0"
  margin_hundredths=$((10#${margin_fraction:0:2}))
fi
# Floor, but never below 1 so a small margin cannot make a limit unreachable;
# an explicit limit of 0 stays 0.
scale_limit() {
  local scaled=$(($1 * margin_hundredths / 100))
  ((scaled >= 1 || $1 == 0)) || scaled=1
  printf '%d\n' "${scaled}"
}
MAX_FILES="$(scale_limit "${MAX_FILES}")"
MAX_LINES="$(scale_limit "${MAX_LINES}")"
MAX_AREAS="$(scale_limit "${MAX_AREAS}")"
TRUSTED_HOST_PATH="$(build_trusted_host_path)"
HOST_GIT_BIN="$(resolve_fixed_host_tool git /opt/homebrew/bin/git /usr/local/bin/git /usr/bin/git /bin/git)"
REAL_HOME="${HOME:-/}"
if [[ ! -d "${REAL_HOME}" ]]; then
  REAL_HOME="/"
fi

REPO_ROOT="$(cd "${REPO_ROOT}" && pwd -P)"
if ! run_workspace_safe_git_command_in_dir "${REPO_ROOT}" rev-parse --show-toplevel >/dev/null 2>&1; then
  echo "check-pr-shape requires a git worktree: ${REPO_ROOT}" >&2
  exit 2
fi

if [[ -z "${BASE_REF}" ]]; then
  BASE_REF="$(default_base_ref "${REPO_ROOT}")"
fi

base_commit="$(resolve_commit_or_die "${REPO_ROOT}" "${BASE_REF}")"
head_commit="$(resolve_commit_or_die "${REPO_ROOT}" "${HEAD_REF}")"
merge_base="$(run_workspace_safe_git_command_in_dir "${REPO_ROOT}" merge-base "${base_commit}" "${head_commit}")"

changed_files=0
changed_lines=0
binary_files=0
changed_areas_text=""

# Capture both diffs before the loops read them. A process substitution hides a
# `git diff` failure, and an unread diff would present as a zero-file, zero-line
# change that satisfies every shape budget below. `set -e` now aborts instead.
numstat_diff="$(run_workspace_safe_git_command_in_dir "${REPO_ROOT}" diff --numstat --find-renames "${merge_base}..${head_commit}")"
name_status_diff="$(run_workspace_safe_git_command_in_dir "${REPO_ROOT}" diff --name-status --find-renames "${merge_base}..${head_commit}")"

while IFS=$'\t' read -r additions deletions path; do
  [[ -n "${path:-}" ]] || continue
  changed_files=$((changed_files + 1))
  if [[ "${additions}" == "-" || "${deletions}" == "-" ]]; then
    binary_files=$((binary_files + 1))
  else
    changed_lines=$((changed_lines + additions + deletions))
  fi
done <<<"${numstat_diff}"

while IFS=$'\t' read -r status first_path second_path; do
  [[ -n "${status:-}" ]] || continue
  case "${status}" in
    R* | C*)
      record_changed_area "${first_path:-}"
      record_changed_area "${second_path:-}"
      ;;
    *)
      record_changed_area "${first_path:-}"
      ;;
  esac
done <<<"${name_status_diff}"

changed_area_count="$(printf '%s' "${changed_areas_text}" | grep -c . || true)"

normal_shape_ok=0
if ((changed_files <= MAX_FILES)) &&
  ((changed_lines <= MAX_LINES)) &&
  ((changed_area_count <= MAX_AREAS)) &&
  ((binary_files <= MAX_BINARY_FILES)); then
  normal_shape_ok=1
fi

certified_adapter_shape_ok=0
if ((changed_files <= CERTIFIED_ADAPTER_MAX_FILES)) &&
  ((changed_lines <= CERTIFIED_ADAPTER_MAX_LINES)) &&
  ((changed_area_count <= CERTIFIED_ADAPTER_MAX_AREAS)) &&
  ((binary_files <= CERTIFIED_ADAPTER_MAX_BINARY_FILES)); then
  certified_adapter_shape_ok=1
fi

# One machine-readable line; pre-merge.sh records it in the parity evidence.
print_budget_remaining() {
  printf 'PR shape budget remaining: files=%d lines=%d areas=%d binary_files=%d margin=%s\n' \
    "$((MAX_FILES - changed_files))" \
    "$((MAX_LINES - changed_lines))" \
    "$((MAX_AREAS - changed_area_count))" \
    "$((MAX_BINARY_FILES - binary_files))" \
    "${MARGIN}"
}

fail_pr_shape() {
  echo "PR shape check failed: the diff is too broad for a single reviewable PR." >&2
  printf '  base_ref=%s\n' "${BASE_REF}" >&2
  printf '  head_ref=%s\n' "${HEAD_REF}" >&2
  printf '  changed_files=%d (limit=%d)\n' "${changed_files}" "${MAX_FILES}" >&2
  printf '  changed_lines=%d (limit=%d)\n' "${changed_lines}" "${MAX_LINES}" >&2
  printf '  changed_areas=%d (limit=%d)\n' "${changed_area_count}" "${MAX_AREAS}" >&2
  printf '  binary_files=%d (limit=%d)\n' "${binary_files}" "${MAX_BINARY_FILES}" >&2
  if ((ALLOW_CERTIFIED_ADAPTER_SHAPE == 1)); then
    printf '  certified_adapter_changed_files=%d (limit=%d)\n' \
      "${changed_files}" \
      "${CERTIFIED_ADAPTER_MAX_FILES}" >&2
    printf '  certified_adapter_changed_lines=%d (limit=%d)\n' \
      "${changed_lines}" \
      "${CERTIFIED_ADAPTER_MAX_LINES}" >&2
    printf '  certified_adapter_changed_areas=%d (limit=%d)\n' \
      "${changed_area_count}" \
      "${CERTIFIED_ADAPTER_MAX_AREAS}" >&2
    printf '  certified_adapter_binary_files=%d (limit=%d)\n' \
      "${binary_files}" \
      "${CERTIFIED_ADAPTER_MAX_BINARY_FILES}" >&2
  fi
  # shellcheck disable=SC2312 # diagnostic text on the failure path; the exit status below is already decided
  printf '  areas=%s\n' "$(printf '%s' "${changed_areas_text}" | sort | paste -sd, -)" >&2
  echo "Split unrelated fixes, opportunistic cleanup, or separate reviewer-sized concerns before publishing." >&2
  exit 2
}

if ((changed_files == 0)); then
  printf 'PR shape check passed: no committed diff between %s and %s.\n' "${BASE_REF}" "${HEAD_REF}"
  print_budget_remaining
  exit 0
fi

if ((ALLOW_CERTIFIED_ADAPTER_SHAPE == 1 && certified_adapter_shape_ok == 0)); then
  fail_pr_shape
fi

if ((normal_shape_ok == 0)); then
  if ((ALLOW_CERTIFIED_ADAPTER_SHAPE == 1 && certified_adapter_shape_ok == 1)); then
    printf 'PR shape check passed with approved certified-adapter override: files=%d/%d lines=%d/%d areas=%d/%d binary_files=%d/%d\n' \
      "${changed_files}" \
      "${CERTIFIED_ADAPTER_MAX_FILES}" \
      "${changed_lines}" \
      "${CERTIFIED_ADAPTER_MAX_LINES}" \
      "${changed_area_count}" \
      "${CERTIFIED_ADAPTER_MAX_AREAS}" \
      "${binary_files}" \
      "${CERTIFIED_ADAPTER_MAX_BINARY_FILES}"
    MAX_FILES="${CERTIFIED_ADAPTER_MAX_FILES}"
    MAX_LINES="${CERTIFIED_ADAPTER_MAX_LINES}"
    MAX_AREAS="${CERTIFIED_ADAPTER_MAX_AREAS}"
    MAX_BINARY_FILES="${CERTIFIED_ADAPTER_MAX_BINARY_FILES}"
    print_budget_remaining
    exit 0
  fi
  fail_pr_shape
fi

printf 'PR shape check passed: files=%d lines=%d areas=%d binary_files=%d\n' \
  "${changed_files}" \
  "${changed_lines}" \
  "${changed_area_count}" \
  "${binary_files}"
print_budget_remaining
