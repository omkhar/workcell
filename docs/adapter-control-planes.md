# Adapter Control Planes

Workcell keeps one shared boundary and several thin adapters. Each adapter
seeds a session-local provider home from reviewed baselines under `adapters/`
plus explicit injection inputs.

## How adapter seeding works

At launch, `runtime/container/home-control-plane.sh` rebuilds the provider home
from:

1. immutable adapter baselines baked into the image
2. explicit injection-policy inputs staged read-only for the session
3. selected workspace instruction imports such as repo-local `AGENTS.md`,
   where the provider adapter enables native instructions

Mutable provider state stays session-local. It is not written back into the
adapter baseline.

## Per-provider mapping

| Provider | Main managed files | Notable behavior |
|---|---|---|
| Codex | `config.toml`, `managed_config.toml`, `requirements.toml`, `rules/`, `mcp/config.toml`, rendered `AGENTS.md`, optional `auth.json` | rules are immutable by default and can become session-local writable only in explicit lower-assurance cases |
| Claude | `settings.json`, rendered `CLAUDE.md`, `.mcp.json`, auth mirrors, optional API key helper | the reviewed Bash hook is defense in depth; MCP defaults are empty |
| GitHub Copilot CLI | session-local `COPILOT_HOME`, `COPILOT_CACHE_HOME`, host-mounted token handoff plus transient runtime handoff, logs, and `~/.config/github-copilot` | supported Copilot token credential: `copilot_github_token`, staged through reviewed host-side inputs, removed from direct runtime mounts including the staged direct-mount copy, passed through a temporary handoff mount outside provider state, scrubbed from PID 1 by running the Workcell entrypoint without Docker `--init` for token handoff launches, and exported as `COPILOT_GITHUB_TOKEN` only to the managed child after unlinking the runtime handoff file; host `gh` auth, host keychains, host Copilot provider state (`~/.copilot`, `~/.config/github-copilot`, `~/.cache/github-copilot`), custom instructions, and skill/dynamic-retrieval surfaces are not safe-path inputs |
| Gemini | `settings.json`, rendered `GEMINI.md`, `.env`, `oauth_creds.json`, `projects.json`, `trustedFolders.json` | `breakglass` restores Gemini's own folder-trust prompt; `gcloud_adc` is supplemental to Vertex config in `gemini_env` |

## Current and unsupported provider control planes

GitHub Copilot CLI is seeded as a Tier 1 provider adapter. The adapter owns a
session-local `COPILOT_HOME`, `COPILOT_CACHE_HOME`, token handoff, logs, and
cache/config directories. It rejects host Copilot state, keychain access, and
ambient GitHub CLI auth. It also rejects custom instructions and unreviewed
control-plane expansion. It does not permit remote control or provider
auto-update state.

Shared cross-provider state can also seed the current supported adapters:

- `~/.config/gh/config.yml`
- `~/.config/gh/hosts.yml`
- `~/.ssh/*`

That GitHub CLI state must not become a Copilot safe-path auth input unless a
separate reviewed Copilot path explicitly allows it.

Google Antigravity CLI is an unsupported fail-closed scaffold. Before support,
the adapter must pin official CLI provenance. It must own session-local provider
state. It must map or block each provider control surface. Host account state,
browser profiles, keychains, home directories, and provider caches must stay
excluded.

## Instruction layering

Provider docs are rendered in this order for adapters that enable native
instruction files:

1. adapter baseline doc
2. workspace `AGENTS.md` when present
3. workspace provider overlay such as `CLAUDE.md` or `GEMINI.md`
4. `documents.common`
5. provider-specific document fragment such as `documents.claude`

That gives the provider a native home document while keeping the workspace
control plane masked on the safe path.

## Autonomy mapping

| Workcell setting | Codex | Claude | Copilot | Gemini |
|---|---|---|---|---|
| `--agent-autonomy yolo` | `--ask-for-approval never` | `--permission-mode bypassPermissions` | `--available-tools=view,create,edit,apply_patch,grep,glob --allow-tool=read --allow-tool=write --no-ask-user` | `--approval-mode yolo` |
| `--agent-autonomy prompt` | `--ask-for-approval on-request` | `--permission-mode default` | `--available-tools=view,create,edit,apply_patch,grep,glob` | `--approval-mode default` |

Copilot maps prompt and yolo modes through the reviewed provider wrapper,
blocks shell access by omission from `--available-tools`, and rejects unsafe
user flags. Antigravity has no autonomy mapping because it is unsupported.

Unsafe provider-native attempts to override those managed flags are blocked on
the managed path.

## Runtime-profile effect

`--mode` changes the runtime posture, not just provider argv:

- `strict`: default managed lane
- `strict --container-mutability readonly`: strongest managed lane
- `development`: managed interactive lane with broader dependency egress
- `build`: broader egress for preparation and rebuild work
- `breakglass`: explicit higher-trust path requiring acknowledgement

## Special cases

### Codex rules mutability

`~/.codex/rules/` is read-only by default. It becomes a session-local writable
copy only when:

- `--codex-rules-mutability session` is selected
- prompt autonomy is active
- the session has already been downgraded by package mutation

### Codex native sandbox

Workcell turns off the Codex Linux shell sandbox on the managed path. The
Workcell VM and container boundary remains the primary isolation control. The
Codex sandbox needs unprivileged user namespaces. The Tier 1 container does not
provide them.

### Claude hook coverage

The Claude adapter installs a reviewed `PreToolUse` Bash hook that blocks
common trust-widening shell patterns. It does not replace the external runtime
boundary and does not cover non-Bash Claude tools.

### Gemini folder trust

Workcell seeds Gemini's trusted-folders state for `/workspace` on the managed
path so masked ephemeral sessions do not force a restart-based trust prompt.
`breakglass` restores Gemini's own folder-trust flow. The managed policy refuses
`--skip-trust`, which would skip that flow
(`internal/providerpolicy/providerpolicy.go`). The provider wrapper sets these
environment variables to an empty value, which Gemini reads as unset
(`runtime/container/provider-wrapper.sh`):

- `GEMINI_CLI_TRUST_WORKSPACE`, which acts as `--skip-trust`
- `GEMINI_CLI_INTEGRATION_TEST` and `VITEST`, which turn folder trust off
- the six `GEMINI_CLI_IDE_*` variables, through which an IDE reports its trust
- `GEMINI_CLI_TRUSTED_FOLDERS_PATH`, `GEMINI_CLI_HOME`,
  `GEMINI_CLI_SYSTEM_SETTINGS_PATH` and `GEMINI_CLI_SYSTEM_DEFAULTS_PATH`,
  which move the trust and settings files
- `GEMINI_EXP`, whose file can turn off the server-side admin controls
- `GEMINI_SYSTEM_MD`, `GEMINI_WRITE_SYSTEM_MD`, `GEMINI_CLI_EXP_AGENT`,
  `GEMINI_CLI_EXTENSION_REGISTRY_URI`, `NODE_OPTIONS` and the sandbox variables

Gemini loads the first `.env` file it finds, such as `.gemini/.env` in the
workspace, a parent or a worktree, `~/.gemini/.env` or `~/.env`. It loads it at
start and again when it reloads its settings, and sets only variables that are
not already set. The agent can write those files.

So Node loads `gemini-env-guard.mjs` before Gemini, and the guard keeps any
variable that is not set at start from being set through `process.env`. It also
keeps each variable that the wrapper pins to an empty value empty. Node's
`process.loadEnvFile` writes through the same check, and a worker thread cannot
share the environment. `scripts/container-smoke.sh` plants a name through each
of these. Gemini sets `GEMINI_CLI_WORKTREE_HANDLED` and `NODE_DEBUG` itself, so
the wrapper starts them empty and the guard lets them change. Gemini deletes
`GEMINI_CLI_AUTH_OVERRIDE` when it reads it, so the wrapper unsets it, and the
guard keeps a file from setting it.

The wrapper sets each Gemini auth variable from the root-owned auth env mount,
or to an empty value. The guard keeps that value. Gemini
never takes one from `~/.gemini/.env`, the session copy that the agent can
write.

The wrapper also pins the `GEMINI_TELEMETRY_*` and `OTEL_*` variables that
Gemini reads, so telemetry stays off and writes no prompt log. Gemini stops on
an empty telemetry target or protocol, so those two hold its defaults, `local`
and `grpc`. It pins each `GEMINI_PROMPT_*` variable, which can drop a section
of the system prompt.

The wrapper pins the log and trace file variables and extra request headers.
The authentication and token storage choices are pinned too, as are
`GOOGLE_EXTERNAL_ACCOUNT_ALLOW_EXECUTABLES` and the TLS variables. Endpoint
variables such as `GOOGLE_GEMINI_BASE_URL` and `CODE_ASSIST_ENDPOINT` and the
proxy variables stay with the egress controls. The guard keeps a `.env` file
from setting one.

It pins the OAuth callback host and port and the Cloud Workstations redirect
host of Gemini's sign-ins. It pins the Bazel test variables, which make Gemini
trust executables under the working directory. It pins `DEV`, which connects
the terminal UI to React DevTools. It pins `CLOUD_SHELL` and
`EDITOR_IN_CLOUD_SHELL`, which turn on compute ADC sign-in, and the metadata
server variables that ADC reads.

Container smoke reads each environment variable of the pinned Gemini bundle,
and those that Node reads itself, into `tests/fixtures/env/gemini.txt`. Each
entry is pinned, set by Workcell, or passed for a reason that the fixture
states. `internal/metadatautil/env_inventory_check.go` fails on a new, an
unclassified or an unpinned entry.

The upstream refresh adds `unset -v NAME` for each new name under the marker of `sanitize_gemini_sandbox_env`, as a presence test reads an empty value as set.
It records a new or changed family or dynamic entry, whose reads of `process.env` the env guard covers.
It holds a class a person gave, a hook's or other child's env object, and a name that bash, the loader or the runtime sets.
`EnvRuntimeNames` in `internal/metadatautil/env_runtime_names.go` fails on a form that it cannot read, such as `eval`.

`EnvRuntimeNames` also reads `runtime/container/bin/node`, and fails on a write to a shell startup file such as `/etc/profile.d` or `/etc/environment`.
It reads the names that `wait -p` and `compgen -V` set.
A command word that is a variable fails (`internal/metadatautil/env_runtime_names.go`), unless that variable only holds absolute paths.
For the Rust launcher it reads `Command::env` with a literal name, and fails on a setter renamed with `as` or passed as a value.

The scan in `internal/metadatautil/env_ast.go` notes an env object that a member, field, pattern or computed key holds.
A key counts when, a trailing number or `#` off, it ends in `env`, `envs`, `vars`, `variables`, `environ` or `environment` in any case.
It also counts when it folds to such a name, such as `"e" + "nv"`, an escape or `String.fromCharCode`.
Each site is a dynamic entry of the key and what it holds, such as `env: cfg[...]`.
The class rule holds such an entry while it is new or changed.

The load check reads a call of an alias of `require` or `createRequire`, or of its `call`, `apply`, `bind` or `Reflect.apply`, as a load.
`internal/metadatautil/env_ast.go` fails on such a loader used as a value, such as an argument or a return.
esbuild's `__require` shim is the one exception.

The scan in `internal/metadatautil/env_inventory.go` reads the package's `bundle/`.
It fails on a file there that is neither JavaScript nor data of a past bundle.
It fails on anything in the package but `bundle/`, `package.json`, `README.md` and `LICENSE`.
Gemini also loads `@lydell/node-pty`, `@github/keytar` and `node-pty` from `providers/node_modules`, which the scan does not read.
The lockfile pins them, and the scope guard holds a refresh that changes any lockfile entry but Gemini's.

`envDataLoad` in `internal/metadatautil/env_inventory.go` also fails on a load of a data file other than JSON, as Node would run that file unscanned.
A load is a `require`, `import()`, `fork`, `spawn`, `execFile`, `Worker` or `dlopen` call whose path is a string or a variable assigned one.
An `import` or `export` statement with a path is a load too.

The scan in `internal/metadatautil/env_ast.go` also fails on a load whose path ends in anything but `.js`, `.cjs`, `.mjs`, `.json` or `.node`, such as `../LICENSE`.
A `node:` or built-in module name and a program name with no path in it pass.

`envJudge` in `internal/metadatautil/env_ast.go` places each path from the file that loads it.
It fails on a path outside `bundle/`, a URL, a `#` import or Gemini's own package name.
A path that `fork`, `Worker` or `dlopen` takes from the working directory fails too, unless `__dirname` or `import.meta.url` builds it.
`envProgramAllowed` in `internal/metadatautil/env_ast.go` fails on a `spawn` or `execFile` argument that hands Node code, such as `--import` or `-r`.

A path start that the scan cannot fold whole, such as `path.join(__dirname, "../.." + x)`, fails when it already leaves `bundle/`.
A module name with a `..` part fails, since Node joins it to a `node_modules` folder as a path.
`hooks` in `internal/metadatautil/env_ast.go` fails on `register` or `registerHooks` of `node:module` in any form, since a hook may load any later module from anywhere.
`readBundleEnv` in `internal/metadatautil/env_inventory.go` fails on a `node_modules` folder in `bundle/`, or a `package.json` there with `exports` or `imports`.

Any other package makes a `load` entry, which the reconcile never classes.
So does a path that a browser page or `osascript` runs, or a `node_modules` folder above the package.
`renderEnvInventory` in `internal/metadatautil/env_inventory_check.go` drops the load of a package that `runtime/container/providers/package-lock.json` installs.
The `outside-load` reason in `tests/fixtures/env/gemini.txt` is the reviewed list of the rest.
It covers the optional modules that Gemini tries and the image does not install, such as `bufferutil`.

`envLoadCheck.child` in `internal/metadatautil/env_ast.go` holds what may change a child's env or how Node starts it.
That covers an options argument that is not a plain object, `envPairs`, `process.binding` and a call that takes `process.env` itself.
It also covers a `NODE_OPTIONS` or `execArgv` value it cannot read, and a read of `/proc/*/environ`.
`envLoadCheck.flag` and `envLoadCheck.pair` in `internal/metadatautil/env_ast.go` fail on a literal `NODE_OPTIONS`, `NODE_OPTIONS=` pair or `execArgv` that hands Node code.
The `child-env` reason in `tests/fixtures/env/gemini.txt` is the reviewed list of the held entries.
A name read through `Reflect.get`, a descriptor, a copy, a `Map`, a nested pattern, `k[0]` or `[process.env].map` is listed.

`envLoadCheck.run` in `internal/metadatautil/env_ast.go` holds each use of a module that runs code.
Such modules are `child_process`, `worker_threads`, `inspector`, `vm`, `v8` and `sqlite`, among others.
It also holds `process.kill`, `process.execve`, `process.getBuiltinModule` and a module path internal such as `Module._resolveFilename`.
It holds a load whose name it cannot read, such as `r(name)` for a `createRequire` result `r`.

The same check holds a `shell`, `execPath`, `argv0` or `eval` option and a child that starts Node.
It holds a `fork` or `Worker` whose `execArgv` is not `process.execArgv`.
`envLoadCheck.write` holds each write, delete or `Object.assign` of `process.env` or of a name in it.

Reconcile keeps no class for these entries.
`envRunKey` in `internal/metadatautil/env_inventory_check.go` names the text entries that it also holds at any change.
These are `inspector(...)`, `eval(...)`, `Function(...)`, a computed `require(...)` or `import(...)`, `prototype written`, and `process` or an alias of it handed out, such as `p handed out`.
The `code-run` and `env-write` reasons in `tests/fixtures/env/gemini.txt` list the reviewed ones.
`envASTScan` in `internal/metadatautil/env_ast.go` fails the scan on a file that the parser refuses or that panics the walk.

`envLoadCheck.environ` in `internal/metadatautil/env_ast.go` holds a path that may name a `/proc/*/environ` file.
It decodes escapes, `%XX`, base64, hex and char codes, folds `//`, `.` and `..`, and reads joins, URLs, slices and replaces.
It holds a path with an `environ` part, and a `/proc` or `/dev/fd` path whose last part it cannot read.

`envLoadCheck.loopTarget` holds a `for`-`in` or `for`-`of` target that writes `process.env`, `NODE_OPTIONS` or `execArgv`.
`envLoadCheck.protoWrite` and `protoCall` hold a write to a built-in prototype as `prototype written`.
They follow an alias, a parameter, `Reflect.set`, `Object.assign` and a pattern.
A write to the prototype of `Object` or `EventEmitter` is held at any key.
A write to another built-in's is held at a key that `process` or a spawn reads, at an index and at a computed key.

The scan folds a template, a `+`, `path.join`, `new URL`, `fileURLToPath` and `String.fromCharCode` to the path that they give.
A path that names no file in a string stays a recorded dynamic `require(...)` or `import(...)` entry.
`CheckGeminiBin` in `internal/metadatautil/env_inventory_check.go` fails unless each `bin` of the Gemini `package.json` is `bundle/gemini.js`, the file that the scan reads.
It also fails on a `main`, `exports` or `imports` key, which could map Gemini's own name or a `#` import out of `bundle/`.

The managed policy also refuses the options that the Gemini help hides:
`--fake-responses`, `--fake-responses-non-strict`, `--record-responses` and
`--is-command` (`internal/providerpolicy/providerpolicy.go`).

### Gemini admin policy

Workcell installs a root-owned Gemini admin policy at
`/etc/gemini-cli/policies/workcell.toml` from
`adapters/gemini/admin-policy.toml`. Its rules outrank every user and workspace
rule and each tool setting. While that file is present, Gemini ignores
`adminPolicyPaths` in settings. The policy keeps the decisions of Gemini's own
policy files, so a policy file or setting that the agent writes cannot widen
them. Yolo mode is unchanged.

In the default and autoEdit modes, Gemini asks before `run_shell_command`,
`activate_skill` and `enter_plan_mode`. In the default mode, it also asks
before `write_file`, `replace` and `web_fetch`. A run with no terminal turns
each prompt into a refusal, so it cannot enter plan mode. Outside plan mode,
`exit_plan_mode` stays refused, because it would switch such a run to yolo.

Outside yolo mode, Gemini runs no subagent, since `invoke_agent` stays refused
there. A subagent starts its own MCP servers. A prompt for `invoke_agent` would
not guard it, because Gemini checks the subagent under its own name.

In plan mode, Gemini runs no shell command and changes only plan files. It
asks before `web_fetch`, `activate_skill` and leaving plan mode.

Gemini runs no MCP tool outside yolo mode, whoever trusts or allows its server.

The Gemini system settings set `security.disableAlwaysAllow`, so Gemini saves
no "always allow" answer. They empty `tools.discoveryCommand` and
`tools.callCommand`, so Gemini runs no tool discovery command. They also turn
off `experimental.autoMemory` and Gemini's own sandbox.

`scripts/container-smoke.sh` plants a policy file and each of these settings
in both the user and the workspace settings. It plants `policyPaths`,
`adminPolicyPaths`, `tools.core`, `tools.allowed` and a trusted MCP server too.
It then checks the decision of Gemini's own policy engine for each mode. For
each call that the policy asks about, it also checks that the tool shows a
prompt.

The policy covers tool calls only. These paths remain open:

- An MCP server in Gemini's settings starts without a prompt.
- A read-only shell command such as `ls`, `cat` or `id` on workspace files
  runs without a prompt, as in Gemini's own policy.
- In autoEdit mode, a file change or a web fetch shows no prompt, as upstream.
  Gemini skips the prompt for those tools in that mode even when a policy asks.
- `read_mcp_resource` and `list_mcp_resources` read from an MCP server without
  a prompt in every mode, as in Gemini's own read-only policy.
- The agent can change `trustedFolders.json` during a session.
- In plan mode, a policy file that the agent writes can allow `write_todos`
  and the tracker tools. Those tools change only Gemini's own task list.

### Provider trust and permissions

Workcell controls permissive CLI options, saved permissions, and remote control.
It also controls plugins, hooks, skills, MCP, LSP, instructions, and dynamic
retrieval. The current release stages only reviewed session-local state and the
explicit token input.

Antigravity support must do the same once official CLI provenance identifies
its settings, permission, plugin, MCP, hook, and instruction surfaces. Current
releases do not import or trust those paths because `--agent antigravity` is
not implemented.

Strict mode scrubs provider telemetry, OpenTelemetry, and content-capture
environment variables by default; any opt-in path must be lower assurance,
acknowledged, audited, and tested.

## MCP posture

Workcell ships no live MCP defaults in the adapter baselines. Reviewed MCP
state must arrive through explicit operator inputs, not ambient workspace
content.

Workcell classifies repo MCP files as `deny` outside breakglass. An untrusted
workspace can otherwise configure an arbitrary MCP server.

The launcher masks each file with a valid empty configuration. Thus, repo MCP
servers do not reach the provider. Workcell replaces an invalid configuration
and fails closed. The `--allow-control-plane-vcs` option does not lift this
deny.

An operator opts a workspace's MCP configs back in with the explicit,
`ack-required` pair `--allow-repo-mcp` plus a dated `--ack-repo-mcp=YYYY-MM-DD`.
The launcher records the decision as `workspace_repo_mcp=denied` or
`workspace_repo_mcp=acknowledged` in the session record and the host audit log.
Codex's `.codex/mcp/config.toml` arrives through the whole-`.codex` directory
surface and remains governed by the existing control-plane masking; a
directory-scoped carve-out for it is tracked as follow-up work.
