// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// botMergeNPMDirs lists the npm trees whose Dependabot bumps merge without a
// person. The markdownlint tree only lints text in CI and installs with
// --ignore-scripts. The provider CLIs run as agents, so they stay reviewed.
var botMergeNPMDirs = map[string]bool{"tools/markdownlint": true}

var (
	botMergeNPMVersionRE   = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	botMergeNPMNameRE      = regexp.MustCompile(`^(?:@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*$`)
	botMergeNPMPathRE      = regexp.MustCompile(`^(?:node_modules/(?:@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*/)*node_modules/`)
	botMergeNPMIntegrityRE = regexp.MustCompile(`^sha512-[A-Za-z0-9+/]{86}==$`)

	// botMergeNPMEntryKeys are the lockfile fields a registry package may
	// carry. hasInstallScript, link, inBundle and the like need a person.
	botMergeNPMEntryKeys = []string{
		"version", "resolved", "integrity", "license", "dependencies",
		"optionalDependencies", "peerDependencies", "peerDependenciesMeta",
		"engines", "bin", "funding", "dev", "optional", "peer", "devOptional",
		"os", "cpu", "libc", "deprecated",
	}
)

// botMergeNPMFile reports whether path is the manifest or lockfile of a tree
// in botMergeNPMDirs, and that tree.
func botMergeNPMFile(path string) (string, bool) {
	for dir := range botMergeNPMDirs {
		if path == dir+"/package.json" || path == dir+"/package-lock.json" {
			return dir, true
		}
	}
	return "", false
}

// npmScope checks a Dependabot bump of one npm tree as data, since a lockfile
// is no line format: the manifest moves only its direct pins, and up; the
// lockfile matches it, and each new or moved package is a registry tarball
// with a sha512, no install script, and no older version than before.
// It adds each new or moved package to releases.
func (b BotMerge) npmScope(dir, base, head string, releases *[]botMergeRelease) (string, error) {
	read := func(rev, file string) (map[string]any, string, error) {
		out, err := b.run("show", "--end-of-options", rev+":"+dir+"/"+file)
		if err != nil {
			// A tree without both files is no Dependabot bump of it.
			return nil, dir + "/" + file + " cannot be read at " + rev, nil
		}
		var doc map[string]any
		if err := json.Unmarshal(out, &doc); err != nil || doc == nil {
			return nil, dir + "/" + file + " is not a JSON object", nil
		}
		return doc, "", nil
	}
	var docs [4]map[string]any
	for i, at := range []struct{ rev, file string }{{base, "package.json"}, {head, "package.json"}, {base, "package-lock.json"}, {head, "package-lock.json"}} {
		doc, hold, err := read(at.rev, at.file)
		if err != nil || hold != "" {
			return hold, err
		}
		docs[i] = doc
	}
	oldManifest, newManifest, oldLock, newLock := docs[0], docs[1], docs[2], docs[3]
	if hold := npmSameExcept(dir+"/package.json", oldManifest, newManifest, "dependencies"); hold != "" {
		return hold, nil
	}
	if hold := npmSameExcept(dir+"/package-lock.json", oldLock, newLock, "packages"); hold != "" {
		return hold, nil
	}
	oldDeps, newDeps := npmStrings(oldManifest["dependencies"]), npmStrings(newManifest["dependencies"])
	if oldDeps == nil || newDeps == nil || !slices.Equal(slices.Sorted(maps.Keys(oldDeps)), slices.Sorted(maps.Keys(newDeps))) {
		return dir + "/package.json: the direct dependencies are added, removed or not exact pins", nil
	}
	for name, to := range newDeps {
		if !botMergeNPMVersionRE.MatchString(to) || !versionTripleAtLeast(to, oldDeps[name]) {
			return fmt.Sprintf("%s/package.json: %q goes from %s to %s, not to a newer release", dir, name, oldDeps[name], to), nil
		}
	}
	oldPackages, okOld := oldLock["packages"].(map[string]any)
	newPackages, okNew := newLock["packages"].(map[string]any)
	if !okOld || !okNew {
		return dir + "/package-lock.json has no packages table", nil
	}
	oldRoot, _ := oldPackages[""].(map[string]any)
	newRoot, _ := newPackages[""].(map[string]any)
	if oldRoot == nil || newRoot == nil {
		return dir + "/package-lock.json has no root package entry", nil
	}
	if hold := npmSameExcept(dir+"/package-lock.json root entry", oldRoot, newRoot, "dependencies"); hold != "" {
		return hold, nil
	}
	if !reflect.DeepEqual(npmStrings(newRoot["dependencies"]), newDeps) {
		return dir + "/package-lock.json: the root entry does not match the direct pins of package.json", nil
	}
	for name, pin := range newDeps {
		if entry, _ := newPackages["node_modules/"+name].(map[string]any); entry == nil || entry["version"] != pin {
			return fmt.Sprintf("%s/package-lock.json: %q does not match the pin %s in package.json", dir, name, pin), nil
		}
	}
	for path, entry := range newPackages {
		if path == "" || reflect.DeepEqual(oldPackages[path], entry) {
			continue
		}
		name, version, hold := npmEntry(dir, path, entry, oldPackages[path])
		if hold != "" {
			return hold, nil
		}
		*releases = append(*releases, botMergeRelease{"npm", name, version})
	}
	return "", nil
}

// npmEntry checks one new or changed lockfile package, and returns its name
// and version.
func npmEntry(dir, path string, raw, oldRaw any) (name, version, hold string) {
	where := fmt.Sprintf("%s/package-lock.json: %q", dir, path)
	entry, ok := raw.(map[string]any)
	cut := strings.LastIndex(path, "node_modules/")
	if !ok || cut < 0 || !botMergeNPMPathRE.MatchString(path[:cut+len("node_modules/")]) || botMergeNPMPathRE.FindString(path) != path[:cut+len("node_modules/")] {
		return "", "", where + " is not a node_modules package"
	}
	name = path[cut+len("node_modules/"):]
	if !botMergeNPMNameRE.MatchString(name) {
		return "", "", where + " is not a registry package name"
	}
	for key := range entry {
		if !slices.Contains(botMergeNPMEntryKeys, key) {
			return "", "", fmt.Sprintf("%s has %q, which needs a person", where, key)
		}
	}
	version, _ = entry["version"].(string)
	resolved, _ := entry["resolved"].(string)
	integrity, _ := entry["integrity"].(string)
	_, base, _ := strings.Cut(name, "/")
	if base == "" {
		base = name
	}
	switch {
	case !botMergeNPMVersionRE.MatchString(version):
		return "", "", fmt.Sprintf("%s has version %q, not an exact release", where, version)
	case resolved != "https://registry.npmjs.org/"+name+"/-/"+base+"-"+version+".tgz":
		return "", "", fmt.Sprintf("%s resolves to %q, not its npm registry tarball", where, resolved)
	case !botMergeNPMIntegrityRE.MatchString(integrity):
		return "", "", where + " has no sha512 integrity"
	}
	if old, ok := oldRaw.(map[string]any); ok {
		if from, _ := old["version"].(string); !versionTripleAtLeast(version, from) {
			return "", "", fmt.Sprintf("%s goes from %s to %s, not to a newer release", where, from, version)
		}
	}
	return name, version, ""
}

// npmSameExcept holds a document whose fields other than key changed.
func npmSameExcept(what string, from, to map[string]any, key string) string {
	a, b := maps.Clone(from), maps.Clone(to)
	delete(a, key)
	delete(b, key)
	if !reflect.DeepEqual(a, b) {
		return what + " changes more than its " + key
	}
	return ""
}

// npmStrings reads a JSON object of strings, or nil.
func npmStrings(raw any) map[string]string {
	object, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(object))
	for k, v := range object {
		s, ok := v.(string)
		if !ok {
			return nil
		}
		out[k] = s
	}
	return out
}
