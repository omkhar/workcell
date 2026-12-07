// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/omkhar/workcell/internal/adapters"
	"github.com/omkhar/workcell/internal/providerpolicy"
)

// Command names that no real CLI ships. A provider refresh edits the live
// manifests, so the tests add these names themselves and never read a real
// command from the live lists (TestLiveAdaptersListNoTestName).
const (
	// testKeptCommand and testGoneCommand are claude subcommands that
	// copyReconcileRepo adds.
	testKeptCommand = "zz-workcell-test-kept"
	testGoneCommand = "zz-workcell-test-gone"
	// testNewCommand is a command that a test adds to the help.
	testNewCommand = "zz-workcell-test-new"
	// testOldCommand is a deny_commands entry that a test adds to a base.
	testOldCommand = "zz-workcell-test-old"
	// testSourceCommand and testAliasCommand are names that a test adds to
	// the Codex subcommand fixture.
	testSourceCommand = "zz-workcell-test-source"
	testAliasCommand  = "zz-workcell-test-alias"
	// testOption is an option that a test adds to the help.
	testOption = "--zz-workcell-test-option"
)

// testNames lists every synthetic name of the tests.
var testNames = []string{testKeptCommand, testGoneCommand, testNewCommand, testOldCommand, testSourceCommand, testAliasCommand, testOption}

// TestLiveAdaptersListNoTestName guards the synthetic names: if a real CLI
// ever ships one, the tests that add it would read a live entry instead.
func TestLiveAdaptersListNoTestName(t *testing.T) {
	t.Parallel()
	manifests, err := adapters.LoadManifests(filepath.Join("..", "..", "adapters"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join("..", "..", scopeGuardCodexFixture))
	if err != nil {
		t.Fatal(err)
	}
	codexNames, err := codexFixtureNames(string(data))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range testNames {
		if slices.Contains(codexNames, name) {
			t.Errorf("%s lists the test name %s: rename the test name", scopeGuardCodexFixture, name)
		}
	}
	for _, m := range manifests {
		_, fixture, err := readFlagFixture(FlagFixturePath(filepath.Join("..", ".."), m.ID), m.ID)
		if err != nil && m.Tier == "certified" {
			t.Fatal(err)
		}
		for _, list := range [][]string{m.Flags.Subcommands, m.Flags.OtherCommands, m.Flags.DenyCommands, m.Flags.Allow, m.Flags.Deny, fixture} {
			for _, name := range testNames {
				if slices.Contains(list, name) {
					t.Errorf("adapter %s lists the test name %s: rename the test name", m.ID, name)
				}
			}
		}
	}
}

// withTestSubcommands adds testKeptCommand and testGoneCommand to the claude
// subcommands under root and renders the policy data again, as a reviewed
// change would. A test then reads these two subcommands, never a real one.
func withTestSubcommands(t *testing.T, root string) {
	t.Helper()
	path := filepath.Join(root, "adapters", "claude", "adapter.toml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text, err := editFlagsArray(string(data), "subcommands", nil, []string{testKeptCommand, testGoneCommand})
	if err != nil {
		t.Fatal(err)
	}
	mustWriteText(t, path, text)
	manifests, err := adapters.LoadManifests(filepath.Join(root, "adapters"))
	if err != nil {
		t.Fatal(err)
	}
	gen, err := adapters.RenderProviderPolicyGo(manifests)
	if err != nil {
		t.Fatal(err)
	}
	mustWriteText(t, filepath.Join(root, providerPolicyGenPath), string(gen))
}

// copyReconcileRepo copies the adapters, the flag fixtures, the Codex
// subcommand fixture, the pin owners and the policy data of the checkout into
// a temporary root, and adds the test subcommands (withTestSubcommands).
func copyReconcileRepo(t *testing.T) string {
	t.Helper()
	src, dst := filepath.Join("..", ".."), t.TempDir()
	for _, dir := range []string{"adapters", "tests/fixtures/flags"} {
		if err := os.CopyFS(filepath.Join(dst, dir), os.DirFS(filepath.Join(src, dir))); err != nil {
			t.Fatal(err)
		}
	}
	paths := []string{"runtime/container/Dockerfile", "runtime/container/providers/package.json", "runtime/container/providers-uncertified/package.json", providerPolicyGenPath, scopeGuardCodexFixture}
	for _, rel := range paths {
		data, err := os.ReadFile(filepath.Join(src, rel))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dst, rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		mustWriteText(t, filepath.Join(dst, rel), string(data))
	}
	withTestSubcommands(t, dst)
	return dst
}

// writeHelpFromFixtures writes helpDir/<id>.help for each certified adapter
// in a layout that ParseHelpFlags and ParseHelpCommands read: the manifest
// subcommands, then one option line for each fixture flag, edited by change.
func writeHelpFromFixtures(t *testing.T, root string, change map[string]func([]string) []string) string {
	t.Helper()
	helpDir := t.TempDir()
	manifests, err := certifiedManifests(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range manifests {
		_, flags, err := readFlagFixture(FlagFixturePath(root, m.ID), m.ID)
		if err != nil {
			t.Fatal(err)
		}
		if edit := change[m.ID]; edit != nil {
			flags = edit(flags)
		}
		var b strings.Builder
		b.WriteString("Usage: " + m.Binary + " [options]\n\nCommands:\n")
		for _, sub := range m.Flags.Subcommands {
			fmt.Fprintf(&b, "  %s  Run %s\n", sub, sub)
		}
		b.WriteString("\nOptions:\n")
		for _, flag := range flags {
			fmt.Fprintf(&b, "  %s  Option text\n", flag)
		}
		mustWriteText(t, filepath.Join(helpDir, m.ID+".help"), b.String())
	}
	return helpDir
}

func plus(extra ...string) func([]string) []string {
	return func(flags []string) []string { return append(slices.Clone(flags), extra...) }
}

func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(root, path)
		out[rel] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func loadReconciled(t *testing.T, root string) map[string]adapters.Manifest {
	t.Helper()
	manifests, err := adapters.LoadManifests(filepath.Join(root, "adapters"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]adapters.Manifest{}
	for _, m := range manifests {
		out[m.ID] = m
	}
	return out
}

func TestReconcileFlagInventoryDeniesNewAndDropsGoneOptions(t *testing.T) {
	t.Parallel()
	root := copyReconcileRepo(t)
	before, old := snapshotTree(t, root), loadReconciled(t, root)
	// One allowed and one denied long option of the copilot help leave it.
	_, fixture, err := readFlagFixture(FlagFixturePath(root, "copilot"), "copilot")
	if err != nil {
		t.Fatal(err)
	}
	pick := func(list []string) string {
		i := slices.IndexFunc(fixture, func(f string) bool { return strings.HasPrefix(f, "--") && slices.Contains(list, f) })
		if i < 0 {
			t.Fatal("the copilot fixture has no such option")
		}
		return fixture[i]
	}
	allowed, denied := pick(old["copilot"].Flags.Allow), pick(old["copilot"].Flags.Deny)
	// claude --remote is denied but not in the help: a person classified it.
	helpDir := writeHelpFromFixtures(t, root, map[string]func([]string) []string{
		"copilot": func(flags []string) []string {
			return append(slices.DeleteFunc(slices.Clone(flags), func(f string) bool { return f == allowed || f == denied }), "--zz-new", "-Q")
		},
		"gemini": plus("--zz-gemini-new"),
		"claude": plus("--remote"),
	})
	log, err := ReconcileFlagInventory(root, helpDir)
	want := "copilot: new option, denied: --zz-new\ncopilot: new option, denied: -Q\ncopilot: option left the help, removed from allow: " + allowed + "\ngemini: new option, denied: --zz-gemini-new\n"
	if err != nil || log != want {
		t.Fatalf("ReconcileFlagInventory() = %q, %v, want %q", log, err, want)
	}
	now := loadReconciled(t, root)
	if slices.Contains(now["copilot"].Flags.Allow, allowed) || !slices.Contains(now["copilot"].Flags.Deny, denied) ||
		!slices.Equal(now["copilot"].Flags.Deny[len(now["copilot"].Flags.Deny)-2:], []string{"--zz-new", "-Q"}) ||
		!reflect.DeepEqual(now["claude"].Flags, old["claude"].Flags) {
		t.Fatalf("reconciled flags: copilot %+v, claude %+v", now["copilot"].Flags, now["claude"].Flags)
	}
	after := snapshotTree(t, root)
	if toml := after["adapters/copilot/adapter.toml"]; !strings.Contains(toml, "  \"--zz-new\",\n  \"-Q\",\n]\n") {
		t.Fatalf("copilot adapter.toml does not end its deny list with the new options:\n%s", toml)
	}
	var changed []string
	for path := range after {
		if after[path] != before[path] {
			changed = append(changed, path)
		}
	}
	slices.Sort(changed)
	wantChanged := []string{"adapters/copilot/adapter.toml", "adapters/gemini/adapter.toml", providerPolicyGenPath, "tests/fixtures/flags/claude.txt", "tests/fixtures/flags/copilot.txt", "tests/fixtures/flags/gemini.txt"}
	if !slices.Equal(changed, wantChanged) {
		t.Fatalf("changed files = %v, want %v", changed, wantChanged)
	}
	// The regenerated data is what the generator renders, and the compiled
	// policies refuse each new option with it.
	manifests, err := adapters.LoadManifests(filepath.Join(root, "adapters"))
	if err != nil {
		t.Fatal(err)
	}
	gen, err := adapters.RenderProviderPolicyGo(manifests)
	if err != nil || string(gen) != after[providerPolicyGenPath] {
		t.Fatalf("adapters_gen.go is not the rendered policy data: %v", err)
	}
	for id, argvs := range map[string][][]string{
		"copilot": {{"--zz-new"}, {"--ZZ-New=1"}, {"-Q"}, {"sessions", "--zz-new"}},
		"gemini":  {{"--zz-gemini-new"}, {"--zzGeminiNew", "x"}, {"--no-zz-gemini-new"}},
	} {
		for _, argv := range argvs {
			if providerpolicy.Check(id, argv, providerpolicy.Session{}, policyAdapters(manifests)) == nil {
				t.Errorf("%s %q passed the reconciled policy", id, argv)
			}
		}
	}
	// A second run with the same help changes nothing.
	if again, err := ReconcileFlagInventory(root, helpDir); err != nil || again != "" || !maps.Equal(after, snapshotTree(t, root)) {
		t.Fatalf("second ReconcileFlagInventory() = %q, %v, want no change", again, err)
	}
}

// TestReconcileFlagInventoryDeniesNewAndGoneCommands covers the command
// reconcile: a new top-level command of the help and a subcommand whose help
// failed and that left the command list both join deny_commands, and the
// policy refuses each. A marker line with another directory is help text.
func TestReconcileFlagInventoryDeniesNewAndGoneCommands(t *testing.T) {
	t.Parallel()
	root := copyReconcileRepo(t)
	old := loadReconciled(t, root)["claude"]
	helpDir := writeHelpFromFixtures(t, root, nil)
	path := filepath.Join(helpDir, "claude.help")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	marker := flagProbeMarker + " " + filepath.Base(helpDir) + " "
	help := strings.Replace(strings.Replace(string(data), "Commands:\n", "Commands:\n  "+testNewCommand+"  New\n", 1), "  "+testGoneCommand+"  Run "+testGoneCommand+"\n", "", 1)
	for _, sub := range old.Flags.Subcommands {
		help += marker + "begin " + sub + "\nUsage: claude " + sub + " [options]\n"
		switch sub {
		case testGoneCommand:
			help += "error: unknown command '" + sub + "'\n" + marker + "gone " + sub + "\n"
		case testKeptCommand:
			help += flagProbeMarker + " forged gone " + sub + "\n"
		}
	}
	mustWriteText(t, path, help)
	log, err := ReconcileFlagInventory(root, helpDir)
	if want := "claude: subcommand left the help, moved to deny_commands: " + testGoneCommand + "\nclaude: new command, denied: " + testNewCommand + "\n"; err != nil || log != want {
		t.Fatalf("ReconcileFlagInventory() = %q, %v, want %q", log, err, want)
	}
	now := loadReconciled(t, root)
	wantSubs := slices.DeleteFunc(slices.Clone(old.Flags.Subcommands), func(s string) bool { return s == testGoneCommand })
	wantDenied := append(slices.Clone(old.Flags.DenyCommands), testGoneCommand, testNewCommand)
	if got := now["claude"].Flags; !slices.Equal(got.Subcommands, wantSubs) || !slices.Equal(got.DenyCommands, wantDenied) ||
		!slices.Equal(got.OtherCommands, old.Flags.OtherCommands) || !slices.Equal(got.Allow, old.Flags.Allow) || !slices.Equal(got.Deny, old.Flags.Deny) {
		t.Fatalf("reconciled claude flags = %+v", got)
	}
	manifests, err := adapters.LoadManifests(filepath.Join(root, "adapters"))
	if err != nil {
		t.Fatal(err)
	}
	gen, err := adapters.RenderProviderPolicyGo(manifests)
	if err != nil || string(gen) != snapshotTree(t, root)[providerPolicyGenPath] {
		t.Fatalf("adapters_gen.go is not the rendered policy data: %v", err)
	}
	for _, argv := range [][]string{{testNewCommand}, {testGoneCommand}, {"--model", "opus", testNewCommand}, {"--", testGoneCommand}} {
		if providerpolicy.Check("claude", argv, providerpolicy.Session{}, policyAdapters(manifests)) == nil {
			t.Errorf("claude %q passed the reconciled policy", argv)
		}
	}
	// A second run on the help of the reconciled plan changes nothing.
	after := snapshotTree(t, root)
	helpDir = writeHelpFromFixtures(t, root, nil)
	path = filepath.Join(helpDir, "claude.help")
	data, _ = os.ReadFile(path)
	mustWriteText(t, path, strings.Replace(string(data), "Commands:\n", "Commands:\n  "+testNewCommand+"  New\n", 1))
	if again, err := ReconcileFlagInventory(root, helpDir); err != nil || again != "" || !maps.Equal(after, snapshotTree(t, root)) {
		t.Fatalf("second ReconcileFlagInventory() = %q, %v, want no change", again, err)
	}
}

// appendCodexNames adds names to the Codex subcommand fixture of root, as
// the pin updater does.
func appendCodexNames(t *testing.T, root string, names ...string) {
	t.Helper()
	path := filepath.Join(root, scopeGuardCodexFixture)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	mustWriteText(t, path, string(data)+strings.Join(names, "\n")+"\n")
}

// TestReconcileFlagInventoryDeniesNewCodexSourceCommands: a name that the
// pin updater adds to the Codex subcommand fixture, and that no Codex policy
// set classifies, joins deny_commands like a new command of the help. The
// classified names that the fixture already lists stay out.
func TestReconcileFlagInventoryDeniesNewCodexSourceCommands(t *testing.T) {
	t.Parallel()
	root := copyReconcileRepo(t)
	old := loadReconciled(t, root)["codex"]
	appendCodexNames(t, root, testSourceCommand, testNewCommand)
	helpDir := writeHelpFromFixtures(t, root, nil)
	path := filepath.Join(helpDir, "codex.help")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	mustWriteText(t, path, strings.Replace(string(data), "Commands:\n", "Commands:\n  "+testNewCommand+"  New\n", 1))
	log, err := ReconcileFlagInventory(root, helpDir)
	if want := "codex: new command, denied: " + testNewCommand + "\ncodex: new command in the CLI source, denied: " + testSourceCommand + "\n"; err != nil || log != want {
		t.Fatalf("ReconcileFlagInventory() = %q, %v, want %q", log, err, want)
	}
	now := loadReconciled(t, root)
	if got := now["codex"].Flags; !slices.Equal(got.DenyCommands, append(slices.Clone(old.Flags.DenyCommands), testNewCommand, testSourceCommand)) ||
		!slices.Equal(got.Subcommands, old.Flags.Subcommands) || !slices.Equal(got.OtherCommands, old.Flags.OtherCommands) {
		t.Fatalf("reconciled codex flags = %+v", got)
	}
	manifests, err := adapters.LoadManifests(filepath.Join(root, "adapters"))
	if err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{{testSourceCommand}, {testSourceCommand, "x"}, {"-m", "o3", testSourceCommand}, {"x", testSourceCommand}} {
		if providerpolicy.Check("codex", argv, providerpolicy.Session{}, policyAdapters(manifests)) == nil {
			t.Errorf("codex %q passed the reconciled policy", argv)
		}
	}
	// A second run changes nothing.
	after := snapshotTree(t, root)
	if again, err := ReconcileFlagInventory(root, helpDir); err != nil || again != "" || !maps.Equal(after, snapshotTree(t, root)) {
		t.Fatalf("second ReconcileFlagInventory() = %q, %v, want no change", again, err)
	}
}

func TestReconcileFlagInventoryFailsClosed(t *testing.T) {
	t.Parallel()
	many := make([]string, flagReconcileMaxNew+1)
	for i := range many {
		many[i] = fmt.Sprintf("--zz-%d", i)
	}
	editHelp := func(id string, edit func(string) string) func(*testing.T, string, string) {
		return func(t *testing.T, _, helpDir string) {
			path := filepath.Join(helpDir, id+".help")
			data, _ := os.ReadFile(path)
			mustWriteText(t, path, edit(string(data)))
		}
	}
	// probe appends lines to the claude help, with each @ spelled as the
	// probe marker of the help directory, and drops the unlisted command
	// from its command list.
	probe := func(unlisted, lines string) func(*testing.T, string, string) {
		return func(t *testing.T, root, helpDir string) {
			editHelp("claude", func(s string) string {
				if unlisted != "" {
					s = strings.Replace(s, "  "+unlisted+"  Run "+unlisted+"\n", "", 1)
				}
				return s + strings.ReplaceAll(lines, "@", flagProbeMarker+" "+filepath.Base(helpDir))
			})(t, root, helpDir)
		}
	}
	for name, tc := range map[string]struct {
		change map[string]func([]string) []string
		edit   func(t *testing.T, root, helpDir string)
		want   string
	}{
		// A new deny entry that folds to an allowed option would refuse it.
		"copilot case collision": {change: map[string]func([]string) []string{"copilot": plus("--MODEL")}, want: "refuse the allowed option --model"},
		"gemini camel collision": {change: map[string]func([]string) []string{"gemini": plus("--outputFormat")}, want: "refuse the allowed option --output-format"},
		"too many new options":   {change: map[string]func([]string) []string{"codex": plus(many...)}, want: "more than the 50"},
		"long option name":       {change: map[string]func([]string) []string{"claude": plus("--" + strings.Repeat("a", 70))}, want: "longer than 64 bytes"},
		"too many new commands": {edit: editHelp("claude", func(s string) string {
			var b strings.Builder
			for i := range flagReconcileMaxCommands + 1 {
				fmt.Fprintf(&b, "  %s-%d  New\n", testNewCommand, i)
			}
			return strings.Replace(s, "Commands:\n", "Commands:\n"+b.String(), 1)
		}), want: "more than the 10"},
		"long command name": {edit: editHelp("claude", func(s string) string {
			return strings.Replace(s, "Commands:\n", "Commands:\n  "+testNewCommand+strings.Repeat("a", 70)+"  New\n", 1)
		}), want: "longer than 64 bytes"},
		"too many new source commands": {edit: func(t *testing.T, root, _ string) {
			for i := range flagReconcileMaxCommands + 1 {
				appendCodexNames(t, root, fmt.Sprintf("%s-%d", testSourceCommand, i))
			}
		}, want: "more than the 10"},
		"too many new help and source commands": {edit: func(t *testing.T, root, helpDir string) {
			var b strings.Builder
			for i := range 6 {
				appendCodexNames(t, root, fmt.Sprintf("%s-%d", testSourceCommand, i))
				fmt.Fprintf(&b, "  %s-%d  New\n", testNewCommand, i)
			}
			editHelp("codex", func(s string) string { return strings.Replace(s, "Commands:\n", "Commands:\n"+b.String(), 1) })(t, root, helpDir)
		}, want: "more than the 10"},
		"long source command name": {edit: func(t *testing.T, root, _ string) {
			appendCodexNames(t, root, testSourceCommand+strings.Repeat("a", 70))
		}, want: "longer than 64 bytes"},
		"invalid codex fixture": {edit: func(t *testing.T, root, _ string) { appendCodexNames(t, root, "Zz-workcell-test-bad") }, want: "invalid token"},
		"missing codex fixture": {edit: func(t *testing.T, root, _ string) {
			if err := os.Remove(filepath.Join(root, scopeGuardCodexFixture)); err != nil {
				t.Fatal(err)
			}
		}, want: "codex-subcommands.txt"},
		"failed subcommand still listed": {edit: probe("", "@ begin "+testKeptCommand+"\nerror\n@ gone "+testKeptCommand+"\n"), want: "still lists " + testKeptCommand},
		"unknown probe verb":             {edit: probe("", "@ skip "+testKeptCommand+"\n"), want: "does not read"},
		"probe of an unknown command":    {edit: probe("", "@ begin "+testNewCommand+"\n"), want: "does not read"},
		"gone with no begin":             {edit: probe(testGoneCommand, "@ begin "+testKeptCommand+"\n@ gone "+testGoneCommand+"\n"), want: "does not read"},
		"subcommand probed twice":        {edit: probe("", "@ begin "+testKeptCommand+"\n@ begin "+testKeptCommand+"\n"), want: "probes " + testKeptCommand + " twice"},
		"unread help layout":             {edit: editHelp("gemini", func(s string) string { return s + "  --[no-]zz  Negatable\n" }), want: "syntax the inventory does not read"},
		"huge help": {edit: func(t *testing.T, _, helpDir string) {
			if err := os.Truncate(filepath.Join(helpDir, "codex.help"), flagHelpMaxBytes+1); err != nil {
				t.Fatal(err)
			}
		}, want: "codex.help"},
		"symlinked help": {edit: func(t *testing.T, _, helpDir string) {
			path := filepath.Join(helpDir, "copilot.help")
			if os.Rename(path, path+".real") != nil || os.Symlink(path+".real", path) != nil {
				t.Fatal("cannot link the help")
			}
		}, want: "copilot.help"},
		"single-line deny array": {change: map[string]func([]string) []string{"gemini": plus("--zz")}, edit: func(t *testing.T, root, _ string) {
			path := filepath.Join(root, "adapters", "gemini", "adapter.toml")
			data, _ := os.ReadFile(path)
			deny := loadReconciled(t, root)["gemini"].Flags.Deny
			text := string(data)
			start := strings.Index(text, "deny = [\n")
			end := start + strings.Index(text[start:], "\n]\n") + 3
			// The same list on one line: TOML reads it the same way.
			mustWriteText(t, path, text[:start]+"deny = [\""+strings.Join(deny, "\", \"")+"\"]\n"+text[end:])
			if got := loadReconciled(t, root)["gemini"].Flags.Deny; !slices.Equal(got, deny) {
				t.Fatalf("the single-line rewrite changed the deny list: %v", got)
			}
		}, want: "not one multi-line array"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := copyReconcileRepo(t)
			helpDir := writeHelpFromFixtures(t, root, tc.change)
			if tc.edit != nil {
				tc.edit(t, root, helpDir)
			}
			before := snapshotTree(t, root)
			log, err := ReconcileFlagInventory(root, helpDir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ReconcileFlagInventory() = %q, %v, want an error with %q", log, err, tc.want)
			}
			if !maps.Equal(before, snapshotTree(t, root)) {
				t.Fatal("a failed reconcile changed the tree")
			}
		})
	}
}

func TestEditFlagsArray(t *testing.T) {
	t.Parallel()
	const doc = "id = \"x\"\n[flags]\nallow = [\n  \"--a\", \"--b\",\n  \"--c\",\n]\ndeny = [\n  \"--d\",\n]\n[other]\nallow = [\n  \"--a\",\n]\n"
	got, err := editFlagsArray(doc, "allow", []string{"--c", "--a"}, []string{"--n"})
	if want := "id = \"x\"\n[flags]\nallow = [\n  \"--b\",\n  \"--n\",\n]\ndeny = [\n  \"--d\",\n]\n[other]\nallow = [\n  \"--a\",\n]\n"; err != nil || got != want {
		t.Fatalf("editFlagsArray() = %q, %v, want %q", got, err, want)
	}
	for name, tc := range map[string]struct {
		doc    string
		remove []string
		want   string
	}{
		"missing token":   {doc, []string{"--zz"}, "lists --zz 0 times"},
		"comment line":    {strings.Replace(doc, "  \"--c\",\n", "  # note\n  \"--c\",\n", 1), nil, "is not a list of quoted options"},
		"no flags table":  {strings.Replace(doc, "[flags]\n", "[flagz]\n", 1), nil, "no [flags] table"},
		"no closing line": {strings.Replace(doc, "  \"--c\",\n]\n", "  \"--c\",]\n", 1), nil, "is not a list of quoted options"},
		"duplicate key":   {strings.Replace(doc, "deny = [", "allow = [", 1), nil, "not one multi-line array"},
		"escaped quote":   {strings.Replace(doc, "\"--c\"", "\"--c\\\"\"", 1), nil, "is not a list of quoted options"},
		"space in option": {strings.Replace(doc, "\"--c\"", "\"--c --a\"", 1), nil, "is not a list of quoted options"},
	} {
		if _, err := editFlagsArray(tc.doc, "allow", tc.remove, []string{"--n"}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: editFlagsArray() = %v, want an error with %q", name, err, tc.want)
		}
	}
}

// TestPolicyAdaptersMatchesGeneratedPolicyData keeps the self-check of the
// reconcile on the data that the runtime reads.
func TestPolicyAdaptersMatchesGeneratedPolicyData(t *testing.T) {
	t.Parallel()
	manifests, err := adapters.LoadManifests(filepath.Join("..", "..", "adapters"))
	if err != nil {
		t.Fatal(err)
	}
	if got := policyAdapters(manifests); !reflect.DeepEqual(got, providerpolicy.Adapters) {
		t.Fatalf("policyAdapters() = %+v, want providerpolicy.Adapters", got)
	}
}
