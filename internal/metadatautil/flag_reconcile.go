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
	flagHelpMaxBytes = 4 << 20 // the pinned CLIs print under 100 KiB of help
	// More new options in one refresh is not a routine release.
	flagReconcileMaxNew       = 50
	flagReconcileMaxNameBytes = 64 // keeps long help words out of the manifest
	providerPolicyGenPath     = "internal/providerpolicy/adapters_gen.go"
)

// flagArrayElementLineRE matches one line of a [flags] array that the
// reconcile edits: two spaces, then quoted options, each with a comma.
var flagArrayElementLineRE = regexp.MustCompile(`^  "[^"\\ ]+",(?: "[^"\\ ]+",)*$`)

// flagChange is the [flags] deny and allow change of one certified adapter.
type flagChange struct {
	id                string
	denied, unallowed []string
}

type pendingWrite struct {
	path string
	data []byte
}

// ReconcileFlagInventory renders the flag fixture of each certified adapter
// from helpDir/<id>.help and returns one log line for each change. It never
// allows an option: a new option that the manifest does not classify goes to
// [flags] deny, which each certified policy refuses (manifestDenied). An
// option that left the help leaves [flags] allow. It checks each change
// before it writes a file, then generates the policy data again and runs
// CheckFlagInventory. Anything else is an error, and a person classifies.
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
		current, err := rootio.ReadFileNoFollow(fixturePath, "flag fixture", 1<<20)
		if err != nil {
			return "", err
		}
		_, oldFlags, err := parseFlagFixture(fixturePath, m.ID, current)
		if err != nil {
			return "", err
		}
		rendered, err := RenderFlagFixtureFromHelp(root, m.ID, []string{filepath.Join(helpDir, m.ID+".help")})
		if err != nil {
			return "", err
		}
		_, newFlags, err := parseFlagFixture(fixturePath, m.ID, rendered)
		if err != nil {
			return "", err
		}
		change, added := flagChange{id: m.ID}, 0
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
		if string(rendered) != string(current) {
			writes = append(writes, pendingWrite{fixturePath, rendered})
		}
		if len(change.denied)+len(change.unallowed) == 0 {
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
	}
	if err := checkReconciledVerdicts(manifests, updated, changes); err != nil {
		return "", err
	}
	gen, err := adapters.RenderProviderPolicyGo(updated)
	if err != nil {
		return "", err
	}
	genPath := filepath.Join(root, providerPolicyGenPath)
	currentGen, err := rootio.ReadFileNoFollow(genPath, "provider policy data", 1<<20)
	if err != nil {
		return "", err
	}
	if string(currentGen) != string(gen) {
		writes = append(writes, pendingWrite{genPath, gen})
	}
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

// reconcileManifest edits the [flags] allow and deny arrays of adapter m in
// place and proves, by parsing the edited text, that the edit changed only
// those two lists and only as change says.
func reconcileManifest(root string, m adapters.Manifest, change flagChange) (adapters.Manifest, []byte, error) {
	path := filepath.Join(root, "adapters", m.ID, "adapter.toml")
	content, err := rootio.ReadFileNoFollow(path, "adapter manifest", 1<<20)
	if err != nil {
		return adapters.Manifest{}, nil, err
	}
	text := string(content)
	if text, err = editFlagsArray(text, "allow", change.unallowed, nil); err == nil {
		text, err = editFlagsArray(text, "deny", nil, change.denied)
	}
	if err != nil {
		return adapters.Manifest{}, nil, fmt.Errorf("%s: %w", path, err)
	}
	next, err := adapters.ParseManifest(path, []byte(text))
	if err != nil {
		return adapters.Manifest{}, nil, fmt.Errorf("reconciled %w", err)
	}
	wantAllow := slices.DeleteFunc(slices.Clone(m.Flags.Allow), func(flag string) bool { return slices.Contains(change.unallowed, flag) })
	wantDeny := append(slices.Clone(m.Flags.Deny), change.denied...)
	rest, wantRest := next, m
	rest.Flags.Allow, rest.Flags.Deny, wantRest.Flags.Allow, wantRest.Flags.Deny = nil, nil, nil, nil
	if !slices.Equal(next.Flags.Allow, wantAllow) || !slices.Equal(next.Flags.Deny, wantDeny) || !reflect.DeepEqual(rest, wantRest) {
		return adapters.Manifest{}, nil, fmt.Errorf("%s: the reconciled manifest changes more than [flags] allow and deny", path)
	}
	return next, []byte(text), nil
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
// reconciled manifests. Each new deny entry must be refused in each form, and
// no allowed option that passed may be refused now (a case or yargs-key twin).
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
		for _, flag := range change.denied {
			forms := [][]string{{flag}, {flag, "x"}, {flag + "=x"}}
			if len(flag) == 2 {
				forms = append(forms, []string{flag + "x"})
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
			out[m.ID] = providerpolicy.Adapter{Tier: m.Tier, Deny: m.Flags.Deny}
		case "uncertified":
			out[m.ID] = providerpolicy.Adapter{Tier: m.Tier, Allow: m.Flags.Allow, Deny: m.Flags.Deny, OtherCommands: m.Flags.OtherCommands}
		}
	}
	return out
}
