// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/omkhar/workcell/internal/rootio"
)

// The env inventory lists each variable that the pinned Gemini bundle reads,
// since Gemini loads a .env file that the agent can write. A new variable
// enters the fixture as "unclassified".

// EnvInventoryEntry is one fixture line. Kind is "name", "family" (a computed
// name with "*" for each computed part) or "dynamic" (a use that names no
// variable). Count is the number of distinct contexts of the uses that share a
// dynamic key, and Context fingerprints the contexts of each family or dynamic
// key (envContexts), so that new code at a use, or a new use, changes the entry.
type EnvInventoryEntry struct {
	Kind, Key, Class, Context string
	Count                     int
}

// envUses holds the offsets in the source of each use of a key.
type envUses map[string][]int

func (uses envUses) add(key string, at int) { uses[key] = append(uses[key], at) }

const (
	envClassUnclassified = "unclassified"
	// A bundle may hold up to envBundleFiles files and envBundleLimit bytes.
	envBundleLimit = 256 << 20
	envBundleFiles = 4096
	// envCommentReach bounds a comment, envReach any other walk: past it, fail closed.
	envCommentReach = 1 << 10
	envReach        = 300
)

var (
	envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// envShapeRE is the shape of a variable name read through an alias of
	// process.env, so that a property of an unrelated env object is not read.
	envShapeRE     = regexp.MustCompile(`^(?:_?[A-Z][A-Z0-9_]*|[a-z][a-z0-9]*(?:_[a-z0-9]+)+)$`)
	envQuotedRE    = regexp.MustCompile("^(?:\"([^\"\\\\\\n]+)\"|'([^'\\\\\\n]+)'|`([^`$\\\\\\n]+)`)$")
	envTemplateRE  = regexp.MustCompile("^`([^`]*)`$")
	envPlaceholder = regexp.MustCompile(`\$\{[^}]*\}`)
	envMemberRE    = regexp.MustCompile(`^[\w$]+(?:\.[\w$]+)+$`)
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
	envOutOfRE        = regexp.MustCompile(`^(?:=\s*([\w$][\w$.]*|[^\s=>])|from\s*["']([^"']+)["'])`)
	envBundleImportRE = regexp.MustCompile(`^\}\s*from\s*["']\.\.?/`)
	// An escape: \\, \u, \x, legacy octal or an identity escape.
	envEscapeRE       = regexp.MustCompile(`\\(?:u(?:[0-9A-Fa-f]{4}|\{0*[0-9A-Fa-f]{1,6}\})|x[0-9A-Fa-f]{2}|[0-3][0-7]{0,2}|[4-7][0-7]?|[^bfnrtvux0-7\r\n\x{2028}\x{2029}])`)
	envContinuationRE = regexp.MustCompile(`\\(?:\r\n|[\r\n\x{2028}\x{2029}])`)
	envEscapedRE      = regexp.MustCompile(`(?:[\w$:]|` + envEscapeRE.String() + `)*` + envEscapeRE.String() + `(?:[\w$:]|` + envEscapeRE.String() + `)*`)
	// Code that a string may run: an eval-like, even aliased, module hooks, a
	// timer argument not plainly a function, an import of no plain literal, any
	// module load token, a write that puts a getter or method on a prototype
	// that process reads, a constructor spelled in pieces or read off a
	// function's prototype, and anything from vm, inspector or worker_threads.
	envEvalRE     = regexp.MustCompile(`(?:^|[^\w$])(?:(eval|Function|runIn\w*Context|compileFunction|Script|SourceTextModule|_compile|registerHooks)\b|(setTimeout|setInterval|setImmediate)\s*\(|(import)\s*[(/]|((?:__)?require|_load|createRequire)\b|(__defineGetter__|(?:Object|Reflect)\.(?:definePropert(?:y|ies)|assign)\(\s*Object\.prototype\b)|(getPrototypeOf\s*\(\s*(?:async\s*)?(?:function\b|\([^()]*\)\s*=>|[\w$]+\s*=>)|(?:constr|Func)(?:["'\x60]\s*\+|\$\{)|(?:\+\s*["'\x60]|[\w$)\]"'\x60]*\})(?:uctor|ction)))|["'\x60](?:node:)?(vm|inspector|worker_threads)(?:/[^"'\x60\n]*)?["'\x60]|(?:\b[mM]odule[\w$]*|["'\x60]\))\s*\.\s*(register)\b`)
	envFunctionRE = regexp.MustCompile(`^\s*(?:async\b\s*)?(?:function\b|\([^()]*\)\s*=>|[\w$]+\s*=>)`)
	// A value that no caller's this reaches, and an assignment operator.
	envSafeRE    = regexp.MustCompile(`^(?:-?\d[\w.]*|"[^"\\\n]*"|'[^'\\\n]*'|(?:true|false|null|undefined|void\s+0)|[\w$]+\.bind\(\s*(?:[\w$]+|"[^"\\\n]*"|'[^'\\\n]*')\s*\))`)
	envWriteRE   = regexp.MustCompile(`^(?:(?:\*\*|<<|>>>?|&&|\|\||\?\?|[-+*/%&|^])?=|\+\+|--)`)
	envProtoRE   = regexp.MustCompile(`(getPrototypeOf\s*\()|\.\s*prototype\b|\[\s*["'\x60]prototype["'\x60]\s*\]|\.\s*(__proto__)\b`)
	envRiskyRE   = regexp.MustCompile(`(?:\bObject|EventEmitter[\w$]*|events["'\x60]\s*\))$`)
	envLineEnds  = strings.NewReplacer("\r", "\n", "\u2028", "  \n", "\u2029", "  \n")
	envSpaces    = strings.NewReplacer("\v", " ", "\f", " ", "\u00a0", "  ", "\u1680", "   ", "\u2000", "   ", "\u2001", "   ", "\u2002", "   ", "\u2003", "   ", "\u2004", "   ", "\u2005", "   ", "\u2006", "   ", "\u2007", "   ", "\u2008", "   ", "\u2009", "   ", "\u200a", "   ", "\u202f", "   ", "\u205f", "   ", "\u3000", "   ", "\ufeff", "   ") // the other white space, byte for byte
	envImportRE  = regexp.MustCompile(`(?:^|[^\w$.])import\s+(?:\*\s*as\s+)?([\w$]+)\s+from\s*$`)
	envDefaultRE = regexp.MustCompile("^(?:default\\b|\\[\\s*(?:\"default\"|'default'|`default`)\\s*\\])")
	// A piece of each match of envEvalRE and of envProtoRE (envFindAll).
	envEvalPieces  = strings.Fields("eval Func runIn Script SourceTextModule _compile register setTimeout setInterval setImmediate import require _load createRequire __defineGetter__ Object.prototype getPrototypeOf constr }uctor }ction \"uctor 'uctor `uctor \"ction 'ction `ction \"vm 'vm `vm :vm inspector worker_threads")
	envProtoPieces = []string{"getPrototypeOf", "prototype", "__proto__"}
	// envFileSeparator ends each bundle file, so no window reaches the next.
	envFileSeparator = "\n" + strings.Repeat(";", 2*envCommentReach) + "\n"
	envCommentEnds   = map[string]string{"//": "\n", "/*": "*/"}
)

// envFindAll returns re.FindAllStringSubmatchIndex(src, -1) for envEvalRE or
// envProtoRE, which is slow on a whole bundle. It runs re only on the
// stretches between a ; or , and the next that hold a piece, which each match
// holds. A match holds a ; or , only as its first byte or in a run that
// envFindRun bounds, so it never crosses into a next stretch, which starts
// with a byte that no ^ or \b in re can match before.
func envFindAll(re *regexp.Regexp, src string, pieces []string) (matches [][]int) {
	var hits []int
	for _, piece := range pieces {
		for at, i := 0, strings.Index(src, piece); i >= 0; i = strings.Index(src[at:], piece) {
			hits, at = append(hits, at+i), at+i+1
		}
	}
	slices.Sort(hits)
	path := 0
	for k, last := 0, 0; k < len(hits); {
		shellScanned.Add(uint64(hits[k] - last))
		start, reach := last+max(0, strings.LastIndexAny(src[last:hits[k]], ";,")), hits[k]
		for last = -1; ; reach = hits[k] {
			for ; k < len(hits) && hits[k] <= reach; k++ {
				reach = max(reach, envFindRun(src, hits[k], &path))
			}
			// The next ; or , after reach stays the last one found until
			// reach passes it, so no stretch is searched twice.
			if last < reach {
				if last = reach + strings.IndexAny(src[reach:], ";,"); last < reach {
					last = len(src)
				}
				shellScanned.Add(uint64(last - reach))
			}
			if k == len(hits) || hits[k] >= last {
				break
			}
		}
		for _, m := range re.FindAllStringSubmatchIndex(src[start:last], -1) {
			for i := range m {
				if m[i] >= 0 {
					m[i] += start
				}
			}
			matches = append(matches, m)
		}
	}
	return matches
}

// envFindRun returns the end of the run of any byte but a few that a match
// of envEvalRE may hold after the piece at h: the parameters of the function
// after getPrototypeOf(, or the path after a quoted vm, inspector or
// worker_threads, which ends where the last path did when it starts before.
func envFindRun(src string, h int, path *int) int {
	space := func(k int) int {
		for k < len(src) && strings.IndexByte(" \t\n\f\r", src[k]) >= 0 {
			k++
		}
		return k
	}
	if k := space(h + len("getPrototypeOf")); strings.HasPrefix(src[h:], "getPrototypeOf") && k < len(src) && src[k] == '(' {
		if k = space(k + 1); strings.HasPrefix(src[k:], "async") {
			k = space(k + len("async"))
		}
		if k >= len(src) || src[k] != '(' {
			return h
		}
		end := strings.IndexAny(src[k+1:], "()")
		shellScanned.Add(uint64(max(0, end)))
		if end >= 0 {
			return k + 1 + end
		}
		return len(src)
	}
	name := h + 3 + 6*strings.Count(src[h:min(len(src), h+9)], "inspector") + 11*strings.Count(src[h:min(len(src), h+14)], "worker_threads")
	switch {
	case name >= len(src) || src[name] != '/':
		return h
	case name < *path:
		return *path
	}
	if *path = name + strings.IndexAny(src[name:], "\"'`\n"); *path < name {
		*path = len(src)
	}
	shellScanned.Add(uint64(*path - name))
	return *path
}

// firstGroup returns the group that matched: each pattern holds one per alternative.
func firstGroup(match []string) string { return strings.Join(match[1:], "") }

func isEnvIdentByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// envReceiver is one read of process.env (direct), any obj.env (positional),
// env, env2 or fooEnv; a direct or positional use names a variable or is
// dynamic. escape, when set, is the dynamic entry of the read itself.
type envReceiver struct {
	start, end                 int
	direct, positional, member bool // member: a property name after a dot
	text, escape               string
}

func isEnvDigit(c byte) bool { return c >= '0' && c <= '9' }

func isEnvSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// envSkipBack moves i back over whitespace and comments. When a line before a
// skipped line break may hold a regular expression or template, or when the
// comments run on past envCommentReach, it fails closed: it stops just after a
// // or a */.
func envSkipBack(src string, i int) (j int) {
	defer func(from int) { shellScanned.Add(uint64(max(0, from-j))) }(i)
	for start := i; ; {
		end := i
		for i > 0 && isEnvSpace(src[i-1]) {
			i--
		}
		if strings.IndexByte(src[i:end], '\n') >= 0 {
			from := max(0, i-envCommentReach)
			line := from + strings.LastIndexByte(src[from:i], '\n') + 1
			if line == from && from > 0 {
				return end // the line starts out of reach and may be a comment
			}
			if _, c, sure := envStripComments(src[line:end]); !sure && strings.Contains(src[line:i], "//") {
				return line + strings.Index(src[line:i], "//") + 2
			} else if c >= 0 && start-line-c > envCommentReach {
				return line + c + 2
			} else if c >= 0 {
				i = line + c
				continue
			}
		}
		if i < 2 || src[i-2:i] != "*/" {
			return i
		}
		from := max(0, i-envCommentReach)
		j := strings.LastIndex(src[from:i-2], "/*")
		if j < 0 || start-from-j > envCommentReach {
			return i
		}
		i = from + j
	}
}

// envStripComments returns text with comments cut and strings emptied, and
// where its first // starts, or -1. It reports false on a /, \ or ` outside
// them, or on a comment or string that does not end.
func envStripComments(text string) (string, int, bool) {
	shellScanned.Add(uint64(len(text)))
	var out strings.Builder
	first := -1
	for k := 0; k < len(text); k++ {
		end, c := 0, text[k]
		switch closing := envCommentEnds[text[k:min(len(text), k+2)]]; {
		case closing != "":
			if first < 0 && closing == "\n" {
				first = k
			}
			end = strings.Index(text[k+2:], closing)
			k += 1 + end + len(closing)
		case c == '"' || c == '\'':
			end = envStringEnd(text, k, len(text))
			k = end
			out.WriteString(`""`)
		case c == '/' || c == '\\' || c == '`':
			end = -1
		default:
			out.WriteByte(c)
		}
		if end < 0 {
			return "", first, false
		}
	}
	return out.String(), first, true
}

// envSkipForward moves i forward over whitespace and comments. It stops at a
// comment that ends past envCommentReach from where it started.
func envSkipForward(src string, i int) (j int) {
	defer func(from int) { shellScanned.Add(uint64(max(0, j-from))) }(i)
	for start := i; ; {
		for i < len(src) && isEnvSpace(src[i]) {
			i++
		}
		if i+1 >= len(src) || src[i] != '/' || src[i+1] != '*' && src[i+1] != '/' {
			return i
		}
		closing := envCommentEnds[src[i:i+2]]
		j := strings.Index(src[i+2:min(len(src), i+envCommentReach)], closing)
		if j < 0 || i+2+j+len(closing)-start > envCommentReach {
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
	shellScanned.Add(uint64(end - start))
	return start
}

func envIdentAfter(src string, start int) int {
	end := start
	for end < len(src) && isEnvIdentByte(src[end]) {
		end++
	}
	shellScanned.Add(uint64(end - start))
	return end
}

// isEnvProcess reports whether ident names a process object: process,
// process2, process_1, node_process, PROCESS and the like.
func isEnvProcess(ident string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimRight(ident, "0123456789_")), "process")
}

// isEnvProcessObject reports whether object, a chain such as
// globalThis.process, names a process object or an alias of one.
func isEnvProcessObject(object string, aliases map[string]bool) bool {
	_, alias := aliases[object]
	return isEnvProcess(object[strings.LastIndexByte(object, '.')+1:]) || alias
}

// isEnvProcessName reports whether ident is a name of the process object
// itself, such as $process or node_process, but not child_process.
func isEnvProcessName(ident string) bool {
	name := strings.TrimLeft(strings.TrimRight(ident, "0123456789_"), "$_")
	return name == "process" || name == "PROCESS" || strings.HasSuffix(name, "_process") && !strings.HasSuffix(name, "child_process")
}

// envObjectBefore returns the identifier chain before at, cut at envReach, and
// its start. What envSkipBack reads as a comment may be a string, so the chain
// past whitespace alone wins when it is a process object or the other is empty.
func envObjectBefore(src string, at int, aliases map[string]bool) (int, string) {
	begin, found := at, ""
	for _, end := range [2]int{envSkipBack(src, at), len(strings.TrimRight(src[:at], " \t\r\n"))} {
		start, cut := end, max(0, end-envReach)
		for start > cut && (isEnvIdentByte(src[start-1]) || start > 1 && src[start-1] == '.' && isEnvIdentByte(src[start-2])) {
			start--
		}
		shellScanned.Add(uint64(end - start))
		if start < end && (start == cut && cut > 0 || isEnvIdentByte(src[start]) && !isEnvDigit(src[start])) && (found == "" || isEnvProcessObject(src[start:end], aliases)) {
			begin, found = start, src[start:end]
		}
	}
	return begin, found
}

// findEnvReceivers finds each receiver by its "nv", faster than a regexp.
func findEnvReceivers(src string, aliases map[string]bool) []envReceiver {
	var found []envReceiver
	for i := 0; ; {
		j := strings.Index(src[i:], "nv")
		if j < 0 {
			return found
		}
		at := i + j
		i = at + 2
		end := at + 2
		for end < len(src) && isEnvDigit(src[end]) {
			end++
		}
		if at == 0 || end < len(src) && isEnvIdentByte(src[end]) {
			i = envIdentAfter(src, end)
			continue
		}
		start := at - 1
		switch src[start] {
		case 'e':
			if start > 0 && isEnvIdentByte(src[start-1]) {
				continue
			}
			if receiver, ok := envMemberReceiver(src, start, end, aliases); ok {
				if receiver.text != "" || receiver.escape != "" {
					found = append(found, receiver)
				}
				continue
			}
			if start > 0 && strings.IndexByte("\"'`", src[start-1]) >= 0 {
				if receiver, ok := envQuotedReceiver(src, start, end, aliases); ok {
					found = append(found, receiver)
				} else if escape := envQuotedEscape(src, start, end); escape != "" {
					found = append(found, envReceiver{start: start, escape: escape})
				}
				continue
			}
			if escape := envDestructuredFrom(src, start, end); escape != "" {
				found = append(found, envReceiver{start: start, escape: escape})
				continue
			}
		case 'E':
			start = envIdentBefore(src, start)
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

// envMemberReceiver reads obj.env or obj?.env. It reports false when env is
// not a member, and an empty text for a member such as obj.env2.
func envMemberReceiver(src string, start, end int, aliases map[string]bool) (envReceiver, bool) {
	dot := envSkipBack(src, start)
	if strings.HasSuffix(src[:envSkipBack(src, len(strings.TrimRight(src[:dot], "?.")))], "*/") {
		// A comment too long to skip, before env or its dot, may hide the object.
		return envReceiver{start: start, escape: "*/ env"}, true
	}
	if dot == 0 || src[dot-1] != '.' {
		return envReceiver{}, false
	}
	dot, access := dot-1, "."
	if dot > 0 && src[dot-1] == '?' {
		dot, access = dot-1, "?."
	}
	if end != start+3 {
		return envReceiver{}, true
	}
	receiver, _ := envObjectReceiver(src, dot, start, end, access+"env", aliases)
	return receiver, true
}

// envQuotedReceiver reads obj["env"], obj?.['env'] and obj[`env`].
func envQuotedReceiver(src string, start, end int, aliases map[string]bool) (envReceiver, bool) {
	quote := src[start-1]
	if end != start+3 || end >= len(src) || src[end] != quote {
		return envReceiver{}, false
	}
	closing, open := envSkipForward(src, end+1), envSkipBack(src, start-1)
	if closing >= len(src) || src[closing] != ']' || open == 0 || src[open-1] != '[' {
		return envReceiver{}, false
	}
	open, access := open-1, `["env"]`
	if open >= 2 && src[open-2:open] == "?." {
		open, access = open-2, `?.["env"]`
	}
	return envObjectReceiver(src, open, open, closing+1, access, aliases)
}

// envObjectReceiver is the env access that starts at at: on an identifier
// chain such as globalThis.process, or on the ) or ] that ends an object.
func envObjectReceiver(src string, at, envStart, end int, access string, aliases map[string]bool) (envReceiver, bool) {
	begin, object := envObjectBefore(src, at, aliases)
	for _, end := range [2]int{envSkipBack(src, at), len(strings.TrimRight(src[:at], " \t\r\n"))} {
		if object == "" && end > 0 && (src[end-1] == ')' || src[end-1] == ']') {
			begin, object = end-1, src[end-1:end]
		}
	}
	if object == "" {
		return envReceiver{}, false
	}
	direct := isEnvProcessObject(object, aliases)
	if !direct && isEnvIdentByte(object[0]) && strings.ContainsAny(src[begin:envStart], " \t\r\n/") {
		// Prose such as "in your .env file" is not a receiver.
		return envReceiver{}, false
	}
	text := envTrailingDigits.ReplaceAllString(object, "$1") + access
	return envReceiver{start: begin, end: end, direct: direct, positional: true, text: text}, true
}

// envQuotedEscape returns a dynamic entry for a quoted env key in a pattern,
// such as {"env": e} = process or {["env"]: e} = process.
func envQuotedEscape(src string, start, end int) string {
	if end != start+3 || end >= len(src) || src[end] != src[start-1] {
		return ""
	}
	open, close := start-1, end+1
	if b, k := envSkipBack(src, open), envSkipForward(src, close); b > 0 && src[b-1] == '[' && k < len(src) && src[k] == ']' {
		open, close = b-1, k+1
	}
	return envDestructuredFrom(src, open, close)
}

// envDestructuredFrom returns a dynamic entry for an env key in a pattern,
// such as {env: e = {}} = x, import {env as e} from "process" or a parameter,
// "" for an object literal, and a pattern entry when the braces do not close.
func envDestructuredFrom(src string, start, end int) string {
	k := envSkipForward(src, end)
	if open := envSkipBack(src, start); open == 0 || src[open-1] != '{' && src[open-1] != ',' || k < len(src) && (strings.IndexByte("},:=", src[k]) < 0 && src[k:envIdentAfter(src, k)] != "as" || strings.HasPrefix(src[k:], "==")) {
		return ""
	}
	depth := 0
	for i := end; i < min(len(src), end+300); i++ {
		switch src[i] {
		case '{', '[', '(':
			depth++
		case ']', ')':
			// env in a list or an argument is no key.
			if depth--; depth < 0 {
				return ""
			}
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
	return "{env} pattern"
}

// envProcessKeys counts each computed key on a process object, and each use
// that may hand one out: process or node_process, after . or # too, global,
// globalThis, and "process" or "node:process", which stands for one in
// require("process") or obj["process"] and is handed out anywhere but in a
// comparison, a case or an import of one name, an alias. It adds to aliases
// each p of p = process or p = c ? process : q, true for a process name.
func envProcessKeys(src, needle string, dynamic envUses, aliases map[string]bool) {
	for i := 0; ; {
		j := strings.Index(src[i:], needle)
		if j < 0 {
			return
		}
		start, end := envIdentBefore(src, i+j), envIdentAfter(src, i+j)
		i = end
		begin, stop, name := start, end, src[start:end]
		global := (name == "global" || name == "globalThis") && (start == 0 || strings.IndexByte(".#", src[start-1]) < 0)
		if q := start - 1 - 5*strings.Count(src[max(0, start-5):start], "node:"); q >= 0 && end < len(src) && src[q] == src[end] && strings.IndexByte("\"'`", src[q]) >= 0 && isEnvProcessName(name) {
			open, close := envSkipBack(src, q), envSkipForward(src, end+1)
			object, found := envObjectBefore(src, max(0, open-1), aliases)
			switch m := envImportRE.FindStringSubmatch(src[max(0, q-envReach):q]); {
			case m != nil:
				aliases[m[1]] = aliases[m[1]] || !isEnvProcessName(m[1])
				continue
			case strings.HasPrefix(src[close:], "==") || strings.HasPrefix(src[close:], "!=") || strings.HasSuffix(src[:open], "==") || strings.HasSuffix(src[:open], "!=") || src[envIdentBefore(src, open):open] == "case":
				continue
			case open > 0 && src[open-1] == '[' && close < len(src) && src[close] == ']' && found != "":
				begin, stop = object, close+1
			case close < len(src) && src[close] == ')' && strings.HasSuffix(src[:open], "require("):
				begin, stop = envIdentBefore(src, open-1), close+1
			default:
				dynamic.add(src[q:end+1]+" handed out", q)
				continue
			}
		}
		k := envSkipForward(src, stop)
		b := start
		for b > max(0, start-200) && (isEnvIdentByte(src[b-1]) || strings.IndexByte(" \t\r\n.)[]?:!&|\"'`", src[b-1]) >= 0 || src[b-1] == '(' && strings.HasSuffix(src[:b-1], "require")) {
			b--
		}
		shellScanned.Add(uint64(start - b))
		aliased := false
		if after := envSkipForward(src, k+1); b > 1 && src[b-1] == '=' && !strings.ContainsRune("=!<>", rune(src[b-2])) && isEnvProcess(name) && (k >= len(src) || (strings.ContainsRune(";,}:|", rune(src[k])) || strings.HasPrefix(src[k:], "??")) && src[envSkipBack(src, start)-1] != '!' || strings.ContainsRune(")]", rune(src[k])) && (after >= len(src) || !strings.ContainsRune(".[", rune(src[after]))) || strings.Contains(src[stop:k], "\n") && !strings.ContainsRune(".[(`?", rune(src[k]))) {
			n := envSkipBack(src, b-1)
			alias := envIdentBefore(src, n)
			if aliased = alias < n && (alias == 0 || src[alias-1] != '.'); aliased && !isEnvProcessName(src[alias:n]) {
				aliases[src[alias:n]] = aliases[src[alias:n]] || isEnvProcessName(name)
			}
		}
		if (isEnvProcess(name) || global) && envComputedKey(src, k) {
			dynamic.add(envTrailingDigits.ReplaceAllString(name, "$1")+"[...]", start)
		}
		if key := envHandedOut(src, begin, stop); key != "" && !aliased && (isEnvProcessName(name) || global) {
			dynamic.add(key, start)
		}
	}
}

// envHandedOut returns the dynamic entry of a process object from begin to end
// that may leave, as in f(process) or x = c || process: any use but a member
// other than default (an import's object), a key, a call, typeof, a comparison,
// an operand, prose or a binding, and any use by a comment too long to skip.
func envHandedOut(src string, begin, end int) string {
	receiver := src[envIdentBefore(src, end):end]
	// Only an alias after a . or # names some other object's member.
	own := isEnvProcessName(receiver) || receiver == "" || begin == 0 || src[begin-1] != '.' && src[begin-1] != '#'
	for cut := max(1, begin-envReach); begin > cut && (src[begin-1] == '.' && isEnvIdentByte(src[begin-2]) || src[begin-1] == '#'); {
		begin = envIdentBefore(src, begin-1)
	}
	stop, chained := envChained(src, end)
	n, p := envSkipForward(src, stop), envSkipBack(src, begin)
	next, prev, word := src[n:min(len(src), n+3)], src[max(0, p-3):p], src[envIdentBefore(src, p):p]
	member := envSkipForward(src, n+len(next)-len(strings.TrimLeft(next, "?.")))
	switch {
	case !chained || strings.HasPrefix(next, "/*") || strings.HasPrefix(next, "//") || strings.HasSuffix(prev, "*/") || strings.HasSuffix(prev, "//") || envDefaultRE.MatchString(src[member:min(len(src), member+envReach)]):
	case own && receiver != "global" && receiver != "globalThis" && next != "" && (next[0] == '.' || next[0] == '[' || strings.HasPrefix(next, "?.")) && !envProcessMember(src, begin, n):
		// A member that may be a getter, or a method, that hands out process.
	case src[begin] == '#' || next != "" && (strings.IndexByte(".[(`=<>+-*/%^!&\"'", next[0]) >= 0 || strings.HasPrefix(next, "?") && !strings.HasPrefix(next, "??") || next[0] == '|' && !strings.HasPrefix(next, "||") || isEnvIdentByte(next[0]) && !strings.Contains(src[stop:n], "\n") && src[n:envIdentAfter(src, n)] != "as"):
		// A field, member, key, call, binding, comparison, operand or prose, not as.
		return ""
	case strings.HasPrefix(next, ":") && (strings.HasSuffix(prev, "{") || strings.HasSuffix(prev, ",")) && envDestructuredFrom(src, begin, end) == "" || word == "case":
		// An object key that is not in a pattern, or a case.
		return ""
	case p == 0 || strings.IndexByte(";})!~+-*/%^<\"'`", prev[len(prev)-1]) >= 0 || len(prev) > 1 && prev[len(prev)-1] == '=' && strings.IndexByte("=!<>+-*%^", prev[len(prev)-2]) >= 0:
		// A statement, an operand or a comparison, but not ${process}.
		return ""
	case word != "" && !slices.Contains([]string{"return", "yield", "await", "throw", "default"}, word):
		return ""
	case strings.HasSuffix(prev, "["):
		// A computed key, as in obj[i], reads no member of the object.
		if q := envSkipBack(src, p-1); q > 0 && (isEnvIdentByte(src[q-1]) || strings.IndexByte(")]", src[q-1]) >= 0) && !strings.Contains(envExpressionWords, " "+src[envIdentBefore(src, q):q]+" ") {
			return ""
		}
	case strings.HasSuffix(prev, "("):
		if q := envSkipBack(src, p-1); slices.Contains([]string{"if", "while", "switch"}, src[envIdentBefore(src, q):q]) {
			return ""
		}
	}
	return envTrailingDigits.ReplaceAllString(src[begin:end], "$1") + " handed out"
}

// envProcessMembers are Node's own members of process, and envChainers its
// methods that return it. Any other member, a prototype getter or method among
// them, may hand process out, as may any value but an envSafeValue that a
// member is set to, and a call of one of envProcessData. The words after
// "process." in the bundles' prose are members only after a word that is not
// a keyword, as in "the process. This".
const (
	envProcessMembers = " env platform nextTick cwd stdin stdout stderr exit exitCode emitWarning versions version argv argv0 execArgv execPath kill pid ppid arch getuid getgid setuid setgid umask chdir getBuiltinModule reallyExit cpuUsage hrtime title config binding _rawDebug memoryUsage uptime "
	envProcessData    = " env exitCode title argv argv0 execArgv execPath stdin stdout stderr "
	envProseWords     = " As This Please Support Additionally preprocess "
	envChainers       = " valueOf on once off addListener removeListener removeAllListeners prependListener prependOnceListener setMaxListeners "
	envListeners      = " on once addListener prependListener prependOnceListener "
)

// envProcessMember reports whether the member at n, after ., ?. or [, of a
// process object from begin is a listed one, getBuiltinModule of a literal,
// or a method that returns process being compared, and is not a call of a data
// member, or a write of any value but an envSafeValue, a pattern or for-of
// target too (envTarget). A computed key counts on its own, and a comment as
// no member.
func envProcessMember(src string, begin, n int) bool {
	k := envSkipForward(src, n+strings.Count(src[n:n+1], ".")+2*strings.Count(src[n:min(len(src), n+2)], "?."))
	name, after := "", envIdentAfter(src, k)
	if k < len(src) && src[k] == '[' && src[n] != '.' {
		if envComputedKey(src, k) {
			return true
		}
		closing := k + strings.IndexByte(src[k:], ']')
		name, after = strings.TrimSpace(src[k+1:closing]), closing+1
		name = name[1 : len(name)-1]
	} else if name = src[k:after]; after < len(src) && (src[after] >= 0x80 || src[after] == '\\') || strings.HasPrefix(src[k:], "/") {
		return false
	} else if name == "" && k < len(src) && strings.IndexByte("([", src[k]) < 0 || name == "$" && after < len(src) && src[after] == '{' {
		return true // prose, as in "end the process." or `the process.${x}`
	}
	rest := envSkipForward(src, after)
	word := strings.TrimRight(src[max(0, begin-envReach):begin], " \t")
	word = word[envIdentBefore(word, len(word)):]
	// A target follows (, a comma, a colon, ... or a [ that opens no key.
	p := envSkipBack(src, begin)
	q := envSkipBack(src, max(0, p-1))
	pattern := p > 0 && strings.IndexByte("[(,:.", src[p-1]) >= 0 && (src[p-1] != '[' || q == 0 || !isEnvIdentByte(src[q-1]) && strings.IndexByte(")]", src[q-1]) < 0)
	switch call := src[rest:min(len(src), rest+2)]; {
	case envWrite(src, rest) > 0: // and no destructuring default
		end := envSafeValue(src, rest+envWrite(src, rest))
		return end >= 0 && !(pattern && envTarget(src, end))
	case strings.HasPrefix(call, "(") && strings.Contains(envProcessData, " "+name+" ") || pattern && envTarget(src, rest):
		return false
	case strings.Contains(envChainers, " "+name+" "):
		return call == "==" || call == "!="
	case name == "getBuiltinModule" && strings.HasPrefix(call, "("):
		_, literal := envLiteralArgument(src, rest+1)
		return literal
	case strings.Contains(envProseWords, " "+name+" "):
		return word != "" && !isEnvDigit(word[0]) && !strings.Contains(envExpressionWords, " "+word+" ")
	}
	return name != "" && strings.Contains(envProcessMembers, " "+name+" ")
}

// envSafeValue returns the end of the value at at, or -1 unless it gets no
// caller's this and is all that a ;, ,, ), ], } or a line break before a token
// that cannot go on with it ends: a plain number, string, true, false, null
// or undefined, name.bind(a name or plain string), or an arrow whose body
// closes within envReach with no this (envArrowEnd).
func envSafeValue(src string, at int) int {
	at = envSkipForward(src, at)
	head, end := src[at:min(len(src), at+envReach)], -1
	if fn := envFunctionRE.FindString(head); fn != "" && !strings.Contains(fn, "function") {
		end = envArrowEnd(src, envSkipForward(src, at+len(fn)))
	} else if value := envSafeRE.FindString(head); value != "" {
		end = at + len(value)
	}
	rest, next := strings.TrimLeft(src[max(0, end):], " \t"), src[envSkipForward(src, max(0, end)):]
	if word := next[:envIdentAfter(next, 0)]; strings.HasPrefix(rest, "\n") && next != "" && (strings.IndexByte("?|&:.[(,+-*/%<>=^`", next[0]) >= 0 || word == "in" || word == "instanceof") {
		return -1 // the next line goes on with it
	}
	if rest != "" && strings.IndexByte(";,)]}\n", rest[0]) < 0 {
		return -1
	}
	return end
}

// envArrowEnd returns the end of the arrow body, a block or an expression, at
// k, or -1 when it uses this, holds a template, comment or regular expression,
// or runs past envReach.
func envArrowEnd(src string, k int) int {
	block := k < len(src) && src[k] == '{'
	for depth, limit := 0, min(len(src), k+envReach); k < limit; k++ {
		shellScanned.Add(1)
		switch c := src[k]; {
		case c == '"' || c == '\'':
			if k = envStringEnd(src, k, limit); k < 0 {
				return -1
			}
		case c == '`' || c == '/' || strings.HasPrefix(src[k:], "this") && !isEnvIdentByte(src[k-1]) && !isEnvIdentByte(src[min(len(src)-1, k+4)]):
			return -1
		case strings.IndexByte("([{", c) >= 0:
			depth++
		case depth == 0 && strings.IndexByte(";,)}\n", c) >= 0:
			return k
		case strings.IndexByte(")]}", c) >= 0:
			if depth--; depth == 0 && block {
				return k + 1
			}
		}
	}
	return -1
}

// envWrite returns the length of the assignment operator at k, or 0.
func envWrite(src string, k int) int {
	op := envWriteRE.FindString(src[k:min(len(src), k+4)])
	if strings.HasPrefix(src[k+len(op):], "=") {
		return 0
	}
	return len(op)
}

// envTarget reports whether the member before k is a destructuring or for-of
// target: of, in or an assignment comes right after it, or after the brackets
// it sits in close, within envReach, with only commas and elements between.
func envTarget(src string, k int) bool {
	for depth, low, tail, start := 0, 0, true, k; k < min(len(src), start+envReach); k = envSkipForward(src, k+1) {
		shellScanned.Add(1)
		switch word, c := src[k:envIdentAfter(src, k)], src[k]; {
		case tail && (word == "of" || word == "in" || envWrite(src, k) > 0):
			return true
		case strings.IndexByte(")]}", c) >= 0:
			if depth--; depth < low {
				low, tail = depth, true
				continue
			}
		case tail && c != ',' && (low < 0 || k == start):
			return false
		case c == '"' || c == '\'':
			if k = envStringEnd(src, k, start+envReach); k < 0 {
				return false
			}
		case strings.IndexByte("([{", c) >= 0:
			depth++
		}
		tail = false
	}
	return false
}

// envLiteralArgument returns the string literal with no escape that the call
// whose parenthesis opens before open takes as its one argument, if any.
func envLiteralArgument(src string, open int) (string, bool) {
	arg := envSkipForward(src, open)
	if arg >= len(src) || src[arg] != '"' && src[arg] != '\'' {
		return "", false
	}
	end := envStringEnd(src, arg, arg+envKeyLimit)
	return src[arg+1 : max(arg+1, end)], end > 0 && !strings.Contains(src[arg:end], "\\") && strings.HasPrefix(src[envSkipForward(src, end+1):], ")")
}

// envChained moves end past each call of a method that returns process, as in
// process.on("exit", f).valueOf(). It reports false when a call does not close
// within envReach, or when a member, key or call follows one: no rule reads it.
func envChained(src string, end int) (int, bool) {
	for moved := false; ; moved = true {
		dot := envSkipForward(src, end)
		next := src[dot:min(len(src), dot+2)]
		name := envSkipForward(src, dot+len(next)-len(strings.TrimLeft(next, "?.")))
		open := envSkipForward(src, envIdentAfter(src, name))
		if !strings.HasPrefix(next, ".") || !strings.Contains(envChainers, " "+src[name:envIdentAfter(src, name)]+" ") || open >= len(src) || src[open] != '(' {
			return end, !moved || next == "" || strings.IndexByte(".[(`", next[0]) < 0 && next != "?."
		}
		closed, comma := envClose(src, open, envReach)
		if closed < 0 || comma > 0 && strings.Contains(envListeners, " "+src[name:envIdentAfter(src, name)]+" ") && envSafeValue(src, comma+1) < 0 {
			return end, false // or a listener that may get process as this
		}
		end = closed
	}
}

// envAliasKeys counts each computed key on an alias, and each handed out, after a . or # too.
func envAliasKeys(src string, aliases map[string]bool, dynamic envUses) {
	for i := 0; i < len(src); {
		start := i
		if i = envIdentAfter(src, i); i == start {
			i++
		} else if named, ok := aliases[src[start:i]]; ok {
			if envComputedKey(src, envSkipForward(src, i)) {
				dynamic.add(envTrailingDigits.ReplaceAllString(src[start:i], "$1")+"[...]", start)
			}
			if key := envHandedOut(src, start, i); key != "" && named {
				dynamic.add(key, start)
			}
		}
	}
}

// envArgument returns the argument at place n of the call whose ( is at
// open, or "" when it has fewer. It reports false when the call does not end
// within envReach, or a comment or regular expression comes first.
func envArgument(src string, open, n int) (string, bool) {
	start, depth := open+1, 0
	for k := open + 1; k < min(len(src), open+envReach); k++ {
		switch c := src[k]; {
		case c == '"' || c == '\'':
			if k = envStringEnd(src, k, open+envReach); k < 0 {
				return "", false
			}
		case c == '`':
			if k = strings.IndexByte(src[k+1:min(len(src), open+envReach)], '`') + k + 1; k <= open {
				return "", false
			}
		case c == '/':
			return "", false
		case strings.IndexByte("([{", c) >= 0:
			depth++
		case depth > 0 && strings.IndexByte(")]}", c) >= 0:
			depth--
		case depth == 0 && (c == ',' || c == ')') && n == 0:
			return strings.TrimSpace(src[start:k]), true
		case depth == 0 && c == ',':
			n, start = n-1, k+1
		case depth == 0 && c == ')':
			return "", true
		}
	}
	return "", false
}

// envCallEnd returns the end of a call whose callee ends at i, past its ), or
// -1 when its arguments may not scan.
func envCallEnd(src string, i int) int {
	open := envSkipForward(src, i)
	for open < len(src) && src[open] == ')' { // (0, m.getVars)()
		open = envSkipForward(src, open+1)
	}
	if open+1 < len(src) && src[open] == '?' && src[open+1] == '.' { // getEnv?.()
		open = envSkipForward(src, open+2)
	}
	if open >= len(src) || src[open] != '(' {
		return -1
	}
	for k, depth := open+1, 0; k < min(len(src), open+envReach); k++ {
		switch c := src[k]; {
		case c == '"' || c == '\'':
			if k = envStringEnd(src, k, open+envReach); k < 0 {
				return -1
			}
		case c == '`' || c == '/':
			return -1
		case c == ')' && depth == 0:
			return k + 1
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			depth--
		}
	}
	return -1
}

// envComputedKey reports whether a bracket key at k is not a plain literal.
func envComputedKey(src string, k int) bool {
	if strings.HasPrefix(src[k:], "?.") {
		k = envSkipForward(src, k+2)
	}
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

// decodeEnvEscapes drops each line continuation inside a string, then decodes
// the identifier-byte or : escapes of each word that then spells process,
// constructor or a name, as in "A_\x42", or has only \u escapes. It passes use
// each continuation whose line it cannot read (envLineQuote), at its offset in
// the joined source, once for each text of the line: one that starts out of
// reach, at a line separator, which a string may hold, or in a comment that
// opens within reach before it.
func decodeEnvEscapes(src string, use func(string, int)) string {
	shellScanned.Add(uint64(2 * len(src)))
	var joined strings.Builder
	last, quote, prev, open := 0, byte(0), 0, false
	for _, m := range envContinuationRE.FindAllStringIndex(src, -1) {
		lo := max(last, m[0]-envCommentReach)
		line := strings.LastIndexAny(src[lo:m[0]], "\n\r\u2028\u2029")
		sure := lo == last
		if line >= 0 {
			sure, lo, quote = src[lo+line] < 0x80, lo+line+1, 0
		}
		from := max(prev, lo-envCommentReach)
		c, e := strings.LastIndex(src[from:lo], "/*"), strings.LastIndex(src[from:lo], "*/")
		open, prev = c > e, lo
		shellScanned.Add(uint64(m[0] - from))
		var escaped, known bool
		if quote, escaped, known = envLineQuote(src[lo:m[0]], quote); !sure || !known || open {
			use(`\<newline>`, joined.Len()+m[0]-last)
		}
		if quote == 0 || escaped || line < 0 && lo != last {
			joined.WriteString(src[last:m[1]])
		} else {
			joined.WriteString(src[last:m[0]])
		}
		last = m[1]
	}
	joined.WriteString(src[last:])
	return envEscapedRE.ReplaceAllStringFunc(joined.String(), func(word string) string {
		if decoded := envEscapeRE.ReplaceAllStringFunc(word, func(escape string) string {
			code, base := strings.TrimLeft(escape[1:], "ux"), 16+8*strings.IndexAny(escape[1:2], "ux")
			r, err := strconv.ParseUint(strings.Trim(code, "{}"), base, 32)
			if err != nil {
				r = uint64(code[0]) // an identity escape
			}
			if r < 128 && (isEnvIdentByte(byte(r)) || r == ':') {
				return string(rune(r))
			}
			return escape
		}); strings.Contains(strings.ToLower(decoded), "process") || strings.Contains(decoded, "constructor") || envShapeRE.MatchString(decoded) || strings.Count(word, `\`) == strings.Count(word, `\u`) {
			return decoded
		}
		return word
	})
}

// envLineQuote returns the quote of the string that line, starting inside a
// string of quote (or 0), leaves open, and whether its last byte escapes the
// next. It reports false when it cannot tell: on a / that may start a regular
// expression, on a /* or */ that may open or close a comment across lines, or
// on a template or a placeholder, which may span lines.
func envLineQuote(line string, quote byte) (byte, bool, bool) {
	sure := !strings.Contains(line, "/*") && !strings.Contains(line, "*/")
	for i := 0; i < len(line); i++ {
		c := line[i]
		sure = sure && c != '`' && !strings.HasPrefix(line[i:], "${")
		switch {
		case quote != 0 && c == '\\':
			if i++; i == len(line) {
				return quote, true, sure
			}
		case quote != 0 && c == quote:
			quote = 0
		case quote != 0:
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case strings.HasPrefix(line[i:], "//"):
			return 0, false, sure
		case strings.HasPrefix(line[i:], "/*"):
			end := strings.Index(line[i+2:], "*/")
			if end < 0 {
				return 0, false, sure
			}
			i += end + 3
		case c == '/':
			sure = false
		}
	}
	return quote, false, sure
}

// envWindows returns the bounds of a window of src around each needle: from
// the start of the identifier that holds it, one byte earlier, to after bytes
// past it. Windows that overlap merge, so no match is read twice.
func envWindows(src, needle string, after int) [][2]int {
	var windows [][2]int
	from, to := 0, -1
	for i := 0; ; {
		j := strings.Index(src[i:], needle)
		if j < 0 {
			break
		}
		at := i + j
		i = max(at+len(needle), envIdentAfter(src, at))
		if start := max(0, envIdentBefore(src, at)-1); start > to {
			if to >= 0 {
				windows = append(windows, [2]int{from, to})
			}
			from = start
		}
		to = min(len(src), i+after)
	}
	if to >= 0 {
		windows = append(windows, [2]int{from, to})
	}
	return windows
}

// envToken returns the last or first token of text, without trailing digits.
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

// envLookup is a bracket key that resolves through the strings assigned to a
// constant or to a member of a const object literal.
type envLookup struct {
	constant, property, object, key string
	at                              int
}

// envEnumerators read every name of the object they are given.
var envEnumerators = []string{"Object.keys(", "Object.entries(", "Object.values(", "Object.getOwnPropertyNames(", "Object.getOwnPropertyDescriptors("}

// ParseBundleEnv returns the inventory entries of JavaScript source src. It
// detects env reads in honest bundler output. A bundle written to hide reads
// (names split or encoded, prototype poisoning, internal bindings, code run
// through a REPL or child process) is out of scope: the runtime allowlist is
// the control for that.
func ParseBundleEnv(src string) []EnvInventoryEntry {
	entries, _, _ := parseBundleEnv(src, nil)
	return entries
}

// parseBundleEnv also returns the bytes it walked (shellScanned), linear in
// src, and the first load that envASTScan refuses. files names each file of
// src, which envFileSeparator ends.
func parseBundleEnv(src string, files []string) ([]EnvInventoryEntry, int, string) {
	walked := shellScanned.Load()
	names, families, dynamic := map[string]bool{}, envUses{}, envUses{}
	add := func(name string, direct bool) bool {
		if shellScanned.Add(uint64(len(name))); direct || envShapeRE.MatchString(name) {
			names[name] = true
			return true
		}
		return false
	}
	aliases := map[string]bool{}
	use, continued := dynamic.add, envUses{}
	decoded := decodeEnvEscapes(envSpaces.Replace(src), continued.add)
	src = envLineEnds.Replace(decoded)
	for _, at := range continued[`\<newline>`] {
		use(`\<newline>`, min(at, len(src))) // escapes decoded after it
	}
	shellScanned.Add(uint64(2 * len(src))) // the line ends and envEvalRE
	envRoutes(src, use)
	envProcessKeys(src, "ocess", dynamic, aliases)
	envProcessKeys(src, "OCESS", dynamic, aliases)
	envProcessKeys(src, "lobal", dynamic, aliases)
	envAliasKeys(src, aliases, dynamic)
	reads, keys, lookups, load := envASTScan(decoded, files, add, families, dynamic)
	for _, receiver := range append(findEnvReceivers(src, aliases), reads...) {
		if receiver.escape != "" {
			dynamic.add(receiver.escape, receiver.start)
			continue
		}
		start, end, direct, text := receiver.start, receiver.end, receiver.direct, receiver.text
		beforeEnd := envSkipBack(src, start)
		if (text[0] == '#' || receiver.member) && beforeEnd > 0 && src[beforeEnd-1] == '.' { // this.#p reads as #p, opts.vars as vars
			b := envSkipBack(src, beforeEnd-1)
			if b > 0 && src[b-1] == '?' { // this?.#p
				b = envSkipBack(src, b-1)
			}
			i, open := b, 0
			if b > 0 && src[b-1] == ')' { // (this).#p
				i = envSkipBack(src, b-1)
				open = envSkipBack(src, envIdentBefore(src, i))
			}
			if j := envIdentBefore(src, i); j < i && i == b {
				beforeEnd = envSkipBack(src, j)
			} else if j < i && open > 0 && src[open-1] == '(' {
				beforeEnd = envSkipBack(src, open-1)
			}
		}
		before := src[max(0, beforeEnd-420):beforeEnd]
		if beforeEnd <= 420 {
			before = ";" + before
		}
		next := envSkipForward(src, end)
		rest := src[next:min(len(src), next+envKeyLimit+80)]
		shellScanned.Add(uint64(len(before) + len(rest)))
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
				dynamic.add("in "+text, start)
				handled = true
			}
		}
		for _, enumerate := range envEnumerators {
			if strings.HasSuffix(before, enumerate) {
				dynamic.add(enumerate+text+")", start)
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
				// process.env.hasOwnProperty(name) reads no name of its own,
				// and process.env.Aé or A\u00e9 a name that goes on past A.
				if stop < len(after) && (after[stop] >= 0x80 || after[stop] == '\\') {
					if direct || receiver.positional {
						dynamic.add(text+"[...]", start)
					}
					continue
				} else if strings.HasPrefix(envSkipForwardText(after[stop:]), "(") || strings.Contains(envProtoNames, " "+after[:stop]+" ") {
					if direct || receiver.positional {
						dynamic.add(text+"."+after[:stop], start)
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
					dynamic.add(text+"[...]", start)
				}
				continue
			}
			// A constant key resolves through its binding (envASTScan).
			if key, ok := keys[next+len(rest)-len(after)+closing-len(strings.TrimLeft(after[1:closing], " \t\n"))]; ok && add(key, false) {
				continue
			}
			if lookup, ok := parseEnvKey(strings.TrimSpace(after[1:closing]), start, direct, direct || receiver.positional, add, families, dynamic); ok {
				lookups = append(lookups, lookup)
			}
			continue
		}
		// const { A, B: b } = process.env reads A and B. It fails closed when the
		// pattern may not parse, or when its value is not thrown away.
		body, ok := strings.CutSuffix(strings.TrimRight(strings.TrimSuffix(before, "="), " \t\r\n"), "}")
		if open := strings.LastIndexAny(body, "{}"); ok && strings.HasSuffix(before, "=") && open >= 0 && body[open] == '{' {
			handled = true
			pattern, _, sure := envStripComments(body[open+1:])
			_, c, line := envStripComments(body[strings.LastIndexByte(body[:open], '\n')+1:open] + "\n")
			sure = sure && line && c < 0 && strings.LastIndex(body[:open], "/*") <= strings.LastIndex(body[:open], "*/")
			for n, parts := 0, strings.Split(pattern, ","); n < len(parts) && sure; n++ {
				key, _, _ := strings.Cut(parts[n], ":")
				key, _, _ = strings.Cut(key, "=")
				if key = strings.TrimSpace(key); envNameRE.MatchString(key) {
					add(key, direct)
				} else if direct && (key != "" || n < len(parts)-1) {
					dynamic.add("{...} = "+text, start)
				}
			}
			p := envSkipBack(body, open)
			word, end := body[envIdentBefore(body, p):p], envSkipForwardText(rest)
			if p > 0 && body[p-1] == '(' && strings.HasPrefix(end, ")") {
				p, end = envSkipBack(body, p-1), envSkipForwardText(end[1:])
			}
			if !sure || direct && !strings.Contains(" const let var ", " "+word+" ") && (p == 0 || strings.IndexByte(";{}", body[p-1]) < 0 || end != "" && strings.IndexByte(";,}", end[0]) < 0) {
				dynamic.add("{...} = "+text+" "+envToken(rest, true), start)
			}
		}
		// typeof process.env, or a comparison of it, reads no variable.
		compared := strings.HasPrefix(rest, "==") || strings.HasPrefix(rest, "!=") || strings.HasSuffix(before, "==") || strings.HasSuffix(before, "!=")
		switch prev := envToken(before, false); {
		case handled || direct && (prev == "typeof" || compared):
		case direct:
			dynamic.add(strings.TrimSpace(prev+" "+text+" "+envToken(rest, true)), start)
		case receiver.positional:
			dynamic.add(text, start)
		}
	}
	if len(lookups) > 0 {
		index, resolved := indexEnvAssignments(src, lookups), map[string]bool{}
		for _, lookup := range lookups {
			from := lookup.constant + "{" + lookup.object + "." + lookup.property
			added, done := resolved[from]
			for values, ok := index.resolve(lookup); ok && !done && len(values) > 0; values = values[1:] {
				added = add(values[0], false) || added
			}
			if resolved[from] = added; !added {
				dynamic.add(lookup.key, lookup.at)
			}
		}
	}
	for _, bounds := range envWindows(src, "nv", 300) {
		window := src[bounds[0]:bounds[1]]
		shellScanned.Add(uint64(len(window)))
		for _, at := range envHelperConcatRE.FindAllStringSubmatchIndex(window, -1) {
			m := envSubmatches(window, at)
			envFamilyKey(firstGroup(m)+"*", strings.TrimLeft(m[0], " \t\r\n;,(=")+" ...)", bounds[0]+at[0], families, dynamic)
		}
		for _, at := range envHelperRE.FindAllStringSubmatchIndex(window, -1) {
			m := envSubmatches(window, at)
			if envPlaceholder.MatchString(m[3]) {
				call := m[0][strings.IndexFunc(m[0], func(r rune) bool { return r < 128 && isEnvIdentByte(byte(r)) }):]
				envFamilyKey(envPlaceholder.ReplaceAllString(m[3], "*"), envTrailingDigits.ReplaceAllString(call, "$1")+")", bounds[0]+at[0], families, dynamic)
				continue
			}
			if name := firstGroup(m); envShapeRE.MatchString(name) {
				names[name] = true
			}
		}
	}
	for _, bounds := range envWindows(src, "Section", 200) {
		window := src[bounds[0]:bounds[1]]
		shellScanned.Add(uint64(len(window)))
		for _, m := range envPromptSectionRE.FindAllStringSubmatch(window, -1) {
			names["GEMINI_PROMPT_"+strings.ToUpper(m[1])] = true
		}
	}
	var entries []EnvInventoryEntry
	for name := range names {
		entries = append(entries, EnvInventoryEntry{Kind: "name", Key: name, Class: envClassUnclassified})
	}
	for kind, uses := range map[string]envUses{"family": families, "dynamic": dynamic} {
		for key, sites := range uses {
			contexts := envContexts(src, sites)
			sum := sha256.Sum256([]byte(strings.Join(contexts, "\n")))
			entry := EnvInventoryEntry{Kind: kind, Key: key, Class: envClassUnclassified, Context: hex.EncodeToString(sum[:6])}
			if kind == "dynamic" {
				entry.Count = len(contexts)
			}
			entries = append(entries, entry)
			shellScanned.Add(uint64(len(sites) * 2 * envContextReach))
		}
	}
	slices.SortFunc(entries, compareEnvEntries)
	return entries, int(shellScanned.Load() - walked), load
}

// envRoutes passes use each way to run code from a string that envEvalRE
// finds, each prototype write that envProtoWrites finds, and each constructor
// token: a constructor of a function runs one. Only a class constructor(...) {
// definition, and a read of .name or one that is compared, as in
// x.constructor === Object, reads no constructor. Only a call of one plain
// literal, require.resolve of one, typeof, a function named require and prose
// load no module.
func envRoutes(src string, use func(string, int)) {
	envProtoWrites(src, use)
	for _, m := range envFindAll(envEvalRE, src, envEvalPieces) {
		g := 2
		for m[g] < 0 {
			g += 2
		}
		word, k := src[m[g]:m[g+1]], envSkipForward(src, m[g+1])
		spec, literal := envLiteralArgument(src, k+1)
		p := envSkipBack(src, m[g])
		switch {
		case g == 4 && envFunctionRE.MatchString(src[m[1]:min(len(src), m[1]+envReach)]):
		case g == 6 && (m[6] > 0 && src[m[6]-1] == '.' || k < len(src) && src[k] != '(' && src[k] != '/'):
			// A method named import, or a static import.
		case g == 6 && literal && (strings.HasPrefix(spec, "node:") || !strings.Contains(spec, ":") && !strings.HasPrefix(spec, "/")):
			// An import of a relative, node: or bare module, not data:, file: or /.
		case g == 8:
			ws := strings.TrimLeft(src[m[g+1]:], " \t\r\n")
			open, before := len(src)-len(ws), src[envIdentBefore(src, p):p]
			if strings.HasSuffix(word, "require") && strings.HasPrefix(ws, ".resolve(") {
				open += 8
			}
			if literal = open < len(src) && src[open] == '('; literal {
				_, literal = envLiteralArgument(src, open+1)
			}
			if !literal && (before != "typeof" || strings.HasPrefix(src[envSkipForward(src, open):], "(")) && before != "function" && !(ws != "" && isEnvIdentByte(ws[0]) && !strings.ContainsAny(src[m[g+1]:open], "\r\n")) {
				use("require(...)", m[0])
			}
		case g == 10:
			use("prototype written", m[0])
		case g == 12:
			use("constructor(...)", m[0])
		default:
			use(word+"(...)", m[0])
		}
	}
	for i := 0; ; {
		j := strings.Index(src[i:], "constructor")
		if j < 0 {
			return
		}
		at, stop := i+j, i+j+len("constructor")
		if i = stop; at > 0 && isEnvIdentByte(src[at-1]) || stop < len(src) && isEnvIdentByte(src[stop]) {
			continue
		}
		quoted := at > 0 && stop < len(src) && strings.IndexByte("\"'`", src[at-1]) >= 0 && src[stop] == src[at-1]
		if quoted {
			at, stop = at-1, stop+1
		}
		k, p := envSkipForward(src, stop), envSkipBack(src, at)
		next, prev := src[k:min(len(src), k+2)], src[max(0, p-2):p]
		name := envSkipForward(src, k+len(next)-len(strings.TrimLeft(next, "?.")))
		switch {
		case strings.HasPrefix(next, ".") || next == "?.":
			if src[name:envIdentAfter(src, name)] == "name" {
				continue
			}
		case next == "==" || next == "!=" || prev == "==" || prev == "!=" || src[envIdentBefore(src, p):p] == "case":
			continue
		case !quoted && strings.HasPrefix(next, "(") && !strings.HasSuffix(prev, "."):
			if end, _ := envClose(src, k, envCommentReach); end >= 0 && strings.HasPrefix(src[envSkipForward(src, end):], "{") {
				continue
			}
		}
		use("constructor(...)", at)
	}
}

// envProtoWrites passes use each write to a member of a prototype that
// process may read: any member of Object's, EventEmitter's or an events
// module's, or one read through getPrototypeOf or __proto__, and one of
// process's own or __proto__ of any other; and each EventEmitter prototype
// that leaves, to be written elsewhere.
func envProtoWrites(src string, use func(string, int)) {
	for _, m := range envFindAll(envProtoRE, src, envProtoPieces) {
		k, risky := m[1], m[2] >= 0 || m[4] >= 0 || envRiskyRE.MatchString(src[max(0, m[0]-envReach):m[0]])
		if m[2] >= 0 {
			if k, _ = envClose(src, m[3]-1, envReach); k < 0 {
				use("prototype written", m[0])
				continue
			}
		}
		k = envSkipForward(src, k)
		name, after := "", envIdentAfter(src, envSkipForward(src, k+1))
		switch {
		case k < len(src) && src[k] == '.':
			name = src[envSkipForward(src, k+1):after]
		case k < len(src) && src[k] == '[':
			after = k + 1 + strings.IndexByte(src[k+1:min(len(src), k+envKeyLimit)], ']')
			if key := strings.TrimSpace(src[k+1 : max(k+1, after)]); after > k && envQuotedRE.MatchString(key) {
				name = key[1 : len(key)-1]
			}
			after++
		case risky && m[2] < 0 && m[4] < 0 && !strings.HasSuffix(src[:m[0]], "Object"):
			use("prototype written", m[0]) // an EventEmitter's that leaves
			continue
		default:
			continue
		}
		if envWrite(src, envSkipForward(src, after)) > 0 && (risky || name == "__proto__" || name != "" && strings.Contains(envProcessMembers+envChainers, " "+name+" ")) {
			use("prototype written", m[0])
		}
	}
}

// envClose returns the end of the parenthesis that opens at open, or -1 when it
// does not close within reach or holds a template, comment or regexp, and
// the first comma between its arguments, or 0.
func envClose(src string, open, reach int) (int, int) {
	comma := 0
	for depth, k := 0, open; k < min(len(src), open+reach); k++ {
		shellScanned.Add(1)
		switch c := src[k]; {
		case c == '"' || c == '\'':
			if k = envStringEnd(src, k, open+reach); k < 0 {
				return -1, comma
			}
		case c == '`' || c == '/':
			return -1, comma
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth == 0 {
				return k + 1, comma
			}
		case c == ',' && depth == 1 && comma == 0:
			comma = k
		}
	}
	return -1, comma
}

func envSkipForwardText(text string) string { return text[envSkipForward(text, 0):] }

// parseEnvKey adds the entry of a bracket key, or returns its lookup.
func parseEnvKey(key string, at int, direct, strict bool, add func(string, bool) bool, families, dynamic envUses) (envLookup, bool) {
	if m := envQuotedRE.FindStringSubmatch(key); m != nil {
		if !add(firstGroup(m), direct) && strict {
			dynamic.add(key, at)
		}
		return envLookup{}, false
	}
	lookup := envLookup{key: envTrailingDigits.ReplaceAllString(strings.ReplaceAll(key, "\t", " "), "$1"), at: at}
	if m := envConcatRE.FindStringSubmatch(key); m != nil {
		envFamilyKey(firstGroup(m)+"*", lookup.key, at, families, dynamic)
		return envLookup{}, false
	}
	if m := envTemplateRE.FindStringSubmatch(key); m != nil && envPlaceholder.MatchString(m[1]) {
		envFamilyKey(envPlaceholder.ReplaceAllString(m[1], "*"), lookup.key, at, families, dynamic)
		return envLookup{}, false
	}
	// A constant-named key resolves through its assignments, obj.name through
	// the const object literal obj. Any other key is dynamic.
	if envShapeRE.MatchString(key) && strings.ToUpper(key) == key {
		lookup.constant = key
	}
	if envMemberRE.MatchString(key) {
		lookup.object, lookup.property, _ = strings.Cut(key, ".")
	}
	if lookup.constant == "" && lookup.property == "" {
		dynamic.add(lookup.key, at)
		return envLookup{}, false
	}
	return lookup, true
}

// envFamilyKey adds a family, or a dynamic key for one such as `${a}_${b}`.
func envFamilyKey(family, key string, at int, families, dynamic envUses) {
	if strings.Trim(family, "*_") != "" {
		families.add(family, at)
	} else {
		dynamic.add(key, at)
	}
}

// envSubmatches returns the text of each group of a match by index, with ""
// for a group that did not take part.
func envSubmatches(text string, at []int) []string {
	groups := make([]string, len(at)/2)
	for i := range groups {
		if at[2*i] >= 0 {
			groups[i] = text[at[2*i]:at[2*i+1]]
		}
	}
	return groups
}

// The context of a use is the envContextBefore tokens before it and the
// envContextAfter tokens from it on, read within envContextReach bytes.
const (
	envContextReach  = 400
	envContextBefore = 6
	envContextAfter  = 14
)

// envContexts returns the distinct contexts of the uses at sites, sorted.
// The bundle repeats a chunk in near copies, and their uses share a context,
// so a new copy changes neither the count nor the fingerprint of an entry.
// Code that changes around a use, or a new use, changes them.
func envContexts(src string, sites []int) []string {
	contexts, known := make([]string, 0, len(sites)), map[[2]string]bool{}
	for _, at := range sites {
		window := [2]string{src[max(0, at-envContextReach):at], src[at:min(len(src), at+envContextReach)]}
		if known[window] { // the same text reads the same
			continue
		}
		known[window] = true
		before, after := envContextTokens(window[0]), envContextTokens(window[1])
		// The source starts and ends as a file separator does, so the first
		// and the last file read like a copy of either in between.
		if at < envContextReach {
			before = append(slices.Repeat([]string{";"}, envContextBefore), before...)
		}
		if at+envContextReach > len(src) {
			after = append(after, slices.Repeat([]string{";"}, envContextAfter)...)
		}
		before = before[max(0, len(before)-envContextBefore):]
		after = after[:min(len(after), envContextAfter)]
		contexts = append(contexts, strings.Join(before, " ")+" | "+strings.Join(after, " "))
	}
	slices.Sort(contexts)
	return slices.Compact(contexts)
}

// envJSWords are the short keywords that envContextTokens keeps.
const envJSWords = " as do if in of "

// envContextTokens splits text into tokens without spaces or comments. A
// minifier renames locals between versions, so an identifier loses its
// trailing digits, one of two bytes or less becomes "_", and a number
// becomes "0". A string keeps its text.
func envContextTokens(text string) []string {
	var tokens []string
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case isEnvSpace(c):
			i++
		case strings.HasPrefix(text[i:], "//"):
			if end := strings.IndexByte(text[i:], '\n'); end >= 0 {
				i += end
			} else {
				i = len(text)
			}
		case strings.HasPrefix(text[i:], "/*"):
			if end := strings.Index(text[i+2:], "*/"); end >= 0 {
				i += end + 4
			} else {
				i = len(text)
			}
		case c == '"' || c == '\'' || c == '`':
			end := i + 1
			for end < len(text) && text[end] != c && (c == '`' || text[end] != '\n') {
				if text[end] == '\\' {
					end++
				}
				end++
			}
			tokens, i = append(tokens, text[i:min(len(text), end+1)]), min(len(text), end+1)
		case isEnvIdentByte(c):
			end := envIdentAfter(text, i)
			word := text[i:end]
			switch trimmed := strings.TrimRight(word, "0123456789"); {
			case isEnvDigit(c):
				word = "0"
			case len(trimmed) <= 2 && !strings.Contains(envJSWords, " "+trimmed+" "):
				word = "_"
			default:
				word = trimmed
			}
			tokens, i = append(tokens, word), end
		default:
			tokens, i = append(tokens, text[i:i+1]), i+1
		}
	}
	return tokens
}

// envAssignments holds the strings assigned to each name, and other writes.
type envAssignments struct {
	values map[string][]string
	other  map[string]bool
}

// envUpdates assign a value that is not a string literal.
var envUpdates = []string{"+=", "-=", "*=", "/=", "%=", "**=", "<<=", ">>=", ">>>=", "&=", "|=", "^=", "&&=", "||=", "??=", "++", "--"}

// indexEnvAssignments reads src once for the strings assigned to each NAME
// that lookups want, and the members of each const obj = {...} under {obj.name.
// Any other write marks NAME or obj other, as does any use of obj but a member.
func indexEnvAssignments(src string, lookups []envLookup) envAssignments {
	want := map[string]bool{}
	for _, lookup := range lookups {
		want[lookup.constant], want["{"+lookup.object] = true, true
	}
	index, run := envAssignments{values: map[string][]string{}, other: map[string]bool{}}, [4]int{}
	for i := 0; i < len(src); {
		start := i
		if i = envIdentAfter(src, i); i == start {
			i++
			continue
		}
		name := src[start:i]
		// A name after a dot is a member, and after ... a rest element.
		if start > 0 && src[start-1] == '.' && !strings.HasSuffix(src[:start], "...") || !want[name] && !want["{"+name] {
			continue
		}
		k := envSkipForward(src, i)
		op, v := src[k:min(len(src), k+4)], envSkipForward(src, k+1)
		// A function, generator or class binds the name too.
		q := envSkipBack(src, start)
		p := envSkipBack(src, len(strings.TrimRight(src[:q], "*")))
		update := slices.ContainsFunc(envUpdates, func(u string) bool { return strings.HasPrefix(op, u) }) || q > 1 && (src[q-2:q] == "++" || src[q-2:q] == "--") || slices.Contains([]string{"function", "class", "delete"}, src[envIdentBefore(src, p):p])
		assign := strings.HasPrefix(op, "=") && !strings.HasPrefix(op, "==") && !strings.HasPrefix(op, "=>")
		if key := "{" + name; want[key] {
			switch member := envIdentAfter(src, v); {
			case assign && v < len(src) && src[v] == '{' && strings.HasSuffix(src[max(0, start-6):start], "const "):
				index.other[key] = index.other[key] || !index.addMembers(src, key, v)
			case !update && strings.HasPrefix(op, ".") && member > v && !envBinds(src, member, &run) && !envCalled(src, member):
			default:
				index.other[key] = true
			}
		}
		if want[name] {
			if value, end := envLiteral(src, v); assign && end > 0 && !envBinds(src, end, &run) {
				index.values[name] = append(index.values[name], value)
			} else if update || assign || envBinds(src, i, &run) {
				index.other[name] = true
			}
		}
	}
	return index
}

// addMembers adds the literal members of the object at open under key. It
// reports false when the object is not a whole operand, as in { k: "A" }[q],
// on a member that may define any name, such as a shorthand, computed,
// __proto__ or repeated member, and on a value with a / or a backquote.
func (index envAssignments) addMembers(src, key string, open int) bool {
	seen := map[string]bool{}
	for i := envSkipForward(src, open+1); i < len(src) && src[i] != '}'; i = envSkipForward(src, i+1) {
		end := envIdentAfter(src, i)
		member := key + "." + src[i:end]
		if colon := envSkipForward(src, end); end == i || colon >= len(src) || src[colon] != ':' || seen[member] || src[i:end] == "__proto__" {
			return false
		} else if value, stop := envLiteral(src, envSkipForward(src, colon+1)); stop > 0 {
			index.values[member] = append(index.values[member], value)
		} else {
			index.other[member] = true
		}
		seen[member] = true
		for depth := 0; i < len(src) && (depth > 0 || src[i] != ',' && src[i] != '}'); i++ {
			if c := src[i]; c == '/' || c == '`' {
				return false
			} else if c == '"' || c == '\'' {
				if i = envStringEnd(src, i, len(src)); i < 0 {
					return false
				}
			} else if strings.IndexByte("([{", c) >= 0 {
				depth++
			} else if strings.IndexByte(")]}", c) >= 0 {
				depth--
			}
		}
		if i >= len(src) || src[i] == '}' {
			return i < len(src) && envOperandEnds(src, i+1)
		}
	}
	return true
}

// envCalled reports whether a call follows i, as in obj.f?.() or
// ((obj.f) /* c */)(), skipping each ), ?., space and comment.
func envCalled(src string, i int) bool {
	next := src[i:min(len(src), i+envCommentReach)]
	for last := ""; last != next; {
		last, next = next, strings.TrimPrefix(strings.TrimLeft(envSkipForwardText(next), ")"), "?.")
	}
	return next != "" && strings.IndexByte("(`", next[0]) >= 0
}

// envStringEnd returns where the string at k closes before limit, or -1.
func envStringEnd(src string, k, limit int) int {
	for j := k + 1; j < min(len(src), limit); j++ {
		if src[j] == '\\' {
			j++
		} else if src[j] == src[k] {
			return j
		}
	}
	return -1
}

// envLiteral returns the string literal at v, and its end, if a whole operand.
func envLiteral(src string, v int) (string, int) {
	stop := v + 1
	for stop < len(src) && isEnvIdentByte(src[stop]) && src[stop] != '$' {
		stop++
	}
	if v >= len(src) || src[v] != '"' && src[v] != '\'' || stop == v+1 || stop >= len(src) || src[stop] != src[v] || isEnvDigit(src[v+1]) || !envOperandEnds(src, stop+1) {
		return "", 0
	}
	return src[v+1 : stop], stop + 1
}

// envOperandEnds reports whether what follows from ends the expression.
func envOperandEnds(src string, from int) bool {
	k := envSkipForward(src, from)
	word := src[k:envIdentAfter(src, k)]
	return k >= len(src) || strings.IndexByte(",;})]", src[k]) >= 0 || word != "" && word != "in" && word != "instanceof" && strings.Contains(src[from:k], "\n")
}

// envExpressionWords, every reserved word but this and super, come before an
// expression or a statement: else [KEY] = q is a pattern.
const envExpressionWords = " await break case catch class const continue debugger default delete do else enum export extends false finally for function if implements import in instanceof interface let new null of package private protected public return static switch throw true try typeof var void while with yield "

// envBinds reports whether the name or literal that ends at i is bound or
// written: the token after it, or after each group it closes, is an assignment,
// an update, =>, of, from, in, or a body after a ). It fails closed past
// envReach bytes, and on a regular expression, a placeholder or a long comment.
// run keeps the last list of names walked, and the } after it, to walk it once.
func envBinds(src string, i int, run *[4]int) bool {
	atEnd, b, cut, steps := true, i, max(0, i-envReach), 0
	for b > cut && (isEnvIdentByte(src[b-1]) || src[b-1] == '.') {
		b--
	}
	b = envSkipBack(src, b)
	if p := envSkipBack(src, max(0, b-1)); b > 0 && src[b-1] == '[' && p > 0 && (src[p-1] == ']' || isEnvIdentByte(src[p-1]) && !strings.Contains(envExpressionWords, " "+src[envIdentBefore(src, p):p]+" ")) {
		return false
	}
	l := b
	for ; l > 0 && (isEnvIdentByte(src[l-1]) || strings.IndexByte(", \t\r\n", src[l-1]) >= 0); steps++ {
		if l--; l > run[0] && l <= run[1] {
			l = run[0]
		}
	}
	if run[0], run[1] = l, b; i < run[2] || i > run[3] {
		run[2], run[3] = i, len(src)
		if c := strings.IndexByte(src[i:], '}'); c >= 0 {
			run[3] = i + c
		}
		steps += run[3] - i
	}
	if shellScanned.Add(uint64(i - b + steps + envReach)); b == cut && cut > 0 {
		return true
	}
	// The name after as in an import or export list is not the other file's.
	alias := src[envIdentBefore(src, b):b] == "as"
	if p := envSkipBack(src, max(0, l-1)); l > 0 && src[l-1] == '{' && strings.HasSuffix(src[:p], "export") {
		return alias
	} else if l > 0 && src[l-1] == '{' && strings.HasSuffix(src[:p], "import") {
		return alias || !envBundleImportRE.MatchString(src[run[3]:])
	}
	if slices.Contains([]string{"const", "let", "var"}, src[envIdentBefore(src, b):b]) {
		b = envSkipBack(src, envIdentBefore(src, b))
	}
	forHead := b > 0 && src[b-1] == '(' && strings.HasSuffix(src[:envSkipBack(src, b-1)], "for")
	for k, depth := envSkipForward(src, i), 0; k < len(src); k = envSkipForward(src, k) {
		c, op, word := src[k], src[k:min(len(src), k+4)], src[k:envIdentAfter(src, k)]
		switch {
		case k >= i+envReach:
			return true
		case atEnd && (strings.HasPrefix(op, "=") && !strings.HasPrefix(op, "==") || word == "of" || word == "from" || word == "in" && (forHead || k > envSkipForward(src, i)) || slices.ContainsFunc(envUpdates, func(u string) bool { return strings.HasPrefix(op, u) })):
			return true
		case strings.HasPrefix(op, "/*") || strings.HasPrefix(op, "//"):
			return true
		case atEnd && strings.IndexByte(",)]}", c) < 0, c == ';' && depth == 0:
			return false
		case c == '\\' || c == '/':
			// A regular expression may hide where a group or statement ends.
			return true
		case c == '"' || c == '\'' || c == '`':
			// A template with a placeholder may hold any code.
			end := envStringEnd(src, k, i+envReach)
			if end < 0 || c == '`' && strings.Contains(src[k:end], "${") {
				return true
			}
			k = end
		case strings.IndexByte("([{", c) >= 0:
			depth++
		case strings.IndexByte(")]}", c) >= 0 && depth > 0:
			depth--
		case strings.IndexByte(")]}", c) >= 0:
			if n := envSkipForward(src, k+1); c == ')' && n < len(src) && src[n] == '{' {
				return true
			}
			atEnd = true
			k++
			continue
		}
		atEnd = false
		k += max(1, len(word))
	}
	return false
}

// resolve returns the names of lookup, and false on a write not a literal.
func (index envAssignments) resolve(lookup envLookup) ([]string, bool) {
	if key := "{" + lookup.object + "." + lookup.property; lookup.object != "" {
		return index.values[key], !index.other["{"+lookup.object] && !index.other[key]
	}
	return index.values[lookup.constant], !index.other[lookup.constant]
}

// compareEnvEntries orders names, then families, then dynamic entries.
func compareEnvEntries(a, b EnvInventoryEntry) int {
	kinds := []string{"name", "family", "dynamic"}
	return cmp.Or(slices.Index(kinds, a.Kind)-slices.Index(kinds, b.Kind), strings.Compare(a.Key, b.Key))
}

// ReadBundleEnv returns the entries of the .js, .mjs and .cjs files under dir,
// in any case. It fails on a symlink, a file that is not regular, any other
// file that is not data (envDataFile), a load of a data file (envDataLoad), or
// past envBundleFiles files or envBundleLimit bytes.
func ReadBundleEnv(dir string) ([]EnvInventoryEntry, error) {
	return readBundleEnv(dir, envBundleLimit, envBundleFiles)
}

// envDataExts are the extensions of the data files in the Gemini bundles from
// 0.69.0 to 0.72.0, which also hold THIRD_PARTY_NOTICES. envLoadableMagic
// marks a native addon, WebAssembly, a shared library, an executable or a
// script, which Node or the loader can run.
var (
	envDataExts      = []string{".json", ".md", ".mdx", ".mmd", ".toml", ".png", ".sb"}
	envLoadableMagic = []string{"\x7fELF", "\x00asm", "MZ", "#!", "\xfe\xed\xfa\xce", "\xfe\xed\xfa\xcf", "\xce\xfa\xed\xfe", "\xcf\xfa\xed\xfe", "\xca\xfe\xba\xbe"}
)

// envDataFile reports whether the file at path is data: its extension is one
// of envDataExts in lower case, or it is THIRD_PARTY_NOTICES, and its first
// four bytes are no envLoadableMagic. Any other file may run, such as a .node
// addon or a .ts file, and the scan reads only JavaScript.
func envDataFile(path string) (bool, error) {
	if !slices.Contains(envDataExts, filepath.Ext(path)) && filepath.Base(path) != "THIRD_PARTY_NOTICES" {
		return false, nil
	}
	parent, leaf, err := rootio.OpenParentDirectoryNoFollow(path)
	if err != nil {
		return false, err
	}
	defer parent.Close()
	file, err := rootio.OpenRegularFileAtNoFollow(parent, filepath.Base(leaf), "bundle")
	if err != nil {
		return false, err
	}
	defer file.Close()
	head := make([]byte, 4)
	n, err := io.ReadFull(file, head)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return false, err
	}
	return !slices.ContainsFunc(envLoadableMagic, func(magic string) bool { return strings.HasPrefix(string(head[:n]), magic) }), nil
}

// envLoadCallees end the names of the calls that load or run a file: require
// in any form, import(), fork, a Worker, spawn, execFile and dlopen.
var envLoadCallees = []string{"equire", "import", "fork", "Worker", "spawn", "spawnSync", "execFile", "execFileSync", "dlopen"}

// envDataLoad returns the first call in src that loads a file whose name ends
// in a data extension but .json, or THIRD_PARTY_NOTICES: Node runs such a file
// as JavaScript when it is required or forked, and the scan does not read it.
// The path is a string, or a template or an expression with one, in the
// arguments, such as a script that spawn hands node, or in the value that a
// variable that is the whole of the first argument is assigned. A path that
// names no data file in a string, such as a config path, stays a dynamic
// require(...) or import(...) entry. strict, for a file that does not parse,
// so that the syntax tree cannot check its loads (envLoadCheck), also takes a
// target in quotes that envJudge, from the file at file, refuses or holds, or
// one with an escape.
// envStrictAllowed reports whether envDataLoad may take a whole target of a
// load of kind in a file that does not parse: envJudge takes it, with a fork,
// Worker or dlopen path from the working directory, and holds none of it.
func envStrictAllowed(text string, kind byte, file string) bool {
	if kind == 'f' || kind == 'd' {
		file = ""
	}
	hold, ok := envJudge(text, true, kind, true, false, file, false)
	return ok && hold == ""
}

func envDataLoad(src string, strict bool, file string) string {
	bound := map[string]string{}
	for _, word := range envLoadCallees {
		for from := 0; ; {
			at := strings.Index(src[from:], word)
			if at < 0 {
				break
			}
			start, end := envIdentStart(src, from+at), from+at+len(word)
			from = end
			callee, open := src[start:end], envSkipSpace(src, end)
			if open == len(src) || src[open] != '(' || start > 0 && src[start-1] == '#' ||
				word == "import" && start > 0 && src[envSkipSpaceBack(src, start)-1] == '.' ||
				(word == "equire" && !strings.HasSuffix(strings.ToLower(callee), "require") || word != "equire" && strings.TrimLeft(callee, "$_") != word) {
				continue
			}
			args, close := envArguments(src, open)
			// createRequire(url)(path) loads path.
			if then := envSkipSpace(src, close); word == "equire" && then < len(src) && src[then] == '(' {
				callee += "(" + args + ")"
				args, _ = envArguments(src, then)
			}
			arg, second, _ := strings.Cut(args, ",")
			if word == "dlopen" {
				arg, _, _ = strings.Cut(second, ",")
			}
			kind := map[bool]byte{true: 'm'}[word == "equire" || word == "import"]
			trimmed := strings.TrimSpace(arg)
			m := envQuotedRE.FindStringSubmatch(trimmed)
			quoted := trimmed != "" && strings.IndexByte("\"'`", trimmed[0]) >= 0
			if envNamesData(args) || strict && quoted && (m == nil || !envStrictAllowed(firstGroup(m), cmp.Or(kind, envLoader(word)), file)) {
				return callee + "(" + args + ")"
			}
			arg, _, _ = strings.Cut(args, ",")
			if trimmed := strings.TrimSpace(arg); envNameRE.MatchString(strings.TrimPrefix(trimmed, "$")) {
				bound[trimmed] = callee + "(" + args + ")"
			}
		}
	}
	// A variable that a load takes is checked at each assignment to it.
	for from := 0; len(bound) > 0; {
		at := strings.IndexByte(src[from:], '=')
		if at < 0 {
			break
		}
		eq := from + at
		from = eq + 1
		if eq+1 < len(src) && (src[eq+1] == '=' || src[eq+1] == '>') {
			continue
		}
		last := envSkipSpaceBack(src, eq)
		start := envIdentStart(src, last)
		if start == last || start > 0 && (src[start-1] == '.' || src[start-1] == '#') {
			continue
		}
		value := src[eq+1 : min(len(src), eq+400)]
		if stop := strings.IndexAny(value, ";\n"); stop >= 0 {
			value = value[:stop]
		}
		if call, ok := bound[src[start:last]]; ok && envNamesData(value) {
			return call
		}
	}
	return ""
}

// envIdentStart returns where the JavaScript identifier that ends at end in
// src starts, or end if none does.
func envIdentStart(src string, end int) int {
	start := end
	for start > 0 && (src[start-1] == '_' || src[start-1] == '$' || src[start-1] >= '0' && src[start-1] <= '9' || src[start-1]|0x20 >= 'a' && src[start-1]|0x20 <= 'z') {
		start--
	}
	return start
}

// envSkipSpace returns where the first byte at or after at in src that is not
// a space is, and envSkipSpaceBack the end of the last before at, at most 64
// bytes away.
func envSkipSpace(src string, at int) int {
	window := src[at:min(len(src), at+64)]
	return at + len(window) - len(strings.TrimLeft(window, " \t\r\n"))
}

func envSkipSpaceBack(src string, at int) int {
	return max(0, at-64) + len(strings.TrimRight(src[max(0, at-64):at], " \t\r\n"))
}

// envArguments returns the arguments of the call whose open parenthesis is at
// open in src, to its close or for at most 400 bytes, and where they end.
func envArguments(src string, open int) (string, int) {
	text, depth, quote := src[open+1:min(len(src), open+401)], 0, byte(0)
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case quote != 0 && c == '\\':
			i++
		case quote != 0 && c == quote:
			quote = 0
		case quote != 0:
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '(' || c == '[' || c == '{':
			depth++
		case depth > 0 && (c == ')' || c == ']' || c == '}'):
			depth--
		case c == ')':
			return text[:i], open + i + 2
		}
	}
	return text, open + 1 + len(text)
}

// envNamesData reports whether a string in text, or a piece of a template
// between its substitutions, ends in a data extension but .json, in any case,
// or in THIRD_PARTY_NOTICES.
func envNamesData(text string) bool {
	for i := 0; i < len(text); i++ {
		quote := text[i]
		if quote != '"' && quote != '\'' && quote != '`' {
			continue
		}
		var piece strings.Builder
		for i++; i < len(text) && text[i] != quote; i++ {
			switch {
			case text[i] == '\\' && i+1 < len(text):
				i++
				piece.WriteByte(text[i])
			case quote == '`' && strings.HasPrefix(text[i:], "${"):
				if envDataName(piece.String()) {
					return true
				}
				piece.Reset()
				i += max(0, strings.IndexByte(text[i:], '}'))
			default:
				piece.WriteByte(text[i])
			}
		}
		if envDataName(piece.String()) {
			return true
		}
	}
	return false
}

// envDataName reports whether name ends in a data extension but .json, or is
// THIRD_PARTY_NOTICES.
func envDataName(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext != ".json" && slices.Contains(envDataExts, ext) || strings.HasSuffix(name, "THIRD_PARTY_NOTICES")
}

// envNestedPackage fails on a package.json in the bundle with exports or
// imports: a load of the package's own name or of a # name from a file under
// it would reach the file it maps, which may be data that Node runs as
// JavaScript. Its main maps only a load of the folder, which the check
// refuses, or of a name under node_modules, which the bundle may not hold.
func envNestedPackage(path string) error {
	if filepath.Base(path) != "package.json" {
		return nil
	}
	data, err := rootio.ReadFileNoFollow(path, "bundle", envInventoryLimit)
	if err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for _, key := range []string{"exports", "imports"} {
		if _, ok := keys[key]; ok {
			return fmt.Errorf("%s: %s maps a load to a file that Node may run unscanned", path, key)
		}
	}
	return nil
}

func readBundleEnv(dir string, byteLimit int64, fileLimit int) ([]EnvInventoryEntry, error) {
	var src strings.Builder
	var names []string
	files, read := 0, int64(0)
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.Type()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s: a symlink", path)
		case entry.IsDir() && entry.Name() == "node_modules":
			return fmt.Errorf("%s: a node_modules folder, whose package.json files may send a load of a module name anywhere", path)
		case entry.IsDir():
			return nil
		case !entry.Type().IsRegular():
			return fmt.Errorf("%s: not a regular file", path)
		case !slices.Contains([]string{".js", ".mjs", ".cjs"}, strings.ToLower(filepath.Ext(path))):
			if data, err := envDataFile(path); err != nil || !data {
				return cmp.Or(err, fmt.Errorf("%s: neither JavaScript nor a data file of the bundle, so Node may run it unscanned", path))
			}
			return envNestedPackage(path)
		}
		if files++; files > fileLimit {
			return fmt.Errorf("%s holds more than %d JavaScript files", dir, fileLimit)
		}
		data, err := rootio.ReadFileNoFollow(path, "bundle", max(0, byteLimit-read))
		if err != nil {
			return err
		}
		read += int64(len(data))
		if call := envDataLoad(string(data), false, ""); call != "" {
			return fmt.Errorf("%s: %s loads a data file, which Node may run unscanned", path, call)
		}
		rel, _ := filepath.Rel(dir, path)
		names = append(names, filepath.ToSlash(rel))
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
	entries, _, load := parseBundleEnv(src.String(), names)
	if load != "" {
		return nil, fmt.Errorf("%s/%s loads a file outside the bundle or one that need not be JavaScript, which Node may run unscanned", dir, load)
	}
	return entries, nil
}
