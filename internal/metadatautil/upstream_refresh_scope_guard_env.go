// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// env-inventory reconcile pins a new Gemini env name: it adds unset -v NAME
// under the marker of sanitize_gemini_sandbox_env and the name to the
// fixture, and the refresh regenerates the wrapper digest in the manifest.
// The guard passes those edits and nothing else in the three files. The
// container-smoke compare proves the fixture entries against the bundle, and
// env-inventory check proves each class against the wrapper.
const (
	scopeGuardEnvFixture   = "tests/fixtures/env/gemini.txt"
	scopeGuardWrapperPath  = "runtime/container/provider-wrapper.sh"
	scopeGuardManifestPath = "runtime/container/control-plane-manifest.json"
	// The digest line of the wrapper follows this line in the manifest.
	scopeGuardManifestWrapperContext = " " + `      "runtime_path": "/usr/local/libexec/workcell/provider-wrapper.sh",`
)

var (
	scopeGuardEnvPinRE         = regexp.MustCompile(`^\+  unset -v ([A-Za-z_][A-Za-z0-9_]*)$`)
	scopeGuardManifestDigestRE = regexp.MustCompile(`^[-+]      "sha256": "[0-9a-f]{64}"$`)
)

// scopeGuardEnvChange is what a patch changes in the env fixture, the wrapper
// and its digest, checked once the whole patch is read.
type scopeGuardEnvChange struct {
	restamped         bool
	wrapper, manifest int      // changed lines
	pins, pinnedNames []string // the wrapper pins, and the names that the fixture adds as pinned
	removedNames      []string
}

// line reports whether a changed line of the three files is one that the
// reconcile writes, given the line before it in the hunk. stamp is the
// fixture's own version stamp, which the flag fixture rules check.
func (c *scopeGuardEnvChange) line(file, line, before string, stamp bool) bool {
	switch file {
	case scopeGuardWrapperPath:
		c.wrapper++
		m := scopeGuardEnvPinRE.FindStringSubmatch(line)
		if m == nil || before != " "+envWrapperMarker && !scopeGuardEnvPinRE.MatchString(before) {
			return false
		}
		c.pins = append(c.pins, m[1])
	case scopeGuardManifestPath:
		c.manifest++
		return scopeGuardManifestDigestRE.MatchString(line) &&
			(before == scopeGuardManifestWrapperContext || line[0] == '+' && strings.HasPrefix(before, "-      \"sha256\": "))
	case scopeGuardEnvFixture:
		if stamp {
			c.restamped = c.restamped || line[0] == '+'
			return true
		}
		fields := strings.Split(line[1:], "\t")
		if line[0] == '-' {
			if fields[0] == "name" && len(fields) == 3 {
				c.removedNames = append(c.removedNames, fields[1])
			}
			return len(fields) >= 3 && slices.Contains([]string{"name", "family", "dynamic", "reason"}, fields[0])
		}
		return scopeGuardEnvAdded(c, fields, line)
	}
	return true
}

// scopeGuardEnvAdded reports whether an added fixture line is one that the
// reconcile writes: a name pinned, set, start-env or in its envSystemNames
// class, a recorded or pinned family, a recorded dynamic entry, or the
// built-in text of the recorded or start-env reason.
func scopeGuardEnvAdded(c *scopeGuardEnvChange, fields []string, line string) bool {
	switch {
	case fields[0] == "reason":
		return line == "+reason\t"+envClassRecorded+"\t"+EnvRecordedReason || line == "+reason\t"+envClassStartEnv+"\t"+EnvStartEnvReason
	case fields[0] == "family" && len(fields) == 4:
		return fields[2] == envClassRecorded || fields[2] == envClassPinned
	case fields[0] == "dynamic" && len(fields) == 5:
		return fields[2] == envClassRecorded
	case fields[0] == "name" && len(fields) == 3:
		if fields[2] == envClassPinned {
			c.pinnedNames = append(c.pinnedNames, fields[1])
			return isEnvName(fields[1])
		}
		return slices.Contains([]string{envClassSet, envClassStartEnv}, fields[2]) || fields[2] != "" && fields[2] == envSystemNames[fields[1]]
	}
	return false
}

// check returns what an honest reconcile cannot write: a pin that is not a
// name that the fixture newly adds as pinned, or one of a name that bash or
// the loader owns; or a wrapper or digest change without the other or a
// restamp. env-inventory check then fails on a pin of a name that the wrapper
// sets or a Workcell source names.
func (c *scopeGuardEnvChange) check() []string {
	var problems []string
	if (c.wrapper > 0 || c.manifest > 0) && (!c.restamped || c.wrapper == 0 || c.manifest != 2) {
		problems = append(problems, fmt.Sprintf("%s and its manifest digest change only together, with a restamp of %s", scopeGuardWrapperPath, scopeGuardEnvFixture))
	}
	for _, name := range c.pins {
		if envSystemNames[name] != "" || envHeldName(name) || slices.Contains(c.removedNames, name) || !slices.Contains(c.pinnedNames, name) {
			problems = append(problems, fmt.Sprintf("%s: the pin of %s needs a new name %s that %s adds as pinned", scopeGuardWrapperPath, name, name, scopeGuardEnvFixture))
		}
	}
	return problems
}
