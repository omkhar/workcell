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
		"new command": {edit: editHelp("claude", func(s string) string {
			return strings.Replace(s, "Commands:\n", "Commands:\n  zz-new  New\n", 1)
		}), want: `command "zz-new"`},
		"unread help layout": {edit: editHelp("gemini", func(s string) string { return s + "  --[no-]zz  Negatable\n" }), want: "syntax the inventory does not read"},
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
