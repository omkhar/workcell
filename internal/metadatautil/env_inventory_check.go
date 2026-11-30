// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/omkhar/workcell/internal/rootio"
)

var (
	// The "*" of a pinned family stands for a word of capitals and digits.
	envFamilyStarRE = regexp.MustCompile(`^[A-Z0-9]+$`)
	// The provider wrapper pins a variable with export NAME="..." in
	// sanitize_gemini_sandbox_env, or lists it in a loop that exports
	// "${env_name}=" for each name.
	envWrapperLoopRE = regexp.MustCompile(`(?m)^[ \t]*for env_name in \\\n((?:(?:[ \t]+[A-Z_][A-Z0-9_]*)+(?: \\|; do)\n)+)[ \t]*export "\$\{env_name\}="\n[ \t]*done$`)
	envWrapperExecRE = regexp.MustCompile(`(?m)^[ \t]*sanitize_gemini_sandbox_env\n(?:[^\n]*\n)*?[ \t]*((?:[A-Z_][A-Z0-9_]*=[^ \n]+ )+)exec `)
)

// CheckEnvInventory below fails until each variable of the env inventory is
// classified. scripts/check-env-inventory.sh runs it in container smoke.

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

// isEnvName reports whether name is an upper-case shell variable name.
func isEnvName(name string) bool {
	for i, r := range name {
		if !(r == '_' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return name != ""
}

// GeminiWrapperPins returns the variables that sanitize_gemini_sandbox_env in
// the provider wrapper always exports with a value, one by one or in its loop.
// ShellInvocations drops comments, heredocs and the bodies of compound
// commands, so an export under a condition does not count as a pin.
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
	used := map[string]bool{}
	for _, entry := range inv.Entries {
		switch {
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
