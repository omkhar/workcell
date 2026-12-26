# Contributing to Workcell

## Build and test

You need the Go version that `go.mod` names (`go 1.27.0`). Then run these three
commands from a shell:

    git clone https://github.com/omkhar/workcell
    cd workcell
    go build -o bin/workcell ./cmd/workcell
    scripts/check.sh

The build prints nothing when it works. `bin/` is git-ignored. The gate is the
test: it checks formatting, file names and size budgets, runs `go vet`, builds,
and runs the unit tests. Output from a fresh clone, on a machine with no
`/dev/kvm`, cut to the lines that matter:

    Budgets:
      product code                10584 / 15000
      ...
    GATE NOTE: no hypervisor here; the VM suite is deferred to hosted CI
    ...
    GATE PASS in 43s

Hosted CI and a machine with `/dev/kvm` also run the VM suite, the `escape/`
tests. CI runs the same command.

On macOS the gate runs only the tree checks unless `GATE_MACOS=1` is set. That
path was not run when this file was written.

## What lands

Every change reaches `main` through a pull request, with signed commits and a
green `gate`. A design decision counts as accepted only when its file is in
`docs/adr/accepted/`.

## How a change is proven

- Prove behaviour by running it.
- Invariants are proven only by `escape/` tests: black-box, on a real VM.
  Each one must first fail against the `control` adapter.
- Unit tests cover pure logic only. A bug fix ships with one regression
  test at the lowest level that reproduces it.
- No test reads this repository's own source, scripts, workflows or docs as
  text and asserts on it.

## Review and sunset

- Review and fix until two rounds in a row find nothing. A finding counts only if it
  names an invariant ID, an in-scope attacker (`docs/threat-model.md`) and
  concrete steps to reproduce.
- A new check, rule or option must replace an existing one, or cite a defect
  that escaped to a user.

## Size budgets

The limits are in section 2 of `scripts/check.sh`, which enforces them.

## Reporting a weakness

Report it privately, as `SECURITY.md` says. This repository is public, so a
weakness never goes into an issue, pull request, branch name, commit or log.
