#!/bin/bash -p
workcell_entry_root="$(shopt -s nullglob && f="${BASH_SOURCE[0]}" r=scripts/update-provider-pins.sh && y=/usr/bin/find && { [[ -x "${y}" ]] || y=/bin/find; } && i=/usr/bin/id && { [[ -x "${i}" ]] || i=/bin/id; } && l=/bin/ls && { [[ -x "${l}" ]] || l=/usr/bin/ls; } && e=/usr/bin/getent && { [[ -x "${e}" ]] || e=/bin/getent; } && { [[ "${f}" == /* ]] || f="${PWD}/${f}"; } && cd -P -- "${f%/*}/" && d="${PWD}" && p="${d%/}/${f##*/}" && root="${p%/"${r}"}" && [[ -n "${root}" && "${root}/${r}" == "${p}" ]] && set -- "${p}" && f="${f%/*}" && while ((${#d} >= ${#root})); do cd -L -- "${f}/" && cd -P . && [[ "${PWD}" == "${d}" ]] && set -- "$@" "${d}" && d="${d%/*}" f="${f}/.." || exit 1; done && for h in scripts scripts/ci scripts/ci/lib scripts/lib scripts/lib/launcher runtime/container; do [[ ! -e "${root}/${h}" && ! -L "${root}/${h}" ]] || set -- "$@" "${root}/${h}" "${root}/${h}"/*; done && q="${root%/*}" && a=(/) && while [[ -n "${q}" ]]; do a+=("${q}") && q="${q%/*}"; done && { u="$(LC_ALL=C "${i}")" || u=""; } && g=(-perm -020) && { [[ "${u}" =~ ^uid=[0-9]+\(([^\)]+)\)\ gid=([0-9]+)\( ]] && n="${BASH_REMATCH[1]}" k="${BASH_REMATCH[2]}" && w="$(LC_ALL=C "${e}" group "${k}")" && [[ "${w}" == "${n}:"*":${k}:" ]] && j=$'\n' && o="${j}$(LC_ALL=C "${e}" passwd)" && o="${o//"${j}${n}:"/${j}#:#:#:#:}" && x=$'\n[^:\n]*:[^:\n]*:[^:\n]*:'"${k}:" && [[ ! "${o}" =~ ${x} ]] && g+=(! -gid "${k}") || :; } && { [[ "${OSTYPE}" != darwin* ]] || g+=(! -gid 80); } && bad="$("${y}" "$@" -maxdepth 0 \( ! -type d ! -type f -o ! -uid "${EUID}" ! -uid 0 -o "${g[@]}" -o -perm -002 \) -print)" && [[ -z "${bad}" ]] && bad="$("${y}" "${a[@]}" -maxdepth 0 \( ! -type d -o ! -uid "${EUID}" ! -uid 0 -o \( "${g[@]}" -o -perm -002 \) ! -perm -1000 \) -print)" && [[ -z "${bad}" ]] && if [[ "${OSTYPE}" == darwin* ]]; then z="$(LC_ALL=C "${l}" -lde -- "$@" "${a[@]}")" && x=$' allow ([^\n]*,)?(write|append|add_file|add_subdirectory|delete|delete_child|writeattr|writeextattr|writesecurity|chown)(,|\n|$)' && [[ ! "${z}" =~ ${x} ]]; else z="$(LC_ALL=C "${l}" -ld -- "$@" "${a[@]}")" && [[ $'\n'"${z}" != *$'\n'?????w????+* ]]; fi && printf '%s\n' "${root}")" || workcell_entry_root="" # fail-closed: an empty root stops the script below
[[ -n "${workcell_entry_root}" ]] || {
  echo "Run ${BASH_SOURCE[0]} from its own place in a Workcell tree that no other user can write, not through a symlink or a copy: it loads helpers from that tree. A filesystem without Unix permissions, such as WSL /mnt/c or exFAT, cannot hold such a tree." >&2
  exit 2
}
workcell_provider_pins_token_file_created=""
if [[ "${WORKCELL_SANITIZED_ENTRYPOINT:-0}" != "1" ]]; then
  unset WORKCELL_PROVIDER_PINS_TOKEN_FILE_CREATED
  if [[ -z "${WORKCELL_GITHUB_API_TOKEN_FILE:-}" ]]; then
    workcell_provider_pins_token="${WORKCELL_GITHUB_API_TOKEN:-${GITHUB_TOKEN:-${GH_TOKEN:-}}}"
    unset WORKCELL_GITHUB_API_TOKEN GITHUB_TOKEN GH_TOKEN
    if [[ -n "${workcell_provider_pins_token}" ]]; then
      workcell_provider_pins_token_file="$(umask 077 && /usr/bin/mktemp "${TMPDIR:-/tmp}/workcell-github-token.XXXXXX")"
      printf '%s' "${workcell_provider_pins_token}" >"${workcell_provider_pins_token_file}"
      export WORKCELL_GITHUB_API_TOKEN_FILE="${workcell_provider_pins_token_file}"
      workcell_provider_pins_token_file_created="${workcell_provider_pins_token_file}"
      export WORKCELL_PROVIDER_PINS_TOKEN_FILE_CREATED="${workcell_provider_pins_token_file_created}"
    fi
  fi
  unset WORKCELL_GITHUB_API_TOKEN GITHUB_TOKEN GH_TOKEN workcell_provider_pins_token
fi
# shellcheck source=scripts/lib/trusted-entrypoint.sh
source "${workcell_entry_root}/scripts/lib/trusted-entrypoint.sh"
workcell_provider_pins_token_file_created="${WORKCELL_PROVIDER_PINS_TOKEN_FILE_CREATED:-${workcell_provider_pins_token_file_created}}"
unset WORKCELL_PROVIDER_PINS_TOKEN_FILE_CREATED

if [[ "${1:-}" == "--self-entrypoint-probe" ]]; then
  head -n 1 "${workcell_entry_root}/scripts/update-provider-pins.sh" >/dev/null
  echo "update-provider-pins-entrypoint-ok"
  [[ -z "${workcell_provider_pins_token_file_created}" || "${workcell_provider_pins_token_file_created}" != "${TMPDIR:-/tmp}"/workcell-github-token.* ]] || rm -f "${workcell_provider_pins_token_file_created}"
  exit 0
fi

ROOT_DIR="${workcell_entry_root}"
POLICY_PATH="${ROOT_DIR}/policy/provider-bumps.toml"
DOCKERFILE_PATH="${ROOT_DIR}/runtime/container/Dockerfile"
PROVIDERS_PACKAGE_JSON_PATH="${ROOT_DIR}/runtime/container/providers/package.json"
PROVIDERS_DIR="${ROOT_DIR}/runtime/container/providers"
# The npm pins of uncertified adapters; only the runtime-uncertified image uses them.
UNCERTIFIED_PROVIDERS_DIR="${ROOT_DIR}/runtime/container/providers-uncertified"
CODEX_SUBCOMMAND_FIXTURE_PATH="${ROOT_DIR}/tests/fixtures/codex-subcommands.txt"

mode="summary"
now_override=""

cleanup() {
  [[ -z "${workcell_provider_pins_token_file_created}" || "${workcell_provider_pins_token_file_created}" != "${TMPDIR:-/tmp}"/workcell-github-token.* ]] || rm -f "${workcell_provider_pins_token_file_created}"
}
trap cleanup EXIT

usage() {
  cat <<'EOF'
Usage: scripts/update-provider-pins.sh [--apply | --check | --json] [--now RFC3339]

Modes:
  --apply   Update pinned provider versions to the newest stable releases older than the configured cool-off, refresh package-lock.json, advance an unchanged Codex command inventory, and restamp the flag and env inventory fixtures.
  --check   Exit non-zero when an eligible stable provider update is available.
  --json    Print the resolved provider bump plan as JSON.

Without a mode flag, the script prints a human-readable summary.
EOF
}

NPM_BIN=""

resolve_npm_bin() {
  if [[ -n "${NPM_BIN}" && -x "${NPM_BIN}" ]]; then
    return 0
  fi
  if NPM_BIN="$(command -v npm 2>/dev/null)"; then
    return 0
  fi
  for candidate in \
    /opt/homebrew/bin/npm \
    /usr/local/bin/npm \
    /usr/bin/npm \
    "${HOME}"/.nvm/versions/node/*/bin/npm; do
    if [[ -x "${candidate}" ]]; then
      NPM_BIN="${candidate}"
      return 0
    fi
  done
  echo "Missing required tool: npm" >&2
  exit 1
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --apply)
      mode="apply"
      shift
      ;;
    --check)
      mode="check"
      shift
      ;;
    --json)
      mode="json"
      shift
      ;;
    --now)
      now_override="${2:-}"
      if [[ -z "${now_override}" ]]; then
        echo "--now requires an RFC3339 value." >&2
        exit 2
      fi
      shift 2
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

require_tool go
require_tool jq
if [[ "${mode}" == "apply" ]]; then
  resolve_npm_bin
  npm_bin_dir="$(dirname "${NPM_BIN}")"
  export PATH="${npm_bin_dir}:${PATH}"
fi

plan_cmd=(go run ./cmd/workcell-citools provider-bump-plan "${POLICY_PATH}" "${DOCKERFILE_PATH}" "${PROVIDERS_PACKAGE_JSON_PATH}" "${CODEX_SUBCOMMAND_FIXTURE_PATH}" "${UNCERTIFIED_PROVIDERS_DIR}/package.json")
if [[ -n "${now_override}" ]]; then
  plan_cmd+=("${now_override}")
fi

plan_json="$(
  cd "${ROOT_DIR}"
  "${plan_cmd[@]}"
)"

if [[ "${mode}" == "json" ]]; then
  printf '%s\n' "${plan_json}"
  exit 0
fi

print_summary() {
  jq -r '
    . as $plan |
    "Provider bump policy: " + ($plan.cooloff_hours|tostring) + "h cool-off (cutoff " + $plan.cutoff + ")",
    (
      $plan.providers
      | to_entries
      | sort_by(.key)
      | .[]
      | "  " + .key + ": " + .value.current_version + " -> " + .value.target_version +
        (
          if .value.changed then
            " (update available, published " + .value.published_at + ")"
          elif ((.value.skipped_releases // []) | length) > 0 then
            " (held, current pin unchanged)"
          else
            " (up to date)"
          end
        )
    ),
    (
      ($plan.uncertified // {})
      | to_entries
      | sort_by(.key)
      | .[]
      | "  " + .key + " (uncertified npm): " + .value.current_version + " -> " + .value.target_version +
        (if .value.changed then " (update available, published " + .value.published_at + ")" else " (up to date)" end)
    ),
    (
      ($plan.uncertified_releases // {})
      | to_entries
      | sort_by(.key)
      | .[]
      | "  " + .key + " (uncertified GitHub release): " + .value.current_version + " -> " + .value.target_version +
        (if .value.changed then " (update available, published " + .value.published_at + ")" else " (up to date)" end)
    ),
    (
      $plan.providers
      | to_entries
      | sort_by(.key)
      | .[]
      | .key as $provider
      | (.value.skipped_releases // [])
      | .[]
      | "    skipped " + $provider + " " + .version +
        (if (.published_at // "") != "" then " (published " + .published_at + ")" else "" end) +
        ": " + .reason
    )
  ' <<<"${plan_json}"
}

verify_provider_releases() {
  "${ROOT_DIR}/scripts/verify-upstream-codex-release.sh"
  "${ROOT_DIR}/scripts/verify-upstream-claude-release.sh"
  # The pins were just written, so the check never reads the cache or skips.
  WORKCELL_UPSTREAM_RELEASE_REQUIRE_FULL_CHECK=1 WORKCELL_COPILOT_RELEASE_HELP_MODE=checksum "${ROOT_DIR}/scripts/verify-upstream-copilot-release.sh"
  "${ROOT_DIR}/scripts/verify-upstream-gemini-release.sh"
  "${ROOT_DIR}/scripts/verify-upstream-opencode-release.sh"
  "${ROOT_DIR}/scripts/verify-upstream-amp-release.sh"
  "${ROOT_DIR}/scripts/verify-upstream-goose-release.sh"
}

if [[ "${mode}" == "summary" ]]; then
  print_summary
  exit 0
fi

if jq -e '.has_changes' >/dev/null <<<"${plan_json}"; then
  if [[ "${mode}" == "check" ]]; then
    print_summary
    exit 1
  fi
else
  if [[ "${mode}" == "check" ]]; then
    print_summary
    exit 0
  fi
  verify_provider_releases
  print_summary
  echo "No eligible stable provider pin updates found."
  exit 0
fi

plan_path="$(mktemp "${TMPDIR:-/tmp}/workcell-provider-bump-plan.XXXXXX.json")"
codex_fixture_candidate=""
dockerfile_candidate=""
providers_candidate_dir=""
uncertified_candidate_dir=""

# A provider package directory stages its package.json and package-lock.json in
# a candidate directory below itself. The candidate refreshes the lockfile, and
# it replaces the pinned files only after every fallible step passes.
stage_provider_packages() {
  local source_dir="$1"
  local candidate_dir="$2"

  cp -p -- "${source_dir}/package.json" "${candidate_dir}/package.json"
  cp -p -- "${source_dir}/package-lock.json" "${candidate_dir}/package-lock.json"
}

refresh_provider_lockfile() {
  local candidate_dir="$1"
  local unexpected_provider_candidate=""

  (
    cd "${candidate_dir}"
    "${NPM_BIN}" install --package-lock-only --ignore-scripts --no-audit --no-fund
  )
  if [[ ! -f "${candidate_dir}/package.json" || -L "${candidate_dir}/package.json" ||
    ! -f "${candidate_dir}/package-lock.json" || -L "${candidate_dir}/package-lock.json" ]]; then
    echo "Provider bump staging must produce regular package.json and package-lock.json files." >&2
    exit 1
  fi
  unexpected_provider_candidate="$(find "${candidate_dir}" -mindepth 1 -maxdepth 1 \
    ! -name package.json ! -name package-lock.json -print -quit)"
  if [[ -n "${unexpected_provider_candidate}" ]]; then
    echo "Provider bump staging produced an unexpected path: ${unexpected_provider_candidate}" >&2
    exit 1
  fi
}

# The lockfile goes first, so a package.json pin never names an unlocked version.
publish_provider_packages() {
  local candidate_dir="$1"
  local target_dir="$2"

  mv -f -- "${candidate_dir}/package-lock.json" "${target_dir}/package-lock.json"
  mv -f -- "${candidate_dir}/package.json" "${target_dir}/package.json"
  rmdir -- "${candidate_dir}"
}

clean_provider_candidate() {
  local candidate_dir="$1"
  local source_dir="$2"

  [[ -n "${candidate_dir}" ]] || return 0
  case "${candidate_dir}" in
    "${source_dir}"/.workcell-provider-bump.*) rm -rf -- "${candidate_dir}" ;;
    *) echo "Refusing to clean unexpected provider bump candidate path: ${candidate_dir}" >&2 ;;
  esac
}

cleanup_apply() {
  cleanup
  rm -f "${plan_path}"
  [[ -z "${codex_fixture_candidate}" ]] || rm -f "${codex_fixture_candidate}"
  [[ -z "${dockerfile_candidate}" ]] || rm -f "${dockerfile_candidate}"
  clean_provider_candidate "${providers_candidate_dir}" "${PROVIDERS_DIR}"
  clean_provider_candidate "${uncertified_candidate_dir}" "${UNCERTIFIED_PROVIDERS_DIR}"
}
trap cleanup_apply EXIT
printf '%s\n' "${plan_json}" >"${plan_path}"

if [[ "$(jq -r '.providers.codex.changed' <<<"${plan_json}")" == "true" ]]; then
  codex_target_version="$(jq -r '.providers.codex.target_version' <<<"${plan_json}")"
  codex_fixture_candidate="$(mktemp "${CODEX_SUBCOMMAND_FIXTURE_PATH}.XXXXXX")"
  (
    cd "${ROOT_DIR}"
    go run ./cmd/workcell-citools prepare-codex-subcommand-fixture \
      "${codex_target_version}" \
      "${CODEX_SUBCOMMAND_FIXTURE_PATH}" \
      "${codex_fixture_candidate}"
  )
fi

dockerfile_candidate="$(mktemp "${DOCKERFILE_PATH}.XXXXXX")"
cp -p -- "${DOCKERFILE_PATH}" "${dockerfile_candidate}"
providers_candidate_dir="$(mktemp -d "${PROVIDERS_DIR}/.workcell-provider-bump.XXXXXX")"
stage_provider_packages "${PROVIDERS_DIR}" "${providers_candidate_dir}"
uncertified_candidate_dir="$(mktemp -d "${UNCERTIFIED_PROVIDERS_DIR}/.workcell-provider-bump.XXXXXX")"
stage_provider_packages "${UNCERTIFIED_PROVIDERS_DIR}" "${uncertified_candidate_dir}"

(
  cd "${ROOT_DIR}"
  go run ./cmd/workcell-citools apply-provider-bump-plan \
    "${plan_path}" \
    "${POLICY_PATH}" \
    "${dockerfile_candidate}" \
    "${providers_candidate_dir}/package.json" \
    "${uncertified_candidate_dir}/package.json"
)

refresh_provider_lockfile "${providers_candidate_dir}"
refresh_provider_lockfile "${uncertified_candidate_dir}"

publish_provider_packages "${uncertified_candidate_dir}" "${UNCERTIFIED_PROVIDERS_DIR}"
uncertified_candidate_dir=""
publish_provider_packages "${providers_candidate_dir}" "${PROVIDERS_DIR}"
providers_candidate_dir=""
if [[ -n "${codex_fixture_candidate}" ]]; then
  mv -f -- "${codex_fixture_candidate}" "${CODEX_SUBCOMMAND_FIXTURE_PATH}"
  codex_fixture_candidate=""
fi
mv -f -- "${dockerfile_candidate}" "${DOCKERFILE_PATH}"
dockerfile_candidate=""
# The flag and env fixtures carry a stamp of each certified provider pin.
# Container smoke proves the flags and env variables against the new CLI.
(cd "${ROOT_DIR}" && go run ./cmd/workcell-citools flag-inventory restamp "${ROOT_DIR}")
(cd "${ROOT_DIR}" && go run ./cmd/workcell-citools env-inventory restamp "${ROOT_DIR}")

verify_provider_releases

print_summary
