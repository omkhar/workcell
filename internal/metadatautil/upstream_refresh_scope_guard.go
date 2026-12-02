// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/omkhar/workcell/internal/rootio"
)

const scopeGuardMaxPatchBytes = 16 << 20

const scopeGuardMaxProblems = 50

const scopeGuardNoNewline = "\\ No newline at end of file"

const (
	scopeGuardDockerfilePath  = "runtime/container/Dockerfile"
	scopeGuardPackageJSONPath = "runtime/container/providers/package.json"
	scopeGuardCodexFixture    = "tests/fixtures/codex-subcommands.txt"
	scopeGuardLockfilePath    = "runtime/container/providers/package-lock.json"
	scopeGuardEnvFixture      = "tests/fixtures/env/gemini.txt"
	scopeGuardWrapperPath     = "runtime/container/provider-wrapper.sh"
	scopeGuardManifestPath    = "runtime/container/control-plane-manifest.json"
	// The digest line of the wrapper follows this line in the manifest.
	scopeGuardManifestWrapperContext = " " + `      "runtime_path": "/usr/local/libexec/workcell/provider-wrapper.sh",`
)

// env-inventory reconcile denies a new Gemini env name: it adds an empty pin
// under the marker of sanitize_gemini_sandbox_env and a pinned name to the
// fixture, and the refresh regenerates the wrapper digest in the manifest.
var (
	scopeGuardEnvPinRE         = regexp.MustCompile(`^\+  export [A-Za-z_][A-Za-z0-9_]*=""$`)
	scopeGuardManifestDigestRE = regexp.MustCompile(`^[-+]      "sha256": "[0-9a-f]{64}"$`)
)

// scopeGuardFlagFixtureRE matches a flag or env inventory fixture. A provider
// bump may change only its one "# <id>-version:" stamp line, as the pin
// updater's restamp does; the container-smoke checks prove the entries.
var (
	scopeGuardFlagFixtureRE   = regexp.MustCompile(`^tests/fixtures/(?:flags|env)/([a-z][a-z0-9-]*)\.txt$`)
	scopeGuardFlagStampLineRE = regexp.MustCompile(`^[-+]# ([a-z][a-z0-9-]*)-version: [0-9]+\.[0-9]+\.[0-9]+$`)
)

const scopeGuardLockSemver = `[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.]+)?`

var (
	// Dockerfile lines may change only when they are provider version ARG
	// lines or the indented checksum assignments inside the provider RUN blocks.
	scopeGuardDockerfileLineRE = regexp.MustCompile(
		`^[-+](ARG (CLAUDE|CODEX|COPILOT)_VERSION=[A-Za-z0-9._+-]+|\s+(CLAUDE_SHA256|CODEX_SHA256|CODEX_CODE_MODE_HOST_SHA256|COPILOT_SHA256)="[0-9a-f]{64}"; \\)$`)
	// package.json may change only the pinned Gemini CLI version, because
	// npm ci installs every dependency that file declares.
	scopeGuardPackageJSONLineRE = regexp.MustCompile(`^[-+]\s+"@google/gemini-cli": "[A-Za-z0-9._+-]+",?$`)
	// The Codex fixture may change only its comment header, which carries the
	// version stamp and source tag. A bump that needs new subcommand tokens is
	// held for human review.
	scopeGuardCodexStampLineRE = regexp.MustCompile(`^[-+](# codex-version: |#.*openai/codex tag rust-v)[0-9]+\.[0-9]+\.[0-9]+(\D|$)`)
	scopeGuardSemverRE         = regexp.MustCompile(`[0-9]+\.[0-9]+\.[0-9]+`)
	scopeGuardPathRE           = regexp.MustCompile(
		`^(runtime/container/providers/package(-lock)?\.json|tests/fixtures/codex-subcommands\.txt|tests/fixtures/flags/[a-z][a-z0-9-]*\.txt|tests/fixtures/env/gemini\.txt|runtime/container/(provider-wrapper\.sh|control-plane-manifest\.json))$`)
	scopeGuardHeaderOnlyRE = regexp.MustCompile(
		`^(old mode|new mode|deleted file mode|rename |copy |similarity |dissimilarity )`)
	// The lockfile may change only the Gemini CLI entry (version, resolved,
	// integrity) and the root pin for it. Each changed block must follow the
	// exact context line that names its owner. Any other changed line,
	// including an added or removed package, breaks the block shape.
	scopeGuardLockEntryContext = " " + `    "node_modules/@google/gemini-cli": {`
	scopeGuardLockRootContext  = " " + `      "dependencies": {`
	scopeGuardLockVersionRE    = regexp.MustCompile(`^([-+])      "version": "(` + scopeGuardLockSemver + `)",$`)
	scopeGuardLockResolvedRE   = regexp.MustCompile(
		`^([-+])      "resolved": "https://registry\.npmjs\.org/@google/gemini-cli/-/gemini-cli-(` + scopeGuardLockSemver + `)\.tgz",$`)
	scopeGuardLockIntegrityRE = regexp.MustCompile(`^([-+])      "integrity": "sha512-[A-Za-z0-9+/]+=*",$`)
	scopeGuardLockRootDepRE   = regexp.MustCompile(`^([-+])        "@google/gemini-cli": "(` + scopeGuardLockSemver + `)"$`)
	scopeGuardHunkRE          = regexp.MustCompile(`^@@ -\d+(?:,(\d{1,6}))? \+\d+(?:,(\d{1,6}))? @@`)
)

// CheckUpstreamRefreshScope reads one git patch without following symlinks
// and returns an error that lists every change outside the agent-bump surface.
// The parser follows hunk line counts and fails closed on any line it does not
// recognize, so git apply cannot see a target that the guard did not check.
// A rejected patch is still a valid PR. A human must review it.
func CheckUpstreamRefreshScope(patchPath string) error {
	data, err := rootio.ReadFileNoFollow(patchPath, "upstream-refresh patch", scopeGuardMaxPatchBytes)
	if err != nil {
		return err
	}
	return checkUpstreamRefreshScopePatch(data)
}

func checkUpstreamRefreshScopePatch(data []byte) error {
	var problems []string
	fail := func(format string, args ...any) {
		problems = append(problems, "out of scope: "+fmt.Sprintf(format, args...))
	}
	var file string
	var seen, newFile, afterChange, hunkChanged bool
	var oldHeaders, newHeaders, hunks, remOld, remNew int
	var removedKeys, addedKeys, addedVersions []string
	var lockBlocks []scopeGuardLockBlock
	var changedBefore, flagFixture bool
	var prevLine string
	env := scopeGuardEnvChange{removed: map[string][]string{}}
	closeSection := func() {
		switch {
		case file == "":
		case remOld != 0 || remNew != 0:
			fail("%s: truncated hunk", file)
		case hunks == 0:
			fail("%s: incomplete patch section (no hunk)", file)
		case !hunkChanged:
			fail("%s: hunk without an added or removed line", file)
		case file == scopeGuardLockfilePath && scopeGuardLockProblem(lockBlocks) != "":
			fail("%s: %s", file, scopeGuardLockProblem(lockBlocks))
		case file == scopeGuardCodexFixture && (len(addedVersions) != 2 || addedVersions[0] != addedVersions[1]):
			fail("%s: the version stamp and source tag must both change to the same version", file)
		case flagFixture && len(addedVersions) != 1:
			fail("%s: exactly one version stamp line may change", file)
		case (file == scopeGuardDockerfilePath || file == scopeGuardCodexFixture || flagFixture || file == scopeGuardPackageJSONPath || file == scopeGuardManifestPath) && !slices.Equal(removedKeys, addedKeys):
			// Docker and the shell use the last assignment, the updater reads the first.
			fail("%s: provider assignments must be replaced one for one, not added, removed, or reordered", file)
		}
	}
	lines := bufio.NewScanner(bytes.NewReader(data))
	lines.Split(scopeGuardSplitLF)
	for lines.Scan() {
		line := lines.Text()
		if len(problems) >= scopeGuardMaxProblems {
			problems = append(problems, "out of scope: further problems omitted")
			break
		}
		fields := strings.Fields(line)
		if remOld > 0 || remNew > 0 {
			switch {
			case line == scopeGuardNoNewline:
				// git rejects a marker that does not directly follow a changed line.
				if !afterChange {
					fail("%s: misplaced no-newline marker", file)
				}
				afterChange = false
				prevLine = line
				continue
			case strings.HasPrefix(line, "-"):
				remOld--
				changedBefore, afterChange, hunkChanged = afterChange, true, true
			case strings.HasPrefix(line, "+"):
				remNew--
				changedBefore, afterChange, hunkChanged = afterChange, true, true
			case strings.HasPrefix(line, " "):
				remOld--
				remNew--
				afterChange = false
			default:
				fail("%s: unrecognized hunk line %q", file, line)
				remOld, remNew = 0, 0
				continue
			}
			if remOld < 0 || remNew < 0 {
				fail("%s: hunk longer than its header", file)
				remOld, remNew = 0, 0
			}
			if file == scopeGuardLockfilePath && (line[0] == '-' || line[0] == '+') {
				if !changedBefore {
					lockBlocks = append(lockBlocks, scopeGuardLockBlock{context: prevLine})
				}
				lockBlocks[len(lockBlocks)-1].lines = append(lockBlocks[len(lockBlocks)-1].lines, line)
			}
			before := prevLine
			prevLine = line
			changed := strings.HasPrefix(line, "-") || strings.HasPrefix(line, "+")
			stamp := flagFixture && scopeGuardFlagStampOf(file, line)
			if changed &&
				(file == scopeGuardDockerfilePath && !scopeGuardDockerfileLineRE.MatchString(line) ||
					file == scopeGuardPackageJSONPath && !scopeGuardPackageJSONLineRE.MatchString(line) ||
					file == scopeGuardCodexFixture && !scopeGuardCodexStampLineRE.MatchString(line) ||
					flagFixture && !stamp && !(file == scopeGuardEnvFixture && scopeGuardEnvEntryLine(line)) ||
					file == scopeGuardWrapperPath && !(scopeGuardEnvPinRE.MatchString(line) && (before == " "+envWrapperMarker || scopeGuardEnvPinRE.MatchString(before))) ||
					file == scopeGuardManifestPath && !(scopeGuardManifestDigestRE.MatchString(line) && (before == scopeGuardManifestWrapperContext || line[0] == '+' && strings.HasPrefix(before, "-")))) {
				fail("%s: line %s", file, line)
			}
			if changed {
				env.add(file, line, stamp)
			}
			if file == scopeGuardManifestPath && changed {
				line = string(line[0]) + "wrapper digest"
			}
			if file == scopeGuardDockerfilePath || file == scopeGuardCodexFixture || stamp || file == scopeGuardPackageJSONPath || file == scopeGuardManifestPath {
				key, _, _ := strings.Cut(strings.TrimSpace(line[1:]), "=")
				if file == scopeGuardPackageJSONPath {
					key = "gemini pin" // the line regexp admits only that pin
				}
				if file == scopeGuardCodexFixture || flagFixture {
					key = scopeGuardSemverRE.ReplaceAllString(line[1:], "V")
					if line[0] == '+' {
						addedVersions = append(addedVersions, scopeGuardSemverRE.FindString(line))
					}
				}
				if line[0] == '-' {
					removedKeys = append(removedKeys, key)
				} else if line[0] == '+' {
					addedKeys = append(addedKeys, key)
				}
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "diff --git "):
			closeSection()
			file, newFile, hunkChanged, oldHeaders, newHeaders, hunks = "", false, false, 0, 0, 0
			removedKeys, addedKeys, addedVersions, lockBlocks, prevLine = nil, nil, nil, nil, ""
			if len(fields) != 4 || !strings.HasPrefix(fields[2], "a/") || !strings.HasPrefix(fields[3], "b/") || fields[2][2:] != fields[3][2:] {
				fail("unsupported diff header (rename, copy, or unusual path): %s", line)
				continue
			}
			file, seen = fields[2][2:], true
			flagFixture = scopeGuardFlagFixtureRE.MatchString(file)
			if file != scopeGuardDockerfilePath && !scopeGuardPathRE.MatchString(file) {
				fail("path %s", file)
			}
		case file == "":
			fail("line outside a checked diff section: %q", line)
		case scopeGuardHeaderOnlyRE.MatchString(line):
			fail("%s: %s", file, line)
		case strings.HasPrefix(line, "new file mode "):
			if newFile || oldHeaders > 0 || newHeaders > 0 || hunks > 0 {
				fail("%s: new file mode must be the first and only mode line, before the file headers: %s", file, line)
			}
			newFile = true
			if len(fields) < 4 || fields[3] != "100644" {
				fail("%s: %s", file, line)
			}
		case strings.HasPrefix(line, "GIT binary patch") || strings.HasPrefix(line, "Binary files "):
			fail("%s: binary change", file)
		case strings.HasPrefix(line, "index "):
			// The provider wrapper is the one executable file in scope.
			if len(fields) > 3 || len(fields) < 2 || len(fields) == 3 && fields[2] != "100644" && (file != scopeGuardWrapperPath || fields[2] != "100755") {
				fail("%s: %s", file, line)
			}
		case strings.HasPrefix(line, "--- "), strings.HasPrefix(line, "+++ "):
			// git apply takes target paths from these headers, not from the diff line.
			want := "--- a/" + file
			if line[0] == '+' {
				want = "+++ b/" + file
				newHeaders++
			} else {
				oldHeaders++
				if newFile {
					want = "--- /dev/null"
				}
			}
			if hunks > 0 {
				fail("%s: file header after a hunk: %s", file, line)
			} else if line != want {
				fail("%s: file header does not match the diff path: %s", file, line)
			}
		case strings.HasPrefix(line, "@@ "):
			m := scopeGuardHunkRE.FindStringSubmatch(line)
			if m == nil || oldHeaders != 1 || newHeaders != 1 {
				fail("%s: malformed hunk or not exactly one old and one new file header: %s", file, line)
				continue
			}
			if hunks > 0 && !hunkChanged {
				fail("%s: hunk without an added or removed line", file)
			}
			afterChange, hunkChanged, prevLine = false, false, ""
			remOld, remNew = scopeGuardHunkCount(m[1]), scopeGuardHunkCount(m[2])
			if newFile && remOld != 0 {
				fail("%s: new file hunk must have no old lines: %s", file, line)
				remOld, remNew = 0, 0
				continue
			}
			if remOld == 0 && remNew == 0 {
				fail("%s: zero-line hunk: %s", file, line)
				continue
			}
			hunks++
		case line == scopeGuardNoNewline && hunks > 0:
			if !afterChange {
				fail("%s: misplaced no-newline marker", file)
			}
			afterChange = false
		default:
			fail("%s: unrecognized patch line %q", file, line)
		}
	}
	if err := lines.Err(); err != nil {
		fail("unreadable patch: %v", err)
	}
	if len(problems) < scopeGuardMaxProblems {
		closeSection()
		for _, problem := range env.problems() {
			fail("%s", problem)
		}
	}
	if !seen {
		fail("empty patch")
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n"))
	}
	return nil
}

// scopeGuardEnvChange is what a patch changes in the env fixture, the
// provider wrapper and its manifest digest. The guard checks the three
// together once it has read the whole patch, as git orders runtime/ before
// tests/.
type scopeGuardEnvChange struct {
	restamped, wrapper, manifest bool
	pins, removedReasons         []string
	added                        [][]string          // kind, key, class and the rest of an added entry
	removed                      map[string][]string // the fields of a removed entry, by kind and key
}

func (c *scopeGuardEnvChange) add(file, line string, stamp bool) {
	switch {
	case file == scopeGuardWrapperPath:
		c.wrapper = true
		if name, ok := strings.CutPrefix(line, "+  export "); ok && scopeGuardEnvPinRE.MatchString(line) {
			c.pins = append(c.pins, strings.TrimSuffix(name, `=""`))
		}
	case file == scopeGuardManifestPath:
		c.manifest = true
	case file == scopeGuardEnvFixture && stamp:
		c.restamped = true // the section check wants one added stamp line
	case file == scopeGuardEnvFixture:
		switch fields := strings.Split(line[1:], "\t"); {
		case len(fields) < 3:
		case fields[0] == "reason" && line[0] == '-':
			c.removedReasons = append(c.removedReasons, fields[1])
		case fields[0] == "reason":
		case line[0] == '+':
			c.added = append(c.added, fields)
		default:
			c.removed[fields[0]+"\t"+fields[1]] = fields
		}
	}
}

// problems returns what an honest reconcile cannot write. A new pin must be
// a new name that the fixture adds as pinned, and not a standard name that an
// empty value breaks or a name that bash, the loader or glibc reads. An entry
// keeps its class at the same count and fingerprint, and a family stays
// pinned at a new fingerprint only if it was pinned; any other changed family
// or dynamic entry is recorded. A reason goes only with the last of its users,
// which the patch removes. The wrapper and its digest change together, and
// only with a restamp of the fixture. env-inventory check then fails on a pin
// of a name that the wrapper or the runtime sets, and container smoke on a
// name that the bundle does not read.
func (c *scopeGuardEnvChange) problems() []string {
	var problems []string
	if (c.wrapper || c.manifest) && !c.restamped || c.wrapper != c.manifest {
		problems = append(problems, fmt.Sprintf("%s and its manifest digest change only together, with a restamp of %s", scopeGuardWrapperPath, scopeGuardEnvFixture))
	}
	for _, fields := range c.added {
		old, removed := c.removed[fields[0]+"\t"+fields[1]]
		if removed && slices.Equal(old[3:], fields[3:]) && old[2] != fields[2] || fields[0] == "family" && fields[2] == envClassPinned && (!removed || old[2] != envClassPinned) {
			problems = append(problems, fmt.Sprintf("%s: %s %s becomes %s; the reconcile keeps the class of an entry", scopeGuardEnvFixture, fields[0], fields[1], fields[2]))
		}
	}
	for _, id := range c.removedReasons {
		users := func(entries []string) bool { return len(entries) > 2 && entries[2] == id }
		if slices.ContainsFunc(c.added, users) || !slices.ContainsFunc(slices.Collect(maps.Values(c.removed)), users) {
			problems = append(problems, fmt.Sprintf("%s: reason %s goes, but no entry that the patch removes used it, or an entry that it adds uses it", scopeGuardEnvFixture, id))
		}
	}
	for _, name := range c.pins {
		_, removed := c.removed["name\t"+name]
		if envSystemNames[name] != "" || envHeldName(name) || removed || !slices.ContainsFunc(c.added, func(fields []string) bool {
			return slices.Equal(fields, []string{"name", name, envClassPinned})
		}) {
			problems = append(problems, fmt.Sprintf("%s: the pin of %s needs a new name %s that %s adds as pinned", scopeGuardWrapperPath, name, name, scopeGuardEnvFixture))
		}
	}
	return problems
}

// scopeGuardEnvEntryLine reports whether a changed line of the env fixture
// is one that the reconcile writes without a review: a dropped entry or
// reason, a new name that the wrapper pins or sets, a standard name in its own
// class, or a recorded family or dynamic entry and its reason. Any other new
// entry or reason waits for a review; check fails on it until it has a class.
func scopeGuardEnvEntryLine(line string) bool {
	fields := strings.Split(line[1:], "\t")
	if line[0] == '-' {
		return len(fields) >= 3 && slices.Contains([]string{"name", "family", "dynamic", "reason"}, fields[0])
	}
	if recorded := fields[0] == "family" && len(fields) == 4 || fields[0] == "dynamic" && len(fields) == 5; recorded || fields[0] == "reason" {
		return recorded && (fields[2] == envClassRecorded || fields[0] == "family" && fields[2] == envClassPinned) || line == "+reason\t"+envClassRecorded+"\t"+envRecordedReason
	}
	return len(fields) == 3 && fields[0] == "name" && isEnvName(fields[1]) &&
		(fields[2] == envClassPinned || fields[2] == envClassSet || fields[2] != "" && fields[2] == envSystemNames[fields[1]])
}

// scopeGuardFlagStampOf reports whether line is the version stamp of the flag
// or env fixture at path, and no other line.
func scopeGuardFlagStampOf(path, line string) bool {
	m := scopeGuardFlagStampLineRE.FindStringSubmatch(line)
	return m != nil && scopeGuardFlagFixtureRE.FindStringSubmatch(path)[1] == m[1]
}

// scopeGuardLockBlock is one run of changed lines and the line before it.
type scopeGuardLockBlock struct {
	context string
	lines   []string
}

// scopeGuardLockProblem returns "" when the changed blocks are exactly the
// Gemini CLI root pin and the Gemini CLI lockfile entry for one version bump.
func scopeGuardLockProblem(blocks []scopeGuardLockBlock) string {
	const shape = "only the Gemini CLI version, resolved, and integrity lines and the root pin may change"
	if len(blocks) != 2 || blocks[0].context != scopeGuardLockRootContext || blocks[1].context != scopeGuardLockEntryContext ||
		len(blocks[0].lines) != 2 || len(blocks[1].lines) != 6 {
		return shape
	}
	root, entry := blocks[0].lines, blocks[1].lines
	// git prints the removed lines first, then the added lines.
	var oldVer, newVer string
	for i, re := range []*regexp.Regexp{scopeGuardLockRootDepRE, scopeGuardLockRootDepRE} {
		m := re.FindStringSubmatch(root[i])
		if m == nil || m[1] != string("-+"[i]) {
			return shape
		}
		if i == 0 {
			oldVer = m[2]
		} else {
			newVer = m[2]
		}
	}
	for i, line := range entry {
		sign := string("-+"[i/3])
		ver := oldVer
		if i >= 3 {
			ver = newVer
		}
		var m []string
		switch i % 3 {
		case 0:
			m = scopeGuardLockVersionRE.FindStringSubmatch(line)
		case 1:
			m = scopeGuardLockResolvedRE.FindStringSubmatch(line)
		default:
			m = scopeGuardLockIntegrityRE.FindStringSubmatch(line)
			if m != nil {
				m = append(m, ver)
			}
		}
		if m == nil || m[1] != sign || m[2] != ver {
			return shape
		}
	}
	return ""
}

func scopeGuardHunkCount(text string) int {
	if text == "" {
		return 1
	}
	n, _ := strconv.Atoi(text) // the regexp bounds text to six digits
	return n
}

// scopeGuardSplitLF splits on LF only. bufio.ScanLines would drop a trailing
// CR that git keeps as part of the line. git rejects an unterminated last
// line, so the splitter does too.
func scopeGuardSplitLF(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return 0, nil, errors.New("final patch line has no newline")
	}
	return 0, nil, nil
}
