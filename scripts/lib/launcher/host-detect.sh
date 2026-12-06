#!/usr/bin/env -S BASH_ENV= ENV= bash
# shellcheck shell=bash
# SPDX-License-Identifier: Apache-2.0
# Copyright 2026 Omkhar Arasaratnam
#
# scripts/lib/launcher/host-detect.sh — host-detection module extracted
# from scripts/workcell as the first increment of the launcher
# decomposition (roadmap item D4).  These helpers normalise the host OS,
# architecture, and (on Linux) distribution/version into the lowercased
# values the launcher's support-matrix logic consumes.  They depend only
# on uname/ps/PPID/sw_vers/env vars, /dev/kvm, and each other — no other launcher function —
# so they are a self-contained, behaviour-preserving unit.  See
# docs/launcher-contract.md for the module contract.

support_matrix_host_override_allowed() {
  local parent_cmdline=""

  [[ "${WORKCELL_VERIFY_INVARIANTS_SANITIZED_ENTRYPOINT:-0}" == "1" ]] || return 1
  if [[ -r "/proc/${PPID}/cmdline" ]]; then
    parent_cmdline="$(tr '\0' ' ' <"/proc/${PPID}/cmdline" 2>/dev/null || true)"
  elif command -v ps >/dev/null 2>&1; then
    parent_cmdline="$(ps -p "${PPID}" -o command= 2>/dev/null || true)"
  fi
  case "${parent_cmdline}" in
    *"scripts/verify-invariants.sh"* | \
      *"tests/scenarios/shared/test-copilot-session-dry-run.sh"* | \
      *"tests/scenarios/shared/test-compat-target-dry-run.sh"* | \
      *"tests/scenarios/shared/test-gcp-remote-vm-dry-run.sh"* | \
      *"tests/scenarios/shared/test-aws-remote-vm-dry-run.sh"* | \
      *"tests/scenarios/shared/test-apple-container-dry-run.sh"* | \
      *"tests/scenarios/shared/test-docker-engine-dry-run.sh"* | \
      *"tests/scenarios/shared/test-linux-colima-qemu-dry-run.sh"* | \
      *"tests/scenarios/shared/test-egress-proxy-smoke.sh"*)
      return 0
      ;;
  esac
  return 1
}

# Per-host cache root: ~/Library/Caches on macOS, XDG cache dir elsewhere.
# Callers append workcell/... themselves.  Needs REAL_HOME.  The launcher
# shebang runs under env -i, so XDG_CACHE_HOME is normally unset there.
workcell_host_cache_root() {
  case "$(uname -s 2>/dev/null || true)" in
    Darwin)
      printf '%s\n' "${REAL_HOME}/Library/Caches"
      ;;
    *)
      printf '%s\n' "${XDG_CACHE_HOME:-${REAL_HOME}/.cache}"
      ;;
  esac
}

# The Colima cache root of this host: colima under workcell_host_cache_root,
# with XDG_CACHE_HOME ignored.  The launcher stages host inputs, shadows and
# token handoffs under it, and keeps the snapshot store there.  Not every path
# that reaches it runs under the env -i shebang, so it must not depend on the
# caller's environment.  colimautil.CacheRoot is the Go copy of this rule;
# TestCacheRootMatchesShellHelper keeps the two equal.
colima_staging_cache_root() {
  printf '%s/colima\n' "$(XDG_CACHE_HOME='' workcell_host_cache_root)"
}

# The XDG_CACHE_HOME of every colima child.  Colima mounts its own cache root,
# $XDG_CACHE_HOME/colima, read-only into the VM.  This value keeps that root
# apart from colima_staging_cache_root, so the VM never sees the snapshot store
# or the staging of other sessions.  XDG_CACHE_HOME is ignored, as above.
# colimautil.ChildCacheHome is the Go copy of this rule.
colima_child_cache_home() {
  printf '%s/workcell/colima-xdg\n' "$(XDG_CACHE_HOME='' workcell_host_cache_root)"
}

# Runs colima as run_host_colima does in scripts/workcell: workcell_colima
# COLIMA_BIN COLIMA_HOME ARGS...  HOME is REAL_HOME and XDG_CACHE_HOME is
# colima_child_cache_home, so a start or restart regenerates lima.yaml with
# the read-only Colima cache root outside the staging root.  Every colima run
# outside scripts/workcell goes through it.
workcell_colima() {
  local colima_bin="$1"
  local colima_home="$2"

  shift 2
  HOME="${REAL_HOME}" COLIMA_HOME="${colima_home}" XDG_CACHE_HOME="$(colima_child_cache_home)" "${colima_bin}" "$@"
}

# Per-host managed Colima VM type: vz on macOS, qemu on Linux.  Linux has no
# vz, and Lima's QEMU driver is the reviewed Linux path.
colima_vm_type() {
  case "$(detected_host_os)" in
    linux)
      printf 'qemu\n'
      ;;
    *)
      printf 'vz\n'
      ;;
  esac
}

# Mount type for the selected VM type: virtiofs for vz, 9p for qemu (Lima's
# QEMU default since v1.0; virtiofs on QEMU is experimental in Lima, and
# reverse-sshfs needs an SFTP server on the host).
colima_mount_type() {
  case "$(colima_vm_type)" in
    qemu)
      printf '9p\n'
      ;;
    *)
      printf 'virtiofs\n'
      ;;
  esac
}

# KVM state for the qemu VM type: ready, missing, or denied (exists but this
# user cannot open it read-write).  Workcell never falls back to QEMU TCG.
host_kvm_status() {
  local device="/dev/kvm"

  if support_matrix_host_override_allowed && [[ -n "${WORKCELL_TEST_KVM_DEVICE:-}" ]]; then
    device="${WORKCELL_TEST_KVM_DEVICE}"
  fi
  if [[ ! -e "${device}" ]]; then
    printf 'missing\n'
  elif { : <>"${device}"; } 2>/dev/null; then
    printf 'ready\n'
  else
    printf 'denied\n'
  fi
}

# macOS product version for the apple-container host guard, or empty off
# macOS.  The harness override follows the KVM device override above.
detected_macos_product_version() {
  if support_matrix_host_override_allowed && [[ -n "${WORKCELL_TEST_MACOS_PRODUCT_VERSION:-}" ]]; then
    printf '%s\n' "${WORKCELL_TEST_MACOS_PRODUCT_VERSION}"
    return 0
  fi
  [[ "$(detected_host_os)" == "macos" ]] || return 0
  sw_vers -productVersion 2>/dev/null || true
}

detected_host_os() {
  local host_os=""

  # verify-invariants uses a reserved harness-only host override so Linux
  # validation runners can still exercise launch assembly without weakening the
  # real operator-facing support boundary.
  if support_matrix_host_override_allowed && [[ -n "${WORKCELL_TEST_SUPPORT_MATRIX_HOST_OS:-}" ]]; then
    printf '%s\n' "${WORKCELL_TEST_SUPPORT_MATRIX_HOST_OS}"
    return 0
  fi

  host_os="$(uname -s 2>/dev/null || true)"
  case "${host_os}" in
    Darwin)
      printf 'macos\n'
      ;;
    Linux)
      printf 'linux\n'
      ;;
    MINGW* | MSYS* | CYGWIN* | Windows_NT)
      printf 'windows\n'
      ;;
    *)
      printf '%s\n' "$(printf '%s' "${host_os}" | tr '[:upper:]' '[:lower:]')"
      ;;
  esac
}

detected_host_arch() {
  local host_arch=""

  if support_matrix_host_override_allowed && [[ -n "${WORKCELL_TEST_SUPPORT_MATRIX_HOST_ARCH:-}" ]]; then
    printf '%s\n' "${WORKCELL_TEST_SUPPORT_MATRIX_HOST_ARCH}"
    return 0
  fi

  host_arch="$(uname -m 2>/dev/null || true)"
  case "${host_arch}" in
    arm64 | aarch64)
      printf 'arm64\n'
      ;;
    x86_64 | amd64)
      printf 'amd64\n'
      ;;
    *)
      printf '%s\n' "$(printf '%s' "${host_arch}" | tr '[:upper:]' '[:lower:]')"
      ;;
  esac
}

# os_release_value KEY prints the value that /etc/os-release gives KEY, read
# as KEY=VALUE lines and never sourced: sourced text could define or redefine
# any launcher function. One pair of quotes around the value is removed. As
# with sourcing, the last line for KEY wins. A missing file prints nothing.
os_release_value() {
  local key="$1"
  local line=""
  local value=""

  [[ -r /etc/os-release ]] || return 0
  while IFS= read -r line || [[ -n "${line}" ]]; do
    [[ "${line}" == "${key}="* ]] || continue
    value="${line#*=}"
    if [[ "${#value}" -ge 2 && ("${value}" == \"*\" || "${value}" == \'*\') ]]; then
      value="${value:1:${#value}-2}"
    fi
  done </etc/os-release
  printf '%s\n' "${value}"
}

detected_host_distro() {
  local host_distro=""

  if support_matrix_host_override_allowed && [[ -n "${WORKCELL_TEST_SUPPORT_MATRIX_HOST_DISTRO:-}" ]]; then
    printf '%s\n' "${WORKCELL_TEST_SUPPORT_MATRIX_HOST_DISTRO}"
    return 0
  fi

  if [[ "$(detected_host_os)" != "linux" ]]; then
    printf 'none\n'
    return 0
  fi
  host_distro="$(os_release_value ID)"
  if [[ -z "${host_distro}" ]]; then
    host_distro="unknown"
  fi
  printf '%s\n' "$(printf '%s' "${host_distro}" | tr '[:upper:]' '[:lower:]')"
}

detected_host_distro_version() {
  local host_distro_version=""

  if support_matrix_host_override_allowed && [[ -n "${WORKCELL_TEST_SUPPORT_MATRIX_HOST_DISTRO_VERSION:-}" ]]; then
    printf '%s\n' "${WORKCELL_TEST_SUPPORT_MATRIX_HOST_DISTRO_VERSION}"
    return 0
  fi

  if [[ "$(detected_host_os)" != "linux" ]]; then
    printf 'none\n'
    return 0
  fi
  host_distro_version="$(os_release_value VERSION_ID)"
  if [[ -z "${host_distro_version}" ]]; then
    host_distro_version="$(os_release_value VERSION_CODENAME)"
  fi
  if [[ -z "${host_distro_version}" ]]; then
    host_distro_version="unknown"
  fi
  printf '%s\n' "$(printf '%s' "${host_distro_version}" | tr '[:upper:]' '[:lower:]')"
}
