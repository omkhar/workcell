// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/omkhar/workcell/internal/adapters"
	"github.com/omkhar/workcell/internal/rootio"
)

// The env inventory lists each environment variable that the pinned Gemini
// bundle reads. Gemini loads a .env file that the agent can write, so each
// variable must be pinned by the provider wrapper, set by Workcell, or passed
// with a reason. The inventory is extracted from the bundle in the runtime
// image, and a new variable enters the fixture as "unclassified".

// EnvInventoryEntry is one fixture line. Kind is "name" for a variable,
// "family" for a computed name with "*" for each computed part, or "dynamic"
// for a computed key that the inventory cannot name.
type EnvInventoryEntry struct {
	Kind, Key, Class string
}

// EnvInventory is a parsed fixture.
type EnvInventory struct {
	Version string
	Reasons map[string]string
	Entries []EnvInventoryEntry
}

const (
	envClassPinned       = "pinned"
	envClassSet          = "set"
	envClassUnclassified = "unclassified"
	envInventoryLimit    = 1 << 20
	envBundleLimit       = 256 << 20
)

var (
	envFixtureStampRE = regexp.MustCompile(`^# gemini-version: ([0-9]+\.[0-9]+\.[0-9]+)$`)
	envReasonIDRE     = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	envNameRE         = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// envShapeRE is the shape of a variable name read through an alias of
	// process.env, so that a property of an unrelated env object is not read.
	envShapeRE     = regexp.MustCompile(`^(?:_?[A-Z][A-Z0-9_]*|[a-z][a-z0-9]*(?:_[a-z0-9]+)+)$`)
	envQuotedRE    = regexp.MustCompile(`^(?:"([^"\\\n]+)"|'([^'\\\n]+)')$`)
	envTemplateRE  = regexp.MustCompile("^`([^`]*)`$")
	envPlaceholder = regexp.MustCompile(`\$\{[^}]*\}`)
	envMemberRE    = regexp.MustCompile(`^[\w$]+(?:\.[\w$]+)*\.([\w$]+)$`)
	// A call to fooFromEnv("NAME") or (0, x.getEnv)("NAME") reads NAME.
	envHelperRE = regexp.MustCompile("(?:^|[^\\w$])[\\w$]*[Ee]nv[\\w$]*\\)?\\s*\\(\\s*(?:\"([^\"\\\\\\n]+)\"|'([^'\\\\\\n]+)'|`([^`\\n]*)`)")
	// A helper call or a key that starts "NAME_" + ... reads a family.
	envHelperConcatRE = regexp.MustCompile("(?:^|[^\\w$])[\\w$]*[Ee]nv[\\w$]*\\)?\\s*\\(\\s*(?:\"([A-Za-z_][A-Za-z0-9_]*)\"|'([A-Za-z_][A-Za-z0-9_]*)')\\s*\\+")
	envConcatRE       = regexp.MustCompile(`^(?:"([A-Za-z_][A-Za-z0-9_]*)"|'([A-Za-z_][A-Za-z0-9_]*)')\s*\+`)
	envSomeInRE       = regexp.MustCompile(`\[((?:\s*(?:"[A-Za-z_][A-Za-z0-9_]*"|'[A-Za-z_][A-Za-z0-9_]*')\s*,?)+)\]\.some\(\s*\(?\s*([\w$]+)\s*\)?\s*=>\s*([\w$]+)\s+in$`)
	envListNameRE     = regexp.MustCompile(`"([A-Za-z_][A-Za-z0-9_]*)"|'([A-Za-z_][A-Za-z0-9_]*)'`)
	envInWordRE       = regexp.MustCompile(`(?:^|[^\w$])in$`)
	// Gemini reads GEMINI_PROMPT_<SECTION> for each section named here.
	envPromptSectionRE = regexp.MustCompile(`(?:withSection|isSectionEnabled)\(\s*"([A-Za-z]+)"`)
	envInRE            = regexp.MustCompile(`(?:"([^"\\\n]+)"|'([^'\\\n]+)')\s*in$`)
	envHasOwnRE        = regexp.MustCompile(`(?:hasOwn(?:Property\.call)?|Reflect\.(?:get|has))\($`)
	envHasOwnKeyRE     = regexp.MustCompile(`^\s*,\s*(?:"([^"\\\n]+)"|'([^'\\\n]+)')`)
	envTrailingDigits  = regexp.MustCompile(`\b([A-Za-z_$]+)[0-9]+\b`)
	// The rest of a pattern such as { env: env2, argv } = process, up to the
	// object, which must not be followed by a member access.
	envOutOfProcessRE = regexp.MustCompile(`^\s*(?::\s*[\w$]+\s*)?(?:,[^}]*)?\}\s*=\s*([\w$]+)\s*(?:[^\s\w$.\[]|$)`)
)

// EnvFixturePath is the checked-in inventory of the Gemini bundle.
func EnvFixturePath(root string) string {
	return filepath.Join(root, "tests", "fixtures", "env", "gemini.txt")
}

func firstGroup(match []string) string {
	for _, group := range match[1:] {
		if group != "" {
			return group
		}
	}
	return ""
}

func isEnvIdentByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// envReceiver is one read of process.env, or of an object named env, env2,
// fooEnv or foo.env that may alias it. A direct receiver is the env of an
// object named process, node_process, PROCESS and the like, and every use of
// it must name a variable or be a dynamic entry. escape, when set, is the
// dynamic entry of a use that hands out the whole of process.env.
type envReceiver struct {
	start, end int
	direct     bool
	text       string
	escape     string
}

func isEnvDigit(c byte) bool { return c >= '0' && c <= '9' }

func isEnvSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// envCommentReach bounds the search for the other end of a comment.
const envCommentReach = 1 << 10

// envSkipBack moves i back over whitespace and block comments.
func envSkipBack(src string, i int) int {
	for {
		for i > 0 && isEnvSpace(src[i-1]) {
			i--
		}
		if i < 2 || src[i-2:i] != "*/" {
			return i
		}
		from := max(0, i-envCommentReach)
		j := strings.LastIndex(src[from:i-2], "/*")
		if j < 0 {
			return i
		}
		i = from + j
	}
}

// envSkipForward moves i forward over whitespace and comments.
func envSkipForward(src string, i int) int {
	for {
		for i < len(src) && isEnvSpace(src[i]) {
			i++
		}
		if i+1 >= len(src) || src[i] != '/' || src[i+1] != '*' && src[i+1] != '/' {
			return i
		}
		closing := "*/"
		if src[i+1] == '/' {
			closing = "\n"
		}
		j := strings.Index(src[i+2:min(len(src), i+envCommentReach)], closing)
		if j < 0 {
			return i
		}
		i += 2 + j + len(closing)
	}
}

// envIdentBefore returns the start of the identifier that ends at end.
func envIdentBefore(src string, end int) int {
	start := end
	for start > 0 && isEnvIdentByte(src[start-1]) {
		start--
	}
	return start
}

func envIdentAfter(src string, start int) int {
	end := start
	for end < len(src) && isEnvIdentByte(src[end]) {
		end++
	}
	return end
}

// isEnvProcess reports whether ident names a process object: process,
// process2, node_process, PROCESS and the like.
func isEnvProcess(ident string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimRight(ident, "0123456789")), "process")
}

// envObjectBefore returns the object before a member access that starts at
// at: the identifier chain such as globalThis.process, and its start.
func envObjectBefore(src string, at int) (int, string) {
	end := envSkipBack(src, at)
	start := envIdentBefore(src, end)
	if start == end || isEnvDigit(src[start]) {
		return at, ""
	}
	text := src[start:end]
	for {
		dot := envSkipBack(src, start)
		if dot == 0 || src[dot-1] != '.' {
			return start, text
		}
		end := envSkipBack(src, dot-1)
		begin := envIdentBefore(src, end)
		if begin == end || isEnvDigit(src[begin]) {
			return start, text
		}
		start, text = begin, src[begin:end]+"."+text
	}
}

// findEnvReceivers finds each receiver by its "nv" and checks its bounds in
// code, which is much faster than a regular expression over the bundle.
func findEnvReceivers(src string) []envReceiver {
	var found []envReceiver
	for i := 0; ; {
		j := strings.Index(src[i:], "nv")
		if j < 0 {
			return found
		}
		at := i + j
		i = at + 2
		if at == 0 {
			continue
		}
		end := at + 2
		for end < len(src) && isEnvDigit(src[end]) {
			end++
		}
		if end < len(src) && isEnvIdentByte(src[end]) {
			continue
		}
		start := at - 1
		switch src[start] {
		case 'e':
			if start > 0 && isEnvIdentByte(src[start-1]) {
				continue
			}
			if receiver, ok := envMemberReceiver(src, start, end); ok {
				if receiver.text != "" {
					found = append(found, receiver)
				}
				continue
			}
			if start > 0 && (src[start-1] == '"' || src[start-1] == '\'') {
				if receiver, ok := envQuotedReceiver(src, start, end); ok {
					found = append(found, receiver)
				}
				continue
			}
			if escape := envDestructuredFrom(src, start, end); escape != "" {
				found = append(found, envReceiver{escape: escape})
				continue
			}
		case 'E':
			for start > 0 && isEnvIdentByte(src[start-1]) {
				start--
			}
			first := src[start]
			if start == at-1 || !(first == '_' || first == '$' || first >= 'a' && first <= 'z') || start > 0 && src[start-1] == '.' {
				continue
			}
		default:
			continue
		}
		found = append(found, envReceiver{start: start, end: end, text: envTrailingDigits.ReplaceAllString(src[start:end], "$1")})
	}
}

// envMemberReceiver reads obj.env or obj?.env, where env spans start to end.
// It reports false when env is not a member, and an empty text when it is a
// member that is not a receiver, such as obj.env2.
func envMemberReceiver(src string, start, end int) (envReceiver, bool) {
	dot := envSkipBack(src, start)
	if dot == 0 || src[dot-1] != '.' {
		return envReceiver{}, false
	}
	dot--
	access := "."
	if dot > 0 && src[dot-1] == '?' {
		dot, access = dot-1, "?."
	}
	begin, object := envObjectBefore(src, dot)
	if object == "" || end != start+3 {
		return envReceiver{}, true
	}
	direct := isEnvProcess(object[strings.LastIndexByte(object, '.')+1:])
	if !direct && strings.ContainsAny(src[begin:start], " \t\r\n/") {
		// Prose such as "in your .env file" is not a receiver.
		return envReceiver{}, true
	}
	text := envTrailingDigits.ReplaceAllString(object, "$1") + access + "env"
	return envReceiver{start: begin, end: end, direct: direct, text: text}, true
}

// envQuotedReceiver reads process["env"] and process?.["env"].
func envQuotedReceiver(src string, start, end int) (envReceiver, bool) {
	quote := src[start-1]
	if end != start+3 || end >= len(src) || src[end] != quote {
		return envReceiver{}, false
	}
	closing := envSkipForward(src, end+1)
	open := envSkipBack(src, start-1)
	if closing >= len(src) || src[closing] != ']' || open == 0 || src[open-1] != '[' {
		return envReceiver{}, false
	}
	open--
	if open >= 2 && src[open-2:open] == "?." {
		open -= 2
	}
	begin, object := envObjectBefore(src, open)
	if object == "" || !isEnvProcess(object[strings.LastIndexByte(object, '.')+1:]) {
		return envReceiver{}, false
	}
	text := envTrailingDigits.ReplaceAllString(object, "$1") + `["env"]`
	return envReceiver{start: begin, end: closing + 1, direct: true, text: text}, true
}

// envDestructuredFrom returns a dynamic entry for env taken out of process,
// as in const { env: env2 } = process, and "" for any other env.
func envDestructuredFrom(src string, start, end int) string {
	if open := envSkipBack(src, start); open == 0 || src[open-1] != '{' && src[open-1] != ',' {
		return ""
	}
	m := envOutOfProcessRE.FindStringSubmatch(src[end:min(len(src), end+300)])
	if m == nil || !isEnvProcess(m[1]) {
		return ""
	}
	return "{env} = " + envTrailingDigits.ReplaceAllString(m[1], "$1")
}

// envWindows returns a window of src around each needle: from the start of
// the identifier that holds it, one byte earlier, to after bytes past it.
func envWindows(src, needle string, after int) []string {
	var windows []string
	for i := 0; ; {
		j := strings.Index(src[i:], needle)
		if j < 0 {
			return windows
		}
		at := i + j
		i = at + len(needle)
		windows = append(windows, src[max(0, envIdentBefore(src, at)-1):min(len(src), at+after)])
	}
}

// envToken returns the last token of text, or its first when first is set:
// an identifier without trailing digits, a spread, or one other byte.
func envToken(text string, first bool) string {
	start, end := envIdentBefore(text, len(text)), len(text)
	if first {
		start, end = 0, envIdentAfter(text, 0)
	}
	switch {
	case start < end:
		return envTrailingDigits.ReplaceAllString(text[start:end], "$1")
	case first:
		return text[:min(1, len(text))]
	case strings.HasSuffix(text, "..."):
		return "..."
	}
	return text[max(0, len(text)-1):]
}

// envKeyLimit bounds a bracket key, so that a key that runs on is dynamic.
const envKeyLimit = 121

// envLookup is a bracket key that resolves through the strings assigned to
// a constant or a property, once every key has been read.
type envLookup struct{ constant, property, key string }

// envEnumerators read every name of the object they are given.
var envEnumerators = []string{"Object.keys(", "Object.entries(", "Object.values(", "Object.getOwnPropertyNames(", "Object.getOwnPropertyDescriptors("}

// ParseBundleEnv returns the inventory entries of JavaScript source src.
func ParseBundleEnv(src string) []EnvInventoryEntry {
	entries, _ := parseBundleEnv(src)
	return entries
}

// parseBundleEnv also returns the number of bytes it read, which grows with
// the source and the number of reads but not with their product.
func parseBundleEnv(src string) ([]EnvInventoryEntry, int) {
	names := map[string]bool{}
	families := map[string]bool{}
	dynamic := map[string]bool{}
	add := func(name string, direct bool) bool {
		if direct || envShapeRE.MatchString(name) {
			names[name] = true
			return true
		}
		return false
	}
	var lookups []envLookup
	work := len(src)
	for _, receiver := range findEnvReceivers(src) {
		if receiver.escape != "" {
			dynamic[receiver.escape] = true
			continue
		}
		start, end, direct, text := receiver.start, receiver.end, receiver.direct, receiver.text
		beforeEnd := envSkipBack(src, start)
		before := src[max(0, beforeEnd-420):beforeEnd]
		next := envSkipForward(src, end)
		rest := src[next:min(len(src), next+envKeyLimit+80)]
		work += len(before) + len(rest)
		handled := false
		if strings.HasSuffix(before, "in") {
			if m := envInRE.FindStringSubmatch(before); m != nil {
				handled = add(firstGroup(m), direct) || handled
			} else if m := envSomeInRE.FindStringSubmatch(before); m != nil && m[2] == m[3] {
				// ["A", "B"].some((name) => name in env)
				for _, name := range envListNameRE.FindAllStringSubmatch(m[1], -1) {
					handled = add(firstGroup(name), direct) || handled
				}
			} else if envInWordRE.MatchString(before) {
				// for (const key in env), or a computed key in env.
				dynamic["in "+text] = true
				handled = true
			}
		}
		for _, enumerate := range envEnumerators {
			if strings.HasSuffix(before, enumerate) {
				dynamic[enumerate+text+")"] = true
				handled = true
			}
		}
		if strings.HasSuffix(before, "(") && envHasOwnRE.MatchString(before) {
			if m := envHasOwnKeyRE.FindStringSubmatch(rest); m != nil {
				handled = add(firstGroup(m), direct) || handled
			}
		}
		member := strings.TrimPrefix(rest, "?.")
		if member != rest && !strings.HasPrefix(envSkipForwardText(member), "[") {
			member = "." + member
		}
		if after, ok := strings.CutPrefix(member, "."); ok {
			after = envSkipForwardText(after)
			if stop := envIdentAfter(after, 0); stop > 0 && !isEnvDigit(after[0]) {
				add(after[:stop], direct)
				continue
			}
		}
		if after := envSkipForwardText(member); strings.HasPrefix(after, "[") {
			closing := strings.IndexAny(after, "]\n")
			if closing < 0 || after[closing] != ']' || closing > envKeyLimit {
				if direct {
					dynamic[text+"[...]"] = true
				}
				continue
			}
			if lookup, ok := parseEnvKey(strings.TrimSpace(after[1:closing]), direct, add, families, dynamic); ok {
				lookups = append(lookups, lookup)
			}
			continue
		}
		// const { A, B: b } = process.env
		if body, ok := strings.CutSuffix(before, "="); ok {
			body = strings.TrimRight(body, " \t\r\n")
			if body, ok = strings.CutSuffix(body, "}"); ok {
				if open := strings.LastIndexAny(body, "{}"); open >= 0 && body[open] == '{' {
					handled = true
					for _, part := range strings.Split(body[open+1:], ",") {
						key, _, _ := strings.Cut(part, ":")
						key, _, _ = strings.Cut(key, "=")
						if key = strings.TrimSpace(key); envNameRE.MatchString(key) {
							add(key, direct)
						} else if direct && key != "" {
							dynamic["{...} = "+text] = true
						}
					}
				}
			}
		}
		// typeof process.env reads no variable.
		if prev := envToken(before, false); direct && !handled && prev != "typeof" {
			dynamic[strings.TrimSpace(prev+" "+text+" "+envToken(rest, true))] = true
		}
	}
	if len(lookups) > 0 {
		index, read := indexEnvAssignments(src, lookups)
		work += read
		for _, lookup := range lookups {
			added := false
			for _, value := range slices.Concat(index[lookup.constant], index["."+lookup.property]) {
				added = add(value, false) || added
			}
			if !added {
				dynamic[lookup.key] = true
			}
		}
	}
	for _, window := range envWindows(src, "nv", 300) {
		work += len(window)
		for _, m := range envHelperConcatRE.FindAllStringSubmatch(window, -1) {
			families[firstGroup(m)+"*"] = true
		}
		for _, m := range envHelperRE.FindAllStringSubmatch(window, -1) {
			if m[3] != "" {
				if envPlaceholder.MatchString(m[3]) {
					families[envPlaceholder.ReplaceAllString(m[3], "*")] = true
				}
				continue
			}
			if name := firstGroup(m); envShapeRE.MatchString(name) {
				names[name] = true
			}
		}
	}
	for _, window := range envWindows(src, "Section", 200) {
		work += len(window)
		for _, m := range envPromptSectionRE.FindAllStringSubmatch(window, -1) {
			names["GEMINI_PROMPT_"+strings.ToUpper(m[1])] = true
		}
	}
	work += 2 * len(src)
	var entries []EnvInventoryEntry
	for kind, set := range map[string]map[string]bool{"name": names, "family": families, "dynamic": dynamic} {
		for key := range set {
			entries = append(entries, EnvInventoryEntry{Kind: kind, Key: key, Class: envClassUnclassified})
		}
	}
	slices.SortFunc(entries, compareEnvEntries)
	return entries, work
}

func envSkipForwardText(text string) string { return text[envSkipForward(text, 0):] }

// parseEnvKey adds the entry of a bracket key, or returns the lookup that
// resolves it through an assigned string.
func parseEnvKey(key string, direct bool, add func(string, bool) bool, families, dynamic map[string]bool) (envLookup, bool) {
	if m := envQuotedRE.FindStringSubmatch(key); m != nil {
		add(firstGroup(m), direct)
		return envLookup{}, false
	}
	if m := envConcatRE.FindStringSubmatch(key); m != nil {
		families[firstGroup(m)+"*"] = true
		return envLookup{}, false
	}
	if m := envTemplateRE.FindStringSubmatch(key); m != nil && envPlaceholder.MatchString(m[1]) {
		families[envPlaceholder.ReplaceAllString(m[1], "*")] = true
		return envLookup{}, false
	}
	// A constant-named key resolves through its assignments, a member key
	// through the properties of that name. Any other key is dynamic.
	lookup := envLookup{key: envTrailingDigits.ReplaceAllString(strings.ReplaceAll(key, "\t", " "), "$1")}
	if envShapeRE.MatchString(key) && strings.ToUpper(key) == key {
		lookup.constant = key
	}
	if m := envMemberRE.FindStringSubmatch(key); m != nil {
		lookup.property = m[1]
	}
	if lookup.constant == "" && lookup.property == "" {
		dynamic[lookup.key] = true
		return envLookup{}, false
	}
	return lookup, true
}

// indexEnvAssignments reads src once for the strings assigned to the names
// that lookups want: NAME = "VALUE" under NAME, and name = "VALUE" or
// name: "VALUE", also as a member, under ".name". It returns the index and
// the number of bytes it read.
func indexEnvAssignments(src string, lookups []envLookup) (map[string][]string, int) {
	want := map[string]bool{}
	for _, lookup := range lookups {
		if lookup.constant != "" {
			want[lookup.constant] = true
		}
		if lookup.property != "" {
			want["."+lookup.property] = true
		}
	}
	index := map[string][]string{}
	for i := 0; ; {
		j := strings.IndexAny(src[i:], `"'`)
		if j < 0 {
			return index, len(src)
		}
		open := i + j
		i = open + 1
		stop := i
		for stop < len(src) && isEnvIdentByte(src[stop]) && src[stop] != '$' {
			stop++
		}
		if stop == i || stop == len(src) || src[stop] != src[open] || isEnvDigit(src[i]) {
			continue
		}
		op := open
		for op > 0 && isEnvSpace(src[op-1]) {
			op--
		}
		if op == 0 || src[op-1] != '=' && src[op-1] != ':' {
			continue
		}
		nameEnd := op - 1
		for nameEnd > 0 && isEnvSpace(src[nameEnd-1]) {
			nameEnd--
		}
		nameStart := envIdentBefore(src, nameEnd)
		if nameStart == nameEnd || isEnvDigit(src[nameStart]) {
			continue
		}
		name, value := src[nameStart:nameEnd], src[i:stop]
		if want["."+name] {
			index["."+name] = append(index["."+name], value)
		}
		if want[name] && src[op-1] == '=' && (nameStart == 0 || src[nameStart-1] != '.') {
			index[name] = append(index[name], value)
		}
		i = stop + 1
	}
}

func compareEnvEntries(a, b EnvInventoryEntry) int {
	order := map[string]int{"name": 0, "family": 1, "dynamic": 2}
	if order[a.Kind] != order[b.Kind] {
		return order[a.Kind] - order[b.Kind]
	}
	return strings.Compare(a.Key, b.Key)
}

// envBundleFiles bounds the number of files that a bundle may hold.
const envBundleFiles = 4096

// ReadBundleEnv reads every .js, .mjs and .cjs file under dir, without
// following a symlink, and returns its inventory entries. It fails past
// envBundleFiles files or envBundleLimit bytes in all.
func ReadBundleEnv(dir string) ([]EnvInventoryEntry, error) {
	return readBundleEnv(dir, envBundleLimit, envBundleFiles)
}

func readBundleEnv(dir string, byteLimit int64, fileLimit int) ([]EnvInventoryEntry, error) {
	var src strings.Builder
	files := 0
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !slices.Contains([]string{".js", ".mjs", ".cjs"}, filepath.Ext(path)) {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%s: not a regular file", path)
		}
		if files++; files > fileLimit {
			return fmt.Errorf("%s holds more than %d JavaScript files", dir, fileLimit)
		}
		data, err := rootio.ReadFileNoFollow(path, "bundle", max(0, byteLimit-int64(src.Len())))
		if err != nil {
			return err
		}
		src.Write(data)
		src.WriteByte('\n')
		return nil
	})
	if err != nil {
		return nil, err
	}
	if src.Len() == 0 {
		return nil, fmt.Errorf("%s holds no JavaScript", dir)
	}
	return ParseBundleEnv(src.String()), nil
}

// ParseEnvInventory parses fixture data read from path.
func ParseEnvInventory(path string, data []byte) (EnvInventory, error) {
	inv := EnvInventory{Reasons: map[string]string{}}
	seen := map[string]bool{}
	for i, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if m := envFixtureStampRE.FindStringSubmatch(line); m != nil {
			if inv.Version != "" {
				return inv, fmt.Errorf("%s:%d: a second stamp", path, i+1)
			}
			inv.Version = m[1]
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		switch {
		case len(fields) == 3 && fields[0] == "reason" && envReasonIDRE.MatchString(fields[1]) && fields[2] != "":
			if _, ok := inv.Reasons[fields[1]]; ok || fields[1] == envClassPinned || fields[1] == envClassSet || fields[1] == envClassUnclassified {
				return inv, fmt.Errorf("%s:%d: reason %s is defined twice or reserved", path, i+1, fields[1])
			}
			inv.Reasons[fields[1]] = fields[2]
		case len(fields) == 3 && (fields[0] == "name" || fields[0] == "family" || fields[0] == "dynamic") && fields[1] != "" && fields[2] != "":
			if seen[fields[0]+"\t"+fields[1]] {
				return inv, fmt.Errorf("%s:%d: %s %s is listed twice", path, i+1, fields[0], fields[1])
			}
			seen[fields[0]+"\t"+fields[1]] = true
			inv.Entries = append(inv.Entries, EnvInventoryEntry{Kind: fields[0], Key: fields[1], Class: fields[2]})
		default:
			return inv, fmt.Errorf("%s:%d: invalid line %q", path, i+1, line)
		}
	}
	if inv.Version == "" {
		return inv, fmt.Errorf("%s: want one \"# gemini-version: X.Y.Z\" stamp", path)
	}
	if len(inv.Entries) == 0 {
		return inv, fmt.Errorf("%s: no entries", path)
	}
	return inv, nil
}

// ReadEnvInventory reads the fixture under root without following a symlink.
func ReadEnvInventory(root string) (EnvInventory, error) {
	path := EnvFixturePath(root)
	data, err := rootio.ReadFileNoFollow(path, "env fixture", envInventoryLimit)
	if err != nil {
		return EnvInventory{}, err
	}
	return ParseEnvInventory(path, data)
}

// RenderEnvInventory renders inv as fixture text.
func RenderEnvInventory(inv EnvInventory) []byte {
	var b strings.Builder
	b.WriteString("# Environment variables that the PINNED Gemini CLI bundle reads. The stamp must equal the pin.\n")
	fmt.Fprintf(&b, "# gemini-version: %s\n", inv.Version)
	b.WriteString("# Regenerate: workcell-citools env-inventory write. A new line is \"unclassified\" until classified.\n")
	b.WriteString("# Lines are tab-separated. KIND is name, family (\"*\" marks a computed part) or dynamic (a\n")
	b.WriteString("# computed key). CLASS is pinned (the provider wrapper pins it, so a .env file cannot set\n")
	b.WriteString("# it), set (Workcell sets it at the exec) or the id of a reason that passes it.\n")
	ids := make([]string, 0, len(inv.Reasons))
	for id := range inv.Reasons {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		fmt.Fprintf(&b, "reason\t%s\t%s\n", id, inv.Reasons[id])
	}
	entries := slices.Clone(inv.Entries)
	slices.SortFunc(entries, compareEnvEntries)
	for _, entry := range entries {
		fmt.Fprintf(&b, "%s\t%s\t%s\n", entry.Kind, entry.Key, entry.Class)
	}
	return []byte(b.String())
}

func geminiPin(root string) (string, error) {
	manifests, err := inventoriedManifests(root)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(manifests, func(m adapters.Manifest) bool { return m.ID == "gemini" })
	if i < 0 {
		return "", errors.New("no gemini adapter manifest")
	}
	return adapterPin(root, manifests[i])
}

// RenderEnvInventoryFromBundle renders the fixture for the bundle in dir. It
// keeps the reasons and the class of each entry that the current fixture
// already lists, and stamps the Gemini pin.
func RenderEnvInventoryFromBundle(root, dir string) ([]byte, error) {
	entries, err := ReadBundleEnv(dir)
	if err != nil {
		return nil, err
	}
	pin, err := geminiPin(root)
	if err != nil {
		return nil, err
	}
	inv := EnvInventory{Version: pin, Reasons: map[string]string{}}
	current, err := ReadEnvInventory(root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	classes := map[string]string{}
	for _, entry := range current.Entries {
		classes[entry.Kind+"\t"+entry.Key] = entry.Class
	}
	for _, entry := range entries {
		if class, ok := classes[entry.Kind+"\t"+entry.Key]; ok {
			entry.Class = class
		}
		inv.Entries = append(inv.Entries, entry)
	}
	for id, text := range current.Reasons {
		if slices.ContainsFunc(inv.Entries, func(e EnvInventoryEntry) bool { return e.Class == id }) {
			inv.Reasons[id] = text
		}
	}
	return RenderEnvInventory(inv), nil
}

// CompareEnvInventory fails when the fixture lists other entries than the
// bundle in dir, or its stamp differs from the Gemini pin.
func CompareEnvInventory(root, dir string) error {
	want, err := RenderEnvInventoryFromBundle(root, dir)
	if err != nil {
		return err
	}
	path := EnvFixturePath(root)
	got, err := rootio.ReadFileNoFollow(path, "env fixture", envInventoryLimit)
	if err != nil {
		return err
	}
	if string(got) != string(want) {
		return fmt.Errorf("%s differs from the bundle inventory:\n%s", path, want)
	}
	return nil
}

// WriteEnvInventory renders the fixture for the bundle in dir and replaces it
// through a no-follow parent, so a symlinked directory cannot redirect it.
func WriteEnvInventory(root, dir string) error {
	fixture, err := RenderEnvInventoryFromBundle(root, dir)
	if err != nil {
		return err
	}
	return writeEnvFixture(root, fixture)
}

// RestampEnvInventory sets the fixture stamp to the Gemini pin and leaves its
// entries unchanged. Container smoke then proves the entries.
func RestampEnvInventory(root string) error {
	inv, err := ReadEnvInventory(root)
	if err != nil {
		return err
	}
	pin, err := geminiPin(root)
	if err != nil {
		return err
	}
	if inv.Version == pin {
		return nil
	}
	inv.Version = pin
	return writeEnvFixture(root, RenderEnvInventory(inv))
}

func writeEnvFixture(root string, fixture []byte) error {
	dir := filepath.Dir(EnvFixturePath(root))
	grandparent, _, err := rootio.OpenParentDirectoryNoFollow(dir)
	if err != nil {
		return err
	}
	defer grandparent.Close()
	if err := rootio.MkdirAllSyncedAt(grandparent, filepath.Base(dir), 0o755); err != nil {
		return err
	}
	parent, path, err := rootio.OpenParentDirectoryNoFollow(EnvFixturePath(root))
	if err != nil {
		return err
	}
	defer parent.Close()
	return rootio.WriteFileAtomicAtNoFollow(parent, filepath.Base(path), fixture, 0o600, ".env-fixture-")
}
