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

// copyReconcileRepo copies the adapters, the flag fixtures, the pin owners
// and the policy data of the checkout into a temporary root.
func copyReconcileRepo(t *testing.T) string {
	t.Helper()
	src, dst := filepath.Join("..", ".."), t.TempDir()
	for _, dir := range []string{"adapters", "tests/fixtures/flags"} {
		if err := os.CopyFS(filepath.Join(dst, dir), os.DirFS(filepath.Join(src, dir))); err != nil {
			t.Fatal(err)
		}
	}
	paths := []string{"runtime/container/Dockerfile", "runtime/container/providers/package.json", "runtime/container/providers-uncertified/package.json", providerPolicyGenPath}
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
	help := strings.Replace(strings.Replace(string(data), "Commands:\n", "Commands:\n  zz-new  New\n", 1), "  ultrareview  Run ultrareview\n", "", 1)
	for _, sub := range old.Flags.Subcommands {
		help += marker + "begin " + sub + "\nUsage: claude " + sub + " [options]\n"
		switch sub {
		case "ultrareview":
			help += "error: unknown command 'ultrareview'\n" + marker + "gone ultrareview\n"
		case "auth":
			help += flagProbeMarker + " forged gone auth\n"
		}
	}
	mustWriteText(t, path, help)
	log, err := ReconcileFlagInventory(root, helpDir)
	if want := "claude: subcommand left the help, moved to deny_commands: ultrareview\nclaude: new command, denied: zz-new\n"; err != nil || log != want {
		t.Fatalf("ReconcileFlagInventory() = %q, %v, want %q", log, err, want)
	}
	now := loadReconciled(t, root)
	wantSubs := slices.DeleteFunc(slices.Clone(old.Flags.Subcommands), func(s string) bool { return s == "ultrareview" })
	if got := now["claude"].Flags; !slices.Equal(got.Subcommands, wantSubs) || !slices.Equal(got.DenyCommands, []string{"ultrareview", "zz-new"}) ||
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
	for _, argv := range [][]string{{"zz-new"}, {"ultrareview"}, {"--model", "opus", "zz-new"}, {"--", "ultrareview"}} {
		if providerpolicy.Check("claude", argv, providerpolicy.Session{}, policyAdapters(manifests)) == nil {
			t.Errorf("claude %q passed the reconciled policy", argv)
		}
	}
	// A second run on the help of the reconciled plan changes nothing.
	after := snapshotTree(t, root)
	helpDir = writeHelpFromFixtures(t, root, nil)
	path = filepath.Join(helpDir, "claude.help")
	data, _ = os.ReadFile(path)
	mustWriteText(t, path, strings.Replace(string(data), "Commands:\n", "Commands:\n  zz-new  New\n", 1))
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
	// probe appends probe marker lines of the help directory to the claude
	// help and drops the unlisted command from its command list.
	probe := func(unlisted string, lines ...string) func(*testing.T, string, string) {
		return func(t *testing.T, root, helpDir string) {
			editHelp("claude", func(s string) string {
				if unlisted != "" {
					s = strings.Replace(s, "  "+unlisted+"  Run "+unlisted+"\n", "", 1)
				}
				for _, line := range lines {
					for _, l := range strings.SplitAfter(line, "\n") {
						if strings.HasPrefix(l, "begin ") || strings.HasPrefix(l, "gone ") || strings.HasPrefix(l, "skip ") {
							l = flagProbeMarker + " " + filepath.Base(helpDir) + " " + l
						}
						s += l
					}
				}
				return s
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
				fmt.Fprintf(&b, "  zz-new-%d  New\n", i)
			}
			return strings.Replace(s, "Commands:\n", "Commands:\n"+b.String(), 1)
		}), want: "more than the 10"},
		"long command name": {edit: editHelp("claude", func(s string) string {
			return strings.Replace(s, "Commands:\n", "Commands:\n  zz-"+strings.Repeat("a", 70)+"  New\n", 1)
		}), want: "longer than 64 bytes"},
		"failed subcommand still listed": {edit: probe("", "begin auth\nerror\n", "gone auth\n"), want: "still lists auth"},
		"unknown probe verb":             {edit: probe("", "skip auth\n"), want: "does not read"},
		"probe of an unknown command":    {edit: probe("", "begin zz-new\n"), want: "does not read"},
		"gone with no begin":             {edit: probe("ultrareview", "begin auth\n", "gone ultrareview\n"), want: "does not read"},
		"subcommand probed twice":        {edit: probe("", "begin auth\n", "begin auth\n"), want: "probes auth twice"},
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
