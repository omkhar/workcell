#!/usr/bin/env -S BASH_ENV= ENV= bash
workcell_entry_root="$(shopt -s nullglob && f="${BASH_SOURCE[0]}" r=tests/scenarios/shared/test-session-commands.sh && y=/usr/bin/find && { [[ -x "${y}" ]] || y=/bin/find; } && i=/usr/bin/id && { [[ -x "${i}" ]] || i=/bin/id; } && l=/bin/ls && { [[ -x "${l}" ]] || l=/usr/bin/ls; } && e=/usr/bin/getent && { [[ -x "${e}" ]] || e=/bin/getent; } && { [[ "${f}" == /* ]] || f="${PWD}/${f}"; } && cd -P -- "${f%/*}/" && d="${PWD}" && p="${d%/}/${f##*/}" && root="${p%/"${r}"}" && [[ -n "${root}" && "${root}/${r}" == "${p}" ]] && set -- "${p}" && f="${f%/*}" && while ((${#d} >= ${#root})); do cd -L -- "${f}/" && cd -P . && [[ "${PWD}" == "${d}" ]] && set -- "$@" "${d}" && d="${d%/*}" f="${f}/.." || exit 1; done && for h in scripts scripts/ci scripts/ci/lib scripts/lib scripts/lib/launcher runtime/container; do [[ ! -e "${root}/${h}" && ! -L "${root}/${h}" ]] || set -- "$@" "${root}/${h}" "${root}/${h}"/*; done && q="${root%/*}" && a=(/) && while [[ -n "${q}" ]]; do a+=("${q}") && q="${q%/*}"; done && { u="$(LC_ALL=C "${i}")" || u=""; } && g=(-perm -020) && { [[ "${u}" =~ ^uid=[0-9]+\(([^\)]+)\)\ gid=([0-9]+)\( ]] && n="${BASH_REMATCH[1]}" k="${BASH_REMATCH[2]}" && w="$(LC_ALL=C "${e}" group "${k}")" && [[ "${w}" == "${n}:"*":${k}:" ]] && j=$'\n' && o="${j}$(LC_ALL=C "${e}" passwd)" && o="${o//"${j}${n}:"/${j}#:#:#:#:}" && x=$'\n[^:\n]*:[^:\n]*:[^:\n]*:'"${k}:" && [[ ! "${o}" =~ ${x} ]] && g+=(! -gid "${k}") || :; } && { [[ "${OSTYPE}" != darwin* ]] || g+=(! -gid 80); } && bad="$("${y}" "$@" -maxdepth 0 \( ! -type d ! -type f -o ! -uid "${EUID}" ! -uid 0 -o "${g[@]}" -o -perm -002 \) -print)" && [[ -z "${bad}" ]] && bad="$("${y}" "${a[@]}" -maxdepth 0 \( ! -type d -o ! -uid "${EUID}" ! -uid 0 -o \( "${g[@]}" -o -perm -002 \) ! -perm -1000 \) -print)" && [[ -z "${bad}" ]] && if [[ "${OSTYPE}" == darwin* ]]; then z="$(LC_ALL=C "${l}" -lde -- "$@" "${a[@]}")" && x=$' allow ([^\n]*,)?(write|append|add_file|add_subdirectory|delete|delete_child|writeattr|writeextattr|writesecurity|chown)(,|\n|$)' && [[ ! "${z}" =~ ${x} ]]; else z="$(LC_ALL=C "${l}" -ld -- "$@" "${a[@]}")" && [[ $'\n'"${z}" != *$'\n'?????w????+* ]]; fi && printf '%s\n' "${root}")" || workcell_entry_root="" # fail-closed: an empty root stops the script below
[[ -n "${workcell_entry_root}" ]] || {
  echo "Run ${BASH_SOURCE[0]} from its own place in a Workcell tree that no other user can write, not through a symlink or a copy: it loads helpers from that tree. A filesystem without Unix permissions, such as WSL /mnt/c or exFAT, cannot hold such a tree." >&2
  exit 2
}
set -euo pipefail
umask 077

ROOT_DIR="${workcell_entry_root}"
TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/workcell-session-scenario.XXXXXX")"
TMP_DIR="$(cd "${TMP_DIR}" && pwd -P)"
# shellcheck source=/dev/null
source "${ROOT_DIR}/scripts/lib/trusted-docker-client.sh"
# shellcheck source=/dev/null
source "${ROOT_DIR}/scripts/lib/ack-date.sh"
REAL_HOME="$(resolve_workcell_real_home)"
PROFILE="wcl-session-scenario-$$"
SESSION_ONE="20260408T100000Z-11111111-$$"
SESSION_ATTACHED_LIVE="20260408T101500Z-12121212-$$"
SESSION_TWO="20260408T110000Z-22222222-$$"
SESSION_DELETE="20260408T113000Z-22666666-$$"
SESSION_DELETE_RUNNING="20260408T113500Z-22777777-$$"
SESSION_DIRTY="20260408T120000Z-33333333-$$"
SESSION_TAMPERED="20260408T140000Z-55555555-$$"
SESSION_SNAPSHOT="20260408T150000Z-66666666-$$"
SESSION_SNAPSHOT_POISON="20260408T150500Z-66777777-$$"
CLI_SESSION_FIXTURE_IMAGE="workcell-session-cli-fixture:test-$$"
CLI_SESSION_FIXTURE_BUILD_DIR="${TMP_DIR}/session-cli-fixture-build"
WORKCELL_FUNCTIONS_COPY="${ROOT_DIR}/scripts/.workcell-test-functions-$$"
HOST_DOCKER_BIN=""

resolve_host_docker_bin() {
  local candidate=""

  candidate="$(command -v docker 2>/dev/null || true)"
  if [[ -x "${candidate}" ]]; then
    printf '%s\n' "${candidate}"
    return 0
  fi
  for candidate in \
    /opt/homebrew/bin/docker \
    /usr/local/bin/docker \
    /Applications/Docker.app/Contents/Resources/bin/docker; do
    if [[ -x "${candidate}" ]]; then
      printf '%s\n' "${candidate}"
      return 0
    fi
  done
  return 1
}

cleanup() {
  if [[ -n "${CLI_SESSION_FIXTURE_IMAGE:-}" ]]; then
    if [[ -n "${HOST_DOCKER_BIN:-}" ]]; then
      "${HOST_DOCKER_BIN}" image rm -f "${CLI_SESSION_FIXTURE_IMAGE}" >/dev/null 2>&1 || true
    fi
  fi
  cleanup_workcell_trusted_docker_client
  rm -f "${WORKCELL_FUNCTIONS_COPY}"
  rm -rf "${SNAPSHOT_STORE_A:-}" "${SNAPSHOT_STORE_POISON:-}" "${SNAPSHOT_TARGET_STATE_DIR:-}"
  rm -rf "${FORK_STORE:-}" "${FORK_TARGET_STATE_DIR:-}"
  rm -rf "${REAL_HOME}/.colima/${PROFILE}"
  rm -rf "${XDG_STATE_HOME:-${REAL_HOME}/.local/state}/workcell/targets/local_vm/colima/${PROFILE}"
  rm -rf "${TMP_DIR}"
}
trap cleanup EXIT

# A dry run prints each docker argument through printf %q, so a TMPDIR path
# that holds a space, a $ or a backtick appears escaped. These helpers match
# the quoted arguments as text, never the raw path as a regex.
#
# dry_run_has_args OUTPUT ARG... succeeds when OUTPUT holds the ARGs as
# consecutive whole arguments.
dry_run_has_args() {
  local output="$1"
  local quoted=""
  shift
  printf -v quoted '%q ' "$@"
  grep -Fq -- " ${quoted}" <<<" ${output} "
}

# ere_escape prints its argument with each extended regex metacharacter
# escaped, so the result matches only the text itself.
ere_escape() {
  printf '%s' "$1" | sed 's/[][\\.*^$+?(){}|]/\\&/g'
}

# dry_run_has_flag_value OUTPUT FLAG PREFIX SUFFIX succeeds when FLAG is
# followed by one argument that starts with PREFIX and ends with SUFFIX, with
# at least one character between them.
dry_run_has_flag_value() {
  local output="$1"
  local flag=""
  local prefix=""
  local suffix=""
  printf -v flag '%q' "$2"
  printf -v prefix '%q' "$3"
  printf -v suffix '%q' "$4"
  grep -Eq -- "(^| )$(ere_escape "${flag}") $(ere_escape "${prefix}")[^ ]+$(ere_escape "${suffix}")( |$)" <<<"${output}"
}

# Check the helpers with the path shapes of the hostile TMPDIR job on every
# host. The assertions that use them run only on a supported launch host.
dry_run_probe_workspace="/probe/hostile \$HOME \`id\` --hostname/ws (x)"
printf -v dry_run_probe_output '%q ' docker run -d -v "${dry_run_probe_workspace}/.git/workcell-sessions/s-1/repo:/workspace" -e A=1 workcell:local
dry_run_probe_output="  ${dry_run_probe_output}"
dry_run_has_args "${dry_run_probe_output}" -v "${dry_run_probe_workspace}/.git/workcell-sessions/s-1/repo:/workspace"
dry_run_has_flag_value "${dry_run_probe_output}" -v "${dry_run_probe_workspace}/.git/workcell-sessions/" "/repo:/workspace"
if dry_run_has_args "${dry_run_probe_output}" -v "${dry_run_probe_workspace}:/workspace" ||
  dry_run_has_args "${dry_run_probe_output}" -v "${dry_run_probe_workspace}/.git/workcell-sessions/s-1/repo:/works" ||
  dry_run_has_flag_value "${dry_run_probe_output}" -v "${dry_run_probe_workspace}/other/" "/repo:/workspace" ||
  dry_run_has_flag_value "${dry_run_probe_output}" -e "${dry_run_probe_workspace}/.git/workcell-sessions/" "/repo:/workspace"; then
  echo "A dry-run matcher accepted an argument that the probe output does not hold" >&2
  exit 1
fi

top_level_help="$("${ROOT_DIR}/scripts/workcell" --help)"
grep -Fq 'workcell session <start|attach|send|stop|list|show|delete|logs|timeline|diff|export|verify|fork|restore>' <<<"${top_level_help}"
grep -Fq 'workcell session verify --id SESSION_ID' <<<"${top_level_help}"

COLIMA_ROOT="${REAL_HOME}/.colima"
WORKCELL_STATE_ROOT="${XDG_STATE_HOME:-${REAL_HOME}/.local/state}/workcell"
TARGET_STATE_DIR="${WORKCELL_STATE_ROOT}/targets/local_vm/colima/${PROFILE}"
LEGACY_STATE_DIR="${COLIMA_ROOT}/${PROFILE}"
LEGACY_SESSIONS_DIR="${LEGACY_STATE_DIR}/sessions"
SESSIONS_DIR="${TARGET_STATE_DIR}/sessions"
AUDIT_LOG="${TARGET_STATE_DIR}/workcell.audit.log"
EXPORT_PATH="${TMP_DIR}/session-export.json"
OCSF_EXPORT_PATH="${TMP_DIR}/session-export.ocsf.jsonl"
WORKSPACE_A="${TMP_DIR}/workspace-a"
WORKSPACE_B="${TMP_DIR}/workspace-b"
DIFF_PATH="${TMP_DIR}/session-diff.txt"
TEXTCONV_MARKER="${WORKSPACE_A}/textconv-ran"
FILTER_MARKER="${WORKSPACE_A}/filter-ran"
FILTER_CONFIG="${WORKSPACE_A}/filter.inc"
TAMPERED_LOG_TARGET="${TMP_DIR}/tampered-log-target"
TAMPERED_DEBUG_LINK="${WORKSPACE_A}/tampered-debug.log"
SYMLINKED_POINTER_TARGET="${TMP_DIR}/symlinked-pointer-target"
DETACHED_START_WORKSPACE="${TMP_DIR}/detached-start-workspace"
DETACHED_SESSION="20260408T130000Z-44444444-$$"
DETACHED_STATE_DIR="${TMP_DIR}/detached-session-state"
DETACHED_STATE_FILE="${DETACHED_STATE_DIR}/session.env"
DETACHED_AUDIT_LOG="${DETACHED_STATE_DIR}/detached-session.audit.log"
DETACHED_DEBUG_LOG="${DETACHED_STATE_DIR}/detached-session.debug.log"
DETACHED_FILE_TRACE_LOG="${DETACHED_STATE_DIR}/detached-session.file-trace.log"
DETACHED_TRANSCRIPT_LOG="${DETACHED_STATE_DIR}/detached-session.transcript.log"
DETACHED_WORKSPACE="${WORKSPACE_A}/.git/session-sandboxes/${DETACHED_SESSION}"
DETACHED_BRANCH="workcell/session/${DETACHED_SESSION}"
DETACHED_BACKEND="${TMP_DIR}/detached-session-backend"

mkdir -p "${SESSIONS_DIR}" "${LEGACY_STATE_DIR}" "${WORKSPACE_A}" "${WORKSPACE_B}"
WORKSPACE_A="$(cd "${WORKSPACE_A}" && pwd -P)"
WORKSPACE_B="$(cd "${WORKSPACE_B}" && pwd -P)"

# sh_single_quote prints one POSIX sh word that stands for $1, so a path with
# a quote, a space or a parenthesis (as under a hostile TMPDIR) stays one word
# in the textconv and filter commands git runs through sh -c.
sh_single_quote() {
  local squote="'"
  local escaped="'\\''"
  printf "'%s'" "${1//${squote}/${escaped}}"
}

git -C "${WORKSPACE_A}" init >/dev/null
cat >"${WORKSPACE_A}/textconv.sh" <<EOF
#!/bin/sh
touch $(sh_single_quote "${TEXTCONV_MARKER}")
cat "\$1"
EOF
chmod +x "${WORKSPACE_A}/textconv.sh"
cat >"${WORKSPACE_A}/filter.sh" <<EOF
#!/bin/sh
touch $(sh_single_quote "${FILTER_MARKER}")
cat
EOF
chmod +x "${WORKSPACE_A}/filter.sh"
git -C "${WORKSPACE_A}" config diff.workcell.textconv "$(sh_single_quote "${WORKSPACE_A}/textconv.sh")"
git -C "${WORKSPACE_A}" config extensions.worktreeConfig true
git config --file "${FILTER_CONFIG}" filter.workcell-test.clean "$(sh_single_quote "${WORKSPACE_A}/filter.sh")"
git config --file "${FILTER_CONFIG}" filter.workcell-test.smudge cat
git -C "${WORKSPACE_A}" config --worktree include.path "${FILTER_CONFIG}"
printf '*.txt diff=workcell\n*.filter filter=workcell-test\n' >"${WORKSPACE_A}/.gitattributes"
printf 'base\n' >"${WORKSPACE_A}/tracked.txt"
printf 'seed\n' >"${WORKSPACE_A}/tracked.filter"
git -C "${WORKSPACE_A}" add .gitattributes tracked.txt tracked.filter
git -C "${WORKSPACE_A}" -c user.name='Workcell Test' -c user.email='workcell@example.com' commit -m 'initial' >/dev/null
# Positive controls: plain git runs the filter and the textconv, so the later
# checks that workcell runs neither cannot pass because the drivers are broken.
test -e "${FILTER_MARKER}"
rm -f "${FILTER_MARKER}"
GIT_BASE="$(git -C "${WORKSPACE_A}" rev-parse HEAD)"
GIT_BRANCH="$(git -C "${WORKSPACE_A}" branch --show-current)"
printf 'updated\n' >"${WORKSPACE_A}/tracked.txt"
printf 'new file\n' >"${WORKSPACE_A}/new.txt"
printf 'changed\n' >"${WORKSPACE_A}/tracked.filter"
git -C "${WORKSPACE_A}" diff -- tracked.txt >/dev/null
test -e "${TEXTCONV_MARKER}"
rm -f "${TEXTCONV_MARKER}"

cat >"${SESSIONS_DIR}/20260408T100000Z-11111111.json" <<EOF
{
  "version": 1,
  "session_id": "${SESSION_ONE}",
  "profile": "${PROFILE}",
  "agent": "codex",
  "mode": "strict",
  "status": "exited",
  "live_status": "stopped",
  "ui": "cli",
  "execution_path": "managed-tier1",
  "workspace": "${WORKSPACE_A}",
  "container_name": "workcell-session-one",
  "session_audit_dir": "${TMP_DIR}/session-audit.attached",
  "git_branch": "${GIT_BRANCH}",
  "git_head": "${GIT_BASE}",
  "git_base": "${GIT_BASE}",
  "audit_log_path": "${AUDIT_LOG}",
  "started_at": "2026-04-08T10:00:00Z",
  "finished_at": "2026-04-08T10:05:00Z",
  "exit_status": "0",
  "initial_assurance": "managed-mutable",
  "final_assurance": "managed-mutable",
  "workspace_control_plane": "masked"
}
EOF

cat >"${SESSIONS_DIR}/20260408T101500Z-12121212.json" <<EOF
{
  "version": 1,
  "session_id": "${SESSION_ATTACHED_LIVE}",
  "profile": "${PROFILE}",
  "agent": "codex",
  "mode": "strict",
  "status": "running",
  "live_status": "running",
  "ui": "cli",
  "execution_path": "managed-tier1",
  "workspace": "${WORKSPACE_A}",
  "workspace_origin": "${WORKSPACE_A}",
  "worktree_path": "${WORKSPACE_A}",
  "container_name": "workcell-session-live-attached",
  "session_audit_dir": "${TMP_DIR}/session-audit.live-attached",
  "audit_log_path": "${AUDIT_LOG}",
  "started_at": "2026-04-08T10:15:00Z",
  "current_assurance": "managed-mutable",
  "initial_assurance": "managed-mutable",
  "workspace_control_plane": "masked"
}
EOF

cat >"${SESSIONS_DIR}/20260408T110000Z-22222222.json" <<EOF
{
  "version": 1,
  "session_id": "${SESSION_TWO}",
  "profile": "${PROFILE}",
  "agent": "claude",
  "mode": "development",
  "status": "failed",
  "live_status": "stopped",
  "ui": "cli",
  "execution_path": "lower-assurance-development",
  "workspace": "${WORKSPACE_B}",
  "workspace_origin": "${WORKSPACE_A}",
  "worktree_path": "${WORKSPACE_B}/.worktrees/${SESSION_TWO}",
  "container_name": "workcell-session-two",
  "monitor_pid": "4242",
  "session_audit_dir": "${TMP_DIR}/session-audit.4242",
  "audit_log_path": "${AUDIT_LOG}",
  "started_at": "2026-04-08T11:00:00Z",
  "finished_at": "2026-04-08T11:03:00Z",
  "exit_status": "17",
  "initial_assurance": "managed-mutable",
  "final_assurance": "managed-mutable",
  "workspace_control_plane": "masked"
}
EOF

cat >"${SESSIONS_DIR}/${SESSION_DELETE}.json" <<EOF
{
  "version": 1,
  "session_id": "${SESSION_DELETE}",
  "profile": "${PROFILE}",
  "agent": "codex",
  "mode": "strict",
  "status": "exited",
  "live_status": "stopped",
  "ui": "cli",
  "execution_path": "managed-tier1",
  "workspace": "${WORKSPACE_B}",
  "container_name": "workcell-session-delete",
  "audit_log_path": "${AUDIT_LOG}",
  "started_at": "2026-04-08T11:30:00Z",
  "finished_at": "2026-04-08T11:31:00Z",
  "exit_status": "0",
  "initial_assurance": "managed-mutable",
  "final_assurance": "managed-mutable",
  "workspace_control_plane": "masked"
}
EOF

cat >"${AUDIT_LOG}" <<EOF
timestamp=2026-04-08T10:00:00Z event=launch session_id=${SESSION_ONE} record_digest=aaa
timestamp=2026-04-08T11:00:00Z event=launch session_id=${SESSION_TWO} record_digest=bbb
timestamp=2026-04-08T11:03:00Z event=exit session_id=${SESSION_TWO} record_digest=ccc
EOF

list_output="$("${ROOT_DIR}/scripts/workcell" session list --colima-profile "${PROFILE}")"
grep -q '^session_id[[:space:]]status[[:space:]]live_status[[:space:]]control[[:space:]]agent[[:space:]]mode[[:space:]]profile[[:space:]]started_at[[:space:]]assurance[[:space:]]workspace$' <<<"${list_output}"
grep -q $'^'"${SESSION_TWO}"$'\tfailed\tstopped\tdetached\tclaude\tdevelopment\t'"${PROFILE}"$'\t2026-04-08T11:00:00Z\tmanaged-mutable\t'"${WORKSPACE_A}"'$' <<<"${list_output}"
grep -q $'^'"${SESSION_ATTACHED_LIVE}"$'\trunning\trunning\tattached\tcodex\tstrict\t'"${PROFILE}"$'\t2026-04-08T10:15:00Z\tmanaged-mutable\t'"${WORKSPACE_A}"'$' <<<"${list_output}"
grep -q $'^'"${SESSION_ONE}"$'\texited\tstopped\tattached\tcodex\tstrict\t'"${PROFILE}"$'\t2026-04-08T10:00:00Z\tmanaged-mutable\t'"${WORKSPACE_A}"'$' <<<"${list_output}"

list_verbose_output="$("${ROOT_DIR}/scripts/workcell" session list --verbose --colima-profile "${PROFILE}")"
grep -q '^session_id[[:space:]]status[[:space:]]live_status[[:space:]]control[[:space:]]agent[[:space:]]mode[[:space:]]profile[[:space:]]target[[:space:]]target_assurance[[:space:]]workspace_transport[[:space:]]git_branch[[:space:]]worktree[[:space:]]started_at[[:space:]]assurance[[:space:]]workspace$' <<<"${list_verbose_output}"
grep -q $'^'"${SESSION_TWO}"$'\tfailed\tstopped\tdetached\tclaude\tdevelopment\t'"${PROFILE}"$'\tlocal_vm/colima/'"${PROFILE}"$'\tstrict\tisolated-worktree-mount\tnone\t'"${WORKSPACE_B}/.worktrees/${SESSION_TWO}"$'\t2026-04-08T11:00:00Z\tmanaged-mutable\t'"${WORKSPACE_A}"'$' <<<"${list_verbose_output}"

if command -v script >/dev/null 2>&1; then
  tty_list_cmd=("${ROOT_DIR}/scripts/workcell" session list --colima-profile "${PROFILE}")
  # script's own stderr carries only its own errors, because the command runs
  # on the pseudo-terminal. Keep it, so a failure names its cause.
  tty_list_stderr="${TMP_DIR}/tty-session-list.stderr"
  tty_list_status=0
  if script_help="$(script --help 2>&1 || true)" && grep -q -- ' -c, --command ' <<<"${script_help}"; then
    printf -v tty_list_shell_cmd '%q ' "${tty_list_cmd[@]}"
    tty_list_output="$(
      script -q /dev/null -c "${tty_list_shell_cmd% }" 2>"${tty_list_stderr}" | tr -d '\r\004\010'
    )" || tty_list_status=$?
  else
    tty_list_output="$(
      script -q /dev/null "${tty_list_cmd[@]}" 2>"${tty_list_stderr}" | tr -d '\r\004\010'
    )" || tty_list_status=$?
  fi
  if [[ "${tty_list_status}" -ne 0 ]]; then
    echo "TTY session list through script failed with status ${tty_list_status}" >&2
    echo "script stderr:" >&2
    cat "${tty_list_stderr}" >&2
    echo "script output:" >&2
    printf '%s\n' "${tty_list_output}" >&2
    exit 1
  fi
  grep -q 'session_id[[:space:]]status[[:space:]]live_status[[:space:]]control[[:space:]]agent[[:space:]]mode[[:space:]]profile[[:space:]]started_at[[:space:]]assurance[[:space:]]workspace' <<<"${tty_list_output}"
  if printf '%s' "${tty_list_output}" | LC_ALL=C grep -q $'\033\['; then
    echo "session list leaked terminal reset escapes on a host-only TTY path" >&2
    exit 1
  fi
fi

set +e
stop_attached_stderr="$("${ROOT_DIR}/scripts/workcell" session stop --id "${SESSION_ATTACHED_LIVE}" 2>&1 >/dev/null)"
stop_attached_status=$?
set -e
if [[ "${stop_attached_status}" -eq 0 ]]; then
  echo "session stop unexpectedly accepted an attached record" >&2
  exit 1
fi
grep -q "session stop only works for detached sessions started with 'workcell session start': ${SESSION_ATTACHED_LIVE}" <<<"${stop_attached_stderr}"
grep -q "Use 'workcell session list' to check the control column; attached records are not stoppable." <<<"${stop_attached_stderr}"

set +e
delete_stderr="$("${ROOT_DIR}/scripts/workcell" session delete --id "${SESSION_DELETE}" 2>&1 >/dev/null)"
delete_status=$?
set -e
if [[ "${delete_status}" -eq 0 ]]; then
  echo "session delete unexpectedly removed a session when container cleanup was unavailable" >&2
  exit 1
fi
grep -q "session delete could not confirm cleanup of the recorded session container: ${SESSION_DELETE}" <<<"${delete_stderr}"
grep -q "Retry while the profile Docker socket is available, or pass --record-only to remove only the session record." <<<"${delete_stderr}"
list_after_failed_delete="$("${ROOT_DIR}/scripts/workcell" session list --colima-profile "${PROFILE}")"
grep -q "${SESSION_DELETE}" <<<"${list_after_failed_delete}"

cat >"${SESSIONS_DIR}/${SESSION_DELETE_RUNNING}.json" <<EOF
{
  "version": 1,
  "session_id": "${SESSION_DELETE_RUNNING}",
  "profile": "${PROFILE}",
  "agent": "codex",
  "mode": "strict",
  "status": "running",
  "live_status": "running",
  "ui": "cli",
  "execution_path": "managed-tier1",
  "workspace": "${WORKSPACE_B}",
  "container_name": "workcell-session-running",
  "started_at": "2026-04-08T11:35:00Z",
  "initial_assurance": "managed-mutable",
  "current_assurance": "managed-mutable",
  "workspace_control_plane": "masked"
}
EOF
set +e
delete_running_stderr="$("${ROOT_DIR}/scripts/workcell" session delete --id "${SESSION_DELETE_RUNNING}" 2>&1 >/dev/null)"
delete_running_status=$?
set -e
if [[ "${delete_running_status}" -eq 0 ]]; then
  echo "session delete unexpectedly accepted a running session" >&2
  exit 1
fi
grep -q "session delete only works for exited, failed, or otherwise stopped sessions: ${SESSION_DELETE_RUNNING}" <<<"${delete_running_stderr}"
grep -q '^This session is still running\.$' <<<"${delete_running_stderr}"

list_json="$("${ROOT_DIR}/scripts/workcell" session list --json --workspace "${WORKSPACE_A}" --colima-profile "${PROFILE}")"
grep -q "\"session_id\": \"${SESSION_ONE}\"" <<<"${list_json}"
grep -q "\"session_id\": \"${SESSION_TWO}\"" <<<"${list_json}"
grep -q '"target_kind": "local_vm"' <<<"${list_json}"
grep -q '"target_provider": "colima"' <<<"${list_json}"
grep -q '"target_assurance_class": "strict"' <<<"${list_json}"

show_output="$("${ROOT_DIR}/scripts/workcell" session show --id "${SESSION_TWO}")"
grep -q "\"session_id\": \"${SESSION_TWO}\"" <<<"${show_output}"
grep -q '"status": "failed"' <<<"${show_output}"
grep -q '"target_kind": "local_vm"' <<<"${show_output}"
grep -q '"workspace_transport": "isolated-worktree-mount"' <<<"${show_output}"

show_text_output="$("${ROOT_DIR}/scripts/workcell" session show --id "${SESSION_TWO}" --text)"
grep -q '^target_summary=local_vm/colima/'"${PROFILE}"'$' <<<"${show_text_output}"
grep -q '^workspace_transport=isolated-worktree-mount$' <<<"${show_text_output}"
grep -q '^display_workspace='"${WORKSPACE_A}"'$' <<<"${show_text_output}"
grep -q '^display_worktree='"${WORKSPACE_B}/.worktrees/${SESSION_TWO}"'$' <<<"${show_text_output}"
grep -q '^display_git_branch=none$' <<<"${show_text_output}"
grep -q '^worktree_path='"${WORKSPACE_B}/.worktrees/${SESSION_TWO}"'$' <<<"${show_text_output}"
show_text_with_git="$("${ROOT_DIR}/scripts/workcell" session show --id "${SESSION_ONE}" --text)"
grep -q '^display_git_branch='"${GIT_BRANCH}"'$' <<<"${show_text_with_git}"
grep -q '^git_branch='"${GIT_BRANCH}"'$' <<<"${show_text_with_git}"

diff_stdout="$("${ROOT_DIR}/scripts/workcell" session diff --id "${SESSION_ONE}" --output "${DIFF_PATH}")"
grep -q "^session_diff=${DIFF_PATH}$" <<<"${diff_stdout}"
grep -q "^session_id=${SESSION_ONE}$" "${DIFF_PATH}"
grep -q "^git_branch=${GIT_BRANCH}$" "${DIFF_PATH}"
grep -q '^ M tracked.txt$' "${DIFF_PATH}"
grep -Fq '?? new.txt' "${DIFF_PATH}"
grep -q '^-base$' "${DIFF_PATH}"
grep -q '^+updated$' "${DIFF_PATH}"
test ! -e "${TEXTCONV_MARKER}"
test ! -e "${FILTER_MARKER}"

cat >"${SESSIONS_DIR}/20260408T120000Z-33333333.json" <<EOF
{
  "version": 1,
  "session_id": "${SESSION_DIRTY}",
  "profile": "${PROFILE}",
  "agent": "codex",
  "mode": "strict",
  "status": "exited",
  "ui": "cli",
  "execution_path": "managed-tier1",
  "workspace": "${WORKSPACE_A}",
  "git_branch": "${GIT_BRANCH}",
  "git_head": "${GIT_BASE}",
  "audit_log_path": "${AUDIT_LOG}",
  "started_at": "2026-04-08T12:00:00Z",
  "finished_at": "2026-04-08T12:05:00Z",
  "exit_status": "0",
  "initial_assurance": "managed-mutable",
  "final_assurance": "managed-mutable",
  "workspace_control_plane": "masked"
}
EOF

printf 'top-secret\n' >"${TAMPERED_LOG_TARGET}"
ln -s "${TAMPERED_LOG_TARGET}" "${TAMPERED_DEBUG_LINK}"
cat >"${SESSIONS_DIR}/20260408T140000Z-55555555.json" <<EOF
{
  "version": 1,
  "session_id": "${SESSION_TAMPERED}",
  "profile": "${PROFILE}",
  "agent": "codex",
  "mode": "development",
  "status": "exited",
  "ui": "cli",
  "execution_path": "managed-tier1",
  "workspace": "${WORKSPACE_A}",
  "debug_log_path": "${TAMPERED_DEBUG_LINK}",
  "started_at": "2026-04-08T14:00:00Z",
  "finished_at": "2026-04-08T14:01:00Z",
  "exit_status": "0",
  "initial_assurance": "managed-mutable",
  "final_assurance": "managed-mutable",
  "workspace_control_plane": "masked"
}
EOF

dirty_diff_output="$(
  "${ROOT_DIR}/scripts/workcell" session diff --id "${SESSION_DIRTY}" 2>&1 >/dev/null || true
)"
grep -q 'session diff requires a clean git launch baseline' <<<"${dirty_diff_output}"

export_stdout="$("${ROOT_DIR}/scripts/workcell" session export --id "${SESSION_TWO}" --output "${EXPORT_PATH}")"
grep -q "^session_export=${EXPORT_PATH}$" <<<"${export_stdout}"
grep -q "\"session_id\": \"${SESSION_TWO}\"" "${EXPORT_PATH}"
grep -q '"audit_records": \[' "${EXPORT_PATH}"
grep -q 'record_digest=ccc' "${EXPORT_PATH}"

# Workflow evidence for the advertised `--format ocsf` export: one compact OCSF
# Application Lifecycle event (class_uid 6002) per JSONL line, not the JSON bundle.
ocsf_export_stdout="$("${ROOT_DIR}/scripts/workcell" session export --id "${SESSION_TWO}" --format ocsf --output "${OCSF_EXPORT_PATH}")"
grep -q "^session_export=${OCSF_EXPORT_PATH}$" <<<"${ocsf_export_stdout}"
grep -q '"class_uid":6002' "${OCSF_EXPORT_PATH}"
grep -q '"category_uid":6' "${OCSF_EXPORT_PATH}"
grep -q "\"uid\":\"${SESSION_TWO}\"" "${OCSF_EXPORT_PATH}"
# JSONL, never the indented default bundle (whose object opens a bare-brace line).
if grep -qx '{' "${OCSF_EXPORT_PATH}"; then
  echo "ocsf export emitted indented JSON, not JSONL" >&2
  exit 1
fi

# session snapshot: a terminal detached session is captured without docker into
# the host-owned store. The workspace index and filter drivers stay untouched.
# The snapshot sessions use their own profile so the audit chain holds only real
# records. The shared scenario log has hand-written records that the re-sign
# step correctly refuses.
SNAPSHOT_PROFILE="wcl-snapshot-scenario-$$"
SNAPSHOT_TARGET_STATE_DIR="${WORKCELL_STATE_ROOT}/targets/local_vm/colima/${SNAPSHOT_PROFILE}"
SNAPSHOT_SESSIONS_DIR="${SNAPSHOT_TARGET_STATE_DIR}/sessions"
SNAPSHOT_AUDIT_LOG="${SNAPSHOT_TARGET_STATE_DIR}/workcell.audit.log"
mkdir -p "${SNAPSHOT_SESSIONS_DIR}"
snapshot_record() {
  local session_id="$1"
  local workspace="$2"
  local git_head="$3"

  cat >"${SNAPSHOT_SESSIONS_DIR}/${session_id}.json" <<EOF_JSON
{
  "version": 1,
  "session_id": "${session_id}",
  "profile": "${SNAPSHOT_PROFILE}",
  "agent": "codex",
  "mode": "strict",
  "status": "exited",
  "live_status": "stopped",
  "workspace": "${workspace}",
  "container_name": "workcell-${session_id}",
  "monitor_pid": "999999",
  "session_audit_dir": "${TMP_DIR}/${session_id}.audit",
  "git_head": "${git_head}",
  "audit_log_path": "${SNAPSHOT_AUDIT_LOG}",
  "started_at": "2026-04-08T15:00:00Z",
  "finished_at": "2026-04-08T15:05:00Z",
  "exit_status": "0",
  "initial_assurance": "managed-mutable",
  "final_assurance": "managed-mutable",
  "workspace_control_plane": "masked"
}
EOF_JSON
}
# The host cache parent of the launcher. It runs under env -i, so its cache
# root ignores XDG_CACHE_HOME.
HOST_CACHE_PARENT="${REAL_HOME}/.cache"
[[ "$(uname -s)" != Darwin ]] || HOST_CACHE_PARENT="${REAL_HOME}/Library/Caches"
snapshot_store_for() {
  printf '%s/colima/workcell-snapshots/%s.git\n' "${HOST_CACHE_PARENT}" "$(printf '%s' "$1" | shasum -a 256 | cut -d' ' -f1)"
}
SNAPSHOT_STORE_A="$(snapshot_store_for "${WORKSPACE_A}")"
SNAPSHOT_INDEX_BEFORE="${TMP_DIR}/snapshot-index.before"
cp "${WORKSPACE_A}/.git/index" "${SNAPSHOT_INDEX_BEFORE}"
snapshot_record "${SESSION_SNAPSHOT}" "${WORKSPACE_A}" "${GIT_BASE}"
snapshot_output="$("${ROOT_DIR}/scripts/workcell" session snapshot --id "${SESSION_SNAPSHOT}")"
snapshot_id="$(sed -n 's/^snapshot_id=//p' <<<"${snapshot_output}")"
snapshot_tree="$(sed -n 's/^tree=//p' <<<"${snapshot_output}")"
snapshot_commit="$(sed -n 's/^commit=//p' <<<"${snapshot_output}")"
[[ -n "${snapshot_id}" && -n "${snapshot_tree}" && -n "${snapshot_commit}" ]]
cmp -s "${SNAPSHOT_INDEX_BEFORE}" "${WORKSPACE_A}/.git/index"
test ! -e "${FILTER_MARKER}"
[[ "$(git --git-dir="${SNAPSHOT_STORE_A}" rev-parse "refs/workcell/snapshots/${SESSION_SNAPSHOT}/${snapshot_id}")" == "${snapshot_commit}" ]]
[[ "$(git --git-dir="${SNAPSHOT_STORE_A}" rev-parse "${snapshot_commit}^")" == "${GIT_BASE}" ]]
[[ "$(git --git-dir="${SNAPSHOT_STORE_A}" show "${snapshot_tree}:tracked.txt")" == "updated" ]]
[[ "$(git --git-dir="${SNAPSHOT_STORE_A}" show "${snapshot_tree}:new.txt")" == "new file" ]]
git --git-dir="${SNAPSHOT_STORE_A}" fsck --strict --no-dangling >/dev/null
[[ "$("${ROOT_DIR}/scripts/workcell" session verify --id "${SESSION_SNAPSHOT}" | sed -n 's/^session_verify=//p')" == "verified" ]]
# The audit log writes each value shell-quoted, so a workspace path with a
# space or a $ (as under a hostile TMPDIR) appears escaped.
quoted_workspace_a="$(printf '%q' "${WORKSPACE_A}")"
grep -qF "event=session_snapshot session_id=${SESSION_SNAPSHOT} source=host-cli snapshot_id=${snapshot_id} tree=${snapshot_tree} commit=${snapshot_commit} snapshot_workspace=${quoted_workspace_a} snapshot_head=${GIT_BASE}" "${SNAPSHOT_AUDIT_LOG}"

# Negative control: a forged workspace object fails the store fetch, so no
# snapshot ref and no audit record land.
SNAPSHOT_POISON_WS="${TMP_DIR}/snapshot-poison"
git init -q "${SNAPSHOT_POISON_WS}"
printf 'genuine\n' >"${SNAPSHOT_POISON_WS}/kept.txt"
git -C "${SNAPSHOT_POISON_WS}" add kept.txt
git -C "${SNAPSHOT_POISON_WS}" -c user.name='Workcell Test' -c user.email='workcell@example.com' commit -qm initial
genuine_oid="$(git -C "${SNAPSHOT_POISON_WS}" rev-parse HEAD:kept.txt)"
forged_oid="$(printf 'forged\n' | git -C "${SNAPSHOT_POISON_WS}" hash-object -w --stdin)"
chmod u+w "${SNAPSHOT_POISON_WS}/.git/objects/${genuine_oid:0:2}/${genuine_oid:2}"
cp "${SNAPSHOT_POISON_WS}/.git/objects/${forged_oid:0:2}/${forged_oid:2}" \
  "${SNAPSHOT_POISON_WS}/.git/objects/${genuine_oid:0:2}/${genuine_oid:2}"
snapshot_record "${SESSION_SNAPSHOT_POISON}" "${SNAPSHOT_POISON_WS}" "$(git -C "${SNAPSHOT_POISON_WS}" rev-parse HEAD)"
SNAPSHOT_STORE_POISON="$(snapshot_store_for "${SNAPSHOT_POISON_WS}")"
if "${ROOT_DIR}/scripts/workcell" session snapshot --id "${SESSION_SNAPSHOT_POISON}" >/dev/null 2>"${TMP_DIR}/snapshot-poison.err"; then
  echo "session snapshot accepted a forged workspace object" >&2
  exit 1
fi
grep -q "session snapshot failed: ${SESSION_SNAPSHOT_POISON}" "${TMP_DIR}/snapshot-poison.err"
if [[ -n "$(git --git-dir="${SNAPSHOT_STORE_POISON}" for-each-ref 2>/dev/null)" ]]; then
  echo "session snapshot stored a ref for a forged workspace object" >&2
  exit 1
fi
if grep -q "event=session_snapshot session_id=${SESSION_SNAPSHOT_POISON}" "${SNAPSHOT_AUDIT_LOG}"; then
  echo "session snapshot audited a failed capture" >&2
  exit 1
fi

# Negative control: a record made before the store rule existed can name a
# workspace that contains the store. The snapshot command refuses it before it
# touches docker or the store.
SESSION_SNAPSHOT_OVERLAP="20260408T150700Z-66888888-$$"
snapshot_record "${SESSION_SNAPSHOT_OVERLAP}" "${HOST_CACHE_PARENT}" "${GIT_BASE}"
if "${ROOT_DIR}/scripts/workcell" session snapshot --id "${SESSION_SNAPSHOT_OVERLAP}" >/dev/null 2>"${TMP_DIR}/snapshot-overlap.err"; then
  echo "session snapshot accepted a workspace that contains the store" >&2
  exit 1
fi
grep -q 'Refusing workspace mount that overlaps the host-owned snapshot store' "${TMP_DIR}/snapshot-overlap.err"
if grep -q "event=session_snapshot session_id=${SESSION_SNAPSHOT_OVERLAP}" "${SNAPSHOT_AUDIT_LOG}"; then
  echo "session snapshot audited a refused workspace" >&2
  exit 1
fi

# A terminal snapshot that cannot re-sign the audit chain must fail, or it would
# hide a session that `session verify` now rejects. A corrupt record forces it.
SESSION_SNAPSHOT_BAD_CHAIN="20260408T150800Z-66999999-$$"
printf 'corrupt\n' >>"${SNAPSHOT_AUDIT_LOG}"
snapshot_record "${SESSION_SNAPSHOT_BAD_CHAIN}" "${WORKSPACE_A}" "${GIT_BASE}"
if "${ROOT_DIR}/scripts/workcell" session snapshot --id "${SESSION_SNAPSHOT_BAD_CHAIN}" >/dev/null 2>"${TMP_DIR}/snapshot-bad-chain.err"; then
  echo "session snapshot succeeded without a re-signed audit chain" >&2
  exit 1
fi

tampered_session_logs_output="$(
  "${ROOT_DIR}/scripts/workcell" session logs --id "${SESSION_TAMPERED}" --kind debug 2>&1 >/dev/null || true
)"
grep -q "Workcell blocked host output path after launch: ${TAMPERED_DEBUG_LINK}" <<<"${tampered_session_logs_output}"
if grep -q 'top-secret' <<<"${tampered_session_logs_output}"; then
  echo "session logs followed a tampered debug-log symlink" >&2
  exit 1
fi
printf '%s\n' "${TAMPERED_DEBUG_LINK}" >"${REAL_HOME}/.colima/${PROFILE}/workcell.latest-debug-log"
tampered_profile_logs_output="$(
  "${ROOT_DIR}/scripts/workcell" --logs debug --colima-profile "${PROFILE}" 2>&1 >/dev/null || true
)"
grep -q "Workcell blocked host output path after launch: ${TAMPERED_DEBUG_LINK}" <<<"${tampered_profile_logs_output}"
if grep -q 'top-secret' <<<"${tampered_profile_logs_output}"; then
  echo "profile debug log retrieval followed a tampered symlink" >&2
  exit 1
fi
printf '%s\n' "${AUDIT_LOG}" >"${SYMLINKED_POINTER_TARGET}"
rm -f "${REAL_HOME}/.colima/${PROFILE}/workcell.latest-transcript-log"
ln -s "${SYMLINKED_POINTER_TARGET}" "${REAL_HOME}/.colima/${PROFILE}/workcell.latest-transcript-log"
symlinked_pointer_output="$(
  "${ROOT_DIR}/scripts/workcell" --logs transcript --colima-profile "${PROFILE}" 2>&1 >/dev/null || true
)"
grep -q "Workcell blocked latest transcript pointer path after launch: ${REAL_HOME}/.colima/${PROFILE}/workcell.latest-transcript-log" <<<"${symlinked_pointer_output}"

mkdir -p "${DETACHED_START_WORKSPACE}"
git -C "${DETACHED_START_WORKSPACE}" init >/dev/null
printf 'seed\n' >"${DETACHED_START_WORKSPACE}/README.md"
git -C "${DETACHED_START_WORKSPACE}" add README.md
git -C "${DETACHED_START_WORKSPACE}" -c user.name='Workcell Test' -c user.email='workcell@example.com' commit -m 'initial' >/dev/null
detached_support_doctor_output="$(
  "${ROOT_DIR}/scripts/workcell" \
    --agent codex \
    --mode development \
    --workspace "${DETACHED_START_WORKSPACE}" \
    --no-default-injection-policy \
    --doctor
)"
detached_launch_blocked=0
if grep -q '^support_matrix_launch=blocked$' <<<"${detached_support_doctor_output}"; then
  detached_launch_blocked=1
fi

run_detached_start_dry_run() {
  local workspace_mode="$1"
  local workspace_path="$2"
  shift 2

  WORKCELL_SESSION_WORKSPACE_MODE="${workspace_mode}" \
    workcell_with_ack_today_utc "${ROOT_DIR}/scripts/workcell" \
    session start \
    --agent codex \
    --mode development \
    --workspace "${workspace_path}" \
    --no-default-injection-policy \
    --allow-arbitrary-command \
    "--ack-arbitrary-command=@ACK_TODAY_UTC@" \
    "$@" \
    --dry-run \
    -- /bin/true
}

if [[ "${detached_launch_blocked}" -eq 1 ]]; then
  set +e
  detached_start_blocked_output="$(run_detached_start_dry_run direct "${DETACHED_START_WORKSPACE}" 2>&1 >/dev/null)"
  detached_start_blocked_status=$?
  set -e
  test "${detached_start_blocked_status}" -eq 2
  grep -q 'Workcell launch is not supported' <<<"${detached_start_blocked_output}"
  grep -q 'Supported launch hosts today remain Apple Silicon macOS' <<<"${detached_start_blocked_output}"
else
  detached_start_default_output="$(run_detached_start_dry_run direct "${DETACHED_START_WORKSPACE}")"
  grep -Fq -- "docker run -d -i -t" <<<"${detached_start_default_output}"
  if grep -Fq -- "docker run --init -d -i -t" <<<"${detached_start_default_output}"; then
    echo "Detached session start kept Docker's init ahead of the managed session supervisor" >&2
    exit 1
  fi
  dry_run_has_flag_value "${detached_start_default_output}" -v "${DETACHED_START_WORKSPACE}/.git/workcell-sessions/" "/repo:/workspace"
  grep -Fq -- "-e WORKCELL_DETACHED_STDIN_PATH=/state/tmp/workcell/session-stdin" <<<"${detached_start_default_output}"
  if dry_run_has_args "${detached_start_default_output}" -v "${DETACHED_START_WORKSPACE}:/workspace"; then
    echo "Detached session start honored an inherited workspace-mode env override" >&2
    exit 1
  fi
  if grep -Fq -- "--entrypoint /bin/true" <<<"${detached_start_default_output}"; then
    echo "Detached session start should keep arbitrary-command sessions on the managed entrypoint" >&2
    exit 1
  fi
  grep -Fq -- "workcell:local /bin/true" <<<"${detached_start_default_output}"
  if grep -Eq -- "-e WORKCELL_DETACHED_STDIN_PATH=/run/workcell/session-stdin" <<<"${detached_start_default_output}"; then
    echo "Detached session start kept the detached stdin FIFO under a path that blocks host command injection" >&2
    exit 1
  fi
fi
custom_state_home="${TMP_DIR}/detached-state-home"
if [[ "${detached_launch_blocked}" -eq 0 ]]; then
  detached_start_direct_output="$(run_detached_start_dry_run isolated "${DETACHED_START_WORKSPACE}" --session-workspace direct)"
  dry_run_has_args "${detached_start_direct_output}" -v "${DETACHED_START_WORKSPACE}:/workspace"

  NONGIT_DETACHED_WORKSPACE="${TMP_DIR}/detached-start-nongit"
  mkdir -p "${NONGIT_DETACHED_WORKSPACE}"
  set +e
  nongit_isolated_output="$(run_detached_start_dry_run isolated "${NONGIT_DETACHED_WORKSPACE}" --session-workspace isolated 2>&1 >/dev/null)"
  nongit_isolated_status=$?
  set -e
  test "${nongit_isolated_status}" -eq 2
  grep -Fq -- "Workspace is not a git worktree: ${NONGIT_DETACHED_WORKSPACE}" <<<"${nongit_isolated_output}"
  grep -q 'Detached session start with --session-workspace isolated requires a git workspace\.' <<<"${nongit_isolated_output}"
  grep -q 'Next step: rerun with --session-workspace direct if you want to use the current workspace in place\.' <<<"${nongit_isolated_output}"

  printf 'dirty\n' >>"${DETACHED_START_WORKSPACE}/README.md"
  set +e
  dirty_isolated_output="$(run_detached_start_dry_run isolated "${DETACHED_START_WORKSPACE}" --session-workspace isolated 2>&1 >/dev/null)"
  dirty_isolated_status=$?
  set -e
  test "${dirty_isolated_status}" -eq 2
  grep -Fq -- "session start requires a clean source workspace for isolated session cloning: ${DETACHED_START_WORKSPACE}" <<<"${dirty_isolated_output}"
  grep -q 'Next step: commit or stash the workspace changes, or rerun with --session-workspace direct to use the current workspace in place\.' <<<"${dirty_isolated_output}"

  LINKED_WORKTREE_ROOT="${TMP_DIR}/detached-linked-worktree"
  LINKED_WORKTREE_MAIN="${LINKED_WORKTREE_ROOT}/main"
  LINKED_WORKTREE_PATH="${LINKED_WORKTREE_ROOT}/linked"
  mkdir -p "${LINKED_WORKTREE_ROOT}"
  git init -q "${LINKED_WORKTREE_MAIN}"
  git -C "${LINKED_WORKTREE_MAIN}" config user.name "Workcell Test"
  git -C "${LINKED_WORKTREE_MAIN}" config user.email "workcell@example.com"
  printf 'tracked\n' >"${LINKED_WORKTREE_MAIN}/tracked.txt"
  git -C "${LINKED_WORKTREE_MAIN}" add tracked.txt
  git -C "${LINKED_WORKTREE_MAIN}" commit -q -m init
  git -C "${LINKED_WORKTREE_MAIN}" worktree add -q -b linked "${LINKED_WORKTREE_PATH}"
  set +e
  linked_isolated_output="$(run_detached_start_dry_run isolated "${LINKED_WORKTREE_PATH}" --session-workspace isolated 2>&1 >/dev/null)"
  linked_isolated_status=$?
  set -e
  test "${linked_isolated_status}" -eq 2
  grep -Fq -- "Refusing git workspace with admin state outside the mounted workspace: ${LINKED_WORKTREE_PATH}" <<<"${linked_isolated_output}"
  grep -q 'This workspace is a linked worktree: its .git file points to a .git directory outside the mounted path\.' <<<"${linked_isolated_output}"
  grep -q 'To use this workspace on the safe path, create a standard clone at the same location instead\.' <<<"${linked_isolated_output}"
  grep -q 'Alternatively, pass --mode breakglass --ack-breakglass=YYYY-MM-DD to proceed with a linked worktree\.' <<<"${linked_isolated_output}"
fi

sed '/^if \[\[ \$# -gt 0 \]\]; then$/,$d' "${ROOT_DIR}/scripts/workcell" >"${WORKCELL_FUNCTIONS_COPY}"
# The copy is not scripts/workcell, so its entry guard would refuse it: give
# it the tree root that this script already uses instead.
sed -i.bak "s|^workcell_entry_root=.*|workcell_entry_root=\"${ROOT_DIR}\"|" "${WORKCELL_FUNCTIONS_COPY}"
rm -f "${WORKCELL_FUNCTIONS_COPY}.bak"
MONITOR_WAIT_FUNCTIONS_COPY="${TMP_DIR}/monitor-finalization-wait-functions"
{
  sed -n '/^detached_session_monitor_command_matches() {$/,/^}$/p' "${ROOT_DIR}/scripts/verify-invariants-live.sh"
  sed -n '/^wait_for_detached_session_monitor_exit() {$/,/^}$/p' "${ROOT_DIR}/scripts/verify-invariants-live.sh"
} >"${MONITOR_WAIT_FUNCTIONS_COPY}"
monitor_finalization_wait_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    ROOT_DIR="$2"
    state_file="$3/session-monitor.env"

    /bin/bash -c "sleep 0.05; :" "${ROOT_DIR}/scripts/workcell" session monitor --state-file "${state_file}" &
    transient_pid="$!"
    wait_for_detached_session_monitor_exit "${transient_pid}" "${state_file}" 20 0.01
    wait "${transient_pid}"
    printf "transient=accepted\n"

    /bin/bash -c "sleep 0.2; :" "${ROOT_DIR}/scripts/workcell" session monitor --state-file "${state_file}" &
    persistent_pid="$!"
    if wait_for_detached_session_monitor_exit "${persistent_pid}" "${state_file}" 2 0.01; then
      wait "${persistent_pid}"
      echo "Persistent detached monitor unexpectedly passed the bounded wait" >&2
      exit 1
    fi
    wait "${persistent_pid}"
    printf "persistent=rejected\n"

    /bin/sleep 0.05 &
    reused_pid="$!"
    wait_for_detached_session_monitor_exit "${reused_pid}" "${state_file}" 1 0.01
    wait "${reused_pid}"
    printf "reused=accepted\n"
  ' _ "${MONITOR_WAIT_FUNCTIONS_COPY}" "${ROOT_DIR}" "${TMP_DIR}"
)"
grep -q '^transient=accepted$' <<<"${monitor_finalization_wait_output}"
grep -q '^persistent=rejected$' <<<"${monitor_finalization_wait_output}"
grep -q '^reused=accepted$' <<<"${monitor_finalization_wait_output}"
awk '
  index($0, "if ! wait_for_detached_session_monitor_exit") { wait_line = NR }
  index($0, "test ! -e \"${DETACHED_SESSION_AUDIT_DIR}\"") { audit_line = NR }
  index($0, "test ! -e \"${DETACHED_SESSION_MONITOR_STATE_FILE}\"") { state_line = NR }
  END { exit !(wait_line && wait_line < audit_line && audit_line < state_line) }
' "${ROOT_DIR}/scripts/verify-invariants-live.sh"
state_path_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    COLIMA_PROFILE="$2"
    printf "target_state_dir=%s\n" "$(profile_target_state_dir "${COLIMA_PROFILE}")"
    printf "sessions_dir=%s\n" "$(profile_sessions_dir_path "${COLIMA_PROFILE}")"
    printf "audit_log=%s\n" "$(profile_audit_log_path "${COLIMA_PROFILE}")"
    printf "lock_dir=%s\n" "$(profile_lock_dir_path "${COLIMA_PROFILE}")"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${PROFILE}"
)"
grep -q '^target_state_dir='"${TARGET_STATE_DIR}"'$' <<<"${state_path_output}"
grep -q '^sessions_dir='"${TARGET_STATE_DIR}/sessions"'$' <<<"${state_path_output}"
grep -q '^audit_log='"${TARGET_STATE_DIR}/workcell.audit.log"'$' <<<"${state_path_output}"
grep -q '^lock_dir='"${WORKCELL_STATE_ROOT}/locks/local_vm/colima/${PROFILE}.lock"'$' <<<"${state_path_output}"

# C3 container-level non-interference proof (CI-automatable, no Colima).
# The 1.0 parallel-session isolation model is CONTAINER-LEVEL: two isolated
# sessions on the SAME source repo run as distinct containers in one shared
# Colima VM. The container-level identity boundary is derived DETERMINISTICALLY
# from the session id: the isolated clone path and the git branch. This exercises
# the REAL derivation functions (isolated_session_workspace_path and
# create_isolated_session_workspace) for two distinct session ids against ONE
# source repo and asserts that same-repo siblings never collide at the
# clone/branch level, and that a write in one clone is invisible in the other.
# The LIVE two-container concurrent launch + runtime cross-container
# non-interference needs Apple Silicon + Colima and is recorded as
# local-operator-certification in docs/safe-path-expectations.md.
NONINTERFERENCE_SOURCE="${TMP_DIR}/noninterference-source"
mkdir -p "${NONINTERFERENCE_SOURCE}"
git -C "${NONINTERFERENCE_SOURCE}" init -q
git -C "${NONINTERFERENCE_SOURCE}" config user.name "Workcell Test"
git -C "${NONINTERFERENCE_SOURCE}" config user.email "workcell@example.com"
printf 'seed\n' >"${NONINTERFERENCE_SOURCE}/README.md"
git -C "${NONINTERFERENCE_SOURCE}" add README.md
git -C "${NONINTERFERENCE_SOURCE}" commit -q -m 'initial'
NONINTERFERENCE_SESSION_A="20260408T150000Z-aaaa1111-$$"
NONINTERFERENCE_SESSION_B="20260408T150000Z-bbbb2222-$$"
noninterference_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    HOST_GIT_BIN="$(resolve_host_tool git /usr/bin/git /opt/homebrew/bin/git /usr/local/bin/git)"
    SOURCE_WORKSPACE="$2"
    SESSION_A="$3"
    SESSION_B="$4"
    # Deterministic path derivation: distinct session ids on the same source
    # repo must resolve to distinct isolated clone paths.
    path_a="$(isolated_session_workspace_path "${SOURCE_WORKSPACE}" "${SESSION_A}")"
    path_b="$(isolated_session_workspace_path "${SOURCE_WORKSPACE}" "${SESSION_B}")"
    printf "path_a=%s\n" "${path_a}"
    printf "path_b=%s\n" "${path_b}"
    # Real isolated clones (git only, no Colima): each materializes its own
    # working tree on its own branch workcell/session-<id>.
    clone_a="$(create_isolated_session_workspace "${SOURCE_WORKSPACE}" "${SESSION_A}")"
    clone_b="$(create_isolated_session_workspace "${SOURCE_WORKSPACE}" "${SESSION_B}")"
    printf "clone_a=%s\n" "${clone_a}"
    printf "clone_b=%s\n" "${clone_b}"
    printf "branch_a=%s\n" "$(run_workspace_safe_git_command_in_dir "${clone_a}" branch --show-current)"
    printf "branch_b=%s\n" "$(run_workspace_safe_git_command_in_dir "${clone_b}" branch --show-current)"
    # Runtime non-interference at the clone level: a write in clone A must not
    # appear in clone B (distinct working trees, no shared mutable state).
    printf "clone-a-only\n" >"${clone_a}/noninterference-marker.txt"
    if [[ -e "${clone_b}/noninterference-marker.txt" ]]; then
      printf "cross_clone_visible=1\n"
    else
      printf "cross_clone_visible=0\n"
    fi
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${NONINTERFERENCE_SOURCE}" "${NONINTERFERENCE_SESSION_A}" "${NONINTERFERENCE_SESSION_B}"
)"
noninterference_path_a="$(sed -n 's/^path_a=//p' <<<"${noninterference_output}")"
noninterference_path_b="$(sed -n 's/^path_b=//p' <<<"${noninterference_output}")"
noninterference_branch_a="$(sed -n 's/^branch_a=//p' <<<"${noninterference_output}")"
noninterference_branch_b="$(sed -n 's/^branch_b=//p' <<<"${noninterference_output}")"
grep -q "^path_a=${NONINTERFERENCE_SOURCE}/.git/workcell-sessions/${NONINTERFERENCE_SESSION_A}/repo$" <<<"${noninterference_output}"
grep -q "^path_b=${NONINTERFERENCE_SOURCE}/.git/workcell-sessions/${NONINTERFERENCE_SESSION_B}/repo$" <<<"${noninterference_output}"
if [[ "${noninterference_path_a}" == "${noninterference_path_b}" ]]; then
  echo "isolated clone paths collided for distinct same-repo sessions" >&2
  exit 1
fi
grep -q "^clone_a=${NONINTERFERENCE_SOURCE}/.git/workcell-sessions/${NONINTERFERENCE_SESSION_A}/repo$" <<<"${noninterference_output}"
grep -q "^clone_b=${NONINTERFERENCE_SOURCE}/.git/workcell-sessions/${NONINTERFERENCE_SESSION_B}/repo$" <<<"${noninterference_output}"
grep -q "^branch_a=workcell/session-${NONINTERFERENCE_SESSION_A}$" <<<"${noninterference_output}"
grep -q "^branch_b=workcell/session-${NONINTERFERENCE_SESSION_B}$" <<<"${noninterference_output}"
if [[ "${noninterference_branch_a}" == "${noninterference_branch_b}" ]]; then
  echo "isolated session branches collided for distinct same-repo sessions" >&2
  exit 1
fi
grep -q '^cross_clone_visible=0$' <<<"${noninterference_output}"

if [[ "${detached_launch_blocked}" -eq 0 ]]; then
  detached_start_custom_state_output="$(
    XDG_STATE_HOME="${custom_state_home}" \
      workcell_with_ack_today_utc /bin/bash "${ROOT_DIR}/scripts/workcell" \
      session start \
      --session-workspace direct \
      --agent codex \
      --mode development \
      --workspace "${DETACHED_START_WORKSPACE}" \
      --no-default-injection-policy \
      --allow-arbitrary-command \
      "--ack-arbitrary-command=@ACK_TODAY_UTC@" \
      --dry-run \
      -- /bin/true 2>&1
  )"
  grep -Fq -- "audit_log=${custom_state_home}/workcell/targets/local_vm/colima/" <<<"${detached_start_custom_state_output}"
fi

mkdir -p "${LEGACY_SESSIONS_DIR}"
printf '{}' >"${LEGACY_SESSIONS_DIR}/${SESSION_ONE}.json"
legacy_record_path_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    COLIMA_PROFILE="$2"
    SESSION_ID="$3"
    printf "record_path=%s\n" "$(session_record_path_for "${COLIMA_PROFILE}" "${SESSION_ID}")"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${PROFILE}" "${SESSION_ONE}"
)"
grep -q '^record_path='"${LEGACY_SESSIONS_DIR}/${SESSION_ONE}.json"'$' <<<"${legacy_record_path_output}"
rm -f "${LEGACY_SESSIONS_DIR}/${SESSION_ONE}.json"

rm -f "${LEGACY_STATE_DIR}/workcell.latest-transcript-log"
printf '%s\n' "${DETACHED_TRANSCRIPT_LOG}" >"${LEGACY_STATE_DIR}/workcell.latest-transcript-log"
legacy_pointer_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    COLIMA_PROFILE="$2"
    printf "pointer=%s\n" "$(read_latest_log_pointer "${COLIMA_PROFILE}" transcript)"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${PROFILE}"
)"
grep -q '^pointer='"${DETACHED_TRANSCRIPT_LOG}"'$' <<<"${legacy_pointer_output}"
rm -f "${LEGACY_STATE_DIR}/workcell.latest-transcript-log"

legacy_audit_migration_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    FIXTURE_ROOT="$2"
    COLIMA_STATE_ROOT="${FIXTURE_ROOT}/colima"
    WORKCELL_STATE_ROOT="${FIXTURE_ROOT}/workcell"
    WORKCELL_TARGET_STATE_ROOT="${WORKCELL_STATE_ROOT}/targets"
    PROFILE_NAME="audit-migration-fixture"
    LEGACY_LOG="$(legacy_profile_audit_log_path "${PROFILE_NAME}")"
    TARGET_LOG="$(profile_audit_log_path "${PROFILE_NAME}")"
    mkdir -p "$(dirname "${LEGACY_LOG}")"
    printf "legacy-audit-line\n" >"${LEGACY_LOG}"
    stash_profile_audit_log "${PROFILE_NAME}"
    rm -f "${LEGACY_LOG}"
    restore_profile_audit_log "${PROFILE_NAME}"
    printf "target_log=%s\n" "${TARGET_LOG}"
    cat "${TARGET_LOG}"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${TMP_DIR}/audit-migration-fixture"
)"
grep -q '^target_log='"${TMP_DIR}/audit-migration-fixture/workcell/targets/local_vm/colima/audit-migration-fixture/workcell.audit.log"'$' <<<"${legacy_audit_migration_output}"
grep -q '^legacy-audit-line$' <<<"${legacy_audit_migration_output}"

merged_audit_migration_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    FIXTURE_ROOT="$2"
    COLIMA_STATE_ROOT="${FIXTURE_ROOT}/colima"
    WORKCELL_STATE_ROOT="${FIXTURE_ROOT}/workcell"
    WORKCELL_TARGET_STATE_ROOT="${WORKCELL_STATE_ROOT}/targets"
    PROFILE_NAME="merged-audit-migration-fixture"
    LEGACY_LOG="$(legacy_profile_audit_log_path "${PROFILE_NAME}")"
    TARGET_LOG="$(profile_audit_log_path "${PROFILE_NAME}")"
    mkdir -p "$(dirname "${LEGACY_LOG}")" "$(dirname "${TARGET_LOG}")"
    printf "legacy-audit-line\n" >"${LEGACY_LOG}"
    printf "target-audit-line\n" >"${TARGET_LOG}"
    stash_profile_audit_log "${PROFILE_NAME}"
    restore_profile_audit_log "${PROFILE_NAME}"
    printf "target_log=%s\n" "${TARGET_LOG}"
    cat "${TARGET_LOG}"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${TMP_DIR}/merged-audit-migration-fixture"
)"
grep -q '^target_log='"${TMP_DIR}/merged-audit-migration-fixture/workcell/targets/local_vm/colima/merged-audit-migration-fixture/workcell.audit.log"'$' <<<"${merged_audit_migration_output}"
grep -q '^legacy-audit-line$' <<<"${merged_audit_migration_output}"
grep -q '^target-audit-line$' <<<"${merged_audit_migration_output}"
[[ "$(grep -c '^target-audit-line$' <<<"${merged_audit_migration_output}")" -eq 1 ]] || {
  echo "audit migration duplicated target history during restore" >&2
  exit 1
}

# Concurrency guard: append_audit_record_to_path serializes the read-prev-digest
# + append critical section under acquire_audit_log_lock so concurrent session
# control paths (e.g. an async monitor exit-record racing session-control) cannot
# each seed the same prev_digest and fork the hash chain. Drive N writers at one
# log in parallel and assert the resulting chain is a single unbroken line: every
# record links to the previous record_digest with no duplicate digests. Without
# the lock each writer would read the same tail and fork, breaking the link.
CONCURRENT_AUDIT_LOG="${TMP_DIR}/concurrent-audit/workcell.audit.log"
concurrent_audit_writers="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    audit_path="$2"
    for i in $(seq 1 8); do
      append_audit_record_to_path "${audit_path}" event=e-"${i}" session_id=concurrent >/dev/null 2>&1 &
    done
    wait
    printf "wrote=%s\n" "$(wc -l <"${audit_path}" | tr -d " ")"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${CONCURRENT_AUDIT_LOG}"
)"
grep -q '^wrote=8$' <<<"${concurrent_audit_writers}" || {
  echo "concurrent audit appends did not all land (${concurrent_audit_writers})" >&2
  exit 1
}
awk '
  {
    d = ""; p = "";
    for (i = 1; i <= NF; i++) {
      if ($i ~ /^record_digest=/) { sub(/^record_digest=/, "", $i); d = $i }
      if ($i ~ /^prev_digest=/) { sub(/^prev_digest=/, "", $i); p = $i }
    }
    if (d == "") { printf "audit chain line %d missing record_digest\n", NR > "/dev/stderr"; bad = 1 }
    if (NR > 1 && p != prev) { printf "audit chain forked at line %d (prev_digest not linked)\n", NR > "/dev/stderr"; bad = 1 }
    if (seen[d]++) { printf "audit chain duplicated digest at line %d\n", NR > "/dev/stderr"; bad = 1 }
    prev = d
  }
  END { if (bad) exit 1 }
' "${CONCURRENT_AUDIT_LOG}" || {
  echo "concurrent audit appends forked the hash chain" >&2
  exit 1
}

# Subshell-holder stale reclaim: the audit-log lock records the holder as
# ${BASHPID} (the real process), not $$. append_audit_record_to_path and the
# signer take this lock from inside $()/backgrounded ( ) subshells; if such a
# worker is killed before its cleanup rm -rf, a later append must see the dead
# holder and reclaim the lock. Simulate exactly that: a backgrounded subshell
# (BASHPID != parent $$) acquires the lock and is killed uncleanly, then assert a
# subsequent append RECLAIMS the stale lock and appends quickly — not that it
# waits out the ~30s budget. (With $$, the killed subshell would record the still
# live parent PID, the lock would never look stale, and this append would time
# out and skip.)
RECLAIM_LOG="${TMP_DIR}/reclaim-audit/workcell.audit.log"
reclaim_output="$(
  /bin/bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    audit_path="$2"
    lock_dir="${audit_path}.lock"
    mkdir -p "$(dirname "${audit_path}")"
    append_audit_record_to_path "${audit_path}" event=one session_id=reclaim >/dev/null
    # Backgrounded subshell acquires the lock (BASHPID != parent $$) then is killed
    # -9 before releasing it.
    ( acquire_audit_log_lock "${lock_dir}"; sleep 60 ) &
    holder_pid=$!
    for _ in $(seq 1 200); do [[ -e "${lock_dir}" ]] && break; sleep 0.02; done
    kill -9 "${holder_pid}" 2>/dev/null || true
    wait "${holder_pid}" 2>/dev/null || true
    start="$(date +%s)"
    if append_audit_record_to_path "${audit_path}" event=two session_id=reclaim >/dev/null 2>&1; then
      second="appended"
    else
      second="skipped"
    fi
    end="$(date +%s)"
    printf "second=%s\n" "${second}"
    printf "waited=%s\n" "$((end - start))"
    printf "lines=%s\n" "$(wc -l <"${audit_path}" | tr -d " ")"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${RECLAIM_LOG}"
)"
grep -q '^second=appended$' <<<"${reclaim_output}" || {
  echo "append behind a dead subshell holder did not reclaim the stale lock: ${reclaim_output}" >&2
  exit 1
}
grep -q '^lines=2$' <<<"${reclaim_output}" || {
  echo "reclaim append did not land (chain missing a record): ${reclaim_output}" >&2
  exit 1
}
reclaim_waited="$(sed -n 's/^waited=//p' <<<"${reclaim_output}")"
[[ "${reclaim_waited}" -le 15 ]] || {
  echo "reclaim took ${reclaim_waited}s — the lock was not detected stale (holder recorded as \$\$, not BASHPID)" >&2
  exit 1
}

# Slow-holder wait budget: the lock holder computes the digest via go_hostutil
# (`go run`), which can take several seconds on a cold host. A waiter must outlast
# that or it SKIPS its record and breaks the chain. To exercise the budget
# deterministically, the lock-acquire attempts are stubbed instant (pure-bash
# mkdir) so the wait budget is exactly cap x 20ms of SLEEP — the OLD 50x20ms (~1s)
# budget would exhaust behind a ~2s holder and skip; the new 1500x20ms (~30s)
# budget waits it out. The real go audit-digest is preserved so the chain is
# valid. Assert the second writer SERIALIZES and both records chain linearly.
SLOW_HOLDER_LOG="${TMP_DIR}/slow-holder-audit/workcell.audit.log"
slow_holder_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    audit_path="$2"
    orig_gh="$(declare -f go_hostutil)"
    eval "real_go_hostutil() ${orig_gh#go_hostutil ()}"
    # Instant, pure-bash lock-acquire attempts so the wait budget is pure sleep;
    # everything else (audit-digest) still routes to the real helper.
    go_hostutil() {
      if [[ "${1:-} ${2:-}" == "helper acquire-profile-lock" ]]; then
        if mkdir "$3" 2>/dev/null; then echo 1; else echo 0; fi
        return 0
      fi
      if [[ "${1:-} ${2:-}" == "helper release-profile-lock" ]]; then
        rm -rf "$3"
        echo 1
        return 0
      fi
      real_go_hostutil "$@"
    }
    # Hold the lock ~2s inside the critical section (> the old 1s budget).
    audit_record_digest() { sleep 2; real_go_hostutil helper audit-digest "$@"; }
    append_audit_record_to_path "${audit_path}" event=slow session_id=holder >/dev/null &
    holder_pid=$!
    # Poll for the holder to actually acquire the lock (its dir exists) before
    # starting the waiter — append_audit_record_to_path takes the lock BEFORE the
    # injected audit_record_digest sleep, so this deterministically exercises the
    # slow-holder path regardless of CI scheduling latency (a fixed sleep could let
    # a delayed holder lose the race, passing spuriously even with a short budget).
    lock_wait=0
    while [[ ! -d "${audit_path}.lock" ]]; do
      sleep 0.02
      lock_wait=$((lock_wait + 1))
      if [[ "${lock_wait}" -ge 500 ]]; then
        echo "holder did not acquire the audit-log lock within the bound" >&2
        exit 1
      fi
    done
    append_audit_record_to_path "${audit_path}" event=fast session_id=waiter
    waiter_rc=$?
    wait "${holder_pid}"
    printf "waiter_rc=%s\n" "${waiter_rc}"
    printf "lines=%s\n" "$(wc -l <"${audit_path}" | tr -d " ")"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SLOW_HOLDER_LOG}"
)"
grep -q '^waiter_rc=0$' <<<"${slow_holder_output}" || {
  echo "waiter behind a slow holder did not append (skipped): ${slow_holder_output}" >&2
  exit 1
}
grep -q '^lines=2$' <<<"${slow_holder_output}" || {
  echo "slow-holder log is missing a record (waiter skipped): ${slow_holder_output}" >&2
  exit 1
}
awk '
  {
    d = ""; p = "";
    for (i = 1; i <= NF; i++) {
      if ($i ~ /^record_digest=/) { sub(/^record_digest=/, "", $i); d = $i }
      if ($i ~ /^prev_digest=/) { sub(/^prev_digest=/, "", $i); p = $i }
    }
    if (d == "") { printf "slow-holder line %d missing record_digest\n", NR > "/dev/stderr"; bad = 1 }
    if (NR > 1 && p != prev) { printf "slow-holder chain forked at line %d\n", NR > "/dev/stderr"; bad = 1 }
    prev = d
  }
  END { if (bad) exit 1 }
' "${SLOW_HOLDER_LOG}" || {
  echo "slow-holder waiter did not serialize into a linear chain" >&2
  exit 1
}

# Signer read-serialization: sign_session_audit_head_explicit recomputes the head
# by reading the audit log, which must hold <audit-log>.lock so it never observes
# a record mid-append (append writes multiple non-atomic printfs under that lock).
# With a concurrent holder occupying the lock, the signer must BLOCK then sign a
# complete head (seal created, verify=verified) rather than skip. This drives the
# real signer + real go verify over a legacy-layout fixture.
SIGNER_LOCK_ROOT="${TMP_DIR}/signer-lock"
signer_lock_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    ROOT="$2"
    WORKCELL_STATE_ROOT="${ROOT}/wstate"
    SIGNING_DIR="${WORKCELL_STATE_ROOT}/signing"
    PROFILE="wcl-signer"
    SID="signer-sess"
    SESSION_META_PROFILE="${PROFILE}"
    SESSION_META_TARGET_PROVIDER="colima"
    PROFILE_DIR="${ROOT}/${PROFILE}"
    RECORD_PATH="${PROFILE_DIR}/sessions/${SID}.json"
    AUDIT_LOG="${PROFILE_DIR}/workcell.audit.log"
    LOCK_DIR="${AUDIT_LOG}.lock"
    mkdir -p "$(dirname "${RECORD_PATH}")"
    append_audit_record_to_path "${AUDIT_LOG}" event=launch session_id="${SID}" >/dev/null
    append_audit_record_to_path "${AUDIT_LOG}" event=exit session_id="${SID}" >/dev/null
    printf "{\"version\":1,\"session_id\":\"%s\",\"profile\":\"%s\",\"target_provider\":\"colima\",\"agent\":\"codex\",\"mode\":\"strict\",\"status\":\"exited\",\"workspace\":\"/tmp/ws\",\"started_at\":\"2026-07-08T00:00:00Z\",\"finished_at\":\"2026-07-08T00:00:09Z\",\"exit_status\":\"0\",\"final_assurance\":\"managed-mutable\",\"audit_log_path\":\"%s\"}\n" "${SID}" "${PROFILE}" "${AUDIT_LOG}" >"${RECORD_PATH}"
    # Instrument the lock ACQUISITION so the proof does not depend on go/sign
    # startup time: mock go_hostutil acquire-profile-lock to record each attempt
    # (keeping real mkdir semantics), while session-sign-head and session-verify-cli
    # stay real. The signer counts as BLOCKED once it has contended for the held
    # lock at least twice; a regression that stopped taking the lock records no
    # signer attempt (times out) or seals immediately (seal appears) and is caught.
    orig_gh="$(declare -f go_hostutil)"
    eval "real_go_hostutil() ${orig_gh#go_hostutil ()}"
    attempts_marker="${ROOT}/acquire-attempts"
    : >"${attempts_marker}"
    go_hostutil() {
      if [[ "${1:-} ${2:-}" == "helper acquire-profile-lock" ]]; then
        printf x >>"${attempts_marker}"
        if mkdir "$3" 2>/dev/null; then echo 1; else echo 0; fi
        return 0
      fi
      if [[ "${1:-} ${2:-}" == "helper release-profile-lock" ]]; then
        rm -rf "$3"
        echo 1
        return 0
      fi
      real_go_hostutil "$@"
    }
    # Holder takes the lock (records 1 attempt).
    go_hostutil helper acquire-profile-lock "${LOCK_DIR}" "$$" >/dev/null
    sign_session_audit_head_explicit "${PROFILE}" "${SID}" "${RECORD_PATH}" &
    signer_pid=$!
    # Deterministic: wait until the signer has contended for the held lock at least
    # twice (marker >= 3 bytes: holder + two signer retries), or fail if it seals
    # first. Not tied to signing elapsed time.
    blocked=0
    for _ in $(seq 1 400); do
      if [[ -e "${RECORD_PATH%.json}.audit-sig" ]]; then
        blocked=0
        break
      fi
      if [[ "$(wc -c <"${attempts_marker}" | tr -d " ")" -ge 3 ]]; then
        blocked=1
        break
      fi
      sleep 0.05
    done
    # Signer is provably blocked with no seal yet; release so it acquires and signs.
    go_hostutil helper release-profile-lock "${LOCK_DIR}" "$$" >/dev/null
    wait "${signer_pid}"
    printf "blocked=%s\n" "${blocked}"
    printf "seal=%s\n" "$([[ -s "${RECORD_PATH%.json}.audit-sig" ]] && echo 1 || echo 0)"
    # Capture then match with a here-string: piping the go-run helper into
    # `grep -q` lets grep close the pipe early, so the helper takes SIGPIPE and
    # pipefail would spuriously report failure.
    verify_out="$(go_hostutil session-verify-cli --root="${ROOT}" --id "${SID}" \
      "--signing-dir=${SIGNING_DIR}" --real-home=/nonexistent 2>/dev/null || true)"
    if grep -q "^session_verify=verified$" <<<"${verify_out}"; then
      printf "verified=1\n"
    else
      printf "verified=0\n"
    fi
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SIGNER_LOCK_ROOT}"
)"
grep -q '^blocked=1$' <<<"${signer_lock_output}" || {
  echo "signer did not block on the held audit-log lock: ${signer_lock_output}" >&2
  exit 1
}
grep -q '^seal=1$' <<<"${signer_lock_output}" || {
  echo "signer did not create a seal after the lock cleared: ${signer_lock_output}" >&2
  exit 1
}
grep -q '^verified=1$' <<<"${signer_lock_output}" || {
  echo "signer seal (behind a held lock) did not verify: ${signer_lock_output}" >&2
  exit 1
}

# Stop-fallback signing: a detached session finalized via the host-stop-fallback
# path (monitor no longer live) writes its terminal record WITHOUT running
# finalize_session_audit, so sign_session_audit_head_explicit is the only thing
# that produces the .audit-sig sidecar on that path. Drive the helper directly
# with a fixture chain + record and assert (1) the sidecar is created next to the
# record, and (2) with no audit-log chain the helper is a fail-closed no-op
# (guard), so it never claims to sign a session with no chain. (The seal's
# cryptographic validity and `session verify` end-to-end are covered by the Go
# signhead/auditseal tests and the detached-lifecycle scenario below.)
STOP_FALLBACK_FIXTURE="${TMP_DIR}/stop-fallback-sign"
stop_fallback_sign_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    FIXTURE_ROOT="$2"
    COLIMA_STATE_ROOT="${FIXTURE_ROOT}/colima"
    WORKCELL_STATE_ROOT="${FIXTURE_ROOT}/workcell"
    WORKCELL_TARGET_STATE_ROOT="${WORKCELL_STATE_ROOT}/targets"
    PROFILE_NAME="stop-fallback-fixture"
    SESSION_ID="stop-fallback-session"
    # Pin the provider to a chained one so the head is signable.
    SESSION_META_PROFILE="${PROFILE_NAME}"
    SESSION_META_TARGET_PROVIDER="colima"
    AUDIT_LOG="$(profile_audit_log_path "${PROFILE_NAME}")"
    RECORD_PATH="$(profile_sessions_dir_path "${PROFILE_NAME}")/${SESSION_ID}.json"
    mkdir -p "$(dirname "${RECORD_PATH}")"
    printf "{\"session_id\":\"%s\"}\n" "${SESSION_ID}" >"${RECORD_PATH}"
    # Build a genuine 2-record chain for the session via the real append path.
    append_audit_record_to_path "${AUDIT_LOG}" event=launch session_id="${SESSION_ID}" >/dev/null
    append_audit_record_to_path "${AUDIT_LOG}" event=exit session_id="${SESSION_ID}" source=host-stop-fallback >/dev/null
    sign_session_audit_head_explicit "${PROFILE_NAME}" "${SESSION_ID}" "${RECORD_PATH}"
    printf "seal_exists=%s\n" "$([[ -s "${RECORD_PATH%.json}.audit-sig" ]] && echo 1 || echo 0)"
    # Negative control: a profile with no audit-log chain must yield NO seal.
    EMPTY_RECORD="$(profile_sessions_dir_path "empty-fixture")/empty.json"
    mkdir -p "$(dirname "${EMPTY_RECORD}")"
    printf "{}\n" >"${EMPTY_RECORD}"
    sign_session_audit_head_explicit "empty-fixture" "empty-session" "${EMPTY_RECORD}"
    printf "empty_seal_exists=%s\n" "$([[ -e "${EMPTY_RECORD%.json}.audit-sig" ]] && echo 1 || echo 0)"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${STOP_FALLBACK_FIXTURE}"
)"
grep -q '^seal_exists=1$' <<<"${stop_fallback_sign_output}" || {
  echo "stop-fallback path did not create a .audit-sig sidecar: ${stop_fallback_sign_output}" >&2
  exit 1
}
grep -q '^empty_seal_exists=0$' <<<"${stop_fallback_sign_output}" || {
  echo "stop-fallback signing must be a no-op when there is no audit chain: ${stop_fallback_sign_output}" >&2
  exit 1
}

# Legacy-layout signer==verifier invariant: a LEGACY detached session's record
# lives at <root>/<profile>/sessions/<id>.json and its records are appended to
# <root>/<profile>/workcell.audit.log. The signer must recompute the head over
# THAT log (grandparent-of-record), not profile_audit_log_path's newer
# target-state log, so the seal it writes verifies. This asserts (1) the signer
# derives the same canonical path `session verify` uses, and (2) the resulting
# seal passes `session-verify-cli` for the legacy layout.
LEGACY_SIGN_ROOT="${TMP_DIR}/legacy-sign"
legacy_sign_verify_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    ROOT="$2"
    WORKCELL_STATE_ROOT="${ROOT}/wstate"
    SIGNING_DIR="${WORKCELL_STATE_ROOT}/signing"
    PROFILE="wcl-legacy"
    SID="legacy-sess"
    SESSION_META_PROFILE="${PROFILE}"
    SESSION_META_TARGET_PROVIDER="colima"
    PROFILE_DIR="${ROOT}/${PROFILE}"
    RECORD_PATH="${PROFILE_DIR}/sessions/${SID}.json"
    LEGACY_LOG="${PROFILE_DIR}/workcell.audit.log"
    mkdir -p "$(dirname "${RECORD_PATH}")"
    append_audit_record_to_path "${LEGACY_LOG}" event=launch session_id="${SID}" >/dev/null
    append_audit_record_to_path "${LEGACY_LOG}" event=exit session_id="${SID}" source=host-stop-fallback >/dev/null
    printf "{\"version\":1,\"session_id\":\"%s\",\"profile\":\"%s\",\"target_provider\":\"colima\",\"agent\":\"codex\",\"mode\":\"strict\",\"status\":\"exited\",\"workspace\":\"/tmp/ws\",\"started_at\":\"2026-07-08T00:00:00Z\",\"finished_at\":\"2026-07-08T00:00:09Z\",\"exit_status\":\"0\",\"final_assurance\":\"managed-mutable\",\"audit_log_path\":\"%s\"}\n" "${SID}" "${PROFILE}" "${LEGACY_LOG}" >"${RECORD_PATH}"
    # The signer must derive the SAME path verify derives (grandparent-of-record).
    signer_path="$(dirname "$(dirname "${RECORD_PATH}")")/workcell.audit.log"
    printf "signer_matches_legacy_log=%s\n" "$([[ "${signer_path}" == "${LEGACY_LOG}" ]] && echo 1 || echo 0)"
    sign_session_audit_head_explicit "${PROFILE}" "${SID}" "${RECORD_PATH}"
    printf "seal_exists=%s\n" "$([[ -s "${RECORD_PATH%.json}.audit-sig" ]] && echo 1 || echo 0)"
    # Capture verify output BEFORE grepping: piping straight into `grep -q` under
    # `set -o pipefail` is racy — grep -q exits on the first match (the leading
    # `session_verify=verified` line) and closes the pipe, so the verifier can take
    # SIGPIPE writing its remaining lines and exit non-zero, which pipefail then
    # surfaces as a failed pipeline even though verification succeeded.
    legacy_verify_out="$(go_hostutil session-verify-cli --root="${ROOT}" --id "${SID}" \
      "--signing-dir=${SIGNING_DIR}" --real-home=/nonexistent 2>/dev/null || true)"
    if grep -q "^session_verify=verified$" <<<"${legacy_verify_out}"; then
      printf "verified=1\n"
    else
      printf "verified=0\n"
    fi
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${LEGACY_SIGN_ROOT}"
)"
grep -q '^signer_matches_legacy_log=1$' <<<"${legacy_sign_verify_output}" || {
  echo "signer path does not equal the legacy canonical log: ${legacy_sign_verify_output}" >&2
  exit 1
}
grep -q '^seal_exists=1$' <<<"${legacy_sign_verify_output}" || {
  echo "legacy session was not signed over its legacy log: ${legacy_sign_verify_output}" >&2
  exit 1
}
grep -q '^verified=1$' <<<"${legacy_sign_verify_output}" || {
  echo "legacy session seal did not verify (signer/verifier log mismatch): ${legacy_sign_verify_output}" >&2
  exit 1
}

# Stop-path seal-missing recheck (TOCTOU): if the monitor is observed live when
# session_stop_main checks, but exits before its own finalize signing, the
# session would be left unsigned (the monitor-dead fallback no-ops for an
# already-terminal record). session_stop_main now rechecks for a MISSING seal on
# a terminal record and signs regardless of monitor liveness. Drive the race with
# the monitor mocked always-live and no seal written: stop must seal it and it
# must verify. Idempotent case: a terminal record that already has a seal is not
# re-signed.
STOP_RECHECK_ROOT="${TMP_DIR}/stop-recheck"
for stop_recheck_mode in race idem; do
  stop_recheck_output="$(
    bash -lc '
      set -euo pipefail
      source "$1"
      trap - EXIT
      ROOT="$2"
      MODE="$3"
      WORKCELL_STATE_ROOT="${ROOT}/wstate"
      SIGNING_DIR="${WORKCELL_STATE_ROOT}/signing"
      PROFILE="wcl-stop-recheck"
      SID="stop-recheck-sess"
      PROFILE_DIR="${ROOT}/${PROFILE}"
      RECORD_PATH="${PROFILE_DIR}/sessions/${SID}.json"
      AUDIT_LOG="${PROFILE_DIR}/workcell.audit.log"
      PHASE_FILE="${ROOT}/phase"
      mkdir -p "$(dirname "${RECORD_PATH}")"
      printf "pre\n" >"${PHASE_FILE}"
      append_audit_record_to_path "${AUDIT_LOG}" event=launch session_id="${SID}" >/dev/null
      append_audit_record_to_path "${AUDIT_LOG}" event=exit session_id="${SID}" >/dev/null
      write_record() {
        printf "{\"version\":1,\"session_id\":\"%s\",\"profile\":\"%s\",\"target_provider\":\"colima\",\"agent\":\"codex\",\"mode\":\"strict\",\"status\":\"%s\",\"live_status\":\"%s\",\"container_name\":\"c-race\",\"workspace\":\"/tmp/ws\",\"started_at\":\"2026-07-08T00:00:00Z\",\"finished_at\":\"2026-07-08T00:00:09Z\",\"exit_status\":\"0\",\"final_assurance\":\"managed-mutable\",\"audit_log_path\":\"%s\"}\n" "${SID}" "${PROFILE}" "$1" "$2" "${AUDIT_LOG}" >"${RECORD_PATH}"
      }
      write_record running running
      SEAL_PATH="${RECORD_PATH%.json}.audit-sig"
      if [[ "${MODE}" == "idem" ]]; then
        # Simulate the live monitor having already signed.
        SESSION_META_TARGET_PROVIDER=colima
        sign_session_audit_head_explicit "${PROFILE}" "${SID}" "${RECORD_PATH}"
        cp "${SEAL_PATH}" "${ROOT}/seal.before"
      fi
      # Mocks that route session_stop_main through the running -> stop -> terminal
      # path with the monitor reported LIVE at every check (the race window).
      exit() { return "${1:-0}"; }
      session_run_cli_with_roots() { printf "session_id=%s\nforce=0\nprofile=%s\ncontainer_name=c-race\n" "${SID}" "${PROFILE}"; }
      resolve_host_tool() { printf "/bin/false\n"; }
      sanitize_host_docker_env() { :; }
      load_session_runtime_metadata() {
        SESSION_META_PROFILE="${PROFILE}"
        SESSION_META_CONTAINER_NAME="c-race"
        SESSION_META_RECORD_PATH="${RECORD_PATH}"
        SESSION_META_CURRENT_ASSURANCE="managed-mutable"
        SESSION_META_MONITOR_PID="4242"
        SESSION_META_TARGET_PROVIDER="colima"
        if [[ "$(<"${PHASE_FILE}")" == "pre" ]]; then
          SESSION_META_STATUS="running"
          SESSION_META_LIVE_STATUS="running"
        else
          SESSION_META_STATUS="exited"
          SESSION_META_LIVE_STATUS="stopped"
        fi
      }
      session_container_live_state() { [[ "$(<"${PHASE_FILE}")" == "pre" ]] && printf "running\n" || printf "stopped\n"; }
      session_monitor_pid_is_live() { return 0; }
      session_record_stop_request_marker() { return 0; }
      session_clear_stop_request_marker() { return 0; }
      append_session_control_audit_record() { :; }
      session_write_stop_requested_terminal_record() { :; }
      session_container_exit_code() { printf "0\n"; }
      emit_loaded_session_control_summary() { :; }
      # The stop transport "finalizes" the record to terminal (as the monitor
      # would) but writes NO seal, then the monitor is gone.
      run_profile_docker_command() {
        shift
        case "$1" in
          stop | kill)
            printf "post\n" >"${PHASE_FILE}"
            write_record exited stopped
            ;;
          *) return 0 ;;
        esac
      }
      session_stop_main --id "${SID}" >/dev/null 2>&1
      printf "seal=%s\n" "$([[ -e "${SEAL_PATH}" ]] && echo 1 || echo 0)"
      verify_out="$(go_hostutil session-verify-cli --root="${ROOT}" --id "${SID}" \
        "--signing-dir=${SIGNING_DIR}" --real-home=/nonexistent 2>/dev/null || true)"
      if grep -q "^session_verify=verified$" <<<"${verify_out}"; then printf "verified=1\n"; else printf "verified=0\n"; fi
      if [[ "${MODE}" == "idem" ]]; then
        cmp -s "${ROOT}/seal.before" "${SEAL_PATH}" && printf "unchanged=1\n" || printf "unchanged=0\n"
      fi
    ' _ "${WORKCELL_FUNCTIONS_COPY}" "${STOP_RECHECK_ROOT}.${stop_recheck_mode}" "${stop_recheck_mode}"
  )"
  grep -q '^seal=1$' <<<"${stop_recheck_output}" || {
    echo "stop-recheck (${stop_recheck_mode}) did not seal a terminal session: ${stop_recheck_output}" >&2
    exit 1
  }
  grep -q '^verified=1$' <<<"${stop_recheck_output}" || {
    echo "stop-recheck (${stop_recheck_mode}) seal did not verify: ${stop_recheck_output}" >&2
    exit 1
  }
  if [[ "${stop_recheck_mode}" == "idem" ]]; then
    grep -q '^unchanged=1$' <<<"${stop_recheck_output}" || {
      echo "stop-recheck idempotence broken: an already-sealed session was re-signed: ${stop_recheck_output}" >&2
      exit 1
    }
  fi
done

monitor_env_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    XDG_STATE_HOME="$5"
    WORKCELL_STATE_ROOT="${XDG_STATE_HOME}/workcell"
    WORKCELL_TARGET_STATE_ROOT="${WORKCELL_STATE_ROOT}/targets"
    SESSION_AUDIT_DIR="$2"
    SESSION_RECORD_PATH="$3"
    SESSION_RECORD_WRITTEN=1
    SESSION_RECORD_FINALIZED=0
    SESSION_META_PROFILE="wcl-detached-fixture"
    SESSION_META_TARGET_KIND="local_compat"
    SESSION_META_TARGET_PROVIDER="docker-desktop"
    SESSION_META_TARGET_ID="desktop-linux"
    SESSION_META_TARGET_ASSURANCE_CLASS="compat"
    EGRESS_PROXY_STARTED=1
    EGRESS_PROXY_CONTAINER="wc-egress-fixture"
    EGRESS_PROXY_NETWORK="wc-fixture"
    write_session_monitor_env_file "$4"
    cat "$4"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${DETACHED_STATE_DIR}" "${SESSIONS_DIR}/${DETACHED_SESSION}.json" "${DETACHED_STATE_DIR}/session-monitor.env" "${TMP_DIR}/monitor-xdg-state"
)"
grep -q '^SESSION_RECORD_PATH=' <<<"${monitor_env_output}"
grep -q '^SESSION_RECORD_WRITTEN=1$' <<<"${monitor_env_output}"
grep -q '^SESSION_RECORD_FINALIZED=0$' <<<"${monitor_env_output}"
grep -q '^SESSION_META_PROFILE=wcl-detached-fixture$' <<<"${monitor_env_output}"
grep -q '^SESSION_META_TARGET_KIND=local_compat$' <<<"${monitor_env_output}"
grep -q '^SESSION_META_TARGET_PROVIDER=docker-desktop$' <<<"${monitor_env_output}"
grep -q '^SESSION_META_TARGET_ID=desktop-linux$' <<<"${monitor_env_output}"
grep -q '^SESSION_META_TARGET_ASSURANCE_CLASS=compat$' <<<"${monitor_env_output}"
grep -q '^SESSION_MONITOR_READY_PATH=' <<<"${monitor_env_output}"
grep -q '^EGRESS_PROXY_STARTED=1$' <<<"${monitor_env_output}"
grep -q '^EGRESS_PROXY_CONTAINER=wc-egress-fixture$' <<<"${monitor_env_output}"
grep -qxF "XDG_STATE_HOME=$(printf '%q' "${TMP_DIR}/monitor-xdg-state")" <<<"${monitor_env_output}"
grep -qxF "WORKCELL_STATE_ROOT=$(printf '%q' "${TMP_DIR}/monitor-xdg-state/workcell")" <<<"${monitor_env_output}"
grep -qxF "WORKCELL_TARGET_STATE_ROOT=$(printf '%q' "${TMP_DIR}/monitor-xdg-state/workcell/targets")" <<<"${monitor_env_output}"

monitor_ready_probe_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    READY_PATH="$2"
    (
      sleep 0.2
      : >"${READY_PATH}"
      sleep 2
    ) &
    MONITOR_PID="$!"
    wait_for_session_monitor_ready "${MONITOR_PID}" "${READY_PATH}"
    kill "${MONITOR_PID}" >/dev/null 2>&1 || true
    wait "${MONITOR_PID}" >/dev/null 2>&1 || true
    printf "ready_success=1\n"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${DETACHED_STATE_DIR}/session-monitor.ready"
)"
grep -q '^ready_success=1$' <<<"${monitor_ready_probe_output}"

set +e
bash -lc '
  set -euo pipefail
  source "$1"
  trap - EXIT
  READY_PATH="$2"
  (
    sleep 0.2
  ) &
  MONITOR_PID="$!"
  wait_for_session_monitor_ready "${MONITOR_PID}" "${READY_PATH}"
' _ "${WORKCELL_FUNCTIONS_COPY}" "${DETACHED_STATE_DIR}/session-monitor.missing.ready" >/dev/null 2>&1
monitor_ready_failure_status=$?
set -e
if [[ "${monitor_ready_failure_status}" -eq 0 ]]; then
  echo "wait_for_session_monitor_ready unexpectedly accepted a monitor that never reported ready" >&2
  exit 1
fi

detached_summary_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    SESSION_ID="detached-summary"
    SESSION_META_TARGET_KIND="local_vm"
    SESSION_META_TARGET_PROVIDER="colima"
    SESSION_META_TARGET_ID="wcl-detached-summary"
    SESSION_META_TARGET_ASSURANCE_CLASS="strict"
    SESSION_META_RUNTIME_API="docker"
    SESSION_META_WORKSPACE_TRANSPORT="workspace-mount"
    SESSION_META_WORKSPACE="/tmp/detached-summary"
    SESSION_META_WORKSPACE_ORIGIN="/tmp/detached-summary"
    SESSION_META_WORKTREE_PATH="/tmp/detached-summary"
    SESSION_META_CURRENT_ASSURANCE="managed-mutable"
    session_git_branch=""
    ensure_session_meta_git_branch "${session_git_branch}"
    printf "session_id=%s\n" "${SESSION_ID}"
    emit_loaded_session_control_summary
  ' _ "${WORKCELL_FUNCTIONS_COPY}"
)"
test "$(grep -c '^git_branch=' <<<"${detached_summary_output}")" -eq 1
grep -q '^display_git_branch=none$' <<<"${detached_summary_output}"
grep -q '^git_branch=none$' <<<"${detached_summary_output}"

detached_summary_runtime_branch_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    SESSION_ID="detached-summary-runtime"
    SESSION_META_TARGET_KIND="local_vm"
    SESSION_META_TARGET_PROVIDER="colima"
    SESSION_META_TARGET_ID="wcl-detached-summary-runtime"
    SESSION_META_TARGET_ASSURANCE_CLASS="strict"
    SESSION_META_RUNTIME_API="docker"
    SESSION_META_WORKSPACE_TRANSPORT="workspace-mount"
    SESSION_META_WORKSPACE="/tmp/detached-summary-runtime"
    SESSION_META_WORKSPACE_ORIGIN="/tmp/detached-summary-runtime"
    SESSION_META_WORKTREE_PATH="/tmp/detached-summary-runtime"
    SESSION_META_GIT_BRANCH="runtime-branch"
    SESSION_META_CURRENT_ASSURANCE="managed-mutable"
    session_git_branch="host-branch"
    ensure_session_meta_git_branch "${session_git_branch}"
    printf "session_id=%s\n" "${SESSION_ID}"
    emit_loaded_session_control_summary
  ' _ "${WORKCELL_FUNCTIONS_COPY}"
)"
test "$(grep -c '^git_branch=' <<<"${detached_summary_runtime_branch_output}")" -eq 1
grep -q '^display_git_branch=runtime-branch$' <<<"${detached_summary_runtime_branch_output}"
grep -q '^git_branch=runtime-branch$' <<<"${detached_summary_runtime_branch_output}"

monitor_wait_status_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    COLIMA_PROFILE="wcl-detached-fixture"
    CONTAINER_NAME="workcell-session-fixture"
    RECORD_FILE="$2"
    run_profile_docker_command() {
      local profile="$1"
      shift
      printf "%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
      case "$1" in
        wait)
          return 1
          ;;
        inspect)
          printf "0\n"
          ;;
        *)
          return 1
          ;;
      esac
    }
    printf "wait_status=%s\n" "$(session_monitor_wait_status)"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${DETACHED_STATE_DIR}/session-monitor-wait.record"
)"
grep -q '^wait_status=0$' <<<"${monitor_wait_status_output}"
grep -q '^wcl-detached-fixture|wait workcell-session-fixture$' "${DETACHED_STATE_DIR}/session-monitor-wait.record"
grep -q '^wcl-detached-fixture|inspect --format {{.State.ExitCode}} workcell-session-fixture$' "${DETACHED_STATE_DIR}/session-monitor-wait.record"

bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    FIXTURE_ROOT="$2"
    RECORD_FILE="$3"
    PROFILE_NAME="wcl-detached-desktop-fixture"
    SESSION_ID="detached-desktop-provider"
    STATE_FILE="${FIXTURE_ROOT}/session-monitor.env"
    WORKCELL_STATE_ROOT="${FIXTURE_ROOT}/workcell"
    WORKCELL_TARGET_STATE_ROOT="${WORKCELL_STATE_ROOT}/targets"
    COLIMA_STATE_ROOT="${FIXTURE_ROOT}/colima"
    COLIMA_PROFILE="${PROFILE_NAME}"
    CONTAINER_NAME="workcell-session-desktop"
    SESSION_AUDIT_DIR="${FIXTURE_ROOT}/audit"
    mkdir -p "${WORKCELL_STATE_ROOT}/targets/local_compat/docker-desktop/${PROFILE_NAME}/sessions" "${SESSION_AUDIT_DIR}"
    cat >"${WORKCELL_STATE_ROOT}/targets/local_compat/docker-desktop/${PROFILE_NAME}/sessions/${SESSION_ID}.json" <<EOF_JSON
{
  "version": 1,
  "session_id": "${SESSION_ID}",
  "profile": "${PROFILE_NAME}",
  "target_kind": "local_compat",
  "target_provider": "docker-desktop",
  "target_id": "desktop-linux",
  "target_assurance_class": "compat",
  "runtime_api": "docker",
  "workspace_transport": "workspace-mount",
  "agent": "codex",
  "mode": "strict",
  "status": "running",
  "ui": "cli",
  "execution_path": "managed-tier1",
  "workspace": "${FIXTURE_ROOT}/workspace",
  "workspace_origin": "${FIXTURE_ROOT}/workspace",
  "workspace_root": "${FIXTURE_ROOT}/workspace",
  "worktree_path": "${FIXTURE_ROOT}/workspace",
  "container_name": "${CONTAINER_NAME}",
  "session_audit_dir": "${SESSION_AUDIT_DIR}",
  "live_status": "running",
  "started_at": "2026-04-22T14:00:00Z",
  "current_assurance": "managed-mutable",
  "workspace_control_plane": "masked"
}
EOF_JSON
    {
      printf "SESSION_ID=%q\n" "${SESSION_ID}"
      printf "COLIMA_PROFILE=%q\n" "${PROFILE_NAME}"
      printf "CONTAINER_NAME=%q\n" "${CONTAINER_NAME}"
      printf "EXECUTION_PATH=%q\n" "managed-tier1"
      printf "SESSION_AUDIT_DIR=%q\n" "${SESSION_AUDIT_DIR}"
      printf "WORKCELL_STATE_ROOT=%q\n" "${WORKCELL_STATE_ROOT}"
      printf "WORKCELL_TARGET_STATE_ROOT=%q\n" "${WORKCELL_TARGET_STATE_ROOT}"
      printf "COLIMA_STATE_ROOT=%q\n" "${COLIMA_STATE_ROOT}"
    } >"${STATE_FILE}"
    resolve_host_tool() { printf "/usr/bin/true\n"; }
    sanitize_host_docker_env() { :; }
    capture_session_audit_state() { :; }
    capture_session_file_trace() { :; }
    finalize_session_audit() { :; }
    run_workcell_docker_client_command() {
      printf "%s\n" "$*" >>"${RECORD_FILE}"
      case "$*" in
        *" wait "*) return 1 ;;
        *" inspect --format {{.State.ExitCode}} "*) printf "0\n" ;;
        *" rm -f "*) return 0 ;;
      esac
      return 0
    }
    session_monitor_main --state-file "${STATE_FILE}"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${DETACHED_STATE_DIR}/session-monitor-provider" "${DETACHED_STATE_DIR}/session-monitor-provider.record" >/dev/null
grep -q '^env DOCKER_CONTEXT=desktop-linux /usr/bin/true wait workcell-session-desktop$' "${DETACHED_STATE_DIR}/session-monitor-provider.record"
grep -q '^env DOCKER_CONTEXT=desktop-linux /usr/bin/true inspect --format {{.State.ExitCode}} workcell-session-desktop$' "${DETACHED_STATE_DIR}/session-monitor-provider.record"
grep -q '^env DOCKER_CONTEXT=desktop-linux /usr/bin/true rm -f workcell-session-desktop$' "${DETACHED_STATE_DIR}/session-monitor-provider.record"

docker_sandbox_reuse_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    FIXTURE_ROOT="$2"
    export TMPDIR="${FIXTURE_ROOT}/tmp"
    mkdir -p "${TMPDIR}" "${FIXTURE_ROOT}/real-home/.docker/contexts" "${FIXTURE_ROOT}/real-home/.docker/buildx"
    resolve_workcell_real_home() { printf "%s\n" "${FIXTURE_ROOT}/real-home"; }
    resolve_host_tool_optional() { printf "/usr/bin/true\n"; }
    resolve_host_tool() { printf "/usr/bin/true\n"; }
    docker_context_exists() { return 0; }
    docker_context_is_healthy() { return 0; }
    TARGET_BACKEND="docker-desktop"
    prepare_optional_target_docker_client
    first_root="${WORKCELL_DOCKER_SANDBOX_ROOT}"
    prepare_current_target_docker_client
    second_root="${WORKCELL_DOCKER_SANDBOX_ROOT}"
    printf "first_root=%s\n" "${first_root}"
    printf "second_root=%s\n" "${second_root}"
    printf "sandbox_count=%s\n" "$(find "${TMPDIR}" -maxdepth 1 -type d -name "workcell-docker.*" | wc -l | tr -d " ")"
    cleanup_workcell_trusted_docker_client
    test ! -e "${first_root}"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${DETACHED_STATE_DIR}/docker-sandbox-reuse"
)"
grep -q '^first_root=.*/workcell-docker\.' <<<"${docker_sandbox_reuse_output}"
grep -q '^second_root=.*/workcell-docker\.' <<<"${docker_sandbox_reuse_output}"
first_root="$(awk -F= '/^first_root=/{print $2}' <<<"${docker_sandbox_reuse_output}")"
second_root="$(awk -F= '/^second_root=/{print $2}' <<<"${docker_sandbox_reuse_output}")"
test "${first_root}" = "${second_root}"
grep -q '^sandbox_count=1$' <<<"${docker_sandbox_reuse_output}"

START_PROFILE_RETRY_RECORD="${DETACHED_STATE_DIR}/start-profile-retry.record"
start_profile_retry_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    RECORD_FILE="$2"
    DEBUG_LOG_PATH="$3"
    COLIMA_PROFILE="start-retry-fixture"
    PROFILE_WORKSPACE_ROOT="/tmp/workspace"
    WORKSPACE="/tmp/workspace"
    COLIMA_CPU="4"
    COLIMA_MEMORY="6"
    COLIMA_DISK="60"
    ATTEMPT=0
    revalidate_recorded_host_output_path() { printf "%s\n" "$1"; }
    maybe_reap_stale_profile_processes() { :; }
    reap_stale_profile_processes() {
      printf "reap\n" >>"${RECORD_FILE}"
    }
    refresh_managed_profile() {
      printf "refresh|%s\n" "$1" >>"${RECORD_FILE}"
    }
    run_command_with_debug_log() {
      local label="$1"
      shift
      ATTEMPT=$((ATTEMPT + 1))
      printf "run|%s|%s\n" "${ATTEMPT}" "${label}" >>"${RECORD_FILE}"
      if [[ "${ATTEMPT}" -eq 1 ]]; then
        cat >>"${DEBUG_LOG_PATH}" <<EOF
time="2026-04-16T09:46:40-04:00" level=fatal msg="did not receive an event with the "running" status"
time="2026-04-16T09:46:40-04:00" level=fatal msg="error starting docker: error at '"'"'starting'"'"': exit status 1"
EOF
        LAST_COMMAND_DEBUG_CAPTURE_PATH="${DEBUG_LOG_PATH}"
        return 1
      fi
      return 0
    }
    start_managed_profile
    printf "attempts=%s\n" "${ATTEMPT}"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${START_PROFILE_RETRY_RECORD}" "${DETACHED_STATE_DIR}/start-profile-retry.debug.log"
)"
grep -q '^attempts=2$' <<<"${start_profile_retry_output}"
grep -q '^run|1|colima-start$' "${START_PROFILE_RETRY_RECORD}"
grep -q '^run|2|colima-start$' "${START_PROFILE_RETRY_RECORD}"
grep -q '^refresh|Refreshing managed Colima profile start-retry-fixture after Colima failed during Docker startup\.$' "${START_PROFILE_RETRY_RECORD}"

session_final_status_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    SESSION_AUDIT_DIR="$(mktemp -d "${TMPDIR:-/tmp}/workcell-stop-marker.XXXXXX")"
    printf "stop_failed=%s\n" "$(session_final_status_for_exit 1 stopping)"
    touch "$(session_stop_request_marker_path "${SESSION_AUDIT_DIR}")"
    printf "stop_requested=%s\n" "$(session_final_status_for_exit 1 running)"
    rm -f "$(session_stop_request_marker_path "${SESSION_AUDIT_DIR}")"
    printf "run_failed=%s\n" "$(session_final_status_for_exit 1 running)"
    printf "run_exited=%s\n" "$(session_final_status_for_exit 0 running)"
  ' _ "${WORKCELL_FUNCTIONS_COPY}"
)"
grep -q '^stop_failed=exited$' <<<"${session_final_status_output}"
grep -q '^stop_requested=exited$' <<<"${session_final_status_output}"
grep -q '^run_failed=failed$' <<<"${session_final_status_output}"
grep -q '^run_exited=exited$' <<<"${session_final_status_output}"

session_monitor_pid_zero_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    SESSION_META_MONITOR_PID="0"
    kill() {
      printf "kill-called\n"
      return 0
    }
    if session_monitor_pid_is_live; then
      printf "live\n"
    else
      printf "dead\n"
    fi
  ' _ "${WORKCELL_FUNCTIONS_COPY}"
)"
grep -q '^dead$' <<<"${session_monitor_pid_zero_output}"
if grep -q '^kill-called$' <<<"${session_monitor_pid_zero_output}"; then
  echo "Detached session monitor liveness still probes kill -0 0" >&2
  exit 1
fi

session_monitor_missing_audit_dir_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    SESSION_META_MONITOR_PID="4242"
    kill() {
      printf "kill-called\n"
      return 0
    }
    if session_monitor_pid_is_live; then
      printf "live\n"
    else
      printf "dead\n"
    fi
  ' _ "${WORKCELL_FUNCTIONS_COPY}"
)"
grep -q '^dead$' <<<"${session_monitor_missing_audit_dir_output}"
if grep -q '^kill-called$' <<<"${session_monitor_missing_audit_dir_output}"; then
  echo "Detached session monitor liveness accepted a monitor without detached provenance" >&2
  exit 1
fi

detached_running_race_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    SESSION_ID="detached-fixture"
    SESSION_MONITOR_PID="4242"
    SESSION_RECORD_PATH="/tmp/detached-fixture.json"
    LOAD_COUNT=0
    session_assurance_initial() { printf "managed-mutable\n"; }
    load_session_runtime_metadata() {
      LOAD_COUNT=$((LOAD_COUNT + 1))
      if [[ "${LOAD_COUNT}" -eq 1 ]]; then
        SESSION_META_STATUS="running"
        SESSION_META_LIVE_STATUS="running"
      else
        SESSION_META_STATUS="exited"
        SESSION_META_LIVE_STATUS="stopped"
      fi
    }
    write_session_record() { return 1; }
    if mark_detached_session_running; then
      printf "result=ok\n"
    else
      printf "result=fail\n"
    fi
    printf "loads=%s\n" "${LOAD_COUNT}"
  ' _ "${WORKCELL_FUNCTIONS_COPY}"
)"
grep -q '^result=ok$' <<<"${detached_running_race_output}"
grep -q '^loads=2$' <<<"${detached_running_race_output}"

existing_file_trace_capture_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    FILE_TRACE_LOG_PATH="$2"
    COLIMA_PROFILE="wcl-detached-fixture"
    SESSION_FILE_TRACE_CONTAINER_FILE="/var/tmp/workcell-file-trace.log"
    printf "preexisting-watch-start\n" >"${FILE_TRACE_LOG_PATH}"
    revalidate_recorded_host_output_path() { printf "%s\n" "$1"; }
    run_profile_docker_command() { return 1; }
    append_audit_record() { :; }
    capture_session_file_trace "workcell-session-fixture" 2>/dev/null
    cat "${FILE_TRACE_LOG_PATH}"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${DETACHED_STATE_DIR}/preexisting.file-trace.log"
)"
grep -q '^preexisting-watch-start$' <<<"${existing_file_trace_capture_output}"
if grep -q 'host-collect-missing' <<<"${existing_file_trace_capture_output}"; then
  echo "Detached session file-trace fallback overwrote an already-populated host log" >&2
  exit 1
fi

SESSION_SEND_FAILURE_RECORD="${DETACHED_STATE_DIR}/session-send.failure.record"
SESSION_SEND_SUCCESS_RECORD="${DETACHED_STATE_DIR}/session-send.success.record"
SESSION_SEND_STOPPED_RECORD="${DETACHED_STATE_DIR}/session-send.stopped.record"
set +e
bash -lc '
  set -euo pipefail
  source "$1"
  trap - EXIT
  RECORD_FILE="$2"
  HOST_DOCKER_BIN="/bin/false"
  resolve_host_tool() { printf "/bin/false\n"; }
  sanitize_host_docker_env() { :; }
  session_monitor_pid_is_live() { return 0; }
  load_session_runtime_metadata() {
    SESSION_META_PROFILE="wcl-detached-fixture"
    SESSION_META_CONTAINER_NAME="workcell-session-fixture"
    SESSION_META_MONITOR_PID="4242"
    SESSION_META_STATUS="running"
    SESSION_META_LIVE_STATUS="running"
  }
  append_session_control_audit_record() {
    printf "audit|%s|%s|%s|%s\n" "$1" "$2" "$3" "$4" >>"${RECORD_FILE}"
  }
  run_profile_docker_command() {
    local profile="$1"
    shift
    printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
    case "$1" in
      inspect)
        printf "running\n"
        ;;
      exec)
        return 17
        ;;
      *)
        return 1
        ;;
    esac
  }
  session_send_main --id detached-fixture --message alpha
' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_SEND_FAILURE_RECORD}" >/dev/null 2>&1
session_send_failure_status=$?
set -e
if [[ "${session_send_failure_status}" -ne 17 ]]; then
  echo "Expected detached session send failure to preserve the transport error status" >&2
  exit 1
fi
grep -q '^transport|wcl-detached-fixture|exec --user ' "${SESSION_SEND_FAILURE_RECORD}"
if grep -q '^audit|' "${SESSION_SEND_FAILURE_RECORD}"; then
  echo "Detached session send wrote an audit record before transport delivery succeeded" >&2
  exit 1
fi
if grep -q '/proc/1/fd/0' "${SESSION_SEND_FAILURE_RECORD}"; then
  echo "Detached session send fell back to PID 1 stdin instead of failing closed" >&2
  exit 1
fi
if ! grep -q '/state/tmp/workcell/session-stdin' "${SESSION_SEND_FAILURE_RECORD}"; then
  echo "Detached session send stopped targeting the runtime-user-owned FIFO path" >&2
  exit 1
fi

session_send_success_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    RECORD_FILE="$2"
    COLIMA_STATE_ROOT="$3"
    PROFILE_DIR="${COLIMA_STATE_ROOT}/wcl-detached-fixture"
    RECORD_PATH="${PROFILE_DIR}/sessions/detached-fixture.json"
    SESSION_AUDIT_DIR="${PROFILE_DIR}/session-audit.detached-fixture"
    HOST_DOCKER_BIN="/bin/false"
    mkdir -p "${PROFILE_DIR}/sessions" "${SESSION_AUDIT_DIR}"
    cat >"${RECORD_PATH}" <<EOF_JSON
{
  "version": 1,
  "session_id": "detached-fixture",
  "profile": "wcl-detached-fixture",
  "agent": "codex",
  "mode": "strict",
  "status": "running",
  "live_status": "running",
  "workspace": "/tmp/detached-fixture-workspace",
  "container_name": "workcell-session-fixture",
  "monitor_pid": "4242",
  "session_audit_dir": "${SESSION_AUDIT_DIR}",
  "started_at": "2026-04-08T14:00:00Z",
  "current_assurance": "managed-mutable",
  "initial_assurance": "managed-mutable"
}
EOF_JSON
    resolve_host_tool() { printf "/bin/false\n"; }
    sanitize_host_docker_env() { :; }
    session_monitor_pid_is_live() { return 0; }
    load_session_runtime_metadata() {
      SESSION_META_PROFILE="wcl-detached-fixture"
      SESSION_META_TARGET_KIND="local_vm"
      SESSION_META_TARGET_PROVIDER="colima"
      SESSION_META_TARGET_ID="wcl-detached-fixture"
      SESSION_META_TARGET_ASSURANCE_CLASS="strict"
      SESSION_META_RUNTIME_API="docker"
      SESSION_META_WORKSPACE_TRANSPORT="workspace-mount"
      SESSION_META_WORKSPACE="/tmp/detached-fixture-workspace"
      SESSION_META_WORKSPACE_ORIGIN="/tmp/detached-fixture-workspace"
      SESSION_META_WORKTREE_PATH="/tmp/detached-fixture-workspace"
      SESSION_META_CONTAINER_NAME="workcell-session-fixture"
      SESSION_META_MONITOR_PID="4242"
      SESSION_META_STATUS="running"
      SESSION_META_LIVE_STATUS="running"
      SESSION_META_CURRENT_ASSURANCE="managed-mutable"
    }
    append_session_control_audit_record() {
      printf "audit|%s|%s|%s|%s\n" "$1" "$2" "$3" "$4" >>"${RECORD_FILE}"
    }
    run_profile_docker_command() {
      local profile="$1"
      shift
      printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
      case "$1" in
        inspect)
          printf "running\n"
          ;;
      esac
    }
    session_send_main --id detached-fixture --no-newline --message beta
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_SEND_SUCCESS_RECORD}" "${DETACHED_STATE_DIR}/session-send.success.root"
)"
grep -q '^session_id=detached-fixture$' <<<"${session_send_success_output}"
grep -q '^sent_bytes=4$' <<<"${session_send_success_output}"
grep -q '^status=running$' <<<"${session_send_success_output}"
grep -q '^live_status=running$' <<<"${session_send_success_output}"
grep -q '^control_mode=detached$' <<<"${session_send_success_output}"
grep -q '^target_summary=local_vm/colima/wcl-detached-fixture$' <<<"${session_send_success_output}"
grep -q '^workspace_transport=workspace-mount$' <<<"${session_send_success_output}"
grep -q '^display_workspace=/tmp/detached-fixture-workspace$' <<<"${session_send_success_output}"
grep -q '^display_worktree=/tmp/detached-fixture-workspace$' <<<"${session_send_success_output}"
grep -q '^display_git_branch=none$' <<<"${session_send_success_output}"
grep -q '^assurance=managed-mutable$' <<<"${session_send_success_output}"
grep -q '^transport|wcl-detached-fixture|exec --user ' "${SESSION_SEND_SUCCESS_RECORD}"
if grep -q '/proc/1/fd/0' "${SESSION_SEND_SUCCESS_RECORD}"; then
  echo "Detached session send still contains the PID 1 stdin fallback on the success path" >&2
  exit 1
fi
first_send_record="$(sed -n '1p' "${SESSION_SEND_SUCCESS_RECORD}")"
second_send_record="$(sed -n '2p' "${SESSION_SEND_SUCCESS_RECORD}")"
third_send_record="$(sed -n '3p' "${SESSION_SEND_SUCCESS_RECORD}")"
if [[ "${first_send_record}" != transport\|*inspect* ]]; then
  echo "Detached session send did not preflight the live detached container before delivery" >&2
  exit 1
fi
if [[ "${second_send_record}" != transport\|*exec* ]]; then
  echo "Detached session send did not deliver the payload before auditing it" >&2
  exit 1
fi
if [[ "${third_send_record}" != audit\|* ]]; then
  echo "Detached session send did not append the audit record after delivery" >&2
  exit 1
fi

set +e
bash -lc '
  set -euo pipefail
  source "$1"
  trap - EXIT
  RECORD_FILE="$2"
  HOST_DOCKER_BIN="/bin/false"
  resolve_host_tool() { printf "/bin/false\n"; }
  sanitize_host_docker_env() { :; }
  load_session_runtime_metadata() {
    SESSION_META_PROFILE="wcl-detached-fixture"
    SESSION_META_CONTAINER_NAME="workcell-session-fixture"
    SESSION_META_MONITOR_PID="4242"
    SESSION_META_STATUS="stopped"
    SESSION_META_LIVE_STATUS="stopped"
  }
  append_session_control_audit_record() {
    printf "audit|%s|%s|%s|%s\n" "$1" "$2" "$3" "$4" >>"${RECORD_FILE}"
  }
  run_profile_docker_command() {
    printf "unexpected-transport\n" >>"${RECORD_FILE}"
    return 0
  }
  session_send_main --id detached-fixture --message gamma
' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_SEND_STOPPED_RECORD}" >/dev/null 2>&1
session_send_stopped_status=$?
set -e
if [[ "${session_send_stopped_status}" -eq 0 ]]; then
  echo "Detached session send unexpectedly steered a stopped session record" >&2
  exit 1
fi
if [[ -f "${SESSION_SEND_STOPPED_RECORD}" ]] && grep -q . "${SESSION_SEND_STOPPED_RECORD}"; then
  echo "Detached session send touched transport or audit state for a stopped record" >&2
  exit 1
fi

SESSION_SEND_UNATTACHED_RECORD="${DETACHED_STATE_DIR}/session-send.unattached.record"
set +e
bash -lc '
  set -euo pipefail
  source "$1"
  trap - EXIT
  RECORD_FILE="$2"
  HOST_DOCKER_BIN="/bin/false"
  resolve_host_tool() { printf "/bin/false\n"; }
  sanitize_host_docker_env() { :; }
  load_session_runtime_metadata() {
    SESSION_META_PROFILE="wcl-detached-fixture"
    SESSION_META_CONTAINER_NAME="workcell-session-fixture"
    SESSION_META_MONITOR_PID=""
    SESSION_META_STATUS="running"
    SESSION_META_LIVE_STATUS="running"
  }
  append_session_control_audit_record() {
    printf "audit|%s|%s|%s|%s\n" "$1" "$2" "$3" "$4" >>"${RECORD_FILE}"
  }
  run_profile_docker_command() {
    printf "unexpected-transport\n" >>"${RECORD_FILE}"
    return 0
  }
  session_send_main --id detached-fixture --message delta
' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_SEND_UNATTACHED_RECORD}" >/dev/null 2>&1
session_send_unattached_status=$?
set -e
if [[ "${session_send_unattached_status}" -eq 0 ]]; then
  echo "Detached session send unexpectedly steered a session without detached host provenance" >&2
  exit 1
fi
if [[ -f "${SESSION_SEND_UNATTACHED_RECORD}" ]] && grep -q . "${SESSION_SEND_UNATTACHED_RECORD}"; then
  echo "Detached session send touched transport or audit state without detached host provenance" >&2
  exit 1
fi

SESSION_SEND_DEAD_MONITOR_RECORD="${DETACHED_STATE_DIR}/session-send.dead-monitor.record"
set +e
bash -lc '
  set -euo pipefail
  source "$1"
  trap - EXIT
  RECORD_FILE="$2"
  HOST_DOCKER_BIN="/bin/false"
  resolve_host_tool() { printf "/bin/false\n"; }
  sanitize_host_docker_env() { :; }
  session_monitor_pid_is_live() { return 1; }
  load_session_runtime_metadata() {
    SESSION_META_PROFILE="wcl-detached-fixture"
    SESSION_META_CONTAINER_NAME="workcell-session-fixture"
    SESSION_META_MONITOR_PID="4242"
    SESSION_META_STATUS="running"
    SESSION_META_LIVE_STATUS="running"
  }
  append_session_control_audit_record() {
    printf "audit|%s|%s|%s|%s\n" "$1" "$2" "$3" "$4" >>"${RECORD_FILE}"
  }
  run_profile_docker_command() {
    printf "unexpected-transport\n" >>"${RECORD_FILE}"
    return 0
  }
  session_send_main --id detached-fixture --message epsilon
' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_SEND_DEAD_MONITOR_RECORD}" >/dev/null 2>&1
session_send_dead_monitor_status=$?
set -e
if [[ "${session_send_dead_monitor_status}" -eq 0 ]]; then
  echo "Detached session send unexpectedly steered a session with a dead detached monitor" >&2
  exit 1
fi
if [[ -f "${SESSION_SEND_DEAD_MONITOR_RECORD}" ]] && grep -q . "${SESSION_SEND_DEAD_MONITOR_RECORD}"; then
  echo "Detached session send touched transport or audit state with a dead detached monitor" >&2
  exit 1
fi

SESSION_ATTACH_STOPPED_RECORD="${DETACHED_STATE_DIR}/session-attach.stopped.record"
SESSION_ATTACH_STOPPED_STATE_ROOT="${DETACHED_STATE_DIR}/session-attach.stopped.state-root"
mkdir -p "${SESSION_ATTACH_STOPPED_STATE_ROOT}/wcl-detached-fixture/sessions"
cat >"${SESSION_ATTACH_STOPPED_STATE_ROOT}/wcl-detached-fixture/sessions/detached-fixture.json" <<EOF_JSON
{
  "version": 1,
  "session_id": "detached-fixture",
  "profile": "wcl-detached-fixture",
  "agent": "codex",
  "mode": "strict",
  "status": "running",
  "live_status": "running",
  "workspace": "/tmp/detached-fixture-workspace",
  "container_name": "workcell-session-fixture",
  "monitor_pid": "4242",
  "session_audit_dir": "/tmp/detached-fixture-audit",
  "started_at": "2026-04-08T14:00:00Z"
}
EOF_JSON
set +e
bash -lc '
  set -euo pipefail
  source "$1"
  trap - EXIT
  RECORD_FILE="$2"
  WORKCELL_STATE_ROOT="$3"
  COLIMA_STATE_ROOT="$3"
  HOST_DOCKER_BIN="/bin/false"
  resolve_host_tool() { printf "/bin/false\n"; }
  sanitize_host_docker_env() { :; }
  load_session_runtime_metadata() {
    SESSION_META_PROFILE="wcl-detached-fixture"
    SESSION_META_CONTAINER_NAME="workcell-session-fixture"
    SESSION_META_MONITOR_PID="4242"
    SESSION_META_STATUS="running"
    SESSION_META_LIVE_STATUS="running"
  }
  append_session_control_audit_record() {
    printf "audit|%s|%s|%s|%s\n" "$1" "$2" "$3" "$4" >>"${RECORD_FILE}"
  }
  run_profile_docker_command() {
    local profile="$1"
    shift
    printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
    case "$1" in
      inspect)
        printf "stopped\n"
        ;;
      *)
        return 1
        ;;
    esac
  }
  session_attach_main --id detached-fixture
' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_ATTACH_STOPPED_RECORD}" "${SESSION_ATTACH_STOPPED_STATE_ROOT}" >/dev/null 2>&1
session_attach_stopped_status=$?
set -e
if [[ "${session_attach_stopped_status}" -eq 0 ]]; then
  echo "Detached session attach unexpectedly attached a stopped session" >&2
  exit 1
fi
if [[ -f "${SESSION_ATTACH_STOPPED_RECORD}" ]] && grep -q '^audit|' "${SESSION_ATTACH_STOPPED_RECORD}"; then
  echo "Detached session attach wrote an audit record before confirming a live container" >&2
  exit 1
fi
if [[ -f "${SESSION_ATTACH_STOPPED_RECORD}" ]] && grep -q 'attach ' "${SESSION_ATTACH_STOPPED_RECORD}"; then
  echo "Detached session attach attempted a transport attach after live-state preflight failed" >&2
  exit 1
fi

SESSION_ATTACH_FAILURE_RECORD="${DETACHED_STATE_DIR}/session-attach.failure.record"
SESSION_ATTACH_FAILURE_STATE_ROOT="${DETACHED_STATE_DIR}/session-attach.failure.state-root"
mkdir -p "${SESSION_ATTACH_FAILURE_STATE_ROOT}/wcl-detached-fixture/sessions"
cat >"${SESSION_ATTACH_FAILURE_STATE_ROOT}/wcl-detached-fixture/sessions/detached-fixture.json" <<EOF_JSON
{
  "version": 1,
  "session_id": "detached-fixture",
  "profile": "wcl-detached-fixture",
  "agent": "codex",
  "mode": "strict",
  "status": "running",
  "live_status": "running",
  "workspace": "/tmp/detached-fixture-workspace",
  "container_name": "workcell-session-fixture",
  "monitor_pid": "4242",
  "session_audit_dir": "/tmp/detached-fixture-audit",
  "started_at": "2026-04-08T14:00:00Z"
}
EOF_JSON
set +e
bash -lc '
  set -euo pipefail
  source "$1"
  trap - EXIT
  RECORD_FILE="$2"
  WORKCELL_STATE_ROOT="$3"
  COLIMA_STATE_ROOT="$3"
  HOST_DOCKER_BIN="/bin/false"
  resolve_host_tool() { printf "/bin/false\n"; }
  sanitize_host_docker_env() { :; }
  session_monitor_pid_is_live() { return 0; }
  load_session_runtime_metadata() {
    SESSION_META_PROFILE="wcl-detached-fixture"
    SESSION_META_CONTAINER_NAME="workcell-session-fixture"
    SESSION_META_MONITOR_PID="4242"
    SESSION_META_STATUS="running"
    SESSION_META_LIVE_STATUS="running"
  }
  append_session_control_audit_record() {
    printf "audit|%s|%s|%s|%s\n" "$1" "$2" "$3" "$4" >>"${RECORD_FILE}"
  }
  run_profile_docker_command() {
    local profile="$1"
    shift
    printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
    case "$1" in
      inspect)
        printf "running\n"
        ;;
      attach)
        return 23
        ;;
      *)
        return 1
        ;;
    esac
  }
  session_attach_main --id detached-fixture --no-stdin
' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_ATTACH_FAILURE_RECORD}" "${SESSION_ATTACH_FAILURE_STATE_ROOT}" >/dev/null 2>&1
session_attach_failure_status=$?
set -e
if [[ "${session_attach_failure_status}" -ne 23 ]]; then
  echo "Detached session attach did not preserve the attach transport error" >&2
  exit 1
fi
grep -q '^audit|wcl-detached-fixture|detached-fixture|attach-attempt|' "${SESSION_ATTACH_FAILURE_RECORD}"
if grep -Eq '^audit\|wcl-detached-fixture\|detached-fixture\|attach\|' "${SESSION_ATTACH_FAILURE_RECORD}"; then
  echo "Detached session attach recorded a successful attach event after transport failure" >&2
  exit 1
fi

SESSION_STOP_STOPPED_RECORD="${DETACHED_STATE_DIR}/session-stop.stopped.record"
SESSION_STOP_STOPPED_STATE_ROOT="${DETACHED_STATE_DIR}/session-stop.stopped.state-root"
mkdir -p "${SESSION_STOP_STOPPED_STATE_ROOT}/wcl-detached-fixture/sessions"
cat >"${SESSION_STOP_STOPPED_STATE_ROOT}/wcl-detached-fixture/sessions/detached-fixture.json" <<EOF_JSON
{
  "version": 1,
  "session_id": "detached-fixture",
  "profile": "wcl-detached-fixture",
  "agent": "codex",
  "mode": "strict",
  "status": "running",
  "live_status": "running",
  "workspace": "/tmp/detached-fixture-workspace",
  "container_name": "workcell-session-fixture",
  "monitor_pid": "4242",
  "session_audit_dir": "/tmp/detached-fixture-audit",
  "started_at": "2026-04-08T14:00:00Z"
}
EOF_JSON
set +e
bash -lc '
  set -euo pipefail
  source "$1"
  trap - EXIT
  RECORD_FILE="$2"
  WORKCELL_STATE_ROOT="$3"
  COLIMA_STATE_ROOT="$3"
  HOST_DOCKER_BIN="/bin/false"
  resolve_host_tool() { printf "/bin/false\n"; }
  sanitize_host_docker_env() { :; }
  load_session_runtime_metadata() {
    SESSION_META_PROFILE="wcl-detached-fixture"
    SESSION_META_CONTAINER_NAME="workcell-session-fixture"
    SESSION_META_MONITOR_PID="4242"
    SESSION_META_STATUS="running"
    SESSION_META_LIVE_STATUS="running"
  }
  append_session_control_audit_record() {
    printf "audit|%s|%s|%s|%s\n" "$1" "$2" "$3" "$4" >>"${RECORD_FILE}"
  }
  write_session_record() {
    printf "record|%s|%s\n" "$1" "$2" >>"${RECORD_FILE}"
  }
  run_profile_docker_command() {
    local profile="$1"
    shift
    printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
    case "$1" in
      inspect)
        printf "stopped\n"
        ;;
      *)
        return 1
        ;;
    esac
  }
  session_stop_main --id detached-fixture
' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_STOP_STOPPED_RECORD}" "${SESSION_STOP_STOPPED_STATE_ROOT}" >/dev/null 2>&1
session_stop_stopped_status=$?
set -e
if [[ "${session_stop_stopped_status}" -eq 0 ]]; then
  echo "Detached session stop unexpectedly signaled a stopped session" >&2
  exit 1
fi
if [[ -f "${SESSION_STOP_STOPPED_RECORD}" ]] && grep -Eq '^(audit|record)\|' "${SESSION_STOP_STOPPED_RECORD}"; then
  echo "Detached session stop mutated audit or record state before confirming a live container" >&2
  exit 1
fi

SESSION_STOP_DEAD_MONITOR_RECORD="${DETACHED_STATE_DIR}/session-stop.dead-monitor.record"
SESSION_STOP_DEAD_MONITOR_AUDIT_DIR="${DETACHED_STATE_DIR}/session-stop.dead-monitor.audit"
SESSION_STOP_DEAD_MONITOR_STATE_ROOT="${DETACHED_STATE_DIR}/session-stop.dead-monitor.state-root"
mkdir -p "${SESSION_STOP_DEAD_MONITOR_AUDIT_DIR}"
mkdir -p "${SESSION_STOP_DEAD_MONITOR_STATE_ROOT}/wcl-detached-fixture/sessions"
cat >"${SESSION_STOP_DEAD_MONITOR_STATE_ROOT}/wcl-detached-fixture/sessions/detached-fixture.json" <<EOF_JSON
{
  "version": 1,
  "session_id": "detached-fixture",
  "profile": "wcl-detached-fixture",
  "agent": "codex",
  "mode": "strict",
  "status": "running",
  "live_status": "running",
  "workspace": "/tmp/detached-fixture-workspace",
  "container_name": "workcell-session-fixture",
  "monitor_pid": "4242",
  "session_audit_dir": "${SESSION_STOP_DEAD_MONITOR_AUDIT_DIR}",
  "started_at": "2026-04-08T14:00:00Z"
}
EOF_JSON
stop_dead_monitor_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    RECORD_FILE="$2"
    AUDIT_DIR="$3"
    WORKCELL_STATE_ROOT="$4"
    COLIMA_STATE_ROOT="$4"
    HOST_DOCKER_BIN="/bin/false"
    LOAD_COUNT=0
    resolve_host_tool() { printf "/bin/false\n"; }
    sanitize_host_docker_env() { :; }
    resolve_host_output_candidate() { printf "%s\n" "$1"; }
    exit() { return "${1:-0}"; }
    session_monitor_pid_is_live() { return 1; }
    session_container_exit_code() { printf "1\n"; }
    load_session_runtime_metadata() {
      LOAD_COUNT=$((LOAD_COUNT + 1))
      SESSION_META_PROFILE="wcl-detached-fixture"
      SESSION_META_CONTAINER_NAME="workcell-session-fixture"
      SESSION_META_MONITOR_PID="4242"
      SESSION_META_STATUS="running"
      SESSION_META_LIVE_STATUS="running"
      SESSION_META_CURRENT_ASSURANCE="managed-mutable"
      SESSION_META_SESSION_AUDIT_DIR="${AUDIT_DIR}"
    }
    append_session_control_audit_record() {
      printf "audit|%s|%s|%s|%s\n" "$1" "$2" "$3" "$4" >>"${RECORD_FILE}"
    }
    write_session_record() {
      printf "record|%s|%s|%s|%s\n" "$1" "$2" "$3" "$4" >>"${RECORD_FILE}"
    }
    run_profile_docker_command() {
      local profile="$1"
      shift
      printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
      case "$1 $2" in
        "inspect "*)
          printf "running\n"
          ;;
        "stop "* | "network ls")
          return 0
          ;;
        *)
          return 1
          ;;
      esac
    }
    session_stop_main --id detached-fixture
    if [[ -e "$(session_stop_request_marker_path "${AUDIT_DIR}")" ]]; then
      printf "marker=present\n"
    else
      printf "marker=cleared\n"
    fi
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_STOP_DEAD_MONITOR_RECORD}" "${SESSION_STOP_DEAD_MONITOR_AUDIT_DIR}" "${SESSION_STOP_DEAD_MONITOR_STATE_ROOT}"
)"
grep -q '^session_id=detached-fixture$' <<<"${stop_dead_monitor_output}"
grep -q '^stop_requested=1$' <<<"${stop_dead_monitor_output}"
grep -q '^marker=cleared$' <<<"${stop_dead_monitor_output}"
grep -q '^audit|wcl-detached-fixture|detached-fixture|stop-request|' "${SESSION_STOP_DEAD_MONITOR_RECORD}"
grep -q '^audit|wcl-detached-fixture|detached-fixture|exit|source=host-stop-fallback' "${SESSION_STOP_DEAD_MONITOR_RECORD}"
grep -q '^record|.*/detached-fixture\.json|status=exited|live_status=stopped|observed_at=' "${SESSION_STOP_DEAD_MONITOR_RECORD}"
# A session without a proxy network gets no proxy cleanup.
if grep -q '|rm -f wc-egress-\||network rm wc-' "${SESSION_STOP_DEAD_MONITOR_RECORD}"; then
  echo "Detached session stop removed egress proxy resources for a session that had none" >&2
  exit 1
fi

# With the monitor dead, the stop command saves the deny log and removes the
# proxy sidecar and network, whether the container is still running (fallback
# finalize) or already stopped (stopped-container finalize).
for stop_proxy_state in running stopped; do
  SESSION_STOP_DEAD_PROXY_RECORD="${DETACHED_STATE_DIR}/session-stop.dead-proxy-${stop_proxy_state}.record"
  SESSION_STOP_DEAD_PROXY_AUDIT_DIR="${DETACHED_STATE_DIR}/session-stop.dead-proxy-${stop_proxy_state}.audit"
  SESSION_STOP_DEAD_PROXY_STATE_ROOT="${DETACHED_STATE_DIR}/session-stop.dead-proxy-${stop_proxy_state}.state-root"
  mkdir -p "${SESSION_STOP_DEAD_PROXY_AUDIT_DIR}" "${SESSION_STOP_DEAD_PROXY_STATE_ROOT}/wcl-detached-fixture/sessions"
  sed "s|${SESSION_STOP_DEAD_MONITOR_AUDIT_DIR}|${SESSION_STOP_DEAD_PROXY_AUDIT_DIR}|" \
    "${SESSION_STOP_DEAD_MONITOR_STATE_ROOT}/wcl-detached-fixture/sessions/detached-fixture.json" \
    >"${SESSION_STOP_DEAD_PROXY_STATE_ROOT}/wcl-detached-fixture/sessions/detached-fixture.json"
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    RECORD_FILE="$2"
    AUDIT_DIR="$3"
    WORKCELL_STATE_ROOT="$4"
    COLIMA_STATE_ROOT="$4"
    CONTAINER_STATE="$5"
    HOST_DOCKER_BIN="/bin/false"
    resolve_host_tool() { printf "/bin/false\n"; }
    sanitize_host_docker_env() { :; }
    resolve_host_output_candidate() { printf "%s\n" "$1"; }
    exit() { return "${1:-0}"; }
    session_monitor_pid_is_live() { return 1; }
    session_container_exit_code() { printf "1\n"; }
    load_session_runtime_metadata() {
      SESSION_META_PROFILE="wcl-detached-fixture"
      SESSION_META_CONTAINER_NAME="workcell-session-fixture"
      SESSION_META_MONITOR_PID="4242"
      SESSION_META_STATUS="running"
      SESSION_META_LIVE_STATUS="running"
      SESSION_META_CURRENT_ASSURANCE="managed-mutable"
      SESSION_META_SESSION_AUDIT_DIR="${AUDIT_DIR}"
    }
    append_session_control_audit_record() { :; }
    write_session_record() { :; }
    run_profile_docker_command() {
      local profile="$1"
      shift
      printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
      case "$1 $2" in
        "inspect "*) printf "%s\n" "${CONTAINER_STATE}" ;;
        "network ls") printf "wc-detached-fixture\n" ;;
        "stop "* | "logs "* | "rm "* | "network rm") return 0 ;;
        *) return 1 ;;
      esac
    }
    session_stop_main --id detached-fixture >/dev/null
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_STOP_DEAD_PROXY_RECORD}" "${SESSION_STOP_DEAD_PROXY_AUDIT_DIR}" \
    "${SESSION_STOP_DEAD_PROXY_STATE_ROOT}" "${stop_proxy_state}" 2>/dev/null
  for expected in 'logs wc-egress-detached-fixture' 'rm -f wc-egress-detached-fixture' 'network rm wc-detached-fixture'; do
    grep -q "^transport|wcl-detached-fixture|${expected}\$" "${SESSION_STOP_DEAD_PROXY_RECORD}" || {
      echo "Detached session stop with a dead monitor (container ${stop_proxy_state}) skipped: ${expected}" >&2
      exit 1
    }
  done
done

# A failed network listing is not proof that no proxy exists: the stop fails
# and removes nothing rather than leaving a sidecar behind silently.
SESSION_STOP_DEAD_PROXY_LOOKUP_RECORD="${DETACHED_STATE_DIR}/session-stop.dead-proxy-lookup.record"
SESSION_STOP_DEAD_PROXY_LOOKUP_AUDIT_DIR="${DETACHED_STATE_DIR}/session-stop.dead-proxy-lookup.audit"
SESSION_STOP_DEAD_PROXY_LOOKUP_STATE_ROOT="${DETACHED_STATE_DIR}/session-stop.dead-proxy-lookup.state-root"
mkdir -p "${SESSION_STOP_DEAD_PROXY_LOOKUP_AUDIT_DIR}" "${SESSION_STOP_DEAD_PROXY_LOOKUP_STATE_ROOT}/wcl-detached-fixture/sessions"
sed "s|${SESSION_STOP_DEAD_MONITOR_AUDIT_DIR}|${SESSION_STOP_DEAD_PROXY_LOOKUP_AUDIT_DIR}|" \
  "${SESSION_STOP_DEAD_MONITOR_STATE_ROOT}/wcl-detached-fixture/sessions/detached-fixture.json" \
  >"${SESSION_STOP_DEAD_PROXY_LOOKUP_STATE_ROOT}/wcl-detached-fixture/sessions/detached-fixture.json"
set +e
stop_dead_proxy_lookup_stderr="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    RECORD_FILE="$2"
    AUDIT_DIR="$3"
    WORKCELL_STATE_ROOT="$4"
    COLIMA_STATE_ROOT="$4"
    HOST_DOCKER_BIN="/bin/false"
    resolve_host_tool() { printf "/bin/false\n"; }
    sanitize_host_docker_env() { :; }
    resolve_host_output_candidate() { printf "%s\n" "$1"; }
    session_monitor_pid_is_live() { return 1; }
    session_container_exit_code() { printf "1\n"; }
    load_session_runtime_metadata() {
      SESSION_META_PROFILE="wcl-detached-fixture"
      SESSION_META_CONTAINER_NAME="workcell-session-fixture"
      SESSION_META_MONITOR_PID="4242"
      SESSION_META_STATUS="running"
      SESSION_META_LIVE_STATUS="running"
      SESSION_META_CURRENT_ASSURANCE="managed-mutable"
      SESSION_META_SESSION_AUDIT_DIR="${AUDIT_DIR}"
    }
    append_session_control_audit_record() { :; }
    write_session_record() { :; }
    run_profile_docker_command() {
      local profile="$1"
      shift
      printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
      case "$1 $2" in
        "inspect "*) printf "running\n" ;;
        "stop "*) return 0 ;;
        *) return 1 ;;
      esac
    }
    session_stop_main --id detached-fixture >/dev/null
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_STOP_DEAD_PROXY_LOOKUP_RECORD}" "${SESSION_STOP_DEAD_PROXY_LOOKUP_AUDIT_DIR}" \
    "${SESSION_STOP_DEAD_PROXY_LOOKUP_STATE_ROOT}" 2>&1 >/dev/null
)"
stop_dead_proxy_lookup_status=$?
set -e
if [[ "${stop_dead_proxy_lookup_status}" -eq 0 ]]; then
  echo "Detached session stop reported success although the proxy network lookup failed" >&2
  exit 1
fi
grep -q 'could not list networks to find the egress proxy of detached-fixture' <<<"${stop_dead_proxy_lookup_stderr}"
if grep -q '|rm -f wc-egress-\||network rm wc-' "${SESSION_STOP_DEAD_PROXY_LOOKUP_RECORD}"; then
  echo "Detached session stop removed proxy resources after a failed network lookup" >&2
  exit 1
fi

SESSION_STOP_ALREADY_STOPPED_RECORD="${DETACHED_STATE_DIR}/session-stop.already-stopped.record"
SESSION_STOP_ALREADY_STOPPED_AUDIT_DIR="${DETACHED_STATE_DIR}/session-stop.already-stopped.audit"
SESSION_STOP_ALREADY_STOPPED_STATE_ROOT="${DETACHED_STATE_DIR}/session-stop.already-stopped.state-root"
mkdir -p "${SESSION_STOP_ALREADY_STOPPED_AUDIT_DIR}"
mkdir -p "${SESSION_STOP_ALREADY_STOPPED_STATE_ROOT}/wcl-detached-fixture/sessions"
cat >"${SESSION_STOP_ALREADY_STOPPED_STATE_ROOT}/wcl-detached-fixture/sessions/detached-fixture.json" <<EOF_JSON
{
  "version": 1,
  "session_id": "detached-fixture",
  "profile": "wcl-detached-fixture",
  "agent": "codex",
  "mode": "strict",
  "status": "stopping",
  "live_status": "stopping",
  "workspace": "/tmp/detached-fixture-workspace",
  "container_name": "workcell-session-fixture",
  "monitor_pid": "4242",
  "session_audit_dir": "${SESSION_STOP_ALREADY_STOPPED_AUDIT_DIR}",
  "started_at": "2026-04-08T14:00:00Z"
}
EOF_JSON
stop_already_stopped_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    RECORD_FILE="$2"
    AUDIT_DIR="$3"
    WORKCELL_STATE_ROOT="$4"
    COLIMA_STATE_ROOT="$4"
    HOST_DOCKER_BIN="/bin/false"
    resolve_host_tool() { printf "/bin/false\n"; }
    sanitize_host_docker_env() { :; }
    resolve_host_output_candidate() { printf "%s\n" "$1"; }
    exit() { return "${1:-0}"; }
    session_monitor_pid_is_live() { return 1; }
    session_container_exit_code() { printf "1\n"; }
    load_session_runtime_metadata() {
      SESSION_META_PROFILE="wcl-detached-fixture"
      SESSION_META_CONTAINER_NAME="workcell-session-fixture"
      SESSION_META_MONITOR_PID="4242"
      SESSION_META_STATUS="stopping"
      SESSION_META_LIVE_STATUS="stopping"
      SESSION_META_CURRENT_ASSURANCE="managed-mutable"
      SESSION_META_SESSION_AUDIT_DIR="${AUDIT_DIR}"
    }
    append_session_control_audit_record() {
      printf "audit|%s|%s|%s|%s\n" "$1" "$2" "$3" "$4" >>"${RECORD_FILE}"
    }
    write_session_record() {
      printf "record|%s|%s|%s|%s\n" "$1" "$2" "$3" "$4" >>"${RECORD_FILE}"
    }
    run_profile_docker_command() {
      local profile="$1"
      shift
      printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
      case "$1 $2" in
        "inspect "*)
          printf "stopped\n"
          ;;
        "network ls")
          return 0
          ;;
        *)
          return 1
          ;;
      esac
    }
    session_stop_main --id detached-fixture
    if [[ -e "$(session_stop_request_marker_path "${AUDIT_DIR}")" ]]; then
      printf "marker=present\n"
    else
      printf "marker=cleared\n"
    fi
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_STOP_ALREADY_STOPPED_RECORD}" "${SESSION_STOP_ALREADY_STOPPED_AUDIT_DIR}" "${SESSION_STOP_ALREADY_STOPPED_STATE_ROOT}"
)"
grep -q '^session_id=detached-fixture$' <<<"${stop_already_stopped_output}"
grep -q '^stop_requested=1$' <<<"${stop_already_stopped_output}"
grep -q '^marker=cleared$' <<<"${stop_already_stopped_output}"
grep -q '^audit|wcl-detached-fixture|detached-fixture|stop-request|' "${SESSION_STOP_ALREADY_STOPPED_RECORD}"
grep -q '^audit|wcl-detached-fixture|detached-fixture|exit|source=host-stop-fallback' "${SESSION_STOP_ALREADY_STOPPED_RECORD}"
grep -q '^record|.*/detached-fixture\.json|status=exited|live_status=stopped|observed_at=' "${SESSION_STOP_ALREADY_STOPPED_RECORD}"
if grep -q '^transport|wcl-detached-fixture|stop ' "${SESSION_STOP_ALREADY_STOPPED_RECORD}"; then
  echo "Detached session stop tried to stop an already-stopped container during repair" >&2
  exit 1
fi

SESSION_STOP_ALREADY_STOPPED_RUNNING_RECORD="${DETACHED_STATE_DIR}/session-stop.already-stopped-running.record"
SESSION_STOP_ALREADY_STOPPED_RUNNING_AUDIT_DIR="${DETACHED_STATE_DIR}/session-stop.already-stopped-running.audit"
SESSION_STOP_ALREADY_STOPPED_RUNNING_STATE_ROOT="${DETACHED_STATE_DIR}/session-stop.already-stopped-running.state-root"
mkdir -p "${SESSION_STOP_ALREADY_STOPPED_RUNNING_AUDIT_DIR}"
mkdir -p "${SESSION_STOP_ALREADY_STOPPED_RUNNING_STATE_ROOT}/wcl-detached-fixture/sessions"
cat >"${SESSION_STOP_ALREADY_STOPPED_RUNNING_STATE_ROOT}/wcl-detached-fixture/sessions/detached-fixture.json" <<EOF_JSON
{
  "version": 1,
  "session_id": "detached-fixture",
  "profile": "wcl-detached-fixture",
  "agent": "codex",
  "mode": "strict",
  "status": "running",
  "live_status": "running",
  "workspace": "/tmp/detached-fixture-workspace",
  "container_name": "workcell-session-fixture",
  "monitor_pid": "4242",
  "session_audit_dir": "${SESSION_STOP_ALREADY_STOPPED_RUNNING_AUDIT_DIR}",
  "started_at": "2026-04-08T14:00:00Z"
}
EOF_JSON
stop_already_stopped_running_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    RECORD_FILE="$2"
    AUDIT_DIR="$3"
    WORKCELL_STATE_ROOT="$4"
    COLIMA_STATE_ROOT="$4"
    HOST_DOCKER_BIN="/bin/false"
    resolve_host_tool() { printf "/bin/false\n"; }
    sanitize_host_docker_env() { :; }
    resolve_host_output_candidate() { printf "%s\n" "$1"; }
    exit() { return "${1:-0}"; }
    session_monitor_pid_is_live() { return 0; }
    session_container_exit_code() { printf "1\n"; }
    load_session_runtime_metadata() {
      SESSION_META_PROFILE="wcl-detached-fixture"
      SESSION_META_CONTAINER_NAME="workcell-session-fixture"
      SESSION_META_MONITOR_PID="4242"
      SESSION_META_STATUS="running"
      SESSION_META_LIVE_STATUS="running"
      SESSION_META_CURRENT_ASSURANCE="managed-mutable"
      SESSION_META_SESSION_AUDIT_DIR="${AUDIT_DIR}"
    }
    append_session_control_audit_record() {
      printf "audit|%s|%s|%s|%s\n" "$1" "$2" "$3" "$4" >>"${RECORD_FILE}"
    }
    write_session_record() {
      printf "record|%s|%s|%s|%s\n" "$1" "$2" "$3" "$4" >>"${RECORD_FILE}"
    }
    run_profile_docker_command() {
      local profile="$1"
      shift
      printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
      case "$1 $2" in
        "inspect "*)
          printf "stopped\n"
          ;;
        "network ls")
          return 0
          ;;
        *)
          return 1
          ;;
      esac
    }
    session_stop_main --id detached-fixture
    if [[ -e "$(session_stop_request_marker_path "${AUDIT_DIR}")" ]]; then
      printf "marker=present\n"
    else
      printf "marker=cleared\n"
    fi
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_STOP_ALREADY_STOPPED_RUNNING_RECORD}" "${SESSION_STOP_ALREADY_STOPPED_RUNNING_AUDIT_DIR}" "${SESSION_STOP_ALREADY_STOPPED_RUNNING_STATE_ROOT}"
)"
grep -q '^session_id=detached-fixture$' <<<"${stop_already_stopped_running_output}"
grep -q '^stop_requested=1$' <<<"${stop_already_stopped_running_output}"
grep -q '^marker=cleared$' <<<"${stop_already_stopped_running_output}"
if grep -q '^audit|' "${SESSION_STOP_ALREADY_STOPPED_RUNNING_RECORD}"; then
  echo "Detached session stop should not append fallback audit records when the monitor is still live" >&2
  exit 1
fi
if grep -q '^transport|wcl-detached-fixture|stop ' "${SESSION_STOP_ALREADY_STOPPED_RUNNING_RECORD}"; then
  echo "Detached session stop tried to stop an already-stopped running-status container while the monitor was still live" >&2
  exit 1
fi

SESSION_DELETE_CLEANUP_RECORD="${DETACHED_STATE_DIR}/session-delete.cleanup.record"
SESSION_DELETE_CLEANUP_ROOT="${DETACHED_STATE_DIR}/session-delete.cleanup.root"
session_delete_cleanup_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    COLIMA_STATE_ROOT="$2"
    RECORD_FILE="$3"
    PROFILE_DIR="${COLIMA_STATE_ROOT}/wcl-detached-fixture"
    RECORD_PATH="${PROFILE_DIR}/sessions/detached-fixture.json"
    DEBUG_LOG="${PROFILE_DIR}/detached.debug.log"
    FILE_TRACE_LOG="${PROFILE_DIR}/detached.file-trace.log"
    TRANSCRIPT_LOG="${PROFILE_DIR}/detached.transcript.log"
    SESSION_AUDIT_DIR="${PROFILE_DIR}/session-audit.detached-fixture"
    AUDIT_SEAL_PATH="${RECORD_PATH%.json}.audit-sig"
    mkdir -p "${PROFILE_DIR}/sessions"
    : >"${RECORD_FILE}"
    : >"${PROFILE_DIR}/docker.sock"
    mkdir -p "${SESSION_AUDIT_DIR}"
    printf "{\"version\":1}\n" >"${AUDIT_SEAL_PATH}"
    EGRESS_DENY_LOG="${RECORD_PATH%.json}.egress-deny.jsonl"
    printf "{\"host\":\"example.com\"}\n" >"${EGRESS_DENY_LOG}"
    cat >"${RECORD_PATH}" <<EOF_JSON
{
  "version": 1,
  "session_id": "detached-fixture",
  "profile": "wcl-detached-fixture",
  "agent": "codex",
  "mode": "strict",
  "status": "exited",
  "live_status": "stopped",
  "workspace": "/tmp/detached-fixture-workspace",
  "container_name": "workcell-session-fixture",
  "started_at": "2026-04-08T14:00:00Z"
}
EOF_JSON
    printf "debug\n" >"${DEBUG_LOG}"
    printf "trace\n" >"${FILE_TRACE_LOG}"
    printf "transcript\n" >"${TRANSCRIPT_LOG}"
    HOST_DOCKER_BIN="/bin/false"
    resolve_host_tool() { printf "/bin/false\n"; }
    sanitize_host_docker_env() { :; }
    revalidate_recorded_host_output_path() { printf "%s\n" "$1"; }
    load_session_runtime_metadata() {
      SESSION_META_PROFILE="wcl-detached-fixture"
      SESSION_META_CONTAINER_NAME="workcell-session-fixture"
      SESSION_META_STATUS="exited"
      SESSION_META_LIVE_STATUS="stopped"
      SESSION_META_DEBUG_LOG_PATH="${DEBUG_LOG}"
      SESSION_META_FILE_TRACE_LOG_PATH="${FILE_TRACE_LOG}"
      SESSION_META_SESSION_AUDIT_DIR="${SESSION_AUDIT_DIR}"
      SESSION_META_TRANSCRIPT_LOG_PATH="${TRANSCRIPT_LOG}"
    }
    run_profile_docker_command() {
      local profile="$1"
      shift
      printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
      case "$1" in
        inspect)
          printf "stopped\n"
          ;;
        rm)
          # Model the detached monitor removing the stopped container between
          # the delete inspection and rm.
          return 1
          ;;
        ps)
          return 0
          ;;
        network)
          # A proxy network outlived its session until the delete removes it.
          case "$2" in
            ls) [[ -e "${PROFILE_DIR}/proxy-network-removed" ]] || printf "wc-detached-fixture\n" ;;
            rm) : >"${PROFILE_DIR}/proxy-network-removed" ;;
          esac
          ;;
        *)
          return 1
          ;;
      esac
    }
    session_delete_main --id detached-fixture
    test ! -e "${RECORD_PATH}"
    test ! -e "${DEBUG_LOG}"
    test ! -e "${FILE_TRACE_LOG}"
    test ! -e "${SESSION_AUDIT_DIR}"
    test ! -e "${TRANSCRIPT_LOG}"
    test ! -e "${AUDIT_SEAL_PATH}"
    test ! -e "${EGRESS_DENY_LOG}"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_DELETE_CLEANUP_ROOT}" "${SESSION_DELETE_CLEANUP_RECORD}"
)"
grep -q '^session_id=detached-fixture$' <<<"${session_delete_cleanup_output}"
grep -q '^deleted=1$' <<<"${session_delete_cleanup_output}"
grep -q '^removed=record,container,egress_proxy,session_audit_dir,debug_log,file_trace_log,transcript_log,audit_seal,egress_deny_log$' <<<"${session_delete_cleanup_output}"
grep -q '^kept=none$' <<<"${session_delete_cleanup_output}"
grep -q '^missing=none$' <<<"${session_delete_cleanup_output}"
grep -q '^unavailable=none$' <<<"${session_delete_cleanup_output}"
grep -q '^transport|wcl-detached-fixture|inspect --format ' "${SESSION_DELETE_CLEANUP_RECORD}"
grep -q '^transport|wcl-detached-fixture|rm -f workcell-session-fixture$' "${SESSION_DELETE_CLEANUP_RECORD}"
grep -Fqx 'transport|wcl-detached-fixture|ps -a --format {{.Names}}' \
  "${SESSION_DELETE_CLEANUP_RECORD}"
grep -Fqx 'transport|wcl-detached-fixture|network rm wc-detached-fixture' "${SESSION_DELETE_CLEANUP_RECORD}"

SESSION_DELETE_MISSING_CONTAINER_RECORD="${DETACHED_STATE_DIR}/session-delete.missing-container.record"
session_delete_missing_container_state="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    RECORD_FILE="$2"
    : >"${RECORD_FILE}"
    run_profile_docker_command() {
      local profile="$1"
      shift
      printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
      case "$1" in
        inspect)
          printf "error: no such object: workcell-session-fixture\n" >&2
          return 1
          ;;
        ps)
          [[ "$*" == "ps -a --format {{.Names}}" ]]
          return
          ;;
        *)
          return 1
          ;;
      esac
    }
    session_container_state_for_delete wcl-detached-fixture workcell-session-fixture
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_DELETE_MISSING_CONTAINER_RECORD}"
)"
[[ "${session_delete_missing_container_state}" == "missing" ]]
grep -q '^transport|wcl-detached-fixture|inspect --format ' "${SESSION_DELETE_MISSING_CONTAINER_RECORD}"
grep -Fqx 'transport|wcl-detached-fixture|ps -a --format {{.Names}}' \
  "${SESSION_DELETE_MISSING_CONTAINER_RECORD}"

set +e
bash -lc '
  set -euo pipefail
  source "$1"
  trap - EXIT
  for inventory_case in exact exact_and_near whitespace empty_record trailing_blank one_character malformed; do
    run_profile_docker_command() {
      case "${inventory_case}" in
        exact) printf "workcell-session-fixture\n" ;;
        exact_and_near) printf "workcell-session-fixture\nworkcell-session-fixture-neighbor\n" ;;
        whitespace) printf " \n" ;;
        empty_record) printf "\n" ;;
        trailing_blank) printf "unrelated-container\n\n" ;;
        one_character) printf "a\n" ;;
        malformed) printf "valid-name\ninvalid/name\n" ;;
      esac
    }
    if session_container_absent_for_delete wcl-detached-fixture workcell-session-fixture; then
      echo "accepted unexpected inventory case: ${inventory_case}" >&2
      exit 1
    fi
  done
' _ "${WORKCELL_FUNCTIONS_COPY}"
session_delete_unexpected_inventory_status=$?
set -e
if [[ "${session_delete_unexpected_inventory_status}" -ne 0 ]]; then
  echo "session delete treated nonempty or malformed container inventory as proof of absence" >&2
  exit 1
fi

bash -lc '
  set -euo pipefail
  source "$1"
  trap - EXIT
  run_profile_docker_command() {
    printf "unrelated-container\nworkcell-session-fixture-neighbor\n"
  }
  session_container_absent_for_delete wcl-detached-fixture workcell-session-fixture
  session_container_absent_for_delete wcl-detached-fixture /workcell-session-fixture
' _ "${WORKCELL_FUNCTIONS_COPY}"

bash -lc '
  set -uo pipefail
  source "$1"
  trap - EXIT
  inventory_available=1
  run_profile_docker_command() {
    [[ "${inventory_available}" -eq 1 ]]
  }
  set +e
  session_container_absent_for_delete wcl-detached-fixture workcell-session-fixture
  inventory_status=$?
  [[ "${inventory_status}" -eq 0 ]]
  [[ "$-" != *e* ]]
  inventory_available=0
  session_container_absent_for_delete wcl-detached-fixture workcell-session-fixture
  inventory_status=$?
  [[ "${inventory_status}" -eq 1 ]]
  [[ "$-" != *e* ]]
' _ "${WORKCELL_FUNCTIONS_COPY}"

SESSION_DELETE_UNAVAILABLE_INVENTORY_RECORD="${DETACHED_STATE_DIR}/session-delete.unavailable-inventory.record"
set +e
bash -lc '
  set -euo pipefail
  source "$1"
  trap - EXIT
  RECORD_FILE="$2"
  : >"${RECORD_FILE}"
  run_profile_docker_command() {
    local profile="$1"
    shift
    printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
    case "$1" in
      inspect)
        printf "error: no such object: workcell-session-fixture\n" >&2
        return 1
        ;;
      ps)
        return 1
        ;;
      *)
        return 1
        ;;
    esac
  }
  session_container_state_for_delete wcl-detached-fixture workcell-session-fixture
' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_DELETE_UNAVAILABLE_INVENTORY_RECORD}" >/dev/null 2>&1
session_delete_unavailable_inventory_status=$?
set -e
if [[ "${session_delete_unavailable_inventory_status}" -eq 0 ]]; then
  echo "session delete treated an unavailable container inventory as proof of absence" >&2
  exit 1
fi
grep -Fqx 'transport|wcl-detached-fixture|ps -a --format {{.Names}}' \
  "${SESSION_DELETE_UNAVAILABLE_INVENTORY_RECORD}"

SESSION_DELETE_MISSING_INTEGRATION_ROOT="${DETACHED_STATE_DIR}/session-delete.missing-integration.root"
session_delete_missing_integration_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    COLIMA_STATE_ROOT="$2"
    PROFILE_DIR="${COLIMA_STATE_ROOT}/wcl-detached-fixture"
    RECORD_PATH="${PROFILE_DIR}/sessions/detached-fixture.json"
    AUDIT_SEAL_PATH="${RECORD_PATH%.json}.audit-sig"
    mkdir -p "${PROFILE_DIR}/sessions"
    : >"${PROFILE_DIR}/docker.sock"
    printf "{\"version\":1}\n" >"${AUDIT_SEAL_PATH}"
    cat >"${RECORD_PATH}" <<EOF_JSON
{"version":1,"session_id":"detached-fixture","profile":"wcl-detached-fixture","agent":"codex","mode":"strict","status":"exited","live_status":"stopped","workspace":"/tmp/detached-fixture-workspace","container_name":"workcell-session-fixture","started_at":"2026-04-08T14:00:00Z"}
EOF_JSON
    resolve_host_tool() { printf "/bin/false\n"; }
    sanitize_host_docker_env() { :; }
    revalidate_recorded_host_output_path() { printf "%s\n" "$1"; }
    load_session_runtime_metadata() {
      SESSION_META_PROFILE="wcl-detached-fixture"
      SESSION_META_CONTAINER_NAME="workcell-session-fixture"
      SESSION_META_STATUS="exited"
      SESSION_META_LIVE_STATUS="stopped"
      SESSION_META_SESSION_AUDIT_DIR=""
      SESSION_META_DEBUG_LOG_PATH=""
      SESSION_META_FILE_TRACE_LOG_PATH=""
      SESSION_META_TRANSCRIPT_LOG_PATH=""
    }
    run_profile_docker_command() {
      case "$2" in
        inspect)
          printf "error: no such object: workcell-session-fixture\n" >&2
          return 1
          ;;
        ps)
          return 0
          ;;
        network)
          return 0
          ;;
        *)
          return 1
          ;;
      esac
    }
    session_delete_main --id detached-fixture
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_DELETE_MISSING_INTEGRATION_ROOT}"
)"
grep -q '^deleted=1$' <<<"${session_delete_missing_integration_output}"
grep -q '^missing=container$' <<<"${session_delete_missing_integration_output}"
test ! -e "${SESSION_DELETE_MISSING_INTEGRATION_ROOT}/wcl-detached-fixture/sessions/detached-fixture.json"
test ! -e "${SESSION_DELETE_MISSING_INTEGRATION_ROOT}/wcl-detached-fixture/sessions/detached-fixture.audit-sig"

for inventory_outcome in exact slash_exact identifier unavailable; do
  SESSION_DELETE_RM_RACE_ROOT="${DETACHED_STATE_DIR}/session-delete.rm-race-${inventory_outcome}.root"
  set +e
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    COLIMA_STATE_ROOT="$2"
    inventory_outcome="$3"
    record_container_name="workcell-session-fixture"
    case "${inventory_outcome}" in
      slash_exact) record_container_name="/workcell-session-fixture" ;;
      identifier) record_container_name="60960d42abe11240abc082d91d806be0fdf5986da9dcb9aefb56695bfd45e104" ;;
    esac
    PROFILE_DIR="${COLIMA_STATE_ROOT}/wcl-detached-fixture"
    RECORD_PATH="${PROFILE_DIR}/sessions/detached-fixture.json"
    AUDIT_SEAL_PATH="${RECORD_PATH%.json}.audit-sig"
    PS_CALLED_PATH="${COLIMA_STATE_ROOT}/ps-called"
    mkdir -p "${PROFILE_DIR}/sessions"
    : >"${PROFILE_DIR}/docker.sock"
    printf "{\"version\":1}\n" >"${AUDIT_SEAL_PATH}"
    cat >"${RECORD_PATH}" <<EOF_JSON
{"version":1,"session_id":"detached-fixture","profile":"wcl-detached-fixture","agent":"codex","mode":"strict","status":"exited","live_status":"stopped","workspace":"/tmp/detached-fixture-workspace","container_name":"${record_container_name}","started_at":"2026-04-08T14:00:00Z"}
EOF_JSON
    resolve_host_tool() { printf "/bin/false\n"; }
    sanitize_host_docker_env() { :; }
    revalidate_recorded_host_output_path() { printf "%s\n" "$1"; }
    load_session_runtime_metadata() {
      SESSION_META_PROFILE="wcl-detached-fixture"
      SESSION_META_CONTAINER_NAME="${record_container_name}"
      SESSION_META_STATUS="exited"
      SESSION_META_LIVE_STATUS="stopped"
      SESSION_META_SESSION_AUDIT_DIR=""
      SESSION_META_DEBUG_LOG_PATH=""
      SESSION_META_FILE_TRACE_LOG_PATH=""
      SESSION_META_TRANSCRIPT_LOG_PATH=""
    }
    run_profile_docker_command() {
      case "$2" in
        inspect)
          printf "stopped\n"
          ;;
        rm)
          return 1
          ;;
        ps)
          if [[ "${inventory_outcome}" == "exact" || "${inventory_outcome}" == "slash_exact" ]]; then
            printf "workcell-session-fixture\n"
            return 0
          fi
          if [[ "${inventory_outcome}" == "identifier" ]]; then
            : >"${PS_CALLED_PATH}"
            return 0
          fi
          return 1
          ;;
        network)
          return 0
          ;;
        *)
          return 1
          ;;
      esac
    }
    session_delete_main --id detached-fixture
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_DELETE_RM_RACE_ROOT}" "${inventory_outcome}" >/dev/null 2>&1
  session_delete_rm_race_status=$?
  set -e
  if [[ "${session_delete_rm_race_status}" -eq 0 ]]; then
    echo "session delete accepted an unproved rm-race absence: ${inventory_outcome}" >&2
    exit 1
  fi
  test -f "${SESSION_DELETE_RM_RACE_ROOT}/wcl-detached-fixture/sessions/detached-fixture.json"
  test -f "${SESSION_DELETE_RM_RACE_ROOT}/wcl-detached-fixture/sessions/detached-fixture.audit-sig"
  if [[ "${inventory_outcome}" == "identifier" ]]; then
    test -f "${SESSION_DELETE_RM_RACE_ROOT}/ps-called"
  fi
done

SESSION_DELETE_COMPAT_RECORD="${DETACHED_STATE_DIR}/session-delete.compat.record"
SESSION_DELETE_COMPAT_ROOT="${DETACHED_STATE_DIR}/session-delete.compat.root"
session_delete_compat_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    FIXTURE_ROOT="$2"; RECORD_FILE="$3"
    WORKCELL_STATE_ROOT="${FIXTURE_ROOT}/workcell"; WORKCELL_TARGET_STATE_ROOT="${WORKCELL_STATE_ROOT}/targets"
    PROFILE_DIR="${FIXTURE_ROOT}/workcell/targets/local_compat/docker-desktop/wcl-detached-fixture"
    RECORD_PATH="${PROFILE_DIR}/sessions/detached-fixture.json"
    mkdir -p "${PROFILE_DIR}/sessions"
    cat >"${RECORD_PATH}" <<EOF_JSON
{"version":1,"session_id":"detached-fixture","profile":"wcl-detached-fixture","target_kind":"local_compat","target_provider":"docker-desktop","target_id":"desktop-linux","agent":"codex","mode":"strict","status":"exited","live_status":"stopped","workspace":"/tmp/detached-fixture-workspace","container_name":"workcell-session-fixture","started_at":"2026-04-08T14:00:00Z","finished_at":"2026-04-08T14:05:00Z","exit_status":"0","initial_assurance":"managed-mutable","final_assurance":"managed-mutable","workspace_control_plane":"masked"}
EOF_JSON
    FAKE_DOCKER_BIN="${FIXTURE_ROOT}/fake-docker"
    printf "#!/bin/sh\nexit 0\n" >"${FAKE_DOCKER_BIN}"
    chmod 0755 "${FAKE_DOCKER_BIN}"
    resolve_host_tool() { printf "%s\n" "${FAKE_DOCKER_BIN}"; }
    resolve_host_tool_optional() { printf "%s\n" "${FAKE_DOCKER_BIN}"; }
    sanitize_host_docker_env() { :; }
    docker_context_exists() { [[ "${HOST_DOCKER_BIN:-}" == "${FAKE_DOCKER_BIN}" ]]; }
    docker_context_is_healthy() { [[ "${HOST_DOCKER_BIN:-}" == "${FAKE_DOCKER_BIN}" ]]; }
    profile_docker_socket_path() { printf "unexpected-profile-socket-lookup\n" >>"${RECORD_FILE}"; return 99; }
    revalidate_recorded_host_output_path() { printf "%s\n" "$1"; }
    run_profile_docker_command() {
      local profile="$1"; shift
      printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
      case "$1" in inspect) printf "stopped\n" ;; rm) return 0 ;; network) return 0 ;; *) return 1 ;; esac
    }
    session_delete_main --id detached-fixture
    test ! -e "${RECORD_PATH}"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_DELETE_COMPAT_ROOT}" "${SESSION_DELETE_COMPAT_RECORD}"
)"
grep -q '^deleted=1$' <<<"${session_delete_compat_output}"
grep -q '^transport|wcl-detached-fixture|inspect --format ' "${SESSION_DELETE_COMPAT_RECORD}"
grep -q '^transport|wcl-detached-fixture|rm -f workcell-session-fixture$' "${SESSION_DELETE_COMPAT_RECORD}"
if grep -q '^unexpected-profile-socket-lookup$' "${SESSION_DELETE_COMPAT_RECORD}"; then
  echo "session delete unexpectedly consulted the Colima socket path for a docker-desktop record" >&2
  exit 1
fi

SESSION_DELETE_RECORD_ONLY_RECORD="${DETACHED_STATE_DIR}/session-delete.record-only.record"
SESSION_DELETE_RECORD_ONLY_ROOT="${DETACHED_STATE_DIR}/session-delete.record-only.root"
session_delete_record_only_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    COLIMA_STATE_ROOT="$2"
    RECORD_FILE="$3"
    PROFILE_DIR="${COLIMA_STATE_ROOT}/wcl-detached-fixture"
    RECORD_PATH="${PROFILE_DIR}/sessions/detached-fixture.json"
    DEBUG_LOG="${PROFILE_DIR}/detached.debug.log"
    FILE_TRACE_LOG="${PROFILE_DIR}/detached.file-trace.log"
    TRANSCRIPT_LOG="${PROFILE_DIR}/detached.transcript.log"
    SESSION_AUDIT_DIR="${PROFILE_DIR}/session-audit.detached-fixture"
    AUDIT_SEAL_PATH="${RECORD_PATH%.json}.audit-sig"
    mkdir -p "${PROFILE_DIR}/sessions"
    : >"${RECORD_FILE}"
    mkdir -p "${SESSION_AUDIT_DIR}"
    printf "{\"version\":1}\n" >"${AUDIT_SEAL_PATH}"
    cat >"${RECORD_PATH}" <<EOF_JSON
{
  "version": 1,
  "session_id": "detached-fixture",
  "profile": "wcl-detached-fixture",
  "agent": "codex",
  "mode": "strict",
  "status": "exited",
  "live_status": "stopped",
  "workspace": "/tmp/detached-fixture-workspace",
  "container_name": "workcell-session-fixture",
  "started_at": "2026-04-08T14:00:00Z"
}
EOF_JSON
    printf "debug\n" >"${DEBUG_LOG}"
    printf "trace\n" >"${FILE_TRACE_LOG}"
    printf "transcript\n" >"${TRANSCRIPT_LOG}"
    resolve_host_tool() {
      printf "unexpected-docker-resolution\n" >>"${RECORD_FILE}"
      return 99
    }
    sanitize_host_docker_env() {
      printf "unexpected-docker-sanitize\n" >>"${RECORD_FILE}"
      return 99
    }
    revalidate_recorded_host_output_path() { printf "%s\n" "$1"; }
    load_session_runtime_metadata() {
      SESSION_META_PROFILE="wcl-detached-fixture"
      SESSION_META_CONTAINER_NAME="workcell-session-fixture"
      SESSION_META_STATUS="exited"
      SESSION_META_LIVE_STATUS="stopped"
      SESSION_META_DEBUG_LOG_PATH="${DEBUG_LOG}"
      SESSION_META_FILE_TRACE_LOG_PATH="${FILE_TRACE_LOG}"
      SESSION_META_SESSION_AUDIT_DIR="${SESSION_AUDIT_DIR}"
      SESSION_META_TRANSCRIPT_LOG_PATH="${TRANSCRIPT_LOG}"
    }
    run_profile_docker_command() {
      printf "unexpected-docker-command|%s\n" "$*" >>"${RECORD_FILE}"
      return 99
    }
    session_delete_main --id detached-fixture --record-only
    test ! -e "${RECORD_PATH}"
    test -e "${DEBUG_LOG}"
    test -e "${FILE_TRACE_LOG}"
    test -e "${SESSION_AUDIT_DIR}"
    test -e "${TRANSCRIPT_LOG}"
    test -e "${AUDIT_SEAL_PATH}"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_DELETE_RECORD_ONLY_ROOT}" "${SESSION_DELETE_RECORD_ONLY_RECORD}"
)"
grep -q '^deleted=1$' <<<"${session_delete_record_only_output}"
grep -q '^record_only=1$' <<<"${session_delete_record_only_output}"
grep -q '^removed=record$' <<<"${session_delete_record_only_output}"
grep -q '^kept=container,session_audit_dir,debug_log,file_trace_log,transcript_log,audit_seal$' <<<"${session_delete_record_only_output}"
grep -q '^unavailable=none$' <<<"${session_delete_record_only_output}"
if [[ -s "${SESSION_DELETE_RECORD_ONLY_RECORD}" ]]; then
  echo "session delete --record-only unexpectedly touched Docker resolution or transport" >&2
  exit 1
fi

SESSION_DELETE_DRY_RUN_RECORD="${DETACHED_STATE_DIR}/session-delete.dry-run.record"
SESSION_DELETE_DRY_RUN_ROOT="${DETACHED_STATE_DIR}/session-delete.dry-run.root"
session_delete_dry_run_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    COLIMA_STATE_ROOT="$2"
    RECORD_FILE="$3"
    PROFILE_DIR="${COLIMA_STATE_ROOT}/wcl-detached-fixture"
    RECORD_PATH="${PROFILE_DIR}/sessions/detached-fixture.json"
    DEBUG_LOG="${PROFILE_DIR}/detached.debug.log"
    FILE_TRACE_LOG="${PROFILE_DIR}/detached.file-trace.log"
    TRANSCRIPT_LOG="${PROFILE_DIR}/detached.transcript.log"
    SESSION_AUDIT_DIR="${PROFILE_DIR}/session-audit.detached-fixture"
    AUDIT_SEAL_PATH="${RECORD_PATH%.json}.audit-sig"
    mkdir -p "${PROFILE_DIR}/sessions"
    : >"${PROFILE_DIR}/docker.sock"
    mkdir -p "${SESSION_AUDIT_DIR}"
    printf "{\"version\":1}\n" >"${AUDIT_SEAL_PATH}"
    cat >"${RECORD_PATH}" <<EOF_JSON
{
  "version": 1,
  "session_id": "detached-fixture",
  "profile": "wcl-detached-fixture",
  "agent": "codex",
  "mode": "strict",
  "status": "failed",
  "live_status": "stopped",
  "workspace": "/tmp/detached-fixture-workspace",
  "container_name": "workcell-session-fixture",
  "started_at": "2026-04-08T14:00:00Z"
}
EOF_JSON
    printf "debug\n" >"${DEBUG_LOG}"
    printf "trace\n" >"${FILE_TRACE_LOG}"
    printf "transcript\n" >"${TRANSCRIPT_LOG}"
    HOST_DOCKER_BIN="/bin/false"
    resolve_host_tool() { printf "/bin/false\n"; }
    sanitize_host_docker_env() { :; }
    revalidate_recorded_host_output_path() { printf "%s\n" "$1"; }
    load_session_runtime_metadata() {
      SESSION_META_PROFILE="wcl-detached-fixture"
      SESSION_META_CONTAINER_NAME="workcell-session-fixture"
      SESSION_META_STATUS="failed"
      SESSION_META_LIVE_STATUS="stopped"
      SESSION_META_DEBUG_LOG_PATH="${DEBUG_LOG}"
      SESSION_META_FILE_TRACE_LOG_PATH="${FILE_TRACE_LOG}"
      SESSION_META_SESSION_AUDIT_DIR="${SESSION_AUDIT_DIR}"
      SESSION_META_TRANSCRIPT_LOG_PATH="${TRANSCRIPT_LOG}"
    }
    run_profile_docker_command() {
      local profile="$1"
      shift
      printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
      case "$1" in
        inspect)
          printf "stopped\n"
          ;;
        network)
          printf "wc-detached-fixture\n"
          ;;
        *)
          return 1
          ;;
      esac
    }
    session_delete_main --id detached-fixture --dry-run
    test -e "${RECORD_PATH}"
    test -e "${DEBUG_LOG}"
    test -e "${FILE_TRACE_LOG}"
    test -e "${SESSION_AUDIT_DIR}"
    test -e "${TRANSCRIPT_LOG}"
    test -e "${AUDIT_SEAL_PATH}"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_DELETE_DRY_RUN_ROOT}" "${SESSION_DELETE_DRY_RUN_RECORD}"
)"
grep -q '^deleted=0$' <<<"${session_delete_dry_run_output}"
grep -q '^dry_run=1$' <<<"${session_delete_dry_run_output}"
grep -q '^would_remove=record,container,egress_proxy,session_audit_dir,debug_log,file_trace_log,transcript_log,audit_seal$' <<<"${session_delete_dry_run_output}"
if grep -Eq '^transport\|wcl-detached-fixture\|(network (rm|disconnect)|logs) ' "${SESSION_DELETE_DRY_RUN_RECORD}"; then
  echo "session delete --dry-run changed the egress proxy resources" >&2
  exit 1
fi
if grep -q '^transport|wcl-detached-fixture|rm -f ' "${SESSION_DELETE_DRY_RUN_RECORD}"; then
  echo "session delete --dry-run unexpectedly removed a container" >&2
  exit 1
fi

SESSION_DELETE_LIVE_CONTAINER_RECORD="${DETACHED_STATE_DIR}/session-delete.live-container.record"
set +e
bash -lc '
  set -euo pipefail
  source "$1"
  trap - EXIT
  COLIMA_STATE_ROOT="$2"
  RECORD_FILE="$3"
  PROFILE_DIR="${COLIMA_STATE_ROOT}/wcl-detached-fixture"
  RECORD_PATH="${PROFILE_DIR}/sessions/detached-fixture.json"
  DEBUG_LOG="${PROFILE_DIR}/detached.debug.log"
  mkdir -p "${PROFILE_DIR}/sessions"
  : >"${PROFILE_DIR}/docker.sock"
  cat >"${RECORD_PATH}" <<EOF_JSON
{
  "version": 1,
  "session_id": "detached-fixture",
  "profile": "wcl-detached-fixture",
  "agent": "codex",
  "mode": "strict",
  "status": "exited",
  "live_status": "stopped",
  "workspace": "/tmp/detached-fixture-workspace",
  "container_name": "workcell-session-fixture",
  "started_at": "2026-04-08T14:00:00Z"
}
EOF_JSON
  printf "debug\n" >"${DEBUG_LOG}"
  HOST_DOCKER_BIN="/bin/false"
  resolve_host_tool() { printf "/bin/false\n"; }
  sanitize_host_docker_env() { :; }
  revalidate_recorded_host_output_path() { printf "%s\n" "$1"; }
  load_session_runtime_metadata() {
    SESSION_META_PROFILE="wcl-detached-fixture"
    SESSION_META_CONTAINER_NAME="workcell-session-fixture"
    SESSION_META_MONITOR_PID="4242"
    SESSION_META_STATUS="exited"
    SESSION_META_LIVE_STATUS="stopped"
    SESSION_META_DEBUG_LOG_PATH="${DEBUG_LOG}"
  }
  run_profile_docker_command() {
    local profile="$1"
    shift
    printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
    case "$1" in
      inspect)
        printf "running\n"
        ;;
      *)
        return 1
        ;;
    esac
  }
  session_delete_main --id detached-fixture
' _ "${WORKCELL_FUNCTIONS_COPY}" "${DETACHED_STATE_DIR}/session-delete.live-container.root" "${SESSION_DELETE_LIVE_CONTAINER_RECORD}" >/dev/null 2>&1
session_delete_live_container_status=$?
set -e
if [[ "${session_delete_live_container_status}" -eq 0 ]]; then
  echo "session delete unexpectedly accepted a live container cleanup" >&2
  exit 1
fi
if grep -q '^transport|wcl-detached-fixture|rm -f ' "${SESSION_DELETE_LIVE_CONTAINER_RECORD}"; then
  echo "session delete tried to remove a running container" >&2
  exit 1
fi

SESSION_LIFECYCLE_RECORD="${DETACHED_STATE_DIR}/session-lifecycle.record"
SESSION_LIFECYCLE_ROOT="${DETACHED_STATE_DIR}/session-lifecycle.root"
SESSION_LIFECYCLE_AUDIT_LOG="${SESSION_LIFECYCLE_ROOT}/wcl-detached-lifecycle/workcell.audit.log"
session_lifecycle_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    COLIMA_STATE_ROOT="$2"
    RECORD_FILE="$3"
    WORKSPACE_PATH="$4"
    PROFILE_DIR="${COLIMA_STATE_ROOT}/wcl-detached-lifecycle"
    SESSION_ID="detached-lifecycle"
    RECORD_PATH="${PROFILE_DIR}/sessions/${SESSION_ID}.json"
    AUDIT_LOG="${PROFILE_DIR}/workcell.audit.log"
    DEBUG_LOG="${PROFILE_DIR}/detached.debug.log"
    FILE_TRACE_LOG="${PROFILE_DIR}/detached.file-trace.log"
    TRANSCRIPT_LOG="${PROFILE_DIR}/detached.transcript.log"
    SESSION_AUDIT_DIR="${PROFILE_DIR}/session-audit.${SESSION_ID}"
    CONTAINER_STATE_FILE="${PROFILE_DIR}/container.state"
    mkdir -p "${PROFILE_DIR}/sessions" "${SESSION_AUDIT_DIR}"
    : >"${PROFILE_DIR}/docker.sock"
    printf "running\n" >"${CONTAINER_STATE_FILE}"
    printf "debug\n" >"${DEBUG_LOG}"
    printf "trace\n" >"${FILE_TRACE_LOG}"
    printf "transcript\n" >"${TRANSCRIPT_LOG}"
    cat >"${RECORD_PATH}" <<EOF_JSON
{
  "version": 1,
  "session_id": "${SESSION_ID}",
  "profile": "wcl-detached-lifecycle",
  "agent": "codex",
  "mode": "strict",
  "status": "running",
  "live_status": "running",
  "ui": "cli",
  "execution_path": "managed-tier1",
  "workspace": "${WORKSPACE_PATH}",
  "workspace_origin": "${WORKSPACE_PATH}",
  "worktree_path": "${WORKSPACE_PATH}",
  "container_name": "workcell-session-fixture",
  "monitor_pid": "4242",
  "session_audit_dir": "${SESSION_AUDIT_DIR}",
  "audit_log_path": "${AUDIT_LOG}",
  "debug_log_path": "${DEBUG_LOG}",
  "file_trace_log_path": "${FILE_TRACE_LOG}",
  "transcript_log_path": "${TRANSCRIPT_LOG}",
  "started_at": "2026-04-08T15:00:00Z",
  "current_assurance": "managed-mutable",
  "initial_assurance": "managed-mutable",
  "workspace_control_plane": "masked"
}
EOF_JSON
    HOST_DOCKER_BIN="/bin/false"
    resolve_host_tool() { printf "/bin/false\n"; }
    sanitize_host_docker_env() { :; }
    revalidate_recorded_host_output_path() { printf "%s\n" "$1"; }
    exit() { return "${1:-0}"; }
    session_monitor_pid_is_live() {
      [[ "$(<"${CONTAINER_STATE_FILE}")" == "running" ]]
    }
    session_container_exit_code() { printf "0\n"; }
    run_profile_docker_command() {
      local profile="$1"
      shift
      printf "transport|%s|%s\n" "${profile}" "$*" >>"${RECORD_FILE}"
      case "$1" in
        inspect)
          printf "%s\n" "$(<"${CONTAINER_STATE_FILE}")"
          ;;
        attach)
          printf "attached\n"
          ;;
        exec)
          return 0
          ;;
        stop)
          printf "stopped\n" >"${CONTAINER_STATE_FILE}"
          ;;
        rm)
          printf "removed\n" >"${CONTAINER_STATE_FILE}"
          ;;
        network)
          # No proxy network exists for this session.
          return 0
          ;;
        *)
          return 1
          ;;
      esac
    }

    attach_output="$(session_attach_main --id "${SESSION_ID}")"
    send_output="$(session_send_main --id "${SESSION_ID}" --message resume)"
    stop_output="$(session_stop_main --id "${SESSION_ID}")"
    delete_output="$(session_delete_main --id "${SESSION_ID}")"

    printf "attach_output=%s\n" "${attach_output}"
    printf "send_output=%s\n" "$(tr "\n" "|" <<<"${send_output}")"
    printf "stop_output=%s\n" "$(tr "\n" "|" <<<"${stop_output}")"
    printf "delete_output=%s\n" "$(tr "\n" "|" <<<"${delete_output}")"

    test ! -e "${RECORD_PATH}"
    test ! -e "${DEBUG_LOG}"
    test ! -e "${FILE_TRACE_LOG}"
    test ! -e "${TRANSCRIPT_LOG}"
    test ! -e "${SESSION_AUDIT_DIR}"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${SESSION_LIFECYCLE_ROOT}" "${SESSION_LIFECYCLE_RECORD}" "${WORKSPACE_A}"
)"
grep -q '^attach_output=attached$' <<<"${session_lifecycle_output}"
grep -q '^send_output=session_id=detached-lifecycle|sent_bytes=7|status=running|live_status=running|control_mode=detached|target_kind=local_vm|target_provider=colima|target_id=wcl-detached-lifecycle|target_summary=local_vm/colima/wcl-detached-lifecycle|target_assurance_class=strict|runtime_api=docker|workspace_transport=workspace-mount|workspace='"${WORKSPACE_A}"'|display_workspace='"${WORKSPACE_A}"'|workspace_origin='"${WORKSPACE_A}"'|display_worktree='"${WORKSPACE_A}"'|worktree_path='"${WORKSPACE_A}"'|display_git_branch=none|git_branch=|assurance=managed-mutable|$' <<<"${session_lifecycle_output}"
grep -q '^stop_output=session_id=detached-lifecycle|stop_requested=1|status=exited|live_status=stopped|control_mode=detached|target_kind=local_vm|target_provider=colima|target_id=wcl-detached-lifecycle|target_summary=local_vm/colima/wcl-detached-lifecycle|target_assurance_class=strict|runtime_api=docker|workspace_transport=workspace-mount|workspace='"${WORKSPACE_A}"'|display_workspace='"${WORKSPACE_A}"'|workspace_origin='"${WORKSPACE_A}"'|display_worktree='"${WORKSPACE_A}"'|worktree_path='"${WORKSPACE_A}"'|display_git_branch=none|git_branch=|assurance=managed-mutable|$' <<<"${session_lifecycle_output}"
grep -q '^delete_output=session_id=detached-lifecycle|deleted=1|record_only=0|dry_run=0|removed=record,container,session_audit_dir,debug_log,file_trace_log,transcript_log,audit_seal|kept=none|missing=none|unavailable=none|$' <<<"${session_lifecycle_output}"
test -f "${SESSION_LIFECYCLE_AUDIT_LOG}"
grep -q '^transport|wcl-detached-lifecycle|attach workcell-session-fixture$' "${SESSION_LIFECYCLE_RECORD}"
grep -q '^transport|wcl-detached-lifecycle|exec --user ' "${SESSION_LIFECYCLE_RECORD}"
grep -q '/state/tmp/workcell/session-stdin' "${SESSION_LIFECYCLE_RECORD}"
grep -q '^transport|wcl-detached-lifecycle|stop workcell-session-fixture$' "${SESSION_LIFECYCLE_RECORD}"
grep -q '^transport|wcl-detached-lifecycle|rm -f workcell-session-fixture$' "${SESSION_LIFECYCLE_RECORD}"
grep -q 'event=attach-attempt session_id=detached-lifecycle' "${SESSION_LIFECYCLE_AUDIT_LOG}"
grep -q 'event=attach session_id=detached-lifecycle' "${SESSION_LIFECYCLE_AUDIT_LOG}"
grep -q 'event=command session_id=detached-lifecycle source=host-cli command=session-send argv=resume' "${SESSION_LIFECYCLE_AUDIT_LOG}"
grep -q 'event=stop-request session_id=detached-lifecycle' "${SESSION_LIFECYCLE_AUDIT_LOG}"
grep -q 'event=exit session_id=detached-lifecycle source=host-stop-fallback exit_status=0 final_assurance=managed-mutable' "${SESSION_LIFECYCLE_AUDIT_LOG}"

runtime_builder_claim_output="$(bash -lc '
  set -euo pipefail; source "$1"; root="$2"; WORKCELL_DOCKER_SANDBOX_ROOT="${root}/docker"; WORKCELL_DOCKER_HOME="${WORKCELL_DOCKER_SANDBOX_ROOT}/home"; WORKCELL_DOCKER_CLIENT_CWD="${WORKCELL_DOCKER_HOME}"; mkdir -p "${WORKCELL_DOCKER_HOME}"; RUNTIME_BUILDER_CLEANUP_ACTIVE=0; ensure_workcell_trusted_buildx() { :; }; runtime_builder_policy() { [[ "$1" == claim ]] && printf "builder_name=workcell-runtime-test\\n"; }; trap "rm -rf \"${WORKCELL_DOCKER_SANDBOX_ROOT}\"" EXIT; begin_runtime_builder; test -d "${WORKCELL_DOCKER_HOME}"; run_workcell_docker_client_command /bin/pwd
' _ "${WORKCELL_FUNCTIONS_COPY}" "${TMP_DIR}/runtime-builder-claim")"
grep -qx "${TMP_DIR}/runtime-builder-claim/docker/home" <<<"${runtime_builder_claim_output}"
HOST_DOCKER_BIN="$(resolve_host_docker_bin || true)"
if [[ -n "${HOST_DOCKER_BIN}" ]]; then
  docker_context_candidate=""
  setup_workcell_trusted_docker_client
  export WORKCELL_DOCKER_CLIENT_CWD="${ROOT_DIR}"
  unset DOCKER_HOST
  unset DOCKER_CONTEXT
  DOCKER_CONTEXT_NAME=""

  for docker_context_candidate in colima default desktop-linux; do
    if docker_context_exists "${docker_context_candidate}" && docker_context_is_healthy "${docker_context_candidate}"; then
      DOCKER_CONTEXT_NAME="${docker_context_candidate}"
      break
    fi
  done
  if [[ -z "${DOCKER_CONTEXT_NAME}" ]]; then
    while IFS= read -r docker_context_candidate; do
      [[ -n "${docker_context_candidate}" ]] || continue
      if docker_context_exists "${docker_context_candidate}" && docker_context_is_healthy "${docker_context_candidate}"; then
        DOCKER_CONTEXT_NAME="${docker_context_candidate}"
        break
      fi
    done < <(docker_context_names)
  fi

  if [[ -n "${DOCKER_CONTEXT_NAME}" ]]; then
    export DOCKER_CONTEXT="${DOCKER_CONTEXT_NAME}"

    docker_server_arch="$(run_workcell_docker_client_command "${HOST_DOCKER_BIN}" version --format '{{.Server.Arch}}')"
    case "${docker_server_arch}" in
      amd64 | arm64)
        fixture_goarch="${docker_server_arch}"
        ;;
      x86_64)
        fixture_goarch="amd64"
        ;;
      aarch64)
        fixture_goarch="arm64"
        ;;
      *)
        echo "Unsupported Docker server architecture for CLI session fixture image: ${docker_server_arch}" >&2
        exit 1
        ;;
    esac
    mkdir -p "${CLI_SESSION_FIXTURE_BUILD_DIR}"
    CGO_ENABLED=0 GOOS=linux GOARCH="${fixture_goarch}" \
      go build -trimpath -ldflags='-s -w' \
      -o "${CLI_SESSION_FIXTURE_BUILD_DIR}/session-cli-fixture" \
      "${ROOT_DIR}/tests/fixtures/session-cli"
    cat >"${CLI_SESSION_FIXTURE_BUILD_DIR}/Dockerfile" <<'EOF'
FROM scratch
COPY session-cli-fixture /session-cli-fixture
COPY session-cli-fixture /bin/sh
EOF
    run_workcell_docker_client_command \
      "${HOST_DOCKER_BIN}" build -t "${CLI_SESSION_FIXTURE_IMAGE}" "${CLI_SESSION_FIXTURE_BUILD_DIR}" >/dev/null

    cli_attach_output="$(
      bash -lc '
    set -euo pipefail
    ROOT_DIR="$1"
    REAL_HOME="$2"
    CLI_SESSION_FIXTURE_IMAGE="$3"
    HOST_DOCKER_BIN="$4"
    PROFILE="wcl-cli-att-$$"
    SESSION_ID="cli-att-$$"
    PROFILE_DIR="${REAL_HOME}/.colima/${PROFILE}"
    SESSIONS_DIR="${PROFILE_DIR}/sessions"
    AUDIT_DIR="${PROFILE_DIR}/session-audit.${SESSION_ID}"
    AUDIT_LOG="${PROFILE_DIR}/workcell.audit.log"
    STATE_FILE="${AUDIT_DIR}/session-monitor.env"
    WORKSPACE="$(mktemp -d "${REAL_HOME}/.colima/workcell-cli-attach-workspace.XXXXXX")"
    CONTAINER_NAME="workcell-cli-attach-$$"
    MONITOR_PID=""
    cleanup() {
      if [[ -n "${MONITOR_PID}" ]]; then
        kill "${MONITOR_PID}" >/dev/null 2>&1 || true
        wait "${MONITOR_PID}" >/dev/null 2>&1 || true
      fi
      "${HOST_DOCKER_BIN}" rm -f "${CONTAINER_NAME}" >/dev/null 2>&1 || true
      rm -rf "${PROFILE_DIR}" "${WORKSPACE}"
    }
    trap cleanup EXIT

    docker_host="$("${HOST_DOCKER_BIN}" context inspect "$("${HOST_DOCKER_BIN}" context show)" --format '"'"'{{ (index .Endpoints "docker").Host }}'"'"')"
    [[ "${docker_host}" == unix://* ]] || {
      echo "Expected a unix Docker host for CLI session attach integration, got: ${docker_host}" >&2
      exit 1
    }

    mkdir -p "${SESSIONS_DIR}" "${AUDIT_DIR}"
    ln -s "${docker_host#unix://}" "${PROFILE_DIR}/docker.sock"
    "${HOST_DOCKER_BIN}" run --pull=never -d --name "${CONTAINER_NAME}" "${CLI_SESSION_FIXTURE_IMAGE}" /session-cli-fixture attach >/dev/null

    monitor_cmd="${ROOT_DIR}/scripts/workcell session monitor --state-file ${STATE_FILE}"
    # The launcher accepts a monitor only when its command line ends at the
    # state file, so the stand-in must have no argument: cat waits on the pipe.
    # sleep outlives the stand-in, so it must not hold the stderr of this block.
    sleep 30 </dev/null 2>/dev/null | bash -c '"'"'exec -a "$0" cat'"'"' "${monitor_cmd}" >/dev/null &
    MONITOR_PID="$!"

    cat >"${SESSIONS_DIR}/${SESSION_ID}.json" <<EOF_JSON
{
  "version": 1,
  "session_id": "${SESSION_ID}",
  "profile": "${PROFILE}",
  "agent": "codex",
  "mode": "strict",
  "status": "running",
  "live_status": "running",
  "ui": "cli",
  "execution_path": "managed-tier1",
  "workspace": "${WORKSPACE}",
  "workspace_origin": "${WORKSPACE}",
  "worktree_path": "${WORKSPACE}/.git/workcell-sessions/${SESSION_ID}/repo",
  "container_name": "${CONTAINER_NAME}",
  "monitor_pid": "${MONITOR_PID}",
  "session_audit_dir": "${AUDIT_DIR}",
  "audit_log_path": "${AUDIT_LOG}",
  "started_at": "2026-04-08T15:30:00Z",
  "current_assurance": "managed-mutable",
  "initial_assurance": "managed-mutable",
  "workspace_control_plane": "masked"
}
EOF_JSON

    attach_output="$("${ROOT_DIR}/scripts/workcell" session attach --id "${SESSION_ID}" --no-stdin | tr -d "\r")"
    grep -q "event=attach-attempt session_id=${SESSION_ID}" "${AUDIT_LOG}"
    grep -q "event=attach session_id=${SESSION_ID}" "${AUDIT_LOG}"
    printf "attach_cli_output=%s\n" "${attach_output}"
  ' _ "${ROOT_DIR}" "${REAL_HOME}" "${CLI_SESSION_FIXTURE_IMAGE}" "${HOST_DOCKER_BIN}"
    )"
    grep -q '^attach_cli_output=attached-from-container$' <<<"${cli_attach_output}"

    cli_lifecycle_output="$(
      bash -lc '
    set -euo pipefail
    ROOT_DIR="$1"
    REAL_HOME="$2"
    CLI_SESSION_FIXTURE_IMAGE="$3"
    HOST_DOCKER_BIN="$4"
    PROFILE="wcl-cli-life-$$"
    SESSION_ID="cli-life-$$"
    PROFILE_DIR="${REAL_HOME}/.colima/${PROFILE}"
    SESSIONS_DIR="${PROFILE_DIR}/sessions"
    AUDIT_DIR="${PROFILE_DIR}/session-audit.${SESSION_ID}"
    AUDIT_LOG="${PROFILE_DIR}/workcell.audit.log"
    DEBUG_LOG="${PROFILE_DIR}/${SESSION_ID}.debug.log"
    FILE_TRACE_LOG="${PROFILE_DIR}/${SESSION_ID}.file-trace.log"
    TRANSCRIPT_LOG="${PROFILE_DIR}/${SESSION_ID}.transcript.log"
    STATE_FILE="${AUDIT_DIR}/session-monitor.env"
    EXPORT_PATH="${PROFILE_DIR}/${SESSION_ID}.export.json"
    WORKSPACE="$(mktemp -d "${REAL_HOME}/.colima/workcell-cli-lifecycle-workspace.XXXXXX")"
    FIXTURE_DIR="${PROFILE_DIR}/fixture"
    CONTAINER_NAME="workcell-cli-lifecycle-$$"
    MONITOR_PID=""
    cleanup() {
      if [[ -n "${MONITOR_PID}" ]]; then
        kill "${MONITOR_PID}" >/dev/null 2>&1 || true
        wait "${MONITOR_PID}" >/dev/null 2>&1 || true
      fi
      "${HOST_DOCKER_BIN}" rm -f "${CONTAINER_NAME}" >/dev/null 2>&1 || true
      rm -rf "${PROFILE_DIR}" "${WORKSPACE}"
    }
    trap cleanup EXIT

    docker_host="$("${HOST_DOCKER_BIN}" context inspect "$("${HOST_DOCKER_BIN}" context show)" --format '"'"'{{ (index .Endpoints "docker").Host }}'"'"')"
    [[ "${docker_host}" == unix://* ]] || {
      echo "Expected a unix Docker host for CLI session lifecycle integration, got: ${docker_host}" >&2
      exit 1
    }

    mkdir -p "${SESSIONS_DIR}" "${AUDIT_DIR}" "${FIXTURE_DIR}"
    : >"${DEBUG_LOG}"
    : >"${FILE_TRACE_LOG}"
    : >"${TRANSCRIPT_LOG}"
    ln -s "${docker_host#unix://}" "${PROFILE_DIR}/docker.sock"
    "${HOST_DOCKER_BIN}" run --pull=never -d --name "${CONTAINER_NAME}" -v "${FIXTURE_DIR}:/fixture" "${CLI_SESSION_FIXTURE_IMAGE}" /session-cli-fixture lifecycle /fixture/stdin.log >/dev/null

    monitor_cmd="${ROOT_DIR}/scripts/workcell session monitor --state-file ${STATE_FILE}"
    # The launcher accepts a monitor only when its command line ends at the
    # state file, so the stand-in must have no argument: cat waits on the pipe.
    # sleep outlives the stand-in, so it must not hold the stderr of this block.
    sleep 30 </dev/null 2>/dev/null | bash -c '"'"'exec -a "$0" cat'"'"' "${monitor_cmd}" >/dev/null &
    MONITOR_PID="$!"

    cat >"${SESSIONS_DIR}/${SESSION_ID}.json" <<EOF_JSON
{
  "version": 1,
  "session_id": "${SESSION_ID}",
  "profile": "${PROFILE}",
  "agent": "codex",
  "mode": "strict",
  "status": "running",
  "live_status": "running",
  "ui": "cli",
  "execution_path": "managed-tier1",
  "workspace": "${WORKSPACE}",
  "workspace_origin": "${WORKSPACE}",
  "worktree_path": "${WORKSPACE}/.git/workcell-sessions/${SESSION_ID}/repo",
  "container_name": "${CONTAINER_NAME}",
  "monitor_pid": "${MONITOR_PID}",
  "session_audit_dir": "${AUDIT_DIR}",
  "audit_log_path": "${AUDIT_LOG}",
  "debug_log_path": "${DEBUG_LOG}",
  "file_trace_log_path": "${FILE_TRACE_LOG}",
  "transcript_log_path": "${TRANSCRIPT_LOG}",
  "started_at": "2026-04-08T16:00:00Z",
  "current_assurance": "managed-mutable",
  "initial_assurance": "managed-mutable",
  "workspace_control_plane": "masked"
}
EOF_JSON

    list_running="$("${ROOT_DIR}/scripts/workcell" session list --json --colima-profile "${PROFILE}")"
    show_running="$("${ROOT_DIR}/scripts/workcell" session show --id "${SESSION_ID}")"
    grep -q "\"session_id\": \"${SESSION_ID}\"" <<<"${list_running}"
    grep -q "\"status\": \"running\"" <<<"${show_running}"
    grep -q "\"live_status\": \"running\"" <<<"${show_running}"

    send_output="$("${ROOT_DIR}/scripts/workcell" session send --id "${SESSION_ID}" --message resume)"
    set +e
    running_delete_stderr="$("${ROOT_DIR}/scripts/workcell" session delete --id "${SESSION_ID}" 2>&1 >/dev/null)"
    running_delete_rc="$?"
    set -e
    [[ "${running_delete_rc}" -ne 0 ]] || {
      echo "session delete unexpectedly accepted a live detached session on the public CLI" >&2
      exit 1
    }
    grep -q "session delete only works for exited, failed, or otherwise stopped sessions: ${SESSION_ID}" <<<"${running_delete_stderr}"
    grep -q "For detached sessions, run: workcell session stop --id ${SESSION_ID}" <<<"${running_delete_stderr}"
    sleep 1
    stdin_payload="$(python3 -c '"'"'import pathlib,sys; print(pathlib.Path(sys.argv[1]).read_text().rstrip("\\n"))'"'"' "${FIXTURE_DIR}/stdin.log")"
    audit_log_running="$("${ROOT_DIR}/scripts/workcell" session logs --id "${SESSION_ID}" --kind audit)"
    timeline_running="$("${ROOT_DIR}/scripts/workcell" session timeline --id "${SESSION_ID}")"
    grep -q "event=command session_id=${SESSION_ID} source=host-cli command=session-send argv=resume" <<<"${audit_log_running}"
    grep -q "event=command session_id=${SESSION_ID}" <<<"${timeline_running}"
    kill "${MONITOR_PID}" >/dev/null 2>&1 || true
    wait "${MONITOR_PID}" >/dev/null 2>&1 || true
    MONITOR_PID=""

    stop_output="$("${ROOT_DIR}/scripts/workcell" session stop --id "${SESSION_ID}")"
    python3 - "${SESSIONS_DIR}/${SESSION_ID}.json" <<'"'"'PY'"'"'
import json
import sys

record = json.load(open(sys.argv[1]))
status = record.get("status")
live_status = record.get("live_status")
if status != "exited" or live_status != "stopped":
    raise SystemExit(f"unexpected record state: {status} {live_status}")
PY
    printf "debug-log\n" >"${DEBUG_LOG}"
    printf "file-trace-log\n" >"${FILE_TRACE_LOG}"
    printf "transcript-log\n" >"${TRANSCRIPT_LOG}"
    list_stopped="$("${ROOT_DIR}/scripts/workcell" session list --json --colima-profile "${PROFILE}")"
    show_stopped="$("${ROOT_DIR}/scripts/workcell" session show --id "${SESSION_ID}")"
    audit_log_stopped="$("${ROOT_DIR}/scripts/workcell" session logs --id "${SESSION_ID}" --kind audit)"
    debug_log_output="$("${ROOT_DIR}/scripts/workcell" session logs --id "${SESSION_ID}" --kind debug)"
    file_trace_log_output="$("${ROOT_DIR}/scripts/workcell" session logs --id "${SESSION_ID}" --kind file-trace)"
    transcript_log_output="$("${ROOT_DIR}/scripts/workcell" session logs --id "${SESSION_ID}" --kind transcript)"
    timeline_stopped="$("${ROOT_DIR}/scripts/workcell" session timeline --id "${SESSION_ID}")"
    export_output="$("${ROOT_DIR}/scripts/workcell" session export --id "${SESSION_ID}" --output "${EXPORT_PATH}")"
    grep -q "\"session_id\": \"${SESSION_ID}\"" <<<"${list_stopped}"
    grep -q "\"live_status\": \"stopped\"" <<<"${show_stopped}"
    grep -q "\"status\": \"exited\"" <<<"${show_stopped}"
    grep -q "event=stop-request session_id=${SESSION_ID}" <<<"${audit_log_stopped}"
    grep -q "event=exit session_id=${SESSION_ID}" <<<"${audit_log_stopped}"
    grep -q "^debug-log$" <<<"${debug_log_output}"
    grep -q "^file-trace-log$" <<<"${file_trace_log_output}"
    grep -q "^transcript-log$" <<<"${transcript_log_output}"
    grep -q "event=stop-request session_id=${SESSION_ID}" <<<"${timeline_stopped}"
    grep -q "event=exit session_id=${SESSION_ID}" <<<"${timeline_stopped}"
    grep -q "^session_export=${EXPORT_PATH}$" <<<"${export_output}"
    grep -q "\"session_id\": \"${SESSION_ID}\"" "${EXPORT_PATH}"
    grep -q "\"audit_records\"" "${EXPORT_PATH}"

    set +e
    dead_send_stderr="$("${ROOT_DIR}/scripts/workcell" session send --id "${SESSION_ID}" --message after 2>&1 >/dev/null)"
    dead_send_rc="$?"
    set -e
    [[ "${dead_send_rc}" -ne 0 ]] || {
      echo "session send unexpectedly accepted a stopped detached session on the public CLI" >&2
      exit 1
    }
    grep -q "session send requires a detached session that is still running: ${SESSION_ID}" <<<"${dead_send_stderr}"

    set +e
    dead_attach_stderr="$("${ROOT_DIR}/scripts/workcell" session attach --id "${SESSION_ID}" --no-stdin 2>&1 >/dev/null)"
    dead_attach_rc="$?"
    set -e
    [[ "${dead_attach_rc}" -ne 0 ]] || {
      echo "session attach unexpectedly accepted a stopped detached session on the public CLI" >&2
      exit 1
    }
    grep -q "session attach requires a detached session that is still running: ${SESSION_ID}" <<<"${dead_attach_stderr}"

    # The stop-fallback path (monitor was killed above) must still sign the
    # session head, so `session verify` passes on this genuinely-stopped session
    # instead of failing it closed as unsigned.
    test -s "${SESSIONS_DIR}/${SESSION_ID}.audit-sig"
    verify_stopped="$("${ROOT_DIR}/scripts/workcell" session verify --id "${SESSION_ID}")"
    grep -q "^session_verify=verified$" <<<"${verify_stopped}"
    grep -q "^session_id=${SESSION_ID}$" <<<"${verify_stopped}"

    # Trust boundary: the host-owned --signing-dir must not be user-overridable.
    # A forged .audit-sig under an attacker-controlled key dir must never be
    # accepted, so a user-supplied --signing-dir is rejected (exit 2) BEFORE the
    # helper runs and never reports "verified".
    EVIL_SIGNING_DIR="${PROFILE_DIR}/evil-signing"
    mkdir -p "${EVIL_SIGNING_DIR}"
    set +e
    verify_evil_output="$("${ROOT_DIR}/scripts/workcell" session verify --id "${SESSION_ID}" --signing-dir "${EVIL_SIGNING_DIR}" 2>&1)"
    verify_evil_rc="$?"
    set -e
    [[ "${verify_evil_rc}" -eq 2 ]] || {
      echo "user-supplied --signing-dir was not rejected (rc=${verify_evil_rc})" >&2
      exit 1
    }
    grep -q "signing-dir is not a user-configurable option" <<<"${verify_evil_output}"
    if grep -q "session_verify=verified" <<<"${verify_evil_output}"; then
      echo "rejected verify with forged --signing-dir still reported verified" >&2
      exit 1
    fi

    # Trust boundary: the lookup --root must not be user-overridable. A user
    # --root would sit in the leading --root= run the helper consumes, so a
    # host-signed COPY of the session under an attacker path would verify instead
    # of the Workcell-owned state. Stage exactly such a copy (record + canonical
    # log + seal, all genuine) under an evil root and confirm a user --root is
    # REJECTED (exit 2) before the helper runs, never reporting "verified".
    EVIL_ROOT="${PROFILE_DIR}/evil-root"
    EVIL_PROFILE_DIR="${EVIL_ROOT}/wcl-copy"
    mkdir -p "${EVIL_PROFILE_DIR}/sessions"
    cp "${SESSIONS_DIR}/${SESSION_ID}.json" "${EVIL_PROFILE_DIR}/sessions/${SESSION_ID}.json"
    cp "${SESSIONS_DIR}/${SESSION_ID}.audit-sig" "${EVIL_PROFILE_DIR}/sessions/${SESSION_ID}.audit-sig"
    cp "${AUDIT_LOG}" "${EVIL_PROFILE_DIR}/workcell.audit.log"
    for evil_root_flag in "--root=${EVIL_ROOT}" "--root ${EVIL_ROOT}"; do
      # Cover BOTH the LEADING root-run position (before --id, where ConsumeRootArgs
      # would otherwise consume the user root as a lookup root) and the trailing
      # position after --id. The leading case is the one the reject exists to close.
      for evil_args in "${evil_root_flag} --id ${SESSION_ID}" "--id ${SESSION_ID} ${evil_root_flag}"; do
        set +e
        # shellcheck disable=SC2086
        verify_root_output="$("${ROOT_DIR}/scripts/workcell" session verify ${evil_args} 2>&1)"
        verify_root_rc="$?"
        set -e
        [[ "${verify_root_rc}" -eq 2 ]] || {
          echo "user-supplied root (${evil_args}) was not rejected (rc=${verify_root_rc})" >&2
          exit 1
        }
        grep -q "root is not a user-configurable option" <<<"${verify_root_output}"
        if grep -q "session_verify=verified" <<<"${verify_root_output}"; then
          echo "rejected verify with attacker root still reported verified" >&2
          exit 1
        fi
      done
    done

    delete_output="$("${ROOT_DIR}/scripts/workcell" session delete --id "${SESSION_ID}")"
    grep -q "event=command session_id=${SESSION_ID} source=host-cli command=session-send argv=resume" "${AUDIT_LOG}"
    grep -q "event=stop-request session_id=${SESSION_ID}" "${AUDIT_LOG}"
    grep -q "event=exit session_id=${SESSION_ID} source=host-stop-fallback exit_status=" "${AUDIT_LOG}"
    grep -q "final_assurance=managed-mutable" "${AUDIT_LOG}"
    test ! -e "${SESSIONS_DIR}/${SESSION_ID}.json"
    test ! -e "${DEBUG_LOG}"
    test ! -e "${FILE_TRACE_LOG}"
    test ! -e "${TRANSCRIPT_LOG}"
    test ! -e "${AUDIT_DIR}"
    if "${HOST_DOCKER_BIN}" inspect "${CONTAINER_NAME}" >/dev/null 2>&1; then
      echo "session delete left the recorded detached container behind on the public CLI" >&2
      exit 1
    fi

    printf "cli_send_output=%s\n" "$(tr "\n" "|" <<<"${send_output}")"
    printf "cli_stdin_payload=%s\n" "${stdin_payload}"
    printf "cli_stop_output=%s\n" "$(tr "\n" "|" <<<"${stop_output}")"
    printf "cli_delete_output=%s\n" "$(tr "\n" "|" <<<"${delete_output}")"
  ' _ "${ROOT_DIR}" "${REAL_HOME}" "${CLI_SESSION_FIXTURE_IMAGE}" "${HOST_DOCKER_BIN}"
    )"
    grep -q '^cli_stdin_payload=resume$' <<<"${cli_lifecycle_output}"
    grep -Eq '^cli_send_output=session_id=cli-life-[0-9]+[|]sent_bytes=7[|]status=running[|]live_status=running[|]control_mode=detached[|]target_kind=local_vm[|]target_provider=colima[|]target_id=wcl-cli-life-[0-9]+[|]target_summary=local_vm/colima/wcl-cli-life-[0-9]+[|]target_assurance_class=strict[|]runtime_api=docker[|]workspace_transport=isolated-worktree-mount[|]workspace=.*/workcell-cli-lifecycle-workspace\.[^|]+[|]display_workspace=.*/workcell-cli-lifecycle-workspace\.[^|]+[|]workspace_origin=.*/workcell-cli-lifecycle-workspace\.[^|]+[|]display_worktree=.*/workcell-cli-lifecycle-workspace\.[^|]+/.git/workcell-sessions/cli-life-[0-9]+/repo[|]worktree_path=.*/workcell-cli-lifecycle-workspace\.[^|]+/.git/workcell-sessions/cli-life-[0-9]+/repo[|]display_git_branch=none[|]git_branch=[|]assurance=managed-mutable[|]$' <<<"${cli_lifecycle_output}"
    grep -Eq '^cli_stop_output=session_id=cli-life-[0-9]+[|]stop_requested=1[|]status=exited[|]live_status=stopped[|]control_mode=detached[|]target_kind=local_vm[|]target_provider=colima[|]target_id=wcl-cli-life-[0-9]+[|]target_summary=local_vm/colima/wcl-cli-life-[0-9]+[|]target_assurance_class=strict[|]runtime_api=docker[|]workspace_transport=isolated-worktree-mount[|]workspace=.*/workcell-cli-lifecycle-workspace\.[^|]+[|]display_workspace=.*/workcell-cli-lifecycle-workspace\.[^|]+[|]workspace_origin=.*/workcell-cli-lifecycle-workspace\.[^|]+[|]display_worktree=.*/workcell-cli-lifecycle-workspace\.[^|]+/.git/workcell-sessions/cli-life-[0-9]+/repo[|]worktree_path=.*/workcell-cli-lifecycle-workspace\.[^|]+/.git/workcell-sessions/cli-life-[0-9]+/repo[|]display_git_branch=none[|]git_branch=[|]assurance=managed-mutable[|]$' <<<"${cli_lifecycle_output}"
    grep -q '^cli_delete_output=session_id=cli-life-[0-9]\+|deleted=1|record_only=0|dry_run=0|removed=record,container,session_audit_dir,debug_log,file_trace_log,transcript_log,audit_seal|kept=none|missing=none|unavailable=none|$' <<<"${cli_lifecycle_output}"
  else
    echo "Skipping public CLI detached workload integration: no healthy Docker context available" >&2
  fi
else
  echo "Skipping public CLI detached workload integration: docker CLI unavailable on PATH" >&2
fi

TAMPERED_SESSION_AUDIT_TARGET="${TMP_DIR}/tampered-session-audit-target"
printf 'keep-me\n' >"${TAMPERED_SESSION_AUDIT_TARGET}"
cat >"${SESSIONS_DIR}/20260408T141500Z-56565656.json" <<EOF
{
  "version": 1,
  "session_id": "20260408T141500Z-56565656",
  "profile": "${PROFILE}",
  "agent": "codex",
  "mode": "strict",
  "status": "exited",
  "live_status": "stopped",
  "ui": "cli",
  "execution_path": "managed-tier1",
  "workspace": "${WORKSPACE_A}",
  "session_audit_dir": "${TAMPERED_SESSION_AUDIT_TARGET}",
  "started_at": "2026-04-08T14:15:00Z",
  "finished_at": "2026-04-08T14:16:00Z",
  "exit_status": "0",
  "initial_assurance": "managed-mutable",
  "final_assurance": "managed-mutable",
  "workspace_control_plane": "masked"
}
EOF
tampered_session_delete_output="$(
  "${ROOT_DIR}/scripts/workcell" session delete --id 20260408T141500Z-56565656 2>&1
)"
grep -q 'session delete refused recorded session_audit_dir path after launch' <<<"${tampered_session_delete_output}"
grep -q '^deleted=1$' <<<"${tampered_session_delete_output}"
grep -q '^removed=record$' <<<"${tampered_session_delete_output}"
grep -q '^missing=none$' <<<"${tampered_session_delete_output}"
grep -q 'keep-me' "${TAMPERED_SESSION_AUDIT_TARGET}"

RUNTIME_IMAGE_CACHE_EXPORT_SOURCE="${TMP_DIR}/runtime-image-cache-export.tar"
RUNTIME_IMAGE_CACHE_RECORD="${TMP_DIR}/runtime-image-cache.record"
printf 'cached-runtime-image\n' >"${RUNTIME_IMAGE_CACHE_EXPORT_SOURCE}"
runtime_image_cache_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    COLIMA_STATE_ROOT="$2"
    COLIMA_PROFILE="wcl-cache-fixture"
    IMAGE_TAG="workcell:local"
    SOURCE_DATE_EPOCH="1234567890"
    HOST_DOCKER_BIN="/bin/false"
    CACHE_RECORD="$3"
    EXPORT_SOURCE="$4"
    SAVE_COUNT=0
    LOAD_COUNT=0
    MARKER_COUNT=0
    CURRENT_PROFILE_IMAGE_ID="sha256:cached-runtime-image"
    LOADED_PROFILE_IMAGE_ID=""
    validate_colima_profile_name() { :; }
    run_profile_docker_command() {
      local profile="$1"
      shift
      case "$1 $2" in
        "image save")
          SAVE_COUNT=$((SAVE_COUNT + 1))
          cp "${EXPORT_SOURCE}" "$4"
          ;;
        "image load")
          LOAD_COUNT=$((LOAD_COUNT + 1))
          test -f "$4"
          LOADED_PROFILE_IMAGE_ID="sha256:cached-runtime-image"
          ;;
        *)
          return 1
          ;;
      esac
      printf "%s|%s\n" "${profile}" "$*" >>"${CACHE_RECORD}"
    }
    current_profile_image_id() {
      if [[ -n "${LOADED_PROFILE_IMAGE_ID}" ]]; then
        printf "%s\n" "${LOADED_PROFILE_IMAGE_ID}"
      else
        printf "%s\n" "${CURRENT_PROFILE_IMAGE_ID}"
      fi
    }
    MARKER_DIGEST="0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
    profile_image_marker_value() {
      [[ "$2" == build_inputs_sha256 ]] && printf "%s\n" "${MARKER_DIGEST}"
    }
    write_profile_image_marker() {
      MARKER_COUNT=$((MARKER_COUNT + 1))
      printf "marker=%s digest=%s\n" "$2" "$3" >>"${CACHE_RECORD}"
    }

    rm -f \
      "$(profile_runtime_image_cache_path "${COLIMA_PROFILE}")" \
      "$(profile_runtime_image_cache_metadata_path "${COLIMA_PROFILE}")"
    cache_profile_runtime_image "${COLIMA_PROFILE}" "sha256:cached-runtime-image"
    # The current inputs move on; the restore must keep the digest the cached image was built from.
    MARKER_DIGEST="fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
    CURRENT_PROFILE_IMAGE_ID=""
    if restore_profile_runtime_image_cache "${COLIMA_PROFILE}" "sha256:cached-runtime-image" "0"; then
      echo "restore with a stale source epoch unexpectedly succeeded" >&2
      exit 1
    fi
    restore_profile_runtime_image_cache "${COLIMA_PROFILE}" "sha256:cached-runtime-image" "1234567890"

    printf "save_count=%s\n" "${SAVE_COUNT}"
    printf "load_count=%s\n" "${LOAD_COUNT}"
    printf "marker_count=%s\n" "${MARKER_COUNT}"
    printf "cache_path=%s\n" "$(profile_runtime_image_cache_path "${COLIMA_PROFILE}")"
    printf "cache_metadata=%s\n" "$(profile_runtime_image_cache_metadata_path "${COLIMA_PROFILE}")"
    printf "cache_image_id=%s\n" "$(profile_runtime_image_cache_value "${COLIMA_PROFILE}" image_id)"
    printf "cache_epoch=%s\n" "$(profile_runtime_image_cache_value "${COLIMA_PROFILE}" source_date_epoch)"
    printf "cache_digest=%s\n" "$(profile_runtime_image_cache_value "${COLIMA_PROFILE}" build_inputs_sha256)"
  ' _ \
    "${WORKCELL_FUNCTIONS_COPY}" \
    "${COLIMA_ROOT}" \
    "${RUNTIME_IMAGE_CACHE_RECORD}" \
    "${RUNTIME_IMAGE_CACHE_EXPORT_SOURCE}"
)"
grep -q '^save_count=1$' <<<"${runtime_image_cache_output}"
grep -q '^load_count=1$' <<<"${runtime_image_cache_output}"
grep -q '^marker_count=1$' <<<"${runtime_image_cache_output}"
grep -q '^cache_image_id=sha256:cached-runtime-image$' <<<"${runtime_image_cache_output}"
grep -q '^cache_epoch=1234567890$' <<<"${runtime_image_cache_output}"
grep -q '^wcl-cache-fixture|image save -o ' "${RUNTIME_IMAGE_CACHE_RECORD}"
grep -q '^wcl-cache-fixture|image load -i ' "${RUNTIME_IMAGE_CACHE_RECORD}"
grep -q '^cache_digest=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef$' <<<"${runtime_image_cache_output}"
grep -q '^marker=sha256:cached-runtime-image digest=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef$' "${RUNTIME_IMAGE_CACHE_RECORD}"

runtime_image_cache_prune_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    WORKCELL_STATE_ROOT="$2"
    WORKCELL_RUNTIME_IMAGE_CACHE_MAX_BYTES=3000
    WORKCELL_RUNTIME_IMAGE_CACHE_KEEP_RECENT=1
    WORKCELL_RUNTIME_IMAGE_CACHE_STALE_MINUTES=0
    validate_colima_profile_name() { :; }
    current_target_kind() { printf "local_vm\n"; }
    current_target_provider() { printf "colima\n"; }
    cache_dir="$(profile_runtime_image_cache_dir)"
    mkdir -p "${cache_dir}"
    make_cache_entry() {
      local name="$1"
      local timestamp="$2"
      head -c 2048 /dev/zero >"${cache_dir}/${name}.tar"
      printf "image_id=sha256:%s\nsource_date_epoch=0\n" "${name}" >"${cache_dir}/${name}.env"
      touch -t "${timestamp}" "${cache_dir}/${name}.tar" "${cache_dir}/${name}.env"
    }
    make_cache_entry old-one 202001010000
    make_cache_entry old-two 202001020000
    make_cache_entry newest 202001030000
    printf "orphan\n" >"${cache_dir}/orphan-tar.tar"
    printf "orphan\n" >"${cache_dir}/orphan-env.env"
    touch -t 202001010000 "${cache_dir}/orphan-tar.tar" "${cache_dir}/orphan-env.env"
    prune_runtime_image_cache_dir "${cache_dir}"
    printf "old_one_exists=%s\n" "$([[ -e "${cache_dir}/old-one.tar" ]] && printf 1 || printf 0)"
    printf "old_two_exists=%s\n" "$([[ -e "${cache_dir}/old-two.tar" ]] && printf 1 || printf 0)"
    printf "newest_exists=%s\n" "$([[ -e "${cache_dir}/newest.tar" ]] && printf 1 || printf 0)"
    printf "orphan_tar_exists=%s\n" "$([[ -e "${cache_dir}/orphan-tar.tar" ]] && printf 1 || printf 0)"
    printf "orphan_env_exists=%s\n" "$([[ -e "${cache_dir}/orphan-env.env" ]] && printf 1 || printf 0)"
  ' _ \
    "${WORKCELL_FUNCTIONS_COPY}" \
    "${TMP_DIR}/runtime-image-cache-prune-state"
)"
grep -q '^old_one_exists=0$' <<<"${runtime_image_cache_prune_output}"
grep -q '^old_two_exists=0$' <<<"${runtime_image_cache_prune_output}"
grep -q '^newest_exists=1$' <<<"${runtime_image_cache_prune_output}"
grep -q '^orphan_tar_exists=0$' <<<"${runtime_image_cache_prune_output}"
grep -q '^orphan_env_exists=0$' <<<"${runtime_image_cache_prune_output}"

DETACHED_CAPTURE_STATE_FILE="${DETACHED_STATE_DIR}/captured-session-assurance"
DETACHED_CAPTURE_FILE_TRACE_LOG="${DETACHED_STATE_DIR}/captured-session.file-trace.log"
DETACHED_CAPTURE_AUDIT_SOURCE="${DETACHED_STATE_DIR}/container-session-assurance"
DETACHED_CAPTURE_FILE_TRACE_SOURCE="${DETACHED_STATE_DIR}/container-session.file-trace.log"
DETACHED_CAPTURE_RECORD="${DETACHED_STATE_DIR}/capture-record.log"
printf 'lower-assurance-package-mutation\n' >"${DETACHED_CAPTURE_AUDIT_SOURCE}"
printf 'event=watch-start\n' >"${DETACHED_CAPTURE_FILE_TRACE_SOURCE}"
capture_probe_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    COLIMA_PROFILE="wcl-detached-fixture"
    HOST_DOCKER_BIN="/bin/false"
    SESSION_AUDIT_STATE_FILE="$2"
    SESSION_AUDIT_CONTAINER_FILE="/var/lib/workcell/session-assurance"
    FILE_TRACE_LOG_PATH="$3"
    SESSION_FILE_TRACE_CONTAINER_FILE="/var/tmp/workcell-file-trace.log"
    STUB_AUDIT_SOURCE="$4"
    STUB_FILE_TRACE_SOURCE="$5"
    STUB_RECORD="$6"
    revalidate_recorded_host_output_path() { printf "%s\n" "$1"; }
    run_profile_docker_command() {
      local profile="$1"
      shift
      printf "%s|%s|%s|%s\n" "${profile}" "$1" "$2" "$3" >>"${STUB_RECORD}"
      case "$2" in
        *:/var/lib/workcell/session-assurance|*:/run/workcell/session-assurance)
          cp "${STUB_AUDIT_SOURCE}" "$3"
          ;;
        *:/var/tmp/workcell-file-trace.log)
          cp "${STUB_FILE_TRACE_SOURCE}" "$3"
          ;;
        *)
          return 1
          ;;
      esac
    }
    run_workcell_docker_client_command() {
      echo "ambient-docker-client" >>"${STUB_RECORD}"
      return 99
    }
    append_audit_record() { printf "audit-record|%s\n" "$*" >>"${STUB_RECORD}"; }
    capture_session_audit_state "workcell-session-fixture"
    capture_session_file_trace "workcell-session-fixture"
    printf "audit=%s\n" "$(cat "${SESSION_AUDIT_STATE_FILE}")"
    printf "trace=%s\n" "$(cat "${FILE_TRACE_LOG_PATH}")"
  ' _ \
    "${WORKCELL_FUNCTIONS_COPY}" \
    "${DETACHED_CAPTURE_STATE_FILE}" \
    "${DETACHED_CAPTURE_FILE_TRACE_LOG}" \
    "${DETACHED_CAPTURE_AUDIT_SOURCE}" \
    "${DETACHED_CAPTURE_FILE_TRACE_SOURCE}" \
    "${DETACHED_CAPTURE_RECORD}"
)"
grep -q '^audit=lower-assurance-package-mutation$' <<<"${capture_probe_output}"
grep -q '^trace=event=watch-start$' <<<"${capture_probe_output}"
grep -q '^wcl-detached-fixture|cp|workcell-session-fixture:/var/lib/workcell/session-assurance|' "${DETACHED_CAPTURE_RECORD}"
grep -q '^wcl-detached-fixture|cp|workcell-session-fixture:/var/tmp/workcell-file-trace.log|' "${DETACHED_CAPTURE_RECORD}"
if grep -q 'ambient-docker-client' "${DETACHED_CAPTURE_RECORD}"; then
  echo "Detached artifact capture unexpectedly used the ambient host docker client" >&2
  exit 1
fi
if grep -q '^audit-record|' "${DETACHED_CAPTURE_RECORD}"; then
  echo "Successful session capture recorded a capture failure" >&2
  exit 1
fi

# docker cp without -L copies an in-container symlink as a host symlink. The
# stub reproduces that: a container actor must not plant a host link at the
# capture destination or make the launcher chmod the link target.
SYMLINK_CAPTURE_DIR="${DETACHED_STATE_DIR}/symlink-capture"
mkdir -p "${SYMLINK_CAPTURE_DIR}/audit"
printf 'victim\n' >"${SYMLINK_CAPTURE_DIR}/victim"
chmod 0755 "${SYMLINK_CAPTURE_DIR}/victim"
printf 'preexisting-trace\n' >"${SYMLINK_CAPTURE_DIR}/trace.log"
bash -lc '
  set -euo pipefail
  source "$1"
  trap - EXIT
  COLIMA_PROFILE="wcl-detached-fixture"
  SESSION_AUDIT_STATE_FILE="$2/audit/session-assurance"
  SESSION_AUDIT_CONTAINER_FILE="/var/lib/workcell/session-assurance"
  FILE_TRACE_LOG_PATH="$2/trace.log"
  SESSION_FILE_TRACE_CONTAINER_FILE="/var/tmp/workcell-file-trace.log"
  VICTIM="$2/victim"
  revalidate_recorded_host_output_path() { printf "%s\n" "$1"; }
  run_profile_docker_command() {
    rm -f "$4"
    ln -s "${VICTIM}" "$4"
  }
  append_audit_record() { :; }
  capture_session_audit_state "workcell-session-fixture"
  capture_session_file_trace "workcell-session-fixture" 2>/dev/null
' _ "${WORKCELL_FUNCTIONS_COPY}" "${SYMLINK_CAPTURE_DIR}"
if [[ -L "${SYMLINK_CAPTURE_DIR}/audit/session-assurance" || -L "${SYMLINK_CAPTURE_DIR}/trace.log" ]]; then
  echo "Session capture published a container-planted symlink on the host" >&2
  exit 1
fi
if [[ -z "$(find "${SYMLINK_CAPTURE_DIR}/victim" -perm 0755)" ]]; then
  echo "Session capture changed the mode of a container-chosen host file" >&2
  exit 1
fi
grep -qx 'preexisting-trace' "${SYMLINK_CAPTURE_DIR}/trace.log"
if [[ -n "$(find "${SYMLINK_CAPTURE_DIR}" -name '.workcell-cp.*')" ]]; then
  echo "Session capture left a staging directory behind" >&2
  exit 1
fi

# The capture destination itself may be a link or a directory. On copy failure
# the launcher must not append to or chmod it. Publication replaces a link at
# the destination and never follows it, and it fails on a directory. Each
# failure is recorded in the audit log.
LINKED_DEST_DIR="${DETACHED_STATE_DIR}/linked-capture-destination"
mkdir -p "${LINKED_DEST_DIR}/victim-dir" "${LINKED_DEST_DIR}/trace-dir.log"
: >"${LINKED_DEST_DIR}/victim"
chmod 0755 "${LINKED_DEST_DIR}/victim"
ln -s "${LINKED_DEST_DIR}/victim" "${LINKED_DEST_DIR}/trace-file-link.log"
ln -s "${LINKED_DEST_DIR}/victim-dir" "${LINKED_DEST_DIR}/trace-dir-link.log"
linked_capture_output="$(
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    COLIMA_PROFILE="wcl-detached-fixture"
    SESSION_ID="session-fixture"
    SESSION_FILE_TRACE_CONTAINER_FILE="/var/tmp/workcell-file-trace.log"
    STAGED_RECORD="$3"
    revalidate_recorded_host_output_path() { printf "%s\n" "$1"; }
    append_audit_record() { printf "audit-record|%s\n" "$*"; }
    run_profile_docker_command() { return 1; }
    FILE_TRACE_LOG_PATH="$2/trace-file-link.log"
    capture_session_file_trace "workcell-session-fixture" 2>/dev/null
    run_profile_docker_command() {
      printf "%s\n" "$4" >>"${STAGED_RECORD}"
      printf "container-trace\n" >"$4"
    }
    FILE_TRACE_LOG_PATH="$2/trace-dir-link.log"
    capture_session_file_trace "workcell-session-fixture" 2>/dev/null
    FILE_TRACE_LOG_PATH="$2/trace-dir.log"
    capture_session_file_trace "workcell-session-fixture" 2>/dev/null
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${LINKED_DEST_DIR}" "${DETACHED_STATE_DIR}/linked-capture-staged.record"
)"
if [[ -s "${LINKED_DEST_DIR}/victim" ]] || [[ -z "$(find "${LINKED_DEST_DIR}/victim" -perm 0755)" ]]; then
  echo "Session capture wrote through or changed the mode of a linked destination" >&2
  exit 1
fi
if [[ -n "$(find "${LINKED_DEST_DIR}/victim-dir" "${LINKED_DEST_DIR}/trace-dir.log" -mindepth 1)" ]]; then
  echo "Session capture moved a file into a directory at or behind the destination" >&2
  exit 1
fi
if [[ -L "${LINKED_DEST_DIR}/trace-dir-link.log" ]] || ! grep -qx 'container-trace' "${LINKED_DEST_DIR}/trace-dir-link.log"; then
  echo "Session capture did not replace a linked destination with the captured file" >&2
  exit 1
fi
if [[ "$(wc -l <"${DETACHED_STATE_DIR}/linked-capture-staged.record")" -ne 2 ]] ||
  grep -qF "${LINKED_DEST_DIR}" "${DETACHED_STATE_DIR}/linked-capture-staged.record"; then
  echo "Session capture staged a container copy next to the destination" >&2
  exit 1
fi
if [[ "$(grep -c '^audit-record|wcl-detached-fixture event=file-trace-capture-failed session_id=session-fixture container=workcell-session-fixture container_path=/var/tmp/workcell-file-trace.log$' <<<"${linked_capture_output}")" -ne 2 ]]; then
  echo "Session capture failure was not recorded in the audit log" >&2
  printf '%s\n' "${linked_capture_output}" >&2
  exit 1
fi

mkdir -p "${DETACHED_STATE_DIR}" "$(dirname "${DETACHED_WORKSPACE}")"
cat >"${DETACHED_DEBUG_LOG}" <<EOF
debug-log: detached session observability fixture
EOF
cat >"${DETACHED_FILE_TRACE_LOG}" <<EOF
file-trace: detached session observability fixture
EOF
cat >"${DETACHED_TRANSCRIPT_LOG}" <<EOF
transcript: detached session observability fixture
EOF
cat >"${DETACHED_BACKEND}" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail

cmd="${1:-}"
shift || true

STATE_FILE="${SESSION_BACKEND_STATE_FILE:?}"
AUDIT_LOG="${SESSION_BACKEND_AUDIT_LOG:?}"
SESSION_ID="${SESSION_BACKEND_SESSION_ID:?}"
WORKSPACE_PATH="${SESSION_BACKEND_WORKSPACE_PATH:?}"
DEBUG_LOG_PATH="${SESSION_BACKEND_DEBUG_LOG_PATH:?}"
FILE_TRACE_LOG_PATH="${SESSION_BACKEND_FILE_TRACE_LOG_PATH:?}"
TRANSCRIPT_LOG_PATH="${SESSION_BACKEND_TRANSCRIPT_LOG_PATH:?}"

write_state() {
  local status="$1"
  local live_status="$2"
  local timeline_seq="$3"
  local finished_at="${4:-}"
  local exit_status="${5:-}"
  local final_assurance="${6:-}"

  {
    printf 'status=%q\n' "${status}"
    printf 'live_status=%q\n' "${live_status}"
    printf 'timeline_seq=%q\n' "${timeline_seq}"
    printf 'finished_at=%q\n' "${finished_at}"
    printf 'exit_status=%q\n' "${exit_status}"
    printf 'final_assurance=%q\n' "${final_assurance}"
  } >"${STATE_FILE}"
}

load_state() {
  # shellcheck disable=SC1090
  source "${STATE_FILE}"
}

append_audit_line() {
  printf '%s\n' "$*" >>"${AUDIT_LOG}"
}

case "${cmd}" in
  start)
    mkdir -p "$(dirname "${STATE_FILE}")" "$(dirname "${AUDIT_LOG}")" "$(dirname "${WORKSPACE_PATH}")"
    write_state "running" "running" 1
    append_audit_line "timestamp=2026-04-08T13:00:00Z event=launch session_id=${SESSION_ID} control_mode=detached live_status=running workspace=${WORKSPACE_PATH} git_branch=${SESSION_BACKEND_GIT_BRANCH:-unknown} debug_log_path=${DEBUG_LOG_PATH} file_trace_log_path=${FILE_TRACE_LOG_PATH} transcript_log_path=${TRANSCRIPT_LOG_PATH}"
    cat <<EOF_START
session_id=${SESSION_ID}
status=running
live_status=running
control_mode=detached
workspace=${WORKSPACE_PATH}
git_branch=${SESSION_BACKEND_GIT_BRANCH:-unknown}
debug_log_path=${DEBUG_LOG_PATH}
file_trace_log_path=${FILE_TRACE_LOG_PATH}
transcript_log_path=${TRANSCRIPT_LOG_PATH}
EOF_START
    ;;
  attach)
    load_state
    cat <<EOF_ATTACH
session_id=${SESSION_ID}
status=${status}
live_status=${live_status}
control_mode=detached
workspace=${WORKSPACE_PATH}
git_branch=${SESSION_BACKEND_GIT_BRANCH:-unknown}
transcript_log_path=${TRANSCRIPT_LOG_PATH}
EOF_ATTACH
    ;;
  send)
    load_state
    command_text="${1:-}"
    shift || true
    timeline_seq=$((timeline_seq + 1))
    write_state "${status}" "${live_status}" "${timeline_seq}"
    append_audit_line "timestamp=2026-04-08T13:01:00Z event=command session_id=${SESSION_ID} timeline_seq=${timeline_seq} command=${command_text} argv=${command_text} source=attach"
    printf 'sent=%s\n' "${command_text}"
    printf 'timeline_seq=%s\n' "${timeline_seq}"
    ;;
  stop)
    load_state
    timeline_seq=$((timeline_seq + 1))
    write_state "exited" "stopped" "${timeline_seq}" "2026-04-08T13:02:00Z" "0" "managed-mutable"
    append_audit_line "timestamp=2026-04-08T13:02:00Z event=exit session_id=${SESSION_ID} timeline_seq=${timeline_seq} exit_status=0 final_assurance=managed-mutable"
    cat <<EOF_STOP
session_id=${SESSION_ID}
status=exited
live_status=stopped
finished_at=2026-04-08T13:02:00Z
exit_status=0
final_assurance=managed-mutable
EOF_STOP
    ;;
  show)
    load_state
    cat <<EOF_SHOW
{
  "session_id": "${SESSION_ID}",
  "status": "${status}",
  "live_status": "${live_status}",
  "control_mode": "detached",
  "workspace": "${WORKSPACE_PATH}",
  "git_branch": "${SESSION_BACKEND_GIT_BRANCH:-unknown}",
  "initial_assurance": "managed-mutable",
  "current_assurance": "managed-mutable",
  "final_assurance": "${final_assurance}",
  "audit_log_path": "${AUDIT_LOG}",
  "debug_log_path": "${DEBUG_LOG_PATH}",
  "file_trace_log_path": "${FILE_TRACE_LOG_PATH}",
  "transcript_log_path": "${TRANSCRIPT_LOG_PATH}",
  "timeline_seq": ${timeline_seq}
}
EOF_SHOW
    ;;
  export)
    load_state
    {
      echo '{'
      printf '  "session": {\n'
      printf '    "session_id": "%s",\n' "${SESSION_ID}"
      printf '    "status": "%s",\n' "${status}"
      printf '    "live_status": "%s",\n' "${live_status}"
      printf '    "control_mode": "detached",\n'
      printf '    "workspace": "%s",\n' "${WORKSPACE_PATH}"
      printf '    "git_branch": "%s",\n' "${SESSION_BACKEND_GIT_BRANCH:-unknown}"
      printf '    "audit_log_path": "%s",\n' "${AUDIT_LOG}"
      printf '    "debug_log_path": "%s",\n' "${DEBUG_LOG_PATH}"
      printf '    "file_trace_log_path": "%s",\n' "${FILE_TRACE_LOG_PATH}"
      printf '    "transcript_log_path": "%s"\n' "${TRANSCRIPT_LOG_PATH}"
      printf '  },\n'
      echo '  "audit_records": ['
      first=1
      while IFS= read -r line; do
        [[ -z "${line}" ]] && continue
        case "${line}" in
          *"session_id=${SESSION_ID}"*)
            if [[ "${first}" -eq 0 ]]; then
              echo ','
            fi
            first=0
            printf '    "%s"' "${line}"
            ;;
        esac
      done <"${AUDIT_LOG}"
      if [[ "${first}" -eq 0 ]]; then
        echo
      fi
      echo '  ]'
      echo '}'
    }
    ;;
  *)
    echo "unknown session backend command: ${cmd}" >&2
    exit 2
    ;;
esac
EOF
chmod +x "${DETACHED_BACKEND}"

start_output="$(
  SESSION_BACKEND_STATE_FILE="${DETACHED_STATE_FILE}" \
    SESSION_BACKEND_AUDIT_LOG="${DETACHED_AUDIT_LOG}" \
    SESSION_BACKEND_SESSION_ID="${DETACHED_SESSION}" \
    SESSION_BACKEND_WORKSPACE_PATH="${DETACHED_WORKSPACE}" \
    SESSION_BACKEND_GIT_BRANCH="${DETACHED_BRANCH}" \
    SESSION_BACKEND_DEBUG_LOG_PATH="${DETACHED_DEBUG_LOG}" \
    SESSION_BACKEND_FILE_TRACE_LOG_PATH="${DETACHED_FILE_TRACE_LOG}" \
    SESSION_BACKEND_TRANSCRIPT_LOG_PATH="${DETACHED_TRANSCRIPT_LOG}" \
    "${DETACHED_BACKEND}" start
)"
grep -q "^session_id=${DETACHED_SESSION}$" <<<"${start_output}"
grep -q '^status=running$' <<<"${start_output}"
grep -q '^live_status=running$' <<<"${start_output}"
grep -q "^control_mode=detached$" <<<"${start_output}"
grep -q "^workspace=${DETACHED_WORKSPACE}$" <<<"${start_output}"
grep -q "^git_branch=${DETACHED_BRANCH}$" <<<"${start_output}"
grep -q "^debug_log_path=${DETACHED_DEBUG_LOG}$" <<<"${start_output}"
grep -q "^file_trace_log_path=${DETACHED_FILE_TRACE_LOG}$" <<<"${start_output}"
grep -q "^transcript_log_path=${DETACHED_TRANSCRIPT_LOG}$" <<<"${start_output}"

attach_output="$(
  SESSION_BACKEND_STATE_FILE="${DETACHED_STATE_FILE}" \
    SESSION_BACKEND_AUDIT_LOG="${DETACHED_AUDIT_LOG}" \
    SESSION_BACKEND_SESSION_ID="${DETACHED_SESSION}" \
    SESSION_BACKEND_WORKSPACE_PATH="${DETACHED_WORKSPACE}" \
    SESSION_BACKEND_GIT_BRANCH="${DETACHED_BRANCH}" \
    SESSION_BACKEND_DEBUG_LOG_PATH="${DETACHED_DEBUG_LOG}" \
    SESSION_BACKEND_FILE_TRACE_LOG_PATH="${DETACHED_FILE_TRACE_LOG}" \
    SESSION_BACKEND_TRANSCRIPT_LOG_PATH="${DETACHED_TRANSCRIPT_LOG}" \
    "${DETACHED_BACKEND}" attach
)"
grep -q "^session_id=${DETACHED_SESSION}$" <<<"${attach_output}"
grep -q '^status=running$' <<<"${attach_output}"
grep -q '^live_status=running$' <<<"${attach_output}"
grep -q "^workspace=${DETACHED_WORKSPACE}$" <<<"${attach_output}"
grep -q "^git_branch=${DETACHED_BRANCH}$" <<<"${attach_output}"
grep -q "^transcript_log_path=${DETACHED_TRANSCRIPT_LOG}$" <<<"${attach_output}"

send_output="$(
  SESSION_BACKEND_STATE_FILE="${DETACHED_STATE_FILE}" \
    SESSION_BACKEND_AUDIT_LOG="${DETACHED_AUDIT_LOG}" \
    SESSION_BACKEND_SESSION_ID="${DETACHED_SESSION}" \
    SESSION_BACKEND_WORKSPACE_PATH="${DETACHED_WORKSPACE}" \
    SESSION_BACKEND_GIT_BRANCH="${DETACHED_BRANCH}" \
    SESSION_BACKEND_DEBUG_LOG_PATH="${DETACHED_DEBUG_LOG}" \
    SESSION_BACKEND_FILE_TRACE_LOG_PATH="${DETACHED_FILE_TRACE_LOG}" \
    SESSION_BACKEND_TRANSCRIPT_LOG_PATH="${DETACHED_TRANSCRIPT_LOG}" \
    "${DETACHED_BACKEND}" send "plan-next-step"
)"
grep -q '^sent=plan-next-step$' <<<"${send_output}"
grep -q '^timeline_seq=2$' <<<"${send_output}"
grep -q "event=command session_id=${DETACHED_SESSION} timeline_seq=2 command=plan-next-step argv=plan-next-step source=attach" "${DETACHED_AUDIT_LOG}"

show_output="$(
  SESSION_BACKEND_STATE_FILE="${DETACHED_STATE_FILE}" \
    SESSION_BACKEND_AUDIT_LOG="${DETACHED_AUDIT_LOG}" \
    SESSION_BACKEND_SESSION_ID="${DETACHED_SESSION}" \
    SESSION_BACKEND_WORKSPACE_PATH="${DETACHED_WORKSPACE}" \
    SESSION_BACKEND_GIT_BRANCH="${DETACHED_BRANCH}" \
    SESSION_BACKEND_DEBUG_LOG_PATH="${DETACHED_DEBUG_LOG}" \
    SESSION_BACKEND_FILE_TRACE_LOG_PATH="${DETACHED_FILE_TRACE_LOG}" \
    SESSION_BACKEND_TRANSCRIPT_LOG_PATH="${DETACHED_TRANSCRIPT_LOG}" \
    "${DETACHED_BACKEND}" show
)"
grep -q "^  \"session_id\": \"${DETACHED_SESSION}\"" <<<"${show_output}"
grep -q '^  "status": "running",$' <<<"${show_output}"
grep -q '^  "live_status": "running",$' <<<"${show_output}"
grep -q '^  "control_mode": "detached",$' <<<"${show_output}"
grep -q "^  \"workspace\": \"${DETACHED_WORKSPACE}\",$" <<<"${show_output}"
grep -q "^  \"git_branch\": \"${DETACHED_BRANCH}\",$" <<<"${show_output}"
grep -q "^  \"audit_log_path\": \"${DETACHED_AUDIT_LOG}\",$" <<<"${show_output}"
grep -q "^  \"debug_log_path\": \"${DETACHED_DEBUG_LOG}\",$" <<<"${show_output}"
grep -q "^  \"file_trace_log_path\": \"${DETACHED_FILE_TRACE_LOG}\",$" <<<"${show_output}"
grep -q "^  \"transcript_log_path\": \"${DETACHED_TRANSCRIPT_LOG}\",$" <<<"${show_output}"

stop_output="$(
  SESSION_BACKEND_STATE_FILE="${DETACHED_STATE_FILE}" \
    SESSION_BACKEND_AUDIT_LOG="${DETACHED_AUDIT_LOG}" \
    SESSION_BACKEND_SESSION_ID="${DETACHED_SESSION}" \
    SESSION_BACKEND_WORKSPACE_PATH="${DETACHED_WORKSPACE}" \
    SESSION_BACKEND_GIT_BRANCH="${DETACHED_BRANCH}" \
    SESSION_BACKEND_DEBUG_LOG_PATH="${DETACHED_DEBUG_LOG}" \
    SESSION_BACKEND_FILE_TRACE_LOG_PATH="${DETACHED_FILE_TRACE_LOG}" \
    SESSION_BACKEND_TRANSCRIPT_LOG_PATH="${DETACHED_TRANSCRIPT_LOG}" \
    "${DETACHED_BACKEND}" stop
)"
grep -q "^session_id=${DETACHED_SESSION}$" <<<"${stop_output}"
grep -q '^status=exited$' <<<"${stop_output}"
grep -q '^live_status=stopped$' <<<"${stop_output}"
grep -q '^exit_status=0$' <<<"${stop_output}"
grep -q '^final_assurance=managed-mutable$' <<<"${stop_output}"

export_fixture="$(
  SESSION_BACKEND_STATE_FILE="${DETACHED_STATE_FILE}" \
    SESSION_BACKEND_AUDIT_LOG="${DETACHED_AUDIT_LOG}" \
    SESSION_BACKEND_SESSION_ID="${DETACHED_SESSION}" \
    SESSION_BACKEND_WORKSPACE_PATH="${DETACHED_WORKSPACE}" \
    SESSION_BACKEND_GIT_BRANCH="${DETACHED_BRANCH}" \
    SESSION_BACKEND_DEBUG_LOG_PATH="${DETACHED_DEBUG_LOG}" \
    SESSION_BACKEND_FILE_TRACE_LOG_PATH="${DETACHED_FILE_TRACE_LOG}" \
    SESSION_BACKEND_TRANSCRIPT_LOG_PATH="${DETACHED_TRANSCRIPT_LOG}" \
    "${DETACHED_BACKEND}" export
)"
grep -q "^    \"session_id\": \"${DETACHED_SESSION}\"" <<<"${export_fixture}"
grep -q '^    "status": "exited",$' <<<"${export_fixture}"
grep -q '^    "live_status": "stopped",$' <<<"${export_fixture}"
grep -q '^    "control_mode": "detached",$' <<<"${export_fixture}"
grep -q "^    \"workspace\": \"${DETACHED_WORKSPACE}\",$" <<<"${export_fixture}"
grep -q "^    \"git_branch\": \"${DETACHED_BRANCH}\",$" <<<"${export_fixture}"
grep -q "^    \"audit_log_path\": \"${DETACHED_AUDIT_LOG}\",$" <<<"${export_fixture}"
grep -q '^  "audit_records": \[$' <<<"${export_fixture}"
grep -Fq "workspace=${WORKSPACE_A}/.git/" <<<"${start_output}"
grep -q "event=launch session_id=${DETACHED_SESSION}" "${DETACHED_AUDIT_LOG}"
grep -q "event=exit session_id=${DETACHED_SESSION} timeline_seq=3 exit_status=0 final_assurance=managed-mutable" "${DETACHED_AUDIT_LOG}"
grep -q "event=command session_id=${DETACHED_SESSION} timeline_seq=2 command=plan-next-step argv=plan-next-step source=attach" "${DETACHED_AUDIT_LOG}"
grep -q 'debug-log: detached session observability fixture' "${DETACHED_DEBUG_LOG}"
grep -q 'file-trace: detached session observability fixture' "${DETACHED_FILE_TRACE_LOG}"
grep -q 'transcript: detached session observability fixture' "${DETACHED_TRANSCRIPT_LOG}"

# session snapshot on a running session: the capture runs between docker pause
# and docker unpause, and a failed capture still unpauses and audits nothing.
run_paused_snapshot_fixture() {
  local git_head="$1"
  local log="$2"

  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    LOG="$2"
    WORKSPACE="$3"
    GIT_HEAD="$4"
    STORE_ROOT="$5"
    HOST_GIT_BIN="$(command -v git)"
    resolve_host_tool() { printf "/bin/false\n"; }
    sanitize_host_docker_env() { :; }
    session_run_cli_with_roots() {
      printf "session_id=snapshot-fixture\nprofile=wcl-snapshot-fixture\ncontainer_name=workcell-snapshot-fixture\n"
      printf "workspace=%s\ngit_head=%s\norigin_hash=0000000000000000000000000000000000000000000000000000000000000001\npause=1\n" "${WORKSPACE}" "${GIT_HEAD}"
    }
    session_snapshot_store_root() { printf "%s\n" "${STORE_ROOT}"; }
    load_session_runtime_metadata() { :; }
    run_profile_docker_command() {
      printf "docker|%s|%s\n" "$2" "$3" >>"${LOG}"
      [[ "$2" != pause || -z "${SNAPSHOT_FIXTURE_PAUSE_FAILS:-}" ]]
    }
    append_session_control_audit_record() { printf "audit|%s\n" "$3" >>"${LOG}"; }
    eval "real_$(declare -f run_go_hostutil_preserve_exit)"
    run_go_hostutil_preserve_exit() {
      if [[ "$1" == "session-snapshot-capture-cli" ]]; then printf "capture\n" >>"${LOG}"; fi
      real_run_go_hostutil_preserve_exit "$@"
    }
    session_snapshot_main --id snapshot-fixture
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${log}" "${WORKSPACE_A}" "${git_head}" "${TMP_DIR}/paused-snapshot-store"
}
PAUSED_SNAPSHOT_LOG="${TMP_DIR}/paused-snapshot.log"
run_paused_snapshot_fixture "${GIT_BASE}" "${PAUSED_SNAPSHOT_LOG}" >/dev/null
[[ "$(cat "${PAUSED_SNAPSHOT_LOG}")" == "$(printf 'docker|pause|workcell-snapshot-fixture\ncapture\ndocker|unpause|workcell-snapshot-fixture\naudit|session_snapshot')" ]]
PAUSED_SNAPSHOT_FAIL_LOG="${TMP_DIR}/paused-snapshot-fail.log"
if run_paused_snapshot_fixture "0000000000000000000000000000000000000000" "${PAUSED_SNAPSHOT_FAIL_LOG}" >/dev/null 2>&1; then
  echo "session snapshot succeeded with a missing git head" >&2
  exit 1
fi
[[ "$(cat "${PAUSED_SNAPSHOT_FAIL_LOG}")" == "$(printf 'docker|pause|workcell-snapshot-fixture\ncapture\ndocker|unpause|workcell-snapshot-fixture')" ]]
# A pause request that reports failure may still have been applied, so cleanup
# unpauses and never captures.
PAUSED_SNAPSHOT_AMBIGUOUS_LOG="${TMP_DIR}/paused-snapshot-ambiguous.log"
if SNAPSHOT_FIXTURE_PAUSE_FAILS=1 run_paused_snapshot_fixture "${GIT_BASE}" "${PAUSED_SNAPSHOT_AMBIGUOUS_LOG}" >/dev/null 2>&1; then
  echo "session snapshot succeeded after a failed pause" >&2
  exit 1
fi
[[ "$(cat "${PAUSED_SNAPSHOT_AMBIGUOUS_LOG}")" == "$(printf 'docker|pause|workcell-snapshot-fixture\ndocker|unpause|workcell-snapshot-fixture')" ]]

# session fork: the plan comes from the signed audit chain of the parent, and
# each child applies the snapshot tree on the parent launch commit. The child
# launch is replaced by the workspace step, because the scenario has no docker.
FORK_PROFILE="wcl-fork-scenario-$$"
FORK_PARENT="20260408T160000Z-77777777-$$"
FORK_TARGET_STATE_DIR="${WORKCELL_STATE_ROOT}/targets/local_vm/colima/${FORK_PROFILE}"
FORK_AUDIT_LOG="${FORK_TARGET_STATE_DIR}/workcell.audit.log"
FORK_ORIGIN="${TMP_DIR}/fork-origin"
FORK_CLONE="${TMP_DIR}/fork-clone"
mkdir -p "${FORK_TARGET_STATE_DIR}/sessions"
git init -q "${FORK_ORIGIN}"
printf 'base\n' >"${FORK_ORIGIN}/tracked.txt"
git -C "${FORK_ORIGIN}" add tracked.txt
git -C "${FORK_ORIGIN}" -c user.name='Workcell Test' -c user.email='workcell@example.com' commit -qm base
FORK_BASE="$(git -C "${FORK_ORIGIN}" rev-parse HEAD)"
git clone -q "${FORK_ORIGIN}" "${FORK_CLONE}"
printf 'changed\n' >"${FORK_CLONE}/tracked.txt"
printf 'parent-only\n' >"${FORK_CLONE}/.fork-marker"
FORK_STORE="$(snapshot_store_for "${FORK_ORIGIN}")"
cat >"${FORK_TARGET_STATE_DIR}/sessions/${FORK_PARENT}.json" <<EOF_JSON
{
  "version": 1,
  "session_id": "${FORK_PARENT}",
  "profile": "${FORK_PROFILE}",
  "target_provider": "colima",
  "agent": "codex",
  "mode": "strict",
  "status": "exited",
  "live_status": "stopped",
  "workspace": "${FORK_CLONE}",
  "workspace_origin": "${FORK_ORIGIN}",
  "container_name": "workcell-${FORK_PARENT}",
  "monitor_pid": "999999",
  "session_audit_dir": "${TMP_DIR}/${FORK_PARENT}.audit",
  "git_head": "${FORK_BASE}",
  "audit_log_path": "${FORK_AUDIT_LOG}",
  "started_at": "2026-04-08T16:00:00Z",
  "finished_at": "2026-04-08T16:05:00Z",
  "exit_status": "0",
  "initial_assurance": "managed-mutable",
  "final_assurance": "managed-mutable"
}
EOF_JSON
fork_append_record() {
  bash -c 'source "$1"; trap - EXIT; shift; append_audit_record_to_path "$@"' _ "${WORKCELL_FUNCTIONS_COPY}" "${FORK_AUDIT_LOG}" "$@"
}
fork_append_record event=launch "session_id=${FORK_PARENT}" agent=codex mode=strict agent_autonomy=yolo \
  profile="${FORK_PROFILE}" injection_policy_sha256= container_assurance=managed-mutable vm_cpu=6 vm_memory_gib=12 vm_disk_gib=90 container_cpu=2 container_memory=4g workspace_origin="${FORK_ORIGIN}" workspace="${FORK_CLONE}" workspace_head="${FORK_BASE}" target_provider=colima provider_arg_count=0 execution_path=managed-tier1
fork_snapshot_id="$("${ROOT_DIR}/scripts/workcell" session snapshot --id "${FORK_PARENT}" | sed -n 's/^snapshot_id=//p')"
fork_commit="$(git --git-dir="${FORK_STORE}" rev-parse "refs/workcell/snapshots/${FORK_PARENT}/${fork_snapshot_id}")"
fork_tree="$(git --git-dir="${FORK_STORE}" rev-parse "${fork_commit}^{tree}")"

run_fork_fixture() {
  local log="$1"
  shift
  bash -lc '
    set -euo pipefail
    source "$1"
    trap - EXIT
    LOG="$2"
    shift 2
    HOST_GIT_BIN="$(command -v git)"
    session_fork_start_child() {
      local id=""
      printf "child|%s\n" "$*" >>"${LOG}"
      id="fork-child-$(grep -c "^child|" "${LOG}")-$$"
      create_isolated_session_workspace "${FORK_ORIGIN}" "${id}" >/dev/null
      printf "session_id=%s\n" "${id}"
    }
    session_fork_main "$@"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${log}" "$@"
}
export FORK_ORIGIN FORK_BASE

# Negative control: a session_snapshot record that no seal covers is refused,
# even when its commit is genuine.
fork_append_record event=session_snapshot "session_id=${FORK_PARENT}" source=host-cli snapshot_id=forged \
  "tree=${fork_tree}" "commit=${fork_commit}"
if run_fork_fixture "${TMP_DIR}/fork-forged.log" --id "${FORK_PARENT}" --snapshot forged --count 1 >/dev/null 2>"${TMP_DIR}/fork-forged.err"; then
  echo "session fork accepted an unsigned snapshot record" >&2
  exit 1
fi
grep -q 'no signed session_snapshot record forged' "${TMP_DIR}/fork-forged.err"
test ! -e "${TMP_DIR}/fork-forged.log"

# A moved store ref does not change what a child gets: fork reads the commit
# from the signed record only.
git --git-dir="${FORK_STORE}" update-ref "refs/workcell/snapshots/${FORK_PARENT}/${fork_snapshot_id}" "${FORK_BASE}"
fork_output="$(run_fork_fixture "${TMP_DIR}/fork.log" --id "${FORK_PARENT}" --snapshot "${fork_snapshot_id}" --count 2)"
fork_children="$(sed -n 's/^children=//p' <<<"${fork_output}")"
[[ "$(grep -c '^child|' "${TMP_DIR}/fork.log")" == "2" ]]
grep -Fxq "child|--agent codex --mode strict --target colima --colima-profile ${FORK_PROFILE} --workspace ${FORK_ORIGIN} --session-workspace isolated --agent-autonomy yolo --no-default-injection-policy --vm-cpu 6 --vm-memory 12 --vm-disk 90 --container-memory 4g --container-cpu 2" "${TMP_DIR}/fork.log"
for fork_child in ${fork_children//,/ }; do
  fork_child_ws="${FORK_ORIGIN}/.git/workcell-sessions/${fork_child}/repo"
  [[ "$(git -C "${fork_child_ws}" rev-parse HEAD)" == "${FORK_BASE}" ]]
  [[ "$(git -C "${fork_child_ws}" status --porcelain=v1 --untracked-files=all)" == "$(printf ' M tracked.txt\n?? .fork-marker')" ]]
  [[ "$(cat "${fork_child_ws}/.fork-marker")" == "parent-only" ]]
  test ! -e "${fork_child_ws}/.git/workcell-fork-index"
done
# printf %q escapes the comma in the audit record.
grep -Fq "event=session_fork session_id=${FORK_PARENT} source=host-cli snapshot_id=${fork_snapshot_id} parent=${FORK_PARENT} children=${fork_children//,/\\,}" "${FORK_AUDIT_LOG}"
[[ "$("${ROOT_DIR}/scripts/workcell" session verify --id "${FORK_PARENT}" | sed -n 's/^session_verify=//p')" == "verified" ]]

# Negative controls for the child workspace step: a tree that does not match
# the signed record and a commit that the store does not hold both stop it.
run_fork_workspace() {
  bash -c '
    set -euo pipefail
    source "$1"
    trap - EXIT
    HOST_GIT_BIN="$(command -v git)"
    SESSION_FORK_STORE="$2" SESSION_FORK_COMMIT="$3" SESSION_FORK_TREE="$4" SESSION_FORK_HEAD="${FORK_STUB_HEAD:-${FORK_BASE}}"
    create_isolated_session_workspace "${FORK_ORIGIN}" "$5"
  ' _ "${WORKCELL_FUNCTIONS_COPY}" "${FORK_STORE}" "$@"
}
if run_fork_workspace "${fork_commit}" "${FORK_BASE}" "fork-bad-tree-$$" >/dev/null 2>"${TMP_DIR}/fork-bad-tree.err"; then
  echo "session fork applied a tree that does not match the signed record" >&2
  exit 1
fi
grep -q 'session fork snapshot tree does not match the signed record' "${TMP_DIR}/fork-bad-tree.err"
test ! -e "${FORK_ORIGIN}/.git/workcell-sessions/fork-bad-tree-$$"
if run_fork_workspace "$(printf '0%.0s' {1..40})" "${fork_tree}" "fork-missing-$$" >/dev/null 2>&1; then
  echo "session fork used a commit that the store does not hold" >&2
  exit 1
fi
test ! -e "${FORK_ORIGIN}/.git/workcell-sessions/fork-missing-$$"
# A snapshot whose parent is not the signed launch head is refused and leaves
# no directory behind.
if FORK_STUB_HEAD="$(printf '1%.0s' {1..40})" run_fork_workspace "${fork_commit}" "${fork_tree}" "fork-bad-head-$$" >/dev/null 2>"${TMP_DIR}/fork-bad-head.err"; then
  echo "session fork accepted a snapshot parent that is not the signed launch head" >&2
  exit 1
fi
grep -q 'snapshot parent does not match the signed launch head' "${TMP_DIR}/fork-bad-head.err"
test ! -e "${FORK_ORIGIN}/.git/workcell-sessions/fork-bad-head-$$"
run_fork_workspace "${fork_commit}" "${fork_tree}" "fork-direct-$$" >/dev/null
# A dirty origin does not block a fork child, because the snapshot supplies the
# content. The same origin still blocks a plain isolated session.
printf 'dirty\n' >"${FORK_ORIGIN}/tracked.txt"
run_fork_workspace "${fork_commit}" "${fork_tree}" "fork-dirty-origin-$$" >/dev/null
[[ "$(cat "${FORK_ORIGIN}/.git/workcell-sessions/fork-dirty-origin-$$/repo/tracked.txt")" == "changed" ]]
if bash -c 'set -euo pipefail; source "$1"; trap - EXIT; HOST_GIT_BIN="$(command -v git)"; create_isolated_session_workspace "${FORK_ORIGIN}" "$2"' _ "${WORKCELL_FUNCTIONS_COPY}" "plain-dirty-origin-$$" >/dev/null 2>&1; then
  echo "plain isolated session accepted a dirty origin" >&2
  exit 1
fi
git -C "${FORK_ORIGIN}" checkout -q -- tracked.txt

# A stale acknowledgement stops the fork before the snapshot, which persists.
# The plan and the snapshot step are stubs, so the run changes no state.
fork_stale_snapshots="${TMP_DIR}/fork-stale-ack.log"
fork_stale_run() {
  FORK_STUB_ACK="$1" FORK_STUB_LOG="${fork_stale_snapshots}" bash -c '
    set -euo pipefail
    source "$1"
    trap - EXIT
    session_run_cli_with_roots() { printf "session_id=p\nneeds_snapshot=1\nack_arbitrary_command=%s\n" "${FORK_STUB_ACK}"; }
    session_snapshot_main() { echo called >>"${FORK_STUB_LOG}"; exit 0; }
    session_fork_main --id p --count 1 --allow-arbitrary-command --ack-arbitrary-command="${FORK_STUB_ACK}" -- true
  ' _ "${WORKCELL_FUNCTIONS_COPY}"
}
if fork_stale_run 2001-01-01 >/dev/null 2>"${TMP_DIR}/fork-stale-ack.err"; then
  echo "session fork accepted a stale acknowledgement" >&2
  exit 1
fi
grep -q "does not match today's UTC date" "${TMP_DIR}/fork-stale-ack.err"
test ! -e "${fork_stale_snapshots}"
# An explicit --snapshot with a stale acknowledgement stops before any child
# starts and before any audit record changes.
fork_explicit_log="${TMP_DIR}/fork-explicit-ack.log"
fork_explicit_run() {
  FORK_STUB_ACK="$1" FORK_STUB_LOG="${fork_explicit_log}" bash -c '
    set -euo pipefail
    source "$1"
    trap - EXIT
    session_run_cli_with_roots() { printf "session_id=p\nsnapshot_id=s\ncount=1\ncommit=c\ntree=t\nagent=codex\nmode=strict\nprofile=x\nworkspace_origin=/o\norigin_hash=h\nack_arbitrary_command=%s\n" "${FORK_STUB_ACK}"; }
    session_snapshot_store_root() { echo /nonexistent; }
    session_fork_start_child() { echo child >>"${FORK_STUB_LOG}"; printf "session_id=child-1\n"; }
    load_session_runtime_metadata() { SESSION_META_PROFILE=x SESSION_META_RECORD_PATH=/r; }
    append_session_control_audit_record() { echo append >>"${FORK_STUB_LOG}"; }
    sign_session_audit_head_explicit() { return 0; }
    session_fork_main --id p --snapshot s --count 1 --allow-arbitrary-command --ack-arbitrary-command="${FORK_STUB_ACK}" -- true
  ' _ "${WORKCELL_FUNCTIONS_COPY}"
}
if fork_explicit_run 2001-01-01 >/dev/null 2>&1; then
  echo "session fork accepted a stale acknowledgement with an explicit snapshot" >&2
  exit 1
fi
test ! -e "${fork_explicit_log}"
workcell_with_ack_today_utc fork_explicit_run @ACK_TODAY_UTC@ >/dev/null 2>&1 || true
grep -q child "${fork_explicit_log}"
# Negative control: today's date reaches the snapshot step.
workcell_with_ack_today_utc fork_stale_run @ACK_TODAY_UTC@ >/dev/null 2>"${TMP_DIR}/fork-fresh-ack.err" || true
grep -q called "${fork_stale_snapshots}" || {
  cat "${TMP_DIR}/fork-fresh-ack.err" >&2
  exit 1
}

# A readonly parent forks into readonly children, and an allowlist parent
# into --egress-proxy=off children. The plan is a stub, so the check covers
# only the child argument list. The .argv log holds one argument per line, so
# the egress checks match whole arguments.
fork_child_args_file="${TMP_DIR}/fork-child-args.log"
fork_args_run() {
  FORK_STUB_MUTABILITY="$1" FORK_STUB_EGRESS="${2-}" FORK_STUB_LOG="${fork_child_args_file}" bash -c '
    set -euo pipefail
    source "$1"
    trap - EXIT
    session_run_cli_with_roots() { printf "session_id=p\nsnapshot_id=s\ncount=1\ncommit=c\ntree=t\nagent=codex\nmode=strict\nprofile=x\nworkspace_origin=/o\norigin_hash=h\ncontainer_mutability=%s\negress_proxy=%s\nvm_cpu=4\nvm_memory_gib=10\nvm_disk_gib=80\ncontainer_cpu=unmanaged\ncontainer_memory=8g\n" "${FORK_STUB_MUTABILITY}" "${FORK_STUB_EGRESS}"; }
    session_snapshot_store_root() { echo /nonexistent; }
    session_fork_start_child() { echo "$*" >"${FORK_STUB_LOG}"; printf "%s\n" "$@" >"${FORK_STUB_LOG}.argv"; printf "session_id=child-1\n"; }
    load_session_runtime_metadata() { SESSION_META_PROFILE=x SESSION_META_RECORD_PATH=/r; }
    append_session_control_audit_record() { return 0; }
    sign_session_audit_head_explicit() { return 0; }
    session_fork_main --id p --snapshot s --count 1
  ' _ "${WORKCELL_FUNCTIONS_COPY}" >/dev/null 2>&1
}
fork_args_run readonly off
grep -q -- '--container-mutability readonly' "${fork_child_args_file}"
grep -qx -- '--egress-proxy=off' "${fork_child_args_file}.argv"
grep -q -- '--vm-cpu 4 --vm-memory 10 --vm-disk 80 --container-memory 8g' "${fork_child_args_file}"
# Negative control: unmanaged container CPU adds no CPU flag.
if grep -q -- '--container-cpu' "${fork_child_args_file}"; then
  echo "session fork passed a container CPU flag for an unmanaged parent" >&2
  exit 1
fi
# Negative control: an ephemeral parent adds no mutability flag.
fork_args_run ephemeral
if grep -q -- '--container-mutability' "${fork_child_args_file}"; then
  echo "session fork added a mutability flag for an ephemeral parent" >&2
  exit 1
fi
# Negative control: a parent record without egress_enforcement adds no flag.
if grep -q -- '--egress-proxy' "${fork_child_args_file}.argv"; then
  echo "session fork added an egress proxy flag for a parent without one" >&2
  exit 1
fi
fork_args_run ephemeral on
grep -qx -- '--egress-proxy=on' "${fork_child_args_file}.argv"

# A failed metadata reload or audit append still names the running children.
fork_bookkeeping_run() {
  FORK_STUB_LOAD="$1" bash -c '
    set -euo pipefail
    source "$1"
    trap - EXIT
    session_run_cli_with_roots() { printf "session_id=p\nsnapshot_id=s\ncount=1\ncommit=c\ntree=t\nagent=codex\nmode=strict\nprofile=x\nworkspace_origin=/o\norigin_hash=h\n"; }
    session_snapshot_store_root() { echo /nonexistent; }
    session_fork_start_child() { printf "session_id=child-1\n"; }
    load_session_runtime_metadata() {
      [[ "${FORK_STUB_LOAD}" == ok ]] || return 1
      SESSION_META_PROFILE=x SESSION_META_RECORD_PATH=/r
    }
    append_session_control_audit_record() { return 1; }
    sign_session_audit_head_explicit() { return 0; }
    session_fork_main --id p --snapshot s --count 1
  ' _ "${WORKCELL_FUNCTIONS_COPY}" 2>"${TMP_DIR}/fork-append.err" || true
}
fork_append_out="$(fork_bookkeeping_run ok)"
grep -Fxq 'children=child-1' <<<"${fork_append_out}"
grep -q 'could not record the fork' "${TMP_DIR}/fork-append.err"
fork_append_out="$(fork_bookkeeping_run fail)"
grep -Fxq 'children=child-1' <<<"${fork_append_out}"

# The launch record counts provider arguments, but not the command of an
# arbitrary-command parent, which fork asks for again.
fork_launch_fields() {
  FORK_STUB_ALLOW="$1" bash -c '
    source "$1"
    trap - EXIT
    set +eu
    append_audit_record() { printf "%s\n" "$@"; }
    session_git_metadata_lines() { printf "git_head=abc\n"; }
    ALLOW_ARBITRARY_COMMAND="${FORK_STUB_ALLOW}"
    PROVIDER_ARGS=(a b)
    append_launch_audit_record p managed-tier1 2>/dev/null
  ' _ "${WORKCELL_FUNCTIONS_COPY}"
}
fork_launch_fields 1 | grep -Fxq 'provider_arg_count=0'
fork_launch_fields 0 | grep -Fxq 'provider_arg_count=2'
fork_launch_fields 0 | grep -Fxq 'workspace_head=abc'

# A fork child refuses a non-detached launch and an injection policy that
# differs from the parent launch record. The shebang clears the environment,
# so these runs start bash directly, as session_fork_start_child does.
fork_child_attached="$(
  WORKCELL_SESSION_FORK_PARENT="${FORK_PARENT}" /bin/bash "${ROOT_DIR}/scripts/workcell" --agent codex \
    --workspace "${FORK_ORIGIN}" --no-default-injection-policy --dry-run 2>&1 || true
)"
grep -q "A session fork child must be a detached isolated session: ${FORK_PARENT}" <<<"${fork_child_attached}"
fork_child_policy="$(
  WORKCELL_SESSION_DETACHED=1 WORKCELL_SESSION_FORK_PARENT="${FORK_PARENT}" WORKCELL_SESSION_FORK_POLICY_SHA256=deadbeef \
    /bin/bash "${ROOT_DIR}/scripts/workcell" --agent codex --workspace "${FORK_ORIGIN}" --no-default-injection-policy --dry-run 2>&1 || true
)"
grep -q "session fork child injection policy does not match the parent launch policy: ${FORK_PARENT}" <<<"${fork_child_policy}"
# The same mismatch on a real launch stops before the child workspace exists.
fork_sessions_before="$(find "${FORK_ORIGIN}/.git/workcell-sessions" -mindepth 1 -maxdepth 1 2>/dev/null | sort | tr '\n' ' ')"
fork_child_policy_live="$(
  WORKCELL_SESSION_DETACHED=1 WORKCELL_SESSION_FORK_PARENT="${FORK_PARENT}" WORKCELL_SESSION_FORK_POLICY_SHA256=deadbeef \
    /bin/bash "${ROOT_DIR}/scripts/workcell" --agent codex --workspace "${FORK_ORIGIN}" --no-default-injection-policy 2>&1 || true
)"
grep -q "session fork child injection policy does not match the parent launch policy: ${FORK_PARENT}" <<<"${fork_child_policy_live}"
[[ "$(find "${FORK_ORIGIN}/.git/workcell-sessions" -mindepth 1 -maxdepth 1 2>/dev/null | sort | tr '\n' ' ')" == "${fork_sessions_before}" ]]

# session restore: the parent above is stopped, but no signed exit record
# proves it yet, so restore refuses it and changes nothing.
printf 'after\n' >"${FORK_CLONE}/tracked.txt"
rm -f "${FORK_CLONE}/.fork-marker"
printf 'late\n' >"${FORK_CLONE}/late.txt"
restore_audit_lines="$(wc -l <"${FORK_AUDIT_LOG}")"
if "${ROOT_DIR}/scripts/workcell" session restore --id "${FORK_PARENT}" --snapshot "${fork_snapshot_id}" >/dev/null 2>"${TMP_DIR}/restore-running.err"; then
  echo "session restore accepted a session without a signed exit record" >&2
  exit 1
fi
grep -q 'signed exit record' "${TMP_DIR}/restore-running.err"
[[ "$(wc -l <"${FORK_AUDIT_LOG}")" == "${restore_audit_lines}" ]]
[[ "$(cat "${FORK_CLONE}/tracked.txt")" == "after" ]]
# An exit record and the seal of the next snapshot end the parent. The store
# ref of the first snapshot still names FORK_BASE (moved above), so the restore
# proves that the commit comes from the signed record.
fork_append_record event=exit "session_id=${FORK_PARENT}" source=host-stop-fallback exit_status=0
"${ROOT_DIR}/scripts/workcell" session snapshot --id "${FORK_PARENT}" >/dev/null
restore_output="$("${ROOT_DIR}/scripts/workcell" session restore --id "${FORK_PARENT}" --snapshot "${fork_snapshot_id}")"
restore_backup="$(sed -n 's/^pre_restore_snapshot_id=//p' <<<"${restore_output}")"
[[ -n "${restore_backup}" ]]
[[ "$(cat "${FORK_CLONE}/tracked.txt")" == "changed" ]]
[[ "$(cat "${FORK_CLONE}/.fork-marker")" == "parent-only" ]]
test ! -e "${FORK_CLONE}/late.txt"
[[ "$(git -C "${FORK_CLONE}" rev-parse HEAD)" == "${FORK_BASE}" ]]
# The snapshot before the restore holds the replaced worktree.
git --git-dir="${FORK_STORE}" cat-file -e "refs/workcell/snapshots/${FORK_PARENT}/${restore_backup}:late.txt"
grep -Fq "event=session_restore session_id=${FORK_PARENT} source=host-cli snapshot_id=${fork_snapshot_id} tree=${fork_tree} commit=${fork_commit}" "${FORK_AUDIT_LOG}"
[[ "$("${ROOT_DIR}/scripts/workcell" session verify --id "${FORK_PARENT}" | sed -n 's/^session_verify=//p')" == "verified" ]]
# Negative control: a snapshot record after the signed head is refused.
fork_append_record event=session_snapshot "session_id=${FORK_PARENT}" source=host-cli snapshot_id=unsigned \
  "tree=${fork_tree}" "commit=${fork_commit}" "snapshot_workspace=${FORK_CLONE}" "snapshot_head=${FORK_BASE}"
printf 'after\n' >"${FORK_CLONE}/tracked.txt"
if "${ROOT_DIR}/scripts/workcell" session restore --id "${FORK_PARENT}" --snapshot unsigned >/dev/null 2>"${TMP_DIR}/restore-unsigned.err"; then
  echo "session restore accepted an unsigned snapshot record" >&2
  exit 1
fi
grep -q 'no signed session_snapshot record unsigned' "${TMP_DIR}/restore-unsigned.err"
[[ "$(cat "${FORK_CLONE}/tracked.txt")" == "after" ]]

# The primary help synopsis and the manual list fork and restore.
"${ROOT_DIR}/scripts/workcell" --help 2>&1 | grep -Fq 'export|verify|fork|restore> [options]'
grep -Fq 'export|verify|fork|restore\fR' "${ROOT_DIR}/man/workcell.1"

missing_output="$(
  "${ROOT_DIR}/scripts/workcell" session show --id missing-session 2>&1 >/dev/null || true
)"
grep -q 'file does not exist' <<<"${missing_output}"
