# Host Expansion Readiness

This page records the Phase 12 host-readiness gate. It also defines the Phase
13 host promotion gate. It does not change operator support.

Use
[`policy/host-support-matrix.tsv`](../policy/host-support-matrix.tsv) for each
support decision. Use [Support Tiers and Status Terms](support-tiers.md) for
the permitted values.

## Support Fields

The host-support matrix keeps these decisions separate:

- `target_assurance_class` defines the assurance class.
- `status` defines the support status.
- `launch` controls operator launch.
- `evidence` defines the required evidence.
- `validation_lane` names a validation path when one exists.

## Evidence Lanes

Phase 12 keeps these evidence lanes separate:

- `CI-proven` evidence uses deterministic repository validation on GitHub.
- `locally mirrored` evidence uses a lane with `local_mode=mirrored` on the selected host.
- `certification-only` evidence uses live certification for the exact matrix row.

The `evidence` field does not record every Phase 12 lane. CI-proven and locally
mirrored deterministic checks use `repo-required`. Live-host certification uses
`certification-only`. `manual-only` requires recorded manual verification. `none`
makes no evidence claim.

The word `candidate` is a phase label. It is not a matrix value. Read the
complete matrix row before you make a support decision.

## Phase 12 Terms

Phase 12 uses these planning terms. The terms do not replace matrix values.

| Term | Meaning |
|---|---|
| `strict` | The target must keep the dedicated VM and container boundary. |
| `compat` | The target has lower assurance and needs explicit diagnostics and rollback. |
| `preview` | The target has limited evaluation and no operator support claim. |
| `certification candidate` | The implementation needs live certification. |
| `experimental` | The work is an investigation or prototype. |
| `unsupported` | Workcell blocks operator launch by default. |

Linux amd64, Linux arm64, Raspberry Pi, Windows WSL2, and native Windows are
separate host tracks. Each track needs its own package, runtime, boundary, and
live-host evidence.

Each track also needs install, update, uninstall, rollback, and support-bundle
procedures.

- Linux `amd64` and Linux `arm64` need separate package, runtime, kernel,
  cgroup, and lifecycle prerequisites.
- Raspberry Pi needs memory, disk I/O, SD-card reliability, kernel, and
  workload-limit checks.
- Windows WSL2 needs filesystem, path translation, WSL and Docker integration,
  credential isolation, packaging, and endpoint controls.
- Native Windows needs separate process, filesystem, credential, packaging,
  and endpoint-control prerequisites.

## Phase 13 Scope

Phase 13 will evaluate one Linux amd64 `local_compat` combination. Docker
Desktop is the candidate `target_provider`. The phase must select one exact
distribution, distribution version, and Docker Desktop version. The repository
has not made those selections.

The Linux amd64 Docker Desktop row stays `unsupported`, `blocked`, and
`evidence=none`. A different runtime requires a new target-provider
implementation and an exact matrix row.

The `docker-engine` target provider is such a runtime: rootful Docker Engine on
the Linux host kernel. Its Linux amd64 and arm64 rows are `preview-only` and
`blocked`. It prints a dry-run plan and a `--doctor` boundary only. Its
promotion follows the gate below, with the selected Docker Engine version in
place of the Docker Desktop version.

The Phase 12 gate also applies to a future Windows promotion. All Windows rows
stay `unsupported`, `blocked`, and `evidence=none`.

Phase 13 does not change Linux `strict` support. Linux `strict` support needs
an equivalent boundary with a dedicated VM and container.

## Promotion Gate

One promotion change must include all these items:

- Replace the applicable wildcard row with the exact host and target row.
- Add fail-closed launch behavior and clear diagnostics.
- Add a fail-closed gate for the selected Docker Desktop version.
- Add install, update, uninstall, rollback, and support-bundle procedures.
- Add deterministic repository tests for the selected row.
- Add negative tests for all unsupported combinations.
- Complete live certification on a real operator host.
- Update operator, support, and validation documents with the same claim.

The certification record must identify the exact matrix row and Docker Desktop
version. It must record the Workcell commit SHA, worktree dirty state, host
kernel, and cgroup mode. It must also record Docker security features, the
command, the UTC timestamp, and cleanup status.

The live certification must test the host and target that the exact matrix row
names. It must also test the selected Docker Desktop version. The rollback must
disable or remove the new path. Regression tests must protect the current
supported paths.

## Fail-Closed Behavior

Workcell must find the row that matches the detected host and selected target.
It must block launch unless that row has `status=supported` and
`launch=allowed`. Workcell must not select a different target automatically.

`workcell --doctor` and `workcell --inspect` must show the detected host, the
selected target, and the complete support decision. If `launch=blocked`, both
commands must give the reason. `workcell --doctor` must give the recommended
action.

Use [Diagnostics and the Support Matrix](diagnostics-and-support-matrix.md) for
the exact diagnostic fields.

## Review Gate

Reviewers must reject a support claim that exceeds its evidence. Repository
tests do not replace live certification. A validation host is not an operator
host.

Use [Runtime Target Expansion](runtime-target-expansion-plan.md) for the
program rules. Use [Runtime Target Phase Record](runtime-target-phase-plan.md)
for the phase sequence.
