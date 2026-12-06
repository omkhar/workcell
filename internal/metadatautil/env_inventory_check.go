// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/omkhar/workcell/internal/adapters"
	"github.com/omkhar/workcell/internal/rootio"
)

// EnvInventory is a parsed fixture of the env variables that the pinned
// Gemini bundle reads.
type EnvInventory struct {
	Version string
	Reasons map[string]string
	Entries []EnvInventoryEntry
}

const (
	envClassPinned    = "pinned"
	envClassSet       = "set"
	envInventoryLimit = 1 << 20
	envClassRecorded  = "recorded"
	// EnvRecordedReason and EnvStartEnvReason are the texts of the two
	// reasons that the reconcile writes.
	EnvRecordedReason = "A family or dynamic use whose variable the scan cannot name, recorded without a review: a verified Gemini release runs its own code once the cool-off has passed. The env guard covers its reads of process.env: a .env file cannot add a name that was not set when Gemini started."
	envClassStartEnv  = "start-env"
	EnvStartEnvReason = "A name that the wrapper cannot or must not unset: bash cannot hold it, or bash, the loader, glibc, OpenSSL or a Workcell source sets or names it, so an unset could drop a value that the wrapper or the children of Gemini need. The image and the wrapper give its start value, and the env guard keeps a .env file from setting it when it was unset at the start."
)

// envRuntimeNames are names that the scan cannot find, and each enters the
// fixture as a name entry. Node or libuv reads most of them. The bundle
// reads the two GOOGLE_ names through a module export that it also sets to
// undefined, so the scan lists that read as a dynamic key.
var envRuntimeNames = []string{
	"GOOGLE_API_CERTIFICATE_CONFIG", "GOOGLE_SDK_NODE_LOGGING", "HOME", "NODE_DEBUG", "NODE_EXTRA_CA_CERTS", "NODE_OPTIONS",
	"NODE_PATH", "NODE_TLS_REJECT_UNAUTHORIZED", "TEMP", "TMP", "TMPDIR", "TZ", "UV_THREADPOOL_SIZE",
}

// envSystemNames are standard names that the reconcile does not pin, because
// an empty value would break Gemini or its children, or, for "_", because bash
// sets it for each command it runs, so a pin has no effect. Each takes the class
// given here when the wrapper sets it or the fixture defines the reason, and
// otherwise waits for a review.
var envSystemNames = map[string]string{
	"COLORTERM": "terminal", "COLUMNS": "terminal", "DISPLAY": "terminal", "LANG": "terminal", "LANGUAGE": "terminal",
	"LC_ALL": "terminal", "LC_CTYPE": "terminal", "LC_MESSAGES": "terminal", "LC_NUMERIC": "terminal", "LC_TIME": "terminal",
	"LINES": "terminal", "LOGNAME": "terminal", "TERM": "terminal", "TZ": "terminal", "USER": "terminal",
	"OLDPWD": "agent-reach", "PAGER": "agent-reach", "PWD": "agent-reach", "SHELL": "agent-reach", "TEMP": "agent-reach",
	"TMP": "agent-reach", "XDG_CACHE_HOME": "agent-reach", "XDG_CONFIG_HOME": "agent-reach", "XDG_DATA_HOME": "agent-reach",
	"XDG_RUNTIME_DIR": "agent-reach", "XDG_STATE_HOME": "agent-reach",
	"GOOGLE_SDK_NODE_LOGGING": "debug", "NODE_DEBUG": "debug", "NODE_EXTRA_CA_CERTS": "node-start", "NODE_PATH": "node-start",
	"UV_THREADPOOL_SIZE": "runtime", "_": "runtime", "HOME": envClassSet, "PATH": envClassSet, "TMPDIR": envClassSet,
}

// envWrapperMarker is the line of sanitize_gemini_sandbox_env under which the
// reconcile adds a pin for each new name.
const envWrapperMarker = "  # New Gemini env names: env-inventory reconcile pins each one below."

// EnvFixturePath is the checked-in inventory of the Gemini bundle.
func EnvFixturePath(root string) string {
	return filepath.Join(root, "tests", "fixtures", "env", "gemini.txt")
}

var (
	envFixtureStampRE = regexp.MustCompile(`^# gemini-version: ([0-9]+\.[0-9]+\.[0-9]+)$`)
	envReasonIDRE     = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	envContextRE      = regexp.MustCompile(`^[0-9a-f]{12}$`)
	// The "*" of a pinned family stands for a word of capitals and digits.
	envFamilyStarRE = regexp.MustCompile(`^[A-Z0-9]+$`)
	// The provider wrapper pins a variable with export NAME="..." in
	// sanitize_gemini_sandbox_env, or lists it in a loop that exports
	// "${env_name}=" for each name.
	envWrapperLoopRE = regexp.MustCompile(`(?m)^[ \t]*for env_name in \\\n((?:(?:[ \t]+[A-Z_][A-Z0-9_]*)+(?: \\|; do)\n)+)[ \t]*export "\$\{env_name\}="\n[ \t]*done$`)
	envMarkerPinRE   = regexp.MustCompile(`(?m)^  unset -v ([A-Za-z_][A-Za-z0-9_]*)$`)
	envWrapperExecRE = regexp.MustCompile(`(?m)^[ \t]*sanitize_gemini_sandbox_env\n(?:[^\n]*\n)*?[ \t]*((?:[A-Z_][A-Z0-9_]*=[^ \n]+ )+)exec `)
)

// CheckEnvInventory below fails until each variable of the env inventory is
// classified. scripts/check-env-inventory.sh runs it in container smoke.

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
		for i := range fields {
			fields[i] = envFieldUnescape.Replace(fields[i])
		}
		switch {
		case len(fields) == 3 && fields[0] == "reason" && envReasonIDRE.MatchString(fields[1]) && fields[2] != "":
			if _, ok := inv.Reasons[fields[1]]; ok || fields[1] == envClassPinned || fields[1] == envClassSet || fields[1] == envClassUnclassified {
				return inv, fmt.Errorf("%s:%d: reason %s is defined twice or reserved", path, i+1, fields[1])
			}
			inv.Reasons[fields[1]] = fields[2]
		case len(fields) == 3 && fields[0] == "name" || len(fields) == 4 && fields[0] == "family" || len(fields) == 5 && fields[0] == "dynamic":
			entry := EnvInventoryEntry{Kind: fields[0], Key: fields[1], Class: fields[2]}
			if entry.Kind != "name" {
				entry.Context = fields[len(fields)-1]
			}
			if entry.Kind == "dynamic" {
				if count, err := strconv.Atoi(fields[3]); err == nil && count > 0 && strconv.Itoa(count) == fields[3] {
					entry.Count = count
				}
			}
			if seen[entry.Kind+"\t"+entry.Key] || entry.Key == "" || entry.Class == "" || entry.Kind == "dynamic" && entry.Count == 0 || entry.Kind != "name" && !envContextRE.MatchString(entry.Context) {
				return inv, fmt.Errorf("%s:%d: invalid or repeated entry %q", path, i+1, line)
			}
			seen[entry.Kind+"\t"+entry.Key] = true
			inv.Entries = append(inv.Entries, entry)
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
	b.WriteString("# use that names no variable, then its count of uses). CLASS is pinned (the provider wrapper\n")
	b.WriteString("# pins it, so a .env file cannot set it), set (Workcell sets it at the exec) or the id of a\n")
	b.WriteString("# reason that passes it. A family ends with the fingerprint of the code around its uses,\n")
	b.WriteString("# and a dynamic entry with its count of uses and their fingerprint. Each keeps its class\n")
	b.WriteString("# only while both are unchanged.\n")
	for _, id := range slices.Sorted(maps.Keys(inv.Reasons)) {
		fmt.Fprintf(&b, "reason\t%s\t%s\n", id, EscapeEnvField(inv.Reasons[id]))
	}
	entries := slices.Clone(inv.Entries)
	slices.SortFunc(entries, compareEnvEntries)
	for _, entry := range entries {
		fmt.Fprintf(&b, "%s\t%s\t%s", entry.Kind, EscapeEnvField(entry.Key), entry.Class)
		if entry.Kind == "dynamic" {
			fmt.Fprintf(&b, "\t%d", entry.Count)
		}
		if entry.Kind != "name" {
			fmt.Fprintf(&b, "\t%s", entry.Context)
		}
		b.WriteString("\n")
	}
	return []byte(b.String())
}

// EscapeEnvField escapes a backslash, tab, line feed or carriage return in a
// fixture field, as a key read from a template may hold one.
func EscapeEnvField(field string) string { return envFieldEscape.Replace(field) }

var (
	envFieldEscape   = strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`)
	envFieldUnescape = strings.NewReplacer(`\\`, `\`, `\t`, "\t", `\n`, "\n", `\r`, "\r")
)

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

// renderEnvInventory lists the bundle in dir and the runtime names, and stamps
// the Gemini pin. A name keeps the class that the current fixture gives it. A
// family or dynamic entry keeps its class only at the same count and context
// fingerprint, also across a Gemini bump, so new code near a use resets it.
// A read through an alias of process.env names its variable however far it
// is from the alias, as in e = process.env; ...; leak(e.NEW). A fixture that
// does not parse (stale) carries no class.
func renderEnvInventory(root, dir string) (inv EnvInventory, stale, err error) {
	entries, err := ReadBundleEnv(dir)
	if err != nil {
		return EnvInventory{}, nil, err
	}
	// The scan cannot list the names of a file that the parser refuses, so
	// the inventory and the pins would miss them.
	for _, entry := range entries {
		if file, ok := strings.CutPrefix(entry.Key, "unsure parse-error "); ok {
			return EnvInventory{}, nil, fmt.Errorf("%s: the env scan cannot parse %s", dir, file)
		}
	}
	pin, err := geminiPin(root)
	if err != nil {
		return EnvInventory{}, nil, err
	}
	inv = EnvInventory{Version: pin, Reasons: map[string]string{}}
	path := EnvFixturePath(root)
	data, err := rootio.ReadFileNoFollow(path, "env fixture", envInventoryLimit)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return EnvInventory{}, nil, err
	}
	current, stale := ParseEnvInventory(path, data)
	if err != nil {
		current, stale = EnvInventory{}, nil // no fixture yet
	} else if stale != nil {
		current = EnvInventory{}
	}
	for _, name := range envRuntimeNames {
		if !slices.ContainsFunc(entries, func(e EnvInventoryEntry) bool { return e.Kind == "name" && e.Key == name }) {
			entries = append(entries, EnvInventoryEntry{Kind: "name", Key: name, Class: envClassUnclassified})
		}
	}
	classes := map[string]string{}
	for _, entry := range current.Entries {
		classes[envEntryID(entry)] = entry.Class
	}
	slices.SortFunc(entries, compareEnvEntries)
	held := false
	for _, entry := range entries {
		if class, ok := classes[envEntryID(entry)]; ok {
			entry.Class = class
		}
		held = held || entry.Class == envClassUnclassified
		inv.Entries = append(inv.Entries, entry)
	}
	// A reason that no entry uses stays only for the review of an
	// unclassified entry.
	for id, text := range current.Reasons {
		if held || slices.ContainsFunc(inv.Entries, func(e EnvInventoryEntry) bool { return e.Class == id }) {
			inv.Reasons[id] = text
		}
	}
	return inv, stale, nil
}

// envEntryID is what an entry must keep to keep its class.
func envEntryID(entry EnvInventoryEntry) string {
	return fmt.Sprint(entry.Kind, "\t", entry.Key, "\t", entry.Count, "\t", entry.Context)
}

// CompareEnvInventory fails when the fixture lists other entries than the
// bundle in dir, or its stamp differs from the Gemini pin.
func CompareEnvInventory(root, dir string) error {
	inv, _, err := renderEnvInventory(root, dir)
	if err != nil {
		return err
	}
	want := RenderEnvInventory(inv)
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
// through a no-follow parent, so a symlinked directory cannot redirect it. It
// warns when the current fixture does not parse, and then keeps no class.
func WriteEnvInventory(root, dir string) error {
	inv, stale, err := renderEnvInventory(root, dir)
	if err != nil {
		return err
	} else if stale != nil {
		fmt.Fprintf(os.Stderr, "warning: %v; every entry is unclassified\n", stale)
	}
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

// GeminiWrapperEnv returns the variables that the provider wrapper pins in
// sanitize_gemini_sandbox_env, and the variables that it always sets: on the
// command line of the Gemini exec, at the top level and in pin_runtime_env.
func GeminiWrapperEnv(root string) (pinned, set map[string]bool, err error) {
	path := filepath.Join(root, "runtime", "container", "provider-wrapper.sh")
	data, err := rootio.ReadFileNoFollow(path, "provider wrapper", envInventoryLimit)
	if err != nil {
		return nil, nil, err
	}
	text := string(data)
	pinned, err = GeminiWrapperPins(text)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	m := envWrapperExecRE.FindStringSubmatch(text)
	if m == nil {
		return nil, nil, fmt.Errorf("%s: no Gemini exec after sanitize_gemini_sandbox_env", path)
	}
	set = map[string]bool{}
	for _, assignment := range strings.Fields(m[1]) {
		name, _, _ := strings.Cut(assignment, "=")
		set[name] = true
	}
	// The wrapper also exports PATH and its own variables at the top level,
	// and pin_runtime_env exports HOME and TMPDIR, before any provider runs.
	envExportedNames(text, false, set)
	_, runtimeBody, ok := strings.Cut(text, "\npin_runtime_env() {\n")
	if ok {
		runtimeBody, _, ok = strings.Cut(runtimeBody, "\n}\n")
	}
	if !ok || !strings.Contains(text, "\npin_runtime_env\n") {
		return nil, nil, fmt.Errorf("%s: no pin_runtime_env function and call", path)
	}
	envExportedNames(runtimeBody, false, set)
	return pinned, set, nil
}

// isEnvName reports whether name is a shell variable name.
func isEnvName(name string) bool {
	for i, r := range name {
		if !(r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return name != ""
}

// GeminiWrapperPins returns the variables that sanitize_gemini_sandbox_env in
// the provider wrapper always exports with a value, one by one or in its loop,
// or unsets under envWrapperMarker. ShellInvocations drops comments, heredocs
// and compound bodies, so an export under a condition does not count.
func GeminiWrapperPins(wrapper string) (map[string]bool, error) {
	_, body, ok := strings.Cut(wrapper, "\nsanitize_gemini_sandbox_env() {\n")
	if ok {
		body, _, ok = strings.Cut(body, "\n}\n")
	}
	if !ok {
		return nil, errors.New("no sanitize_gemini_sandbox_env function")
	}
	pinned := map[string]bool{}
	envExportedNames(body, true, pinned)
	_, block, _ := strings.Cut(body, envWrapperMarker+"\n")
	for _, m := range envMarkerPinRE.FindAllStringSubmatch(block, -1) {
		pinned[m[1]] = true
	}
	for _, m := range envWrapperLoopRE.FindAllStringSubmatch(body, -1) {
		list := strings.ReplaceAll(strings.ReplaceAll(m[1], "\\\n", " "), "; do\n", " ")
		for _, word := range strings.Fields(list) {
			pinned[word] = true
		}
	}
	return pinned, nil
}

// envExportedNames adds each name that an export command of script exports.
// With assigned, it adds only the names that the command assigns a value.
func envExportedNames(script string, assigned bool, names map[string]bool) {
	for _, invocation := range ShellInvocations(script, "export") {
		for _, arg := range invocation.Args {
			name, _, hasValue := strings.Cut(arg, "=")
			if isEnvName(name) && (hasValue || !assigned) {
				names[name] = true
			}
		}
	}
}

// ReconcileEnvInventory writes the fixture for the bundle in dir, as write
// does, and classifies each new entry without a review, so an honest Gemini
// release merges with no human. A name that the wrapper pins or sets takes
// that class, and a standard name its class in envSystemNames when the
// fixture gives that reason. A name that the wrapper cannot or must not unset
// (envStartName) is start-env. Any other name is denied: the reconcile adds
// unset -v NAME to sanitize_gemini_sandbox_env and classes it pinned. A new or
// changed family stays pinned when it was pinned and the wrapper still pins
// it, and is recorded otherwise; a new or changed dynamic entry is recorded.
// runtime/container/gemini-env-guard.mjs covers both. It returns the names
// that it pins.
func ReconcileEnvInventory(root, dir string) ([]string, error) {
	// Without the classes of the current fixture, the reconcile would pin or
	// record every entry, so a missing or broken fixture stops it.
	current, err := ReadEnvInventory(root)
	if err != nil {
		return nil, err
	}
	inv, _, err := renderEnvInventory(root, dir)
	if err != nil {
		return nil, err
	}
	pinned, set, err := GeminiWrapperEnv(root)
	if err != nil {
		return nil, err
	}
	mentioned, err := EnvMentionedNames(root)
	if err != nil {
		return nil, err
	}
	wasPinned := map[string]bool{}
	for _, entry := range current.Entries {
		wasPinned[entry.Kind+"\t"+entry.Key] = entry.Class == envClassPinned
	}
	var deny []string
	var families []int
	for i, entry := range inv.Entries {
		if entry.Class != envClassUnclassified && (entry.Kind != "name" || entry.Class != envClassStartEnv) {
			continue
		}
		class := envClassRecorded
		switch system := envSystemNames[entry.Key]; {
		case entry.Kind == "family" && wasPinned[entry.Kind+"\t"+entry.Key]:
			families = append(families, i)
		case entry.Kind != "name":
		case pinned[entry.Key]:
			class = envClassPinned
		case set[entry.Key]:
			class = envClassSet
		case system != "" && inv.Reasons[system] != "":
			class = system
		case system != "" || envStartName(entry.Key, mentioned) != "":
			class = envClassStartEnv
		default:
			class = envClassPinned
			deny = append(deny, entry.Key)
			pinned[entry.Key] = true
		}
		inv.Entries[i].Class = class
	}
	// A family stays pinned when the wrapper pins each name of it that the
	// fixture lists, with the names that this reconcile pins. Pinned families share their stars, so one that turns recorded can
	// change the check of another.
	for _, i := range families {
		inv.Entries[i].Class = envClassPinned
	}
	for changed := true; changed; {
		changed = false
		for _, i := range families {
			if inv.Entries[i].Class == envClassPinned && len(checkPinnedEnvFamily("", inv.Entries[i].Key, inv, pinned)) > 0 {
				inv.Entries[i].Class, changed = envClassRecorded, true
			}
		}
	}
	for _, entry := range inv.Entries {
		switch entry.Class {
		case envClassRecorded:
			inv.Reasons[envClassRecorded] = EnvRecordedReason
		case envClassStartEnv:
			inv.Reasons[envClassStartEnv] = EnvStartEnvReason
		}
	}
	for id := range inv.Reasons {
		if !slices.ContainsFunc(inv.Entries, func(e EnvInventoryEntry) bool { return e.Class == id }) {
			delete(inv.Reasons, id)
		}
	}
	if err := pinGeminiEnv(root, deny); err != nil {
		return nil, err
	}
	return deny, writeEnvFixture(root, RenderEnvInventory(inv))
}

// pinGeminiEnv adds unset -v NAME for each of names under envWrapperMarker,
// which must be a line of sanitize_gemini_sandbox_env, the one in the wrapper.
// An empty value would read as set to a presence test; the guard keeps it unset.
func pinGeminiEnv(root string, names []string) error {
	path := filepath.Join(root, "runtime", "container", "provider-wrapper.sh")
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	data, err := rootio.ReadFileNoFollow(path, "provider wrapper", envInventoryLimit)
	if err != nil {
		return err
	}
	text, marker := string(data), "\n"+envWrapperMarker+"\n"
	_, body, ok := strings.Cut(text, "\nsanitize_gemini_sandbox_env() {\n")
	if ok {
		body, _, ok = strings.Cut(body, "\n}\n")
	}
	if !ok || strings.Count(text, envWrapperMarker) != 1 || !strings.Contains("\n"+body+"\n", marker) {
		return fmt.Errorf("%s: want one line %q in sanitize_gemini_sandbox_env", path, envWrapperMarker)
	} else if len(names) == 0 {
		return nil // only the marker check
	}
	var pins strings.Builder
	for _, name := range slices.Sorted(slices.Values(names)) {
		fmt.Fprintf(&pins, "  unset -v %s\n", name)
	}
	parent, cleaned, err := rootio.OpenParentDirectoryNoFollow(path)
	if err != nil {
		return err
	}
	defer parent.Close()
	return rootio.WriteFileAtomicAtNoFollow(parent, filepath.Base(cleaned), []byte(strings.Replace(text, marker, marker+pins.String(), 1)), info.Mode().Perm(), ".provider-wrapper-")
}

// geminiMarkerPins returns the names that the provider wrapper unsets under
// envWrapperMarker.
func geminiMarkerPins(root string) ([]string, error) {
	path := filepath.Join(root, "runtime", "container", "provider-wrapper.sh")
	data, err := rootio.ReadFileNoFollow(path, "provider wrapper", envInventoryLimit)
	if err != nil {
		return nil, err
	}
	_, block, ok := strings.Cut(string(data), envWrapperMarker+"\n")
	if !ok {
		return nil, fmt.Errorf("%s: no line %q", path, envWrapperMarker)
	}
	var names []string
	for envMarkerPinLineRE.MatchString(block) {
		var line string
		line, block, _ = strings.Cut(block, "\n")
		names = append(names, strings.TrimPrefix(line, "  unset -v "))
	}
	return names, nil
}

// RestampEnvInventory sets the fixture stamp to the Gemini pin and leaves its
// entries unchanged. Container smoke then compares them with the new bundle.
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

// CheckEnvInventory fails when the fixture stamp differs from the Gemini pin,
// an entry is unclassified or names an undefined reason, a reason is unused,
// or a family or dynamic key is pinned or set.
func CheckEnvInventory(root string) error {
	inv, err := ReadEnvInventory(root)
	if err != nil {
		return err
	}
	path := EnvFixturePath(root)
	var problems []string
	pin, err := geminiPin(root)
	if err != nil {
		return err
	}
	if inv.Version != pin {
		problems = append(problems, fmt.Sprintf("%s: stamp %s does not match the gemini pin %s; run scripts/check-env-inventory.sh --write", path, inv.Version, pin))
	}
	pinned, set, err := GeminiWrapperEnv(root)
	if err != nil {
		return err
	}
	mentioned, err := EnvMentionedNames(root)
	if err != nil {
		return err
	}
	markerPins, err := geminiMarkerPins(root)
	if err != nil {
		return err
	}
	for _, name := range markerPins {
		if why := envStartName(name, mentioned); why != "" || set[name] {
			problems = append(problems, fmt.Sprintf("%s: the provider wrapper unsets %s under its marker, but %s; drop the pin and class it start-env", path, name, cmp.Or(why, "the wrapper sets it")))
		}
	}
	used := map[string]bool{}
	for _, entry := range inv.Entries {
		switch {
		case entry.Class == envClassStartEnv && (entry.Kind != "name" || envSystemNames[entry.Key] == "" && envStartName(entry.Key, mentioned) == ""):
			problems = append(problems, fmt.Sprintf("%s: %s %s is start-env, but the wrapper can unset it; run scripts/check-env-inventory.sh --reconcile", path, entry.Kind, entry.Key))
		case entry.Kind == "name" && entry.Class == envClassPinned:
			if !pinned[entry.Key] {
				problems = append(problems, fmt.Sprintf("%s: %s is pinned, but sanitize_gemini_sandbox_env in runtime/container/provider-wrapper.sh does not export it", path, entry.Key))
			}
		case entry.Kind == "name" && entry.Class == envClassSet:
			if !set[entry.Key] {
				problems = append(problems, fmt.Sprintf("%s: %s is set, but the Gemini exec in runtime/container/provider-wrapper.sh does not set it", path, entry.Key))
			}
		case entry.Kind == "family" && entry.Class == envClassPinned:
			problems = append(problems, checkPinnedEnvFamily(path, entry.Key, inv, pinned)...)
		case entry.Class == envClassPinned || entry.Class == envClassSet:
			problems = append(problems, fmt.Sprintf("%s: %s %s cannot be %s", path, entry.Kind, entry.Key, entry.Class))
		case inv.Reasons[entry.Class] != "":
			if entry.Kind == "name" && (pinned[entry.Key] || set[entry.Key]) {
				problems = append(problems, fmt.Sprintf("%s: the provider wrapper pins or sets %s, so classify it as pinned or set", path, entry.Key))
			}
			used[entry.Class] = true
		default:
			problems = append(problems, fmt.Sprintf("%s: %s %s is not classified; pin it in runtime/container/provider-wrapper.sh or give a reason", path, entry.Kind, entry.Key))
		}
	}
	for id := range inv.Reasons {
		if !used[id] {
			problems = append(problems, fmt.Sprintf("%s: reason %s is unused", path, id))
		}
	}
	if len(problems) > 0 {
		slices.Sort(problems)
		return errors.New(strings.Join(problems, "\n"))
	}
	return nil
}

// checkPinnedEnvFamily checks a pinned family with one "*". Pinned families
// with the same prefix share their stars: a value of "*" that expands two or
// more of them in a pinned or listed name, such as LOGS in
// OTEL_EXPORTER_OTLP_LOGS_ENDPOINT and OTEL_EXPORTER_OTLP_LOGS_HEADERS. The
// wrapper must pin each family for each shared star, and each listed name
// that expands the family must be pinned.
func checkPinnedEnvFamily(path, family string, inv EnvInventory, pinned map[string]bool) []string {
	prefix, _, ok := strings.Cut(family, "*")
	if !ok || strings.Count(family, "*") != 1 || prefix == "" {
		return []string{fmt.Sprintf("%s: pinned family %s needs a prefix and one \"*\"", path, family)}
	}
	candidates := slices.Collect(maps.Keys(pinned))
	for _, entry := range inv.Entries {
		if entry.Kind == "name" {
			candidates = append(candidates, entry.Key)
		}
	}
	families := map[string]map[string]bool{}
	for _, other := range inv.Entries {
		if other.Kind != "family" || other.Class != envClassPinned || !strings.HasPrefix(other.Key, prefix+"*") {
			continue
		}
		for _, name := range candidates {
			if star, ok := envFamilyStar(other.Key, name); ok {
				if families[star] == nil {
					families[star] = map[string]bool{}
				}
				families[star][other.Key] = true
			}
		}
	}
	var problems []string
	for _, entry := range inv.Entries {
		if _, ok := envFamilyStar(family, entry.Key); ok && entry.Kind == "name" && entry.Class != envClassPinned {
			problems = append(problems, fmt.Sprintf("%s: family %s is pinned, but its name %s is %s", path, family, entry.Key, entry.Class))
		}
	}
	expanded := false
	for star, expands := range families {
		name := strings.Replace(family, "*", star, 1)
		expanded = expanded || pinned[name]
		if len(expands) >= 2 && !pinned[name] {
			problems = append(problems, fmt.Sprintf("%s: family %s is pinned, but the provider wrapper does not pin %s", path, family, name))
		}
	}
	if !expanded {
		problems = append(problems, fmt.Sprintf("%s: family %s is pinned, but the provider wrapper pins no name that expands it", path, family))
	}
	return problems
}

// envFamilyStar returns the value of "*" when name expands family, which has
// one "*" that stands for a word of capitals and digits.
func envFamilyStar(family, name string) (string, bool) {
	prefix, suffix, ok := strings.Cut(family, "*")
	if !ok || strings.Contains(suffix, "*") || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) || len(name) <= len(prefix)+len(suffix) {
		return "", false
	}
	star := name[len(prefix) : len(name)-len(suffix)]
	return star, envFamilyStarRE.MatchString(star)
}
