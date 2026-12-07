// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package testkit

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/omkhar/workcell/internal/adapters"
	"github.com/omkhar/workcell/internal/providerpolicy"
)

const flagInventoryProbeValue = "workcell-flag-probe"

// yargsProviders lists providers whose CLI parser accepts --flag=value on a
// boolean option (yargs reads --yolo=true as --yolo). The clap and commander
// CLIs reject an attached value on a boolean option, so those spellings never
// reach the provider.
var yargsProviders = map[string]bool{"gemini": true}

// deniedCommands lists the other_commands entries that the runtime policy
// rejects, including aliases of a rejected command (claude upgrade is update).
var deniedCommands = map[string][]string{
	"claude":  {"install", "update", "upgrade", "purge"},
	"copilot": {"login", "init", "update", "plugin", "mcp", "skill", "config", "sandbox"},
	"codex": {"agents", "mcp", "plugin", "app-server", "remote-control", "update", "sandbox", "debug",
		"queue", "migrate-rollouts", "cloud", "exec-server", "git-credential", "migrate-nfs-db"},
}

// camelCaseFlag returns --allowedTools for --allowed-tools.
func camelCaseFlag(flag string) string {
	parts := strings.Split(strings.TrimPrefix(flag, "--"), "-")
	for i := 1; i < len(parts); i++ {
		parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
	}
	return "--" + strings.Join(parts, "")
}

// policyExitCodes runs the runtime policy of provider id once per argv in a
// strict session and returns each exit code of workcell-provider-policy (0
// accepted, 2 refused).
func policyExitCodes(t *testing.T, id string, argvs [][]string) []string {
	t.Helper()
	codes := make([]string, len(argvs))
	for i, argv := range argvs {
		codes[i] = "0"
		if err := providerpolicy.Check(id, argv, providerpolicy.Session{}, providerpolicy.Adapters); err != nil {
			var refusal *providerpolicy.Refusal
			if !errors.As(err, &refusal) {
				t.Fatalf("%s policy harness: %v", id, err)
			}
			codes[i] = "2"
		}
	}
	return codes
}

// TestFlagInventoryEntriesMatchProviderPolicy runs every [flags] allow, deny,
// and subcommands entry of each certified manifest through the runtime
// policy of internal/providerpolicy, so a manifest classification cannot
// drift from the runtime policy. It owns the Copilot unsafe-flag set that the former
// CheckCopilotUnsafeFlags text probes held.
func TestFlagInventoryEntriesMatchProviderPolicy(t *testing.T) {
	t.Parallel()

	manifests, err := adapters.LoadManifests(filepath.Join(repoRoot(t), "adapters"))
	if err != nil {
		t.Fatal(err)
	}
	certified := 0
	for _, m := range manifests {
		if m.Tier != "certified" {
			continue
		}
		certified++
		if len(m.Flags.Allow) == 0 || len(m.Flags.Deny) == 0 {
			t.Errorf("%s: certified manifest needs [flags] allow and deny", m.ID)
			continue
		}
		type probe struct {
			argv []string
			want string
		}
		var probes []probe
		for _, flag := range m.Flags.Allow {
			probes = append(probes, probe{[]string{flag, flagInventoryProbeValue}, "0"})
		}
		for _, flag := range m.Flags.Deny {
			forms := [][]string{{flag, flagInventoryProbeValue}}
			if len(flag) == 2 {
				forms = append(forms, []string{flag + flagInventoryProbeValue})
				if yargsProviders[m.ID] {
					// yargs reads -d<letter> as -d plus the short option,
					// and -m<letter> too, although -m takes a value.
					forms = append(forms, []string{"-d" + flag[1:]}, []string{"-m" + flag[1:]})
				}
			} else {
				// Every parser takes the attached value form of a long option.
				forms = append(forms, []string{flag + "=" + flagInventoryProbeValue})
			}
			if len(flag) > 2 && yargsProviders[m.ID] {
				// yargs also accepts the camel-case spelling of a dashed option.
				camel := camelCaseFlag(flag)
				forms = append(forms, []string{camel, flagInventoryProbeValue}, []string{camel + "=" + flagInventoryProbeValue})
			}
			for _, form := range forms {
				probes = append(probes, probe{form, "2"})
				// A later option must not hide an earlier one, or the reverse.
				probes = append(probes, probe{append([]string{m.Flags.Allow[0]}, form...), "2"})
			}
		}
		if yargsProviders[m.ID] {
			// yargs reads each letter of a group, also after -p, which takes a value.
			probes = append(probes, probe{[]string{"-pyes"}, "2"}, probe{[]string{"-dl"}, "0"},
				// Text after -- is prompt text, not options.
				probe{[]string{"--", "-yellow"}, "0"}, probe{[]string{"--", "-safe"}, "0"}, probe{[]string{"-d", "--", "-yellow"}, "0"},
				probe{[]string{"-y", "--", "text"}, "2"}, probe{[]string{"---", "-y"}, "2"}) // --- is a positional
		}
		if m.ID == "claude" { // text after a bare -- is prompt text, not options
			probes = append(probes, probe{[]string{"--", "--remote", "task"}, "0"}, probe{[]string{"--remote", "--", "task"}, "2"},
				probe{[]string{"--debug-file", "--", "--permission-mode", "bypassPermissions"}, "2"}) // -- after a bare option may be its value
		}
		if m.ID == "codex" { // every config override spelling reaches approvals_reviewer, first or after another option
			for _, form := range [][]string{{"-c", "approvals_reviewer=auto_review"}, {"-capprovals_reviewer=auto_review"}, {"-c=approvals_reviewer=auto_review"}, {"--config", "approvals_reviewer=auto_review"}, {"--config=approvals_reviewer=auto_review"}, {"--config=profiles.x.approvals_reviewer=auto_review"}} {
				probes = append(probes, probe{form, "2"}, probe{append([]string{m.Flags.Allow[0]}, form...), "2"})
			}
		}
		for _, sub := range m.Flags.Subcommands {
			probes = append(probes, probe{[]string{sub}, "0"})
		}
		// A command runs where the CLI dispatches it: first, after an option
		// value, and (clap) after one prompt word. Each prefix passes alone.
		prefixes := [][]string{{"--model", flagInventoryProbeValue}}
		if m.ID == "codex" {
			prefixes = [][]string{{flagInventoryProbeValue}, {"-m", flagInventoryProbeValue, flagInventoryProbeValue}}
		}
		for _, prefix := range prefixes {
			probes = append(probes, probe{prefix, "0"})
		}
		refused := func(cmd string) {
			probes = append(probes, probe{[]string{cmd}, "2"})
			for _, prefix := range prefixes {
				probes = append(probes, probe{append(slices.Clone(prefix), cmd), "2"})
			}
			if m.ID == "claude" { // commander dispatches the operand after a bare --
				probes = append(probes, probe{[]string{"--", cmd}, "2"})
			}
		}
		for _, cmd := range deniedCommands[m.ID] {
			if !slices.Contains(m.Flags.OtherCommands, cmd) {
				t.Errorf("%s: denied command %s is not in [flags] other_commands", m.ID, cmd)
			}
			refused(cmd)
		}
		// The provider refresh adds each new command here; none may run.
		for _, cmd := range m.Flags.DenyCommands {
			refused(cmd)
		}
		argvs := make([][]string, len(probes))
		for i, p := range probes {
			argvs[i] = p.argv
		}
		for i, got := range policyExitCodes(t, m.ID, argvs) {
			if got != probes[i].want {
				t.Errorf("%s: policy of %s %s exited %s, want %s", m.ID, m.ID, strings.Join(probes[i].argv, " "), got, probes[i].want)
			}
		}
	}
	if certified == 0 {
		t.Fatal("no certified manifests")
	}
}

// TestFlagInventoryPolicyHarnessNegativeControl proves the harness tells an
// accepted flag from a rejected one, so a broken harness cannot pass the test
// above vacuously.
func TestFlagInventoryPolicyHarnessNegativeControl(t *testing.T) {
	t.Parallel()

	codes := policyExitCodes(t, "copilot", [][]string{
		{"--model", flagInventoryProbeValue},
		{"--yolo", flagInventoryProbeValue},
		{"-c" + flagInventoryProbeValue},
		{"login"},
	})
	if got := fmt.Sprint(codes); got != "[0 2 2 2]" {
		t.Fatalf("copilot probe exit codes = %s, want [0 2 2 2]", got)
	}
}

// TestShortGroupScanCoversEachAllowedShortOption keeps the boolean short
// option sets of the commander and clap policies in step with the manifest
// allow lists. The policies scan a bundled group (-pZ) while each option takes
// no value, so a boolean option missing from the set would let -pZ pass.
func TestShortGroupScanCoversEachAllowedShortOption(t *testing.T) {
	t.Parallel()
	manifests, err := adapters.LoadManifests(filepath.Join(repoRoot(t), "adapters"))
	if err != nil {
		t.Fatal(err)
	}
	// commander: -d, -r and -w take an optional value, -n a value. clap: -c,
	// -i, -m and -o take a value.
	sets := map[string][2]string{"claude": {providerpolicy.ClaudeBooleanShorts, "dnrw"}, "codex": {providerpolicy.CodexBooleanShorts, "cimo"}}
	for _, m := range manifests {
		set, ok := sets[m.ID]
		if !ok {
			continue
		}
		delete(sets, m.ID)
		var allowed []string
		var probes [][]string
		for _, flag := range m.Flags.Allow {
			if len(flag) == 2 && flag[1] != '-' {
				allowed = append(allowed, flag[1:])
			}
		}
		for _, flag := range m.Flags.Deny {
			for _, b := range set[0] {
				if len(flag) == 2 && flag[1] != '-' {
					probes = append(probes, []string{"-" + string(b) + flag[1:]})
				}
			}
		}
		if known := strings.Split(set[0]+set[1], ""); !slices.Equal(slices.Sorted(slices.Values(allowed)), slices.Sorted(slices.Values(known))) {
			t.Errorf("%s: allowed short options %v, want the reviewed sets %q; classify each new short option in both places", m.ID, allowed, set)
		}
		for j, got := range policyExitCodes(t, m.ID, probes) {
			if got != "2" {
				t.Errorf("%s: policy of %s exited %s, want 2", m.ID, probes[j], got)
			}
		}
	}
	if len(sets) > 0 {
		t.Fatalf("no manifest for %v", sets)
	}
}
