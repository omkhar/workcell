// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/omkhar/workcell/internal/rootio"
)

// The env inventory lists each environment variable that the pinned Gemini
// bundle reads. Gemini loads a .env file that the agent can write, so each
// variable must be pinned by the provider wrapper, set by Workcell, or passed
// with a reason. The inventory is extracted from the bundle in the runtime
// image, and a new variable enters the fixture as "unclassified".

// EnvInventoryEntry is one fixture line. Kind is "name" for a variable,
// "family" for a computed name with "*" for each computed part, or "dynamic"
// for a use that names no variable. Count is the number of uses that share a
// dynamic key, so that a new one changes the entry.
type EnvInventoryEntry struct {
	Kind, Key, Class string
	Count            int
}

const (
	envClassUnclassified = "unclassified"
	envBundleLimit       = 256 << 20
)

var (
	envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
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
	envSomeInRE       = regexp.MustCompile(`[^\w$\]).\s]\s*\[((?:\s*(?:"[A-Za-z_][A-Za-z0-9_]*"|'[A-Za-z_][A-Za-z0-9_]*')\s*,?)+)\]\.some\(\s*\(?\s*([\w$]+)\s*\)?\s*=>\s*([\w$]+)\s+in$`)
	envListNameRE     = regexp.MustCompile(`"([A-Za-z_][A-Za-z0-9_]*)"|'([A-Za-z_][A-Za-z0-9_]*)'`)
	envInWordRE       = regexp.MustCompile(`(?:^|[^\w$])in$`)
	// Gemini reads GEMINI_PROMPT_<SECTION> for each section named here.
	envPromptSectionRE = regexp.MustCompile(`(?:withSection|isSectionEnabled)\(\s*"([A-Za-z]+)"`)
	envInRE            = regexp.MustCompile(`(?:[(,;{\[?:&|^]|[^<>]=|=>|\breturn)\s*(?:"([^"\\\n]+)"|'([^'\\\n]+)')\s*in$`)
	envHasOwnRE        = regexp.MustCompile(`(?:hasOwn(?:Property\.call)?|Reflect\.(?:get|has))\($`)
	envHasOwnKeyRE     = regexp.MustCompile(`^\s*,\s*(?:"([^"\\\n]+)"|'([^'\\\n]+)')\s*\)`)
	envTrailingDigits  = regexp.MustCompile(`\b([A-Za-z_$]+)[0-9]+\b`)
	// The source of a destructuring pattern, after its closing brace.
	envOutOfRE  = regexp.MustCompile(`^(?:=\s*([\w$][\w$.]*|[^\s=>])|from\s*["']([^"']+)["'])`)
	envEscapeRE = regexp.MustCompile(`\\u(?:[0-9A-Fa-f]{4}|\{0*[0-9A-Fa-f]{1,6}\})`)
	// envFileSeparator ends each bundle file, so no look-back or look-ahead
	// window reaches the next.
	envFileSeparator = "\n" + strings.Repeat(";", 2*envCommentReach) + "\n"
)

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
// it must name a variable or be a dynamic entry. A positional receiver is an
// env property of any object, and a use of it that names nothing is a dynamic
// entry too. escape, when set, is the dynamic entry of an env destructured or
// imported out of an object or module.
type envReceiver struct {
	start, end         int
	direct, positional bool
	text, escape       string
}

func isEnvDigit(c byte) bool { return c >= '0' && c <= '9' }

func isEnvSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// envCommentReach bounds the search for the other end of a comment.
const envCommentReach = 1 << 10

// envSkipBack moves i back over whitespace and comments. A // outside quotes
// on the line before a skipped line break starts a comment.
func envSkipBack(src string, i int) int {
	for {
		end := i
		for i > 0 && isEnvSpace(src[i-1]) {
			i--
		}
		if strings.IndexByte(src[i:end], '\n') >= 0 {
			from := max(0, i-envCommentReach)
			line := from + strings.LastIndexByte(src[from:i], '\n') + 1
			if c := strings.Index(src[line:i], "//"); c >= 0 && (line > from || from == 0) && envQuotesClosed(src[line:line+c]) {
				i = line + c
				continue
			}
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

func envQuotesClosed(s string) bool {
	return strings.Count(s, `"`)%2+strings.Count(s, "'")%2+strings.Count(s, "`")%2 == 0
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
// process2, process_1, node_process, PROCESS and the like.
func isEnvProcess(ident string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimRight(ident, "0123456789_")), "process")
}

// envObjectBefore returns the object before a member access that starts at
// at: the identifier chain such as globalThis.process, and its start.
func envObjectBefore(src string, at int) (int, string) {
	end := envSkipBack(src, at)
	start := end
	for start > 0 && (isEnvIdentByte(src[start-1]) || start > 1 && src[start-1] == '.' && isEnvIdentByte(src[start-2])) {
		start--
	}
	if start == end || !isEnvIdentByte(src[start]) || isEnvDigit(src[start]) {
		return at, ""
	}
	return start, src[start:end]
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
			if start > 0 && strings.IndexByte("\"'`", src[start-1]) >= 0 {
				if receiver, ok := envQuotedReceiver(src, start, end); ok {
					found = append(found, receiver)
				} else if escape := envQuotedEscape(src, start, end); escape != "" {
					found = append(found, envReceiver{escape: escape})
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
	if end != start+3 {
		return envReceiver{}, true
	}
	receiver, _ := envObjectReceiver(src, dot, start, end, access+"env")
	return receiver, true
}

// envQuotedReceiver reads obj["env"], obj?.['env'] and obj[`env`].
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
	access := `["env"]`
	if open >= 2 && src[open-2:open] == "?." {
		open, access = open-2, `?.["env"]`
	}
	return envObjectReceiver(src, open, open, closing+1, access)
}

// envObjectReceiver is the env access that starts at at: on an identifier
// chain such as globalThis.process, or on the ) or ] that ends an object.
func envObjectReceiver(src string, at, envStart, end int, access string) (envReceiver, bool) {
	begin, object := envObjectBefore(src, at)
	if object == "" {
		if begin = envSkipBack(src, at); begin == 0 || src[begin-1] != ')' && src[begin-1] != ']' {
			return envReceiver{}, false
		}
		begin, object = begin-1, src[begin-1:begin]
	}
	direct := isEnvProcess(object[strings.LastIndexByte(object, '.')+1:])
	if !direct && isEnvIdentByte(object[0]) && strings.ContainsAny(src[begin:envStart], " \t\r\n/") {
		// Prose such as "in your .env file" is not a receiver.
		return envReceiver{}, false
	}
	text := envTrailingDigits.ReplaceAllString(object, "$1") + access
	return envReceiver{start: begin, end: end, direct: direct, positional: true, text: text}, true
}

// envQuotedEscape returns a dynamic entry for a quoted env key in a pattern,
// such as {"env": e} = process or {["env"]: e} = process, or after a process
// argument, as in Reflect.get(process, "env").
func envQuotedEscape(src string, start, end int) string {
	if end != start+3 || end >= len(src) || src[end] != src[start-1] {
		return ""
	}
	open, close := start-1, end+1
	if b, k := envSkipBack(src, open), envSkipForward(src, close); b > 0 && src[b-1] == '[' && k < len(src) && src[k] == ']' {
		open, close = b-1, k+1
	}
	if b := envSkipBack(src, open); b > 0 && src[b-1] == ',' {
		if _, object := envObjectBefore(src, b-1); isEnvProcess(object[strings.LastIndexByte(object, '.')+1:]) {
			return envTrailingDigits.ReplaceAllString(object, "$1") + `, "env"`
		}
	}
	return envDestructuredFrom(src, open, close)
}

// envDestructuredFrom returns a dynamic entry for an env key, from start to
// end, in a destructuring pattern: {env} = process, {env: e = {}} = x,
// {process: {env}} = globalThis, import {env as e} from "process", or a
// parameter or loop pattern. It returns "" when the braces close on anything
// else, such as an object literal.
func envDestructuredFrom(src string, start, end int) string {
	if open := envSkipBack(src, start); open == 0 || src[open-1] != '{' && src[open-1] != ',' {
		return ""
	}
	depth := 0
	for i := end; i < min(len(src), end+300); i++ {
		switch src[i] {
		case '{', '[', '(':
			depth++
		case ']', ')':
			depth--
		case '}':
			if depth--; depth >= 0 {
				continue
			}
			rest := envSkipForwardText(src[i+1 : min(len(src), i+200)])
			if rest != "" && (rest[0] == '}' || rest[0] == ',') {
				continue
			}
			if m := envOutOfRE.FindStringSubmatch(rest); m != nil && m[2] != "" {
				return "import {env} from " + m[2]
			} else if m != nil {
				return "{env} = " + envTrailingDigits.ReplaceAllString(m[1], "$1")
			}
			if after := envSkipForwardText(strings.TrimPrefix(rest, ")")); after != rest && (strings.HasPrefix(after, "=>") || strings.HasPrefix(after, "{")) || envToken(rest, true) == "of" {
				return "{env} parameter"
			}
			return ""
		}
	}
	return ""
}

// envAliasReach bounds how far after p = process a computed key p[k] counts.
const envAliasReach = 4 << 10

// envProcessKeys counts each computed key on a process object, such as
// process["e" + "nv"], require("process")[k] or globalThis["process"][k],
// which shows no env token, and on an alias p of p = process within
// envAliasReach. A literal key is left to the receivers. It returns the bytes
// it read for aliases.
func envProcessKeys(src, needle string, dynamic map[string]int) (read int) {
	for i := 0; ; {
		j := strings.Index(src[i:], needle)
		if j < 0 {
			return read
		}
		at := i + j
		i = at + len(needle)
		start, end := envIdentBefore(src, at), envIdentAfter(src, at)
		k := envSkipForward(src, end)
		if lead := strings.TrimSuffix(src[max(0, start-6):start], "node:"); lead != "" && end < len(src) && lead[len(lead)-1] == src[end] && strings.IndexByte(`"'`, src[end]) >= 0 {
			k = envSkipForward(src, end+1)
		}
		if k < len(src) && (src[k] == ')' || src[k] == ']') {
			if close := envSkipForward(src, k+1); close < len(src) && src[close] == '[' {
				k = close
			}
		}
		if b := envSkipBack(src, start); b > 1 && src[b-1] == '=' && !strings.ContainsRune("=!<>", rune(src[b-2])) && isEnvProcess(src[start:end]) && (k >= len(src) || strings.ContainsRune(";,)}", rune(src[k])) || strings.HasPrefix(src[k:], "||") || strings.HasPrefix(src[k:], "??")) {
			n := envSkipBack(src, b-1)
			if name := src[envIdentBefore(src, n):n]; name != "" && !isEnvProcess(name) {
				window := src[k:min(len(src), k+envAliasReach)]
				read += len(window)
				for at := strings.Index(window, name); at >= 0; at = strings.Index(window, name) {
					stop := at + len(name)
					if k := envSkipForward(window, stop); (at == 0 || !isEnvIdentByte(window[at-1])) && envComputedKey(window, k) {
						dynamic[envTrailingDigits.ReplaceAllString(name, "$1")+"[...]"]++
					}
					window = window[stop:]
				}
			}
		}
		if strings.HasPrefix(src[k:], "?.") {
			k = envSkipForward(src, k+2)
		}
		if isEnvProcess(src[start:end]) && envComputedKey(src, k) {
			dynamic[envTrailingDigits.ReplaceAllString(src[start:end], "$1")+"[...]"]++
		}
	}
}

// envComputedKey reports whether src holds, at k, a bracket key that is not
// a quoted or plain template literal.
func envComputedKey(src string, k int) bool {
	if k >= len(src) || src[k] != '[' {
		return false
	}
	closing := strings.IndexAny(src[k:min(len(src), k+envKeyLimit+2)], "]\n")
	if closing <= 0 || src[k+closing] != ']' {
		return true
	}
	key := strings.TrimSpace(src[k+1 : k+closing])
	return !envQuotedRE.MatchString(key) && !(envTemplateRE.MatchString(key) && !strings.Contains(key, "${"))
}

// decodeEnvEscapes decodes each \uXXXX or \u{X} escape that spells an ASCII
// identifier byte, so that process.\u0065nv reads as process.env.
func decodeEnvEscapes(src string) string {
	return envEscapeRE.ReplaceAllStringFunc(src, func(escape string) string {
		r, err := strconv.ParseUint(strings.Trim(escape[2:], "{}"), 16, 32)
		if err != nil || r >= 128 || !isEnvIdentByte(byte(r)) {
			return escape
		}
		return string(rune(r))
	})
}

// envWindows returns a window of src around each needle: from the start of
// the identifier that holds it, one byte earlier, to after bytes past it.
// Windows that overlap merge, so no match is read twice.
func envWindows(src, needle string, after int) []string {
	var windows []string
	from, to := 0, -1
	for i := 0; ; {
		j := strings.Index(src[i:], needle)
		if j < 0 {
			break
		}
		at := i + j
		i = at + len(needle)
		if start := max(0, envIdentBefore(src, at)-1); start > to {
			if to >= 0 {
				windows = append(windows, src[from:to])
			}
			from = start
		}
		to = min(len(src), at+after)
	}
	if to >= 0 {
		windows = append(windows, src[from:to])
	}
	return windows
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

// envProtoNames are the members that every object inherits.
const envProtoNames = " constructor hasOwnProperty isPrototypeOf propertyIsEnumerable toLocaleString toString valueOf __proto__ __defineGetter__ __defineSetter__ __lookupGetter__ __lookupSetter__ "

// envKeyLimit bounds a bracket key, so that a key that runs on is dynamic.
const envKeyLimit = 121

// envLookup is a bracket key that resolves through the strings assigned to
// a constant or a property, once every key has been read. On a process
// object, a property resolves only on an object assigned a const literal.
type envLookup struct{ constant, property, object, key string }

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
	dynamic := map[string]int{}
	add := func(name string, direct bool) bool {
		if direct || envShapeRE.MatchString(name) {
			names[name] = true
			return true
		}
		return false
	}
	var lookups []envLookup
	work := 4 * len(src)
	if strings.Contains(src, `\u`) {
		src = decodeEnvEscapes(src)
	}
	work += envProcessKeys(src, "ocess", dynamic) + envProcessKeys(src, "OCESS", dynamic)
	for _, receiver := range findEnvReceivers(src) {
		if receiver.escape != "" {
			dynamic[receiver.escape]++
			continue
		}
		start, end, direct, text := receiver.start, receiver.end, receiver.direct, receiver.text
		beforeEnd := envSkipBack(src, start)
		before := src[max(0, beforeEnd-420):beforeEnd]
		if beforeEnd <= 420 {
			before = ";" + before
		}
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
				dynamic["in "+text]++
				handled = true
			}
		}
		for _, enumerate := range envEnumerators {
			if strings.HasSuffix(before, enumerate) {
				dynamic[enumerate+text+")"]++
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
				// process.env.hasOwnProperty(name) reads no name of its own.
				if strings.HasPrefix(envSkipForwardText(after[stop:]), "(") || strings.Contains(envProtoNames, " "+after[:stop]+" ") {
					if direct || receiver.positional {
						dynamic[text+"."+after[:stop]]++
					}
					continue
				}
				if add(after[:stop], direct) || !receiver.positional {
					continue
				}
			}
		}
		if after := envSkipForwardText(member); strings.HasPrefix(after, "[") {
			closing := strings.IndexAny(after, "]\n")
			if closing < 0 || after[closing] != ']' || closing > envKeyLimit {
				if direct || receiver.positional {
					dynamic[text+"[...]"]++
				}
				continue
			}
			if lookup, ok := parseEnvKey(strings.TrimSpace(after[1:closing]), direct, direct || receiver.positional, add, families, dynamic); ok {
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
							dynamic["{...} = "+text]++
						}
					}
				}
			}
		}
		// typeof process.env reads no variable.
		switch prev := envToken(before, false); {
		case handled || direct && prev == "typeof":
		case direct:
			dynamic[strings.TrimSpace(prev+" "+text+" "+envToken(rest, true))]++
		case receiver.positional:
			dynamic[text]++
		}
	}
	if len(lookups) > 0 {
		index := indexEnvAssignments(src, lookups)
		work += len(src)
		for _, lookup := range lookups {
			added := false
			if values, ok := index.resolve(lookup); ok {
				for _, value := range values {
					added = add(value, false) || added
				}
			}
			if !added {
				dynamic[lookup.key]++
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
				if call := m[0][strings.IndexFunc(m[0], func(r rune) bool { return r < 128 && isEnvIdentByte(byte(r)) }):]; envPlaceholder.MatchString(m[3]) {
					envTemplateKey(m[3], envTrailingDigits.ReplaceAllString(call, "$1")+")", families, dynamic)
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
	for kind, set := range map[string]map[string]bool{"name": names, "family": families} {
		for key := range set {
			entries = append(entries, EnvInventoryEntry{Kind: kind, Key: key, Class: envClassUnclassified})
		}
	}
	for key, count := range dynamic {
		entries = append(entries, EnvInventoryEntry{Kind: "dynamic", Key: key, Class: envClassUnclassified, Count: count})
	}
	slices.SortFunc(entries, compareEnvEntries)
	return entries, work
}

func envSkipForwardText(text string) string { return text[envSkipForward(text, 0):] }

// parseEnvKey adds the entry of a bracket key, or returns the lookup that
// resolves it through an assigned string.
func parseEnvKey(key string, direct, strict bool, add func(string, bool) bool, families map[string]bool, dynamic map[string]int) (envLookup, bool) {
	if m := envQuotedRE.FindStringSubmatch(key); m != nil {
		if !add(firstGroup(m), direct) && strict {
			dynamic[key]++
		}
		return envLookup{}, false
	}
	if m := envConcatRE.FindStringSubmatch(key); m != nil {
		families[firstGroup(m)+"*"] = true
		return envLookup{}, false
	}
	lookup := envLookup{key: envTrailingDigits.ReplaceAllString(strings.ReplaceAll(key, "\t", " "), "$1")}
	if m := envTemplateRE.FindStringSubmatch(key); m != nil && envPlaceholder.MatchString(m[1]) {
		envTemplateKey(m[1], lookup.key, families, dynamic)
		return envLookup{}, false
	}
	// A constant-named key resolves through its assignments, a member key
	// through the properties of that name. Any other key is dynamic.
	if envShapeRE.MatchString(key) && strings.ToUpper(key) == key {
		lookup.constant = key
	}
	if m := envMemberRE.FindStringSubmatch(key); m != nil {
		lookup.property = m[1]
		if object, _, _ := strings.Cut(key, "."); direct {
			lookup.object = object
			if strings.Count(key, ".") != 1 {
				lookup.property = ""
			}
		}
	}
	if lookup.constant == "" && lookup.property == "" {
		dynamic[lookup.key]++
		return envLookup{}, false
	}
	return lookup, true
}

// envTemplateKey adds a template key as a family, or as a dynamic entry when
// it is all placeholders, as in `${k}` or `${a}_${b}`.
func envTemplateKey(template, key string, families map[string]bool, dynamic map[string]int) {
	if family := envPlaceholder.ReplaceAllString(template, "*"); strings.Trim(family, "*_") != "" {
		families[family] = true
	} else {
		dynamic[key]++
	}
}

// envAssignments holds, for each name that a lookup wants, the strings
// assigned to it and whether any other assignment was seen.
type envAssignments struct {
	values map[string][]string
	other  map[string]bool
}

// envUpdates assign a value that is not a string literal.
var envUpdates = []string{"+=", "-=", "*=", "/=", "%=", "**=", "<<=", ">>=", ">>>=", "&=", "|=", "^=", "&&=", "||=", "??=", "++", "--"}

// indexEnvAssignments reads src once for the assignments to the names that
// lookups want: NAME = under NAME, obj.name = and name: under .name, and
// obj = under {obj, which must be a const object literal.
func indexEnvAssignments(src string, lookups []envLookup) envAssignments {
	want := map[string]bool{}
	for _, lookup := range lookups {
		want[lookup.constant], want["."+lookup.property], want["{"+lookup.object] = true, true, true
	}
	index := envAssignments{values: map[string][]string{}, other: map[string]bool{}}
	for i := 0; i < len(src); {
		if !isEnvIdentByte(src[i]) {
			i++
			continue
		}
		start := i
		i = envIdentAfter(src, i)
		member := start > 0 && src[start-1] == '.'
		name := src[start:i]
		k := envSkipForward(src, i)
		op := src[k:min(len(src), k+4)]
		v := envSkipForward(src, k+1)
		stop := v + 1
		for stop < len(src) && isEnvIdentByte(src[stop]) && src[stop] != '$' {
			stop++
		}
		update := slices.ContainsFunc(envUpdates, func(u string) bool { return strings.HasPrefix(op, u) }) || start > 1 && (src[start-2:start] == "++" || src[start-2:start] == "--")
		assign := strings.HasPrefix(op, "=") && !strings.HasPrefix(op, "==") && !strings.HasPrefix(op, "=>")
		for _, key := range []string{name, "{" + name, "." + name} {
			if !want[key] || member && key[0] != '.' {
				continue
			}
			index.other[key] = index.other[key] || update
			switch {
			case !(assign || key[0] == '.' && !member && strings.HasPrefix(op, ":")) || key[0] == '.' && !member && assign:
			case key[0] == '{':
				index.other[key] = index.other[key] || v >= len(src) || src[v] != '{' || !strings.HasSuffix(src[max(0, start-6):start], "const ")
				index.values[key] = nil
			case stop < len(src) && stop > v+1 && (src[v] == '"' || src[v] == '\'') && src[stop] == src[v] && !isEnvDigit(src[v+1]):
				index.values[key] = append(index.values[key], src[v+1:stop])
			default:
				index.other[key] = true
			}
		}
	}
	return index
}

// resolve returns the names that lookup resolves to, and false when an
// assignment to its name, or to its object, is not a literal.
func (index envAssignments) resolve(lookup envLookup) ([]string, bool) {
	key := lookup.constant
	if key == "" {
		key = "." + lookup.property
	}
	if _, ok := index.values["{"+lookup.object]; lookup.object != "" && (!ok || index.other["{"+lookup.object]) {
		return nil, false
	}
	return index.values[key], !index.other[key]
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
	files, read := 0, int64(0)
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: a symlink", path)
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
		data, err := rootio.ReadFileNoFollow(path, "bundle", max(0, byteLimit-read))
		if err != nil {
			return err
		}
		read += int64(len(data))
		src.Write(data)
		src.WriteString(envFileSeparator)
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
