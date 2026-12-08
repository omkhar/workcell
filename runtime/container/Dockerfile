# Node.js LTS base image (v24 trixie-slim). Pin includes digest for reproducibility.
# To update: fetch new digest with `docker pull node:24-trixie-slim` and update both
# the tag and @sha256: digest. Then re-run verify-reproducible-build.sh.
ARG NODE_BASE_IMAGE=node:24-trixie-slim@sha256:83079001d4ca6bf276035aa1c7b819b9542fc87a858a4fdc52ccc014bbf92143

# Unix epoch timestamp for reproducible build artifact normalization.
# Set to 0 to use epoch; set to a specific date for release builds.
ARG SOURCE_DATE_EPOCH=0

ARG RUST_TOOLCHAIN_IMAGE=rust:1.100.1-slim-trixie@sha256:391b75c3f92c9be38199a8c5b93a4e05394f1b33e288aac99f327706f918a578

FROM ${RUST_TOOLCHAIN_IMAGE} AS rust-toolchain

FROM ${NODE_BASE_IMAGE} AS runtime-base

ARG SOURCE_DATE_EPOCH

# One canonical, atomically replaced tuple feeds both shipped Dockerfiles.
COPY --chmod=0444 runtime/container/debian-bootstrap.env /usr/local/share/workcell/debian-bootstrap.env

ENV SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH}
ENV TZ=UTC
ENV npm_config_audit=false
ENV npm_config_fund=false
ENV npm_config_update_notifier=false

SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# hadolint ignore=DL3008
RUN mapfile -t debian_bootstrap_pins < /usr/local/share/workcell/debian-bootstrap.env \
  && [[ "${#debian_bootstrap_pins[@]}" -eq 7 ]] \
  && [[ "${debian_bootstrap_pins[0]}" =~ ^DEBIAN_SNAPSHOT=[0-9]{8}T[0-9]{6}Z$ ]] \
  && [[ "${debian_bootstrap_pins[1]}" =~ ^DEBIAN_OPENSSL_AMD64_PATH=pool/main/o/openssl/openssl_[A-Za-z0-9.+~_-]+_amd64\.deb$ ]] \
  && [[ "${debian_bootstrap_pins[2]}" =~ ^DEBIAN_OPENSSL_AMD64_SHA256=[0-9a-f]{64}$ ]] \
  && [[ "${debian_bootstrap_pins[3]}" =~ ^DEBIAN_OPENSSL_ARM64_PATH=pool/main/o/openssl/openssl_[A-Za-z0-9.+~_-]+_arm64\.deb$ ]] \
  && [[ "${debian_bootstrap_pins[4]}" =~ ^DEBIAN_OPENSSL_ARM64_SHA256=[0-9a-f]{64}$ ]] \
  && [[ "${debian_bootstrap_pins[5]}" =~ ^DEBIAN_CA_CERTIFICATES_PATH=pool/main/c/ca-certificates/ca-certificates_[A-Za-z0-9.+~_-]+_all\.deb$ ]] \
  && [[ "${debian_bootstrap_pins[6]}" =~ ^DEBIAN_CA_CERTIFICATES_SHA256=[0-9a-f]{64}$ ]] \
  && DEBIAN_SNAPSHOT="${debian_bootstrap_pins[0]#*=}" \
  && DEBIAN_OPENSSL_AMD64_PATH="${debian_bootstrap_pins[1]#*=}" \
  && DEBIAN_OPENSSL_AMD64_SHA256="${debian_bootstrap_pins[2]#*=}" \
  && DEBIAN_OPENSSL_ARM64_PATH="${debian_bootstrap_pins[3]#*=}" \
  && DEBIAN_OPENSSL_ARM64_SHA256="${debian_bootstrap_pins[4]#*=}" \
  && DEBIAN_CA_CERTIFICATES_PATH="${debian_bootstrap_pins[5]#*=}" \
  && DEBIAN_CA_CERTIFICATES_SHA256="${debian_bootstrap_pins[6]#*=}" \
  && [[ "${DEBIAN_OPENSSL_AMD64_PATH%_amd64.deb}" == "${DEBIAN_OPENSSL_ARM64_PATH%_arm64.deb}" ]] \
  && unset debian_bootstrap_pins \
  && fetch_snapshot_bootstrap_package() { \
      local path="$1"; \
      local output="$2"; \
      local attempt="" host=""; \
      for attempt in 1 2 3 4 5 6 7 8; do \
        if [[ $((attempt % 2)) -eq 1 ]]; then host="snapshot-cloudflare.debian.org"; else host="snapshot.debian.org"; fi; \
        if node --dns-result-order=ipv4first -e 'const fs = require("fs"); (async () => { const [url, output] = process.argv.slice(1); const response = await fetch(url); if (!response.ok) { throw new Error("unexpected status " + response.status + " for " + url); } const file = fs.createWriteStream(output); for await (const chunk of response.body) { file.write(chunk); } file.end(); await new Promise((resolve, reject) => { file.on("finish", resolve); file.on("error", reject); }); })().catch((error) => { console.error(error.stack || error); process.exit(1); });' "https://${host}/${path}" "${output}"; then \
          return 0; \
        fi; \
        rm -f "${output}"; \
        if [[ "${attempt}" -eq 8 ]]; then \
          return 1; \
        fi; \
        sleep "$((attempt * 5))"; \
      done; \
    } \
  && bootstrap_snapshot_tls() { \
       local openssl_path="" openssl_url="" openssl_sha256="" ca_url="" ca_sha256=""; \
       case "$(dpkg --print-architecture)" in \
         amd64) \
           openssl_path="${DEBIAN_OPENSSL_AMD64_PATH}"; \
           openssl_sha256="${DEBIAN_OPENSSL_AMD64_SHA256}"; \
           ;; \
         arm64) \
           openssl_path="${DEBIAN_OPENSSL_ARM64_PATH}"; \
           openssl_sha256="${DEBIAN_OPENSSL_ARM64_SHA256}"; \
           ;; \
         *) \
           echo "Unsupported dpkg architecture for snapshot TLS bootstrap: $(dpkg --print-architecture)" >&2; \
           exit 1; \
           ;; \
       esac; \
       openssl_url="archive/debian/${DEBIAN_SNAPSHOT}/${openssl_path}"; \
       ca_url="archive/debian/${DEBIAN_SNAPSHOT}/${DEBIAN_CA_CERTIFICATES_PATH}"; \
       ca_sha256="${DEBIAN_CA_CERTIFICATES_SHA256}"; \
       fetch_snapshot_bootstrap_package "${openssl_url}" /tmp/workcell-bootstrap-openssl.deb \
       && echo "${openssl_sha256}  /tmp/workcell-bootstrap-openssl.deb" | sha256sum -c - \
       && fetch_snapshot_bootstrap_package "${ca_url}" /tmp/workcell-bootstrap-ca-certificates.deb \
       && echo "${ca_sha256}  /tmp/workcell-bootstrap-ca-certificates.deb" | sha256sum -c - \
       && dpkg -i /tmp/workcell-bootstrap-openssl.deb /tmp/workcell-bootstrap-ca-certificates.deb \
       || return 1; \
       rm -f /tmp/workcell-bootstrap-openssl.deb /tmp/workcell-bootstrap-ca-certificates.deb; \
     } \
  && bootstrap_snapshot_tls \
  && rm -f /etc/apt/sources.list.d/debian.sources \
  && set_snapshot_sources() { \
       local host="$1"; \
       printf 'deb [check-valid-until=no] https://%s/archive/debian/%s trixie main\n' "${host}" "${DEBIAN_SNAPSHOT}" > /etc/apt/sources.list; \
       printf 'deb [check-valid-until=no] https://%s/archive/debian/%s trixie-updates main\n' "${host}" "${DEBIAN_SNAPSHOT}" >> /etc/apt/sources.list; \
       printf 'deb [check-valid-until=no] https://%s/archive/debian-security/%s trixie-security main\n' "${host}" "${DEBIAN_SNAPSHOT}" >> /etc/apt/sources.list; \
     } \
  && printf 'Acquire::Check-Valid-Until "false";\nAcquire::Retries "5";\nAcquire::http::Timeout "30";\nAcquire::https::Timeout "30";\n' > /etc/apt/apt.conf.d/99workcell-snapshot \
  && apt_indexes_have_runtime_packages() { \
       apt-cache show --no-all-versions \
       bash \
       bubblewrap \
       ca-certificates \
       curl \
       fd-find \
       git \
       jq \
       less \
       openssh-client \
       passwd \
       procps \
       ripgrep \
       sudo \
       unzip \
       util-linux \
       xz-utils >/dev/null; \
     } \
  && install_runtime_packages() { \
       DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
       bash \
       bubblewrap \
       ca-certificates \
       curl \
       fd-find \
       git \
       jq \
       less \
       openssh-client \
       passwd \
       procps \
       ripgrep \
       sudo \
       unzip \
       util-linux \
       xz-utils \
       && return 0; \
     } \
  && for attempt in 1 2 3 4 5; do \
       if [[ $((attempt % 2)) -eq 1 ]]; then set_snapshot_sources snapshot-cloudflare.debian.org; else set_snapshot_sources snapshot.debian.org; fi; \
       if DEBIAN_FRONTEND=noninteractive apt-get update \
         && apt_indexes_have_runtime_packages \
         && install_runtime_packages; then \
         break; \
       fi; \
       if [[ "${attempt}" -eq 5 ]]; then \
         exit 1; \
       fi; \
       rm -rf /var/lib/apt/lists/*; \
       sleep "$((attempt * 5))"; \
     done \
  && ln -sf /usr/bin/fdfind /usr/local/bin/fd \
  && groupadd --system --gid 65532 workcell \
  && useradd --system --uid 65532 --gid 65532 --home-dir /state/agent-home --shell /usr/sbin/nologin workcell \
  && mkdir -p \
    /etc/workcell/empty-xdg \
    /opt/workcell/host-injections \
    /opt/workcell/host-inputs \
    /opt/workcell/workspace-control-plane \
    /state/agent-home \
    /usr/local/libexec/workcell \
    /usr/local/libexec/workcell/core \
    /usr/local/libexec/workcell/real \
    /workspace \
  && chmod 0555 /etc/workcell/empty-xdg \
  && chown -R 65532:65532 /state \
  && chmod 0755 /state \
  && chmod 0700 /state/agent-home \
  && install -d -o 65532 -g 65532 -m 1777 /state/tmp \
  && rm -rf /var/lib/apt/lists/* /var/cache/apt/* /var/cache/debconf/*-old /var/cache/ldconfig/aux-cache \
  && rm -f /etc/ld.so.cache \
  && find /var/log -type f -delete \
  && find \
      /etc/apt \
      /etc/workcell \
      /opt/workcell \
      /state \
      /usr/local/bin \
      /usr/local/lib \
      /usr/local/libexec \
      /usr/share \
      /var \
      \( \
        -path '/etc/ssl' -o \
        -path '/var/lib/apt/lists' -o \
        -path '/var/cache/apt' \
      \) -prune -o \
      \( -path '/etc/hostname' -o -path '/etc/hosts' -o -path '/etc/resolv.conf' \) -prune -o \
      -print0 | LC_ALL=C sort -z | xargs -0 touch -h -d "@${SOURCE_DATE_EPOCH}"

FROM --platform=$BUILDPLATFORM ${NODE_BASE_IMAGE} AS apt-broker-builder

ARG GO_VERSION=1.27.4
ARG GO_LINUX_X86_64_SHA256=7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840
ARG GO_LINUX_ARM64_SHA256=3392582988a273a87ab5043ee1b2c9c17a2c3c00580bf9326c47a2e0aaaeac92
ARG BUILDARCH
ARG TARGETARCH
ARG SOURCE_DATE_EPOCH

SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# Node supplies TLS before the pinned Go toolchain is available.
RUN case "${BUILDARCH}" in \
      amd64) GO_SHA256="${GO_LINUX_X86_64_SHA256}" ;; \
      arm64) GO_SHA256="${GO_LINUX_ARM64_SHA256}" ;; \
      *) echo "Unsupported Go build architecture: ${BUILDARCH}" >&2; exit 1 ;; \
    esac \
  && case "${TARGETARCH}" in amd64|arm64) ;; *) echo "Unsupported Go target architecture: ${TARGETARCH}" >&2; exit 1 ;; esac \
  && fetch_go_toolchain() { \
       local attempt=""; \
       for attempt in 1 2 3 4 5; do \
         if node --dns-result-order=ipv4first -e 'const { createWriteStream } = require("node:fs"); const { Readable } = require("node:stream"); const { pipeline } = require("node:stream/promises"); (async () => { const response = await fetch(process.argv[1]); if (!response.ok) throw new Error("Go download HTTP status " + response.status); await pipeline(Readable.fromWeb(response.body), createWriteStream("/tmp/go.tar.gz")); })().catch((error) => { console.error(error.message); process.exit(1); });' "https://dl.google.com/go/go${GO_VERSION}.linux-${BUILDARCH}.tar.gz"; then \
           return 0; \
         fi; \
         rm -f /tmp/go.tar.gz; \
         if [[ "${attempt}" -eq 5 ]]; then \
           return 1; \
         fi; \
         sleep "$((attempt * 5))"; \
       done; \
     } \
  && fetch_go_toolchain \
  && echo "${GO_SHA256}  /tmp/go.tar.gz" | sha256sum -c - \
  && tar -xzf /tmp/go.tar.gz -C /usr/local \
  && rm -f /tmp/go.tar.gz

COPY --from=runtime-base --chmod=0444 /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt

ENV GOTOOLCHAIN=local
ENV GOPROXY=https://proxy.golang.org
ENV GOSUMDB=sum.golang.org
ENV CGO_ENABLED=0

WORKDIR /workcell-go
COPY --chmod=0444 go.mod go.sum ./
COPY --chmod=0555 internal/aptbroker ./internal/aptbroker
COPY --chmod=0555 cmd/workcell-apt-broker-client ./cmd/workcell-apt-broker-client
COPY --chmod=0555 cmd/workcell-apt-broker-server ./cmd/workcell-apt-broker-server
COPY --chmod=0555 internal/cliexit ./internal/cliexit
COPY --chmod=0555 internal/credbroker ./internal/credbroker
COPY --chmod=0555 internal/egressproxy ./internal/egressproxy
COPY --chmod=0555 internal/injectionpolicy ./internal/injectionpolicy
COPY --chmod=0555 internal/rootio ./internal/rootio
COPY --chmod=0555 internal/tomlsubset ./internal/tomlsubset
COPY --chmod=0555 cmd/workcell-egress-proxy ./cmd/workcell-egress-proxy
COPY --chmod=0555 internal/providerpolicy ./internal/providerpolicy
COPY --chmod=0555 cmd/workcell-provider-policy ./cmd/workcell-provider-policy

RUN GOOS=linux GOARCH="${TARGETARCH}" /usr/local/go/bin/go build -mod=readonly -trimpath -buildvcs=false -ldflags='-buildid=' -o /out/ ./cmd/workcell-apt-broker-client ./cmd/workcell-apt-broker-server ./cmd/workcell-egress-proxy ./cmd/workcell-provider-policy \
  && touch -d "@${SOURCE_DATE_EPOCH}" /out/workcell-apt-broker-client /out/workcell-apt-broker-server /out/workcell-egress-proxy /out/workcell-provider-policy

FROM runtime-base AS provider-builder

ARG SOURCE_DATE_EPOCH

SHELL ["/bin/bash", "-o", "pipefail", "-c"]
WORKDIR /opt/workcell/providers

COPY runtime/container/providers /opt/workcell/providers
COPY --chmod=0555 runtime/container/install-provider-packages.sh /usr/local/bin/install-provider-packages.sh

RUN install-provider-packages.sh /opt/workcell/providers

# The npm CLIs of uncertified adapters install here, apart from the Tier 1
# provider packages. Only the runtime-uncertified stage copies their output.
FROM runtime-base AS uncertified-provider-builder

ARG SOURCE_DATE_EPOCH
ARG TARGETARCH

SHELL ["/bin/bash", "-o", "pipefail", "-c"]
WORKDIR /opt/workcell/providers-uncertified

COPY runtime/container/providers-uncertified /opt/workcell/providers-uncertified
COPY --chmod=0555 runtime/container/install-provider-packages.sh /usr/local/bin/install-provider-packages.sh

# The opencode-ai and @ampcode/cli packages need their install scripts to
# pick a binary, so the build picks it: the glibc package of the target
# architecture. On amd64 the opencode baseline build also runs on a CPU
# without AVX2; amp publishes one linux-x64 build.
RUN install-provider-packages.sh /opt/workcell/providers-uncertified \
  && case "${TARGETARCH}" in \
       arm64) opencode_package="opencode-linux-arm64" amp_package="@ampcode/cli-linux-arm64" ;; \
       amd64) opencode_package="opencode-linux-x64-baseline" amp_package="@ampcode/cli-linux-x64" ;; \
       *) echo "Unsupported TARGETARCH for the uncertified CLIs: ${TARGETARCH}" >&2; exit 1 ;; \
     esac \
  && install -D -m 0755 \
    "/opt/workcell/providers-uncertified/node_modules/${opencode_package}/bin/opencode" \
    /out/opencode \
  && install -D -m 0755 \
    "/opt/workcell/providers-uncertified/node_modules/${amp_package}/amp" \
    /out/amp \
  && touch -h -d "@${SOURCE_DATE_EPOCH}" /out/opencode /out/amp

# goose ships as a GitHub release archive, not an npm package. The first RUN
# names the musl archive of the target architecture. The second RUN downloads
# it and accepts it only when its sha256 equals one of the pins, so the
# architecture name chooses the URL but cannot choose an unpinned archive. The
# second RUN is one set -eu command list, so the pinned-input check reads the
# commands it runs. scripts/verify-upstream-goose-release.sh checks these pins
# against the GitHub release digests.
ARG GOOSE_VERSION=1.62.0
ARG GOOSE_SHA256_ARM64=b82209c4400afb6b0ae325e224224e83317e54e8981891dccc877f05152a3582
ARG GOOSE_SHA256_AMD64=5ecc265257a7e8d032d6b46ddca654e42b57051bb9da7ea0e821bfae89c2108c
RUN case "${TARGETARCH}" in \
    arm64) echo aarch64-unknown-linux-musl ;; \
    amd64) echo x86_64-unknown-linux-musl ;; \
    *) echo "Unsupported TARGETARCH for goose: ${TARGETARCH}" >&2; exit 1 ;; \
  esac > /tmp/goose-arch
RUN set -eu; \
  read -r GOOSE_ARCH < /tmp/goose-arch; \
  curl --ipv4 -fsSL "https://github.com/aaif-goose/goose/releases/download/v${GOOSE_VERSION}/goose-${GOOSE_ARCH}.tar.gz" \
    --retry 8 \
    --retry-all-errors \
    --retry-delay 5 \
    --connect-timeout 30 \
    -o /tmp/goose.tar.gz; \
  sha256sum /tmp/goose.tar.gz > /tmp/goose.sum; \
  grep -qxF -e "${GOOSE_SHA256_ARM64}  /tmp/goose.tar.gz" -e "${GOOSE_SHA256_AMD64}  /tmp/goose.tar.gz" /tmp/goose.sum; \
  tar -xzf /tmp/goose.tar.gz -C /tmp ./goose; \
  install -D -m 0755 /tmp/goose /out/goose; \
  touch -h -d "@${SOURCE_DATE_EPOCH}" /out/goose; \
  rm -f /tmp/goose-arch /tmp/goose.tar.gz /tmp/goose.sum /tmp/goose

FROM runtime-base AS runtime-builder

# Anthropic Claude Code native binary version and SHA256 checksums for each
# Linux architecture. Workcell pins the stable channel with the cool-off in
# policy/provider-bumps.toml. To update manually, read the stable release set
# from the public release bucket, verify the per-platform checksums in the
# corresponding manifest.json, update CLAUDE_VERSION, and refresh the
# CLAUDE_SHA256 values below.
ARG CLAUDE_VERSION=2.1.337
# OpenAI Codex CLI version and SHA256 checksums for each architecture.
# Workcell follows the stable npm channel and matching non-prerelease Rust
# release after the cool-off in policy/provider-bumps.toml. The runtime
# consumes the signed, statically linked musl Linux CLI and code-mode host.
# To update manually, verify all four GitHub release asset digests. Then
# refresh both checksum values for arm64 and amd64 below.
ARG CODEX_VERSION=0.174.0
# GitHub Copilot CLI native binary version and SHA256 checksums for each Linux
# architecture. Workcell pins the non-prerelease GitHub release asset and keeps
# token auth explicit through copilot_github_token instead of host GitHub CLI
# state.
ARG COPILOT_VERSION=1.0.121
ARG CODEX_RELEASE_URL=
ARG CODEX_CODE_MODE_HOST_RELEASE_URL=
ARG COPILOT_RELEASE_URL=
ARG RUST_VERSION=1.100.1
ARG TARGETARCH
ARG BUILDKIT_MULTI_PLATFORM=1
ARG SOURCE_DATE_EPOCH

WORKDIR /workcell-rust

ENV CARGO_HOME=/usr/local/cargo
ENV PATH=/usr/local/cargo/bin:${PATH}
ENV RUSTUP_HOME=/usr/local/rustup

SHELL ["/bin/bash", "-o", "pipefail", "-c"]

COPY --from=rust-toolchain /usr/local/cargo /usr/local/cargo
COPY --from=rust-toolchain /usr/local/rustup /usr/local/rustup

# hadolint ignore=DL3008
RUN apt_indexes_have_runtime_builder_packages() { \
      apt-cache show --no-all-versions \
      gcc \
      libc6-dev >/dev/null; \
    } \
  && install_runtime_builder_packages() { \
      DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      gcc \
      libc6-dev \
      && return 0; \
    } \
  && for attempt in 1 2 3 4 5; do \
       if DEBIAN_FRONTEND=noninteractive apt-get update \
         && apt_indexes_have_runtime_builder_packages \
         && install_runtime_builder_packages; then \
         break; \
       fi; \
       if [[ "${attempt}" -eq 5 ]]; then \
         exit 1; \
       fi; \
       rm -rf /var/lib/apt/lists/*; \
       sleep "$((attempt * 5))"; \
     done \
  && toolchain_target="" \
  && case "$(dpkg --print-architecture)" in \
       amd64) \
         toolchain_target="x86_64-unknown-linux-gnu"; \
         ;; \
       arm64) \
         toolchain_target="aarch64-unknown-linux-gnu"; \
         ;; \
       *) \
         echo "Unsupported dpkg architecture for Rust toolchain copy: $(dpkg --print-architecture)" >&2; \
         exit 1; \
         ;; \
     esac \
  && toolchain_bin="${RUSTUP_HOME}/toolchains/${RUST_VERSION}-${toolchain_target}/bin" \
  && "${toolchain_bin}/rustc" --version | grep -F "rustc ${RUST_VERSION} " >/dev/null \
  && rm -rf /var/lib/apt/lists/* /var/cache/apt/* /var/cache/debconf/*-old /var/cache/ldconfig/aux-cache \
  && rm -f /etc/ld.so.cache \
  && rm -rf /usr/local/rustup/downloads /usr/local/rustup/tmp

RUN TARGET_ARCH="${TARGETARCH:-}" \
  && if [[ -z "${TARGET_ARCH}" ]]; then \
       case "$(dpkg --print-architecture)" in \
         arm64) TARGET_ARCH="arm64" ;; \
         amd64) TARGET_ARCH="amd64" ;; \
         *) \
           echo "Unsupported dpkg architecture: $(dpkg --print-architecture)" >&2; \
           exit 1; \
           ;; \
       esac; \
     fi \
  && case "${TARGET_ARCH}" in \
    arm64) \
      CLAUDE_PLATFORM="linux-arm64"; \
      CLAUDE_SHA256="1159d8c5981163c3c988f8f543f0314ae2decee19d9c97926bad203ce93fb5ca"; \
      ;; \
    amd64) \
      CLAUDE_PLATFORM="linux-x64"; \
      CLAUDE_SHA256="e102f5752019657477a0f39f9c8eed2bab7bf99e6adbbe4be10f939a8990e282"; \
      ;; \
    *) \
      echo "Unsupported TARGETARCH: ${TARGETARCH}" >&2; \
      exit 1; \
      ;; \
  esac \
  && curl --ipv4 -fsSL "https://storage.googleapis.com/claude-code-dist-86c565f3-f756-42ad-8dfa-d59b1c096819/claude-code-releases/${CLAUDE_VERSION}/${CLAUDE_PLATFORM}/claude" \
    --retry 8 \
    --retry-all-errors \
    --retry-delay 5 \
    --connect-timeout 30 \
    -o /tmp/claude \
  && echo "${CLAUDE_SHA256}  /tmp/claude" | sha256sum -c - \
  && install -m 0755 /tmp/claude /usr/local/libexec/workcell/real/claude \
  && touch -d "@${SOURCE_DATE_EPOCH}" /usr/local/libexec/workcell/real/claude \
  && rm -f /tmp/claude

RUN TARGET_ARCH="${TARGETARCH:-}" \
  && if [[ -z "${TARGET_ARCH}" ]]; then \
       case "$(dpkg --print-architecture)" in \
         arm64) TARGET_ARCH="arm64" ;; \
         amd64) TARGET_ARCH="amd64" ;; \
         *) \
           echo "Unsupported dpkg architecture: $(dpkg --print-architecture)" >&2; \
           exit 1; \
           ;; \
       esac; \
     fi \
  && case "${TARGET_ARCH}" in \
    arm64) \
      CODEX_ARCH="aarch64-unknown-linux-musl"; \
      CODEX_SHA256="0e9d1672dababe7ff0acdb78126d44faefaba7481805e7f1adad6f96e371275f"; \
      CODEX_CODE_MODE_HOST_SHA256="3aa036ef5704bd69b6a879a2cd660269fb34419423773fbbe0fe491109b25198"; \
      ;; \
    amd64) \
      CODEX_ARCH="x86_64-unknown-linux-musl"; \
      CODEX_SHA256="f724403204e9c42ce4d4f7d4a3de15b1d7aadb267cd0dd86e1f8d6e6da54aca1"; \
      CODEX_CODE_MODE_HOST_SHA256="9cdd310f36f72e7cab61856a9e21820512235bd41923eab1f86cf73623d11e74"; \
      ;; \
    *) \
      echo "Unsupported TARGETARCH: ${TARGET_ARCH}" >&2; \
      exit 1; \
      ;; \
  esac \
  && if [[ -n "${CODEX_RELEASE_URL}" ]]; then \
       curl --ipv4 -fsSL "${CODEX_RELEASE_URL}" \
         --retry 8 \
         --retry-all-errors \
         --retry-delay 5 \
         --connect-timeout 30 \
         -o /tmp/codex.tar.gz; \
     else \
       curl --ipv4 -fsSL "https://github.com/openai/codex/releases/download/rust-v${CODEX_VERSION}/codex-${CODEX_ARCH}.tar.gz" \
         --retry 8 \
         --retry-all-errors \
         --retry-delay 5 \
         --connect-timeout 30 \
         -o /tmp/codex.tar.gz; \
     fi \
  && echo "${CODEX_SHA256}  /tmp/codex.tar.gz" | sha256sum -c - \
  && tar -xzf /tmp/codex.tar.gz -C /tmp \
  && install -o 0 -g 0 -m 0755 "/tmp/codex-${CODEX_ARCH}" /usr/local/libexec/workcell/real/codex \
  && if [[ -n "${CODEX_CODE_MODE_HOST_RELEASE_URL}" ]]; then \
       curl --ipv4 -fsSL "${CODEX_CODE_MODE_HOST_RELEASE_URL}" \
         --retry 8 \
         --retry-all-errors \
         --retry-delay 5 \
         --connect-timeout 30 \
         -o /tmp/codex-code-mode-host.tar.gz; \
     else \
       curl --ipv4 -fsSL "https://github.com/openai/codex/releases/download/rust-v${CODEX_VERSION}/codex-code-mode-host-${CODEX_ARCH}.tar.gz" \
         --retry 8 \
         --retry-all-errors \
         --retry-delay 5 \
         --connect-timeout 30 \
         -o /tmp/codex-code-mode-host.tar.gz; \
     fi \
  && echo "${CODEX_CODE_MODE_HOST_SHA256}  /tmp/codex-code-mode-host.tar.gz" | sha256sum -c - \
  && tar -xzf /tmp/codex-code-mode-host.tar.gz -C /tmp \
  && install -o 0 -g 0 -m 0755 "/tmp/codex-code-mode-host-${CODEX_ARCH}" /usr/local/libexec/workcell/real/codex-code-mode-host \
  && touch -d "@${SOURCE_DATE_EPOCH}" /usr/local/libexec/workcell/real/codex \
    /usr/local/libexec/workcell/real/codex-code-mode-host \
  && rm -f /tmp/codex.tar.gz /tmp/codex-code-mode-host.tar.gz \
    "/tmp/codex-${CODEX_ARCH}" "/tmp/codex-code-mode-host-${CODEX_ARCH}"

RUN TARGET_ARCH="${TARGETARCH:-}" \
  && if [[ -z "${TARGET_ARCH}" ]]; then \
       case "$(dpkg --print-architecture)" in \
         arm64) TARGET_ARCH="arm64" ;; \
         amd64) TARGET_ARCH="amd64" ;; \
         *) \
           echo "Unsupported dpkg architecture: $(dpkg --print-architecture)" >&2; \
           exit 1; \
           ;; \
       esac; \
     fi \
  && case "${TARGET_ARCH}" in \
    arm64) \
      COPILOT_PLATFORM="linux-arm64"; \
      COPILOT_SHA256="26644de7527063a2d422bd9aa32c6c48f9f5d2df27f1eac9921eab8929c7d383"; \
      ;; \
    amd64) \
      COPILOT_PLATFORM="linux-x64"; \
      COPILOT_SHA256="27a269d41bd5436a1cca1f8763cedc957c52e5cf185999374a9f679114a0f267"; \
      ;; \
    *) \
      echo "Unsupported TARGETARCH: ${TARGET_ARCH}" >&2; \
      exit 1; \
      ;; \
  esac \
  && if [[ -n "${COPILOT_RELEASE_URL}" ]]; then \
       curl --ipv4 -fsSL "${COPILOT_RELEASE_URL}" \
         --retry 8 \
         --retry-all-errors \
         --retry-delay 5 \
         --connect-timeout 30 \
         -o /tmp/copilot.tar.gz; \
     else \
       curl --ipv4 -fsSL "https://github.com/github/copilot-cli/releases/download/v${COPILOT_VERSION}/copilot-${COPILOT_PLATFORM}.tar.gz" \
         --retry 8 \
         --retry-all-errors \
         --retry-delay 5 \
         --connect-timeout 30 \
         -o /tmp/copilot.tar.gz; \
     fi \
  && echo "${COPILOT_SHA256}  /tmp/copilot.tar.gz" | sha256sum -c - \
  && tar -xzf /tmp/copilot.tar.gz -C /tmp copilot \
  && install -m 0755 /tmp/copilot /usr/local/libexec/workcell/real/copilot \
  && touch -d "@${SOURCE_DATE_EPOCH}" /usr/local/libexec/workcell/real/copilot \
  && rm -f /tmp/copilot.tar.gz /tmp/copilot

# Copy ONLY the Rust source before the expensive compile so that changes to
# adapters or shell scripts do not invalidate the cargo build cache layer.
COPY runtime/container/rust /workcell-rust

RUN export \
      SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH}" \
      CARGO_HOME=/workcell-rust/cargo-home \
      CARGO_TARGET_DIR=/tmp/workcell-rust-target \
  && toolchain_target="" \
  && case "$(dpkg --print-architecture)" in \
       amd64) \
         toolchain_target="x86_64-unknown-linux-gnu"; \
         ;; \
       arm64) \
         toolchain_target="aarch64-unknown-linux-gnu"; \
         ;; \
       *) \
         echo "Unsupported dpkg architecture for offline cargo build: $(dpkg --print-architecture)" >&2; \
         exit 1; \
         ;; \
     esac \
  && toolchain_bin="${RUSTUP_HOME}/toolchains/${RUST_VERSION}-${toolchain_target}/bin" \
  && RUSTC="${toolchain_bin}/rustc" \
    "${toolchain_bin}/cargo" build \
      --release \
      --locked \
      --offline \
  && install -m 0644 /tmp/workcell-rust-target/release/libworkcell_exec_guard.so /usr/local/lib/libworkcell_exec_guard.so \
  && install -m 0644 /tmp/workcell-rust-target/release/workcell-launcher /usr/local/libexec/workcell/core/launcher \
  # `git` is dispatched by workcell-launcher based on argv[0] (see
  # LAUNCH_TARGETS in src/bin/workcell-launcher.rs).  Hard-link the
  # already-installed launcher under the `git` name instead of building
  # a near-identical second binary; hard-link keeps mode/ownership/perms
  # and survives the layer compression that a symlink would not.
  && ln /usr/local/libexec/workcell/core/launcher /usr/local/libexec/workcell/core/git \
  && printf '/usr/local/lib/libworkcell_exec_guard.so\n' > /etc/ld.so.preload \
  && export LD_PRELOAD=/usr/local/lib/libworkcell_exec_guard.so \
  && rm -rf /tmp/workcell-rust-target /workcell-rust

# /etc/ld.so.preload loads the exec guard into every process from here on, and
# the guard refuses a child environment without its own preload. Declare it
# before the next RUN, or the build's own commands are the first thing refused.
ENV LD_PRELOAD=/usr/local/lib/libworkcell_exec_guard.so

# Copy adapters and control-plane scripts AFTER cargo build so that changes to
# these frequently-modified files do not invalidate the Rust compilation cache.
COPY adapters /opt/workcell/adapters
COPY runtime/container/bin/git /usr/local/libexec/workcell/git-wrapper.sh
COPY runtime/container/bin/node /usr/local/libexec/workcell/node-wrapper.sh
COPY runtime/container/bin/apt-helper.sh /usr/local/libexec/workcell/apt-helper.sh
COPY runtime/container/bin/apt-wrapper.sh /usr/local/libexec/workcell/apt-wrapper.sh
COPY runtime/container/bin/sudo-wrapper.sh /usr/local/libexec/workcell/sudo-wrapper.sh
COPY runtime/container/assurance.sh /usr/local/libexec/workcell/assurance.sh
COPY runtime/container/generated-adapters.sh /usr/local/libexec/workcell/generated-adapters.sh
COPY runtime/container/development-wrapper.sh /usr/local/libexec/workcell/development-wrapper.sh
COPY runtime/container/detached-stdin-wrapper.sh /usr/local/libexec/workcell/detached-stdin-wrapper.sh
COPY runtime/container/home-control-plane.sh /usr/local/libexec/workcell/home-control-plane.sh
COPY runtime/container/provider-wrapper.sh /usr/local/libexec/workcell/provider-wrapper.sh
COPY runtime/container/runtime-user.sh /usr/local/libexec/workcell/runtime-user.sh
COPY runtime/container/gemini-env-guard.mjs /usr/local/libexec/workcell/gemini-env-guard.mjs
COPY runtime/container/public-node-guard.mjs /usr/local/libexec/workcell/public-node-guard.mjs
COPY runtime/container/entrypoint.sh /usr/local/libexec/workcell/entrypoint.sh

RUN mkdir -p /etc/claude-code \
  && mkdir -p /etc/codex /etc/gemini-cli/policies \
  && cp /opt/workcell/adapters/claude/managed-settings.json /etc/claude-code/managed-settings.json \
  && cp /opt/workcell/adapters/codex/requirements.toml /etc/codex/requirements.toml \
  && cp /opt/workcell/adapters/gemini/system-settings.json /etc/gemini-cli/settings.json \
  && cp /opt/workcell/adapters/gemini/admin-policy.toml /etc/gemini-cli/policies/workcell.toml \
  && chmod 0755 /etc/gemini-cli /etc/gemini-cli/policies \
  && chmod 0444 \
    /etc/claude-code/managed-settings.json \
    /etc/codex/requirements.toml \
    /etc/gemini-cli/settings.json \
    /etc/gemini-cli/policies/workcell.toml \
  && chmod 0444 \
    /usr/local/libexec/workcell/assurance.sh \
    /usr/local/libexec/workcell/generated-adapters.sh \
    /usr/local/libexec/workcell/apt-wrapper.sh \
    /usr/local/libexec/workcell/apt-helper.sh \
    /usr/local/libexec/workcell/detached-stdin-wrapper.sh \
    /usr/local/libexec/workcell/development-wrapper.sh \
    /usr/local/libexec/workcell/entrypoint.sh \
    /usr/local/libexec/workcell/gemini-env-guard.mjs \
    /usr/local/libexec/workcell/git-wrapper.sh \
    /usr/local/libexec/workcell/home-control-plane.sh \
    /usr/local/libexec/workcell/node-wrapper.sh \
    /usr/local/libexec/workcell/public-node-guard.mjs \
    /usr/local/libexec/workcell/provider-wrapper.sh \
    /usr/local/libexec/workcell/sudo-wrapper.sh \
    /usr/local/libexec/workcell/runtime-user.sh \
  && chmod +x \
    /usr/local/libexec/workcell/core/launcher \
    /usr/local/libexec/workcell/assurance.sh \
    /usr/local/libexec/workcell/apt-wrapper.sh \
    /usr/local/libexec/workcell/apt-helper.sh \
    /usr/local/libexec/workcell/detached-stdin-wrapper.sh \
    /usr/local/libexec/workcell/development-wrapper.sh \
    /usr/local/libexec/workcell/home-control-plane.sh \
    /usr/local/libexec/workcell/public-node-guard.mjs \
    /usr/local/libexec/workcell/runtime-user.sh \
    /usr/local/libexec/workcell/sudo-wrapper.sh \
    /opt/workcell/adapters/claude/hooks/guard-bash.sh \
  && find /opt/workcell/adapters /etc/claude-code /usr/local/libexec/workcell /etc/codex /etc/gemini-cli -print0 | LC_ALL=C sort -z | xargs -0 touch -h -d "@${SOURCE_DATE_EPOCH}" \
  && touch -h -d "@${SOURCE_DATE_EPOCH}" \
    /etc/ld.so.preload \
    /usr/local/lib/libworkcell_exec_guard.so \
  && rm -rf /tmp/* /var/tmp/* /root/.npm /root/.cache

FROM runtime-base AS runtime

ARG SOURCE_DATE_EPOCH

SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# Copy provider node_modules directly — extraction at build time avoids
# tar decompression overhead on every container cold start.
COPY --from=provider-builder /opt/workcell/providers /opt/workcell/providers
COPY --from=runtime-builder /etc/claude-code/managed-settings.json /etc/claude-code/managed-settings.json
COPY --from=runtime-builder /etc/codex/requirements.toml /etc/codex/requirements.toml
COPY --from=runtime-builder /etc/gemini-cli/settings.json /etc/gemini-cli/settings.json
COPY --from=runtime-builder /etc/gemini-cli/policies/workcell.toml /etc/gemini-cli/policies/workcell.toml
COPY --from=runtime-builder /etc/ld.so.preload /etc/ld.so.preload
COPY --from=runtime-builder /opt/workcell/adapters /opt/workcell/adapters
COPY --from=runtime-builder /usr/local/lib/libworkcell_exec_guard.so /usr/local/lib/libworkcell_exec_guard.so
COPY --from=runtime-builder /usr/local/libexec/workcell /usr/local/libexec/workcell
COPY runtime/container/control-plane-manifest.json /usr/local/libexec/workcell/control-plane-manifest.json

# /etc/ld.so.preload loads the exec guard into every process from here on, and
# the guard refuses a child environment without its own preload. Declare it
# before the next RUN, or the build's own commands are the first thing refused.
ENV LD_PRELOAD=/usr/local/lib/libworkcell_exec_guard.so

RUN mv /usr/bin/git /usr/local/libexec/workcell/real/git \
  && chmod 0644 /usr/local/libexec/workcell/real/git \
  && mv /usr/local/bin/node /usr/local/libexec/workcell/real/node \
  && chmod 0755 /usr/local/libexec/workcell/real/node \
  && mv /usr/bin/sudo /usr/local/libexec/workcell/real/sudo \
  && chmod 0700 /usr/local/libexec/workcell/real/sudo \
  && ln -sf /usr/local/libexec/workcell/core/git /usr/local/libexec/workcell/git \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/libexec/workcell/core/codex \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/libexec/workcell/core/claude \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/libexec/workcell/core/copilot \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/libexec/workcell/core/gemini \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/bin/workcell-entrypoint \
  && ln -sf /usr/local/libexec/workcell/apt-wrapper.sh /usr/local/bin/apt \
  && ln -sf /usr/local/libexec/workcell/apt-wrapper.sh /usr/local/bin/apt-get \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/bin/node \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/bin/codex \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/bin/claude \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/bin/copilot \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/bin/gemini \
  && ln -sf /usr/local/libexec/workcell/core/git /usr/local/bin/git \
  && ln -sf /usr/local/libexec/workcell/core/git /usr/bin/git \
  && ln -sf /usr/local/libexec/workcell/sudo-wrapper.sh /usr/local/bin/sudo \
  && ln -sf /usr/local/libexec/workcell/sudo-wrapper.sh /usr/bin/sudo \
  && chmod 0444 \
    /etc/claude-code/managed-settings.json \
    /etc/codex/requirements.toml \
    /etc/gemini-cli/settings.json \
    /etc/gemini-cli/policies/workcell.toml \
    /usr/local/libexec/workcell/control-plane-manifest.json \
  && chmod 0644 \
    /opt/workcell/providers/node_modules/@google/gemini-cli/bundle/gemini.js \
  && rm -f /usr/bin/perlbug /usr/bin/perldoc /usr/bin/perlthanks \
  && chmod +x \
    /usr/local/libexec/workcell/core/git \
    /usr/local/libexec/workcell/core/launcher \
    /usr/local/libexec/workcell/detached-stdin-wrapper.sh \
    /usr/local/libexec/workcell/home-control-plane.sh \
    /usr/local/libexec/workcell/public-node-guard.mjs \
    /usr/local/libexec/workcell/sudo-wrapper.sh \
    /usr/local/bin/workcell-entrypoint \
    /opt/workcell/adapters/claude/hooks/guard-bash.sh \
  && rm -rf /tmp/* /var/tmp/* /root/.npm /root/.cache /var/lib/apt/lists/* /var/cache/apt/* /var/cache/debconf/*-old /var/cache/ldconfig/aux-cache \
  && rm -f /etc/ld.so.cache \
  && find \
      /opt/workcell/adapters \
      /etc/claude-code \
      /etc/codex \
      /etc/gemini-cli \
      /etc/ld.so.preload \
      /usr/local/bin \
      /usr/local/lib/libworkcell_exec_guard.so \
      /usr/local/libexec/workcell \
      /usr/bin/git \
      /usr/bin/sudo \
      -print0 | LC_ALL=C sort -z | xargs -0 touch -h -d "@${SOURCE_DATE_EPOCH}"

COPY --from=apt-broker-builder --chown=0:0 --chmod=0555 /out/workcell-apt-broker-client /out/workcell-apt-broker-server /out/workcell-egress-proxy /out/workcell-provider-policy /usr/local/libexec/workcell/

WORKDIR /workspace

ENV HOME=/state/agent-home
ENV CODEX_HOME=/state/agent-home/.codex
ENV PATH=/usr/local/bin:/usr/bin:/bin

# Defense-in-depth: default to the fixed unprivileged workcell UID/GID so that
# direct `docker run` without `--user root` stays non-root while still having
# a deterministic writable session home and tmp dir. The host launcher passes
# `--user 0:0` explicitly so PID 1 can perform runtime-user setup before
# dropping privileges via setpriv(1).
USER 65532:65532

ENTRYPOINT ["/usr/local/bin/workcell-entrypoint"]

# An uncertified adapter runs this image. Its agents install here, so a new
# uncertified agent does not change the runtime (Tier 1) image.
FROM runtime AS runtime-uncertified

LABEL org.workcell.runtime-stage="runtime-uncertified"

COPY --from=uncertified-provider-builder --chown=0:0 --chmod=0755 /out/opencode /usr/local/libexec/workcell/real/opencode
COPY --from=uncertified-provider-builder --chown=0:0 --chmod=0755 /out/amp /usr/local/libexec/workcell/real/amp
COPY --from=uncertified-provider-builder --chown=0:0 --chmod=0755 /out/goose /usr/local/libexec/workcell/real/goose

USER 0:0
RUN ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/libexec/workcell/core/opencode \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/bin/opencode \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/libexec/workcell/core/amp \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/bin/amp \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/libexec/workcell/core/goose \
  && ln -sf /usr/local/libexec/workcell/core/launcher /usr/local/bin/goose
USER 65532:65532

# Each build names its target. A build without --target reaches this stage and
# fails, so no build gets an uncertified image by default.
FROM runtime-base AS require-build-target

RUN echo "Build runtime/container/Dockerfile with --target runtime or --target runtime-uncertified." >&2 \
  && exit 1
