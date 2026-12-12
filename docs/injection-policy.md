# Injection Policy

Workcell does not pass host homes, sockets, or complete provider state to the
safe path. Use an operator-owned injection policy for each approved input.

Workcell can inject documents, credentials, SSH material, files, and endpoint
entries. Credentials, copies, and SSH material can use provider and mode
selectors.

## Security boundary

Workcell validates each secret source on the host. Workcell stages the source
in launcher-owned state.

Workcell mounts the staged source read-only. A crash can leave staged plaintext
until cleanup.

Workcell rejects destination names that collide after NFC normalization and Unicode case folding.
Workcell writes no content at a destination path it rejects for invalid UTF-8 data.

Store each credential source outside the mounted workspace. Workcell rejects a
credential source or an SSH `config`, `known_hosts`, or identity source inside
the workspace.

Workcell does not pass host keychains into the runtime. A successful resolver
runs on the host and writes a regular staged file.

## Policy commands

Use these commands for the entrypoint policy file:

- `workcell auth init`
- `workcell auth set`
- `workcell auth unset`
- `workcell auth status`

Use these commands for the merged policy:

- `workcell policy show`
- `workcell policy validate`
- `workcell policy diff`

Use `workcell why` to explain one credential decision. The command does not
start a runtime.

```sh
workcell why --credential CREDENTIAL --agent PROVIDER --mode MODE
```

If an included fragment declares a value, change that fragment. The auth
commands change only the entrypoint file.

## Schema reference

The tables in this section list the keys that the parsers accept. A Go test
compares each marked table with the corresponding parser key set.

### Root keys

<!-- schema:root:begin -->
| Key | Type | Required | Applies to | Default | Meaning |
|---|---|---|---|---|---|
| `version` | Integer | No | All providers | `1` | Schema version. Workcell accepts only `1`. |
| `includes` | Path array | No | All providers | None | Operator-owned policy fragments. Paths stay in the entrypoint tree. |
| `documents` | Table | No | Providers with document support | None | Instruction document sources. |
| `credentials` | Table | No | Credential owner | None | Provider and shared GitHub credential sources. |
| `ssh` | Table | No | All providers | None | SSH configuration, hosts, and identities. |
| `copies` | Table array | No | All providers | None | Files or directories for non-reserved targets. |
| `network` | Table | No | All providers | None | Endpoint additions and removals. Colima enforces the result only with `NETWORK_POLICY=allowlist`. |
<!-- schema:root:end -->

An include path is relative to the file that contains it. Workcell rejects cycles,
repeated files, and paths outside the entrypoint tree.

### Document keys

<!-- schema:documents:begin -->
| Key | Type | Required | Applies to | Default | Meaning |
|---|---|---|---|---|---|
| `common` | Path | No | Providers with document support | None | Provider-neutral instructions. |
| `codex` | Path | No | Codex | None | Codex instructions. |
| `claude` | Path | No | Claude | None | Claude instructions. |
| `gemini` | Path | No | Gemini | None | Gemini instructions. |
<!-- schema:documents:end -->

Copilot has no document key. Its managed path disables custom instructions.

### Credential keys

<!-- schema:credentials:begin -->
| Key | Type | Required | Applies to | Default | Meaning |
|---|---|---|---|---|---|
| `claude_auth` | Path or table | No | Claude | None | Auth mirrors in `~/.claude/`, `~/.claude.json`, and `~/.config/claude-code/`. |
| `claude_api_key` | Path or table | No | Claude | None | Helper-backed Claude API key. |
| `claude_mcp` | Path or table | No | Claude | None | MCP configuration at `~/.mcp.json`. The file must be a JSON object with an `mcpServers` object. Workcell passes it to Claude with `--mcp-config` and `--strict-mcp-config`. This is not an auth mode. |
| `codex_auth` | Path or table | No | Codex | None | Codex auth at `~/.codex/auth.json`. |
| `copilot_github_token` | Path or table | No | Copilot | None | Export as `COPILOT_GITHUB_TOKEN` only to the managed child. |
| `gemini_env` | Path or table | No | Gemini | None | Validated Gemini authentication at `~/.gemini/.env`. See [Gemini environment file](#gemini-environment-file). |
| `gemini_oauth` | Path or table | No | Gemini | None | OAuth state at `~/.gemini/oauth_creds.json`. |
| `gemini_projects` | Path or table | No | Gemini | None | Project registry at `~/.gemini/projects.json`. This is supplemental input. |
| `gcloud_adc` | Path or table | No | Gemini | None | ADC at `~/.config/gcloud/application_default_credentials.json`. This is supplemental input. |
| `github_hosts` | Table | No | Claude, Codex, Gemini | None | Shared auth at `~/.config/gh/hosts.yml`. Set a provider list. |
| `github_config` | Table | No | Claude, Codex, Gemini | None | Shared config at `~/.config/gh/config.yml`. Set a provider list. |
<!-- schema:credentials:end -->

Each value can be a direct path or an entry table. The shared GitHub keys must
use a table with `providers`.

Copilot does not receive shared GitHub CLI state.

### Gemini environment file

Use `KEY=value` assignments in `gemini_env`. Workcell accepts these modes:

| Mode | Required keys |
|---|---|
| Gemini API key | `GEMINI_API_KEY` |
| Google Code Assist | `GOOGLE_GENAI_USE_GCA=true` |
| Vertex API key | `GOOGLE_GENAI_USE_VERTEXAI=true` and `GOOGLE_API_KEY` |
| Vertex project | `GOOGLE_GENAI_USE_VERTEXAI=true`, a project key, and a location key |

A project key is `GOOGLE_CLOUD_PROJECT` or `GOOGLE_CLOUD_PROJECT_ID`. A location
key is `GOOGLE_CLOUD_LOCATION`, `GOOGLE_CLOUD_REGION`, `CLOUD_ML_REGION`,
`VERTEX_LOCATION`, or `VERTEX_AI_LOCATION`.

Only listed keys are valid. Values other than authentication selectors must not
be empty. `GOOGLE_GENAI_USE_GCA` and `GOOGLE_GENAI_USE_VERTEXAI` accept only
trimmed, case-insensitive `true` or `false` values. Do not set both selectors
to `true`. Set `GOOGLE_API_KEY`
only with `GOOGLE_GENAI_USE_VERTEXAI=true`. Set a project key when you set a
location key.

### Resolver entry keys

The resolver reads these keys before it renders the policy:

<!-- schema:credentials-entry-resolver:begin -->
| Key | Type | Required | Applies to | Default | Meaning |
|---|---|---|---|---|---|
| `source` | Path | One of `source` or `resolver` | All credential keys | None | Direct host source outside the workspace. |
| `resolver` | String | One of `source` or `resolver` | Supported resolver keys | None | Built-in host resolver. It cannot occur with `source`. |
| `materialization` | `ephemeral` or `persistent` | No | Resolver entries | `ephemeral` | Resolved-file lifetime. Auth resolvers require `ephemeral`. |
| `providers` | Provider array | No | All credential keys | In-scope providers | Provider selector. Shared GitHub keys require it. |
| `modes` | Mode array | No | All credential keys | All modes | Mode selector. |
<!-- schema:credentials-entry-resolver:end -->

The supported resolvers are:

- `codex-home-auth-file` for `codex_auth`
- `claude-macos-keychain` for `claude_auth`
- `keychain-broker` for `claude_api_key`, `gemini_env` and `codex_auth`

The Claude resolver records the intended source. It stops the launch because
Workcell does not provide a supported export path.

The `keychain-broker` resolver is for egress proxy sessions, the default for
strict Colima. The agent gets
only a `wcph-<32 hex>` placeholder at the usual credential path. For
`gemini_env`, the staged file holds only `GEMINI_API_KEY=<placeholder>`. For
`codex_auth`, it holds only `{"OPENAI_API_KEY":"<placeholder>"}`, the
`auth.json` of Codex API-key mode. The host credential broker reads the real
key from a fixed item in the macOS login Keychain:

- `workcell-claude-api-key` for `claude_api_key`
- `workcell-gemini-api-key` for `gemini_env`
- `workcell-codex-api-key` for `codex_auth`

The egress proxy puts the key into the request in place of the placeholder.
The Codex key goes only into the `Authorization` header to `api.openai.com`.

A launch without a placeholder stops
(`internal/authresolve/resolve_provider_credentials.go`). When a session
brokers credentials, a `claude_api_key` or a Gemini API key from `source`
stops the render (`internal/injection/render_credentials.go`). A `codex_auth`
file that sets `OPENAI_API_KEY` also stops it, from `source` or from
`codex-home-auth-file`. The message names both ways out: the Keychain item, or
a launch with `--egress-proxy=off`. Gemini OAuth, Vertex settings and Codex
ChatGPT OAuth stay direct. In such a session, a Codex `auth.json` that repeats
a key also stops the render, because the decoder reads only the last copy.

`--auth-status`, `--doctor` and `--inspect` launch nothing. They stage the
policy without the broker, so a key from `source` does not stop them.

A session that brokers a key lists the session CA as `egress_ca_cert` in the
manifest. It also lists the CA bundle as `egress_ca_bundle`: the system roots
of the image, then the session CA.

The provider wrapper clears the provider
environment, including `CODEX_CA_CERTIFICATE`. Then it sets
`NODE_EXTRA_CA_CERTS` to the CA and `CODEX_CA_CERTIFICATE` to the CA bundle.
Claude and Gemini read `NODE_EXTRA_CA_CERTS`, which adds to the system roots.
Codex reads `CODEX_CA_CERTIFICATE`. The bundle holds the roots and the CA, so
it works whether Codex adds the file or replaces its roots. A listed file that
is absent or a symbolic link stops the provider
(`runtime/container/home-control-plane.sh`).

The wrapper never sets
`SSL_CERT_FILE`, because the exec guard refuses a provider start with it
(`runtime/container/rust/src/lib.rs`). `TestHomeControlPlaneExportsEgressCACert`
in `internal/testkit/security_boundary_test.go` enforces it.

The wrapper reads
the CA files only from the read-only bundle mount,
`/opt/workcell/host-injections/manifest.json`. A manifest that the agent names
elsewhere in `WORKCELL_INJECTION_MANIFEST` stops the provider, so the agent
cannot add a trust root.

The `publish-egress-ca` host helper writes both files. It treats the CA from
the sidecar as untrusted input (`internal/injection/egress_ca.go`). It accepts
exactly one unexpired CA certificate with path length 0. The certificate must
carry critical name constraints that permit only the hosts of the brokered
keys. It must also exclude every IPv4 and IPv6 address.

The launcher reads
the system roots from the read-only sidecar, which runs the verified image.
The helper accepts only PEM certificates there and writes the CA bundle. The
`credential-broker-plan` helper derives the proxy rules and the Keychain sources from the broker grants table (`internal/credbroker/server.go`).

The launcher starts the broker before the sidecar. The
first read of a Keychain item can show a macOS prompt. Choose "Always Allow"
once, or create the item with `-T /usr/bin/security` to avoid it:

```sh
security add-generic-password -U -s workcell-claude-api-key -a "$USER" -T /usr/bin/security -w
```

`-w` comes last, with no value, so `security` asks for the key on the
terminal and the key stays out of the shell history. An option after `-w`
would become the stored value. `-U` replaces an existing item, so the same
command also rotates the key. The session CA lives at most 24 hours. A session that runs
longer loses TLS to the brokered host. Start a new session to recover.

The launch summary, the session record and the `launch` audit record report
`credential_mode=brokered` for such a session. Every other session reports
`credential_mode=direct`, which includes OAuth flows and Copilot tokens.
[Credential broker residual risk](security/credential-broker-residual-risk.md)
lists what the broker does not cover.

### Rendered credential entry keys

The resolver removes `resolver` and `materialization`. It writes a staged
`source` for the renderer.

<!-- schema:credentials-entry:begin -->
| Key | Type | Required | Applies to | Default | Meaning |
|---|---|---|---|---|---|
| `source` | Path | Yes | All credential keys | None | Staged or direct host source outside the workspace. |
| `providers` | Provider array | No | All credential keys | In-scope providers | Provider selector. Shared GitHub keys require it. |
| `modes` | Mode array | No | All credential keys | All modes | Mode selector. |
<!-- schema:credentials-entry:end -->

### SSH keys

<!-- schema:ssh:begin -->
| Key | Type | Required | Applies to | Default | Meaning |
|---|---|---|---|---|---|
| `enabled` | Boolean | No | All providers | Inferred | Explicit SSH injection switch. |
| `config` | Path | No | All providers | None | SSH configuration file outside the workspace. |
| `known_hosts` | Path | No | All providers | None | Known-hosts file outside the workspace. |
| `identities` | Path array | No | All providers | None | Private-key identity files outside the workspace. |
| `providers` | Provider array | No | All providers | All providers | Provider selector. |
| `modes` | Mode array | No | All providers | All modes | Mode selector. |
| `allow_unsafe_config` | Boolean | No | All providers | `false` | Accept an SSH configuration with unsafe directives. |
<!-- schema:ssh:end -->

Workcell rejects group-writable or world-writable `known_hosts` files. It
requires owner-owned and owner-only SSH configuration and identity files.
Identity basenames must be unique. They must not be `config` or `known_hosts`.

`allow_unsafe_config` lowers assurance. It does not forward `SSH_AUTH_SOCK`.
It skips the SSH directive safety check. It permits `Include` to load
other configuration. It permits `LocalCommand`, `PermitLocalCommand`, and
`ProxyCommand` to run commands. It permits `PKCS11Provider` and
`SecurityKeyProvider` to load provider libraries.

The safety check reads directives as `ssh` reads them. It checks the
`Keyword value`, `Keyword=value`, and quoted-keyword forms. It also checks the
`Match !exec` and `Match exec=` forms.

The session status reports lower-assurance unsafe SSH configuration.

### Copy keys

<!-- schema:copies:begin -->
| Key | Type | Required | Applies to | Default | Meaning |
|---|---|---|---|---|---|
| `source` | Path | Yes | All providers | None | Host file or directory. |
| `target` | Container path | Yes | All providers | None | Destination below `/state/agent-home` or `/state/injected`. |
| `classification` | `public` or `secret` | Yes | All providers | None | Security controls and file mode. |
| `providers` | Provider array | No | All providers | All providers | Provider selector. |
| `modes` | Mode array | No | All providers | All modes | Mode selector. |
<!-- schema:copies:end -->

Workcell rejects writes to reserved control-plane targets. It checks secret
sources for owner-only access and stages them as read-only.

### Network keys

<!-- schema:network:begin -->
| Key | Type | Required | Applies to | Default | Meaning |
|---|---|---|---|---|---|
| `allow_endpoints` | `host:port` or `[ipv6]:port` array | No | All providers | None | Add exact endpoint entries. Colima enforces the result only with `NETWORK_POLICY=allowlist`. |
| `deny_endpoints` | `host:port` or `[ipv6]:port` array | No | All providers | None | Remove exact entries after all additions. |
<!-- schema:network:end -->

Each port must be 1 through 65535.
A host name can contain ASCII letters, digits, periods, and hyphens. It must not
start with a period or contain two periods.

A numeric dotted value must be a valid IPv4 address. A bracketed value must be
a valid IPv6 address.

Provider selectors accept `claude`, `codex`, `copilot`, and `gemini`.

Mode selectors accept `strict`, `development`, `build`, and `breakglass`.

## Credential use

Direct staged files are the primary supported credential path. See the
[provider bootstrap matrix](provider-bootstrap-matrix.md) for maturity and live
evidence.

Workcell supports `copilot_github_token` through the staged credential path.
For Copilot, Workcell does not use host GitHub CLI or Copilot state.

The managed Copilot wrapper removes the staged token from direct mounts. It
uses a temporary host mount and a transient runtime file. The wrapper deletes
the runtime file before it starts the managed child.

The wrapper exports `COPILOT_GITHUB_TOKEN` only to that child. The Workcell
entrypoint stays as PID 1 and scrubs its environment.

See the [GitHub Copilot CLI delivery record](copilot-linux-local-compat-plan.md)
for the complete token-transfer controls.

Workcell does not support Google Antigravity CLI. Do not put Antigravity keys
in an operator policy.

## Network rules

The launcher builds `ALLOW_ENDPOINTS` from these sources:

- `provider_endpoints`.
- `provider_auth_recovery_extra_endpoints` for a Gemini CLI launch with TTY
  input and output, no selected auth, and no agent or provider arguments.
  Dry-run, prepare-only, and arbitrary-command modes do not add these endpoints.
- `target_broker_endpoints`.
- `credential_extra_endpoints`.
- Google account authentication endpoints from a selected `gemini_env` mode.
- Global and location-specific Vertex endpoints from a selected `gemini_env`
  mode.
- Versioned profile `EXTRA_ENDPOINTS`.
- `[network].allow_endpoints`.
- `snapshot-cloudflare.debian.org:443` and `snapshot.debian.org:443` for a
  non-remote ephemeral launch.

It removes every `[network].deny_endpoints` entry from the session list and the
list for bootstrap build containers.

On `colima` with `NETWORK_POLICY=allowlist`, Workcell enforces the result with
IPv4 and IPv6 `DOCKER-USER` rules. The rules allow resolved IP addresses and
ports. They do not filter TLS host names.

The enforcement scope is one Colima profile. It is not one session. The last
launch replaces the rules for all active containers in that profile.

On a Colima allowlist profile, a runtime-image rebuild temporarily applies the
broader bootstrap endpoints to all active profile containers. Workcell restores
`ALLOW_ENDPOINTS` after the build.

Do not rebuild the profile while another profile container is active.

Workcell does not isolate the profile-wide egress rules for concurrent sessions
that use different complete endpoint sets. A `breakglass` launch clears the
Workcell allowlist for the profile. That clear state remains until a later
allowlist launch applies new rules.

Do not run sessions with different complete endpoint sets at the same time in
one profile.

`allow_endpoints` broadens the allowed set. `deny_endpoints` removes exact
entries after all additions. Policy cannot change `NETWORK_POLICY` or disable
enforcement directly.

A denied host can share an IP address with an allowed host. In that case, the
denied host stays reachable at the IP layer.

Host-side rebuild downloads do not use the Colima firewall.

In an egress proxy session, the agent container joins only an internal
network with no resolver. The proxy is the default for strict Colima, and
`--egress-proxy=off` turns it off. A sidecar proxy is its only route out, and it admits a TLS
connection only when the SNI is on the session allowlist. The proxy routes by
name, so an IP literal endpoint stops the launch.

Other targets do not receive this allowlist. Their launch summary reports
`egress_enforcement=none`.

| Target state | `egress_enforcement` | Workcell enforcement |
|---|---|---|
| Colima strict (the default) | `proxy` | Per-session SNI proxy sidecar, plus the profile-wide rules |
| Colima with allowlist (strict with `--egress-proxy=off`, or another mode) | `allowlist` | Profile-wide IPv4 and IPv6 rules |
| Colima with unrestricted network | `none` | None |
| Docker Desktop | `none` | None |
| `aws-ec2-ssm` preview | `none` | None |
| `gcp-vm` preview | `none` | None |
| `apple-container` preview | `none` | None |
| `docker-engine` preview | `none` | None |

The remote targets are launch-blocked. Their preview plans rely on provider
firewall controls if live launch support ships later. The `apple-container` and
`docker-engine` previews are launch-blocked too. Their plans report
`egress_enforcement=none`.

## Instruction precedence

Adapters with native document support use this order:

1. Adapter baseline document.
2. Repository `AGENTS.md`.
3. Repository provider overlay, such as `CLAUDE.md` or `GEMINI.md`.
4. `documents.common`.
5. Provider-specific policy document.

The Copilot adapter masks `.github/copilot-instructions.md`,
`.github/instructions`, and `.github/copilot`. Its managed wrapper disables
custom instructions.

## Examples

Keep each source outside the workspace. Workcell rejects operator-controlled
symbolic links in source paths, parent paths, and copied directories. It also
rejects a source file, or a file in a copied directory, with more than one hard
link (`internal/injection/stage_direct_mounts.go`). It rejects a second path to
denied host auth state, such as a bind mount
(`internal/host/authstate/authstate.go`). Use owner-only permissions for secret
sources.

### Provider credentials

```toml
version = 1

[credentials]
codex_auth = "/home/example/secrets/codex-auth.json"
claude_auth = "/home/example/secrets/claude-auth.json"
copilot_github_token = "/home/example/secrets/copilot-token.txt"
gemini_env = "/home/example/secrets/gemini.env"
```

Provider-native keys apply only to the provider that owns them.

### Shared GitHub CLI state

```toml
[credentials.github_hosts]
source = "/home/example/secrets/gh-hosts.yml"
providers = ["codex", "claude", "gemini"]

[credentials.github_config]
source = "/home/example/secrets/gh-config.yml"
providers = ["codex", "claude", "gemini"]
```

### Network changes

```toml
[network]
allow_endpoints = ["registry.internal.example:443"]
deny_endpoints = ["chatgpt.com:443"]
```

See [the complete example](examples/injection-policy.toml) for documents,
credentials, and copies.

## Explicit limits

### Selected input trust boundary

These limits apply to the host material that a policy selects.
They apply to `[documents]`, `[credentials]`, `[ssh]`, `[[copies]]`, and direct
mounts.

Workcell accepts at most 16 MiB for one selected file.
Workcell accepts at most 64 MiB and 4,096 entries for one render.
One direct-mount staging pass has the same 64 MiB and 4,096-entry allowance.
The byte and entry counts are the total of all selected inputs in that pass.
A selected directory counts each descendant against the entry allowance.
Workcell rejects the render when a selected input passes an allowance.

Workcell fingerprints each selected input for the manifest.
The fingerprint reads the material again, because the host material can change
after the first check.
That second read has its own 64 MiB and 4,096-entry allowance for the whole
manifest, and the same 16 MiB per-file limit.

Workcell accepts at most 4,096 bytes for a direct-mount source path.
Workcell accepts at most 4,096 bytes for a direct-mount mount path.
Workcell accepts at most 4,096 entries in one direct-mount specification.

### Policy reader trust boundary

The policy reader accepts at most 16 MiB for one policy file.
The reader accepts at most 64 MiB and 4,096 files for one include bundle.
The limits include the entrypoint and each included policy file.
The reader accepts a regular file only.
The current user must own the file.
Group and other users must not have write permission.

The file must have exactly one hard link.
Group and other users can read a policy file.
On Darwin, it accepts only `group:everyone deny delete` with no ACL flags.
On Linux, it rejects unproved ACL types and NFS, CIFS, and SMB descriptor filesystems.
On Linux, it accepts POSIX ACLs on root-owned system ancestors only on ext2, ext3, ext4, XFS, Btrfs, tmpfs, and OverlayFS filesystems.
The directory mode proves that the access ACL gives no non-owner write permission.
A default ACL cannot change access to that existing ancestor.
The reader checks each descendant separately.
The reader rejects POSIX ACLs on policy files, current-user directories, and sticky transit directories.

The reader opens each path component by descriptor.
The descriptor walk rejects symbolic links that reach the reader.
Some entrypoint callers resolve a selected symbolic link before this walk.
It accepts non-writable root-owned ancestors and root-owned sticky transit directories before the user anchor.
It requires current-user ownership below the user anchor.

It rejects group or other write permission below that anchor.
The reader rejects other foreign-owned ancestors and non-sticky writable ancestors.
On Darwin, it canonicalizes `/var`, `/etc`, and `/tmp` below `/private` before the walk.

The reader checks metadata before the first read and after the first and last bounded reads.
It rejects identity, owner, group, mode, link-count, and size changes.
It rejects byte-count and modification changes.
It reads the descriptor again to reject same-length in-place changes.
The parser and SHA-256 source record use the accepted descriptor snapshot.

- The safe path does not accept arbitrary environment variables that contain
  secrets.
- The safe path does not pass a complete host home.
- `[[copies]]` cannot write Workcell control-plane paths.
- Workcell does not forward `SSH_AUTH_SOCK`.
- Workcell reads an injection manifest only from a regular file of 16 MiB or less.
- Workcell writes an injection manifest only to a regular file of 16 MiB or less.
- Workcell reads a direct-mount specification only from a regular file of 1 MiB or less.
- Workcell writes a direct-mount specification only to a regular file of 1 MiB or less.
- Processes in one session do not receive isolation from each other.
- Copilot does not receive host provider homes, keychains, or ambient CLI auth.
- Strict mode does not set provider telemetry or content-capture variables.
- The Colima egress allowlist is profile-wide and uses IP addresses and ports.
