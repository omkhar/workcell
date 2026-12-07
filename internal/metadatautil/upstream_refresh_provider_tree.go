// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/omkhar/workcell/internal/adapters"
	"github.com/omkhar/workcell/internal/rootio"
)

// providerRefreshUncertifiedNPMDir holds the OpenCode and Amp CLI pins, which
// the provider refresh moves. The tree check reads the tree as JSON.
const providerRefreshUncertifiedNPMDir = "runtime/container/providers-uncertified"

// providerRefreshNPMVersionRE is an npm pin that the provider refresh writes:
// a release, or a build-stamped Amp release.
var providerRefreshNPMVersionRE = regexp.MustCompile(`^(?:([0-9]+\.[0-9]+\.[0-9]+)|(` + buildStampedVersionExpr + `))$`)

// checkUpstreamRefreshScopeApplied applies the provider patch to HEAD of
// repoRoot in a private index and runs the tree check on the tree it gives.
func checkUpstreamRefreshScopeApplied(repoRoot string, patch []byte) error {
	var problems []string
	_, _, err := applyScopePatch(repoRoot, patch, "provider", func(git toolchainScopeGit, base, tree string) (err error) {
		problems, err = checkProviderRefreshTree(git, base, tree)
		return err
	})
	if err == nil && len(problems) > 0 {
		err = errors.New(strings.Join(problems, "\n"))
	}
	return err
}

// applyScopePatch applies patch to HEAD of repoRoot in a private index. It
// calls check with the base commit and the tree that the patch gives. The work
// tree and the real index are not touched.
func applyScopePatch(repoRoot string, patch []byte, kind string, check func(git toolchainScopeGit, base, tree string) error) (base, tree string, err error) {
	err = withScratchIndex(kind, func(index string) error {
		git := toolchainScopeGit{root: repoRoot, index: index}
		if base, err = git.run(nil, "rev-parse", "--verify", "--end-of-options", "HEAD^{commit}"); err != nil {
			return err
		}
		base = strings.TrimSpace(base)
		if _, err := git.run(nil, "read-tree", base); err != nil {
			return err
		}
		if _, err := git.run(patch, "apply", "--cached", "--binary", "-"); err != nil {
			return fmt.Errorf("the %s patch does not apply to %s: %w", kind, base, err)
		}
		if tree, err = git.run(nil, "write-tree"); err != nil {
			return err
		}
		tree = strings.TrimSpace(tree)
		return check(git, base, tree)
	})
	return base, tree, err
}

// withScratchIndex runs fn with the path of an index file in a private
// scratch directory, which it removes afterwards. git reads an index even for
// diff-tree, so a guard that must not touch the checkout's index uses this.
func withScratchIndex(kind string, fn func(index string) error) error {
	scratch, err := os.MkdirTemp("", "workcell-"+kind+"-scope-")
	if err != nil {
		return err
	}
	scratchParent, cleaned, err := rootio.OpenParentDirectoryNoFollow(scratch)
	if err != nil {
		return err
	}
	defer scratchParent.Close()
	defer rootio.RemoveAllAtNoFollow(scratchParent, filepath.Base(cleaned)) //nolint:errcheck // private scratch directory
	return fn(filepath.Join(cleaned, "index"))
}

// checkProviderRefreshTree judges the files of a provider refresh that a line
// rule cannot: the flag reconcile, the new names of the Codex subcommand
// fixture, and the uncertified npm pins. It returns a problem for each change
// that the reconcile or a pin move does not explain, and for each new CLI
// option or command that the new policy does not refuse.
func checkProviderRefreshTree(git toolchainScopeGit, base, head string) ([]string, error) {
	var problems []string
	fail := func(format string, args ...any) {
		problems = append(problems, "out of scope: "+fmt.Sprintf(format, args...))
	}
	raw, err := git.run(nil, "diff-tree", "-r", "-z", "--no-renames", "--raw", "--end-of-options", base, head)
	if err != nil {
		return nil, err
	}
	changed := map[string]bool{}
	fields := strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		meta := strings.Fields(strings.TrimPrefix(fields[i], ":"))
		// The line guard admits the executable mode only for the provider wrapper.
		if len(meta) != 5 || meta[0] != meta[1] || meta[0] != "100644" && meta[0] != "100755" || meta[4] != "M" {
			fail("%s: only an edit in place of a file that keeps its mode is allowed", fields[i+1])
		}
		changed[fields[i+1]] = true
	}
	before, err := providerTreeManifests(git, base)
	if err != nil {
		return nil, err
	}
	after, err := providerTreeManifests(git, head)
	if err != nil {
		return nil, err
	}
	if !slices.EqualFunc(before, after, func(a, b providerTreeManifest) bool { return a.m.ID == b.m.ID }) {
		fail("the adapter list changes")
		return problems, nil
	}
	var changes []flagChange
	for i, old := range before {
		id, manifestPath := old.m.ID, "adapters/"+old.m.ID+"/adapter.toml"
		want := old.text
		fixture := "tests/fixtures/flags/" + id + ".txt"
		// The pin updater adds the new commands of the Codex source to the
		// Codex subcommand fixture, and the reconcile denies them.
		source := id == "codex" && changed[scopeGuardCodexFixture]
		if changed[fixture] || source {
			var added, removed []string
			if changed[fixture] {
				if added, removed, err = providerTreeFlagChange(git, base, head, fixture, id); err != nil {
					fail("%s: %v", fixture, err)
					continue
				}
			}
			if len(added) > flagReconcileMaxNew {
				fail("%s: %d new options, more than the %d a refresh classifies", fixture, len(added), flagReconcileMaxNew)
			}
			change := flagChange{id: id}
			for _, flag := range removed {
				if slices.Contains(old.m.Flags.Allow, flag) {
					change.unallowed = append(change.unallowed, flag)
				}
			}
			for _, flag := range added {
				if !slices.Contains(old.m.Flags.Allow, flag) && !slices.Contains(old.m.Flags.Deny, flag) {
					change.denied = append(change.denied, flag)
				}
			}
			// The help is not in the patch, so the guard takes the new
			// deny_commands entries from the new manifest: each refuses one
			// more command. A subcommand may only leave subcommands for
			// deny_commands. The text compare below holds every other edit.
			news, olds := normalizedFlags(after[i].m).Flags, normalizedFlags(old.m).Flags
			if len(news.DenyCommands) >= len(olds.DenyCommands) && slices.Equal(news.DenyCommands[:len(olds.DenyCommands)], olds.DenyCommands) {
				change.commands = news.DenyCommands[len(olds.DenyCommands):]
			}
			for _, sub := range olds.Subcommands {
				if !slices.Contains(news.Subcommands, sub) {
					change.gone = append(change.gone, sub)
				}
			}
			if len(change.commands) > flagReconcileMaxCommands {
				fail("%s: %d new deny_commands entries, more than the %d a refresh classifies", manifestPath, len(change.commands), flagReconcileMaxCommands)
			}
			for _, sub := range change.gone {
				if !slices.Contains(change.commands, sub) {
					fail("%s: the subcommand %s leaves subcommands but does not join deny_commands", manifestPath, sub)
				}
			}
			if source {
				if hold, err := providerTreeCodexSource(git, base, head, news.DenyCommands); err != nil {
					return nil, err
				} else if hold != "" {
					fail("%s", hold)
				}
			}
			// The reconcile edits only a certified manifest (reconcileFlagsText).
			if old.m.Tier == "certified" {
				if want, err = reconcileFlagsText(want, change); err != nil {
					fail("%s: %v", manifestPath, err)
				}
			}
			// The new policy must refuse every new option, not only the new deny entries.
			changes = append(changes, flagChange{id: id, denied: added, commands: change.commands})
		}
		if after[i].text != want {
			fail("%s: the change is not the flag reconcile of its fixture (new options to deny, gone options out of allow, new commands to deny_commands)", manifestPath)
		}
	}
	if len(problems) > 0 {
		return problems, nil
	}
	ms := func(list []providerTreeManifest) []adapters.Manifest {
		out := make([]adapters.Manifest, len(list))
		for i, m := range list {
			out[i] = m.m
		}
		return out
	}
	if err := checkReconciledVerdicts(ms(before), ms(after), changes); err != nil {
		fail("a new CLI option is not refused by default, or a deny entry refuses an allowed option: %s", strings.ReplaceAll(err.Error(), "\n", "; "))
	}
	if gen, err := adapters.RenderProviderPolicyGo(ms(after)); err != nil {
		return nil, err
	} else if have, err := providerTreeFile(git, head, providerPolicyGenPath); err != nil {
		return nil, err
	} else if !bytes.Equal(gen, have) {
		fail("%s is not the rendering of the adapter manifests", providerPolicyGenPath)
	}
	if changed[providerRefreshUncertifiedNPMDir+"/package.json"] || changed[providerRefreshUncertifiedNPMDir+"/package-lock.json"] {
		if hold, err := providerRefreshNPMPins(git, base, head); err != nil {
			return nil, err
		} else if hold != "" {
			fail("%s", hold)
		}
	}
	return problems, nil
}

type providerTreeManifest struct {
	m    adapters.Manifest
	text string
}

// providerTreeManifests parses adapters/<id>/adapter.toml of each adapter
// directory at rev, in the name order of adapters.LoadManifests.
func providerTreeManifests(git toolchainScopeGit, rev string) ([]providerTreeManifest, error) {
	listing, err := git.run(nil, "ls-tree", "-z", "--end-of-options", rev+":adapters")
	if err != nil {
		return nil, err
	}
	var out []providerTreeManifest
	for _, entry := range strings.Split(strings.TrimSuffix(listing, "\x00"), "\x00") {
		meta, name, ok := strings.Cut(entry, "\t")
		switch fields := strings.Fields(meta); {
		case !ok || len(fields) != 3:
			return nil, fmt.Errorf("unexpected git ls-tree entry %q", entry)
		case fields[1] == "blob" && fields[0] == "100644":
			continue // README.md, as adapters.LoadManifests skips it
		case fields[1] != "tree":
			return nil, fmt.Errorf("adapters/%s at %s is not a directory", name, rev)
		}
		path := "adapters/" + name + "/adapter.toml"
		data, err := providerTreeFile(git, rev, path)
		if err != nil {
			return nil, err
		}
		m, err := adapters.ParseManifest(path, data)
		if err != nil {
			return nil, err
		} else if m.ID != name {
			return nil, fmt.Errorf("%s: id %q does not match its directory", path, m.ID)
		}
		out = append(out, providerTreeManifest{m, string(data)})
	}
	return out, nil
}

// providerTreeFile reads the regular file path at rev.
func providerTreeFile(git toolchainScopeGit, rev, path string) ([]byte, error) {
	entry, err := git.run(nil, "ls-tree", "-z", "--end-of-options", rev, path)
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(strings.TrimSuffix(entry, "\x00"))
	if len(fields) != 4 || fields[0] != "100644" || fields[1] != "blob" || fields[3] != path {
		return nil, fmt.Errorf("%s at %s is not a regular file", path, rev)
	}
	return git.blob(fields[2])
}

// providerTreeFlagChange returns the options that the fixture adds and drops.
func providerTreeFlagChange(git toolchainScopeGit, base, head, path, id string) (added, removed []string, err error) {
	var flags [2][]string
	for i, rev := range []string{base, head} {
		data, err := providerTreeFile(git, rev, path)
		if err != nil {
			return nil, nil, err
		}
		if _, flags[i], err = parseFlagFixture(path, id, data); err != nil {
			return nil, nil, err
		}
	}
	for _, flag := range flags[1] {
		if !slices.Contains(flags[0], flag) {
			added = append(added, flag)
		}
	}
	for _, flag := range flags[0] {
		if !slices.Contains(flags[1], flag) {
			removed = append(removed, flag)
		}
	}
	return added, removed, nil
}

// providerTreeCodexSource checks the Codex subcommand fixture as the pin
// updater writes it (updateCodexSubcommandFixture). The fixture keeps each
// name and adds at most flagReconcileMaxCommands names, each of at most
// flagReconcileMaxNameBytes bytes. A Codex policy set or deny, the new
// deny_commands list, must name each new name. checkReconciledVerdicts
// proves that the policy refuses each new deny_commands entry.
func providerTreeCodexSource(git toolchainScopeGit, base, head string, deny []string) (string, error) {
	var names [2][]string
	for i, rev := range []string{base, head} {
		data, err := providerTreeFile(git, rev, scopeGuardCodexFixture)
		if err != nil {
			return "", err
		}
		if names[i], err = codexFixtureNames(string(data)); err != nil {
			return fmt.Sprintf("%s: %v", scopeGuardCodexFixture, err), nil
		}
	}
	for _, name := range names[0] {
		if !slices.Contains(names[1], name) {
			return fmt.Sprintf("%s: the command %s leaves the fixture, which needs a person", scopeGuardCodexFixture, name), nil
		}
	}
	added := slices.DeleteFunc(slices.Clone(names[1]), func(name string) bool { return slices.Contains(names[0], name) })
	if len(added) > flagReconcileMaxCommands {
		return fmt.Sprintf("%s: %d new commands, more than the %d a refresh classifies", scopeGuardCodexFixture, len(added), flagReconcileMaxCommands), nil
	}
	for _, name := range added {
		switch {
		case len(name) > flagReconcileMaxNameBytes:
			return fmt.Sprintf("%s: the new command %.64s... is longer than %d bytes", scopeGuardCodexFixture, name, flagReconcileMaxNameBytes), nil
		case !codexPolicyClassifies(name) && !slices.Contains(deny, name):
			return fmt.Sprintf("%s: the new command %s is in no Codex policy set and not in deny_commands", scopeGuardCodexFixture, name), nil
		}
	}
	return "", nil
}

// providerRefreshNPMPins checks the uncertified provider npm tree as data. The
// manifest moves only the values of its direct pins, never down. The lockfile
// keeps its package list; a moved entry changes only its version, its registry
// tarball, its sha512, and the versions it names. Every other field, for
// example hasInstallScript, stays as it was.
func providerRefreshNPMPins(git toolchainScopeGit, base, head string) (string, error) {
	var docs [4]map[string]any
	for i, at := range []struct{ rev, file string }{{base, "package.json"}, {head, "package.json"}, {base, "package-lock.json"}, {head, "package-lock.json"}} {
		path := providerRefreshUncertifiedNPMDir + "/" + at.file
		data, err := providerTreeFile(git, at.rev, path)
		if err != nil {
			return "", err
		}
		if json.Unmarshal(data, &docs[i]) != nil || docs[i] == nil {
			return path + " is not a JSON object", nil
		}
	}
	dir := providerRefreshUncertifiedNPMDir
	if hold := cmp.Or(npmSameExcept(dir+"/package.json", docs[0], docs[1], "dependencies"), npmSameExcept(dir+"/package-lock.json", docs[2], docs[3], "packages")); hold != "" {
		return hold, nil
	}
	oldDeps, newDeps := npmStrings(docs[0]["dependencies"]), npmStrings(docs[1]["dependencies"])
	if hold := providerRefreshNPMVersions(dir+"/package.json dependencies", oldDeps, newDeps); hold != "" {
		return hold, nil
	}
	oldPackages, _ := docs[2]["packages"].(map[string]any)
	newPackages, _ := docs[3]["packages"].(map[string]any)
	if oldPackages == nil || newPackages == nil || !slices.Equal(slices.Sorted(maps.Keys(oldPackages)), slices.Sorted(maps.Keys(newPackages))) {
		return dir + "/package-lock.json: the package list changes", nil
	}
	for _, path := range slices.Sorted(maps.Keys(newPackages)) {
		if hold := providerRefreshNPMEntry(dir, path, oldPackages[path], newPackages[path]); hold != "" {
			return hold, nil
		}
	}
	root, _ := newPackages[""].(map[string]any)
	if root == nil || !reflect.DeepEqual(npmStrings(root["dependencies"]), newDeps) {
		return dir + "/package-lock.json: the root entry does not match the pins of package.json", nil
	}
	for name, pin := range newDeps {
		if entry, _ := newPackages["node_modules/"+name].(map[string]any); entry == nil || entry["version"] != pin {
			return fmt.Sprintf("%s/package-lock.json: %q does not match the pin %s in package.json", dir, name, pin), nil
		}
	}
	return "", nil
}

// providerRefreshNPMEntry checks one lockfile package entry.
func providerRefreshNPMEntry(dir, path string, oldRaw, newRaw any) string {
	where := fmt.Sprintf("%s/package-lock.json: %q", dir, path)
	old, _ := oldRaw.(map[string]any)
	entry, _ := newRaw.(map[string]any)
	switch {
	case reflect.DeepEqual(old, entry):
		return ""
	case old == nil || entry == nil || !slices.Equal(slices.Sorted(maps.Keys(old)), slices.Sorted(maps.Keys(entry))):
		return where + " adds or drops a field"
	case path == "":
		return npmSameExcept(where, old, entry, "dependencies")
	}
	name, ok := strings.CutPrefix(path, "node_modules/")
	if !ok || !botMergeNPMNameRE.MatchString(name) {
		return where + " is not a top-level registry package"
	}
	_, short, scoped := strings.Cut(name, "/")
	if !scoped {
		short = name
	}
	version, _ := entry["version"].(string)
	for key := range entry {
		switch key {
		case "version":
			if hold := providerRefreshNPMVersions(where, map[string]string{"version": stringOf(old[key])}, map[string]string{"version": version}); hold != "" {
				return hold
			}
		case "resolved":
			if entry[key] != "https://registry.npmjs.org/"+name+"/-/"+short+"-"+version+".tgz" {
				return fmt.Sprintf("%s resolves to %q, not its npm registry tarball", where, entry[key])
			}
		case "integrity":
			if integrity, _ := entry[key].(string); !botMergeNPMIntegrityRE.MatchString(integrity) {
				return where + " has no sha512 integrity"
			}
		case "dependencies", "optionalDependencies":
			if hold := providerRefreshNPMVersions(where+" "+key, npmStrings(old[key]), npmStrings(entry[key])); hold != "" {
				return hold
			}
		default:
			if !reflect.DeepEqual(old[key], entry[key]) {
				return fmt.Sprintf("%s changes %q, which needs a person", where, key)
			}
		}
	}
	return ""
}

// providerRefreshNPMVersions holds a map of pins whose names change, or whose
// value moves to no exact version or to an older release.
func providerRefreshNPMVersions(where string, from, to map[string]string) string {
	if from == nil || to == nil || !slices.Equal(slices.Sorted(maps.Keys(from)), slices.Sorted(maps.Keys(to))) {
		return where + ": the names change, or a value is not a string"
	}
	for name, v := range to {
		old, now := providerRefreshNPMVersionRE.FindStringSubmatch(from[name]), providerRefreshNPMVersionRE.FindStringSubmatch(v)
		if v == from[name] {
			continue
		} else if order, ok := compareToolchainVersions(npmVersionCore(v), npmVersionCore(from[name])); old == nil || now == nil || !ok || order <= 0 {
			return fmt.Sprintf("%s: %q goes from %s to %s, not to a newer release", where, name, from[name], v)
		}
	}
	return ""
}

// npmVersionCore is the X.Y.Z of a pin that providerRefreshNPMVersionRE matches.
func npmVersionCore(version string) string {
	core, _, _ := strings.Cut(version, "-")
	return core
}

func stringOf(value any) string {
	s, _ := value.(string)
	return s
}
