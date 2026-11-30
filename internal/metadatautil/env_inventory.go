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
	envShapeRE      = regexp.MustCompile(`^(?:_?[A-Z][A-Z0-9_]*|[a-z][a-z0-9]*(?:_[a-z0-9]+)+)$`)
	envQuotedRE     = regexp.MustCompile(`^(?:"([^"\\\n]+)"|'([^'\\\n]+)')$`)
	envTemplateRE   = regexp.MustCompile("^`([^`]*)`$")
	envPlaceholder  = regexp.MustCompile(`\$\{[^}]*\}`)
	envMemberRE     = regexp.MustCompile(`^[\w$]+(?:\.[\w$]+)*\.([\w$]+)$`)
	envAssignTailRE = regexp.MustCompile(`^\s*=\s*(?:"([A-Za-z_][A-Za-z0-9_]*)"|'([A-Za-z_][A-Za-z0-9_]*)')`)
	envPropTailRE   = regexp.MustCompile(`^\s*[=:]\s*(?:"([A-Za-z_][A-Za-z0-9_]*)"|'([A-Za-z_][A-Za-z0-9_]*)')`)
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
	envInRE            = regexp.MustCompile(`(?:"([^"\\\n]+)"|'([^'\\\n]+)')\s+in\s+$`)
	envHasOwnRE        = regexp.MustCompile(`hasOwn(?:Property\.call)?\(\s*$`)
	envHasOwnKeyRE     = regexp.MustCompile(`^\s*,\s*(?:"([^"\\\n]+)"|'([^'\\\n]+)')`)
	envMemberNameRE    = regexp.MustCompile(`^\s*\.([A-Za-z_][A-Za-z0-9_]*)`)
	envTrailingDigits  = regexp.MustCompile(`\b([A-Za-z_$]+)[0-9]+\b`)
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

// envReceiver is one read of process.env, or of an identifier named env,
// env2 or fooEnv that may alias it.
type envReceiver struct {
	start, end int
	direct     bool
}

func isEnvDigit(c byte) bool { return c >= '0' && c <= '9' }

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
			if start > 0 && src[start-1] == '.' {
				// process.env or process2.env, with no digits after env.
				digits := start - 1
				for digits > 0 && isEnvDigit(src[digits-1]) {
					digits--
				}
				begin := digits - len("process")
				if end == at+2 && begin >= 0 && src[begin:digits] == "process" && (begin == 0 || !isEnvIdentByte(src[begin-1]) && src[begin-1] != '.') {
					found = append(found, envReceiver{begin, end, true})
				}
				continue
			}
			if start > 0 && isEnvIdentByte(src[start-1]) {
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
		found = append(found, envReceiver{start, end, false})
	}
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
		begin := at
		for begin > 0 && isEnvIdentByte(src[begin-1]) {
			begin--
		}
		windows = append(windows, src[max(0, begin-1):min(len(src), at+after)])
	}
}

// envAssignedValues returns each string that src assigns to name, as in
// NAME = "VALUE", or with props also as name: "VALUE".
func envAssignedValues(src, name string, props bool) []string {
	var values []string
	for i := 0; ; {
		j := strings.Index(src[i:], name)
		if j < 0 {
			return values
		}
		at := i + j
		i = at + len(name)
		if at > 0 && (isEnvIdentByte(src[at-1]) || !props && src[at-1] == '.') {
			continue
		}
		tail := src[i:min(len(src), i+200)]
		re := envAssignTailRE
		if props {
			re = envPropTailRE
		}
		if m := re.FindStringSubmatch(tail); m != nil {
			values = append(values, firstGroup(m))
		}
	}
}

// ParseBundleEnv returns the inventory entries of JavaScript source src.
func ParseBundleEnv(src string) []EnvInventoryEntry {
	names := map[string]bool{}
	families := map[string]bool{}
	dynamic := map[string]bool{}
	add := func(name string, direct bool) {
		if direct || envShapeRE.MatchString(name) {
			names[name] = true
		}
	}
	cache := map[string][]string{}
	assigned := func(name string, props bool) []string {
		key := fmt.Sprint(props, name)
		if values, ok := cache[key]; ok {
			return values
		}
		cache[key] = envAssignedValues(src, name, props)
		return cache[key]
	}
	for _, receiver := range findEnvReceivers(src) {
		start, end, direct := receiver.start, receiver.end, receiver.direct
		before := src[max(0, start-420):start]
		trimmedBefore := strings.TrimRight(before, " \t\r\n")
		receiverText := envTrailingDigits.ReplaceAllString(src[start:end], "$1")
		if strings.HasSuffix(trimmedBefore, "in") {
			if m := envInRE.FindStringSubmatch(before); m != nil {
				add(firstGroup(m), direct)
			} else if m := envSomeInRE.FindStringSubmatch(trimmedBefore); m != nil && m[2] == m[3] {
				// ["A", "B"].some((name) => name in env)
				for _, name := range envListNameRE.FindAllStringSubmatch(m[1], -1) {
					add(firstGroup(name), direct)
				}
			} else if envInWordRE.MatchString(trimmedBefore) {
				// for (const key in env), or a computed key in env.
				dynamic["in "+receiverText] = true
			}
		}
		// Object.keys(env) and Object.entries(env) read every name.
		for _, enumerate := range []string{"Object.keys(", "Object.entries("} {
			if strings.HasSuffix(trimmedBefore, enumerate) {
				dynamic[enumerate+receiverText+")"] = true
			}
		}
		rest := src[end:min(len(src), end+200)]
		if strings.HasSuffix(trimmedBefore, "(") && envHasOwnRE.MatchString(before) {
			if m := envHasOwnKeyRE.FindStringSubmatch(rest); m != nil {
				add(firstGroup(m), direct)
			}
		}
		if m := envMemberNameRE.FindStringSubmatch(rest); m != nil {
			add(m[1], direct)
			continue
		}
		trimmed := strings.TrimLeft(rest, " \t")
		if strings.HasPrefix(trimmed, "[") {
			closing := strings.IndexAny(trimmed, "]\n")
			if closing < 0 || trimmed[closing] != ']' || closing > 121 {
				continue
			}
			parseEnvKey(strings.TrimSpace(trimmed[1:closing]), direct, assigned, add, families, dynamic)
			continue
		}
		// const { A, B: b } = process.env
		if body, ok := strings.CutSuffix(trimmedBefore, "="); ok {
			body = strings.TrimRight(body, " \t\r\n")
			if body, ok = strings.CutSuffix(body, "}"); ok {
				open := strings.LastIndexAny(body, "{}")
				if open < 0 || body[open] != '{' {
					continue
				}
				for _, part := range strings.Split(body[open+1:], ",") {
					key, _, _ := strings.Cut(part, ":")
					key, _, _ = strings.Cut(key, "=")
					if key = strings.TrimSpace(key); envNameRE.MatchString(key) {
						add(key, direct)
					}
				}
			}
		}
	}
	for _, window := range envWindows(src, "nv", 300) {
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
		for _, m := range envPromptSectionRE.FindAllStringSubmatch(window, -1) {
			names["GEMINI_PROMPT_"+strings.ToUpper(m[1])] = true
		}
	}
	var entries []EnvInventoryEntry
	for kind, set := range map[string]map[string]bool{"name": names, "family": families, "dynamic": dynamic} {
		for key := range set {
			entries = append(entries, EnvInventoryEntry{Kind: kind, Key: key, Class: envClassUnclassified})
		}
	}
	slices.SortFunc(entries, compareEnvEntries)
	return entries
}

func parseEnvKey(key string, direct bool, assigned func(string, bool) []string, add func(string, bool), families, dynamic map[string]bool) {
	if m := envQuotedRE.FindStringSubmatch(key); m != nil {
		add(firstGroup(m), direct)
		return
	}
	if m := envConcatRE.FindStringSubmatch(key); m != nil {
		families[firstGroup(m)+"*"] = true
		return
	}
	if m := envTemplateRE.FindStringSubmatch(key); m != nil && envPlaceholder.MatchString(m[1]) {
		families[envPlaceholder.ReplaceAllString(m[1], "*")] = true
		return
	}
	// A constant-named key resolves through its assignments, a member key
	// through the properties of that name. Any other key is dynamic.
	if envShapeRE.MatchString(key) && strings.ToUpper(key) == key {
		if values := assigned(key, false); len(values) > 0 {
			for _, value := range values {
				add(value, false)
			}
			return
		}
	}
	if m := envMemberRE.FindStringSubmatch(key); m != nil {
		if values := assigned(m[1], true); len(values) > 0 {
			for _, value := range values {
				add(value, false)
			}
			return
		}
	}
	key = strings.ReplaceAll(key, "\t", " ")
	dynamic[envTrailingDigits.ReplaceAllString(key, "$1")] = true
}

func compareEnvEntries(a, b EnvInventoryEntry) int {
	order := map[string]int{"name": 0, "family": 1, "dynamic": 2}
	if order[a.Kind] != order[b.Kind] {
		return order[a.Kind] - order[b.Kind]
	}
	return strings.Compare(a.Key, b.Key)
}

// ReadBundleEnv reads every .js, .mjs and .cjs file under dir, without
// following a symlink, and returns its inventory entries.
func ReadBundleEnv(dir string) ([]EnvInventoryEntry, error) {
	var src strings.Builder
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
		data, err := rootio.ReadFileNoFollow(path, "bundle file", envBundleLimit)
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
