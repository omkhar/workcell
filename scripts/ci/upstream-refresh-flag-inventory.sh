#!/usr/bin/env -S BASH_ENV= ENV= bash
workcell_entry_root="$(shopt -s nullglob && f="${BASH_SOURCE[0]}" r=scripts/ci/upstream-refresh-flag-inventory.sh && y=/usr/bin/find && { [[ -x "${y}" ]] || y=/bin/find; } && i=/usr/bin/id && { [[ -x "${i}" ]] || i=/bin/id; } && l=/bin/ls && { [[ -x "${l}" ]] || l=/usr/bin/ls; } && e=/usr/bin/getent && { [[ -x "${e}" ]] || e=/bin/getent; } && { [[ "${f}" == /* ]] || f="${PWD}/${f}"; } && cd -P -- "${f%/*}/" && d="${PWD}" && p="${d%/}/${f##*/}" && root="${p%/"${r}"}" && [[ -n "${root}" && "${root}/${r}" == "${p}" ]] && set -- "${p}" && f="${f%/*}" && while ((${#d} >= ${#root})); do cd -L -- "${f}/" && cd -P . && [[ "${PWD}" == "${d}" ]] && set -- "$@" "${d}" && d="${d%/*}" f="${f}/.." || exit 1; done && for h in scripts scripts/ci scripts/ci/lib scripts/lib scripts/lib/launcher runtime/container; do [[ ! -e "${root}/${h}" && ! -L "${root}/${h}" ]] || set -- "$@" "${root}/${h}" "${root}/${h}"/*; done && q="${root%/*}" && a=(/) && while [[ -n "${q}" ]]; do a+=("${q}") && q="${q%/*}"; done && { u="$(LC_ALL=C "${i}")" || u=""; } && g=(-perm -020) && { [[ "${u}" =~ ^uid=[0-9]+\(([^\)]+)\)\ gid=([0-9]+)\( ]] && n="${BASH_REMATCH[1]}" k="${BASH_REMATCH[2]}" && w="$(LC_ALL=C "${e}" group "${k}")" && [[ "${w}" == "${n}:"*":${k}:" ]] && j=$'\n' && o="${j}$(LC_ALL=C "${e}" passwd)" && o="${o//"${j}${n}:"/${j}#:#:#:#:}" && x=$'\n[^:\n]*:[^:\n]*:[^:\n]*:'"${k}:" && [[ ! "${o}" =~ ${x} ]] && g+=(! -gid "${k}") || :; } && { [[ "${OSTYPE}" != darwin* ]] || g+=(! -gid 80); } && bad="$("${y}" "$@" -maxdepth 0 \( ! -type d ! -type f -o ! -uid "${EUID}" ! -uid 0 -o "${g[@]}" -o -perm -002 \) -print)" && [[ -z "${bad}" ]] && bad="$("${y}" "${a[@]}" -maxdepth 0 \( ! -type d -o ! -uid "${EUID}" ! -uid 0 -o \( "${g[@]}" -o -perm -002 \) ! -perm -1000 \) -print)" && [[ -z "${bad}" ]] && if [[ "${OSTYPE}" == darwin* ]]; then z="$(LC_ALL=C "${l}" -lde -- "$@" "${a[@]}")" && x=$' allow ([^\n]*,)?(write|append|add_file|add_subdirectory|delete|delete_child|writeattr|writeextattr|writesecurity|chown)(,|\n|$)' && [[ ! "${z}" =~ ${x} ]]; else z="$(LC_ALL=C "${l}" -ld -- "$@" "${a[@]}")" && [[ $'\n'"${z}" != *$'\n'?????w????+* ]]; fi && printf '%s\n' "${root}")" || workcell_entry_root="" # fail-closed: an empty root stops the script below
[[ -n "${workcell_entry_root}" ]] || {
  echo "Run ${BASH_SOURCE[0]} from its own place in a Workcell tree that no other user can write, not through a symlink or a copy: it loads helpers from that tree. A filesystem without Unix permissions, such as WSL /mnt/c or exFAT, cannot hold such a tree." >&2
  exit 2
}
# Usage: upstream-refresh-flag-inventory.sh, after update-provider-pins.sh --apply
# stamps the flag and env fixtures. If a certified stamp moved, it builds the
# runtime image as container smoke does and runs check-flag-inventory.sh
# --reconcile, which denies each new option (internal/metadatautil/
# flag_reconcile.go). If the Gemini stamp moved, check-env-inventory.sh
# --reconcile pins each new env name in the provider wrapper, and the control
# plane manifest takes the new wrapper digest. An env entry that needs a review
# stays unclassified: the scope guard then holds the PR with
# needs-human-review, and the env inventory check fails until a person
# classifies it.
set -euo pipefail

ROOT_DIR="${workcell_entry_root}"
cd "${ROOT_DIR}"
# shellcheck source=scripts/lib/trusted-docker-client.sh
source "${ROOT_DIR}/scripts/lib/trusted-docker-client.sh"
# shellcheck source=scripts/ci/lib/local-docker-parity.sh
source "${ROOT_DIR}/scripts/ci/lib/local-docker-parity.sh"
GO_BIN="${WORKCELL_GO_BIN:-go}"
IMAGE_TAG="workcell:upstream-refresh-flag-inventory"

[[ $# -eq 0 ]] || {
  echo "Usage: $0" >&2
  exit 2
}
# Each plan line is: id binary [subcommand...].
plan="$("${GO_BIN}" run ./cmd/workcell-citools flag-inventory plan "${ROOT_DIR}")" || {
  echo "workcell-citools flag-inventory plan failed" >&2
  exit 1
}
fixtures=()
while read -r id _; do
  fixtures+=("tests/fixtures/flags/${id}.txt")
done <<<"${plan}"
fixtures+=(tests/fixtures/env/gemini.txt)
# git diff exits 1 on a change and above 1 on an error; both build.
if git diff --quiet HEAD -- "${fixtures[@]}"; then
  echo "No certified CLI pin changed; the flag inventory needs no reconcile."
  exit 0
fi

trap cleanup_workcell_ci_docker EXIT
setup_workcell_ci_docker
# The same build as container smoke, so the help is the help that CI renders.
SOURCE_DATE_EPOCH=0 buildx_cmd build \
  --build-arg "SOURCE_DATE_EPOCH=0" \
  --provenance=false \
  --sbom=false \
  --load \
  -t "${IMAGE_TAG}" \
  -f "${ROOT_DIR}/runtime/container/Dockerfile" \
  --target runtime \
  "${ROOT_DIR}"
WORKCELL_GO_BIN="${GO_BIN}" \
  WORKCELL_IMAGE_TAG="${IMAGE_TAG}" \
  WORKCELL_CONTAINER_SMOKE_DOCKER_CONTEXT="${DOCKER_CONTEXT_NAME}" \
  "${ROOT_DIR}/scripts/check-flag-inventory.sh" --reconcile
if ! git diff --quiet HEAD -- tests/fixtures/env/gemini.txt; then
  WORKCELL_GO_BIN="${GO_BIN}" \
    WORKCELL_IMAGE_TAG="${IMAGE_TAG}" \
    WORKCELL_CONTAINER_SMOKE_DOCKER_CONTEXT="${DOCKER_CONTEXT_NAME}" \
    "${ROOT_DIR}/scripts/check-env-inventory.sh" --reconcile
  WORKCELL_GO_BIN="${GO_BIN}" "${ROOT_DIR}/scripts/generate-control-plane-manifest.sh" "${ROOT_DIR}/runtime/container/control-plane-manifest.json"
fi
