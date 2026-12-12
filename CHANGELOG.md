<!-- markdownlint-disable MD024 -->
# Changelog

This project uses a simple Keep a Changelog format.

The GitHub Releases page contains old details that are not in this file.

## Unreleased

### Added

- Bot merge waits until each Go module and npm package that a Dependabot PR
  moves to is 7 days old, the `cooldown` of `.github/dependabot.yml`.
  Dependabot opens a security update at once, so it skips that cooldown
  (`internal/metadatautil/bot_merge_cooloff_test.go`).
- Bot merge checks a PR opened before its branch ruleset changed. The bot that
  opened it must force-push the branch after that change, as
  `@dependabot recreate` does (`internal/metadatautil/bot_merge_test.go`).

### Fixed

- Claude Code now loads the `claude_mcp` file. The provider wrapper passes the
  mounted file with `--mcp-config` and `--strict-mcp-config`. Claude Code does
  not read `~/.mcp.json`, so the staged copy had no effect
  (`internal/testkit/security_boundary_test.go`). The `claude mcp list` command
  does not show these servers.
- Workcell rejects a `claude_mcp` file that is not a JSON object with an
  `mcpServers` object. Claude Code refuses to start with such a file
  (`internal/injection/render_injection_bundle_test.go`).

## v1.0.5 - 2026-12-09

The `v1.0.3` and `v1.0.4` tags did not produce a published release. This
release replaces them and has all changes of the `v1.0.3` and `v1.0.4`
sections. Workcell preserves the failed tags.

### Fixed

- The assembly job of the Release workflow now installs cosign and puts it in
  `/usr/local/bin` before it verifies the pinned upstreams again.
  `scripts/verify-upstream-codex-release.sh` needs cosign on its trusted PATH.
  The job had no cosign, and the `v1.0.4` Release run stopped there. A test now
  fails if a release job runs that script before it installs cosign
  (`internal/host/release/output_verification_workflow_test.go`).

## v1.0.4 - 2026-12-09

The `v1.0.4` attempt did not produce a published release. The Release run
stopped in the assembly job, before the signing job or a publish job started.
It replaced the `v1.0.3` tag, which has no release.

### Fixed

- The `Validate repository` step of the Release preflight now runs
  `scripts/ci/run-validate-in-validator.sh`, the lane that CI uses. The step
  had its own container command with no passwd record for the validator UID.
  The tests that run `ssh-keygen` or look up the user failed there, and the
  `v1.0.3` Release run stopped in preflight. The `v1.0.3` tag has no release.
- The Rust coverage step of the Release preflight now uses the `llvm-tools` of
  the Rust toolchain. The validator image had only the Debian LLVM 19 tools,
  which cannot read the profiles that Rust 1.100.1 writes
  (`scripts/verify-coverage.sh`, `tools/validator/Dockerfile`).
- `scripts/verify-release-outputs.sh` now expects the signature names that the
  signing job and the publisher use, such as
  `workcell-build-inputs.sigstore.json`. It expected
  `workcell-build-inputs.json.sigstore.json` and thus refused five of the nine
  signature files. The test fixture now must equal the asset list of the
  publisher (`internal/testkit/release_outputs_verify_test.go`).
- The Release workflow now copies each platform image into the release layout
  with `oras cp --platform` from the image index of the build. It then
  compares the result with the preflight manifest digest. ORAS 1.3.3 refused the old
  source, the digest of the nested platform manifest: `the descriptor is not
  a manifest`. A local run of the same commands with ORAS 1.3.3 shows the
  failure before and the same index digest after.
- The Release workflow now removes the empty `ingest` directory that ORAS
  leaves in the release layout before it makes the handoff archive. The
  signing job accepts only `oci-layout`, `index.json` and `blobs` in that
  archive, and thus refused it.

## v1.0.3 - 2026-12-08

The `v1.0.3` attempt did not produce a published release. The Release run
stopped in preflight, before a build job or a publish job started.

### Added

- `--target docker-engine` selects the preview-only
  `local_compat/docker-engine/compat` target: rootful Docker Engine on the
  Linux host kernel, a lower-assurance path. On Linux amd64 and arm64 hosts,
  `--dry-run` prints a reviewed plan and `--doctor` prints
  `doctor_docker_engine_socket` and `doctor_docker_engine_daemon`. The daemon
  probe runs no Docker CLI and reports `reachable` only for a root-owned socket
  that answers the Docker ping within 3 seconds
  (`internal/dockerengine/probe_test.go`). The plan reports
  `egress_enforcement=none`. A live launch, `--prepare`, and a dry-run on macOS
  or Windows exit with status 2, and the Linux matrix rows stay `preview-only`
  and `blocked` (`tests/scenarios/shared/test-docker-engine-dry-run.sh`).
- `workcell-citools refresh-action-inputs [--check] ROOT | --verify BASE ROOT`
  rewrites or checks `tests/fixtures/actions/inputs.tsv` from the pinned
  `uses:` lines (`internal/metadatautil/action_inputs_refresh.go`).
- `dependabot-follow-up.yml` uploads that table's patch for each Dependabot
  workflow bump with a read-only token, for the daily Dependabot check to push
  (`.github/workflows/dependabot-follow-up.yml`).
- `dependabot-inputs.yml` commits that table to each Dependabot action bump
  with the upstream-refresh App (`internal/metadatautil/dependabot_inputs_test.go`).
- `bot-merge.yml` merges a bot PR that passes its guard and every check, with
  no human review (`internal/metadatautil/bot_merge_test.go`).
- The hosted-controls audit checks each ruleset that `bot_merge_rulesets`
  pins for bot branches (`policy/github-hosted-controls.toml`).
  Bot merge trusts a pin only after that audit passed on the head of `main`
  (`internal/metadatautil/hostedcontrols_audit_gate.go`).
- `bot_merge_rulesets` pins the `upstream-refresh-writers` and
  `dependabot-writers` rulesets, so bot merge can merge green bot PRs
  (`policy/github-hosted-controls.toml`).
- `--target apple-container` selects the preview-only
  `local_vm/apple-container/per-session-vm` target. On Apple Silicon macOS 27
  or later, `--dry-run` prints a reviewed plan and `--doctor` prints
  `doctor_apple_container_host`. On other hosts, the dry-run names the host
  guard reason and exits with status 2. A live launch exits with status 2, and
  the matrix row stays `preview-only` and `blocked`
  (`tests/scenarios/shared/test-apple-container-dry-run.sh`).
- `--allow-uncertified-agent` runs an adapter whose manifest tier is
  `uncertified`. Without the option, or with a certified adapter, the launch
  fails (`internal/adapters/uncertified_test.go`). The session records
  `session_assurance_initial=lower-assurance-uncertified-adapter` and runs the
  `runtime-uncertified` image stage as `workcell:local-uncertified`.
- Workcell passes an option of an uncertified adapter only when the manifest
  `[flags]` `allow` list has it and `deny` does not. A word that
  names one of `[flags]` `other_commands` is refused (`reject_manifest_args`).
  Other words, such as a prompt, pass. `--inspect` now prints
  `session_assurance_initial`.
- `--agent opencode --allow-uncertified-agent` runs the OpenCode CLI
  (`opencode-ai` 1.19.3 on npm), the first uncertified adapter. Its egress
  allowlist is `opencode.ai:443`, and Workcell stages no OpenCode credential.
  `runtime/container/providers-uncertified/` pins the CLI apart from the Tier 1
  provider packages, and only the `runtime-uncertified` image installs it.
  `scripts/update-provider-pins.sh` refreshes the pin after the cool-off.
- `--agent amp --allow-uncertified-agent` runs the Amp CLI (`@ampcode/cli`
  0.0.1792166439-g8235ca on npm), the second uncertified adapter. Its egress
  allowlist is `ampcode.com:443` and `authapi.ampcode.com:443`. Workcell
  stages no Amp credential: Amp needs an Amp account, and its device login in
  the session saves the account in the session home. The pin follows the Amp
  build line, `0.0.<build>-g<commit>`, after the cool-off.
- `--agent goose --allow-uncertified-agent` runs the goose CLI (the
  `aaif-goose/goose` 1.55.0 GitHub release), the third uncertified adapter.
  The `runtime-uncertified` build downloads the static musl archive and checks
  its sha256. `scripts/verify-upstream-goose-release.sh` checks the pin against
  the release digests, and `scripts/update-provider-pins.sh` refreshes it after
  the cool-off. Its egress allowlist is `api.anthropic.com:443`. Workcell
  stages no goose credential: `goose configure` in the session saves the
  Anthropic API key in the session home.
- `runtime/container/Dockerfile` ends with a `require-build-target` stage that
  fails, so each runtime image build names its target
  (`internal/metadatautil/apt_broker_build_test.go`).
- `--egress-proxy` routes strict Colima egress only through a per-session SNI
  proxy sidecar on an internal network. The sidecar listens only on its
  internal-network address. Denied connections go to `<session>.egress-deny.jsonl`
  beside the session record. `session delete` removes it with the record. The launch summary reports
  `egress_enforcement=proxy`.
- The OCSF export maps an `egress_deny` audit record to a Network Activity
  event (`class_uid` 4001) with action `Denied` and disposition `Blocked`. The
  mapping version moved to `5`. The `egress-deny-audit-records` host helper reads
  a saved deny log as untrusted input and prints bounded audit records.
- `--egress-proxy` sessions append their denied connections to the audit
  chain of the session as `egress_deny` and `egress_summary` records. The proxy
  stops before the session is sealed, so `session verify` covers them.
- The `keychain-broker` credential resolver stages a `wcph-` placeholder for
  `claude_api_key` and `gemini_env` in place of the key. The injection
  manifest lists the session CA file `egress-ca.pem` for a session that brokers
  a key. The egress proxy now asks the host credential broker for each
  brokered value with the session token from `WORKCELL_BROKER_TOKEN`.
- The provider wrapper trusts the session CA that the injection manifest lists
  as `egress_ca_cert`, through `NODE_EXTRA_CA_CERTS` for Claude and Gemini. A
  listed CA that is absent stops the provider.
- The session record has a `credential_mode` field: `brokered` when the agent
  holds only a placeholder, and `direct` otherwise. `session show` prints it.
  The OCSF export maps it to `session.credential_mode`, and an audit
  `credential_mode` key to `audit.credential_mode`. The mapping version moved
  to `6`.
- The launcher writes `credential_mode` to the launch summary, the session
  record and the `launch` audit record.
- `--egress-proxy` activates the credential broker for a `keychain-broker`
  key. The launcher starts the host broker, gives the sidecar the guest socket,
  the token and the session CA, and publishes the CA into the bundle. The CA
  lives at most 24 hours, so a session that runs longer loses TLS to the
  brokered host. A Claude or Gemini API key from `source` stops such a launch.
- The `credential-broker-plan` host helper prints the egress proxy rules and
  the Keychain sources for the brokered keys of a bundle. The
  `publish-egress-ca` host helper checks the session CA from the sidecar and
  publishes it into the bundle. `injection-prepare-bundle` accepts
  `--broker-credentials`. The brokered keys use the fixed login Keychain items
  `workcell-claude-api-key` and `workcell-gemini-api-key`.
- The OCSF export maps the `credential_broker_start` and
  `credential_broker_summary` audit records to lifecycle events with
  `audit.key`, `audit.item`, `audit.granted` and `audit.denied`. The mapping
  version moved to `7`. The `credential-broker-audit-records` host helper
  reads a saved broker ledger as untrusted input and prints one summary record.
- `--egress-proxy` sessions append `credential_broker_start` after the broker
  starts and `credential_broker_summary` when it stops, before the seal.
- The `keychain-broker` resolver serves `codex_auth` in Codex API-key mode from
  the Keychain item `workcell-codex-api-key`. The agent gets
  `{"OPENAI_API_KEY":"<placeholder>"}`, and the proxy puts the key only into
  the `Authorization` header to `api.openai.com`. A Codex `auth.json` with
  `OPENAI_API_KEY` from `source` stops an `--egress-proxy` launch. Codex
  ChatGPT OAuth stays direct.
- A brokered session publishes `egress-ca-bundle.pem`, the image system roots
  and the session CA, and the manifest lists it as `egress_ca_bundle`. The
  provider wrapper clears any agent `CODEX_CA_CERTIFICATE` and sets it to the
  bundle. `publish-egress-ca` now takes the roots file too.
- `--egress-proxy` also takes `=on` or `=off`. The bare flag means `on`.
  Another value, or a second `--egress-proxy` flag in any spelling, stops the
  launch with status 2.

### Changed

- The launcher's safe Git wrapper gives git its filter driver overrides as
  `GIT_CONFIG_KEY_<n>` and `GIT_CONFIG_VALUE_<n>`, not as `-c` words. Git cuts a
  `-c` argument at its first equals sign. A driver whose name held one stayed
  live, and its clean command ran on the host at `session start` and
  `session diff`. Such a name could also give a command to a second driver
  (`scripts/workcell`, `scripts/check-pr-shape.sh`).
- The markdownlint tree no longer overrides `minimatch` and `re2js` to
  versions below what `markdownlint-cli` and `markdownlint` ask for. The lock
  now has `minimatch` 11.0.9 and `re2js` 2.9.1, which closes Dependabot alerts
  34, 35 and 36. Pinned-input checks refuse an override that is not an exact
  version. They also refuse an override below a range in the lock. The
  `minimatch` advisory floor is now 11.0.8
  (`internal/metadatautil/pinnedinputs_node.go`).
- The markdownlint lock now has `minimatch` 11.0.10, which closes Dependabot
  alert 37. The `minimatch` advisory floor is now 11.0.10
  (`internal/metadatautil/pinnedinputs_node.go`).
- The provider argument policy of the runtime is now Go code
  (`internal/providerpolicy`). The entrypoint and the provider wrapper run it
  through `workcell-provider-policy` in place of the shell policy functions. A
  differential test in the C locale showed the same decisions and messages for
  both policies over a generated argument corpus. One change: a Codex `--profile` with the
  session mode no longer stops the launch with a silent exit 1. A safe
  `--config=` override as the last argument also passes now.
- The Go provider policy refuses two argument forms that the shell policy
  passed, and `internal/providerpolicy/providerpolicy_test.go` covers both.
  A Codex profile value that starts with `=`, as in `--profile =strict`, is
  the literal profile name `=strict`. A Gemini or Copilot long option name
  with a control or non-ASCII byte is refused.
- The `apple-container` host guard now requires Apple Silicon macOS 27 or
  later. It required macOS 26 before. `RequireMacOS26` is now `RequireMacOS27`
  (`internal/applecontainer/guard.go`). The matrix row stays `preview-only`
  and `blocked`.
- The preview-only `apple-container` target now writes its audit records with
  the `prev_digest` and `record_digest` chain of the launcher. So the A5
  signer can seal its sessions, and `session verify` can check them. Workcell
  signs a session only at launcher finalization, and this target has no launch
  path, so its sessions stay unsigned. No operator command signs them. The
  no-chain exception is removed: the signer and `session verify` now fail on a
  log with no digest chain. Older `apple-container` sessions have no chain and do not
  verify (`internal/host/auditseal/applecontainer_test.go`).
- On Linux, Workcell stages host inputs, shadows, and token handoffs under
  `~/.cache/colima`, and keeps session snapshots there. Before, it used
  `~/Library/Caches/colima` on every host. macOS does not change.
  `colima_staging_cache_root` in the launcher and `colimautil.CacheRoot` in Go
  use one rule, and `TestCacheRootMatchesShellHelper` keeps them equal.
  The uninstaller removes the staging roots under the same root.
- The egress proxy is now the default for strict Colima sessions. The agent
  container has no resolver, and the launch summary reports
  `egress_enforcement=proxy`. `--egress-proxy=off` keeps the old strict
  session: the profile-wide allowlist and the resolver of the VM. Other modes
  and targets do not change.
- A strict Colima launch now stops on a Claude, Gemini or Codex API key from
  `source`. Store the key in its Keychain item with `resolver =
  "keychain-broker"`, or launch with `--egress-proxy=off`. `--auth-status`,
  `--doctor`, `--inspect` and `--prepare-only` do not stop on such a key.
- A strict Colima launch now refreshes a prepared image that was built from
  other inputs, as `--egress-proxy` launches did before.
- The session record has an `egress_enforcement` field, and `session show`
  prints it. The `launch` audit record carries it as its last field. The OCSF
  export maps both, and the mapping version moved to `8`.
- `session fork` replays the egress proxy setting of the parent from its
  signed launch record. Before, a child of an `--egress-proxy` parent ran
  without the proxy.
- `session restore --id SESSION_ID --snapshot SNAPSHOT_ID` puts a snapshot
  back into the worktree of a session. The session must be stopped and
  isolated. Restore reads the snapshot commit only from signed audit records,
  never from a store ref.
  It first snapshots the worktree and prints that id as
  `pre_restore_snapshot_id`. It appends a `session_restore` audit record and
  signs the audit head again.
- Gemini now runs with `gemini-env-guard.mjs`. A `.env` file can no longer set
  a variable that the wrapper did not set, even when Gemini reads it again.
  Node's `process.loadEnvFile` goes through the guard, and a worker thread
  cannot share the environment.
  The wrapper sets each Gemini auth variable from the auth env mount, or to an
  empty value, and never from `~/.gemini/.env`. Container smoke plants `.env` files and
  checks that none of their variables reaches Gemini
  (`tests/gemini/env-canary-probe.mjs`).
- Gemini runs no MCP tool outside yolo mode
  (`adapters/gemini/admin-policy.toml`).
- Gemini now reads a root-owned admin policy at
  `/etc/gemini-cli/policies/workcell.toml`. A policy file or setting that the
  agent writes can no longer lift Gemini's own prompts or plan-mode limits
  outside yolo mode (`scripts/container-smoke.sh`). A run with no terminal can
  no longer enter plan mode. Gemini saves no "always allow" answer and runs no
  tool discovery command.
- Outside yolo mode, Gemini runs no subagent
  (`adapters/gemini/admin-policy.toml`).
- The provider wrapper starts Gemini's Node with `--no-global-search-paths`
  (`runtime/container/provider-wrapper.sh`). Gemini 0.72.0 loads optional
  modules that Workcell does not install, such as `bufferutil`. Node no longer
  looks for them in `$HOME/.node_modules` or `$HOME/.node_libraries`, where
  the agent can put its own.
- Each Node child and worker thread that Gemini starts loads the env guard.
  The provider wrapper puts `--no-global-search-paths` and an `--import` of
  the guard in Gemini's `NODE_OPTIONS` (`runtime/container/provider-wrapper.sh`).
  `runtime/container/gemini-env-guard.mjs` keeps `NODE_OPTIONS`, `PATH` and
  `HOME`, adds itself to each worker's `execArgv` and throws on a worker that
  runs a string. The public `node` wrapper also passes
  `--no-global-search-paths`. Both wrappers run `bundle/gemini.js`, and
  neither reads the package `bin` (`runtime/container/bin/node`).
- The env guard reads each Gemini worker option once, throws on a getter and
  hides Node's own `Worker` class (`runtime/container/gemini-env-guard.mjs`).
  A thread handle starts only when Node made it inside the guard's `Worker`,
  so a handle taken from another worker cannot share the environment.

### Security hardening

The X1 baseline audit produced 10 items.
The fixes are below.
`docs/security/audit-2026-10.md` lists scope, severity, and the status of each item.

- `publish-pr` (`internal/publishpr/host_exec.go`) now refuses a workspace whose Git directory is not its own `.git` directory.
  A `.git` file, a `.git` link, or a `commondir` file from the session sent the publication to another repository on the host.
  It also refuses an alternates file, `info/grafts`, a symbolic link, a FIFO, or a foreign `worktrees/*/commondir` in the Git directory.
  With `extensions.worktreeConfig` on, it refuses a `config.worktree` file.
  Publication and `scripts/check-pr-shape.sh` turn off `core.fsmonitor`, replace refs, grafts, the commit-graph, and the multi-pack index.
  Like the launcher on the safe path, `publish-pr` refuses a linked worktree.
- Session capture no longer follows container symbolic links on the host (#750).
- The launcher now refuses a safe-path workspace with a Git `commondir` redirect (#744).
- The SSH config check parses `Keyword=value` syntax and rejects SSH sources in the workspace (#743).
- The Colima egress allowlist now replaces its chains atomically (#746).
- The Codex override guard now covers the `projects` table (#742).
- Codex requirements and Gemini system settings now use provider system scope (#751).
- CI now verifies vendored Rust crates against crates.io (#745).
- `session logs` now refuses a symbolic link when it opens the log file (#740).
- Session capture now fails closed when it cannot copy a container file (#761).
- Provider wrappers now trust only root-owned runtime state files (#749).
- The decoder for audit records now rejects NUL bytes (#739).
- `session delete` now stops a credential broker that a failed launch left
  without a proxy network, and removes its state file and ledger (#862).
- `publish-egress-ca` now refuses a session CA whose own validity period is
  longer than 24 hours plus the one-minute backdate. It checks the period, not
  the host clock, so VM clock skew does not refuse a valid CA
  (`internal/injection/egress_ca.go`).
- Workcell now creates `.git/workcell-sessions` with mode `0700`, and sets an
  existing one with a group or other permission bit to `0700`. It refuses one
  that the user does not own, one with an extended ACL, or a symlink, and never
  changes a symlink target (#945).
- The Gemini policy now reads arguments as yargs-parser 21 does
  (`internal/providerpolicy/providerpolicy.go`). It reads each letter of a short
  option group, also after a value option, so `-my` and `-pyes` no longer turn
  on `--yolo`. It reads `--y` as `-y`, `--yolo.x` as `--yolo`, and `--yolo_-`
  as `--yolo`. A `--` right after `-r` or `-w` no longer ends the check,
  because yargs takes it as that option's value.
- The Gemini policy now refuses `--skip-trust`, as Claude refuses
  `--trust-workspace` (`internal/providerpolicy/providerpolicy.go`,
  `adapters/gemini/adapter.toml`). Workcell already trusts
  `/workspace`, and in `breakglass` the option would skip Gemini's own
  folder-trust flow. The policy also refuses `--no-policy` and the other
  negated unsafe list options, which yargs reads as the path `false`
  (`internal/providerpolicy/providerpolicy.go`).
- The Gemini policy now refuses the options that the Gemini help hides:
  `--fake-responses`, `--fake-responses-non-strict`, `--record-responses` and
  `--is-command` (`internal/providerpolicy/providerpolicy.go`).
- The provider wrapper now clears `GEMINI_CLI_TRUST_WORKSPACE`, which acts as
  `--skip-trust`, and the other Gemini variables that turn folder trust off or
  move its files (`runtime/container/provider-wrapper.sh`).
- The provider wrapper now sets those Gemini variables to an empty value, so a
  `.gemini/.env` file cannot set them again
  (`runtime/container/provider-wrapper.sh`). It does the same for
  `GEMINI_SYSTEM_MD`, `GEMINI_CLI_EXP_AGENT` and the extension registry.
- The provider wrapper now pins Gemini's telemetry and OpenTelemetry
  variables, so a `.env` file cannot turn telemetry on or log prompts to a
  file (`runtime/container/provider-wrapper.sh`). It also pins the
  `GEMINI_PROMPT_*` section switches, the log file variables and the
  authentication and TLS variables that Gemini reads. The OAuth callback and
  redirect host variables, the Bazel test variables, `DEV`, the Cloud Shell
  variables and the metadata server variables are pinned too.
- The launcher now reads the workspace Git index through its safe Git wrapper.
  A `core.fsmonitor` program in the workspace Git config no longer runs on the
  host at launch or at `--dry-run`. This closes a gap that X1-09 left
  (`internal/testkit/security_boundary_test.go`).
- The launcher now refuses a workspace whose Git index holds a path that is
  absolute or has a `..` component. Such a path no longer makes a mask remove
  or replace a host path outside the workspace
  (`internal/testkit/security_boundary_test.go`).
- Workcell now refuses the Vault CLI token file (`~/.vault-token`) as a
  credential source. `workcell auth set --source` stops with an error and
  copies nothing, and an injection policy that names the file is not valid
  (`internal/host/authstate/authstate_test.go`).
  `policy/forbidden-host-paths.toml` lists the path, and
  `scripts/verify-invariants.sh` now requires that file and the conflict-free
  subset in `AGENTS.md` to name the same entries.
- The host `git status`, `git add`, `git switch`, `git fetch` and `git push`
  that `publish-pr` runs on a workspace no longer start a second git in a
  nested repository. Thus a program that the Git config of a nested repository
  names no longer runs on the host, also with `--dry-run`
  (`internal/publishpr/nested_repository_test.go`).
- `publish-pr` reads the Git index once into a private copy, and the copy
  holds all entries of a split index. It stages and commits on that copy. Then
  it makes the copy the Git index of the workspace. Thus `publish-pr` ignores
  a nested repository that a session adds to the Git index or to its shared
  index during `publish-pr`. Changes that the session makes to the Git index
  during `publish-pr` are lost
  (`internal/publishpr/nested_repository_test.go`).
- The `publish-pr --dry-run` plan keeps each byte of a path that is not UTF-8.
  It writes control and format characters, such as a bidirectional override,
  as octal escapes (`internal/publishpr/host_exec_test.go`).
- The Git index that `publish-pr` writes gets the mode that git gives it, from
  the umask or `core.sharedRepository`
  (`internal/publishpr/nested_repository_test.go`).
- Injection inputs and credential sources now refuse a file with more than one
  hard link (`internal/injection/stage_direct_mounts.go`,
  `internal/secretfile/open_unix.go`). The host credential denylist compares
  paths, so a second name for a file under `~/.ssh` or another denied root
  passed it.
- The host credential denylist also compares file identity
  (`internal/host/authstate/authstate.go`). A second path to a denied root,
  such as a bind mount or the macOS `/System/Volumes/Data` firmlink, no longer
  passes it.
- The host mount-source check in `scripts/verify-invariants.sh` now covers
  `~/.claude.json`, `~/.config/claude-code` and `~/.mcp.json`. A test keeps its
  list the same as the runtime denylist
  (`internal/host/authstate/verifier_lockstep_test.go`).

### Added

- Container smoke now checks the option inventory of each certified provider
  CLI. It fails when the CLI help shows an option or a top-level command that
  the adapter manifest does not classify. The provider pin updater restamps
  the fixtures.
- Container smoke checks the env inventory of the Gemini CLI bundle in
  `tests/fixtures/env/gemini.txt`, and repository validation checks its classes.
- The upstream refresh classifies each new Gemini env entry with no review.
  It unsets each new name in the provider wrapper that bash, the loader and
  the Workcell sources leave alone. The env guard keeps a `.env` file from
  adding a name, so a verified Gemini release merges with no person.

### Fixed

- `workcell --gc` no longer removes a Workcell cache root that a run starts to
  use as gc runs (#812). Each Go cache writer holds a shared lock on
  `workcell.lock` beside the cache root. Its child processes inherit the
  lock, so it lasts until the run and its children exit. The gc removes a
  root only under an exclusive lock, and it does not wait for one. A root
  that a run holds, or whose lock file is unsafe, stays.
- A symlinked cache home works with the cache lock, and so does one spelled
  with a trailing slash or `..`. A cache root that is a symlink shares one lock
  with the directory that it points to. A `sudo` run that keeps `HOME` gives the
  cache home and lock file that it creates to the user. A run that cannot take
  the lock because of a temporary failure stops. A run that cannot lock for a lasting reason, such
  as a missing `/usr/bin/perl`, warns, and gc keeps its root. The uninstaller
  takes the same lock and removes the lock file with the root.
- Strict Colima launch now passes post-start mount validation when Colima adds
  its own read-only cache root (`internal/colimautil/colima.go`). The launcher
  now gives each `colima` command `XDG_CACHE_HOME=<cache>/workcell/colima-xdg`,
  so that root holds no Workcell staging or snapshot store. The validator
  accepts only that exact root, and only as read-only
  (`internal/colimautil/colima_cache_mount_test.go`). The scenarios, the
  uninstaller and the verify cleanup run `colima` through the same setting.
  `workcell --gc` keeps that root.
- Colima keeps its VM images under `<cache>/workcell/colima-xdg/colima`, so
  the first launch after this change downloads the image again and needs
  network. On Linux, Lima's download cache moves to
  `<cache>/workcell/colima-xdg/lima`. `workcell --gc` does not prune either.
- The scheduled Rust fuzz lane builds again. Its dated nightly
  (`nightly-2026-07-02`, rustc 1.98) was older than the crate's
  `rust-version` of 1.99, so cargo refused to build the fuzz targets. The lane
  now builds with the crate's pinned stable toolchain, which the upstream
  refresh moves with `rust-version`. It sets `RUSTC_BOOTSTRAP=1` for the
  non-shipping fuzz build only.
- The Claude policy now rejects the `upgrade` alias of `update`.
- The provider policy now rejects more commands and flags of the refreshed
  CLIs. `internal/testkit/flag_inventory_policy_test.go` checks each one.
  Claude `purge` deletes Claude Code state. Copilot `config` changes settings
  such as `allowedUrls`. Copilot `sandbox` changes its command sandbox.
  Copilot `--mcp-github-auth` sends the GitHub credential to an MCP server.
- The Copilot policy now rejects `--assisted-approval`.
- The Codex policy now rejects `--approve-for-me`, its hidden alias
  `--not-so-yolo`, and `--ignore-rules`. It also rejects an
  `approvals_reviewer` config override.
- The Claude and Codex policies now reject the `--flag=value` form of each
  denied option.
- The Gemini policy now rejects the glued short form (`-y` followed by text)
  and the attached long form (`--yolo=true`) of its autonomy override.
- The Gemini policy now rejects `-s`, `--allowed-tools`, `--policy`,
  `--admin-policy`, and `--include-directories`, their camel-case spellings,
  and `y` or `s` inside a short option group. Text after `--` stays prompt text.
- The provider pin updater no longer moves a pin back to an older release when
  the cool-off window grows. It keeps the current pin and reports the older
  candidate as held (`current-newer-than-cooled-candidate`).

### Known issues

- On macOS, each `workcell` command prints
  `/bin/getent: No such file or directory` on stderr, because macOS has no
  `getent` program. The command continues, and its stdout does not change.

## v1.0.2 - 2026-08-05

This release is the first published 1.0 release. The `v1.0.0` and
`v1.0.1` tags did not produce published releases. Workcell preserves both
failed tags.

### Changed

- Workcell updated the Debian snapshot after the release check found an
  upstream change.
- Workcell updated the pinned Rust toolchain image after the release check
  found a new
  image digest.
- Workcell updated the pinned Node.js base image after the release check found
  a new
  image digest.

## v1.0.1 - 2026-08-04

The `v1.0.1` attempt did not produce a published release. It replaced the
`v1.0.0` attempt, which also did not produce a published release. The
`v1.0.0` workflow uploaded all assets to a draft release. The default Actions
token could not read the final immutable-release control. Workcell preserves
the failed tags and draft release.

### Fixed

- recheck `hosted-controls-audit` in a minimal final publication job after the
  release-approved artifact build, then hand that fresh result to the
  publisher explicitly; retain the publisher's direct check when its default
  token can read the endpoint, and accept only GitHub's exact
  integration-permission denial when the fresh precheck is present.
- gate Claude refreshes on the later of stable-registry publication and native
  manifest build times so delayed channel publication cannot shorten the
  provider cool-off.

## v1.0.0 - 2026-08-04

Workcell 1.0 freezes the supported operator contract and records a final GO
decision for the Apple-Silicon macOS release boundary. Supported launch remains
limited to strict Colima and lower-assurance Docker Desktop compatibility;
remote macOS targets stay preview-only, and Linux and Windows remain blocked as
operator hosts.

### Changed

- freeze the versioned v1 public contract under the published deprecation
  policy while keeping candidate certification and final release readiness as
  separate evidence gates.
- refresh the release provider pins to Claude Code `2.1.221` and Copilot CLI
  `1.0.78` after the reviewed cool-off, including Claude's upstream
  permission-check bypass fix.
- defer Docker Buildx pin refreshes until the candidate appears in the install
  catalog used by `setup-buildx-action`, preventing premature CI updates.

### Fixed

- give detached provider sessions a real pseudoterminal while preserving the
  controlled host send/attach channel, so interactive Tier 1 CLIs do not exit
  immediately with a non-terminal stdin error; keep interactive attach portable
  to the system Bash shipped by macOS; and keep graceful stop signal forwarding
  inside the managed supervisor after the runtime drops privileges.
- remove temporary Buildx resources after every runtime-image build attempt,
  with exact target, random identity, ownership, and inventory checks.
- stage and hash the exact GitHub release asset inventory before the first
  hosted mutation, upload only from unlinked read-only handles, and verify each
  uploaded SHA-256 before publishing the immutable release.

## v1.0.0-rc.2 - 2026-07-12

Supersedes v1.0.0-rc.1, which was tagged but never published: its release
workflow failed in the new arm64 Copilot runtime-image probe, whose build
requested a manifest-list output (`BUILDKIT_MULTI_PLATFORM=1`) that the
`--load` docker exporter rejects on the buildx `v0.35.0` pin, and release
preflight then failed closed on that check. This release fixes the probe and
carries the full v1.0.0-rc.1 content below.

### Fixed

- build the release-time arm64 Copilot help-probe image as a plain
  single-platform image so it can be loaded and probed; the probe never
  compared digests against the reproducible-build manifest, so manifest-list
  packaging was never needed there.

## v1.0.0-rc.1 - 2026-07-09

This entry reconstructs the v0.12 through v0.15 milestone train plus the 1.0
release-candidate gate work in one pass: those milestones shipped only as
main progression, with no intermediate tags, so no fake per-version headings
are recorded below. Grouped by user- and operator-facing theme, not
chronology.

### Added

- add `workcell session verify --id`, which recomputes the session's audit
  hash-chain from a per-host signing key, rejects duplicate-key and reordered
  or dropped entries, and fails closed (exit `0`/`1`/`2`); session-stop now
  signs the finalized audit chain automatically, and the trust model
  (host-signed, not host-root re-signed) is documented.
- add `workcell session export --format ocsf`, an OCSF-mapped (Application
  Lifecycle, class `6002`) export of session and audit-record events as JSON
  Lines, with per-writer audit-line decoding, duplicate-key rejection, a
  known-field allowlist for audit keys, and hard redaction of free-form
  operator messages.
- deny repo-defined MCP server configuration (`.mcp.json`,
  `.github/mcp.json`) by default in `strict` mode; a committed config is
  neutralized before it reaches the provider unless the operator opts in
  with a dated acknowledgement token.
- publish `policy/hardening-profile.toml`, a reviewed artifact recording the
  container hardening posture (capability drops, read-only rootfs, tmpfs
  mount flags, egress inventory) with a conformance check that fails CI on
  drift from the shipped launcher.
- add a verified consumer install path: `install-release.sh` now verifies
  the cosign signature and digest of a downloaded release bundle before
  extraction, refusing a tampered or unsigned bundle by default; an explicit
  offline bypass requires two separate flags and prints a loud warning.
- add `workcell support-bundle`, which collects operator-facing diagnostics
  with documented redaction rules; add an operator incident-response
  runbook for suspected boundary breaches (agent escape, credential
  exposure, workspace tamper) that walks detect, contain, preserve,
  collect, and report using existing tooling.
- add `workcell session list --parallel`, which groups concurrent sessions
  by their shared source repository and renders each sibling's isolated
  worktree, branch, and container, plus a scenario proof that same-repo
  parallel sessions get distinct clone paths, branches, and containers with
  no visible cross-writes.
- evaluate an Apple `container` backend (`local_vm/apple-container`,
  macOS 26+): go/no-go recorded as GO on the evaluation only; the backend
  ships preview-only and support-invisible, Colima remains the default and
  the only supported backend below macOS 26, and promotion to a supported
  backend is deferred post-1.0 pending a funded real-boundary certification
  lane.
- add a session-start latency benchmarking harness (cold/warm/cache-hit,
  median/p90/stddev) with a reproducible dry-run mode; live measurements are
  deferred to local-operator certification and are not fabricated.
- add a public contract inventory and drift check, a support-tier legend,
  docs link/orphan CI checks, an OWASP Agentic Top-10 control mapping, a
  SLSA v1.0 Build-track gap analysis, a CI/CD threat model, a standards
  watchlist, and a unified exit-code contract across the CLI surface.
- add a scheduled mutation-score CI lane with a published baseline and
  regression gate, a reviewed GitHub Actions allowlist, and centralized CI
  tool-pin policy.
- add Go fuzz targets across parser and injection-boundary code plus Rust
  `cargo-fuzz` targets for the exec-guard classifiers, wired into a
  scheduled fuzz lane; add exec-guard syscall-shim performance baselines.
- add a fail-closed GitHub Copilot Tier 1 adapter and a fail-closed
  Antigravity adapter scaffold.
- add `workcell --version`, which prints the first released version heading
  from `CHANGELOG.md` using the same rule as the support bundle (so the two
  version sources cannot disagree); it reports semver pre-release suffixes
  such as `v1.0.0-rc.1` rather than overstating a final release (hyphenated
  pre-release identifiers included), works toolchain-free as the bare first
  argument on hosts without a Go toolchain, is honored after other global
  options on provisioned hosts and through the debug-wrapper install, and
  prints `unknown` rather than failing when no heading is present.

### Changed

- migrate the `verify-invariants.sh` static invariants (thousands of checks
  across host, runtime, provider, and policy boundaries) from bash into a
  typed Go validator suite (`internal/workcellhardening` and related
  packages); the residual left in bash is provably non-static (real-repo
  state, not fixed patterns) and is recorded as an intentional scope
  boundary, not an oversight.
- modularize the 8,900-line launcher script: extract host detection, trusted
  host-command execution, Go/Colima host-utility wrappers, and
  egress-endpoint assembly into `scripts/lib/launcher/`, and document the
  full contract (required tools, environment expectations, exit codes, test
  override flags) in `docs/launcher-contract.md`.
- split the oversized pinned-input validator (`internal/metadatautil`) into
  per-ecosystem files for GitHub Actions workflows, Node/npm, and Docker;
  the remaining Rust and Python validators stay inline as an accepted,
  non-oversized remainder.
- extract the git-policy module from the Rust interception library's
  monolithic `lib.rs` into its own file, with the shim's exported symbol set
  and behavior byte-identical; further module splits are follow-up work.
- add property-based (randomized-lifecycle) tests for the session lifecycle
  covering encode/decode round-tripping, terminal-status monotonicity, and
  log-injection defenses, using the standard library's `testing/quick`
  rather than a new dependency.
- restructure the README into tiered documentation entry points, add
  maintained architecture diagrams, document the injection-policy schema
  with per-provider examples, and deepen the contributor runbook and
  adapter READMEs.
- split regex-kind and fixed-string-kind check patterns onto separate
  fields in `internal/workcellhardening` so literal patterns (such as a
  pinned hostname) can never be misidentified as an unanchored regular
  expression; closes all 10 open CodeQL hostname-regex alerts with no
  suppressions and no behavior change.
- amend the 1.0 release criteria: defer dual-control release approval (B2,
  no second trusted maintainer), the funded third-party boundary audit and
  OpenSSF Best Practices badge (B7), the automated real-boundary
  certification lane (B6, no runner funding), and the adoption growth kit
  and rendered docs site (E6) to post-1.0. 1.0 instead relies on documented
  single-maintainer release controls and local-operator certification of
  both the strict Colima and compat Docker Desktop boundaries on the
  maintainer host; each deferral is recorded with its tradeoff.
- refresh pinned upstream inputs (toolchains, base images, provider pins) to
  the newest reviewed versions; at rc.1 cut the reviewed pins are Codex CLI
  `0.144.1`, Claude CLI `2.1.207`, Copilot CLI `1.0.70`, Gemini CLI `0.50.0`,
  Go `1.26.5`, and Rust `1.97.0`, with sigstore-verified provider tarball
  digests updated in lockstep.

### Fixed

- harden security pins and direct mount staging, keep Colima staging cache
  mounts correct, and keep pin hygiene green when the upstream Rust Docker
  tag lags.
- heal an audit-log append boundary that could produce a torn write, and
  recover a write-only audit log on the read path.
- pin the scheduled Rust fuzz lane to a dated nightly toolchain instead of
  the moving `nightly` alias, so an upstream nightly release can no longer
  silently change fuzz coverage or break the lane.
- make the upstream-pins refresh helpers replace files atomically while
  preserving their modes: rewriting a pinned script no longer strips its
  executable bit (which shipped spurious mode-only diffs and broke the
  refresh-PR parity run), and an interrupted write can no longer leave a
  truncated target behind; also serialize the `--version` testkit fixtures
  to remove an ETXTBSY flake.

### Documentation

- document the day-two install lifecycle (install, upgrade-in-place,
  rollback, `--gc`, uninstall) with an explicit CI-automatable versus
  local-operator-certification split, backed by an offline end-to-end test
  of `install-release.sh` against a fixture release.
- document the OCSF-mapped session export in the enterprise evidence
  baseline, the Rust/Go/shell language-boundary doctrine, and the
  syscall/filesystem hardening profile referenced above.

### Security

- close a boundary/exfiltration gap where a committed `.mcp.json` could
  reach the agent provider even in `strict` mode.
- add signed, tamper-evident session audit records: a per-host P-256 signing
  key is generated and hardened under an owner-secured, symlink-resistant
  directory, and audit-chain verification detects offline tampering,
  reordering, drops, and duplicate-key injection; it does not protect
  against host-root re-signing, which is documented as an explicit
  boundary of the trust model.
- close the installer-side supply-chain gap: an unsigned or tampered
  release bundle is refused before its own installer ever runs.
- harden the Codex adapter to a deny-by-default posture: managed sessions
  now pass Codex subcommands through an explicit allowlist (with `debug`
  denied wholesale because its second-level subcommands are not read-only),
  guard every sandbox/profile/approval/cd value-flag in all clap-accepted
  spellings (space-separated, `--flag=value`, glued short `-sVALUE`, and
  short-with-equals `-s=VALUE`), and enforce a version-stamped subcommand
  fixture so a Codex upstream bump cannot silently introduce an
  unclassified subcommand.
- deny the new Claude prompt-override and plugin surfaces that ship with
  the 2.1.207 pin: `--append-subagent-system-prompt`, the file-based
  `--system-prompt-file`/`--append-system-prompt-file` variants,
  `--plugin-url` session plugin fetches, `--agents` inline agent
  definitions, and the kebab-case `--allowed-tools` alias of the denied
  `--allowedTools` pre-approval flag are all blocked in managed sessions,
  each proven by a container-smoke denial assertion against the pinned
  binary; the Copilot 1.0.70 session-local `--sandbox`/`--no-sandbox`
  toggles are likewise denied so sandbox posture can only come from host
  policy.

## v0.11.2 - 2026-06-15

Supersedes v0.11.1, which was tagged but never published: its release-preflight
mutation gate failed because the mutation-test harness anchors still pointed at
pre-split source locations. This patch repoints them and carries the full
v0.11.0/v0.11.1 content below.

### Fixed

- repoint the `internal/mutation` harness source anchors to the current
  injection/metadatautil layout: `validateAllowedKeys`, `targetIsReserved`,
  and the secret-permission check moved into `render_credentials.go`,
  `render_documents_copies.go`, and `render_validation.go` during the injection
  package split, and the operator-contract evidence check was hoisted — so the
  release-preflight mutation gate matches the shipped source again.

## v0.11.1 - 2026-06-15

Supersedes v0.11.0, which was tagged but never published: its release-preflight
aborted on the pin-freshness gate because the latest reviewed track had moved on.
This patch refreshes those pins and re-cuts the release; it carries the full
v0.11.0 content below plus the refresh.

### Changed

- bump Claude Code to `2.1.177` (from the v0.11.0 `2.1.175` pin) and refresh the
  rust runtime toolchain image to the current reviewed `rust:1.96.0-slim-trixie`
  digest, so the release matches the latest reviewed upstream track.

## v0.11.0 - 2026-06-15

### Added

- upgrade the Codex CLI to `0.139.0`, switch to the musl static artifact, and
  migrate managed Codex configuration to the profile-v2 layered model (a base
  `config.toml` plus per-profile `strict`/`development`/`build`/`breakglass`
  `<name>.config.toml` files applied with `--profile`), with the managed GUI
  app-server sandbox mode injected by the provider wrapper.
- bump Claude Code to `2.1.175` and Gemini CLI to `0.46.0`.
- migrate the runtime and validator base images to Node 24 LTS.
- add a fail-closed Copilot adapter scaffold and distro-scoped host
  support-matrix fields.
- build the native arm64 release image on a native runner and split the
  release preflight into parallel amd64-reproducibility and container-smoke
  jobs.

### Changed

- thin the public shell entrypoints and internal surfaces through a large set
  of behavior-preserving refactors across the Codex provider wrapper, the
  provider-policy argument validators, and the `metadatautil`, `authpolicy`,
  `authresolve`, `injection`, `sessionctl`, `publishpr`, host `launcher`, and
  `transcript` packages.

### Fixed

- close the glued `-c` Codex hook-bypass gap and align the nested-CLI rules.
- fail the release gate closed on unregistered or stale required `main` checks.
- enforce BuildKit/buildx pin parity across `docs.yml` and the validator-image
  fallback.
- harden host and runtime boundary checks, including physical remote-VM
  symlink resolution and `0600` rewritten-manifest permissions.

### Documentation

- document the exec guard's process-linkage model and noexec hardening, record
  the reviewed auth-input-scoped Gemini posture (Code Assist Standard/Enterprise
  licenses and paid API keys; upstream retires only the personal-account OAuth
  login), make the quickstart verify release assets, and correct CI trigger
  wording.

## v0.10.7 - 2026-05-29

### Added

- add a repository readiness gate for maintainer-facing workflow hardening.

### Changed

- remove dead bash and Go helpers and dedup runtime wrappers, execveat loader
  classification, registry CA blocks, and `publishpr`/`hostutil`/`providerid`
  helpers across many internal surfaces.
- extract the shared `PolicySource` type into `internal/injectionpolicy`.

### Fixed

- harden runtime image fetch retries and build recovery, keep GitHub API auth
  host-bound, preserve refresh publication validation, keep Debian refreshes
  bootstrap-buildable, resolve Colima egress hosts inside the VM, fail closed
  on snapshot TLS bootstrap errors, allow Docker CloudFront blobs in bootstrap
  policy, and fetch actionlint checksums through the asset API.

## v0.10.6 - 2026-05-18

### Added

- record Phase 10 through Phase 12 execution with a managed-workstation
  contract, enterprise evidence baseline, host-expansion readiness gate, and
  requirements traceability without adding new support claims.
- add explicit forbidden-host-path policy data, control-plane lockstep
  validation, release publication gates, pinned-input checks, and fuzz coverage
  for parser and injection security boundaries.
- add internal Go packages for session control, auth/policy commands,
  injection preparation, publication helpers, host launch state, workflow
  validation, and release metadata so public shell entrypoints stay thinner.

### Changed

- add a repo-local quality loop for roadmap and contract work so changes keep
  code, docs, validation, and support claims tight before review completion.
- refresh release-time upstream pins for Gemini CLI `0.42.0`, Buildx
  `v0.34.0`, zizmor `1.25.2`, zizmor-action `v0.5.6`, the
  `20260518T000000Z` Debian snapshot, and current reviewed runtime and
  validator base-image digests.
- collapse internal helper binaries behind fewer reviewed host utilities,
  including the `workcell-citools` metadata/workflow validation surface and
  renamed tree-compare tooling.
- tighten roadmap, rollout, release, provenance, and workflow documentation
  around the current single-maintainer release model and host-support boundary.

### Fixed

- preserve host-side publication signing environment, signed-range checks, and
  release preflight behavior across the repo-owned `publish-pr` path.
- reject colliding credential tables, intermediate-symlink traversal, malformed
  policy TOML, and other reviewed host/runtime boundary regressions with
  focused tests.
- keep session and launcher helper exit contracts stable after the Go helper
  migrations, including Bash 3-compatible invariant parsing and Colima helper
  trailer recovery.
- keep Docker Desktop `compat` launch validation target-aware so the lower
  assurance path requires seccomp without inheriting the strict Colima
  AppArmor/SELinux daemon check.
- harden hosted workflow validation, provider-bump status checks, release
  attestation handling, and CI timeouts so release and review lanes fail closed.

## v0.10.5 - 2026-04-25

### Fixed

- allow protected `v*` release tags to enter the dedicated
  `hosted-controls-audit` environment so release preflight can run
  hosted-controls verification without bypassing the environment secret gate.

## v0.10.4 - 2026-04-25

### Added

- add the canonical remote-VM contract harness and planning docs for target
  backend expansion
- add Docker Desktop compatibility-target support with live certification
  evidence and enforce end-to-end certification before signing future
  support-claim commits
- add preview AWS EC2 SSM and GCP IAP remote-VM target backends, including
  support-matrix coverage, certification-only live smoke lanes, and operator
  setup guidance
- add the preview-only `remote_vm/gcp-vm/compat` backend with deterministic
  IAP broker-plan diagnostics, shared remote-VM conformance reuse, canonical
  support-matrix coverage, rollout docs, and a certification-only live smoke
  lane
- add local and hosted PR-parity gates, workflow lane manifests, lane-planning
  tooling, and publication wrappers so review branches exercise the same
  evidence expected by GitHub CI

### Changed

- refresh release-time upstream pins for Codex CLI `0.125.0`, Syft `v1.43.0`,
  the `20260425T000000Z` Debian snapshot, and current reviewed runtime and
  validator base-image digests
- rewrite the adoption roadmap around enterprise and open-source platform
  phases, prioritizing managed workstation discovery before the Azure raw-VM
  lane and moving cross-platform host support earlier in the plan
- clarify repo-local peer-review, PR lifecycle, release, and commit skills so
  review loops continue through fixes, validation, and re-review until no
  actionable findings remain
- replace direct upstream-refresh PR publication with candidate-only hosted
  output and a repo-local recreation path guarded by hosted-controls parity
- record the Phase 9 later-expansion decision to fund managed workstation
  contract and discovery next, while deferring `azure-vm` to the following raw
  `remote_vm` provider lane

### Fixed

- align release-facing docs, operator-contract evidence, and the pre-commit
  hook so local contract checks no longer diverge from `validate-repo`
- fix the repo-local PR publication wrapper on macOS Bash when no passthrough
  arguments are needed, preserving the parity-enforced release publication path
- allow the host-side publication helper to publish an existing clean signed
  branch so the release runbook's commit-before-publication flow works as
  documented
- bound Workcell cleanup and garbage-collection behavior so local validation,
  certification, and failed test runs remove owned residue instead of leaving
  stale temp roots, runtime cache, or build cache state
- canonicalize GCP dry-run host-tool detection and restore isolated Docker
  Desktop smoke workspaces used by certification validation
- remediate the reviewed security finding set across host/runtime boundaries
  and preserve one-off proof-backed closure evidence in the release scope

## v0.10.3 - 2026-04-17

### Changed

- add an explicit reviewed Claude provider-bump exception path so a known-good
  stable upstream fix can bypass the normal cool-off window without fighting
  release preflight
- bump the pinned Claude CLI from `2.1.104` to `2.1.108` because `2.1.108`
  fixes the defect that kept the repo on the earlier holdback
- default the release runbook to maintainer review-gated checkpoints before
  publish, merge, tag, release-environment approval, and final closeout while
  keeping the single-maintainer provenance path explicit

### Fixed

- stop scrubbed host-side Go helper launches from reusing a stale partial
  module cache under `/tmp`, which could make `workcell --agent claude` fail
  before launch with `no required module provides package golang.org/x/sys/unix`
- keep reviewed Claude `approved_version` exceptions from forcing a future
  downgrade once the pinned runtime has already moved past the exception
- add real macOS integration coverage that launches Workcell-managed Codex,
  Claude, and Gemini version probes and exercises the host detached-session
  control plane against live and terminal workloads, including
  `list|show|logs|timeline|export|attach|send|stop|delete`, so launcher and
  control-plane regressions fail earlier in release validation

## v0.10.2 - 2026-04-17

### Fixed

- publish GitHub release assets through a draft-first release flow so
  repository-level immutable releases can still receive the full artifact,
  signature, SBOM, and attestation set before the final release record is
  published

## v0.10.1 - 2026-04-17

### Changed

- enabled GitHub immutable releases at the repository level so `v0.10.1`
  publishes under that hosted control and becomes the current immutable release
- clarified the single-maintainer release runbook with literal public comment
  templates for release-PR provenance and release-environment self-review, plus
  the documented recovery path when an earlier published release was mutable

## v0.10.0 - 2026-04-17

### Added

- expanded host-side session control and observability on the shipped session
  plane, including detached `session start|attach|send|stop`, richer
  `session list` status/control rendering, and terminal-session cleanup through
  `session delete`
- explicit local-first rollout and provider-auth maturity docs for the current
  Apple Silicon macOS support boundary and single-maintainer release model

### Changed

- restore `workspace-write` as the managed Codex sandbox while keeping
  `danger-full-access` reserved for breakglass-style paths
- tighten the provider-bump policy so reviewed holdbacks can cap Claude to a
  known-good stable version while other upstream pins continue to refresh

### Fixed

- prevent terminal resize from aborting transcript-capture launches and from
  crashing attached interactive sessions through Docker's embedded `tini`
  forwarding path
- harden host and runtime boundaries against the reviewed security finding set,
  including control-plane manifest override, provider-directory overwrite,
  validation-snapshot and build-manifest symlink escapes, shared GitHub
  credential scoping, trusted-Docker home spoofing, and alignment of the
  tracked hosted-controls policy with the live repository ruleset
- pin Claude CLI to `2.1.104` while the known defect in `2.1.105+` remains out
  of policy

## v0.9.3 - 2026-04-14

### Changed

- release: refresh the reviewed upstream provider pins to Claude CLI `2.1.107`
  and Gemini CLI `0.37.2` so tagged release preflight matches the latest
  reviewed track after the `v0.9.2` release attempt
- release: advance the pinned Debian snapshot to `20260415T000000Z` across the
  runtime and validator images so release-time package resolution stays aligned
  with the current reviewed archive snapshot

## v0.9.2 - 2026-04-14

### Fixed

- scripts: stop `scripts/workcell` from executing repo-local cached `hostutil`
  and `runtimeutil` binaries so workspace content cannot replace trusted host
  helpers during host-side publication and inspection flows
- scripts: harden host-side session git inspection against repository-defined
  filters, worktree config, and include redirection so git status and diff
  reads cannot trigger workspace-controlled command execution
- ci: restore the required `Reproducible build` status context on pull requests
  and `main` merges after the v0.9.1 workflow simplification

## v0.9.1 - 2026-04-14

### Changed

- container: decouple adapter and script COPY layers from the Rust build step so
  non-Rust changes no longer invalidate the 90–180 s cargo compile cache
- container: copy provider npm artifacts directly between build stages instead of
  creating and decompressing a tar archive on every container start
- container: fix apt retry loop so `apt-get` cache is only cleared on failure,
  not before every attempt; remove the post-success `npm cache clean` that
  discarded reusable BuildKit layer cache
- container: scope the `find /` SOURCE\_DATE\_EPOCH normalisation pass to
  directories written during the build instead of walking the entire image
  filesystem
- container: add `.dockerignore` to exclude `.git`, logs, and node\_modules from
  the build context
- mutation tests: run all Go and Rust mutation cases in parallel, cutting
  total mutation test wall time proportionally to available CPU cores
- unit tests: add `t.Parallel()` to all top-level test functions in
  `authpolicy`, `hostutil`, `authresolve`, and `metadatautil` packages; fix
  `canonicalizeForTest` helper to use goroutine-safe `t.Setenv` instead of
  `os.Setenv`
- scenario tests: pre-build `workcell-hostutil` before running scenario tests so
  `scripts/workcell` skips repeated `go run` overhead; run all secretless
  scenarios in parallel
- ci: enable GHA layer cache for the validator image build in `ci.yml` and
  `docs.yml` via `docker buildx build --cache-from/--cache-to type=gha`
- ci: remove the no-op `reproducible-build` aggregator job from `ci.yml`
- scripts: extract common sanitized-entrypoint preamble into
  `scripts/lib/trusted-entrypoint.sh` and update the three
  `verify-upstream-*-release.sh` scripts to source it
- runtime: consolidate duplicate `emit_session_assurance_notice()` into
  `runtime/container/assurance.sh`; remove from `entrypoint.sh`,
  `provider-wrapper.sh`, and `development-wrapper.sh`

## v0.9.0 - 2026-04-14

### Added

- host-side `workcell policy show|validate|diff` commands and `workcell why`
  so operators can inspect merged credential policy decisions without launching
  a session
- `workcell session diff` with recorded git launch metadata for reviewable
  session output against the session start point
- interactive launch spinner support with text heartbeat fallback plus a
  user-facing `--no-spinner` override

### Changed

- expanded the roadmap and delivery planning docs around `Implement first` and
  `Implement next` priorities for supervisor, policy, auth, and observability
- surfaced richer host-side auth readiness and selection reporting in
  `workcell auth status` and launch-time `--auth-status`
- synced the man page, policy docs, and scenario coverage with the current
  session, policy, and launch UX surfaces

### Fixed

- aligned `workcell why` with launch and status credential scoping so
  out-of-scope credentials are never reported as selected
- failed closed on `workcell session diff` when the source session launched
  from a dirty git workspace
- replaced session-record rewrites with atomic write-and-rename handling

## v0.8.1 - 2026-04-13

### Changed

- normalized Go package documentation, usage text, and validator error strings
  for current stable Go tooling
- removed dead helper paths from auth, injection, policy, and metadata code so
  static analysis stays actionable

### Fixed

- kept host-only interactive TTY session-list flows from emitting terminal reset
  escapes before the terminal state is actually dirtied
- added a TTY regression check for `workcell session list` and aligned scenario
  and auth-resolution tests with the normalized error surface

## v0.8.0 - 2026-04-13

### Added

- a named unprivileged `workcell` default user for the runtime, validator, and
  remote-validator images
- invariant coverage that keeps repo-mounted validator callers on explicit
  caller UID/GID mappings with isolated writable home, cache, and tmp roots

### Changed

- completed the unprivileged-user rollout across CI, release preflight,
  docs-only validation, local pre-merge, local `build-and-test.sh --docker`
  validation, reproducibility, and release-bundle verification paths
- made remote heavy validation explicitly run the helper container as the
  remote login UID/GID, with a mapped Docker socket group and a read-only
  mounted host-home snapshot for trusted Docker client state
- clarified the roadmap around explicit non-macOS deployment planning without
  claiming host-platform parity

### Fixed

- closed secret-file TOCTOU validation races by opening reviewed files before
  stat-based ownership and mode checks
- failed closed on persisted runtime assurance writes and replaced predictable
  temp-file patterns with `mktemp` plus atomic writes
- kept repo-mounted validator lanes nonroot for passwd-less caller UIDs by
  synthesizing an isolated writable home instead of falling back to `/`
- removed repeated protected-runtime signature stats from the exec guard fast
  path with cached lookup state

## v0.7.2 - 2026-04-11

### Changed

- hardened runtime validation and audit handling in the managed path and its
  release-facing checks

## v0.7.1 - 2026-04-10

### Added

- review-gated hosted-control policy for the public release environment
- fuzz coverage for the validation toolchain and pinned markdownlint installs

### Changed

- kept validator markdownlint available at runtime for repo validation
- made host-side session validation failures deterministic

### Fixed

- hardened the `development` wrapper and validation gates against trust-widening
  execution paths

## v0.7.0 - 2026-04-09

### Added

- project governance, maintainer, conduct, support, roadmap, and changelog docs
- a contributor bootstrap script
- Homebrew formula generation for versioned release assets
- continuous macOS install and uninstall verification on GitHub-hosted
  `macos-26` and `macos-15` Apple Silicon runners
- an automated upstream refresh workflow for provider pins, Linux base images,
  toolchains, and release-build inputs
- direct signing and attestation coverage for release formulas, manifests,
  checksums, SBOMs, and image digest metadata

### Changed

- standardized onboarding around `workcell auth init|set|status`
- simplified the README and getting-started flow around user outcomes and first-run success
- normalized CLI examples around the flag-based public form
- limited supported macOS hosts to Apple Silicon and documented the tested host
  matrix explicitly
- made the manual installer dependency-aware with an opt-out flag that skips
  package installs and reports missing requirements at the end
- replaced Ruby-based Colima profile validation with a repo-owned Go helper
- wired CI and release workflows to verify bundle and Homebrew install and
  uninstall paths before publication
- refreshed provider pins and release toolchain inputs to the current upstream
  stable set for this release

### Fixed

- removed stale Python bootstrap and parity paths that no longer backed any
  supported runtime or validation flow
- eliminated the runtime build dependency on live `rustup-init` downloads by
  copying a pinned Rust toolchain image into the container build

<!-- markdownlint-enable MD024 -->
