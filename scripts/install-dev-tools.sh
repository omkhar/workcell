#!/usr/bin/env -S BASH_ENV= ENV= bash
# Install development tools needed by validate-repo.sh and dev-quick-check.sh.
# Detects macOS (brew) vs Linux (apt) and installs missing packages.
workcell_entry_root="$(shopt -s nullglob && f="${BASH_SOURCE[0]}" r=scripts/install-dev-tools.sh && y=/usr/bin/find && { [[ -x "${y}" ]] || y=/bin/find; } && i=/usr/bin/id && { [[ -x "${i}" ]] || i=/bin/id; } && l=/bin/ls && { [[ -x "${l}" ]] || l=/usr/bin/ls; } && e=/usr/bin/getent && { [[ -x "${e}" ]] || e=/bin/getent; } && { [[ "${f}" == /* ]] || f="${PWD}/${f}"; } && cd -P -- "${f%/*}/" && d="${PWD}" && p="${d%/}/${f##*/}" && root="${p%/"${r}"}" && [[ -n "${root}" && "${root}/${r}" == "${p}" ]] && set -- "${p}" && f="${f%/*}" && while ((${#d} >= ${#root})); do cd -L -- "${f}/" && cd -P . && [[ "${PWD}" == "${d}" ]] && set -- "$@" "${d}" && d="${d%/*}" f="${f}/.." || exit 1; done && for h in scripts scripts/ci scripts/ci/lib scripts/lib scripts/lib/launcher runtime/container; do [[ ! -e "${root}/${h}" && ! -L "${root}/${h}" ]] || set -- "$@" "${root}/${h}" "${root}/${h}"/*; done && q="${root%/*}" && a=(/) && while [[ -n "${q}" ]]; do a+=("${q}") && q="${q%/*}"; done && { u="$(LC_ALL=C "${i}")" || u=""; } && g=(-perm -020) && { [[ "${u}" =~ ^uid=[0-9]+\(([^\)]+)\)\ gid=([0-9]+)\( ]] && n="${BASH_REMATCH[1]}" k="${BASH_REMATCH[2]}" && w="$(LC_ALL=C "${e}" group "${k}")" && [[ "${w}" == "${n}:"*":${k}:" ]] && j=$'\n' && o="${j}$(LC_ALL=C "${e}" passwd)" && o="${o//"${j}${n}:"/${j}#:#:#:#:}" && x=$'\n[^:\n]*:[^:\n]*:[^:\n]*:'"${k}:" && [[ ! "${o}" =~ ${x} ]] && g+=(! -gid "${k}") || :; } && { [[ "${OSTYPE}" != darwin* ]] || g+=(! -gid 80); } && bad="$("${y}" "$@" -maxdepth 0 \( ! -type d ! -type f -o ! -uid "${EUID}" ! -uid 0 -o "${g[@]}" -o -perm -002 \) -print)" && [[ -z "${bad}" ]] && bad="$("${y}" "${a[@]}" -maxdepth 0 \( ! -type d -o ! -uid "${EUID}" ! -uid 0 -o \( "${g[@]}" -o -perm -002 \) ! -perm -1000 \) -print)" && [[ -z "${bad}" ]] && if [[ "${OSTYPE}" == darwin* ]]; then z="$(LC_ALL=C "${l}" -lde -- "$@" "${a[@]}")" && x=$' allow ([^\n]*,)?(write|append|add_file|add_subdirectory|delete|delete_child|writeattr|writeextattr|writesecurity|chown)(,|\n|$)' && [[ ! "${z}" =~ ${x} ]]; else z="$(LC_ALL=C "${l}" -ld -- "$@" "${a[@]}")" && [[ $'\n'"${z}" != *$'\n'?????w????+* ]]; fi && printf '%s\n' "${root}")" || workcell_entry_root="" # fail-closed: an empty root stops the script below
[[ -n "${workcell_entry_root}" ]] || {
  echo "Run ${BASH_SOURCE[0]} from its own place in a Workcell tree that no other user can write, not through a symlink or a copy: it loads helpers from that tree. A filesystem without Unix permissions, such as WSL /mnt/c or exFAT, cannot hold such a tree." >&2
  exit 2
}
set -euo pipefail

ROOT_DIR="${workcell_entry_root}"
readonly ROOT_DIR
readonly MARKDOWNLINT_DIR="${ROOT_DIR}/tools/markdownlint"
# tools/markdownlint/package.json is the one markdownlint pin; Dependabot moves it.
MARKDOWNLINT_VERSION="$(sed -n 's/^    "markdownlint-cli": "\([0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\)"$/\1/p' "${MARKDOWNLINT_DIR}/package.json")"
if [[ ! "${MARKDOWNLINT_VERSION}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "${MARKDOWNLINT_DIR}/package.json must pin markdownlint-cli to one exact release." >&2
  exit 1
fi
readonly MARKDOWNLINT_VERSION
readonly MARKDOWNLINT_BIN="${MARKDOWNLINT_DIR}/node_modules/.bin/markdownlint"
readonly MARKDOWNLINT_LOCK_STAMP="${MARKDOWNLINT_DIR}/node_modules/.workcell-package-lock.json"
readonly MARKDOWNLINT_NODE_22_MINIMUM="22.22.2"
readonly MARKDOWNLINT_NODE_24_MINIMUM="24.15.0"
readonly MARKDOWNLINT_NODE_OPEN_MINIMUM="26.0.0"
readonly MARKDOWNLINT_NODE_VERSION_REQUIREMENT="^${MARKDOWNLINT_NODE_22_MINIMUM} || ^${MARKDOWNLINT_NODE_24_MINIMUM} || >=${MARKDOWNLINT_NODE_OPEN_MINIMUM}"
# Edition 2024 in runtime/container/rust/Cargo.toml needs Cargo 1.85 or newer.
readonly CARGO_MINIMUM="1.85.0"

append_unique_brew() {
  local candidate=""
  local existing=""

  for candidate in "$@"; do
    for existing in "${brew_missing[@]:-}"; do
      if [[ "${existing}" == "${candidate}" ]]; then
        candidate=""
        break
      fi
    done
    [[ -n "${candidate}" ]] || continue
    brew_missing+=("${candidate}")
  done
}

append_unique_apt() {
  local candidate=""
  local existing=""

  for candidate in "$@"; do
    for existing in "${apt_missing[@]:-}"; do
      if [[ "${existing}" == "${candidate}" ]]; then
        candidate=""
        break
      fi
    done
    [[ -n "${candidate}" ]] || continue
    apt_missing+=("${candidate}")
  done
}

node_version() {
  local node_bin=""
  local version=""

  if command -v node &>/dev/null; then
    node_bin="node"
  elif command -v nodejs &>/dev/null; then
    node_bin="nodejs"
  else
    return 1
  fi

  version="$("${node_bin}" --version 2>/dev/null || true)"
  version="${version#v}"
  printf '%s\n' "${version}"
}

version_at_least() {
  local actual="$1"
  local minimum="$2"
  local actual_major actual_minor actual_patch
  local minimum_major minimum_minor minimum_patch

  IFS=. read -r actual_major actual_minor actual_patch <<<"${actual}"
  IFS=. read -r minimum_major minimum_minor minimum_patch <<<"${minimum}"
  for part in actual_major actual_minor actual_patch minimum_major minimum_minor minimum_patch; do
    if [[ -z "${!part}" || ! "${!part}" =~ ^[0-9]+$ ]]; then
      return 1
    fi
  done

  if ((actual_major != minimum_major)); then
    ((actual_major > minimum_major))
    return
  fi
  if ((actual_minor != minimum_minor)); then
    ((actual_minor > minimum_minor))
    return
  fi
  ((actual_patch >= minimum_patch))
}

markdownlint_node_compatible() {
  local version="$1"
  local major=""

  version_at_least "${version}" "0.0.0" || return 1
  major="${version%%.*}"
  case "${major}" in
    22)
      version_at_least "${version}" "${MARKDOWNLINT_NODE_22_MINIMUM}"
      ;;
    24)
      version_at_least "${version}" "${MARKDOWNLINT_NODE_24_MINIMUM}"
      ;;
    *)
      version_at_least "${version}" "${MARKDOWNLINT_NODE_OPEN_MINIMUM}"
      ;;
  esac
}

markdownlint_node_install_hint() {
  cat >&2 <<EOF
Install a Node.js version matching ${MARKDOWNLINT_NODE_VERSION_REQUIREMENT} before installing markdownlint-cli@${MARKDOWNLINT_VERSION}.
On macOS, Homebrew's node package satisfies this requirement.
On Linux, use a current Node.js LTS package source such as your distro's supported Node.js channel, NodeSource, nvm, or asdf; Ubuntu 24.04's nodejs/npm apt packages are too old for this markdownlint release.
Then rerun scripts/install-dev-tools.sh.
EOF
}

require_markdownlint_node() {
  local version=""

  if ! version="$(node_version)" || [[ -z "${version}" ]]; then
    echo "markdownlint-cli@${MARKDOWNLINT_VERSION} requires Node.js ${MARKDOWNLINT_NODE_VERSION_REQUIREMENT}; no usable node binary was found." >&2
    markdownlint_node_install_hint
    exit 1
  fi
  if ! markdownlint_node_compatible "${version}"; then
    echo "markdownlint-cli@${MARKDOWNLINT_VERSION} requires Node.js ${MARKDOWNLINT_NODE_VERSION_REQUIREMENT}; found ${version}." >&2
    markdownlint_node_install_hint
    exit 1
  fi
}

cargo_bin() {
  if [[ -x "${HOME}/.cargo/bin/cargo" ]]; then
    printf '%s\n' "${HOME}/.cargo/bin/cargo"
  elif command -v cargo &>/dev/null; then
    command -v cargo
  fi
}

require_cargo() {
  local bin=""
  local version=""

  bin="$(cargo_bin)"
  if [[ -n "${bin}" ]]; then
    version="$("${bin}" --version | awk '{print $2}')"
    version="${version%%-*}"
    if version_at_least "${version}" "${CARGO_MINIMUM}"; then
      return 0
    fi
  fi
  cat >&2 <<EOF
scripts/check-rust-vendor.sh requires Cargo ${CARGO_MINIMUM} or newer; found ${version:-none}.
On macOS, Homebrew's rust package satisfies this requirement.
On Linux, install a current toolchain with rustup (https://rustup.rs); Ubuntu 24.04's cargo apt package is too old.
Then rerun scripts/install-dev-tools.sh.
EOF
  exit 1
}

require_markdownlint_npm() {
  if command -v npm &>/dev/null; then
    return 0
  fi
  echo "markdownlint-cli@${MARKDOWNLINT_VERSION} requires npm from a Node.js ${MARKDOWNLINT_NODE_VERSION_REQUIREMENT} installation." >&2
  markdownlint_node_install_hint
  exit 1
}

echo "Checking host tools..."
missing=()
brew_missing=()
apt_missing=()
host_os="$(uname -s)"

if ! command -v shellcheck &>/dev/null; then
  missing+=(shellcheck)
  append_unique_brew shellcheck
  append_unique_apt shellcheck
fi
if ! command -v shfmt &>/dev/null; then
  missing+=(shfmt)
  append_unique_brew shfmt
  append_unique_apt shfmt
fi
if ! command -v yamllint &>/dev/null; then
  missing+=(yamllint)
  append_unique_brew yamllint
  append_unique_apt yamllint
fi
if ! command -v codespell &>/dev/null; then
  missing+=(codespell)
  append_unique_brew codespell
  append_unique_apt codespell
fi
if ! command -v jq &>/dev/null; then
  missing+=(jq)
  append_unique_brew jq
  append_unique_apt jq
fi
if ! command -v npm &>/dev/null; then
  case "${host_os}" in
    Darwin)
      missing+=(npm)
      append_unique_brew node
      ;;
    Linux) ;;
    *)
      missing+=(npm)
      ;;
  esac
fi
if ! command -v actionlint &>/dev/null; then
  missing+=(actionlint)
  append_unique_brew actionlint
  append_unique_apt actionlint
fi
if ! command -v zizmor &>/dev/null; then
  missing+=(zizmor)
  append_unique_brew zizmor
  # Linux distros do not ship zizmor in apt yet; surface as manual install.
  append_unique_apt zizmor
fi
if ! command -v hadolint &>/dev/null; then
  missing+=(hadolint)
  append_unique_brew hadolint
  append_unique_apt hadolint
fi
if ! command -v cosign &>/dev/null; then
  missing+=(cosign)
  append_unique_brew cosign
  append_unique_apt cosign
fi
if ! command -v syft &>/dev/null; then
  missing+=(syft)
  append_unique_brew syft
  # syft isn't packaged in apt repos by default; manual fallback.
  append_unique_apt syft
fi
# check-rust-vendor.sh runs cargo vendor on the host; it also looks in ~/.cargo/bin.
if [[ -z "$(cargo_bin)" && "${host_os}" == "Darwin" ]]; then
  missing+=(cargo)
  append_unique_brew rust
fi

if [[ "${host_os}" == "Linux" ]]; then
  require_markdownlint_node
  require_markdownlint_npm
fi

if [[ ${#missing[@]} -gt 0 ]]; then
  case "${host_os}" in
    Darwin)
      echo "  brew install ${brew_missing[*]}"
      brew install "${brew_missing[@]}"
      ;;
    Linux)
      echo "  sudo apt-get install ${apt_missing[*]}"
      sudo apt-get update -qq && sudo apt-get install -y "${apt_missing[@]}"
      ;;
    *)
      echo "Unsupported OS. Install manually: ${missing[*]}" >&2
      exit 1
      ;;
  esac
fi

require_cargo
require_markdownlint_node
require_markdownlint_npm
echo "  npm ci --prefix ${MARKDOWNLINT_DIR} --ignore-scripts --omit=dev"
npm ci --prefix "${MARKDOWNLINT_DIR}" --ignore-scripts --omit=dev
install -m 0444 "${MARKDOWNLINT_DIR}/package-lock.json" "${MARKDOWNLINT_LOCK_STAMP}"
"${MARKDOWNLINT_BIN}" --version | grep -F "${MARKDOWNLINT_VERSION}" >/dev/null

echo "Done."
