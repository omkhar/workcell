# Gemini Adapter

The Gemini adapter builds a session-local Gemini CLI home from reviewed
baselines and explicit inputs. The Workcell VM and container runtime boundary
is the primary control. The Gemini sandbox is not the Tier 1 boundary.

## Auth methods

- `gemini_env` credential key — API key, Gemini Code Assist (GCA), or Vertex
  configuration seeded to `~/.gemini/.env` (`adapters/gemini/adapter.toml`).
- `gemini_oauth` credential key — cached Gemini OAuth state seeded to
  `~/.gemini/oauth_creds.json`.
- `gemini_projects` credential key — persisted project registry seeded to
  `~/.gemini/projects.json`; a supplemental input, not a standalone auth mode.
- `gcloud_adc` credential key — Vertex application-default credentials seeded to
  `~/.config/gcloud/application_default_credentials.json`; supplemental to
  `gemini_env` Vertex config, not a standalone auth mode.
- Shared GitHub CLI (`github_hosts`, `github_config`) and SSH inputs apply
  (`shared_credentials = true` in `adapters/gemini/adapter.toml`).
- Google OAuth/ADC needs extra egress: `accounts.google.com:443`,
  `oauth2.googleapis.com:443`, `sts.googleapis.com:443`
  (`GeminiGoogleAuthEndpoints` in `internal/adapters/data.go`).

See [../../docs/injection-policy.md](../../docs/injection-policy.md) and the
Gemini retirement caveat in
[../../docs/provider-matrix.md](../../docs/provider-matrix.md).

## Managed control-plane files

Repo baselines under `adapters/gemini/`:

- `.gemini/settings.json`: managed settings seeded to `~/.gemini/settings.json`.
- `GEMINI.md`: managed baseline rendered into `~/.gemini/GEMINI.md`.
- `system-settings.json`: installed root-owned at
  `/etc/gemini-cli/settings.json`, the Gemini system scope. It has precedence
  over user and workspace settings. It turns off hooks, telemetry, and
  auto-update, pins the context file-name list, and sets
  `advanced.ignoreLocalEnv` so Gemini does not load a workspace `.env` file.
  It also turns off "always allow" answers, tool discovery, auto memory and
  Gemini's own sandbox.
- `admin-policy.toml`: installed root-owned at
  `/etc/gemini-cli/policies/workcell.toml`, the Gemini admin policy tier. It
  keeps Gemini's own prompts and plan-mode limits outside yolo mode, whatever
  policy files and settings the agent writes
  (`../../docs/adapter-control-planes.md#gemini-admin-policy`).

Additional in-container session targets: `~/.gemini/.env`,
`~/.gemini/oauth_creds.json`, `~/.gemini/projects.json`,
`~/.gemini/trustedFolders.json`, and the gcloud ADC path
(`reserved_targets` in `adapters/gemini/adapter.toml`).

## Adapter behavior

- Each launch rebuilds the provider home from the baseline plus explicit
  injection inputs; repo-local `.gemini/` content is masked on the safe path
  (`runtime/container/home-control-plane.sh`, `docs/invariants.md` §3).
- Workcell seeds `~/.gemini/trustedFolders.json` for `/workspace` so masked
  ephemeral sessions do not force a restart-based trust prompt; `breakglass`
  restores Gemini's own folder-trust flow
  (`docs/adapter-control-planes.md#gemini-folder-trust`).
- The wrapper sanitizes Gemini's own-sandbox env
  (`GEMINI_SANDBOX*`) before launch (`sanitize_gemini_sandbox_env` in
  `runtime/container/provider-wrapper.sh`). It also removes
  `GEMINI_CLI_SYSTEM_SETTINGS_PATH` (`sanitize_provider_env`), so Gemini
  always reads the root-owned system settings.
- Autonomy is set host-side via `workcell --agent-autonomy` (mapped to
  `--approval-mode`); provider-native overrides are not honored.
- The Gemini policy in `internal/providerpolicy/providerpolicy.go` blocks
  permission bypass, sandbox, extra directory, yolo, and approval-mode flags,
  with or without a value.
- These rules apply in all modes, including `breakglass`. Breakglass changes
  the container posture. It does not change the provider unsafe-flag policy.

## See also

- [../README.md](../README.md) — adapter index and common contract
- [../../docs/adapter-control-planes.md](../../docs/adapter-control-planes.md)
- [../../docs/invariants.md](../../docs/invariants.md)
- [../../docs/extending-adapters.md](../../docs/extending-adapters.md) — worked
  contributor examples
