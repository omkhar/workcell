// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/omkhar/workcell/internal/tomlsubset"
)

// markdownlintAdvisoryFloors lists the lowest locked versions that fix open
// Dependabot advisories in the markdownlint dependency tree. Raise a floor
// when a new advisory lands; the lockfile must not fall below it.
var markdownlintAdvisoryFloors = []struct{ name, minimum string }{
	{"brace-expansion", "5.0.12"},
	{"markdown-it", "15.0.3"},
	{"minimatch", "11.0.10"},
	{"re2js", "2.8.7"},
	{"smol-toml", "1.9.0"},
	{"js-yaml", "5.4.1"},
	{"katex", "0.18.2"},
}

// markdownlintDockerfileVersionCheck and markdownlintInstallVersionRead are
// how the validator image and install-dev-tools.sh read the one pin.
const (
	markdownlintDockerfileVersionCheck = `test "$(markdownlint --version)" = "$(node -p 'require("/usr/local/lib/workcell-markdownlint/package-lock.json").packages["node_modules/markdownlint-cli"].version')"`
	markdownlintInstallVersionRead     = `MARKDOWNLINT_VERSION="$(sed -n 's/^    "markdownlint-cli": "\([0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\)"$/\1/p' "${MARKDOWNLINT_DIR}/package.json")"`
)

var versionTriplePattern = regexp.MustCompile(`^([0-9]+)\.([0-9]+)\.([0-9]+)$`)

// rangeLowerBoundPattern reads the lowest version that one alternative of an
// npm range accepts: an exact version, or one after ^, ~, >= or =. A missing
// minor or patch counts as 0.
var rangeLowerBoundPattern = regexp.MustCompile(`^(?:\^|~|>=|=)?\s*v?([0-9]+)(?:\.([0-9]+))?(?:\.([0-9]+))?(?:[-+ ]|$)`)

// npmRangeLowerBound returns the lowest MAJOR.MINOR.PATCH that the npm range
// accepts, and false when an alternative has no lower bound that this reads
// (such as *, x or <).
func npmRangeLowerBound(npmRange string) (string, bool) {
	lowest := ""
	for _, alternative := range strings.Split(npmRange, "||") {
		match := rangeLowerBoundPattern.FindStringSubmatch(strings.TrimSpace(alternative))
		if match == nil {
			return "", false
		}
		parts := []string{match[1], match[2], match[3]}
		for i, part := range parts {
			if part == "" {
				parts[i] = "0"
			}
		}
		bound := strings.Join(parts, ".")
		if lowest == "" || !versionTripleAtLeast(bound, lowest) {
			lowest = bound
		}
	}
	return lowest, lowest != ""
}

// validateMarkdownlintOverrides refuses an override that is not an exact
// version, and one that pins a package below the lowest version that a
// package in the lock asks for. An override like that downgrades the tree:
// it is left behind when a bump raises the range, keeps the old version
// locked, and stops Dependabot from raising it (Dependabot alerts 34 to 36:
// minimatch held at 11.0.5 while markdownlint-cli asked for ~11.0.9).
func validateMarkdownlintOverrides(
	overrides map[string]json.RawMessage,
	markdownlintPackageJSONPath string,
	markdownlintPackageLock markdownlintPackageLock,
	markdownlintPackageLockPath string,
) error {
	names := make([]string, 0, len(overrides))
	for name := range overrides {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		var pinned string
		if err := json.Unmarshal(overrides[name], &pinned); err != nil || !versionTriplePattern.MatchString(pinned) {
			return fmt.Errorf("%s must override %s with an exact MAJOR.MINOR.PATCH version, found %s", markdownlintPackageJSONPath, name, string(overrides[name]))
		}
		paths := make([]string, 0, len(markdownlintPackageLock.Packages))
		for path := range markdownlintPackageLock.Packages {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		for _, path := range paths {
			entry := markdownlintPackageLock.Packages[path]
			for _, requested := range []map[string]string{entry.Dependencies, entry.OptionalDependencies, entry.PeerDependencies} {
				npmRange, ok := requested[name]
				if !ok {
					continue
				}
				bound, ok := npmRangeLowerBound(npmRange)
				if ok && !versionTripleAtLeast(pinned, bound) {
					return fmt.Errorf("%s overrides %s to %s, below the %q that %s asks for in %s; remove the override or raise it", markdownlintPackageJSONPath, name, pinned, npmRange, path, markdownlintPackageLockPath)
				}
			}
		}
	}
	return nil
}

// versionTripleAtLeast reports whether version and minimum are both
// MAJOR.MINOR.PATCH and version >= minimum.
func versionTripleAtLeast(version, minimum string) bool {
	have, want := versionTriplePattern.FindStringSubmatch(version), versionTriplePattern.FindStringSubmatch(minimum)
	if have == nil || want == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		h, hErr := strconv.ParseUint(have[i], 10, 32)
		w, wErr := strconv.ParseUint(want[i], 10, 32)
		if hErr != nil || wErr != nil {
			return false
		}
		if h != w {
			return h > w
		}
	}
	return true
}

func validateNodeMarkdownlintPinnedInputs(
	cfg PinnedInputsConfig,
	validatorDockerfile string,
	installDevToolsScript string,
	markdownlintPackageJSONText string,
	markdownlintPackageJSON markdownlintPackageJSON,
	markdownlintPackageJSONPath string,
	markdownlintPackageLock markdownlintPackageLock,
	markdownlintPackageLockPath string,
	installDevToolsScriptPath string,
	validateRepoScript string,
	validateRepoScriptPath string,
) error {
	// package.json is the one markdownlint pin, so a Dependabot bump of the
	// tree needs no edit elsewhere. The Dockerfile and install-dev-tools.sh
	// read the version from the tree instead of repeating it.
	markdownlintDependency, ok := markdownlintPackageJSON.Dependencies["markdownlint-cli"]
	if !ok {
		return fmt.Errorf("%s must depend on markdownlint-cli", markdownlintPackageJSONPath)
	}
	if !regexp.MustCompile(`^0\.\d+\.\d+$`).MatchString(markdownlintDependency) {
		return fmt.Errorf("%s must pin markdownlint-cli to an exact release, found %q", markdownlintPackageJSONPath, markdownlintDependency)
	}
	// install-dev-tools.sh reads the pin with sed, so it must stand on its own line.
	if !regexp.MustCompile(`(?m)^    "markdownlint-cli": "` + regexp.QuoteMeta(markdownlintDependency) + `"$`).MatchString(markdownlintPackageJSONText) {
		return fmt.Errorf("%s must pin markdownlint-cli on its own line as `    \"markdownlint-cli\": \"%s\"`", markdownlintPackageJSONPath, markdownlintDependency)
	}
	validatorMarkdownlintVersion := markdownlintDependency
	if regexp.MustCompile(`(?m)^ARG MARKDOWNLINT_VERSION`).MatchString(validatorDockerfile) || strings.Contains(validatorDockerfile, "${MARKDOWNLINT_VERSION}") {
		return fmt.Errorf("%s must not repeat the markdownlint version; %s is its one pin", cfg.ValidatorDockerfilePath, markdownlintPackageJSONPath)
	}
	if !strings.Contains(validatorDockerfile, markdownlintDockerfileVersionCheck) {
		return fmt.Errorf("%s must check the installed markdownlint against the locked version with %q", cfg.ValidatorDockerfilePath, markdownlintDockerfileVersionCheck)
	}
	markdownlintLockRoot, ok := markdownlintPackageLock.Packages[""]
	if !ok {
		return fmt.Errorf("%s must include the root package lock entry", markdownlintPackageLockPath)
	}
	if markdownlintLockRoot.Dependencies["markdownlint-cli"] != validatorMarkdownlintVersion {
		return fmt.Errorf("markdownlint-cli version must match between %s and %s; found %q and %q", markdownlintPackageLockPath, markdownlintPackageJSONPath, markdownlintLockRoot.Dependencies["markdownlint-cli"], validatorMarkdownlintVersion)
	}
	for _, floor := range markdownlintAdvisoryFloors {
		if _, ok := markdownlintPackageLock.Packages["node_modules/"+floor.name]; !ok {
			return fmt.Errorf("%s must lock %s at %s or newer (Dependabot advisory fix); found none", markdownlintPackageLockPath, floor.name, floor.minimum)
		}
		for path, entry := range markdownlintPackageLock.Packages {
			if path != "node_modules/"+floor.name && !strings.HasSuffix(path, "/node_modules/"+floor.name) {
				continue
			}
			if !versionTripleAtLeast(entry.Version, floor.minimum) {
				return fmt.Errorf("%s must lock %s at %s or newer (Dependabot advisory fix); %s has %q", markdownlintPackageLockPath, floor.name, floor.minimum, path, entry.Version)
			}
		}
	}
	if err := validateMarkdownlintOverrides(markdownlintPackageJSON.Overrides, markdownlintPackageJSONPath, markdownlintPackageLock, markdownlintPackageLockPath); err != nil {
		return err
	}
	markdownlintLockPackage, ok := markdownlintPackageLock.Packages["node_modules/markdownlint-cli"]
	if !ok {
		return fmt.Errorf("%s must lock node_modules/markdownlint-cli", markdownlintPackageLockPath)
	}
	if markdownlintLockPackage.Version != validatorMarkdownlintVersion {
		return fmt.Errorf("locked markdownlint-cli package version must match %s; found %q and %q", markdownlintPackageJSONPath, markdownlintLockPackage.Version, validatorMarkdownlintVersion)
	}
	if regexp.MustCompile(`(?m)^(?:readonly )?MARKDOWNLINT_VERSION="[0-9]`).MatchString(installDevToolsScript) || !strings.Contains(installDevToolsScript, markdownlintInstallVersionRead) {
		return fmt.Errorf("%s must read MARKDOWNLINT_VERSION from %s with %q, not repeat it", installDevToolsScriptPath, markdownlintPackageJSONPath, markdownlintInstallVersionRead)
	}
	iniLockPackage, ok := markdownlintPackageLock.Packages["node_modules/ini"]
	if !ok || iniLockPackage.Engines["node"] == "" {
		return fmt.Errorf("%s must lock the markdownlint runtime Node.js requirement", markdownlintPackageLockPath)
	}
	markdownlintNodeMinimums := make([]string, 0, 3)
	for _, name := range []string{"MARKDOWNLINT_NODE_22_MINIMUM", "MARKDOWNLINT_NODE_24_MINIMUM", "MARKDOWNLINT_NODE_OPEN_MINIMUM"} {
		_, match, matchErr := requireRegex(installDevToolsScript, `(?m)^readonly `+name+`="([0-9]+\.[0-9]+\.[0-9]+)"$`, "install-dev-tools "+name, installDevToolsScriptPath)
		if matchErr != nil {
			return matchErr
		}
		markdownlintNodeMinimums = append(markdownlintNodeMinimums, match[1])
	}
	lockedNodeRequirement := fmt.Sprintf("^%s || ^%s || >=%s", markdownlintNodeMinimums[0], markdownlintNodeMinimums[1], markdownlintNodeMinimums[2])
	if lockedNodeRequirement != iniLockPackage.Engines["node"] {
		return fmt.Errorf("markdownlint Node.js minimums in %s produce %q, which must match the locked runtime requirement %q for markdownlint-cli@%s", installDevToolsScriptPath, lockedNodeRequirement, iniLockPackage.Engines["node"], validatorMarkdownlintVersion)
	}
	if !strings.Contains(installDevToolsScript, `readonly MARKDOWNLINT_NODE_VERSION_REQUIREMENT="^${MARKDOWNLINT_NODE_22_MINIMUM} || ^${MARKDOWNLINT_NODE_24_MINIMUM} || >=${MARKDOWNLINT_NODE_OPEN_MINIMUM}"`) {
		return fmt.Errorf("MARKDOWNLINT_NODE_VERSION_REQUIREMENT in %s must be composed from the enforced Node.js minimums", installDevToolsScriptPath)
	}
	if err := rejectInstallScriptAptPackages(installDevToolsScript, installDevToolsScriptPath, "nodejs", "npm"); err != nil {
		return err
	}
	markdownlintNodeCompatibleBody, err := requireDelimitedText(
		installDevToolsScript,
		"markdownlint_node_compatible() {\n",
		"\n}\n\nmarkdownlint_node_install_hint()",
		"markdownlint Node.js range check",
		installDevToolsScriptPath,
	)
	if err != nil {
		return err
	}
	for _, needle := range []string{
		`version_at_least "${version}" "${MARKDOWNLINT_NODE_22_MINIMUM}"`,
		`version_at_least "${version}" "${MARKDOWNLINT_NODE_24_MINIMUM}"`,
		`version_at_least "${version}" "${MARKDOWNLINT_NODE_OPEN_MINIMUM}"`,
	} {
		if !strings.Contains(markdownlintNodeCompatibleBody, needle) {
			return fmt.Errorf("%s must enforce the displayed Node.js range using %q", installDevToolsScriptPath, needle)
		}
	}
	if !strings.Contains(installDevToolsScript, "if [[ \"${host_os}\" == \"Linux\" ]]; then\n  require_markdownlint_node\n  require_markdownlint_npm\nfi\n\nif [[ ${#missing[@]} -gt 0 ]]; then") {
		return fmt.Errorf("%s must validate Linux Node.js/npm compatibility before apt installs", installDevToolsScriptPath)
	}
	for _, needle := range []string{
		`readonly MARKDOWNLINT_DIR="${ROOT_DIR}/tools/markdownlint"`,
		`readonly MARKDOWNLINT_BIN="${MARKDOWNLINT_DIR}/node_modules/.bin/markdownlint"`,
		`readonly MARKDOWNLINT_LOCK_STAMP="${MARKDOWNLINT_DIR}/node_modules/.workcell-package-lock.json"`,
	} {
		if !strings.Contains(installDevToolsScript, needle) {
			return fmt.Errorf("%s must define the repository-local locked markdownlint path using %q", installDevToolsScriptPath, needle)
		}
	}
	if strings.Contains(installDevToolsScript, "npm install -g") {
		return fmt.Errorf("%s must not install markdownlint-cli globally", installDevToolsScriptPath)
	}
	lockedInstallSequence := "require_markdownlint_node\nrequire_markdownlint_npm\n" +
		"echo \"  npm ci --prefix ${MARKDOWNLINT_DIR} --ignore-scripts --omit=dev\"\n" +
		"npm ci --prefix \"${MARKDOWNLINT_DIR}\" --ignore-scripts --omit=dev\n" +
		"install -m 0444 \"${MARKDOWNLINT_DIR}/package-lock.json\" \"${MARKDOWNLINT_LOCK_STAMP}\"\n" +
		"\"${MARKDOWNLINT_BIN}\" --version | grep -F \"${MARKDOWNLINT_VERSION}\" >/dev/null"
	if !strings.Contains(installDevToolsScript, lockedInstallSequence) {
		return fmt.Errorf("%s must validate Node.js/npm immediately, install the exact markdownlint lockfile without lifecycle scripts, and verify the locked binary", installDevToolsScriptPath)
	}
	if err := requireOrderedText(installDevToolsScript, "markdownlint install sequence", installDevToolsScriptPath, []string{
		"require_markdownlint_node",
		"require_markdownlint_npm",
		`npm ci --prefix "${MARKDOWNLINT_DIR}" --ignore-scripts --omit=dev`,
		`"${MARKDOWNLINT_BIN}" --version | grep -F "${MARKDOWNLINT_VERSION}" >/dev/null`,
	}); err != nil {
		return fmt.Errorf("%s must validate Node.js/npm, install the exact markdownlint lockfile without lifecycle scripts, and verify the locked binary: %w", installDevToolsScriptPath, err)
	}
	for _, needle := range []string{
		`MARKDOWNLINT_LOCKFILE="${ROOT_DIR}/tools/markdownlint/package-lock.json"`,
		`"${ROOT_DIR}/tools/markdownlint"`,
		`"/usr/local/lib/workcell-markdownlint"`,
		`cmp -s "${MARKDOWNLINT_LOCKFILE}" "${install_dir}/node_modules/.workcell-package-lock.json"`,
		`if ! MARKDOWNLINT_BIN="$(resolve_markdownlint_bin)"; then`,
		`"${MARKDOWNLINT_BIN%/*}/markdownlint" "${markdown_files[@]}"`,
	} {
		if !strings.Contains(validateRepoScript, needle) {
			return fmt.Errorf("%s must execute the repository-local locked markdownlint binary using %q", validateRepoScriptPath, needle)
		}
	}
	if strings.Contains(validateRepoScript, "require_tool markdownlint") || strings.Contains(validateRepoScript, "\n  markdownlint \"${markdown_files[@]}\"") {
		return fmt.Errorf("%s must not trust a PATH-resolved markdownlint binary", validateRepoScriptPath)
	}
	markdownlintNodeHintBody, err := requireDelimitedText(
		installDevToolsScript,
		"markdownlint_node_install_hint() {\n",
		"\n}\n\nrequire_markdownlint_node()",
		"markdownlint Node.js upgrade hint",
		installDevToolsScriptPath,
	)
	if err != nil {
		return err
	}
	for _, needle := range []string{
		"Install a Node.js version matching ${MARKDOWNLINT_NODE_VERSION_REQUIREMENT} before installing markdownlint-cli@${MARKDOWNLINT_VERSION}.",
		"Homebrew's node package",
		"NodeSource",
		"nvm",
		"asdf",
		"Ubuntu 24.04's nodejs/npm apt packages are too old for this markdownlint release.",
		"Then rerun scripts/install-dev-tools.sh.",
	} {
		if !strings.Contains(markdownlintNodeHintBody, needle) {
			return fmt.Errorf("%s must print manual Node.js upgrade instructions before failing markdownlint-cli installation", installDevToolsScriptPath)
		}
	}
	requireMarkdownlintNodeBody, err := requireDelimitedText(
		installDevToolsScript,
		"require_markdownlint_node() {\n",
		"\n}\n\nrequire_markdownlint_npm()",
		"markdownlint Node.js floor check",
		installDevToolsScriptPath,
	)
	if err != nil {
		return err
	}
	for _, needle := range []string{
		"no usable node binary was found.\" >&2\n    markdownlint_node_install_hint\n    exit 1",
		"found ${version}.\" >&2\n    markdownlint_node_install_hint\n    exit 1",
	} {
		if !strings.Contains(requireMarkdownlintNodeBody, needle) {
			return fmt.Errorf("%s must print Node.js upgrade instructions before exiting every markdownlint-cli Node.js floor failure path", installDevToolsScriptPath)
		}
	}
	requireMarkdownlintNPMBody, err := requireDelimitedText(
		installDevToolsScript,
		"require_markdownlint_npm() {\n",
		"\n}\n\necho \"Checking host tools...\"",
		"markdownlint npm check",
		installDevToolsScriptPath,
	)
	if err != nil {
		return err
	}
	for _, needle := range []string{
		"command -v npm &>/dev/null",
		"requires npm from a Node.js ${MARKDOWNLINT_NODE_VERSION_REQUIREMENT} installation.\" >&2\n  markdownlint_node_install_hint\n  exit 1",
	} {
		if !strings.Contains(requireMarkdownlintNPMBody, needle) {
			return fmt.Errorf("%s must print Node.js upgrade instructions before exiting the markdownlint-cli npm failure path", installDevToolsScriptPath)
		}
	}
	for _, needle := range []string{
		`GOBIN=/usr/local/bin go install "golang.org/x/tools/cmd/deadcode@${DEADCODE_VERSION}"`,
		`COPY tools/markdownlint/package.json tools/markdownlint/package-lock.json /usr/local/lib/workcell-markdownlint/`,
		`deadcode -h >/dev/null`,
		`npm ci --prefix /usr/local/lib/workcell-markdownlint --ignore-scripts --omit=dev`,
		`install -m 0444 /usr/local/lib/workcell-markdownlint/package-lock.json /usr/local/lib/workcell-markdownlint/node_modules/.workcell-package-lock.json`,
		`ln -sf /usr/local/lib/workcell-markdownlint/node_modules/.bin/markdownlint /usr/local/bin/markdownlint`,
		markdownlintDockerfileVersionCheck,
	} {
		if !strings.Contains(validatorDockerfile, needle) {
			return fmt.Errorf("%s must contain %q", cfg.ValidatorDockerfilePath, needle)
		}
	}
	return nil
}

// validateNodeProviderLock requires lockPath, a provider package-lock.json, to
// pin each package.json dependency exactly and every entry to an npm registry
// tarball with an integrity hash.
func validateNodeProviderLock(lockPath string, providersPackageJSON, providersPackageLock map[string]any) error {
	rootPackage, _ := providersPackageLock["packages"].(map[string]any)
	rootDependencies, _ := rootPackage[""].(map[string]any)
	expectedDependencies, _ := providersPackageJSON["dependencies"].(map[string]any)
	actualDependencies, _ := rootDependencies["dependencies"].(map[string]any)
	if len(actualDependencies) != len(expectedDependencies) {
		return fmt.Errorf("%s root dependencies do not match package.json", lockPath)
	}
	for name, expected := range expectedDependencies {
		if actualDependencies[name] != expected {
			return fmt.Errorf("%s root dependencies do not match package.json", lockPath)
		}
	}
	for packageName, expectedVersionAny := range expectedDependencies {
		expectedVersion, _ := expectedVersionAny.(string)
		pkgEntry, ok := rootPackage["node_modules/"+packageName].(map[string]any)
		if !ok {
			return fmt.Errorf("%s: missing pinned provider package entry for %s", lockPath, packageName)
		}
		if version, _ := pkgEntry["version"].(string); version != expectedVersion {
			return fmt.Errorf("%s: pinned provider package %s is %s, expected %s", lockPath, packageName, version, expectedVersion)
		}
		if integrity, _ := pkgEntry["integrity"].(string); integrity == "" {
			return fmt.Errorf("%s: pinned provider package %s is missing an integrity hash", lockPath, packageName)
		}
		if resolved, _ := pkgEntry["resolved"].(string); !strings.HasPrefix(resolved, "https://registry.npmjs.org/") {
			return fmt.Errorf("%s: pinned provider package %s uses an unexpected source: %q", lockPath, packageName, resolved)
		}
	}
	for packagePath, rawEntry := range rootPackage {
		if packagePath == "" {
			continue
		}
		entry, _ := rawEntry.(map[string]any)
		if link, _ := entry["link"].(bool); link {
			return fmt.Errorf("%s: linked npm dependencies are not allowed in the provider lockfile: %s", lockPath, packagePath)
		}
		if integrity, _ := entry["integrity"].(string); integrity == "" {
			return fmt.Errorf("%s: provider lockfile entry is missing integrity data: %s", lockPath, packagePath)
		}
		if resolved, _ := entry["resolved"].(string); !strings.HasPrefix(resolved, "https://registry.npmjs.org/") {
			return fmt.Errorf("%s: provider lockfile entry uses an unexpected source (%s): %q", lockPath, packagePath, resolved)
		}
	}
	return nil
}

func rejectInstallScriptAptPackages(text, path string, disallowedPackages ...string) error {
	scanText := strings.ReplaceAll(text, "\\\n", " ")
	disallowed := map[string]struct{}{}
	for _, pkg := range disallowedPackages {
		disallowed[pkg] = struct{}{}
	}
	tokenREs := []struct {
		label string
		re    *regexp.Regexp
	}{
		{
			label: "append_unique_apt",
			re:    regexp.MustCompile(`(?m)^\s*append_unique_apt\s+([^\n#]+)`),
		},
		{
			label: "apt_missing",
			re:    regexp.MustCompile(`(?m)^\s*apt_missing\+\=\(([^)]*)\)`),
		},
		{
			label: "apt-get install",
			re:    regexp.MustCompile(`(?m)(?:^|&&)\s*(?:sudo\s+)?apt-get\s+install(?:\s+-[A-Za-z0-9-]+)*\s+([^\n#]+)`),
		},
	}
	for _, tokenRE := range tokenREs {
		for _, match := range tokenRE.re.FindAllStringSubmatch(scanText, -1) {
			for _, field := range strings.Fields(match[1]) {
				token := strings.Trim(field, `"'`)
				for _, separator := range []string{"=", ":", "/"} {
					if index := strings.Index(token, separator); index >= 0 {
						token = token[:index]
					}
				}
				if _, ok := disallowed[token]; ok {
					return fmt.Errorf("%s must not add %s to the Linux apt package set through %s", path, token, tokenRE.label)
				}
			}
		}
	}
	return nil
}

func requireNoRegistryBootstrapMCP(text, path string) error {
	disallowedFragments := []string{
		"npx",
		"npm exec",
		"pnpm dlx",
		"yarn dlx",
		"bunx",
		"@upstash/context7-mcp",
		"exa-mcp-server",
	}
	lines := strings.Split(text, "\n")
	for _, line := range lines {
		line = tomlsubset.StripComment(line)
		lower := strings.ToLower(line)
		for _, fragment := range disallowedFragments {
			if strings.Contains(lower, fragment) {
				return fmt.Errorf("%s must not seed mutable registry-backed MCP commands; found %q", path, line)
			}
		}
	}
	return nil
}
