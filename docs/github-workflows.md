# GitHub workflow design

Workcell uses a reviewed GitHub workflow set.
The workflows support the runtime boundary and release process.
They do not replace the runtime boundary.

[Retention policy](retention-policy.md) defines workflow artifact retention.

## Lane inventory

These files define the machine-readable lane inventory:

- [`policy/workflow-lane-policy.json`](../policy/workflow-lane-policy.json) defines each lane and its authority.
- [`policy/workflow-lanes.json`](../policy/workflow-lanes.json) contains the generated lane manifest.

`./scripts/verify-workflow-lanes.sh` rejects manifest drift.
`./scripts/ci-plan.sh` shows the selected local and hosted lanes.

The changed-file planner fails closed for unsafe Git state.
It rejects split indexes, shallow graphs, unsafe ancestry, mutable ignore files, and present gitlinks.
It ignores `.git/info/exclude` and disables Git conversion filters.

`./scripts/pre-merge.sh` runs each selected local lane in `local_order`.
It reads the complete plan before it starts a lane.
Thus, a lane cannot consume a later plan record from standard input.

When the plan selects the validate lane, `pre-merge.sh` starts the live-Colima invariant lane first.
That lane runs `verify-invariants.sh --live-lane-only` in parallel with the other lanes.
It uses its own Colima VMs, so it does not share image tags with the other lanes.
The validate lane then runs `verify-invariants.sh --skip-live-lane`.

`pre-merge.sh` waits for the live lane at the end and fails if that lane fails.
On a failure or a stop signal, it stops the live lane and waits for its cleanup.
That cleanup deletes the Colima profiles of the lane.

It prints one line for each lane: `[pre-merge] lane=<name> seconds=<n> rc=<rc>`.
It prints `[pre-merge] total seconds=<n> rc=<rc>` when it exits.
The PR-parity evidence file records the same data in `timings`.

For an approved large adapter PR, use both required options:

```bash
./scripts/pre-merge.sh \
  --profile pr-parity \
  --label approved-large-certified-adapter

./scripts/repo-publish-pr.sh \
  --approved-large-certified-adapter \
  ...
```

## Workflow inventory

| Workflow | Purpose |
| --- | --- |
| `bench.yml` | Measures exec-guard performance on a schedule or manual run. |
| `ci-insights.yml` | Writes weekly flake and cost reports. See [CI reliability](ci-efficiency-and-reliability.md). |
| `claude-mention.yml` | Answers an `@claude` mention by the repository owner. See [Claude mention](#claude-mention). |
| `bot-merge.yml` | Merges bot PRs that pass every check. See [Bot merge](#bot-merge). |
| `ci.yml` | Runs repository validation, smoke tests, reproducibility, install checks, PR-shape checks, and required hostile-environment reruns. |
| `codeql.yml` | Scans the shipped Go, Rust, and JavaScript code. |
| `dependabot-follow-up.yml` | Makes the action inputs patch that a Dependabot bump needs. See [Dependabot follow-up](#dependabot-follow-up). |
| `dependabot-inputs.yml` | Commits that patch to the bump branch with the App. See [Dependabot inputs](#dependabot-inputs). |
| `docs.yml` | Checks spelling, links, contracts, and the man page. |
| `fuzz.yml` | Runs extended Go and Rust fuzz tests. |
| `hosted-controls.yml` | Checks GitHub controls that are outside Git. |
| `mutation.yml` | Runs the mutation-score gate on a schedule, manual run, or approved heavy PR. |
| `pin-hygiene.yml` | Checks reviewed upstream and tool pins. |
| `pr-base-policy.yml` | Requires `main` as the base for a ready PR. |
| `release.yml` | Builds, verifies, signs, and publishes a release. |
| `scorecard.yml` | Runs OpenSSF Scorecard analysis. |
| `security.yml` | Checks workflow policy, dependencies, and GitHub Actions security. |
| `upstream-refresh.yml` | Creates an upstream-pin candidate, updates the tracking issue, and opens the bump PR. |

## CI routing

Normal PRs run the required deterministic lanes.
The `Release asset ACL (Darwin)` lane runs on every PR and `main` push.
It uses `macos-15` and checks the exact Go toolchain.

The `Hostile environment` lanes run repository validation again on one hostile axis each.
`WORKCELL_HOSTILE_ENV` selects the axis:

- `tmpdir` puts `TMPDIR` in a directory whose name has a space, a literal `$`, a `--` token, and 80 characters of padding.
- `workspace` copies the checkout to a bind source whose name has a space and a comma. The `--mount` record is CSV, so the comma must survive the encoder.
- `root` runs the container as UID 0.
- `uidmap` runs the container as a UID that owns none of the bind and has no record in the image.

The `root` and `uidmap` axes validate a copy of the workspace that the container makes as its own UID.
Git refuses a repository owned by another UID.
`scripts/ci-plan.sh` runs Git with no configuration that could grant an exception, so the lane aligns the ownership.

These shapes reproduce quoting, argument-boundary, mount-record, and `sun_path` defects before review.
The lanes are required merge gates: each axis is a required status check, so a red axis blocks the merge.
Run one axis on a host the same way the lane does, with Docker available:

```bash
export WORKCELL_VALIDATOR_IMAGE="workcell-validator:local"
./scripts/ci/build-validator-image.sh
WORKCELL_VALIDATE_REPO_PROFILE=repo-core \
  WORKCELL_HOSTILE_ENV=tmpdir \
  ./scripts/ci/run-validate-in-validator.sh
```

The `approved-heavy-ci` label enables these expensive PR lanes:

- native amd64 and arm64 reproducible builds
- install verification on `macos-26` and `macos-15`
- CodeQL language jobs
- mutation tests

Native reproducibility and install verification also run on each push to `main`.
CodeQL also runs on each push to `main` and its weekly schedule.
The mutation workflow also runs on its weekly schedule.
All four lane groups support manual dispatch.

The aggregate reproducibility check passes on a normal PR when the platform matrix result is `skipped`.
It requires both platform jobs on `main`, an approved heavy PR, or manual dispatch.

## Hosted install evidence

The hosted macOS jobs test five install properties:

- bundle installation
- launcher-link removal
- man-page-link removal
- Homebrew installation and formula removal

The jobs run `scripts/uninstall.sh` for the bundle.
They assert only the two link removals after that command.
They do not prove complete bundle uninstall behavior.

The Homebrew job verifies that `brew uninstall` removes the formula.

GitHub-hosted macOS does not prove the strict Colima boundary.
Local certification supplies that proof.

The release install matrix runs the same ACL script before it uses release artifacts.

## Release workflow

The tag-policy job resolves the signed tag to one commit before any checkout.
Every later job checks out that commit, so a moved tag cannot change the release source.

The preflight job records the expected digest for its source archive.
The release job independently creates and extracts its own archive from the checked-out release commit.
It then compares the archive digest with the expected digest.
It creates source-dependent manifests from the extracted tree.
It creates the formula from the verified archive digest.
The native amd64 and arm64 image jobs build from the checked-out release commit.
Each one binds its image digest to the matching preflight reproducibility digest.

A separate read-only job creates the nine non-image signing subjects.
That job creates the software bills of materials, the builder-environment manifest, and the checksums.
The assembly job creates one OCI layout and the bound handoff manifest.
It also rebuilds the release bundle, the Homebrew formula, the control-plane manifest, and the build-input manifest.
It requires the binding job to match those four byte for byte before it copies the nine subjects.
The architecture build jobs and assembly job have only `contents: read` permission.
They transfer bound artifacts with GitHub Actions artifact runtime credentials.
The signer downloads those subjects by immutable artifact ID and requires exact byte matches.
A release-approved signing job validates the handoff and publishes the OCI layout.
The signing job uses fixed tools and checks out only the verified release commit,
which it needs for the reviewed tag rechecks it runs before it signs and before it publishes.
The final job publishes the 18 signed GitHub release assets.

Release preflight does these checks:

- repository validation and container smoke tests
- provider and upstream-pin verification
- source-bundle and runtime-image reproducibility
- release input and control-plane manifests
- hosted control verification
- native amd64 and arm64 image builds
- the hosted install evidence in this page
- release CodeQL analysis

The release uses native `ubuntu-latest` for amd64.
It uses native `ubuntu-24.04-arm` for arm64.
The workflow compares both platform digests with preflight data.
Then it creates one multi-platform manifest.

The `release` environment gates registry publication, signatures, and attestations.
No architecture build or assembly step can push packages or request an OIDC token.
The `hosted-controls-audit` environment gates release preflight and final GitHub release publication.

The release uses Cosign to create keyless Sigstore signatures.
It creates GitHub attestations after a fixed public-repository guard.
The guard reads the repository visibility from the GitHub event.
It stops the release if the repository is not public.
GitHub attestations do not replace Sigstore signatures.

The final publisher has `actions: read` and `contents: write` permissions.
It checks hosted controls immediately before publication.
It removes the administration token before it uses the default publication token.
This authority split does not make a SLSA Build L3 claim.

## Upstream refresh

`upstream-refresh.yml` runs each day and on manual dispatch.
It checks these pin groups:

- provider releases
- Linux runtime and validator images
- Debian snapshot data
- Go, Rust, Hadolint, and release tools

A Codex change also checks the classified command inventory in `tests/fixtures/codex-subcommands.txt`.
The updater adds each new command of the Codex CLI source to it, and the reconcile below denies each one.
If the release removes a command, or adds more than 10 commands or a name over 64 bytes, the updater holds that Codex release (`internal/metadatautil/codex_subcommands.go`).

The workflow makes two candidates. Each candidate starts from the same `main` commit, and each one applies to `main` alone:

| Candidate | Updater | Contents | Result |
| --- | --- | --- | --- |
| `provider` | `update-provider-pins.sh --apply` | Provider pins only | Scope guard, then `bot-merge.yml` |
| `toolchain` | `update-upstream-pins.sh --apply --toolchain-only` | All other pins | Toolchain scope guard and re-derivation, then `bot-merge.yml` |

The `provider` candidate contains only these changes:

- Provider `ARG` lines and SHA-256 assignments in `runtime/container/Dockerfile`
- The Gemini CLI pin in `runtime/container/providers/package.json` and `package-lock.json`
- The Codex command inventory in `tests/fixtures/codex-subcommands.txt`
- The OpenCode and Amp CLI pins in `runtime/container/providers-uncertified/package.json` and `package-lock.json`.
  Amp publishes a build about every four hours, so most refresh runs move its pin.
- The goose CLI pin in `runtime/container/Dockerfile`: the `ARG GOOSE_VERSION` line and the `GOOSE_SHA256` assignments.

The `toolchain` candidate contains the base images, the Debian snapshot, the Go and Rust toolchains, and the CI and release tools.
Both candidates can change `runtime/container/Dockerfile`, but they do not change the same lines.

The `provider` candidate can also change the CLI option inventory of each certified provider: `tests/fixtures/flags/<id>.txt`, the `[flags]` lists in `adapters/<id>/adapter.toml`, and `internal/providerpolicy/adapters_gen.go`.
The scope guard allows these changes only as the reconcile below makes them. See [Provider tree check](#provider-tree-check).
When a certified provider pin moves, the `provider` step of `.github/workflows/upstream-refresh.yml` builds the runtime image and reads the CLI help in it with `--network none`.
Then it runs `workcell-citools flag-inventory reconcile` (`internal/metadatautil/flag_reconcile.go`):

- It adds each new option that the manifest does not classify to `deny`. It never adds an option to `allow`.
- It adds each new top-level command of the help to `deny_commands`. It never adds a command to `subcommands` or `other_commands`.
  Each provider policy refuses a `deny_commands` word in each position where the CLI runs a command (`internal/providerpolicy/commands.go`).
- For Codex, it also adds to `deny_commands` each name of `tests/fixtures/codex-subcommands.txt` that no set in `internal/providerpolicy/codex.go` classifies.
  The Codex CLI also runs hidden commands and aliases, which its help does not show.
- A listed subcommand whose `--help` fails and that the help no longer lists moves from `subcommands` to `deny_commands`.
  The probe writes a marker line with the name of its private help directory before each subcommand help (`internal/metadatautil/flag_reconcile.go`).
- It removes each option that left the help from `allow`, and writes the fixture and the policy data again.
- It writes no file if the policy accepts a new denied option or command, or refuses an option or subcommand that it accepted before (`internal/metadatautil/flag_reconcile.go`).
- It also writes no file for a help layout it cannot read, or a name over 64 bytes.
  Over 50 new options or over 10 new commands also stop it. The Codex count includes the new names of the source fixture.
- If a write or the final inventory check fails, the step fails, and the provider candidate is not published (`.github/workflows/upstream-refresh.yml`).

The reconcile sees only the options that the help lists.
It misses each option that the help hides or that a command below a listed subcommand or in `other_commands` takes.
It also misses a new command below a listed subcommand, and a subcommand that left the CLI but whose `--help` still works.
No person classifies such an option, and the certified policy passes it to the CLI (`internal/providerpolicy/manifestdeny.go`).
`scripts/ci/upstream-refresh-publish.sh` lists each new or removed option and its class in the PR body and the audit comment.

| Job | Environment | Token | Purpose |
| --- | --- | --- | --- |
| `refresh` | none | `contents: read`, `issues: write`, `pull-requests: read`, `checks: read`, `statuses: read` | Builds the candidates, compares the open refresh PRs with them, and updates the tracking issue. |
| `scope-guard` | none | `contents: read` | Runs `scripts/ci/upstream-refresh-scope-guard.sh` on the `provider` patch, and with `--toolchain` on the `toolchain` patch, each as a non-blocking step: its result decides whether the PR waits for a person, and its failure does not fail the job. |
| `rederive` | none | `contents: read` | Runs `scripts/ci/upstream-refresh-rederive.sh` on the `toolchain` candidate as a non-blocking step: its failure holds the toolchain candidate and does not fail the job. |
| `publish` | `upstream-refresh` | GitHub App token | Opens the PRs with `scripts/ci/upstream-refresh-publish.sh`. |
| `report` | none | none | Fails the run when a kind failed. |

`scripts/ci/upstream-refresh-candidate.sh` writes each candidate and then resets the tree to `HEAD`.

### Stale refresh PRs

`scripts/ci/upstream-refresh-supersede.sh` decides what an open refresh PR does to a new candidate of its kind.
A refresh PR that the App did not open, or that a person stopped, blocks a new candidate of its kind only, and stays open.
A person stops a refresh PR in any of these ways, which bot merge also holds on:

- They mark it draft.
- They request changes, or open a review thread that is not resolved.
- They add the `needs-human-review` label, or reopen the PR.
- They push a commit to its branch. A branch update, which GitHub merges, does not count.

The refresh job still builds a candidate of a kind while an App refresh PR of that kind is open without a stop.
Then it merges the head of each such PR into `main` with `git merge-tree`, and compares the tree with the candidate tree:

- One open PR that gives the candidate tree, and whose checks did not fail, stays. The job removes the candidate of that kind, so nothing churns.
- Every other open App PR of that kind is superseded. Its tree differs, it conflicts with `main`, its checks failed or never ran, or another such PR is open.
- If an upstream was unavailable, the candidate may be partial, so the open PRs stay and the job removes the candidate.
- If the comparison fails, `scripts/ci/upstream-refresh-supersede.sh` keeps the open PRs and removes the candidate.

The candidate then lists the superseded PRs in `supersedes.json`.
`scripts/ci/upstream-refresh-publish.sh` checks each listed PR again with the App token, and publishes nothing if a person stopped one since the refresh.
It also publishes nothing for a PR that it supersedes for its checks if that PR has a new head.

Otherwise `scripts/ci/upstream-refresh-publish.sh` opens the new PR first, and checks each listed PR once more.
Then it comments with a link to the new PR, and closes the old PR.
If a close fails, the run fails, and the next run supersedes that PR.

After a close, `scripts/ci/upstream-refresh-publish.sh` deletes the branch of the old PR with the App token.
GitHub already deletes the branch of a merged PR.
`scripts/ci/upstream-refresh-supersede.sh branch` allows the delete only when all of these conditions are true:

- The PR is closed, and it is not merged.
- The App opened the PR from a `codex/upstream-refresh-<kind>-<run id>` branch of this repository.
- The App made each commit of the PR. A commit or a branch update of a person keeps the branch.
- The branch still points at the head of the closed PR.

The delete is best effort. If a check or the delete fails, the branch stays and the run does not fail (`internal/testkit/upstream_refresh_supersede_test.go`).
The job log and the tracking issue give the reason.
A person can restore a deleted branch from the page of the closed PR.
The App never closes a PR that a person published from a host, because the App did not open it.

Each kind refreshes in its own step of `.github/workflows/upstream-refresh.yml`.
If one kind fails, the job removes the candidate of that kind and keeps the other candidate.
If a kind fails, the `report` job of `.github/workflows/upstream-refresh.yml` fails the run.
The `publish` job does not need the `report` job, so the other candidate still opens its PR.
The tracking issue and an error annotation name the kind that failed.

The updaters retry a failed upstream request at most three times, with a backoff of 2 to 30 seconds.
They retry a transport error, a 429 status, and a 500, 502, 503, or 504 status.
They do not retry a TLS verification failure, a refused redirect, or a spent GitHub API quota.
`internal/metadatautil/upstream_retry.go` reads a response body of at most 256 MiB before it returns the response, so a body that breaks partway is retried too.

If `snapshot.debian.org` is not available, `scripts/update-upstream-pins.sh` holds the current Debian snapshot pin.
The job output and the tracking issue show the hold.
The updater holds the pin only while the pin is at most 7 days old (`WORKCELL_DEBIAN_SNAPSHOT_HOLD_MAX_AGE_DAYS`). Then the run fails.
The updater does not move the snapshot pin to an older date.

The `--apply` run records its Debian snapshot plan in `WORKCELL_DEBIAN_PLAN_RECORD`, and the `--check` run of `scripts/update-upstream-pins.sh` reuses that plan.
So `snapshot.debian.org` can come back or fail between the two runs, and the check still sees the same plan.

The weekly `pin-hygiene.yml` run comes 45 minutes after a daily refresh, so pending updates are normal at that time.
It runs `scripts/update-upstream-pins.sh --hygiene`, which fails only on drift that the refresh should have handled:

- A provider release is older than the cool-off plus a grace of 72 hours, and no provider refresh PR opened within the grace.
- A toolchain pin differs from upstream, the last toolchain refresh is older than the grace, and no toolchain refresh PR opened within the grace.
- A provider release has been held for the cool-off plus the grace on a CLI surface that the provider policy does not classify.

The toolchain clock is the older of two dates: the pinned Debian snapshot and the merge of the last toolchain refresh PR.
A change to the snapshot alone leaves the other toolchain pins as they were.
Only a refresh PR that is not a draft and comes from the refresh app or the repository owner counts.
`scripts/update-upstream-pins.sh --hygiene` reads the open and closed PRs with the job token and fails when it cannot read them or the provider plan.
The job summary lists every pending update, so updates that are within the grace stay visible.
`WORKCELL_PIN_HYGIENE_GRACE_HOURS` sets the grace.

The `refresh` job uploads one artifact, `upstream-refresh-candidate`.
It contains a `provider` directory and a `toolchain` directory. Each directory contains `patch`, `diffstat`, and `metadata.json`. The `candidate` field in `metadata.json` names the kind.
The artifact also contains `provider-summary`, the provider bump plan.

The `publish` job publishes each candidate alone.
It applies the patch to `base_sha`. It stops if the tree differs from `tree_oid`. It stops on a symlink, a submodule, a mode change, or a new executable file.
It commits with the GraphQL `createCommitOnBranch` mutation, so GitHub signs the commit.
It checks the commit tree and the signature, and then opens the PR on branch `codex/upstream-refresh-<kind>-<run id>`.

The PR body takes its diffstat from the applied tree and its run link from the workflow context, not from the artifact.

It skips a candidate that is stale against `main`. It skips a candidate when another run's refresh PR of the same kind is open, unless the candidate supersedes it ([Stale refresh PRs](#stale-refresh-prs)).
If an earlier attempt of the same run opened the PR, `publish` resumes that PR. It checks the PR head commit and then applies the merge or label step.
If a run stops after it opens the PR, rerun that run or close the PR.
The job output `result` is `passed` only when the guard step exits 0.

The App has no Workflows permission, and it must not get one.
`publish` does not publish a candidate that changes `.github/workflows/`.
It publishes the `toolchain` candidate only when the toolchain guard and the re-derivation both passed.

The job output `toolchain` is the toolchain guard verdict `passed:<base commit>:<tree>` when the toolchain guard step exits 0.
Otherwise it is `failed`.
`publish` stops if the verdict does not name the `base_sha` and `tree_oid` of the candidate.
So the tree check binds the commit to the tree that the guard checked.

The toolchain guard checks the shape of each changed line, not its value.
The `rederive` job checks the values.
It runs on its own runner, apart from the `refresh` job, with a `contents: read` token.
`scripts/ci/upstream-refresh-rederive.sh` runs `update-upstream-pins.sh --apply --toolchain-only` again from a clean checkout of the base commit.
Then it runs the `--check` mode and `scripts/check-pinned-inputs.sh`.
The job installs no tools, because the toolchain updater runs no `cosign`.

The updater looks the Debian snapshot up itself, as in the `refresh` job, so the candidate does not choose it.
`scripts/ci/upstream-refresh-rederive.sh` requires that snapshot to equal the snapshot of the candidate.
A run that crosses midnight UTC can find a newer snapshot, and then the candidate waits for the host command.

The `rederive` job output `toolchain` is `rederived:<base commit>:<tree>` when the tree it gets equals `tree_oid`.
Otherwise it is `failed`.
`publish` stops if that verdict does not name the `base_sha` and `tree_oid` of the candidate.
So a second run of the updater, in a job that cannot write, got each version, digest, and checksum in the PR.
If upstream moved between the two runs, the trees differ, and the candidate waits for the host command.

The guard and rederive scripts remove the runner command files, such as `GITHUB_OUTPUT`, from the environment of their child processes.
That is hygiene, not a boundary, because a child can still read the path from the environment or command line of its parent in `/proc`.

The verdict holds for other reasons.
The job output takes the verdict only when the step outcome is `success`.
The guard exits 0 only when the tree it checked passes, and its verdict names that tree.
The rederive script exits 0 only when the tree it rebuilt equals `tree_oid`.
And `publish` acts only on a verdict that names the `base_sha` and `tree_oid` of the candidate.

`internal/metadatautil/workflows.go` pins each step of the `scope-guard` and `rederive` jobs, and the workflow default shell.
The `rederive` step times out at 15 minutes, before its job at 20.
So a slow re-derivation fails the step and holds the toolchain candidate.
GitHub may report a job that timed out as cancelled, which would stop `publish`.

In `.github/workflows/upstream-refresh.yml`, `publish` still runs when the `rederive` job fails, and then it holds only the `toolchain` candidate.
It does not run when the `refresh` or `scope-guard` job failed, or when the run was cancelled.

If the toolchain guard or the re-derivation did not pass, `scripts/ci/upstream-refresh-publish.sh` stops before any GitHub call for that kind.
The tracking issue and the audit comment then show the host command for that candidate:

```bash
./scripts/publish-upstream-refresh-pr.sh --run-id <run id> --candidate toolchain
```

The command recreates the candidate on the host and compares the patch digest.
It reuses the Debian snapshot from the candidate patch and the start time of the run.
Thus a publication on a later UTC day still recreates the same patch.
Other upstream changes after the run, for example a new image digest, still cause a mismatch.
Then start a new run and publish that run.

This command gives the refresh PR the full PR shape budget on first publication (`--shape-margin 1.0` and `--full-shape-budget`). The candidate identity checks fix its content, so no review fix can grow it.

`publish` also fails closed if GitHub drops the mode of a changed executable file, because the tree check then fails. Publish such a candidate on the host.

The provider scope guard allows only these changes:

- Provider version `ARG` lines and SHA-256 assignments in `runtime/container/Dockerfile`, goose included
- The pinned Gemini CLI version line in `runtime/container/providers/package.json`
- The Gemini CLI entry in `runtime/container/providers/package-lock.json`
- The version stamp and source tag in the header of `tests/fixtures/codex-subcommands.txt`, and its new command names
- The version stamp of each `tests/fixtures/flags/<id>.txt`, and its option lines
- The `[flags]` lists in `adapters/<id>/adapter.toml`, and `internal/providerpolicy/adapters_gen.go`
- The pins in `runtime/container/providers-uncertified/package.json` and `package-lock.json`

A change to any other Gemini lockfile package, for example a new transitive dependency, fails the guard (`internal/metadatautil/upstream_refresh_scope_guard.go`).

### Provider tree check

The last three items and the new Codex command names need the tree check (`internal/metadatautil/upstream_refresh_provider_tree.go`).
The guard applies the patch to the base commit in a private index, and compares the two trees:

- Each adapter manifest must equal the reconcile edit of its base text.
  That edit adds each new option to `deny`, and removes each option that left the help from `allow`.
  It also adds each new command to the end of `deny_commands`, and removes from `subcommands` only a command that it adds there.
- The Codex command fixture must keep each name, and can add at most 10 names of at most 64 bytes.
  A set in `internal/providerpolicy/codex.go` or the new `deny_commands` must name each new name.
- The new policy must refuse each new option of a fixture in each form.
  It must refuse each new command in each command position.
  It must not refuse an option that it accepted before.
  An option that the manifest lists in `allow` before the help shows it holds the PR.
- `internal/providerpolicy/adapters_gen.go` must be the rendering of the new manifests.
- The uncertified npm tree keeps its package list and its other fields, `hasInstallScript` included.
  A moved entry changes only its version, its registry tarball, its `sha512` integrity, and the versions that it names.
  Each pin moves to a newer release.

A new option or command is thus safe by default: the provider policy refuses it until a person allows it.

`publish` arms no auto-merge (`scripts/ci/upstream-refresh-publish.sh`).
If the guard passes, it leaves the PR for `bot-merge.yml`, which runs the guard again.
Every provider waits for `cooloff_hours = 48` in [`policy/provider-bumps.toml`](../policy/provider-bumps.toml) before a bump is eligible.

The `refresh` job creates the `needs-human-review` label, because the App token cannot create labels.
If the guard fails, `publish` adds the `needs-human-review` label (`scripts/ci/upstream-refresh-publish.sh`).
Bot merge runs the guard of `main` again, so it sets aside a label that only the App added.
A person who adds the label holds the PR.
`publish` opens a `toolchain` PR only when its guard and its re-derivation passed, so the PR has no label.
Its PR body and the audit comment list each pin line it changes, the old line and then the new line.

The toolchain scope guard applies the patch to the base commit in a private index.
Then it compares each changed file of the new tree with the base tree.
It allows only an edit in place of a regular file, with the same mode and the same number of lines.
Each changed line must stay a pin line of the same key.
That key must appear once in the file.
Some pin lines change only with another pin line of the same file:

- A Go, Hadolint, `rustup-init`, `actionlint`, or `zizmor` SHA-256 line changes only with its version line.
- An OpenSSL or CA certificate package path changes only with `DEBIAN_SNAPSHOT`.
- An OpenSSL or CA certificate SHA-256 line changes only with its package path.

It allows only these files and pin lines:

- `go.mod`: the `go` and `toolchain` lines
- `policy/tool-pins.toml`: `cosign`, `buildx`, `syft`, `buildkit`, `qemu`, and the `actionlint` and `zizmor` version and SHA-256 lines
- `runtime/container/Dockerfile`: `NODE_BASE_IMAGE`, `RUST_TOOLCHAIN_IMAGE`, `GO_VERSION`, the two Go SHA-256 lines, and `RUST_VERSION`
- `tools/validator/Dockerfile`: `VALIDATOR_BASE_IMAGE`, the Go and Rust lines of the runtime Dockerfile, and the Hadolint, `deadcode`, and `rustup` pins
- `runtime/container/debian-bootstrap.env`: the snapshot, and the path and SHA-256 lines of the OpenSSL and CA certificate packages
- `runtime/container/rust/Cargo.toml`: `rust-version`
- `runtime/container/rust/rust-toolchain.toml`: `channel`
- `scripts/ci/build-validator-image.sh`: the default `BUILDKIT_IMAGE`
- `scripts/check-dead-code.sh`: `DEADCODE_VERSION`

An image pin keeps its repository and its tag, and only its digest changes.
The Rust and QEMU images are the exception: their tag carries the version.
A version or a snapshot does not move back.
Any other change fails the guard, for example a `.github/workflows/` change, a new file, or an edit to a `RUN` line.
A release that moves a version back, for example a backport, fails the guard, so a person publishes it from a host.

The guard cannot tell a real digest or checksum from a false one.
So a change of the digest alone, and any other value, publishes only when the re-derivation got the same value.

`publish` posts an audit comment on the tracking issue.
The comment lists each PR, its commit, the merge decision, the cool-off policy, and the bumped versions.

### Writer push to a bump branch

`branch-writers` excludes `codex/upstream-refresh-*`, so a repository writer can push to a bump branch.
`publish` arms no auto-merge, so that push alone merges nothing.
`bot-merge.yml` holds a bump PR until a ruleset keeps writers off its branch.

### Upstream refresh administrator steps

`publish` skips with a notice until an administrator does these steps:

1. Create a GitHub App with `Contents: write` and `Pull requests: write`.
   Install it on this repository only.
2. Add two secrets to the `upstream-refresh` environment:
   `WORKCELL_UPSTREAM_REFRESH_APP_CLIENT_ID` and `WORKCELL_UPSTREAM_REFRESH_APP_PRIVATE_KEY`.
3. Set `upstream_refresh_app_id` under `[branch_review]` in `policy/github-hosted-controls.toml` to the App ID.

The App is not on the review bypass list of the `main` ruleset until step 1 of [Bot merge administrator steps](#bot-merge-administrator-steps).
The hosted-controls audit permits these two secrets and no others in this environment.
On the review ruleset, the audit allows at most one bypass actor, and only this App.

An operator can still use `./scripts/publish-upstream-refresh-pr.sh --candidate <kind>` for host publication.
The default kind is `toolchain`.

The candidate artifact and issue are operator signals.
They are not integrity evidence.
The `publish` job proves candidate identity again before it writes.

The scope guard accepts a lockfile change only when it edits two places.
The first place is the `version`, `resolved`, and `integrity` lines of the `node_modules/@google/gemini-cli` entry.
The second place is the root `@google/gemini-cli` pin.
The `resolved` URL must be on `registry.npmjs.org` and must name the same version.
Any other lockfile change is out of scope, including an added or removed package.

## Claude mention

`claude-mention.yml` runs `anthropics/claude-code-action` when the repository owner writes `@claude`.
It starts on a new issue or a new comment on an issue or a PR.
An edit does not start it.
It has no PR review trigger. GitHub runs a review event from the PR merge ref, not from `main`.

The job gate compares numeric account IDs, not logins.
The event author, the event sender, and the run actor must be account `22666538` (`omkhar`).
The first step looks up the account ID of the actor that started or reran the run.
Thus another account, a bot, or the reply of the Claude App cannot start the action.

On a PR, the owner must have opened the PR from this repository.
The gate checks the PR author, and a second step checks the author and head repository through the REST API.
The action reads the PR head, so fork or bot content must not reach it with the secret.

The action runs in answer-only mode.
Its tool deny list removes Bash, file edits, and web access.
It also denies reads of `/proc`, the runner temporary directory, Claude Code state, and `.git`.
`/tmp/github-images` stays readable, so Claude can see images in comments.
The `claude_args` input of `.github/workflows/claude-mention.yml` holds this list.

The job token is read-only. The action writes with the Claude GitHub App token that it gets through OIDC.

`internal/metadatautil/claude_mention.go` pins the parsed workflow to a reviewed digest.
The digest ignores comments and the action commit, so a pin bump keeps it.
Only `.github/workflows/claude-mention.yml` can name the action, its secret, or its environment, in any case.
Another workflow cannot choose its environment by an expression.
It also cannot read the secrets context by a computed index or as a whole, for example `toJSON(secrets)`.
`check-pinned-inputs` runs these checks on PRs to `main`.

These checks do not cover a branch that does not merge to `main`.
The environment rule keeps the secret on `main`, so set it as step 5 says.

Text from other people in the thread is still model input.
It can change the answer, but it cannot run a command or change a file.

### Mention failure output

The action hides Claude's output, because that output can hold what Claude read.
When Claude stops with an error, the step `Show why Claude failed` prints four fields of the final result.
They are the HTTP status, the subtype, the terminal reason, and the stop reason.
The step prints only numbers and short lowercase codes, never the text of the result.
A status of 401 means the API rejected `CLAUDE_CODE_OAUTH_TOKEN`. Replace the token as steps 5 and 6 below say.

### Claude mention administrator steps

The owner set up the workflow with these steps. Repeat them to reinstall it or to bump the action pin.

1. Run `gh api repos/anthropics/claude-code-action/commits/v1 --jq .sha`.
2. Put that SHA in the `uses:` line of `.github/workflows/claude-mention.yml`.
3. Add the row for that SHA to `tests/fixtures/actions/inputs.tsv`.
4. Install the Claude GitHub App on this repository only.
5. Create the `claude-mention` environment with no required reviewers. Set its deployment branches to `main` only.
6. Add the `CLAUDE_CODE_OAUTH_TOKEN` secret to that environment only.

`claude setup-token` creates the OAuth token.
`gh secret set CLAUDE_CODE_OAUTH_TOKEN --env claude-mention -R omkhar/workcell` sets it from a hidden prompt.
`check-workflow-refs` fails without the row of step 3.
`internal/metadatautil/workflow_refs.go` reads `tests/fixtures/actions/inputs.tsv` for that check.
The hosted-controls audit does not check the `claude-mention` environment.

## Action and tool pins

Use a full commit SHA for each GitHub Action reference.
List each publisher in [`policy/allowed-actions.toml`](../policy/allowed-actions.toml) before you use its action.

A full commit SHA fixes the selected action version.
The allowlist limits the action publishers.
A new publisher requires a reviewed policy change.

[`policy/tool-pins.toml`](../policy/tool-pins.toml) is the only copy of the reviewed CI and release tool pins.
No workflow holds a tool pin value.
Each job that uses a tool pin runs `scripts/ci/load-tool-pins.sh` as a step with `id: pins`.
That step runs right after the checkout, as the second step of the job, so no earlier step can change its environment.
The loader reads the policy file of the checked-out commit, and it stops on any line, key, or value that it does not expect.

A step binds each pin as `${{ steps.pins.outputs.<key> }}`, and only in its `with:` or `env:` keys.
A `run:` script reads a pin from its environment, never from an expression.
`check-pinned-inputs` runs these checks from `internal/metadatautil/pinnedinputs_toolpins.go` on every workflow:

- It rejects a tool pin value or a tool image name written inline in a workflow.
- It rejects a pins step that does not run exactly `scripts/ci/load-tool-pins.sh`, or that sets `if:` or `continue-on-error:`.
- It rejects `BASH_ENV`, `ENV`, `BASH_FUNC_` and `LD_` names, `PATH`, and `GITHUB_` or `RUNNER_` names in the workflow or job env of a pins job.
- It rejects a YAML merge key (`<<`) in any workflow, job, or step env, and an env given as a YAML alias or an expression.
- It rejects a binding to an unknown key, and a pin variable bound to the wrong key.
- It rejects a step that binds a pin and runs with `always()`, `cancelled()`, `failure()`, or a negated `success()`.
- It requires the BuildKit image to name `moby/buildkit` and the QEMU image to name `tonistiigi/binfmt`, with no registry host, as `scripts/ci/load-tool-pins.sh` does.
- It requires the loader output to equal its own parse of the policy file.

`scripts/update-upstream-pins.sh` writes a tool pin bump to `policy/tool-pins.toml` only.
A tool pin bump does not change a file under `.github/workflows/`.

## Dependabot follow-up

A Dependabot bump of a GitHub Action changes a `uses:` pin.
The new pin has no row in `tests/fixtures/actions/inputs.tsv`, so `check-workflow-refs` fails with `uses-not-cached` (`internal/metadatautil/workflow_refs.go`).

`dependabot-follow-up.yml` runs on each Dependabot PR to `main` that changes a workflow file.
It checks out the PR base commit and the bump commit in different directories.
It runs `workcell-citools` from the base checkout, which is reviewed `main`.
The bump checkout is only input: the job runs no script from it.
The job has `contents: read`, no secrets, and checkouts that keep no credential.
It pushes nothing.

The job runs three commands on the bump checkout:

- `refresh-action-inputs`, which fetches `action.yml` only for a pin with no row
- `refresh-action-inputs --verify`, which checks the new table against the base
- `fixture-patch`, which writes a patch of `tests/fixtures/actions/inputs.tsv` and no other file

`fixture-patch` fails if the table changed but the patch is empty (`internal/metadatautil/fixture_patch_test.go`).
If the patch is not empty, the job uploads it as the `dependabot-follow-up` artifact, which holds one file, `inputs.patch`.
The job then passes, and its summary says that a patch waits on the branch.
The job is not a required check, but `Validate repository` fails on the stale table until the patch is on the branch.
The job fails only on an error, such as a fetch failure or a table that `--verify` rejects (`.github/workflows/dependabot-follow-up.yml`).

`--verify BASE ROOT` passes only when each pin in the `ROOT` workflows has one row, in order.
A pin with a `BASE` row keeps it byte for byte; any other pin must be new.
Its row must match the `action.yml` at that commit, which `--verify` fetches again (`internal/metadatautil/action_inputs_refresh_test.go`).

### Daily Dependabot check

The daily Dependabot check applies the patch with no new credential.
It is the fallback when [Dependabot inputs](#dependabot-inputs) leaves a PR.

Run these steps for each open Dependabot PR whose `Validate repository` check is red.
Every command runs from a clean checkout of `origin/main` at `MAIN`.
No command runs a script, a hook, or a build from the bump tree.

A relative `core.hooksPath`, such as `.githooks`, would run the hooks of the worktree.
So each `git` command that can run a hook sets `core.hooksPath=/dev/null`.
If a check prints an unexpected line or exits with an error, stop and report the PR to the maintainer.

Step 1: Read the PR.
The author must be `dependabot[bot]`.
The branch must start with `dependabot/github_actions/`.
Every commit author must be `dependabot[bot]`.

```bash
gh api "repos/omkhar/workcell/pulls/${PR}" --jq '.user.login, .head.ref, .head.sha, .head.repo.full_name'
gh api "repos/omkhar/workcell/pulls/${PR}/commits" --jq '[.[].author.login] | unique | join(",")'
```

Set `BRANCH` and `HEAD_SHA` from the output; the repository must be `omkhar/workcell`.

Step 2: Check that the bump changes only `uses:` pins in workflow files.
Each of the last three commands must print nothing.

```bash
git -C "${MAIN}" fetch origin main "refs/heads/${BRANCH}"
BASE_SHA="$(git -C "${MAIN}" merge-base origin/main "${HEAD_SHA}")"
git -C "${MAIN}" diff --no-renames --summary "${BASE_SHA}" "${HEAD_SHA}"
git -C "${MAIN}" diff --no-renames --name-only "${BASE_SHA}" "${HEAD_SHA}" | grep -Ev '^\.github/workflows/[^/]+\.ya?ml$'
git -C "${MAIN}" diff --no-renames -U0 "${BASE_SHA}" "${HEAD_SHA}" | grep -E '^[-+]' | grep -Ev '^(\+\+\+|---) ' | grep -Ev '^[-+] *(- )?uses: [^ ]+@[0-9a-f]{40}( # [^ ]+)?$'
```

Step 3: Find the follow-up run for that exact commit, and download its artifact into an empty directory.
If `RUN_ID` is empty, the run for that commit has not passed yet, so try again at the next check.
If the run has no `dependabot-follow-up` artifact, the bump needs no patch.
The `find` command must print one line, `f inputs.patch`.

```bash
RUN_ID="$(gh run list --repo omkhar/workcell --workflow dependabot-follow-up.yml --event pull_request --commit "${HEAD_SHA}" --status success --json databaseId,headSha --jq "map(select(.headSha == \"${HEAD_SHA}\"))[0].databaseId")"
DL="$(mktemp -d)"
gh run download "${RUN_ID}" --repo omkhar/workcell --name dependabot-follow-up --dir "${DL}"
find "${DL}" -mindepth 1 -printf '%y %P\n'
```

Step 4: Apply the patch in new worktrees of the bump and of its base.
`--numstat` must print one line: two numbers and `tests/fixtures/actions/inputs.tsv`.
`--summary` must print nothing.
`status` must print one line, `M  tests/fixtures/actions/inputs.tsv`.

```bash
WT="$(mktemp -d)"
git -C "${MAIN}" -c core.hooksPath=/dev/null worktree add --detach "${WT}/bump" "${HEAD_SHA}"
git -C "${MAIN}" -c core.hooksPath=/dev/null worktree add --detach "${WT}/base" "${BASE_SHA}"
git -C "${WT}/bump" apply --numstat "${DL}/inputs.patch"
git -C "${WT}/bump" apply --summary "${DL}/inputs.patch"
git -C "${WT}/bump" apply --index "${DL}/inputs.patch"
git -C "${WT}/bump" status --porcelain
```

Step 5: Verify the rows with the tools from `MAIN`.
It must exit with status 0.

```bash
(cd "${MAIN}" && go run ./cmd/workcell-citools refresh-action-inputs --verify "${WT}/base" "${WT}/bump")
```

Step 6: Sign the commit and push it to the bump branch.
Do not force the push. If the branch moved since step 1, Git turns the push down.

```bash
git -C "${WT}/bump" -c core.hooksPath=/dev/null commit --no-verify -S \
  -m ".f Add action input rows for the pins that Dependabot PR #${PR} bumps (the new pins had no rows, so check-workflow-refs failed with uses-not-cached; refresh-action-inputs --verify passes against ${BASE_SHA})" \
  -m "Co-Authored-By: Claude <noreply@anthropic.com>"
git -C "${WT}/bump" -c core.hooksPath=/dev/null push --no-verify origin "HEAD:refs/heads/${BRANCH}"
git -C "${MAIN}" worktree remove --force "${WT}/bump"
git -C "${MAIN}" worktree remove --force "${WT}/base"
```

The push starts CI again, and the next follow-up run and `Validate repository` pass.
After a commit that Dependabot did not write, Dependabot stops rebasing the branch.
To rebase it, comment `@dependabot recreate`, and the check applies the next patch.

The job does not push: a `GITHUB_TOKEN` push starts no CI, and an App token needs a ruleset bypass.

## Dependabot inputs

`dependabot-inputs.yml` runs `workcell-citools dependabot-inputs` from `main` every hour, in the `upstream-refresh` environment (`internal/metadatautil/dependabot_inputs.go`).
It reads with the job token and writes only with an App token that has `contents: write` alone.
It reads each bump branch only as data, and the run summary lists each action bump and its result.

It checks each open `dependabot[bot]` PR on a `dependabot/github_actions/` branch of this repository, in this order:

1. Each commit has a `valid` signature, one parent, `dependabot[bot]` as author, and `web-flow` as committer.
2. The change from the merge base edits only `uses:` pins of workflow files in place.
   Each removed pin has an added pin of the same action.
3. In a private worktree of the head, it runs the [Dependabot follow-up](#dependabot-follow-up) commands from `main`.

If the table changed, it commits the table alone with `createCommitOnBranch` and `expectedHeadOid`, so GitHub signs it on the checked head.
A PR that fails a check keeps its branch, and its result says why (`internal/metadatautil/dependabot_inputs_test.go`).

After the App commit, the first check leaves the PR, and Dependabot no longer rebases the branch.
To start again, comment `@dependabot recreate`.

The App commit starts CI as the App.
So the bumped actions run with the permissions that each job declares, as after a person's push.
The `pull_request` workflows use no secret.
A person still reviews and merges each action bump, because the App has no Workflows permission.

An administrator must let the App write `dependabot/**/*` branches; this repository does not change rulesets.
GitHub matches `refs/heads/dependabot/**` only one level below `dependabot/`, and Dependabot names its branches deeper, so both patterns end in `/**/*`.
Add `refs/heads/dependabot/**/*` to the `exclude` list of `branch-writers` (26765625), and add this ruleset:

```json
{"name": "dependabot-writers", "target": "branch", "enforcement": "active", "conditions": {"ref_name": {"include": ["refs/heads/dependabot/**/*"], "exclude": []}}, "rules": [{"type": "creation"}, {"type": "update"}, {"type": "deletion"}], "bypass_actors": [{"actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "always"}, {"actor_id": 29110, "actor_type": "Integration", "bypass_mode": "always"}, {"actor_id": 5150266, "actor_type": "Integration", "bypass_mode": "always"}]}
```

Until then, GitHub turns the commit down, and the daily Dependabot check applies the patch.

## Bot merge

`bot-merge.yml` runs `workcell-citools bot-merge` from `main` every 20 minutes, in the `upstream-refresh` environment (`internal/metadatautil/bot_merge.go`).
It writes only with the App token, and holds a PR on any doubt.

It merges a PR of `dependabot[bot]` (user 49699333) or `workcell-upstream-refresh[bot]` (user 336560412) only when all of these hold:

- The PR is open, ready, based on `main`, from a branch of this repository named for its bot, and not labeled `needs-human-review`.
  A refresh PR can carry that label when each label event of it came from the App, because the scope check below runs again.
- A ruleset pinned in `bot_merge_rulesets` of `policy/github-hosted-controls.toml` guards the branch, since GitHub signs writers' API commits too.
  It is active and its update rule refuses fetch and merge (`internal/metadatautil/bot_merge.go`).
  It is older than the PR, or older than the last force push of the bot that opened the PR.
  The latest completed audit of `main` passed on its head since that ruleset changed (`internal/metadatautil/hostedcontrols_audit_gate.go`).
- Each commit has a `valid` signature. A one-parent commit has the bot as author and `web-flow` (user 19864447) as committer.
  Each merge is the clean `git merge-tree` result of a parent and a commit of `main`.
- The change from the merge base passes the provider or toolchain scope guard, or the Dependabot rules.
- Each release that a Dependabot PR moves to is older than the cool-off of 7 days.
  This is the `cooldown` of `.github/dependabot.yml`, and a test keeps the two equal.
- No latest review requests changes, no review thread is open, and the checks pass, when read and again before the merge.
- Each required check is a job that passed, and no job, other check run, or status failed or still runs.
  A job counts in the latest run of a `pull_request` or `pull_request_target` workflow on `main` for this PR alone.
  A cancelled latest run waits.
  The run reads its workflow from `main`, since the scope holds a change to `.github/workflows/`.
  A branch that another PR used, or a PR whose base changed, holds; a check run of GitHub Actions (app 15368) does not count.

The Dependabot rules allow a newer module release in a `require` of `go.mod`, its `go.sum` lines, or a newer image `ARG` in the two Dockerfiles.
They also allow a bump of the `tools/markdownlint` npm tree.
A PR that changes `.github/workflows/`, such as an action bump, waits for a person, as the App lacks the Workflows permission.
A PR behind `main` gets a branch update; otherwise the job merges the checked head, one PR a run.

Dependabot opens a version update only after its cooldown, but it opens a security update at once.
So bot merge reads the release time of each moved Go module and npm package (`internal/metadatautil/bot_merge_cooloff.go`).
It reads the Go module proxy and the npm registry.
A PR waits until its newest release is 7 days old, and then merges with no person.
A PR also waits when a release time cannot be read.

The npm registry sets the release time at publication.
The Go module proxy gives the commit time, which the module author sets.
Dependabot reads the same time for its own cooldown.
Dependabot has no security updates for images, so an image bump comes only on its schedule.
Bot merge does not read the age of an image.

Bot merge reads the markdownlint tree as JSON (`internal/metadatautil/bot_merge_npm.go`).
Its `package.json` may move only its exact direct pins, and only up.
The lockfile root and pinned entries must match them.
Each new or moved package must come as the registry tarball of that package, with a `sha512` integrity.
It may not add an install script or go back a version.

Bot merge does not merge a Dependabot bump of the provider CLI tree under `runtime/container/providers`.
That bump cannot restamp or reconcile the flag and env fixtures, so its checks fail.
The `provider` refresh moves the same pin after its 48-hour cool-off, before the 7-day Dependabot cooldown ends.
Bot merge merges that refresh, and Dependabot then closes its own PR as no longer needed, so no person takes part.

`tools/markdownlint/package.json` is the one markdownlint pin.
The validator image and the dev-tools installer read the version from that tree.

### Bot merge administrator steps

Bot merge holds each PR until steps 2 and 3, and GitHub refuses App merges until step 1 (`internal/metadatautil/bot_merge.go`).

1. On `main-review` (14248109), add this bypass actor:
   `{"actor_id": 5150266, "actor_type": "Integration", "bypass_mode": "pull_request"}`.
   The bypass skips the whole pull request rule, so the job checks reviews and threads itself.
2. Create the rulesets that `bot_merge_rulesets` in `policy/github-hosted-controls.toml` describes.
3. Pin their IDs there in a PR; the hosted-controls audit then checks each one.
   Bot merge waits until that audit passes on the head of `main`.

Bot merge also holds a PR opened before the last change of its branch ruleset.
To release that PR, comment `@dependabot recreate` on it.
The force push of Dependabot then comes after the ruleset change, so bot merge checks the PR again.
The push must come at least 10 minutes after that change.

## Validator identity

`ci.yml` and `docs.yml` run the validator as the caller UID and GID.
They use separate writable home, cache, and temporary roots.
The launcher creates an isolated home if the caller has no passwd entry.
Each validator lane in `ci.yml` and `docs.yml` also mounts a synthesized `/etc/passwd` record for that UID, and `scripts/build-and-test.sh --docker` does the same.
`scripts/ci/lib/validator-passwd.sh` writes the record.
A UID with no record breaks each tool that resolves the invoking user, such as `ssh-keygen`.
The `Validate repository` step in `release.yml` uses the same lane, `scripts/ci/run-validate-in-validator.sh`, and thus the same record.

The mirrored local jobs are under `scripts/ci/`.
Workflow YAML controls events, permissions, runners, and hosted-only steps.
The local scripts contain the shared job logic.

## Hosted controls

Some release controls are outside Git:

- branch and tag rulesets
- the `release` environment
- the `hosted-controls-audit` environment
- the `upstream-refresh` environment
- repository variables for attestation policy

`scripts/verify-github-hosted-controls.sh` compares those controls with
[`policy/github-hosted-controls.toml`](../policy/github-hosted-controls.toml).

The canonical repository requires these variable values:

- `WORKCELL_RELEASE_NO_ATTEST=false`
- `WORKCELL_ENABLE_PRIVATE_GITHUB_ATTESTATIONS=false`

The release workflow does not read those variables.
It pins the attestation decision in versioned source.
A variable change alone cannot make a release without attestations.
The hosted-control policy still audits both values.

The release environment permits the `main` branch only.
It has no secret or variable content and no administrator bypass.

### Bot merge rulesets

`bot_merge_rulesets` in `policy/github-hosted-controls.toml` pins the rulesets that guard the bot branches.
The bot-merge job holds a bot PR unless a pinned ruleset makes the creation and update rules of its branch.
GitHub hides bypass actors from that job's token, so the audit in `internal/metadatautil/hostedcontrols_verify.go` checks each pinned ruleset.
Each one must be active, include only its branch pattern, and have creation, update, and deletion rules.
Its update rule must not allow fetch and merge, and its bypass actors must match the policy exactly.

Bot merge trusts a pin only once the latest completed audit run of `main` passed on its head and started after the ruleset last changed.
`internal/metadatautil/hostedcontrols_audit_gate.go` reads only push, schedule, and dispatch runs, which a PR cannot start.

An administrator sets them up in this order:

1. Create this ruleset, for the upstream-refresh App branches:

   ```json
   {"name": "upstream-refresh-writers", "target": "branch", "enforcement": "active", "conditions": {"ref_name": {"include": ["refs/heads/codex/upstream-refresh-*"], "exclude": []}}, "rules": [{"type": "creation"}, {"type": "update"}, {"type": "deletion"}], "bypass_actors": [{"actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "always"}, {"actor_id": 5150266, "actor_type": "Integration", "bypass_mode": "always"}]}
   ```

2. Create `dependabot-writers` and change `branch-writers` as [Dependabot inputs](#dependabot-inputs) shows.
3. Pin each new ruleset ID in `ids` in a PR.

## Public and private repositories

The `hosted-controls-audit` environment requires `WORKCELL_HOSTED_CONTROLS_TOKEN`.
This requirement applies to public and private repositories.
Private code scans and SARIF uploads depend on the GitHub plan.

The public repository creates GitHub attestations.
The canonical workflow stops for a private repository.
A private repository needs a reviewed workflow change, a policy change, and plan support.

## Deliberate omissions

Workcell does not use these workflow features:

- general-purpose `pull_request_target` automation
- ambient personal-access-token credentials
- a hosted claim for the strict Colima boundary
- unrelated stale-issue automation

`pr-base-policy.yml` is the only `pull_request_target` exception.
It uses trusted base-branch code and reads PR metadata only.
It does not check out repository content or use an external action.

`internal/metadatautil/pinnedinputs_workflows.go` holds it to that shape.
Each level allows only the reviewed keys. A run line may only echo fixed text
or exit. An expression may read only the workflow name, the PR number, base
branch and draft flag, and the job env.
`internal/metadatautil/pinnedinputs_workflows.go` refuses secrets,
`github.token`, YAML anchors, a job environment or container, and any other
runner or shell.
