# Security Invariants

These invariants define the safe path. Repository priorities apply only after
Workcell satisfies these constraints.

## 1. Host secrets stay outside the default trust boundary

The managed path does not pass these host resources to the runtime:

- home directories
- keychains and browser profiles
- Git credential helpers
- `docker.sock`
- SSH, GPG, and provider agent sockets
- provider state such as `~/.codex`, `~/.claude`, `~/.copilot`,
  `~/.config/github-copilot`, `~/.cache/github-copilot`, and `~/.gemini`

Reusable authentication enters a session only through reviewed injection-policy
inputs.

The Copilot adapter accepts only `copilot_github_token`. It does not use host
Copilot state, `GH_TOKEN`, `GITHUB_TOKEN`, a host keychain, or `gh auth token`.
Workcell gives the token only to the managed Copilot child through the reviewed
temporary handoff. It does not retain the token in mounted provider state or in
the entrypoint environment. See
[Onboarding and Authentication](onboarding-and-auth.md#copilot-token-handoff).

Workcell does not support Antigravity. A future adapter must not use host Google
account state, browser profiles, keychains, home directories, or provider
caches.

## 2. Writes stay inside the intended workspace

The selected workspace is the durable writable mount. Provider homes are
session-local runtime state.

Workcell uses these host staging roots:

- `<cache>/colima/workcell-host-inputs`
- `<cache>/colima/workcell-shadow`

On macOS, `<cache>` is `~/Library/Caches`. On Linux, `<cache>` is
`~/.cache`. The launcher runs with a clean environment, so it does not read
`XDG_CACHE_HOME`.

The managed Colima VM mounts these roots as read-only. These mounts do not give
the runtime durable write access outside the selected workspace. GitHub
publication remains a separate host action.

Colima also mounts its own cache root as read-only in each VM. Colima reads
this root from `XDG_CACHE_HOME`. Its default is `<cache>/colima`, which also
holds the snapshot store and the staging of all sessions. Thus the launcher
sets `XDG_CACHE_HOME` to `<cache>/workcell/colima-xdg` for each `colima`
command. The Colima cache root is then `<cache>/workcell/colima-xdg/colima`.
This root holds only Colima downloads.

The mount validator in `internal/colimautil/colima.go` accepts this exact root
only as a read-only mount. It refuses a writable copy, a parent, a sibling, a
child, and `<cache>/colima`.

The launcher in `scripts/workcell` refuses a symlink in the root path. It also
refuses a workspace that contains the root or is inside it.

A `colima` run without this `XDG_CACHE_HOME` would write a `lima.yaml` that
mounts `<cache>/colima` again. Thus every shell `colima` run goes through
`run_host_colima` or the `workcell_colima` host helper.
`workcell --gc` never removes `<cache>/workcell/colima-xdg`, and recent use of
it does not keep the other stale cache entries. That root also holds the
Colima VM images and, on Linux, the Lima download cache. A VM needs them to
start without network, so `--gc` does not prune them.

Invariant `snapshot-store-host-owned`: `workcell session snapshot` writes to
`<cache>/colima/workcell-snapshots`. No container mounts this store.
Workcell refuses a workspace that contains the store or is inside it.
`scripts/verify-invariants.sh` checks this with dry runs.

Workcell opens the store through no-follow descriptors. It runs git only while
the store path still names the opened directory. It fsyncs the new objects, the
ref, and each directory that gained an entry. It does this before it appends the
audit record.

`workcell session restore` fetches a snapshot by the object id in the signed
`session_snapshot` record, never by a store ref. A store ref that names
another commit does not change what restore applies. A commit that the store
does not hold, or a commit with another tree or parent, stops the restore.
`TestRestoreApplyUsesSignedObjectIDNotStoreRef` in
`internal/sessionctl/restore_test.go` moves the ref and checks this. Restore
runs git in a scratch directory, so it does not read the session clone `.git`.

Snapshots stay until the operator removes them. Workcell does not
prune the store. The command `workcell session delete` does not remove
snapshots. The manual page gives the removal commands.

## 2a. Host path reads go through the hardened primitives

A host path that an operator or a provider controls can change between the
check and the open. `internal/rootio` opens through a verified parent handle
and refuses to follow a symlink.

`scripts/check-hardened-fs.sh` rejects a reference to a raw `os` pathname call
in a trust-boundary package, `testdata` included. A function value counts, because it carries the
same authority as the direct call. `os.Lstat` stays permitted, because it does
not follow the final symlink.

`policy/hardened-fs-baseline.tsv` records the calls that the tree carries
today. A count that does not match its baseline fails
`internal/metadatautil/hardenedfs_check.go`. Replace a call
with the matching `internal/rootio` primitive, then lower the count in the same
change. New code states its
reason at the call with a `// hardened-fs-exempt: <reason>` comment.

The same script also rejects a narrower set of calls in all non-test Go under
`cmd/` and `internal/`, `testdata` included. Go builds a `testdata` package that
other code imports by path. The set is `os.ReadFile`, `os.WriteFile`, `os.Open`,
`os.OpenFile`, `os.Create`, `os.Stat`, `os.RemoveAll` and `filepath.Glob`.
Only `internal/rootio` is exempt. Each failure names the `internal/rootio`
replacement.

`policy/hardened-io-baseline.tsv` records the calls that the tree carries
today, with one reason per row. Each row lists one identity per call.
The identity hashes the enclosing function, the headers of the enclosing `if`,
`for`, `switch`, `select` and `case` statements, and the call text. A new call
needs a reviewed entry, even when it replaces another call in the same file or
moves out of a guarded branch.

`policy/testkit-exec-baseline.tsv` lists the test sites that run a script by
path without `execRetryETXTBSY`. A raw exec runs into ETXTBSY under load.
`internal/testkit/exec_ratchet_test.go` counts these sites. The count may only
go down. A stale-high count also fails, and so does a row above its value at
the merge base with `origin/main`.

## 2b. Workflow bodies reference real scripts and bounded lists

`scripts/check-workflows.sh` runs `check-workflow-refs`. The check fails when a
`run:` body calls a `./scripts` path that does not exist or that has a `..`
component. It fails when a `gh api` call has no `--paginate`. It fails when a
`gh list` call has no `--limit`.

The check also fails when an expansion hides a command word, a `gh` subcommand
or the text of an `eval`. It also fails on an `alias` definition, which can
rename any later command. It reads the program a shell runs from `-c`, a
heredoc or a here-string. It fails when it cannot spell that program, as in
`cat x | bash`. It fails when a `with:` key is not an input of the action.

The check fails when a `uses:` pin has no row in
`tests/fixtures/actions/inputs.tsv`. When a pin changes, replace its row. Write
the input names from the `action.yml` at the new commit, sorted and
comma-separated. `go run ./cmd/workcell-citools refresh-action-inputs .` writes
these rows. It fetches metadata only for a pin that has no row, and it removes
the row of a pin that no workflow uses. With `--check`, it changes nothing and
exits with status 1 when the table is stale
(`internal/metadatautil/action_inputs_refresh.go`).

With `--verify BASE ROOT`, it changes nothing and exits with status 1 unless
each new row matches the `action.yml` at its commit
(`internal/metadatautil/action_inputs_refresh_test.go`).

A testkit case runs each inline jq program against an empty array. A compile
error fails the test.

`policy/workflow-refs-baseline.tsv` records the hits that the tree carries
today. A new hit fails. A row with no hit also fails. Remove a row when you fix
its hit.

## 2c. Shell scripts must not hide a failed tool

Some idioms turn a failed tool into an empty answer, so a gate passes on nothing. They are a `<(` or `>(` process substitution, and a `$(...)`, `|| true`, `|| :` or stderr sent to `/dev/null` on `find`, `git`, `gh`, `docker` or `getent`. A `$(...)` that runs a variable, a quoted path or `eval` counts as one of those tools.

`scripts/check-shell-portability.sh` rejects each idiom in `scripts/` and `runtime/container/` unless the command, or the command after it, captures the status. A `$(...)` that is an argument of a command such as `local` or `[[` cannot be captured that way. A heredoc that the check cannot end fails the check. A command can state its reason with a `# fail-closed: <reason>` comment at its line end or alone on the line before. The comment covers only that command.

Bash never propagates the status of a process substitution, and a `# fail-closed:` comment does not cover one. Only `wait "$!"` after a `done < <(` loop or a `NAME_completed` sentinel captures it. No job in the loop may run in the background before that `wait`. For a sentinel, the producer ends with `&& printf '\0'`. The loop sets the flag to 1 only on that empty record. The next command fails unless the flag is 1.

`policy/shell-fail-open-baseline.tsv` records the hits that the tree carries today. A count that does not match its baseline fails `internal/metadatautil/shellfailopen_check.go`. Repair a hit, then lower the count in the same change.

## 2d. Validators anchor to decoded structure

A validator that reads content and then matches it with `strings.Contains`,
`bytes.Index` or `regexp` can match text in a comment or a string. Use
`ShellInvocations` or a closed decoder instead.

`scripts/check-validator-anchoring.sh` lists every function that matches text
this way. It scans `internal/adapters`, `internal/metadatautil`,
`internal/testkit` and `internal/workcellhardening`, test files included. It does not track where the text came from. A helper that
matches content from its caller is listed too. An import alias or a dot import
does not hide the package. A call through a function value such as
`contains := strings.Contains` counts.

`policy/validator-anchoring-baseline.tsv` holds one row per function: package,
function, an identity per match call, and the reason that the match is safe or
still debt. `internal/metadatautil/validator_anchoring.go` fails a function
with no row. It fails a row whose identities differ,
so a new or a swapped match in a listed function fails too. It fails a row whose
function no longer matches this way. Port a debt row, then delete it in the same
change.

## 2e. Entry scripts run only from their own place in a Workcell tree

A repository entry script finds its helpers from its own path. A copy, a link
or a symlinked directory in another tree would load the helpers beside it.
Each tracked executable Bash script under `scripts/`, `tests/`, `.githooks/`
and `verify/` that reads `BASH_SOURCE` runs a guard as its first command.

The guard names the script's own path in the tree. It takes the tree root from
the script's real directory. Each directory from the script up to that root
must be a real directory, not one reached through a symlink. A symlink to the
root or to an ancestor of it may still lead there. The script then finds each
helper from `${workcell_entry_root}`, the physical root that the guard checked.
It never builds a helper path from `BASH_SOURCE` or `$0` again, so a later
move of that symlink changes nothing.

The guard then checks these paths: the script, each directory up to the root,
and every ancestor of the root. It also checks `scripts`, `scripts/ci`,
`scripts/ci/lib`, `scripts/lib`, `scripts/lib/launcher` and
`runtime/container` with their direct entries, where they exist. Deeper helper
files are not checked, and neither are Go sources that a script runs with
`go run`. Otherwise the guard stops with status 2.

Each checked path must be a directory or a regular file that you or root own.
Other users must not be able to write it. A group may write it only when the
group is your private group. A private group has your own name and no members
in `getent group`, as Ubuntu, Debian and Fedora make for each user. Also,
`getent passwd` must show no other user with that group as primary group.
Others may write an ancestor only when it is sticky, as `/tmp` is.

A directory service may let `getent passwd` list only some users. The guard
then sees only those users. macOS has no `getent`, so no group is private
there. Instead, the admin group may write a checked path on macOS. Homebrew
gives `/opt/homebrew/Cellar` to that group, and its members can already run
sudo.

An access control list can grant write that the mode bits do not show. On
Linux, `ls -ld` marks a path that has a list with `+`, and the group bits show
the list's mask. A `+` with group write stops the guard, and a list that
grants only read passes. On macOS, `ls -lde` lists the entries. An allow entry
with a right that writes stops the guard: write, append, add_file,
add_subdirectory, delete, delete_child, writeattr, writeextattr, writesecurity
or chown.

Deny entries, as a home directory carries, and read entries pass. Where `ls`
shows no lists, the guard cannot see them. BusyBox shows none, and older
coreutils show no NFSv4 or CIFS lists.

`scripts/workcell` follows its installed symlink first. It then runs the same
guard on the file that it finds, and sets `ROOT_DIR` from the checked root. A
hard link or a copy elsewhere does not stop the checkout script.

A copy of a whole tree that only you can write still runs, since it holds only
your own files. A checkout
that a shared group can write is refused. So is a checkout on a filesystem
without Unix permissions, such as WSL `/mnt/c` or exFAT. Release bundles are
archived with `tar.umask` 0022, so a bundle that root unpacks passes.

In the validator container, uid 1000 is `node`, whose private group `node`
may write. Another uid gets a user name there but no group name. Group write
is refused for it, so check out with umask 022 for that case.

On macOS, a run under another letter case of the tree's path is refused, since
`scripts/workcell` and the other entry scripts compare the path exactly.

In `internal/testkit/entry_script_guard_test.go`,
`TestEntryScriptsCarryTheGuard` fails a script without the guard. It also fails
one that builds a helper path from `BASH_SOURCE` or `$0` after the guard, and
a shell library that passes on `$0`. The other tests there run the guard
against copies, links, FIFOs and access control lists. Some lists grant write
and some grant only read. They
also cover fake group and user files, and trees and ancestors that others or a
shared group can write. They move a symlinked root after the guard, and the
helper still comes from the checked tree.

## 3. Repo policy must not silently widen trust

Workcell masks repository control-plane files on the safe path. It imports only
reviewed inputs into provider homes.

The mask includes these files:

- `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, and `.mcp.json`
- `.github/mcp.json` and `.github/copilot-instructions.md`
- `.goosehints` at any depth, in the working tree or the Git index

The mask includes these directories:

- `.codex/`, `.claude/`, `.copilot/`, `.gemini/`, `.amp/`, and `.goose/`
- `.github/instructions/`, `.github/copilot/`, `.github/hooks/`,
  `.github/agents/`, and `.github/skills/`
- `.agents/skills/` and `.agents/plugins/`
- `.vscode/`, `.idea/`, `.cursor/`, and `.zed/`

Each directory mask applies at any depth, in the working tree or the Git index.
A mask path with a slash, such as `.agents/plugins`, matches in any case, as
APFS does.

`scripts/workcell` refuses a launch when a parent of a masked path is a
symlink and the path can show in the session. A link to `/workspace/x` dangles on the host, but
it resolves in the container. So Workcell reads each such link on the host and
follows it as the container does. A path under that link is present when the
host, the Git index, or the container view holds it.

The `.gemini/` mask does not copy a tracked `.gemini/.env` file. The Gemini
system settings at `/etc/gemini-cli/settings.json` have precedence over
workspace settings. They disable Gemini hooks and set `advanced.ignoreLocalEnv`,
which skips only a plain `.env` file: Gemini still reads
`/workspace/.gemini/.env`. That file is harmless because the provider wrapper
loads an env guard. No `.env` file can set a variable through `process.env`
that the wrapper did not set.

The Gemini admin policy at `/etc/gemini-cli/policies/workcell.toml` outranks
every user and workspace policy file and each tool setting. A workspace or
`~/.gemini` file cannot lift its prompts or its plan-mode limits.
`scripts/container-smoke.sh` plants each of these and checks Gemini's own policy
engine. [Gemini admin policy](adapter-control-planes.md#gemini-admin-policy)
lists what the policy does not cover.

Workcell also masks Git execution-control paths for the workspace repository and
its submodules. These paths are `hooks`, `config`, `config.worktree`, and
`worktrees`.

Workcell also masks `workcell-sessions` in each Git directory of the workspace
with an empty read-only directory. That directory holds the isolated clone of
each session. The mask applies when the directory is absent, because Workcell
can make a clone there after the launch. Workcell makes the directory first,
with mode `0700`.

`EnsureOwnerOnlyDirectory` in `internal/host/hoststate` refuses a
`workcell-sessions` that is a symlink, is not a directory, or has an extended
ACL. It also refuses one that the user does not own. It sets an owned one with
a group or other permission bit to `0700`, and it never follows a symlink. It
fsyncs the directory and its parent before Workcell clones into it.
`ensure_session_clone_dir` calls it through the `ensure-owner-only-directory`
helper, and the shadow setup adds the mask. Both are in `scripts/workcell`.

`CloneSessionWorkspace` in `internal/host/hoststate` keeps `workcell-sessions`
on a no-follow descriptor from that check through the clone. It makes the
session directory with `mkdirat` from that descriptor. Git then runs with that
directory as its working directory, which a child sets with `fchdir`. After the
clone, the path must lead with no symlink to the same session directory. The
`clone-session-workspace` helper runs it for `create_isolated_session_workspace`.

The later Git steps and the Docker mount of the clone use its path. A process
of the same user can change `workcell-sessions` after the clone. That process
can also write the clone itself, so the residual risk is the same-user process
that `docs/threat-model.md` excludes.

`scripts/workcell` refuses a safe-path workspace in these cases. Each case can
make Git read config and hooks from a directory that the masks do not cover.

- A Git `commondir` file is beside a `HEAD` file or `HEAD` symlink. The scan
  skips `worktrees` and the top-level `refs`, `logs` and `objects`. A dangling
  `HEAD` symlink counts, because Git accepts one that names `refs/`.
- `.git/modules` is a symlink, or a symlink under `.git/modules` is not a
  `hooks`, `config`, `config.worktree`, `worktrees` or `HEAD` link.
- A top-level or module `hooks`, `config`, `config.worktree` or `worktrees`
  symlink dangles on the host. The launcher masks these links only when they resolve on the host.

The control names match in any letter case, because a case-insensitive volume
opens `CONFIG` as `config`. A `HEAD` symlink under `.git/modules` is allowed when
it resolves on the host.

These checks cover real `.git` directories. They do not cover a nested `.git` file
or symlink that points to an admin directory elsewhere.

Workcell also refuses the workspace when it cannot list the workspace, a Git
directory, or its modules. The checks run at launch. They do not stop a file that is created
after launch.

The Copilot adapter also masks Copilot settings, instructions, MCP files,
skills, and hooks. It disables custom instructions and blocks skill and dynamic
retrieval overrides.

A future Antigravity adapter must mask its settings, plugins, MCP files, hooks,
and instructions before it can claim support.

## 3a. Documentation claims resolve to gates

`scripts/check-doc-links.sh` reads every Markdown file. A code span that names
a path under `scripts/`, `internal/` or `.github/workflows/` must exist. The
check drops a leading `./` first. A path with a `..` or symlink component
fails, and the check does not look it up. Go probes each path through no-follow
descriptors.

`validate-repo.sh`, a CI job script or a workflow must run a cited
`scripts/*.sh` path as a command. Thus a doc cannot cite a gate that nothing
runs. The check reads every command that a lane can run, so a script after
`false &&` counts as run. A comment, a heredoc or an array member does not count, but
a substitution in an unquoted heredoc runs, so it counts. A workflow path starts
from the working directory of its step, and a `cd` before it moves that
directory.

A CI job script counts only when a step runs it by a path the check resolves.
The step must run it whenever the step runs, so not behind `&&` or `||`.

A step resolves no path when its `env`, at any level, sets `BASH_ENV`, `ENV`,
`SHELLOPTS`, `BASHOPTS` or `PATH`, which picks the bash itself. The same holds
for a `BASH_FUNC_` name or a name with `%%`, which bash imports as a function.
It holds too for a name with a `${{` expression, which may spell any of these.
Each later step of the job resolves none either
(`internal/metadatautil/workflow_refs.go`). A job script that such a step runs
inherits that `env`, so the step does not count it.

The same holds after a step whose body names `GITHUB_PATH`, since that may put
another bash first on `PATH`. The one write that does not count adds the job's
own `${RUNNER_TEMP}/bin` after a `sha256sum -c`. It must use the exact
`install` and `tar` forms of the release and security workflows. It counts only where no
`env` sets `RUNNER_TEMP`, the body does not assign it and no `cd` comes first.

Any other mention of `${RUNNER_TEMP}/bin` counts. So does a `::add-path::` or
`::set-env` workflow command and a write to the runner's
`_runner_file_commands` files. An `env` that sets
`ACTIONS_ALLOW_UNSECURE_COMMANDS` counts as one that sets `PATH`.

The check reads a step's writes by redirection, `tee`, `sed -i`, `cp`, `mv`,
`install`, `ln`, `rsync`, `dd`, `curl -o`, `wget -O`, `tar -C` and `unzip -d`
(`internal/metadatautil/lane_steps.go`). A write to a literal `scripts/` path
makes that step and each later step resolve no path, since it may rewrite a
gate. So does a write to a target the check cannot spell, which may also reach
the file that `GITHUB_PATH` names.

It holds after a `uses` step too, unless a reviewed list names its action at
its exact commit (`internal/metadatautil/lane_scripts.go`). Any other action
may set these names or add to `PATH`. A reviewed checkout of another
`repository` counts as well. So does a download or cache restore to a path in
`${{ runner.temp }}/bin`, or outside both `${{ runner.temp }}` and `dist/`.

A step whose body holds a `${{` expression resolves no path, since GitHub pastes
its value into the text before bash reads it. No step of a job with a
`container` resolves a path, since its image sets the env and the bash.

Some steps and jobs never run on a run whose steps pass, so they resolve no
path. One such has an `if` that, with its quoted strings dropped, names no
context and calls no status function, as `if: false` does. The same holds for
an `if` that calls `failure()` or `cancelled()` with no `!` in front. So does
one with a bare `false` or `0` as an operand of `&&`.

A workflow resolves no path either when no event starts it on its own. That
holds with no `on`, or an `on` that lists no event or only
`workflow_dispatch`. It holds for one that only `workflow_call` starts, unless
a workflow that an event starts on its own calls it.

A gate counts only where its failure fails the lane
(`internal/metadatautil/lane_gates.go`). It must run under errexit, be the
lane's last command, or run under `exec`. It must not run under `!`, in a
condition, before `&&`, `||` or `&`, or in a pipe without pipefail. A call of a
function must gate in the same way. A substitution gates only through a plain
assignment that gates.

A `set` or `shopt` that may turn errexit or pipefail off turns it off from
there on. So does a `source` of a file other than the libraries. A step or job
with `continue-on-error` gates nothing. A script that a lane runs only
elsewhere is listed as run but not gating. A doc that cites it hits
`ungated-script`.

An `exit` or an `exec` of a program that always runs stops the check when any
command follows it. So does a call, a `source` or an `eval` whose body or text
always runs one (`internal/metadatautil/lane_reading.go`). An `exit` whose
status may be 0 stops the check in a loop, a `case` branch or an `if`
condition too, since those may run. One in an `if` branch or behind `||` or
`&&` does not stop it, as a lane's failed check does not.

Such an `exit` still ends the lane where it runs in the lane's shell, unless
the check proves that it never runs. An `exec` of a program there does the
same, and so does a call, a `source` or an `eval` that may run either. A
script that the lane runs after it counts as run but not gating, since the
lane may have ended with 0 first. An `exec` of the gate itself still gates,
and an `exit` in a subshell ends nothing.

A lane script that runs itself again under another bash ends nothing either.
It does so by an `exec` of a `bash` with `-p "$0" "$@"`, as the canonical
build library does for `scripts/validate-repo.sh` under an old bash. The
`bash` is `/bin/bash`, `/usr/bin/bash`, `/usr/local/bin/bash` or
`/opt/homebrew/bin/bash`, or a variable whose every value is one of them. The
check trusts that path by its name alone, since it cannot read what the
runner holds there. The new shell runs the script from its first line, so
each later command still runs.

The `exec` must stand in a function that the script and its libraries
define once. The check counts definitions as bash parses them, with each `\`
newline joined. That function must first run
`((BASH_VERSINFO[0] >= 4)) && return 0` as a list of its own. The line takes
no redirection and stands outside any branch or loop. Under bash 4 or newer
the function returns there, so the `exec` runs only under an older bash. An
`exec` in the script's own body has no `return` to guard it, so it ends the
lane.

This counts only where `$0`, the arguments and the directory stay as they
were. No `cd`, `shift`, `set` of the parameters, `eval`, `trap`, call of a
function or `BASH_ARGV0` may come first. The script must call the function
as `f "$@"` at its top level and name it nowhere else. That holds for its
text as spelled and with each `\` newline joined. The script word may also be
a variable whose every write is `"$0"`, or `"${ROOT_DIR}/scripts/${0##*/}"`
for a script in `scripts/`. A step's text never runs itself again this way,
since a new bash does not take the options of the step's shell.

A `case` branch is a condition only when each of its patterns is a literal
word and no `;&` or `;;&` runs it (`internal/metadatautil/lane_cases.go`). Its
subject must also be a value that no lane fixes.

One such value is a variable that a step's own `env` sets to a `github` value
that differs from run to run. These are the `sha` and the `event_name`. The
`head_ref` does not count, since the author of a pull request picks it. A value
such as `github.repository` stays the same, so it does not count either. The
step must name that variable only to expand it. Neither counts after an
earlier step of the job writes `GITHUB_ENV`.

The `event_name` counts only in a workflow that no `workflow_call` starts.
Its patterns are read against the events that start the workflow on their own,
so not `workflow_dispatch`. Of those, the check keeps each event on which the
job's `if` and the step's `if` may both hold. It reads each `if` with the event
name set to that event and each other operand unknown
(`internal/metadatautil/lane_events.go`). A `case` whose exiting branches name
each event it keeps always exits.

A step that no such event can reach runs on no automatic event, so it wires
nothing. The check drops it when its `if` and its job's `if` hold on none of
those events. That holds for `if: github.event_name == 'pull_request'` in a
workflow that only `push` starts, with a `needs` or without.

GitHub compares strings with no regard to case, and the check reads an `if`
in the same way. A bash pattern or test may run under `nocasematch`, so the
check reads it to match more. A branch that names an event in any case may run
on that event. A `!=` test takes each event that differs from its word at all.

The check must be sure that each event it keeps can reach the step, or the
`event_name` does not count. It reads the event name only in a test with `==`
or `!=` against a quoted literal. Any other use, `fromJSON`, `format` or an
`if` it cannot parse voids the subject. So does an operand that may copy the
event name, as the whole `github` context or a value of `env`, `matrix`,
`needs`, `steps` or `jobs`. So do two operands that read one value, or one
value inside the other, since they may contradict. So does a `!` in front of a
comparison with no parentheses round it.

The check names each operand by its text, with each name in any case but each
string as spelled. So `hashFiles('A')` and `hashFiles('a')` are two operands,
since the files they read may differ. Dropping an event assumes that the
events the check keeps over-count those that reach the step. Two operands
read as one could hide an event, and an exit on it could then end the lane
with 0 before its gates.

An `if` with more than 12 operands voids the subject too, since the check
tries every value of each. A job that `needs` another keeps no event either.
It runs only on the events that reach the job it needs, and the check does not
follow that chain.

A bash `if` on the variable is read in the same way. Each heading is one
`[[ ]]` or `[ ]` test of the variable against a literal word. The test uses
`=`, `==` or `!=`. When the branches that run a command take each event the
check keeps, an `exit` in any of them counts as one that always runs. A
heading that reads the event name in any other way, as through a pattern or
`GITHUB_EVENT_NAME`, has the same result. A chain with a heading that does not
read the event name is read as any other `if`.

An `exit` in the heading of an `elif` stops the check, as one in the heading
of an `if` does.

The other such value is the `$1` of a CI job script, read against the
arguments that each step passes.

The check reads those arguments as a `case` loop on `$1` reads them. Each
argument it reaches must be a literal word that a literal branch matches before
any other branch does. That branch must run one `shift`, which skips the values
it reads, so `--base "$X"` passes. Each value it skips must stay one word, so
it holds no unquoted expansion, brace or pattern, and no `@`. A branch that an
argument selects runs.

A second `case` on `$1`, a `shift` outside a branch or a `set` of the
parameters makes every branch run. So does a step that runs the script
through `xargs`, `find` or `env`, since the check cannot pair those arguments
with the step's text.

A `set` sets the parameters with any operand but an option, as `-` and `--`
are, even right after `-o`: `set -o -- x` does. Only a lower-case word after
`-o` reads as the option's name.

Under any other subject every branch counts as running, as under a literal
word, `$LINENO` or a function's `$1`. So does every branch of a `case` that an
`eval` or a child shell opens, and every command of a function a branch
defines.

Some residuals remain. The check reads each operand of an `if` but the event
name as unknown. Such an operand, as `github.base_ref` or a value of the event
payload, may hold only on some events or never. So a step or job whose `if`
never holds may still count its gates. The check does not follow `needs`
either, so a job that needs one that never runs may count its gates too. When
the check keeps an event that never reaches the step, more of its exits may
run, so fewer gates count.

The check counts a workflow as started whatever branch, path or schedule
filter its `on` sets, though a filter may never match. It does not read a
write that an interpreter such as `python`, `perl` or `awk` makes, so such a
step may still rewrite a gate. It does not follow a status that a lane saves
and returns later, as through `PIPESTATUS` or `$?`, and it reads
`if ! X; then exit 1; fi` as a condition. So a gate that either guards counts
as run but not gating.

The check does not follow an event name that a step writes to `GITHUB_ENV`.
So a bash `if` on such a variable in a later step counts as any other `if`.

A call stops the check when its body may exit with 0 before a `return` that
always runs. A `return` in a branch or a loop does not count, since the body
may skip it. In the body itself, an `exit` that a later command follows stops
the check even after a `return`. A `return` in a subshell, a pipeline, a
`coproc` or the background returns from nothing, so it does not count. When
the reader loses track of the nesting, as after a named `coproc` of a subshell,
any later `exit` stops the check. A command substitution that holds a `case`
with no `esac` after it stops the check too, since a pattern's `)` may end it
early.

An `EXIT` trap stops the check when its action, or a function it calls, may
replace the status the lane ends with. An `exit` whose status may be 0, a bare
`exit` after another command, an `exec` of a program and a `source` all can.
Such a trap can turn a failure before the gate into success.

`internal/metadatautil/lane_scripts.go` reads the lanes, and
`internal/metadatautil/lane_reading.go` reads what a lane and each library it
sources may run. The reader models a fixed list of bash features. Anything
outside that list stops the check with an error that names it, so a new shell
trick cannot keep a script wired. The check does not follow a symlink to a
lane file.

The reader models these features (`internal/metadatautil/lane_reading.go`).
A command word may be a literal program name or a function that the lane or a
library defines. It may be a path, which a literal slash outside its
expansions makes it. It may be one expansion of a variable that the lane
writes, whose every write is a single literal program name. A write by `+=`, `read`, a substitution or a
positional parameter leaves the variable unspelled.

A builtin counts only when the reader models it: `set`, `shopt`, `hash`, the
declarations, `read`, `printf`, `mapfile`, `compgen`, `eval`, `trap` and
`source`. Each of these must spell its options and names with no expansion
(`internal/metadatautil/lane_reading.go`). So `set -o $o` and `export P{A,X}TH=`
stop the check. An inert builtin such as `cd` or `test` counts too. Every other
builtin stops the check, as `alias`, `enable` and `fc` do.

The check stops at `kill`, `pkill`, `killall`, `logout` and `suspend`, which
may end the lane's shell. An `export -f`, a `declare -fx`, an `export` of a defined function's name and
`set -a` stop the check too. A child bash calls an exported function in place
of the program it names, so the gate would not run its own commands.

The reader reads the literal text of an `eval`, a `trap` action and a child
shell's program, at most eight deep, after any leading redirection. A source
must name a fixed `${ROOT_DIR}/` library, which the reader then reads as part of
the lane. A `hash -p`, a `mapfile -C` callback, `set -n`, `set -t`,
`shopt -so noexec` and `shopt -s extdebug` stop the check. So does a `trap`
that sets an action on a signal other than `EXIT`
(`internal/metadatautil/lane_reading.go`). A child shell counts only with the
options that run its file, such as `-e`, `-x` or `-o pipefail`
(`internal/metadatautil/shell_invocations.go`).

The reader reads `set -o` options only from `set`, so any `shopt -o` stops the
check. So does `shopt -s lastpipe`, which runs a pipeline's last command, and
any `exit` in it, in the lane's shell. A function that the text of an `eval` or
a `trap` defines stops the check, since the reader does not read its body.

Bash reads the value of a variable in arithmetic as an expression, which can
assign `PATH`. The reader reads `((`, `$((`, `let`, a `[[` number test, a
subscript, a substring offset and the body of an expanded heredoc. Each operand
must be a number, or a variable whose every write is a number
(`internal/metadatautil/lane_arithmetic.go`). A write counts only for a later
read in the same branch, loop or function body. A `declare -i`, a `${x@P}`
and `localvar_inherit` stop the check.

Only a plain assignment, a declaration with a value and a `for` loop count as
writes. None counts in a pipeline or a background job, which run in a
subshell, or in the text an `eval` runs. A default such as `${v:=word}` counts
wherever bash expands it, also in a redirection, a here-string or the body of
an unquoted heredoc.

A plain `local` at the top level of a function body gives the function its
own copy of a name. A write in any function that does not declare that name
local counts against every copy (`internal/metadatautil/lane_numbers.go`).
A number or a program variable there reads the function's own writes and
those outside writes.

The test `[[ "$v" =~ ^[0-9]+$ ]] || continue` in a loop body proves that a
local holds digits. So does that test with `|| return` in the function body.
The proof lasts until a write to the name or the end of that body. An `eval`
whose every expansion is such a number counts, and the reader reads each text
it may run.

The reader refuses a function named after a builtin or a reserved word
(`internal/metadatautil/lane_reading.go`). Bash would call that function in
place of the builtin. An `eval` counts only when it stands bare, with no
wrapper, prefix or redirection, as in `eval "exec $fd<&-" 2>/dev/null`. Every
other `eval` of the same text must count too. The reader counts each
definition once, however often the lane calls it.

An `unset` of a name counts as a write that may expose the copy a caller
holds. That holds for a name it reads
from a list as well. A `for` or `select` loop over the name counts as a write
too.

The name that `unset` or `-v` reads, and the name in `${!x}`, must be literal.
It may also be a variable that holds only names from a literal list or a
`${!PREFIX@}` listing.

A `${ROOT_DIR}/` path counts only in a lane script that sets `ROOT_DIR` to the
repository root first and makes it `readonly` on the next line. Bash then keeps
that value for the rest of the lane. Any other line that names `ROOT_DIR`
cancels the path, in the lane or in a library that the lane sources. A line
that only reads it, as `${ROOT_DIR}` or `${#ROOT_DIR}` do, keeps it. A workflow
step does not set `ROOT_DIR`, so the path does not count there.

A lane may instead open with the entry guard of the launcher scripts, for its
own path, and the guard's exact stop. The stop exits unless
`workcell_entry_root` holds the root. The lane then sets
`ROOT_DIR="${workcell_entry_root}"` on a line of its own that runs whenever
the lane does, outside every branch, group, function and list
(`internal/metadatautil/lane_scripts.go`). No line before it may name
`ROOT_DIR`, nor a library that such a line sources. The check then reads
`workcell_entry_root` as `ROOT_DIR`, and a library may open with its own guard.

A child shell does not inherit the pinned value, so a child whose own program
names `ROOT_DIR` stops the check. A program name without a slash runs from
`PATH`, so it does not count. A lane that assigns `PATH`, `BASH_ENV` or `ENV`
counts no path, and a library that assigns one stops the check
(`internal/metadatautil/lane_reading.go`). A write to `PS4`, `SHELLOPTS` or
`BASHOPTS` stops it in a lane or a library.

A lane also stops the check when it defines a function with the name of a
shell, a wrapper, a path, `trap` or `eval`. The definition counts in the lane's
own text and in the text that an `eval` or a `trap` runs. The function then
runs in place of the program (`internal/metadatautil/lane_reading.go`). A lane
that names `BASH_CMDS` or `BASH_ALIASES` stops the check. So does an assignment
in arithmetic to a name an expansion spells, or to `PATH`.

A write to a variable whose name an expansion computes stops the check too, as
`printf -v "${v}"`, a nameref or `${!x:=y}` write. One such write is read: a
library function that writes the variable its caller names, through a `local`
copy of a positional parameter. Each caller must then name a plain variable
that bash does not read to decide what runs (`internal/metadatautil/lane_reading.go`).
That variable then holds no literal program name.

A library function forwards its arguments only in one form. Its body runs
`"$@"` alone and quoted, and each other command runs a program, a function or a
builtin that cannot change the positional parameters. A `shift`, a `set` or an
`eval` in the body makes `"$@"` a command word the check cannot spell. The
check reads each call as the command it forwards. That command must be a
program, not a builtin or a function (`internal/metadatautil/lane_reading.go`).

Each reader charges its parsing to a bound linear in the length of the text.
Text past a bound stops the check with an error, so no lane costs more than a
fixed multiple of its size (`internal/metadatautil/lane_scripts_test.go`). A
lane that overwrites a library or a gate before it runs it is outside this
model. So is a lane that plants a program in a `PATH` directory, or that runs
its gate under `timeout`. The reader takes a write as made even when it sits in
a branch or a function that never runs.

A sentence that claims enforcement needs such a span within two lines, and
it can wrap across lines. `scripts/lib/doc-claims.awk` lists the trigger
words.

The baseline `policy/doc-claims-baseline.tsv` holds the hits that exist
today, one row per hit: path, rule, subject and reason. A new hit fails.
A row with no hit fails. `scripts/check-doc-links.sh` also fails on a row
that the file at the merge base does not hold. The one exception is a rule
that the baseline at the merge base does not name.

## 4. Network posture is explicit

`strict`, `development`, `build`, and `breakglass` are separate modes. Workcell
does not use a provider prompt as a network control.

The `strict` mode sets `NETWORK_POLICY=allowlist`. On Colima, Workcell applies a
fail-closed dual-stack firewall in the VM `DOCKER-USER` chain. It permits only
reviewed `host:port` entries and drops other egress. It stops the launch if it
cannot contain IPv6.

Only Colima applies the profile-wide allowlist. The last allowlist launch
replaces rules for all active containers in that profile. The replacement is
atomic for each address family. The old default-deny chain stays in force until
the complete new chain replaces it. Other targets use their own network
controls. The launch summary states the result in `egress_enforcement=`.

A strict Colima session routes its egress through a per-session proxy sidecar
by default. `--egress-proxy=off` keeps such a session on the profile-wide
allowlist alone, with the resolver of the VM, as before the proxy.

- `egress-proxy-default-strict-colima`: the proxy is on for the Colima target
  in strict mode unless the launch passes `--egress-proxy=off`. Every other
  target and mode runs without it. `resolve_egress_proxy` owns the decision.
  `TestEgressProxySetting` in `internal/testkit/egress_proxy_setting_test.go`
  enforces each target, mode and flag. The dry-run rows in
  `tests/scenarios/shared/test-assurance-dry-run.sh` enforce the launch
  summary and the agent route.

Two sections of `policy/hardening-profile.toml` gate the proxy route. The
`hardening-profile-conformance` check, which `scripts/verify-invariants.sh`
runs, enforces them:

- `egress-proxy-sole-route` (`[egress_proxy_sole_route]`): the agent joins only
  the internal network `wc-<session>` with `--dns 127.0.0.1`. Each allowlisted
  host maps to the proxy address, never to a resolved upstream address.
- `egress-proxy-hardening` (`[egress_proxy]`): the sidecar uses the agent
  conformance flags. It drops all capabilities, uses `no-new-privileges` and a
  read-only root, runs as a non-root user, and has PID and memory limits. It
  listens only on its internal-network address, never on `0.0.0.0`.

`broker-socket-sidecar-only`: a brokered key reaches only the sidecar. The
launcher sets the guest socket to the sidecar uid and mode `0600`, then reads
both back. A mismatch stops the launch. Only the sidecar mounts the socket, and
the agent holds a `wcph-` placeholder.

`internal/testkit/credential_broker_launch_test.go` enforces the owner and mode
check (`TestStartCredentialBrokerRollsBackEveryFailure`) and the sidecar-only
mount (`TestBrokerSocketAndTokenReachOnlyTheSidecar`). It also limits the test
keychain knob to an allowed harness.
`internal/metadatautil/egress_proxy_sidecar.go` pins the sidecar create and
`start_credential_broker`.

`phantom-no-real-secret`: a brokered key never reaches the agent container.
The agent environment, its processes, the injection bundle and the provider
home hold only the `wcph-` placeholder. The sidecar swaps it for the key on the
wire, and only for the brokered host and header. It refuses TRACE and CONNECT
on a brokered host with 405 before the swap, so an echo cannot return the key.

`internal/injection/prepare_bundle_test.go` enforces that the bundle stages
only the placeholder (`TestPrepareBundleBrokersAPIKeys`).
`internal/testkit/credential_broker_launch_test.go` enforces that the agent
command gets neither the token nor the broker socket.
`internal/egressproxy/terminate_test.go` enforces the exact swap.

The live canary check is in `tests/scenarios/shared/test-egress-proxy-smoke.sh`.
It stores a random `sk-canary-` key in a throwaway keychain. A brokered Claude
run and a brokered Codex run then count the canary. They count it in the
environment, in each readable `/proc/*/environ`, in the bundle and in the
provider home. Each must count 0.

The real Codex binary must also reach OpenAI through the CA bundle. The
smoke is a certification scenario, so only the local certification lane of
`scripts/run-scenario-tests.sh` runs it. No CI or pre-merge lane runs it.

`session-ca-constrained`: the session CA that reaches the agent is a CA with
path length 0. Its critical DNS name constraints name only the brokered hosts,
and it excludes every IPv4 and IPv6 address. An X.509 DNS name constraint also
permits subdomains of a named host. The sidecar signs leaves only for the
exact terminate hosts, and the CA key stays in the sidecar's memory.

The CA's own validity period, from `NotBefore` to `NotAfter`, is at most 24
hours plus a one-minute backdate. It must be unexpired on the host clock. The
period check needs no clock, so skew between the host and the VM does not
refuse a valid CA.

`internal/injection/egress_ca.go` (`PublishEgressCA`) refuses any other CA from
the sidecar before the launcher publishes it, and
`internal/injection/egress_ca_test.go` enforces each refusal.

The CA bundle for `CODEX_CA_CERTIFICATE` holds the image system roots and this CA.
The launcher reads the roots from the read-only sidecar, not from the agent
container. `PublishEgressCA` accepts only PEM certificates there, and
`TestPublishEgressCAWritesTheRootsBundle` in
`internal/injection/egress_ca_test.go` enforces it.
`internal/egressproxy/terminate.go` owns the 24-hour bound for both the sidecar
and the publisher.

`broker-host-socket-private`: the host broker socket lives in a private
directory that the launcher makes with `mktemp -d`. In
`internal/credbroker/server.go`, `listen` refuses a socket directory that
another uid owns or can write, or that carries an extended ACL. Each ancestor
belongs to root or the user and carries no ACL. Only a sticky ancestor can
admit other writers. The walk uses no-follow opens. The socket gets mode `0600`.

`internal/credbroker/credbroker_test.go` covers a shared directory, an ACL, a
symlinked ancestor and an ancestor that another uid could replace.

The broker audits its use. The launcher appends `credential_broker_start` after
the broker starts and `credential_broker_summary` when it stops, before the
seal. `internal/testkit/credential_broker_launch_test.go` enforces the order on
the launcher, monitor and session stop paths.

`egress-deny-audited`: each denied proxy connection reaches the audit chain of
its session, under the session seal. When the proxy stops, the launcher appends bounded `egress_deny`
records and one `egress_summary` record before it seals the session. A failed
launch has no seal, so its cleanup appends them before the `aborted` record.
A deny flood can rotate the oldest lines out of the sidecar log. Then the
summary says `status=truncated`, never `status=complete`.
The OCSF export maps `egress_deny` to Network Activity (`class_uid` 4001).

`internal/testkit/egress_proxy_deny_log_test.go` enforces the records and
their order on each path. `internal/metadatautil/egress_deny_seal.go` parses
`scripts/workcell` and fails when any other code seals a session or stops a
session proxy with audit. The `hardening-profile-conformance` check runs it.

The injection policy can add or deny endpoints through `[network]`. It cannot
disable the default policy or change `NETWORK_POLICY`. See
[Network egress](injection-policy.md#network-rules).

The reviewed endpoint inventory is in
[outbound-endpoints.md](outbound-endpoints.md). The machine-readable source is
`policy/hardening-profile.toml`.

## 4a. Container hardening posture is captured and drift-checked

The runtime container uses these controls:

- drops all capabilities
- adds only `SETUID` and `SETGID` for the mutable-mode mapped-user step
- uses `no-new-privileges`
- uses a read-only root file system in `readonly` sessions
- uses hardened `nosuid`, `nodev`, and applicable `noexec` temporary mounts
- sets a process limit
- runs as a mapped nonroot user

`policy/hardening-profile.toml` records this posture. The
`hardening-profile-conformance` invariant checks the launcher. It also rejects
`--privileged` and `seccomp=unconfined`.

## 4b. Privileged package operations go through the broker socket

An ephemeral session can change packages. The mapped runtime user holds no
standing authority to do so. It holds no sudoers grant, and the real `sudo`
binary stays unreachable.

The only path is the apt broker:

- `workcell-apt-broker-server` starts as root before the mapped-user step. It
  creates a root-owned `0755` socket directory and binds a root-owned `0666`
  socket in it.
- The server accepts a connection only from the mapped uid, checked against the
  peer credentials the kernel reports, not against anything the caller sends.
- The server runs `apt-helper.sh` and nothing else. The helper validates the
  subcommand and every argument.
- Requests carry arguments and a fixed set of three environment names. The
  server rejects any other name and any unlisted value, and builds the helper
  environment itself.
- `sudo` in the container is a wrapper. For an unprivileged caller it hands the
  invocation to `workcell-apt-broker-client`, which admits the package helper
  and refuses every other command.

No shell broker, spool directory, or pid file takes part. The
`workcell-smoke-apt-broker-probe` invariant checks that the container smoke test
keeps proving this end to end.

## 5. Destructive or trust-widening actions need defense in depth

The runtime boundary is the primary control. Provider controls add defense in
depth:

- Codex requirements at `/etc/codex/requirements.toml`, and Codex rules
- Claude managed settings and Bash hook
- Gemini system settings at `/etc/gemini-cli/settings.json`, the Gemini admin
  policy at `/etc/gemini-cli/policies/workcell.toml`, the Gemini env guard,
  managed user settings, and trusted-folder seed

The session seed verifies each root-owned file against the control-plane
manifest before the provider starts.

These controls do not replace the runtime boundary.

## 6. Lower-assurance paths are labeled

Examples include:

- `--agent-autonomy prompt`
- `--cache-profile standard`
- `development`
- package changes in a mutable container
- `--allow-control-plane-vcs`
- `--allow-repo-mcp`
- `--allow-arbitrary-command`
- `--allow-uncertified-agent`
- `breakglass`
- host debug logs or transcript capture
- Copilot or future Antigravity telemetry and content capture

Workcell records these choices in launch or runtime state.

An adapter with the manifest tier `uncertified` runs only with
`--allow-uncertified-agent`. The session records
`session_assurance_initial=lower-assurance-uncertified-adapter`. Workcell runs
the `runtime-uncertified` image stage for it, so the runtime image of a
certified adapter does not include an uncertified agent. A provider option
passes only when it is on the manifest `[flags]` `allow` list and not on
`deny`. A word that names one of `[flags]` `other_commands` or `deny_commands`
is refused, and other words, such as a prompt, pass. The tests are in
`internal/adapters/uncertified_test.go`.

## 7. Autonomous runs remain auditable

The launcher keeps durable host session metadata. Full debug logs, file traces,
and transcripts require separate operator options.

## Profile expectations

| Profile | Expected posture |
|---|---|
| `strict` | Default provider path with reviewed mounts, explicit network controls, and control-plane masks |
| `strict --container-mutability readonly` | Strongest managed path with package-manager writes blocked |
| `development` | Managed interactive path with the same boundary and masks, non-provider commands, and more dependency endpoints |
| `build` | Image preparation path with broader build endpoints |
| `breakglass` | Explicit higher-trust path with dated acknowledgement |

## Non-goals

Workcell does not claim that:

- provider hooks or rules are the primary boundary
- host-native graphical applications are equal to Tier 1
- release provenance proves the local macOS runtime boundary
