#!/bin/bash -p
# Check the environment inventory of the Gemini CLI bundle in the runtime image.
#
# Usage: check-env-inventory.sh [--write | --reconcile]
#
# The script copies the Gemini CLI bundle out of WORKCELL_IMAGE_TAG (default
# workcell:smoke) with --network none. It fails when
# tests/fixtures/env/gemini.txt differs from the environment variables that
# the bundle reads, or when a fixture entry is not classified as pinned, set
# or passed for a reason. --write updates the fixture instead of comparing it,
# and keeps the class of each entry it already lists. --reconcile also pins
# each new name in the provider wrapper and prints each entry that needs a
# review (internal/metadatautil/env_inventory_check.go). Container smoke runs
# it after the build, and the upstream refresh with --reconcile.
workcell_entry_root="$(shopt -s nullglob && f="${BASH_SOURCE[0]}" r=scripts/check-env-inventory.sh && y=/usr/bin/find && { [[ -x "${y}" ]] || y=/bin/find; } && i=/usr/bin/id && { [[ -x "${i}" ]] || i=/bin/id; } && l=/bin/ls && { [[ -x "${l}" ]] || l=/usr/bin/ls; } && e=/usr/bin/getent && { [[ -x "${e}" ]] || e=/bin/getent; } && { [[ "${f}" == /* ]] || f="${PWD}/${f}"; } && cd -P -- "${f%/*}/" && d="${PWD}" && p="${d%/}/${f##*/}" && root="${p%/"${r}"}" && [[ -n "${root}" && "${root}/${r}" == "${p}" ]] && set -- "${p}" && f="${f%/*}" && while ((${#d} >= ${#root})); do cd -L -- "${f}/" && cd -P . && [[ "${PWD}" == "${d}" ]] && set -- "$@" "${d}" && d="${d%/*}" f="${f}/.." || exit 1; done && for h in scripts scripts/ci scripts/ci/lib scripts/lib scripts/lib/launcher runtime/container; do [[ ! -e "${root}/${h}" && ! -L "${root}/${h}" ]] || set -- "$@" "${root}/${h}" "${root}/${h}"/*; done && q="${root%/*}" && a=(/) && while [[ -n "${q}" ]]; do a+=("${q}") && q="${q%/*}"; done && { u="$(LC_ALL=C "${i}")" || u=""; } && g=(-perm -020) && { [[ "${u}" =~ ^uid=[0-9]+\(([^\)]+)\)\ gid=([0-9]+)\( ]] && n="${BASH_REMATCH[1]}" k="${BASH_REMATCH[2]}" && w="$(LC_ALL=C "${e}" group "${k}")" && [[ "${w}" == "${n}:"*":${k}:" ]] && j=$'\n' && o="${j}$(LC_ALL=C "${e}" passwd)" && o="${o//"${j}${n}:"/${j}#:#:#:#:}" && x=$'\n[^:\n]*:[^:\n]*:[^:\n]*:'"${k}:" && [[ ! "${o}" =~ ${x} ]] && g+=(! -gid "${k}") || :; } && { [[ "${OSTYPE}" != darwin* ]] || g+=(! -gid 80); } && bad="$("${y}" "$@" -maxdepth 0 \( ! -type d ! -type f -o ! -uid "${EUID}" ! -uid 0 -o "${g[@]}" -o -perm -002 \) -print)" && [[ -z "${bad}" ]] && bad="$("${y}" "${a[@]}" -maxdepth 0 \( ! -type d -o ! -uid "${EUID}" ! -uid 0 -o \( "${g[@]}" -o -perm -002 \) ! -perm -1000 \) -print)" && [[ -z "${bad}" ]] && if [[ "${OSTYPE}" == darwin* ]]; then z="$(LC_ALL=C "${l}" -lde -- "$@" "${a[@]}")" && x=$' allow ([^\n]*,)?(write|append|add_file|add_subdirectory|delete|delete_child|writeattr|writeextattr|writesecurity|chown)(,|\n|$)' && [[ ! "${z}" =~ ${x} ]]; else z="$(LC_ALL=C "${l}" -ld -- "$@" "${a[@]}")" && [[ $'\n'"${z}" != *$'\n'?????w????+* ]]; fi && printf '%s\n' "${root}")" || workcell_entry_root="" # fail-closed: an empty root stops the script below
[[ -n "${workcell_entry_root}" ]] || {
  echo "Run ${BASH_SOURCE[0]} from its own place in a Workcell tree that no other user can write, not through a symlink or a copy: it loads helpers from that tree. A filesystem without Unix permissions, such as WSL /mnt/c or exFAT, cannot hold such a tree." >&2
  exit 2
}
# shellcheck source=scripts/lib/trusted-entrypoint.sh
# shellcheck disable=SC2312 # repo-wide bootstrap; the path is the running script's own directory
source "${workcell_entry_root}/scripts/lib/trusted-entrypoint.sh"

if [[ "${1:-}" == "--self-entrypoint-probe" ]]; then
  head -n 1 "${workcell_entry_root}/scripts/check-env-inventory.sh" >/dev/null
  echo "check-env-inventory-entrypoint-ok"
  exit 0
fi

ROOT_DIR="${workcell_entry_root}"
IMAGE_TAG="${WORKCELL_IMAGE_TAG:-workcell:smoke}"
DOCKER_CONTEXT_NAME="${WORKCELL_CONTAINER_SMOKE_DOCKER_CONTEXT:-}"
GO_BIN="${WORKCELL_GO_BIN:-go}"
GEMINI_PACKAGE_DIR="/opt/workcell/providers/node_modules/@google/gemini-cli"
mode="${1:-compare}"
case "${mode}" in
  compare | --write | --reconcile) ;;
  *)
    echo "Usage: $0 [--write | --reconcile]" >&2
    exit 2
    ;;
esac

require_tool docker
require_tool tar
require_tool "${GO_BIN}"

docker_cmd() {
  if [[ -n "${DOCKER_CONTEXT_NAME}" ]]; then
    docker --context "${DOCKER_CONTEXT_NAME}" "$@"
  else
    docker "$@"
  fi
}

citools() {
  (cd "${ROOT_DIR}" && "${GO_BIN}" run ./cmd/workcell-citools env-inventory "$@")
}

work_dir="$(mktemp -d "${TMPDIR:-/tmp}/workcell-env-inventory.XXXXXX")"
trap 'rm -rf "${work_dir}"' EXIT
# The image's tar writes the bundle to stdout, and the host tar unpacks it
# without the image's owners or modes. The Go reader skips no file and
# refuses a symlink, so a changed bundle layout fails here.
if ! docker_cmd run --rm --network none --entrypoint tar "${IMAGE_TAG}" \
  -C "${GEMINI_PACKAGE_DIR}" -cf - bundle >"${work_dir}/bundle.tar"; then
  echo "Env inventory: cannot copy ${GEMINI_PACKAGE_DIR}/bundle out of ${IMAGE_TAG}." >&2
  exit 1
fi
tar -xf "${work_dir}/bundle.tar" -C "${work_dir}" --no-same-owner --no-same-permissions
fixture="${ROOT_DIR}/tests/fixtures/env/gemini.txt"
status=0
if [[ "${mode}" == --reconcile ]]; then
  citools reconcile "${ROOT_DIR}" "${work_dir}/bundle"
  exit 0
elif [[ "${mode}" == --write ]]; then
  # The Go writer refuses symlinked parents, so the write stays in the checkout.
  citools write "${ROOT_DIR}" "${work_dir}/bundle"
elif ! citools compare "${ROOT_DIR}" "${work_dir}/bundle"; then
  echo "Env inventory: ${fixture} is not a regular file or does not match the Gemini bundle in ${IMAGE_TAG}. Run scripts/check-env-inventory.sh --write, then pin each new variable in runtime/container/provider-wrapper.sh or give it a reason in the fixture." >&2
  status=1
fi
citools check "${ROOT_DIR}"
exit "${status}"
