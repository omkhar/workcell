# Provider Adapters

Each adapter maps the shared Workcell runtime into one provider's native
control plane.

Current adapters (each README covers auth methods, managed control-plane files,
and behavior):

- [`codex/`](codex/README.md)
- [`claude/`](claude/README.md)
- [`copilot/`](copilot/README.md)
- [`gemini/`](gemini/README.md)

Uncertified adapters (a launch needs `--allow-uncertified-agent`):

- [`opencode/`](opencode/README.md)
- [`amp/`](amp/README.md)
- [`goose/`](goose/README.md)

Unsupported fail-closed scaffolds:

- [`antigravity/`](antigravity/README.md)

## Common adapter contract

Every supported adapter has these properties:

- One VM and container runtime boundary is common to all adapters.
- The adapter is thin. Provider configuration is not the runtime boundary.
- Each start builds a session-local provider home from immutable baselines and
  explicit inputs.
- Each adapter accepts only explicit credential keys.
- It does not pass host homes, keychains, sockets, or ambient CLI auth.
- The wrapper rejects provider unsafe flags in every mode.
- Breakglass changes the container posture. It does not change the provider
  unsafe-flag policy.

The cross-adapter mapping tables live in
[`../docs/adapter-control-planes.md`](../docs/adapter-control-planes.md).

Adapter rules:

- keep the adapter thin
- prefer native provider config over wrapper-only policy
- do not claim the adapter is the primary boundary
- keep lower-assurance GUI or IDE paths clearly separate from Tier 1 CLI paths

## Adding a new provider

Each adapter directory has an `adapter.toml` manifest (strict schema and
loader: `internal/adapters/manifest.go`). The manifest is the source of the
per-provider credential keys, container paths, reserved targets, and egress
endpoints. Run the six `scripts/generate-adapters-*.sh` generators to
generate `internal/adapters/data_gen.go`,
`internal/providerid/providerid_gen.go`,
`scripts/lib/launcher/generated-adapters.sh`,
`runtime/container/generated-adapters.sh`, and
`runtime/container/rust/src/generated_targets.rs` from the manifests. Do not edit the
generated files by hand. Also add the provider configuration tree under
`adapters/<name>/`.

These registry changes do not make a provider supported. Support also requires
launcher, auth, policy, tests, documents, and live certification. A provider
directory with a planned manifest is a fail-closed scaffold.

The golden test in `internal/adapters/gen_test.go` compares the generated
files with the generator output. The parity test in
`internal/adapters/manifest_test.go` compares each manifest with the generated
tables, the launcher `--agent` dispatch, and the Rust launcher table.

The `[flags]` table puts each option of the pinned CLI in `allow` or `deny`. The
values must agree with the policy of the provider in `internal/providerpolicy`. `subcommands` names the allowed
subcommands whose help the inventory also reads. `other_commands` names the
remaining top-level commands. `deny_commands` names the commands that no person
has reviewed: each provider policy refuses them in each position where the CLI
runs a command (`internal/providerpolicy/commands.go`). The inventory
(`internal/metadatautil/flag_inventory.go`) fails when the CLI help lists a
command that is in none of the three lists. The provider refresh adds each new
command to `deny_commands`. For Codex, it also adds each new name of the CLI
source in `tests/fixtures/codex-subcommands.txt`. To allow a command, move it to `subcommands` or
`other_commands` and change the provider policy if it must refuse the command.
Container smoke runs `scripts/check-flag-inventory.sh`. This script reads the CLI help in the runtime
image with `--network none` and compares the result with
`tests/fixtures/flags/<id>.txt`. The check fails when a fixture flag is not in
`allow` or `deny`. The inventory reads help text only. It does not show an
option that the help hides, and it does not read commands below a listed
subcommand. Add a documented hidden option to `deny` by hand. After a provider
bump, run the script with `--write` and classify each new flag.
`TestFlagInventoryEntriesMatchProviderPolicy` sends each entry, and the
attached `--flag=value` form of each denied long option, through the provider
policy.

An uncertified manifest needs a `[flags]` `allow` list that is not empty. Its
provider options pass only through that list, a word that names one of
`[flags]` `other_commands` or `deny_commands` is refused, and other words pass (the manifest
policy in `internal/providerpolicy/providerpolicy.go`). See
[`../docs/extending-adapters.md`](../docs/extending-adapters.md).

The file `internal/adapters/adapters.go` contains the public API. Injection,
policy, and runtime code use this API.

See [`../docs/extending-adapters.md`](../docs/extending-adapters.md) for worked
examples. Each example identifies its related invariants and threats.
The porting checklist is in
[`../workflows/adapter-porting.md`](../workflows/adapter-porting.md).
