// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/omkhar/workcell/internal/adapters"
	"github.com/omkhar/workcell/internal/providerpolicy"
	"github.com/omkhar/workcell/internal/rootio"
)

const (
	flagHelpMaxBytes          = 4 << 20 // the pinned CLIs print under 100 KiB of help
	flagReconcileMaxNew       = 50      // more new options is not a routine release
	flagReconcileMaxCommands  = 10      // more new commands is not a routine release
	flagReconcileMaxNameBytes = 64      // keeps long help words out of the manifest
	providerPolicyGenPath     = "internal/providerpolicy/adapters_gen.go"
	// flagProbeMarker starts each line that scripts/check-flag-inventory.sh
	// --reconcile adds to a help file, followed by the base name of the help
	// directory, which the CLI cannot know: "<marker> <dir> begin|gone <sub>".
	flagProbeMarker = "workcell-flag-probe"
)

// flagArrayElementLineRE matches one line of a [flags] array that the
// reconcile edits: two spaces, then quoted options, each with a comma.
var flagArrayElementLineRE = regexp.MustCompile(`^  "[^"\\ ]+",(?: "[^"\\ ]+",)*$`)

// flagChange is the [flags] change of one certified adapter. gone are the
// subcommands that left the CLI; commands are the new deny_commands entries:
// gone, then each new command of the help.
type flagChange struct {
	id                string
	denied, unallowed []string
	gone, commands    []string
}

type pendingWrite struct {
	path string
	data []byte
}

// ReconcileFlagInventory renders the flag fixture of each certified adapter
// from helpDir/<id>.help and returns one log line for each change. It never
// allows an option or a command. A new option that the manifest does not
// classify goes to [flags] deny, which each certified policy refuses
// (manifestDenied). A new top-level command of the help goes to [flags]
// deny_commands, which each policy refuses (providerpolicy checkCommand). So
// does each name of the Codex subcommand fixture that no Codex policy set
// classifies (unclassifiedCodexCommands), under the same caps. A
// subcommand whose help fails and that left the command list moves from
// [flags] subcommands to deny_commands. An option that left the help leaves
// [flags] allow. It checks each change before it writes a file. It runs
// CheckFlagInventory after the writes, so on that error the tree holds them,
// and the refresh step fails.
func ReconcileFlagInventory(root, helpDir string) (string, error) {
	manifests, err := adapters.LoadManifests(filepath.Join(root, "adapters"))
	if err != nil {
		return "", err
	}
	updated := slices.Clone(manifests)
	var changes []flagChange
	var writes []pendingWrite
	var log strings.Builder
	for i, m := range manifests {
		if m.Tier != "certified" {
			continue
		}
		fixturePath := FlagFixturePath(root, m.ID)
		_, oldFlags, err := readFlagFixture(fixturePath, m.ID)
		if err != nil {
			return "", err
		}
		helpPath := filepath.Join(helpDir, m.ID+".help")
		raw, err := rootio.ReadFileNoFollow(helpPath, "CLI help output", flagHelpMaxBytes)
		if err != nil {
			return "", fmt.Errorf("%s: %w", helpPath, err)
		}
		help, gone, err := splitFlagProbeHelp(m, string(raw)+"\n", filepath.Base(helpDir))
		if err != nil {
			return "", err
		}
		probed := m
		probed.Flags.Subcommands = slices.DeleteFunc(slices.Clone(m.Flags.Subcommands), func(sub string) bool { return slices.Contains(gone, sub) })
		probed.Flags.DenyCommands = append(slices.Clone(m.Flags.DenyCommands), gone...)
		rendered, newCommands, err := renderFlagFixtureFromHelpText(root, probed, help)
		if err != nil {
			return "", err
		}
		var sourceCommands []string
		if m.ID == "codex" {
			// clap also dispatches on hidden commands and aliases, which the
			// help omits, so the Codex source fixture names more commands.
			if sourceCommands, err = unclassifiedCodexCommands(root, probed, newCommands); err != nil {
				return "", err
			}
			newCommands = append(newCommands, sourceCommands...)
		}
		if len(newCommands) > flagReconcileMaxCommands {
			return "", fmt.Errorf("%s help adds %d commands, more than the %d a refresh classifies; classify them in adapters/%s/adapter.toml [flags]", m.ID, len(newCommands), flagReconcileMaxCommands, m.ID)
		}
		for _, command := range newCommands {
			if len(command) > flagReconcileMaxNameBytes {
				return "", fmt.Errorf("%s help adds command %.64s... longer than %d bytes", m.ID, command, flagReconcileMaxNameBytes)
			}
		}
		_, newFlags, err := parseFlagFixture(fixturePath, m.ID, rendered)
		if err != nil {
			return "", err
		}
		change, added := flagChange{id: m.ID, gone: gone, commands: append(slices.Clone(gone), newCommands...)}, 0
		for _, flag := range newFlags {
			if slices.Contains(oldFlags, flag) {
				continue
			}
			added++
			if len(flag) > flagReconcileMaxNameBytes {
				return "", fmt.Errorf("%s help adds option %.64s... longer than %d bytes", m.ID, flag, flagReconcileMaxNameBytes)
			}
			if !slices.Contains(m.Flags.Allow, flag) && !slices.Contains(m.Flags.Deny, flag) {
				change.denied = append(change.denied, flag)
			}
		}
		if added > flagReconcileMaxNew {
			return "", fmt.Errorf("%s help adds %d options, more than the %d a refresh classifies; classify them in adapters/%s/adapter.toml [flags]", m.ID, added, flagReconcileMaxNew, m.ID)
		}
		for _, flag := range oldFlags {
			if !slices.Contains(newFlags, flag) && slices.Contains(m.Flags.Allow, flag) {
				change.unallowed = append(change.unallowed, flag)
			}
		}
		writes = append(writes, pendingWrite{fixturePath, rendered})
		if len(change.denied)+len(change.unallowed)+len(change.commands) == 0 {
			continue
		}
		next, content, err := reconcileManifest(root, m, change)
		if err != nil {
			return "", err
		}
		updated[i] = next
		changes = append(changes, change)
		writes = append(writes, pendingWrite{filepath.Join(root, "adapters", m.ID, "adapter.toml"), content})
		for _, flag := range change.denied {
			fmt.Fprintf(&log, "%s: new option, denied: %s\n", m.ID, flag)
		}
		for _, flag := range change.unallowed {
			fmt.Fprintf(&log, "%s: option left the help, removed from allow: %s\n", m.ID, flag)
		}
		for _, sub := range gone {
			fmt.Fprintf(&log, "%s: subcommand left the help, moved to deny_commands: %s\n", m.ID, sub)
		}
		for _, command := range newCommands {
			if slices.Contains(sourceCommands, command) {
				fmt.Fprintf(&log, "%s: new command in the CLI source, denied: %s\n", m.ID, command)
			} else {
				fmt.Fprintf(&log, "%s: new command, denied: %s\n", m.ID, command)
			}
		}
	}
	if err := checkReconciledVerdicts(manifests, updated, changes); err != nil {
		return "", err
	}
	gen, err := adapters.RenderProviderPolicyGo(updated)
	if err != nil {
		return "", err
	}
	writes = append(writes, pendingWrite{filepath.Join(root, providerPolicyGenPath), gen})
	for _, w := range writes {
		parent, cleaned, err := rootio.OpenParentDirectoryNoFollow(w.path)
		if err != nil {
			return "", err
		}
		err = rootio.WriteFileAtomicAtNoFollow(parent, filepath.Base(cleaned), w.data, 0o644, ".flag-reconcile-")
		parent.Close()
		if err != nil {
			return "", err
		}
	}
	return log.String(), CheckFlagInventory(root)
}

// unclassifiedCodexCommands returns each name of the Codex subcommand
// fixture, in fixture order, that no Codex policy set classifies and that is
// not in the deny_commands of m or in help, the new commands of the help.
// The pin updater adds the new names of the CLI source to that fixture
// (updateCodexSubcommandFixture).
func unclassifiedCodexCommands(root string, m adapters.Manifest, help []string) ([]string, error) {
	data, err := rootio.ReadFileNoFollow(filepath.Join(root, scopeGuardCodexFixture), "Codex subcommand fixture", 1<<20)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", scopeGuardCodexFixture, err)
	}
	names, err := codexFixtureNames(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", scopeGuardCodexFixture, err)
	}
	var out []string
	for _, name := range names {
		if !codexPolicyClassifies(name) && !slices.Contains(m.Flags.DenyCommands, name) && !slices.Contains(help, name) {
			out = append(out, name)
		}
	}
	return out, nil
}

// codexPolicyClassifies reports whether name is in the allowed, GUI or denied
// subcommand set of the Codex policy, which a person reviews.
func codexPolicyClassifies(name string) bool {
	return slices.Contains(providerpolicy.CodexAllowedSubcommands, name) ||
		slices.Contains(providerpolicy.CodexGUISubcommands, name) ||
		slices.Contains(providerpolicy.CodexDeniedSubcommands, name)
}

// splitFlagProbeHelp reads the marker lines that check-flag-inventory.sh
// --reconcile writes to the help of adapter m: "<marker> <dir> begin <sub>"
// before the help of each subcommand, and "<marker> <dir> gone <sub>" when
// that help failed. It returns the help without the marker lines and without
// the output of each failed subcommand, and the failed subcommands. A failed
// subcommand that the top-level help still lists is an error: the probe, not
// the CLI, failed.
func splitFlagProbeHelp(m adapters.Manifest, help, dir string) (string, []string, error) {
	var top, out strings.Builder
	var gone []string
	section, sections := "", map[string]string{}
	var order []string
	for _, line := range strings.SplitAfter(help, "\n") {
		// A marker line is the four words "<marker> <dir> <verb> <sub>".
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != flagProbeMarker || fields[1] != dir {
			if section == "" {
				top.WriteString(line)
			} else {
				sections[section] += line
			}
			continue
		}
		verb, sub := "", ""
		if len(fields) == 4 {
			verb, sub = fields[2], fields[3]
		}
		if !slices.Contains(m.Flags.Subcommands, sub) || verb != "begin" && verb != "gone" || verb == "gone" && sub != section {
			return "", nil, fmt.Errorf("%s help has a probe marker line that the reconcile does not read: %q", m.ID, strings.TrimSuffix(line, "\n"))
		}
		if verb == "begin" {
			if slices.Contains(order, sub) {
				return "", nil, fmt.Errorf("%s help probes %s twice", m.ID, sub)
			}
			section = sub
			order = append(order, sub)
		} else if !slices.Contains(gone, sub) {
			gone = append(gone, sub)
		}
	}
	if len(gone) > 0 {
		listed, err := ParseHelpCommands(top.String(), m.Binary)
		if err != nil {
			return "", nil, fmt.Errorf("%s: %w", m.ID, err)
		}
		for _, sub := range gone {
			if slices.Contains(listed, sub) {
				return "", nil, fmt.Errorf("%s %s --help failed, but the %s help still lists %s", m.Binary, sub, m.ID, sub)
			}
		}
	}
	out.WriteString(top.String())
	for _, sub := range order {
		if !slices.Contains(gone, sub) {
			out.WriteString(sections[sub])
		}
	}
	return out.String(), gone, nil
}

// reconcileManifest edits the [flags] arrays of adapter m in place
// (reconcileFlagsText) and proves, by parsing the edited text, that the edit
// changed only those lists and only as change says.
func reconcileManifest(root string, m adapters.Manifest, change flagChange) (adapters.Manifest, []byte, error) {
	path := filepath.Join(root, "adapters", m.ID, "adapter.toml")
	content, err := rootio.ReadFileNoFollow(path, "adapter manifest", 1<<20)
	if err != nil {
		return adapters.Manifest{}, nil, err
	}
	text, err := reconcileFlagsText(string(content), change)
	if err != nil {
		return adapters.Manifest{}, nil, fmt.Errorf("%s: %w", path, err)
	}
	next, err := adapters.ParseManifest(path, []byte(text))
	if err != nil {
		return adapters.Manifest{}, nil, fmt.Errorf("reconciled %w", err)
	}
	want := m
	want.Flags.Allow = slices.DeleteFunc(slices.Clone(m.Flags.Allow), func(flag string) bool { return slices.Contains(change.unallowed, flag) })
	want.Flags.Deny = append(slices.Clone(m.Flags.Deny), change.denied...)
	want.Flags.Subcommands = slices.DeleteFunc(slices.Clone(m.Flags.Subcommands), func(sub string) bool { return slices.Contains(change.gone, sub) })
	want.Flags.DenyCommands = append(slices.Clone(m.Flags.DenyCommands), change.commands...)
	if !reflect.DeepEqual(normalizedFlags(next), normalizedFlags(want)) {
		return adapters.Manifest{}, nil, fmt.Errorf("%s: the reconciled manifest changes more than the [flags] reconcile", path)
	}
	return next, []byte(text), nil
}

// reconcileFlagsText is the text edit of the flag reconcile, which the
// provider tree check makes again: gone options leave allow, new options join
// deny, gone subcommands leave subcommands, and new commands join
// deny_commands. It never adds to allow, subcommands or other_commands.
func reconcileFlagsText(text string, change flagChange) (string, error) {
	text, err := editFlagsArray(text, "allow", change.unallowed, nil)
	if err == nil {
		text, err = editFlagsArray(text, "deny", nil, change.denied)
	}
	if err == nil {
		text, err = editFlagsArray(text, "subcommands", change.gone, nil)
	}
	if err == nil {
		text, err = editFlagsArray(text, "deny_commands", nil, change.commands)
	}
	return text, err
}

// normalizedFlags is m with each empty [flags] list nil, so an empty
// multi-line array and an absent key compare equal.
func normalizedFlags(m adapters.Manifest) adapters.Manifest {
	for _, list := range []*[]string{&m.Flags.Subcommands, &m.Flags.OtherCommands, &m.Flags.DenyCommands, &m.Flags.Allow, &m.Flags.Deny} {
		if len(*list) == 0 {
			*list = nil
		}
	}
	return m
}

// editFlagsArray removes each option in remove from the multi-line array key
// of the [flags] table, and adds each option in add on a line of its own
// before the closing bracket. Other lines keep their layout. Any other layout
// of the array is an error: a person edits it.
func editFlagsArray(content, key string, remove, add []string) (string, error) {
	if len(remove)+len(add) == 0 {
		return content, nil
	}
	lines := strings.SplitAfter(content, "\n")
	table := slices.Index(lines, "[flags]\n")
	if table < 0 {
		return "", errors.New("no [flags] table")
	}
	start, closing := -1, -1
	for i := table + 1; i < len(lines) && !strings.HasPrefix(lines[i], "["); i++ {
		if strings.HasPrefix(lines[i], key+" ") || strings.HasPrefix(lines[i], key+"=") {
			if start >= 0 || lines[i] != key+" = [\n" {
				return "", fmt.Errorf("[flags] %s is not one multi-line array that the refresh can edit", key)
			}
			start = i
		}
	}
	if start < 0 {
		return "", fmt.Errorf("no [flags] %s array", key)
	}
	for i := start + 1; i < len(lines) && closing < 0; i++ {
		if lines[i] == "]\n" {
			closing = i
		} else if !flagArrayElementLineRE.MatchString(strings.TrimSuffix(lines[i], "\n")) {
			return "", fmt.Errorf("[flags] %s line %q is not a list of quoted options that the refresh can edit", key, strings.TrimSuffix(lines[i], "\n"))
		}
	}
	if closing < 0 {
		return "", fmt.Errorf("[flags] %s array has no closing bracket on a line of its own", key)
	}
	found := map[string]int{}
	out := slices.Clone(lines[:start+1])
	for _, line := range lines[start+1 : closing] {
		var kept []string
		for _, field := range strings.Fields(line) {
			if token := strings.Trim(field, `",`); slices.Contains(remove, token) {
				found[token]++
			} else {
				kept = append(kept, field)
			}
		}
		if len(kept) > 0 {
			out = append(out, "  "+strings.Join(kept, " ")+"\n")
		}
	}
	for _, token := range remove {
		if found[token] != 1 {
			return "", fmt.Errorf("[flags] %s lists %s %d times, want once", key, token, found[token])
		}
	}
	for _, token := range add {
		out = append(out, fmt.Sprintf("  %q,\n", token))
	}
	return strings.Join(append(out, lines[closing:]...), ""), nil
}

// checkReconciledVerdicts runs the provider policies on the old and the
// reconciled manifests. Each new deny and deny_commands entry must be refused
// in each form, and no allowed option or subcommand that passed may be refused
// now (a case or yargs-key twin).
func checkReconciledVerdicts(before, after []adapters.Manifest, changes []flagChange) error {
	oldPolicy, newPolicy := policyAdapters(before), policyAdapters(after)
	var problems []string
	for _, change := range changes {
		i := slices.IndexFunc(after, func(m adapters.Manifest) bool { return m.ID == change.id })
		for _, flag := range after[i].Flags.Allow {
			for _, argv := range [][]string{{flag}, {flag, "x"}} {
				if providerpolicy.Check(change.id, argv, providerpolicy.Session{}, oldPolicy) == nil &&
					providerpolicy.Check(change.id, argv, providerpolicy.Session{}, newPolicy) != nil {
					problems = append(problems, fmt.Sprintf("%s: the new deny entries refuse the allowed option %s", change.id, flag))
				}
			}
		}
		for _, sub := range after[i].Flags.Subcommands {
			for _, argv := range [][]string{{sub}, {sub, "x"}} {
				if providerpolicy.Check(change.id, argv, providerpolicy.Session{}, oldPolicy) == nil &&
					providerpolicy.Check(change.id, argv, providerpolicy.Session{}, newPolicy) != nil {
					problems = append(problems, fmt.Sprintf("%s: the new deny_commands entries refuse the subcommand %s", change.id, sub))
				}
			}
		}
		for _, command := range change.commands {
			// Each form is one in which the pinned CLI dispatches the command:
			// first, after an option value, and the provider-specific forms.
			forms := [][]string{{command}, {command, "x"}, {"--model", "x", command}}
			switch change.id {
			case "claude": // commander dispatches the operand after a bare --
				forms = append(forms, []string{"--", command})
			case "codex": // clap dispatches a subcommand after one [PROMPT] word
				forms = append(forms, []string{"x", command})
			}
			for _, argv := range forms {
				if providerpolicy.Check(change.id, argv, providerpolicy.Session{}, newPolicy) == nil {
					problems = append(problems, fmt.Sprintf("%s: the policy does not refuse the new deny_commands entry in %q", change.id, argv))
				}
			}
		}
		for _, flag := range change.denied {
			forms := [][]string{{flag}, {flag, "x"}, {flag + "=x"}}
			if len(flag) == 2 { // commander and clap read -pZ and -hZ, yargs also -mZ, as two options
				lead := map[string]string{"claude": "p", "codex": "h", "copilot": "h", "gemini": "m"}[change.id]
				forms = append(forms, []string{flag + "x"}, []string{"-" + lead + flag[1:]})
			}
			for _, argv := range forms {
				if providerpolicy.Check(change.id, argv, providerpolicy.Session{}, newPolicy) == nil {
					problems = append(problems, fmt.Sprintf("%s: the policy does not refuse the new deny entry in %q", change.id, argv))
				}
			}
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n"))
	}
	return nil
}

// policyAdapters is the providerpolicy.Adapters data that
// adapters.RenderProviderPolicyGo renders for manifests.
func policyAdapters(manifests []adapters.Manifest) map[string]providerpolicy.Adapter {
	out := map[string]providerpolicy.Adapter{}
	for _, m := range manifests {
		switch m.Tier {
		case "certified":
			out[m.ID] = providerpolicy.Adapter{Tier: m.Tier, Deny: m.Flags.Deny, DenyCommands: normalizedFlags(m).Flags.DenyCommands}
		case "uncertified":
			out[m.ID] = providerpolicy.Adapter{Tier: m.Tier, Allow: m.Flags.Allow, Deny: m.Flags.Deny, OtherCommands: m.Flags.OtherCommands, DenyCommands: normalizedFlags(m).Flags.DenyCommands}
		}
	}
	return out
}
