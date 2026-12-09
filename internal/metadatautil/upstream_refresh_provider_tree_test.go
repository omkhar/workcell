// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"fmt"
	"maps"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/omkhar/workcell/internal/adapters"
)

// TestProviderRefreshTree backtests the provider scope on the real adapter,
// flag and uncertified npm files. A refresh that denies its new option or
// moves the Amp pin passes; each way to smuggle more holds. Bot merge and the
// scope-guard command give the same answer.
func TestProviderRefreshTree(t *testing.T) {
	files := providerTreeFiles(t)
	const claudeFixture, claudeManifest, amp = "tests/fixtures/flags/claude.txt", "adapters/claude/adapter.toml", "@ampcode/cli"
	stamp := regexp.MustCompile(`(?m)^(# claude-version: )\S+$`)
	edit := func(text, key string, remove, add []string) string {
		out, err := editFlagsArray(text, key, remove, add)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	// render gives the policy data of the manifests in change over files.
	render := func(change map[string]string) string {
		merged := maps.Clone(files)
		maps.Copy(merged, change)
		var manifests []adapters.Manifest
		for _, path := range slices.Sorted(maps.Keys(merged)) {
			if strings.HasPrefix(path, "adapters/") && strings.HasSuffix(path, "/adapter.toml") {
				m, err := adapters.ParseManifest(path, []byte(merged[path]))
				if err != nil {
					t.Fatal(err)
				}
				manifests = append(manifests, m)
			}
		}
		gen, err := adapters.RenderProviderPolicyGo(manifests)
		if err != nil {
			t.Fatal(err)
		}
		return string(gen)
	}
	// The base lists two test subcommands, so no case reads a real command
	// from the live manifest.
	files[claudeManifest] = edit(files[claudeManifest], "subcommands", nil, []string{testKeptCommand, testGoneCommand})
	files[providerPolicyGenPath] = render(nil)
	// option adds flag to the claude fixture with a new stamp, as the reconcile writes it.
	option := func(flag string, deny, gen bool) map[string]string {
		out := map[string]string{claudeFixture: stamp.ReplaceAllString(files[claudeFixture], "${1}2.1.999") + flag + "\n"}
		if deny {
			out[claudeManifest] = edit(files[claudeManifest], "deny", nil, []string{flag})
		}
		if gen {
			out[providerPolicyGenPath] = render(out)
		}
		return out
	}
	gone := map[string]string{
		claudeFixture:  strings.Replace(stamp.ReplaceAllString(files[claudeFixture], "${1}2.1.999"), "\n--bare\n", "\n", 1),
		claudeManifest: edit(files[claudeManifest], "allow", []string{"--bare"}, nil),
	}
	gone[providerPolicyGenPath] = render(gone)
	// command denies a new claude command, as the reconcile writes it.
	command := func(name string, manifest func(string) string) map[string]string {
		out := option(testOption, true, false)
		out[claudeManifest] = manifest(edit(out[claudeManifest], "deny_commands", nil, []string{name}))
		out[providerPolicyGenPath] = render(out)
		return out
	}
	keep := func(text string) string { return text }
	// The base denies testOldCommand before the refresh.
	oldDenied := map[string]string{claudeManifest: edit(files[claudeManifest], "deny_commands", nil, []string{testOldCommand})}
	oldDenied[providerPolicyGenPath] = render(oldDenied)
	// The base classifies --zz-allowed before the help shows it.
	allowedBase := map[string]string{claudeManifest: edit(files[claudeManifest], "allow", nil, []string{"--zz-allowed"})}
	allowedBase[providerPolicyGenPath] = render(allowedBase)

	pkg, lock := files[providerRefreshUncertifiedNPMDir+"/package.json"], files[providerRefreshUncertifiedNPMDir+"/package-lock.json"]
	from := regexp.MustCompile(`"` + regexp.QuoteMeta(amp) + `": "([^"]+)"`).FindStringSubmatch(pkg)
	if from == nil || !providerRefreshNPMVersionRE.MatchString(from[1]) {
		t.Fatalf("%s has no build-stamped %s pin", providerRefreshUncertifiedNPMDir, amp)
	}
	to := "0.0.9999999999-gabcdef"
	ampFixture := regexp.MustCompile(`(?m)^(# amp-version: )\S+$`).ReplaceAllString(files["tests/fixtures/flags/amp.txt"], "${1}"+to)
	npm := func(mutate func(pkg, lock string) (string, string)) map[string]string {
		p, l := strings.ReplaceAll(pkg, from[1], to), strings.ReplaceAll(lock, from[1], to)
		if mutate != nil {
			p, l = mutate(p, l)
		}
		return map[string]string{providerRefreshUncertifiedNPMDir + "/package.json": p, providerRefreshUncertifiedNPMDir + "/package-lock.json": l, "tests/fixtures/flags/amp.txt": ampFixture}
	}
	replace := func(old, new string) func(string, string) (string, string) {
		return func(p, l string) (string, string) {
			if !strings.Contains(l, old) {
				t.Fatalf("the lockfile has no %q", old)
			}
			return p, strings.Replace(l, old, new, 1)
		}
	}
	goose := regexp.MustCompile(`(?m)^ARG GOOSE_(VERSION|SHA256_ARM64|SHA256_AMD64)=\S+$`)
	gooseBump := goose.ReplaceAllStringFunc(files["runtime/container/Dockerfile"], func(line string) string {
		if strings.Contains(line, "VERSION") {
			return "ARG GOOSE_VERSION=99.0.0"
		}
		key, _, _ := strings.Cut(line, "=")
		return key + "=" + strings.Repeat("f", 64)
	})

	// The pin updater adds the new names of the Codex source to the Codex
	// subcommand fixture. A new name that the reconcile denies, or that a
	// Codex policy set classifies, passes. A removed name, a name that nothing
	// denies, and more names than a refresh denies hold.
	codexFixture := files[scopeGuardCodexFixture]
	codexBumped, codex := codexSourceChange(t, files)
	var codexMany []string
	for i := range flagReconcileMaxCommands + 1 {
		codexMany = append(codexMany, fmt.Sprintf("%s-%d", testSourceCommand, i))
	}
	// The base drops exec, a name of the Codex allowed set, so the refresh
	// adds a classified name without reading which names the live fixture
	// lists.
	if !slices.Contains(strings.Split(codexFixture, "\n"), "exec") {
		t.Fatalf("%s does not list exec", scopeGuardCodexFixture)
	}
	noExec := map[string]string{scopeGuardCodexFixture: strings.Replace(codexFixture, "\nexec\n", "\n", 1)}

	for name, tc := range map[string]struct {
		start, change map[string]string
		want          string
	}{
		"passes a new Codex name that the reconcile denies":    {change: codex(codexBumped+testSourceCommand+"\n"+testAliasCommand+"\n", testSourceCommand, testAliasCommand)},
		"passes a new Codex name that a policy set classifies": {start: noExec, change: codex(codexBumped)},
		"passes a Codex fixture restamp alone":                 {change: codex(codexBumped)},
		"holds a new Codex name that nothing denies":           {change: codex(codexBumped + testSourceCommand + "\n"), want: "in no Codex policy set"},
		"holds a new Codex name that the deny list misses":     {change: codex(codexBumped+testSourceCommand+"\n", testAliasCommand), want: "in no Codex policy set"},
		"holds a removed Codex name":                           {change: codex(strings.Replace(codexBumped, "\nexec\n", "\n", 1)), want: "line -exec"},
		"holds too many new Codex names":                       {change: codex(codexBumped+strings.Join(codexMany, "\n")+"\n", codexMany...), want: "more than the 10"},
		"holds a new Codex name among the comments":            {change: codex(testSourceCommand+"\n"+codexBumped, testSourceCommand), want: "comments must precede"},
		"holds a new Codex name with no version move":          {change: codex(codexFixture+testSourceCommand+"\n", testSourceCommand), want: "both change to the same version"},
		"holds a new Codex name that is not a name":            {change: codex(codexBumped + "zz_workcell_test_source\n"), want: "line +zz_workcell_test_source"},
		"passes a new option that the reconcile denies":        {change: option("--zz-new", true, true)},
		"passes a short new option that it denies":             {change: option("-Z", true, true)},
		"passes an option that left allow":                     {change: gone},
		"passes an Amp pin move":                               {change: npm(nil)},
		"passes a new command that the reconcile denies":       {change: command(testNewCommand, keep)},
		"passes a gone subcommand moved to deny":               {change: command(testGoneCommand, func(text string) string { return edit(text, "subcommands", []string{testGoneCommand}, nil) })},
		"holds a new command in subcommands": {change: command(testNewCommand, func(text string) string {
			return edit(edit(text, "deny_commands", []string{testNewCommand}, nil), "subcommands", nil, []string{testNewCommand})
		}), want: "not the flag reconcile"},
		"holds a new command in other_commands": {change: command(testNewCommand, func(text string) string {
			return edit(edit(text, "deny_commands", []string{testNewCommand}, nil), "other_commands", nil, []string{testNewCommand})
		}), want: "not the flag reconcile"},
		"holds a dropped subcommand": {change: command(testNewCommand, func(text string) string { return edit(text, "subcommands", []string{testGoneCommand}, nil) }), want: "does not join deny_commands"},
		"holds a dropped deny_commands entry": {start: oldDenied, change: func() map[string]string {
			out := option(testOption, false, false)
			out[claudeManifest] = edit(edit(oldDenied[claudeManifest], "deny", nil, []string{testOption}), "deny_commands", []string{testOldCommand}, []string{testNewCommand})
			out[providerPolicyGenPath] = render(out)
			return out
		}(), want: "not the flag reconcile"},
		"holds a new command with no pin move": {change: func() map[string]string {
			out := map[string]string{claudeManifest: edit(files[claudeManifest], "deny_commands", nil, []string{testNewCommand})}
			out[providerPolicyGenPath] = render(out)
			return out
		}(), want: "not the flag reconcile"},
		"passes a goose pin move":                     {change: map[string]string{"runtime/container/Dockerfile": gooseBump}},
		"holds a new option with no deny entry":       {change: option("--zz-new", false, false), want: "not the flag reconcile"},
		"holds a new option that the manifest allows": {start: allowedBase, change: option("--zz-allowed", false, false), want: "not refused by default"},
		"holds a stale policy rendering":              {change: option("--zz-new", true, false), want: "is not the rendering"},
		"holds a policy rendering edited by hand":     {change: map[string]string{providerPolicyGenPath: strings.Replace(files[providerPolicyGenPath], `"--add-dir", `, "", 1)}, want: "is not the rendering"},
		"holds a dropped deny entry": {change: func() map[string]string {
			out := option("--zz-new", true, false)
			out[claudeManifest] = edit(out[claudeManifest], "deny", []string{"--add-dir"}, nil)
			out[providerPolicyGenPath] = render(out)
			return out
		}(), want: "not the flag reconcile"},
		"holds a manifest edit outside [flags]": {change: map[string]string{claudeManifest: strings.Replace(files[claudeManifest], "[flags]\n", "[flags]\n# x\n", 1)}, want: "not the flag reconcile"},
		"holds a fixture comment edit":          {change: map[string]string{claudeFixture: strings.Replace(stamp.ReplaceAllString(files[claudeFixture], "${1}2.1.999"), "Classify:", "Allow:", 1)}, want: "line +# Regenerate"},
		"holds an option line with no stamp":    {change: map[string]string{claudeFixture: files[claudeFixture] + "--zz-new\n"}, want: "exactly one version stamp"},
		"holds another registry":                {change: npm(replace("https://registry.npmjs.org/@ampcode/cli/", "https://evil.example/@ampcode/cli/")), want: "not its npm registry tarball"},
		"holds a dropped install-script mark":   {change: npm(replace(`"hasInstallScript": true,`, "")), want: "adds or drops a field"},
		"holds a changed bin":                   {change: npm(replace(`"amp": "bin/amp.exe"`, `"amp": "bin/evil"`)), want: `changes "bin"`},
		"holds a weak integrity":                {change: npm(replace(`"integrity": "sha512-`, `"integrity": "sha1-`)), want: "no sha512 integrity"},
		"holds a new lock package": {change: npm(replace(`"node_modules/opencode-ai": {`, `"node_modules/zz-new": {"version": "1.0.0"},
    "node_modules/opencode-ai": {`)), want: "the package list changes"},
		"holds a downgrade": {change: npm(func(p, l string) (string, string) {
			return strings.ReplaceAll(p, to, "0.0.1-gabcdef"), strings.ReplaceAll(l, to, "0.0.1-gabcdef")
		}), want: "not to a newer release"},
		"holds another build of the same release": {change: npm(func(p, l string) (string, string) {
			same := npmVersionCore(from[1]) + "-g0000000"
			return strings.ReplaceAll(p, to, same), strings.ReplaceAll(l, to, same)
		}), want: "not to a newer release"},
		"holds a range": {change: npm(func(p, l string) (string, string) {
			return strings.Replace(p, `"`+amp+`": "`+to, `"`+amp+`": "^`+to, 1), l
		}), want: "not to a newer release"},
		"holds an overrides block": {change: npm(func(p, l string) (string, string) {
			return strings.Replace(p, `"dependencies": {`, `"overrides": {"zz": "1.0.0"}, "dependencies": {`, 1), l
		}), want: "changes more than its dependencies"},
		"holds a lock that disagrees with the pin": {change: npm(func(p, l string) (string, string) { return pkg, l }), want: "does not match the pin"},
		"holds another goose line":                 {change: map[string]string{"runtime/container/Dockerfile": gooseBump + "ARG GOOSE_RELEASE_URL=https://evil.example\n"}, want: "line +ARG GOOSE_RELEASE_URL"},
	} {
		t.Run(name, func(t *testing.T) {
			start := maps.Clone(files)
			maps.Copy(start, tc.start)
			r, base := newBMRepo(t, start)
			head := r.commit(base, tc.change)
			hold, _, err := (BotMerge{Root: r.root}).scope("provider", base, head)
			if err != nil || (tc.want == "") != (hold == "") || !strings.Contains(hold, tc.want) {
				t.Fatalf("scope() = (%q, %v), want a hold with %q", hold, err, tc.want)
			}
			// The scope-guard command applies the patch to HEAD in a private index.
			patch := filepath.Join(t.TempDir(), "patch")
			diff := r.git("diff", "--binary", "--full-index", "--no-renames", base, head)
			if err := os.WriteFile(patch, []byte(diff+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			r.git("checkout", "-q", "--detach", base)
			err = CheckUpstreamRefreshScope(r.root, patch)
			if (tc.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CheckUpstreamRefreshScope() = %v, want %q", err, tc.want)
			}
		})
	}
}

// providerTreeFiles reads the real files that a provider refresh changes.
func providerTreeFiles(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, pattern := range []string{"adapters/*/adapter.toml", "adapters/README.md", "tests/fixtures/flags/*.txt", scopeGuardCodexFixture, providerPolicyGenPath, providerRefreshUncertifiedNPMDir + "/package*.json", "runtime/container/Dockerfile"} {
		paths, err := filepath.Glob(filepath.Join("..", "..", pattern))
		if err != nil || len(paths) == 0 {
			t.Fatalf("no file matches %s: %v", pattern, err)
		}
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			files[strings.TrimPrefix(filepath.ToSlash(path), "../../")] = string(data)
		}
	}
	return files
}

// codexSourceChange returns the Codex subcommand fixture of files with a new
// version, and change, which adds names to such a fixture text and deny to the
// codex deny_commands, as the pin updater and the reconcile write them.
func codexSourceChange(t *testing.T, files map[string]string) (string, func(text string, deny ...string) map[string]string) {
	t.Helper()
	const manifest = "adapters/codex/adapter.toml"
	fixture, version := files[scopeGuardCodexFixture], ""
	for _, line := range strings.Split(fixture, "\n") {
		if fields := strings.Fields(line); len(fields) == 3 && fields[0] == "#" && fields[1] == "codex-version:" {
			version = fields[2]
		}
	}
	if version == "" {
		t.Fatalf("%s has no version stamp", scopeGuardCodexFixture)
	}
	change := func(text string, deny ...string) map[string]string {
		out := map[string]string{scopeGuardCodexFixture: text}
		if len(deny) == 0 {
			return out
		}
		edited, err := editFlagsArray(files[manifest], "deny_commands", nil, deny)
		if err != nil {
			t.Fatal(err)
		}
		out[manifest] = edited
		var manifests []adapters.Manifest
		for _, path := range slices.Sorted(maps.Keys(files)) {
			if ok, _ := pathpkg.Match("adapters/*/adapter.toml", path); ok {
				text := files[path]
				if path == manifest {
					text = edited
				}
				m, err := adapters.ParseManifest(path, []byte(text))
				if err != nil {
					t.Fatal(err)
				}
				manifests = append(manifests, m)
			}
		}
		gen, err := adapters.RenderProviderPolicyGo(manifests)
		if err != nil {
			t.Fatal(err)
		}
		out[providerPolicyGenPath] = string(gen)
		return out
	}
	return strings.ReplaceAll(fixture, version, "0.999.0"), change
}

// TestProviderRefreshTreeModes lets a file that keeps its executable mode
// change, as the env reconcile changes the provider wrapper, and holds a mode
// change.
func TestProviderRefreshTreeModes(t *testing.T) {
	files := providerTreeFiles(t)
	const script = "runtime/container/provider-wrapper.sh"
	files[script] = "#!/bin/bash\n"
	r, _ := newBMRepo(t, files)
	mode := func(perm os.FileMode) string {
		if err := os.Chmod(filepath.Join(r.root, script), perm); err != nil {
			t.Fatal(err)
		}
		r.git("add", "--", script)
		return r.commit("", nil)
	}
	base := mode(0o755)
	edit := r.commit(base, map[string]string{script: "#!/bin/bash\nunset -v X\n"})
	flip := mode(0o644)
	for head, want := range map[string]string{edit: "", flip: "keeps its mode"} {
		var problems []string
		err := withScratchIndex("provider", func(index string) (err error) {
			problems, err = checkProviderRefreshTree(toolchainScopeGit{r.root, index}, base, head)
			return err
		})
		if got := strings.Join(problems, "\n"); err != nil || (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("checkProviderRefreshTree() = (%q, %v), want %q", got, err, want)
		}
	}
}
