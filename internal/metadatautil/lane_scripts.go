// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/omkhar/workcell/internal/rootio"
	"gopkg.in/yaml.v3"
)

var (
	laneScriptRoot = regexp.MustCompile(`^(\$ROOT_DIR/|\$\{ROOT_DIR\}/)?(\./)?`)
	laneScriptPath = regexp.MustCompile(`^scripts/[A-Za-z0-9_./-]+\.sh$`)
)

// LaneScripts returns each scripts/*.sh path that a lane runs as a command,
// sorted and unique. The lanes are scripts/validate-repo.sh, the
// scripts/ci/job-*.sh scripts and the run steps of the .yml and .yaml
// workflows, and a lane script counts as run itself. A leading ${ROOT_DIR}/,
// $ROOT_DIR/ or ./ is dropped, so every spelling of one script is one path. Any
// other variable names another directory, so its path is not a repository
// script, and neither does an absolute path. A workflow path resolves from the
// step's working directory, and a relative path after a cd, a pushd or a
// source in any lane, or under an expression or absolute directory, resolves
// to no repository script. A step in a shell this package does not read wires
// nothing, and a relative path in a step that may first source a BASH_ENV or
// ENV startup file, or in a later step of its job, resolves to no repository
// script. EveryShellCommand reads each body, so a comment, a heredoc body
// past its substitutions, quoted text or an uncalled function wires nothing,
// while a command behind a guard still wires its script; an exit before a
// later command makes the lane unreadable.
//
// A ${ROOT_DIR}/ path names a repository script only in a lane script whose
// root is pinned, as laneRootPinned reads it; a workflow step never sets
// ROOT_DIR. A lane that defines a function named after a shell, a wrapper, a
// path, trap or eval fails closed, since bash then calls the function instead
// of the program, and so does one that names BASH_CMDS or BASH_ALIASES, which
// rebind a name as hash -p and alias do, or that runs text this reader cannot
// spell, as eval "$x" does. A program word with no slash runs from PATH, not
// from the working directory.
func LaneScripts(rootDir string) ([]string, error) {
	gates, _, err := LaneScriptClasses(rootDir)
	return gates, err
}

// LaneScriptClasses returns the scripts LaneScripts reads a lane run, in two
// sorted classes: the gates, which a lane runs where their failure fails it,
// and the rest, which a lane runs but whose failure does not fail it. A run
// gates where laneGates reads it so, in a workflow step that neither the
// step's nor its job's continue-on-error lets fail, in scripts/validate-repo.sh,
// or in a lane script that such a step runs as a gate. A lane script runs
// where a step runs it whenever the step runs, at its top level, not after
// && or ||. A run after a command that may end its body's shell with 0, which
// laneReadable cannot prove never runs, gates nothing, since the shell may
// have ended first. A step runs nothing where laneReachable finds that no
// event that starts the workflow on its own reaches it. A job that needs
// another runs only on the events that reach the one it needs, which may be
// fewer, so a case in it reads no event name.
func LaneScriptClasses(rootDir string) (gates, ungated []string, err error) {
	parent, cleaned, err := rootio.OpenParentDirectoryNoFollow(rootDir)
	if err != nil {
		return nil, nil, err
	}
	root, err := rootio.OpenDirAtNoFollow(parent, filepath.Base(cleaned))
	_ = parent.Close()
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	type laneRun struct {
		dir, body string
		moved     bool
		pinned    bool          // ${ROOT_DIR} is the repository root
		libraries []laneLibrary // the repository libraries a pinned lane sources
		site      laneSite
		rel       string  // a lane script's path
		shell     [2]bool // errexit and pipefail as the step's shell starts
	}
	var runs []laneRun
	var scripts []string
	gated := map[string]bool{}
	callers := map[string][]laneCaller{} // the arguments of each step's run of a lane script
	type laneWorkflow struct {
		document workflowDocument
		extra    struct {
			Jobs map[string]struct {
				ContinueOnError any    `yaml:"continue-on-error"`
				Uses            string `yaml:"uses"`
			} `yaml:"jobs"`
		}
	}
	workflows := map[string]laneWorkflow{} // each workflow, read before any lane so a call can see its caller
	calling := map[string][]string{}       // the workflows whose jobs call each workflow
	files, err := readLaneFiles(root, ".github/workflows", workflowYAMLFiles(filepath.Join(rootDir, ".github/workflows")))
	if err != nil {
		return nil, nil, err
	}
	for rel, body := range files {
		var workflow laneWorkflow
		if err := yaml.Unmarshal(body, &workflow.document); err != nil {
			return nil, nil, fmt.Errorf("parse %s: %w", rel, err)
		}
		if err := yaml.Unmarshal(body, &workflow.extra); err != nil {
			return nil, nil, fmt.Errorf("parse %s: %w", rel, err)
		}
		for _, job := range workflow.extra.Jobs {
			if strings.HasPrefix(job.Uses, "./") {
				calling[path.Clean(job.Uses)] = append(calling[path.Clean(job.Uses)], rel)
			}
		}
		workflows[rel] = workflow
	}
	starting := func(document workflowDocument) []string { // the events that start a workflow on their own
		return slices.DeleteFunc(laneEvents(document.On), func(event string) bool { return event == "workflow_dispatch" || event == "workflow_call" })
	}
	for _, lane := range []struct{ dir, pattern string }{{"scripts", "validate-repo.sh"}, {"scripts/ci", "job-*.sh"}, {".github/workflows", ""}} {
		matches := mustGlob(filepath.Join(rootDir, lane.dir, lane.pattern))
		if lane.pattern == "" {
			matches = workflowYAMLFiles(filepath.Join(rootDir, lane.dir))
		}
		files, err := readLaneFiles(root, lane.dir, matches)
		if err != nil {
			return nil, nil, err
		}
		for rel, body := range files {
			if lane.pattern != "" {
				pinned, text, libraries, err := laneRootPinned(root, rel, string(body))
				if err != nil {
					return nil, nil, err
				}
				runs = append(runs, laneRun{body: text, pinned: pinned, libraries: libraries, site: laneSite{lane: true, gating: rel == "scripts/validate-repo.sh", script: rel}, rel: rel})
				continue
			}
			document, extra := workflows[rel].document, workflows[rel].extra
			events, automatic := laneEvents(document.On), starting(document)
			called := slices.Contains(events, "workflow_call") && slices.ContainsFunc(calling[rel], func(caller string) bool {
				return len(starting(workflows[caller].document)) > 0 // a caller that an event starts on its own
			})
			if len(automatic) == 0 && !called {
				continue // a workflow that no on, no event, only a run by hand or no started caller starts runs no gate on its own
			}
			for name, job := range document.Jobs {
				context := laneStepContext{document: document, job: job}
				startup := false // a startup file set in this job's GITHUB_ENV holds for its later steps
				for _, step := range job.Steps {
					if unreadShellStep(document, job, step) {
						startup = true // a step in another language may do anything a startup step does
						continue
					}
					dir, err := stepWorkDir(document, job, step)
					if err != nil {
						return nil, nil, fmt.Errorf("%s job %s: %w", rel, name, err)
					}
					now, later := laneUnwires(context, step)
					startup = startup || startupFileStep(document, job, step) || laneStartupStep(context, step) || now
					reach, sure := laneReachable(automatic, job.If.Value, step.If.Value)
					needs := job.Needs.Kind != 0 // a job that needs another runs only on the events that reach that one too
					moved, subjects := startup, laneSubjects(context, step, slices.Contains(events, "workflow_call") || !sure || needs)
					startup, context = startup || later, context.next(step)
					if laneNeverIf(job.If) || laneNeverIf(step.If) || len(reach) == 0 && !slices.Contains(events, "workflow_call") {
						continue // the step may never run, or no event that starts the workflow on its own reaches it, so it runs no gate
					}
					shell := map[string][2]bool{"": {true, false}, "bash": {true, true}, "sh": {true, false}}[stepShell(document, job, step)]
					fails := laneFails(extra.Jobs[name].ContinueOnError) && laneFails(step.ContinueOnError)
					runs = append(runs, laneRun{dir: dir, body: step.Run, moved: moved, shell: shell, site: laneSite{env: subjects, reads: laneEventReads(context, step), events: reach, gating: fails}})
				}
			}
		}
	}
	slices.SortStableFunc(runs, func(a, b laneRun) int {
		switch {
		case a.site.lane == b.site.lane:
			return 0
		case b.site.lane:
			return -1
		}
		return 1
	})
	for _, run := range runs { // each step before each lane script, which counts only where a step runs it
		run.site.callers = callers[run.rel]
		if run.site.lane && run.rel != "scripts/validate-repo.sh" {
			if !slices.ContainsFunc(run.site.callers, func(call laneCaller) bool { return call.runs }) {
				continue
			}
			run.site.gating = slices.ContainsFunc(run.site.callers, func(call laneCaller) bool { return call.gated })
		}
		// A lane that assigns PATH, BASH_ENV or ENV may change the program each
		// later command runs, a script's own #! interpreter included, so it
		// wires no script.
		cut := 0 // the place of the first command of the body that may end its shell with 0
		startup, err := laneReadable(run.body, run.libraries, run.pinned, run.site, &cut)
		if err != nil {
			return nil, nil, err
		}
		if startup {
			continue
		}
		if run.site.lane {
			scripts = append(scripts, run.rel)
			gated[run.rel] = gated[run.rel] || run.site.gating
		}
		gating := laneGates(run.body, run.shell[0], run.shell[1], run.libraries, cut)
		moved := run.moved || strings.Contains(run.dir, "${{") || path.IsAbs(run.dir)
		called := map[string][][]string{} // the commands of this step that run each lane script, after the words its arguments follow
		for _, words := range laneCommands(run.body)[0] {
			name, direct, args := words[0], true, words[1:]
			if _, _, file := shellProgram(words, "$_"); file != "" {
				name, direct, args = file, false, words[slices.Index(words[1:], file)+2:] // bash scripts/x.sh runs x.sh
			}
			// A cd or pushd, or a sourced body this reader does not see, may move
			// the directory, so a later relative path names no known script.
			if cmd := unwrapBuiltins(words[assignmentPrefix(words):]); len(cmd) > 0 {
				moved = moved || slices.Contains([]string{"cd", "pushd", "source", "."}, cmd[0])
			}
			prefix := laneScriptRoot.FindStringSubmatch(name)
			name = name[len(prefix[0]):]
			if prefix[1] != "" && !run.pinned {
				continue // ROOT_DIR may name another directory
			}
			if prefix[1] == "" {
				if moved || path.IsAbs(name) || direct && !strings.Contains(prefix[0]+name, "/") {
					continue
				}
				name = path.Join(run.dir, name)
			}
			if laneScriptPath.MatchString(name) {
				scripts = append(scripts, name)
				fails, _ := gating.find(words)
				gated[name] = gated[name] || run.site.gating && fails
				if !run.site.lane {
					called[name] = append(called[name], append(slices.Clone(words[:len(words)-len(args)]), append([]string{"\x00"}, args...)...))
				}
			}
		}
		for name, commands := range called {
			callers[name] = append(callers[name], laneCallers(run.body, commands, gating, run.site.gating)...)
		}
	}
	slices.Sort(scripts)
	for _, script := range slices.Compact(scripts) {
		if gated[script] {
			gates = append(gates, script)
		} else {
			ungated = append(ungated, script)
		}
	}
	return gates, ungated, nil
}

// laneFails reports whether a continue-on-error value lets a failure fail
// the job: only when it is absent or false.
func laneFails(value any) bool {
	return value == nil || value == false
}

// laneStartupStep reports a step from which on a step's bash may not be the
// bash this reader reads, or may not read the text this reader reads: any
// step of a job in a container, whose image sets the env and the bash itself;
// a step whose body has a ${{ }} expression, whose value GitHub pastes into
// the text before bash reads it; a step whose body names GITHUB_PATH, which
// may put another bash first on a later step's PATH, other than in the
// laneToolForms lines laneToolLines lets it use; a step that writes a
// startupEnvName to GITHUB_ENV; and a uses step whose action at its exact
// commit laneReviewedActions does not
// list, which may do the same with core.addPath or set SHELLOPTS or BASH_ENV
// with core.exportVariable.
func laneStartupStep(context laneStepContext, step workflowStep) bool {
	_, reviewed := laneReviewedActions[step.Uses]
	return context.job.Container.Kind != 0 || step.Uses != "" && !reviewed || strings.Contains(step.Run, "${{") ||
		strings.Contains(laneToolLines(context, step), "GITHUB_PATH") ||
		slices.ContainsFunc(strings.Split(step.Run, "\n"), func(line string) bool {
			write := githubEnvWrite.FindStringSubmatch(line)
			return write != nil && startupEnvName(write[1])
		})
}

// laneEvents returns the events a workflow's on names, sorted: a scalar's
// one, a list's items or a map's keys.
func laneEvents(on yaml.Node) []string {
	var events []string
	switch on.Kind {
	case yaml.ScalarNode:
		events = append(events, on.Value)
	case yaml.SequenceNode:
		for _, each := range on.Content {
			events = append(events, each.Value)
		}
	case yaml.MappingNode:
		for at := 0; at < len(on.Content); at += 2 {
			events = append(events, on.Content[at].Value)
		}
	}
	slices.Sort(events)
	return slices.Compact(slices.DeleteFunc(events, func(event string) bool { return event == "" }))
}

// laneIfContext is a context an if reads, or a status function it calls.
var laneIfContext = regexp.MustCompile(`\b(?:github|env|vars|needs|steps|matrix|inputs|strategy|runner|job|jobs|secrets)\s*\.|\b(?:always|success|failure|cancelled)\s*\(`)

// laneReviewedActions are the actions a uses step may run before a lane with
// the lane still read, each by the exact uses the workflows pin and with why
// it leaves a later step's bash as it is. Another version of one is not
// reviewed.
var laneReviewedActions = map[string]string{
	"actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1":                  "v7.0.1 writes the repository and its git config, and exports no variable",
	"actions/cache/restore@55cc8345863c7cc4c66a329aec7e433d2d1c52a9":             "v6.1.0 restores files to the paths its inputs name and sets outputs, and exports no variable",
	"actions/create-github-app-token@f418cff399f7aef4c2f0ad47e25ca7a6abbdd6fc":   "v3 sets a masked token output, and exports no variable",
	"actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333":         "v8.0.2 writes artifact files to its path input and sets outputs, and exports no variable",
	"actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9":           "v7.0.2 reads files and sets outputs, and exports no variable",
	"anchore/sbom-action/download-syft@dfcb83b97731532d72be422cbc51ee64adb6fd56": "v0.24.4 adds only the directory of the syft it downloads to PATH",
	"docker/login-action@8aa5831fb8d48d8f76594c7ddde61ae58019f550":               "v4.8.0 writes docker credentials, and exports no variable",
	"docker/setup-buildx-action@f87e5991a6d7451dcb8d9637bfbc97413f497069":        "v4.4.1 creates a buildx builder and sets outputs, and exports no variable bash reads",
	"sigstore/cosign-installer@756fe2d284c7292c4e9b62c8a28f1e5629c59532":         "v4.1.3 adds only the directory of the cosign it installs to PATH",
}

// laneCaller is the arguments one command of a step passes to a lane script,
// as the step spells them, or none with read false when the reader cannot
// pair the command with one the step's text spells, as when xargs, find or
// env runs the script.
type laneCaller struct {
	args  []word
	read  bool
	runs  bool // the step runs it whenever the step runs
	gated bool // the step fails when it fails
}

// laneCallers returns the calls of a step's body that run a lane script, each
// command given as EveryShellCommand reads it, with a NUL word before its
// arguments. Each command of the body that spells one, past its assignments
// and redirections, gives its own words; each command no such command
// accounts for gives an unread call. Each call is given once, however many
// commands spell it, since every reader of the calls asks only whether one
// exists.
func laneCallers(body string, commands [][]string, gating laneGating, fails bool) []laneCaller {
	scanned, _, _ := laneScan(body)
	words, spelled := make([][]word, len(scanned)), map[string][]int{} // each command's words past its assignments and redirections, and the commands with each words
	for at, each := range scanned {
		words[at] = laneUnredirectedWords(each.args)
		words[at] = words[at][assignmentPrefix(texts(words[at])):]
		key := laneWordsKey(texts(words[at]))
		spelled[key] = append(spelled[key], at)
	}
	counts := map[string]int{}
	for _, command := range commands {
		counts[laneWordsKey(command)]++
	}
	var calls []laneCaller
	for _, command := range commands {
		count, first := counts[laneWordsKey(command)]
		if !first {
			continue // read at its first copy
		}
		delete(counts, laneWordsKey(command))
		start := slices.Index(command, "\x00")
		matched := spelled[laneWordsKey(slices.Delete(slices.Clone(command), start, start+1))]
		for _, at := range matched {
			calls = append(calls, laneCaller{args: words[at][start:], read: true, runs: gating.certain[at], gated: fails && gating.gates[at]})
		}
		if len(matched) < count {
			calls = append(calls, laneCaller{})
		}
	}
	return calls
}

// laneWordsKey joins words into a string that no other list of words joins
// to, each word after its length.
func laneWordsKey(words []string) string {
	var key strings.Builder
	for _, word := range words {
		key.WriteString(strconv.Itoa(len(word)))
		key.WriteByte(':')
		key.WriteString(word)
	}
	return key.String()
}

// laneSite is where a body runs: a step, with the env names a case may read
// and the events its workflow runs on, or a lane script, with the arguments
// each step that runs it passes; and whether a failure of it fails the job.
type laneSite struct {
	env     map[string]string // the step's env names whose value laneSubjects lets a case read, with that value's github name
	reads   []string          // the env names whose value names the event name
	events  []string          // the events laneReachable finds of those other than workflow_dispatch and workflow_call that start the workflow
	callers []laneCaller
	lane    bool
	gating  bool   // a failure of the body fails its job
	script  string // a lane script's path
}

// laneLibraryRoot is the ${ROOT_DIR}/ or $ROOT_DIR/ in front of a library path.
var laneLibraryRoot = regexp.MustCompile(`^\$(?:ROOT_DIR|\{ROOT_DIR\})/`)

// laneRootPlain is an expansion of ROOT_DIR that cannot assign it: the plain
// $ROOT_DIR or ${ROOT_DIR}, or ${ROOT_DIR with an operator that only reads it,
// as ${ROOT_DIR:-}, ${ROOT_DIR%/} or its length ${#ROOT_DIR} do. ${ROOT_DIR:=x} and ${ROOT_DIR=x}
// assign it, so they are left for laneRootNamed to find.
var laneRootPlain = regexp.MustCompile(`\$ROOT_DIR(?:[^A-Za-z0-9_]|$)|\$\{#?ROOT_DIR(?:\}|:?[-+?]|[#%/^,@])`)

// laneRootNamed is any other mention of ROOT_DIR: an assignment, an export or
// declaration, a read, a for loop, a nameref, an assigning expansion or a
// comment. Like namesRoot in the shared reader, a comment counts.
var laneRootNamed = regexp.MustCompile(`ROOT_DIR`)

// laneHashTables names the arrays bash reads as its command hash and its
// aliases, so BASH_CMDS[bash]=/bin/true binds bash as hash -p does.
var laneHashTables = regexp.MustCompile(`BASH_(?:CMDS|ALIASES)`)

// laneCanonicalRoot is the assignment that pins a lane's root to the
// repository, as the shared reader's canonicalRootDir does for a library
// source. UPS is the climb from the lane's directory to the repository.
const laneCanonicalRoot = `^ROOT_DIR="\$\((?:cd "\$\(dirname "\$\{BASH_SOURCE\[0\]\}"\)/UPS"|CDPATH='' cd -- "\$\{BASH_SOURCE\[0\]%/\*\}/UPS") && pwd(?: -P)?\)"$`

// laneReadonlyRoot is the line after the canonical assignment that makes
// ROOT_DIR readonly. Bash then refuses every later write to it, by any name a
// command computes, as printf -v "${v}DIR", read, local or an arithmetic
// ${v}DIR=1 would make, so this reader need not resolve those names.
var laneReadonlyRoot = regexp.MustCompile(`^(?:readonly|declare -r) ROOT_DIR$`)

// lanePreludeSet is a set command of option words alone, with an optional
// comment, as set -euo pipefail is. A set line that runs another command, as
// set -e; cd /tmp does, or opens a definition or a group around the root
// assignment, is no prelude, so the root is not pinned.
var lanePreludeSet = regexp.MustCompile(`^set(?:[ \t]+(?:[-+][A-Za-z]+|[a-z]+))*[ \t]*(?:#.*)?$`)

// laneEntryGuard is the entry guard's line, with REL for the path of the
// script that holds it, which the guard checks the script's own path ends
// with, so the root it prints is the tree that holds the script.
const laneEntryGuard = `workcell_entry_root="$(shopt -s nullglob && f="${BASH_SOURCE[0]}" r=REL && y=/usr/bin/find && { [[ -x "${y}" ]] || y=/bin/find; } && i=/usr/bin/id && { [[ -x "${i}" ]] || i=/bin/id; } && l=/bin/ls && { [[ -x "${l}" ]] || l=/usr/bin/ls; } && e=/usr/bin/getent && { [[ -x "${e}" ]] || e=/bin/getent; } && { [[ "${f}" == /* ]] || f="${PWD}/${f}"; } && cd -P -- "${f%/*}/" && d="${PWD}" && p="${d%/}/${f##*/}" && root="${p%/"${r}"}" && [[ -n "${root}" && "${root}/${r}" == "${p}" ]] && set -- "${p}" && f="${f%/*}" && while ((${#d} >= ${#root})); do cd -L -- "${f}/" && cd -P . && [[ "${PWD}" == "${d}" ]] && set -- "$@" "${d}" && d="${d%/*}" f="${f}/.." || exit 1; done && for h in scripts scripts/ci scripts/ci/lib scripts/lib scripts/lib/launcher runtime/container; do [[ ! -e "${root}/${h}" && ! -L "${root}/${h}" ]] || set -- "$@" "${root}/${h}" "${root}/${h}"/*; done && q="${root%/*}" && a=(/) && while [[ -n "${q}" ]]; do a+=("${q}") && q="${q%/*}"; done && { u="$(LC_ALL=C "${i}")" || u=""; } && g=(-perm -020) && { [[ "${u}" =~ ^uid=[0-9]+\(([^\)]+)\)\ gid=([0-9]+)\( ]] && n="${BASH_REMATCH[1]}" k="${BASH_REMATCH[2]}" && w="$(LC_ALL=C "${e}" group "${k}")" && [[ "${w}" == "${n}:"*":${k}:" ]] && j=$'\n' && o="${j}$(LC_ALL=C "${e}" passwd)" && o="${o//"${j}${n}:"/${j}#:#:#:#:}" && x=$'\n[^:\n]*:[^:\n]*:[^:\n]*:'"${k}:" && [[ ! "${o}" =~ ${x} ]] && g+=(! -gid "${k}") || :; } && { [[ "${OSTYPE}" != darwin* ]] || g+=(! -gid 80); } && bad="$("${y}" "$@" -maxdepth 0 \( ! -type d ! -type f -o ! -uid "${EUID}" ! -uid 0 -o "${g[@]}" -o -perm -002 \) -print)" && [[ -z "${bad}" ]] && bad="$("${y}" "${a[@]}" -maxdepth 0 \( ! -type d -o ! -uid "${EUID}" ! -uid 0 -o \( "${g[@]}" -o -perm -002 \) ! -perm -1000 \) -print)" && [[ -z "${bad}" ]] && if [[ "${OSTYPE}" == darwin* ]]; then z="$(LC_ALL=C "${l}" -lde -- "$@" "${a[@]}")" && x=$' allow ([^\n]*,)?(write|append|add_file|add_subdirectory|delete|delete_child|writeattr|writeextattr|writesecurity|chown)(,|\n|$)' && [[ ! "${z}" =~ ${x} ]]; else z="$(LC_ALL=C "${l}" -ld -- "$@" "${a[@]}")" && [[ $'\n'"${z}" != *$'\n'?????w????+* ]]; fi && printf '%s\n' "${root}")" || workcell_entry_root="" # fail-closed: an empty root stops the script below`

// laneEntryStop is the guard's stop, around a laneEntryMessage, and
// laneEntryMessage is an echo of a quoted message that expands nothing but
// the script's path, so the stop runs no other command.
var (
	laneEntryStop    = []string{`[[ -n "${workcell_entry_root}" ]] || {`, "  exit 2", "}"}
	laneEntryMessage = regexp.MustCompile(`^  echo "(?:[^"$\x60\\]|\$\{BASH_SOURCE\[0\]\})*" >&2$`)
)

// laneEntryRoot is the line that assigns ROOT_DIR the root the entry guard
// checked, and laneEntryAssigned the command this reader reads in its place.
const (
	laneEntryRoot     = `ROOT_DIR="${workcell_entry_root}"`
	laneEntryAssigned = ": workcell-lane-root-assigned"
)

// laneEntryNamed is workcell_entry_root, which an entry guard's lane is read
// with spelled ROOT_DIR, so any spelling left names it in a way that one
// replacement does not read, as "workcell_entry_"root does.
var laneEntryNamed = regexp.MustCompile(`workcell_entry_root`)

// laneEntrySpelled returns text with workcell_entry_root spelled ROOT_DIR.
func laneEntrySpelled(text string) string {
	return strings.ReplaceAll(text, "workcell_entry_root", "ROOT_DIR")
}

// laneLibrary is a repository library a lane sources, by its path and text.
type laneLibrary struct{ path, text string }

// laneRootPinned reports whether ${ROOT_DIR} in the lane script rel names the
// repository root at each command after the prelude, and returns the text
// this reader reads for the lane and each repository library the lane
// sources. The root is pinned when the first line that is not a comment, a
// blank line or a lanePreludeSet is the canonical assignment for the lane's
// directory, the next line makes ROOT_DIR readonly, and laneRootLibraries
// finds the lane past those lines and its libraries leave it pinned. A lane
// whose first such line is the entry guard is read by laneEntryPinned.
func laneRootPinned(root *os.File, rel, body string) (bool, string, []laneLibrary, error) {
	if stripped, guarded := laneEntryStripped(body, rel); guarded {
		return laneEntryPinned(root, body, stripped)
	}
	ups := strings.TrimSuffix(strings.Repeat("../", strings.Count(rel, "/")), "/")
	canonical := regexp.MustCompile(strings.ReplaceAll(laneCanonicalRoot, "UPS", regexp.QuoteMeta(ups)))
	lines := strings.Split(body, "\n")
	at := slices.IndexFunc(lines, laneStatement)
	if at < 0 || at+1 >= len(lines) || !canonical.MatchString(lines[at]) || !laneReadonlyRoot.MatchString(lines[at+1]) {
		return false, body, nil, nil
	}
	lines[at], lines[at+1] = "", ""
	libraries, pinned, err := laneRootLibraries(root, strings.Join(lines, "\n"), false, false)
	return pinned, body, libraries, err
}

// laneStatement reports whether a line is past the prelude: neither blank,
// a comment nor a lanePreludeSet.
func laneStatement(line string) bool {
	trimmed := strings.TrimSpace(line)
	return trimmed != "" && !strings.HasPrefix(trimmed, "#") && !lanePreludeSet.MatchString(trimmed)
}

// laneEntryStripped returns text with its entry guard and the guard's stop
// blank, and whether text holds them: its first line past the prelude is the
// guard for rel, and the next lines are the stop exactly. The guard sets
// workcell_entry_root to the root of the tree that holds rel, or to "" when
// the script does not run from its own place in a tree no other user can
// write, as for a library sourced by any other path, and the stop then
// exits 2. Past them, workcell_entry_root holds the root or the shell has
// ended, as this reader reads a repository library under the root.
func laneEntryStripped(text, rel string) (string, bool) {
	lines := strings.Split(text, "\n")
	at := slices.IndexFunc(lines, laneStatement)
	if at < 0 || at+4 >= len(lines) || lines[at] != strings.Replace(laneEntryGuard, "REL", rel, 1) || lines[at+1] != laneEntryStop[0] ||
		!laneEntryMessage.MatchString(lines[at+2]) || lines[at+3] != laneEntryStop[1] || lines[at+4] != laneEntryStop[2] {
		return text, false
	}
	for line := at; line <= at+4; line++ {
		lines[line] = ""
	}
	return strings.Join(lines, "\n"), true
}

// laneEntryPinned reads a lane that laneEntryStripped finds guarded. The root
// is pinned when laneRootLibraries finds that the lane and its libraries name
// workcell_entry_root and ROOT_DIR only in expansions that only read them,
// but for the first laneEntryRoot line, which assigns ROOT_DIR the root.
// ROOT_DIR keeps any value it inherits until that line runs, so no text
// before the line, nor a library that text sources, names ROOT_DIR, and
// laneReadable reads the lane only where the line runs whenever the lane
// does, outside every branch, loop, group, function and list. The lane and
// its libraries are then read with workcell_entry_root spelled ROOT_DIR, as
// both hold the root wherever a read of either may run, with
// laneEntryAssigned for the line.
func laneEntryPinned(root *os.File, body, stripped string) (bool, string, []laneLibrary, error) {
	lines := strings.Split(stripped, "\n")
	assigned := slices.Index(lines, laneEntryRoot)
	before := stripped
	if assigned >= 0 {
		before, lines[assigned] = strings.Join(lines[:assigned], "\n"), ""
	}
	if named, opaque := namesShellVariable(before, laneRootNamed.MatchString); named || opaque {
		return false, body, nil, nil
	}
	if _, pinned, err := laneRootLibraries(root, laneEntrySpelled(before), true, true); !pinned || err != nil {
		return false, body, nil, err
	}
	text := laneEntrySpelled(strings.Join(lines, "\n"))
	libraries, pinned, err := laneRootLibraries(root, text, true, false)
	if !pinned || err != nil || strings.Contains(text, laneEntryAssigned) {
		return false, body, nil, err
	}
	if assigned >= 0 {
		lines = strings.Split(text, "\n")
		lines[assigned] = laneEntryAssigned
		text = strings.Join(lines, "\n")
	}
	return true, text, libraries, nil
}

// laneRootLibraries returns each repository library that text sources, and
// whether text and every such library leave ROOT_DIR pinned: none names
// ROOT_DIR other than in an expansion that only reads it, as
// laneRootReadOnly reads text, and each is a library this reader can open
// under the root. A library is read past its own entry guard, for its own
// path, as laneEntryStripped blanks it. For an entry guard's lane, each
// library is read with workcell_entry_root spelled ROOT_DIR, no spelling of
// workcell_entry_root may be left, and with early no library's own text may
// name ROOT_DIR at all.
func laneRootLibraries(root *os.File, text string, entry, early bool) ([]laneLibrary, bool, error) {
	names := laneRootReadOnly
	if entry {
		names = func(text string) bool { return laneRootReadOnly(text) || laneEntryNamed.MatchString(text) }
	}
	pinned := func(text string) (bool, error) {
		if named, opaque := namesShellVariable(text, names); opaque {
			return false, errLaneBraces
		} else if named {
			return false, nil
		}
		return true, nil
	}
	if ok, err := pinned(text); !ok {
		return nil, false, err
	}
	var libraries []laneLibrary
	seen := map[string]bool{}
	for pending := []string{text}; len(pending) > 0; pending = pending[1:] {
		parts, complete := libraryParts(pending[0])
		if !complete {
			return nil, false, fmt.Errorf("lane wiring is unreadable: a lane nests function definitions deeper than this reader parses")
		}
		for _, part := range parts {
			for _, words := range part.commands {
				library, fixed := laneLibraryPath(words)
				if !fixed || seen[library] {
					continue
				}
				seen[library] = true
				parent, err := rootio.OpenDirAtNoFollow(root, path.Dir(library))
				if err != nil {
					return nil, false, nil
				}
				content, err := rootio.ReadFileAtNoFollow(parent, path.Base(library), "lane library", 1<<20)
				_ = parent.Close()
				if err != nil {
					return nil, false, nil
				}
				read, _ := laneEntryStripped(string(content), library)
				if early {
					if named, opaque := namesShellVariable(read, laneRootNamed.MatchString); named || opaque {
						return nil, false, nil
					}
				}
				if entry {
					read = laneEntrySpelled(read)
				}
				if ok, err := pinned(read); !ok {
					return nil, false, err
				}
				libraries, pending = append(libraries, laneLibrary{library, read}), append(pending, read)
			}
		}
	}
	return libraries, true, nil
}

// lanePart is the commands of one part of a text: outside every function,
// where function is "", or in the body of the function named function.
type lanePart struct {
	function string
	text     string // the body, past every nested definition
	commands [][]string
}

// libraryParts returns the commands of text outside every function it
// defines, then those of each function body on its own, nested ones too,
// since a library's function runs only when a caller runs it. Each nested
// body is read again on its own, so the bytes it reads are charged to a budget
// linear in the text's length; complete is false once that runs out.
func libraryParts(text string) (parts []lanePart, complete bool) {
	var functions, bodies []string
	budget := 16*len(text) + 1<<16
	var split func(function, text string) bool
	split = func(function, text string) bool {
		if budget -= len(text) + 1; budget < 0 {
			return false
		}
		for _, part := range functionBodies(flattenSubstitutions(heredocsAsHereStrings(text))) {
			if part.name == "" {
				functions, bodies = append(functions, function), append(bodies, part.text)
			} else if !split(part.name, part.text) { // a nested definition binds when its outer function runs
				return false
			}
		}
		return true
	}
	if !split("", text) {
		return nil, false
	}
	for at, commands := range laneCommands(bodies...) {
		parts = append(parts, lanePart{functions[at], bodies[at], commands})
	}
	return parts, true
}

// laneCommands returns the commands EveryShellCommand reads in each text.
func laneCommands(texts ...string) [][][]string {
	commands := make([][][]string, len(texts))
	for at, text := range texts {
		commands[at] = EveryShellCommand(text)
	}
	return commands
}

// laneRootReadOnly reports whether text names ROOT_DIR other than in an
// expansion that only reads it, which namesShellVariable applies to text.
func laneRootReadOnly(text string) bool {
	return laneRootNamed.MatchString(laneRootPlain.ReplaceAllString(text, ""))
}

// namesShellVariable reports whether names holds for text: for its own text,
// for that text with each backslash-newline removed, as bash joins
// ROOT\<newline>_DIR, or for a word read without its quotes, in each word its
// brace expansion makes, as export ROOT{_,}DIR does. A brace expansion this
// reader does not expand may spell any name, so opaque reports it.
func namesShellVariable(text string, names func(string) bool) (named, opaque bool) {
	joined := strings.ReplaceAll(text, "\\\n", "")
	if names(text) || names(joined) {
		return true, false
	}
	for line := range strings.Lines(joined) {
		words, _, _, _, _, _ := shellWords(strings.TrimSuffix(line, "\n"), nil)
		for _, each := range words {
			variants, unread := braceVariants(each.text, each.syntax)
			if unread {
				return false, true
			}
			if slices.ContainsFunc(variants, names) {
				return true, false
			}
		}
	}
	return false, false
}

// braceLimit bounds the words braceVariants makes and braceWordLimit the bytes
// of a word with a group it expands, so a long or deeply grouped word costs a
// fixed amount of work.
const braceLimit, braceWordLimit = 256, 4096

// braceSequence is the body of a sequence expression, as in {a..z}, {1..9}
// or {a..z..2}.
var braceSequence = regexp.MustCompile(`^(?:-?[0-9]+\.\.-?[0-9]+|([A-Za-z])\.\.([A-Za-z]))(?:\.\.(-?[0-9]+))?$`)

// braceVariants returns the words bash's brace expansion makes of one word,
// read from its syntax, so a quoted brace or comma is text and the { of a ${
// expansion opens none. A letter sequence such as {a..e} makes a word for each
// letter. A number sequence makes digits, which spell no name, so one 0 stands
// for it. A word with a group that is over braceWordLimit bytes, or whose
// groups may make more than braceLimit words, is opaque: this reader does not
// expand it. A word with no group is itself at any length. One pass matches
// every brace, and the product of each group's alternatives bounds the words
// before any is made.
func braceVariants(text, syntax string) (variants []string, opaque bool) {
	type group struct {
		open, end    int
		commas       []int
		alternatives []string // the words of a sequence
	}
	var groups, stack []group
	expansion := map[int]bool{} // the { of a ${ expansion
	product := 1
	for at := 0; at < len(syntax); at++ {
		switch syntax[at] {
		case '{':
			expansion[at] = at > 0 && syntax[at-1] == '$'
			stack = append(stack, group{open: at})
		case ',':
			if len(stack) > 0 && !expansion[stack[len(stack)-1].open] {
				stack[len(stack)-1].commas = append(stack[len(stack)-1].commas, at)
			}
		case '}':
			if len(stack) == 0 {
				continue
			}
			closed := stack[len(stack)-1]
			stack, closed.end = stack[:len(stack)-1], at
			if expansion[closed.open] {
				continue
			}
			count := len(closed.commas) + 1
			if match := braceSequence.FindStringSubmatch(syntax[closed.open+1 : at]); count == 1 && match != nil {
				closed.alternatives = []string{"0"}
				if match[1] != "" {
					first, last, step := int(match[1][0]), int(match[2][0]), 1
					if increment, err := strconv.Atoi(match[3]); err == nil && increment != 0 {
						step = max(increment, -increment)
					}
					if last < first {
						step = -step
					}
					closed.alternatives = nil
					for letter := first; (last-letter)*step >= 0; letter += step {
						closed.alternatives = append(closed.alternatives, string(rune(letter)))
					}
				}
				count = len(closed.alternatives)
			} else if count == 1 {
				continue
			}
			if product *= count; product > braceLimit {
				return nil, true
			}
			groups = append(groups, closed)
		}
	}
	if len(groups) == 0 {
		return []string{text}, false
	}
	if len(syntax) > braceWordLimit {
		return nil, true
	}
	first := slices.MinFunc(groups, func(a, b group) int { return a.open - b.open })
	var texts, syntaxes []string
	for index, start := range append([]int{first.open}, first.commas...) {
		stop := first.end
		if index < len(first.commas) {
			stop = first.commas[index]
		}
		texts, syntaxes = append(texts, text[start+1:stop]), append(syntaxes, syntax[start+1:stop])
	}
	if first.alternatives != nil {
		texts, syntaxes = first.alternatives, first.alternatives
	}
	for index := range texts {
		more, unread := braceVariants(text[:first.open]+texts[index]+text[first.end+1:], syntax[:first.open]+syntaxes[index]+syntax[first.end+1:])
		if variants = append(variants, more...); unread || len(variants) > braceLimit {
			return nil, true
		}
	}
	return variants, false
}

// laneSource is a source of a fixed repository path, whose text this check reads as a lane of its own when it is one.
var laneSource = regexp.MustCompile(`^\$(?:ROOT_DIR|\{ROOT_DIR\})/[A-Za-z0-9_./-]+$`)

// laneCommand returns the words from the command word a command runs, past
// its assignments and any command, builtin or time in front of it, so builtin
// hash -p and command builtin source are read as hash -p and source.
func laneCommand(words []string) []string {
	return unwrapBuiltins(words[assignmentPrefix(words):])
}

// laneLibraryPath returns the repository path that a source of a fixed
// ${ROOT_DIR}/ path reads, cleaned, as source "${ROOT_DIR}"/scripts/lib/x.sh
// reads scripts/lib/x.sh, and whether the command is such a source.
func laneLibraryPath(words []string) (string, bool) {
	command := laneCommand(words)
	if len(command) < 2 || command[0] != "source" && command[0] != "." || !laneSource.MatchString(command[1]) || strings.Contains(command[1], "..") {
		return "", false
	}
	return path.Clean(laneLibraryRoot.ReplaceAllString(command[1], "")), true
}

// stepWorkDir returns the directory a step's run: body starts in, relative to
// the checkout: the step's working-directory, else the job default, else the
// workflow default.
func stepWorkDir(document workflowDocument, job workflowJob, step workflowStep) (string, error) {
	if step.WorkDir != "" {
		return step.WorkDir, nil
	}
	var defaults workflowDefaults
	if job.Defaults.Kind != 0 {
		if err := job.Defaults.Decode(&defaults); err != nil {
			return "", err
		}
	}
	if dir := defaults.Run["working-directory"]; dir != "" {
		return dir, nil
	}
	return document.Def.Run["working-directory"], nil
}

// readLaneFiles reads each matched file of dir, keyed by its repository path.
// It follows no symlink, so a lane cannot borrow text from outside the
// repository, and a dir with no match fails.
func readLaneFiles(root *os.File, dir string, matches []string) (map[string][]byte, error) {
	if len(matches) == 0 {
		return nil, fmt.Errorf("no lane file matches in %s", dir)
	}
	parent, err := rootio.OpenDirAtNoFollow(root, dir)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	files := map[string][]byte{}
	for _, match := range matches {
		name := filepath.Base(match)
		if files[dir+"/"+name], err = rootio.ReadFileAtNoFollow(parent, name, "lane file", 1<<20); err != nil {
			return nil, err
		}
	}
	return files, nil
}
