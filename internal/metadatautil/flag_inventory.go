// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/omkhar/workcell/internal/adapters"
	"github.com/omkhar/workcell/internal/rootio"
)

// The flag inventory binds each certified and uncertified adapter's CLI options
// to its manifest. scripts/check-flag-inventory.sh renders the certified
// tests/fixtures/flags/<id>.txt from the CLI help in the runtime image; an
// uncertified CLI is only in the runtime-uncertified image, so its fixture is
// written from that image by hand. CheckFlagInventory fails on unclassified
// flags of either tier.

var (
	// An option line starts with at most six spaces of indentation, so the
	// deeper-indented description text that names other flags is not read. A
	// wrapped description line at that depth can start with a flag and end a
	// sentence ("      --amp-env."); it is read as that flag, never dropped.
	helpOptionLinePattern = regexp.MustCompile(`^ {1,6}(-{1,2}[A-Za-z0-9][A-Za-z0-9-]*(?:, *-{1,2}[A-Za-z0-9][A-Za-z0-9-]*)*)(?:[ =<\[]|\.?$)`)
	// helpOptionLikePattern matches a line that starts like an option line, as
	// "  -?", "--x" or "  --[no-]color" do. One that helpOptionLinePattern does not
	// match uses syntax the parser does not read, so the inventory fails instead
	// of dropping or truncating a name.
	helpOptionLikePattern = regexp.MustCompile(`^ {0,6}-{1,2}\S`)
	// helpAliasesPattern matches the clap and yargs alias list of a command,
	// and the "[alias: ...]" list that amp prints on the command line.
	helpAliasesPattern = regexp.MustCompile(`\[alias(?:es)?: ([a-z][a-z0-9, -]*)\]`)
	// The stamp is a stable X.Y.Z pin or a build-stamped uncertified npm pin.
	flagFixtureStampRE = regexp.MustCompile(`(?m)^# ([a-z][a-z0-9-]*)-version: ([0-9]+\.[0-9]+\.[0-9]+|` + buildStampedVersionExpr + `)$`)
)

// FlagFixturePath is the checked-in inventory of one adapter.
func FlagFixturePath(root, id string) string {
	return filepath.Join(root, "tests", "fixtures", "flags", id+".txt")
}

// ParseHelpFlags returns the sorted unique option tokens that CLI help text
// declares (clap, commander, and yargs layouts).
func ParseHelpFlags(help string) ([]string, error) {
	var flags []string
	for _, line := range strings.Split(help, "\n") {
		match := helpOptionLinePattern.FindStringSubmatch(line)
		if match == nil {
			if helpOptionLikePattern.MatchString(line) {
				return nil, fmt.Errorf("help option line %q uses syntax the inventory does not read", line)
			}
			continue
		}
		tokens := strings.Split(match[1], ",")
		// Options up to the two-space gap before the description all count.
		declaration, _, _ := strings.Cut(line[len(match[0])-1:], "  ")
		for _, field := range strings.Fields(declaration) {
			if strings.HasPrefix(field, "-") {
				tokens = append(tokens, strings.TrimRight(strings.SplitN(field, "=", 2)[0], ","))
			}
		}
		for _, token := range tokens {
			token = strings.TrimSpace(token)
			if !adapters.FlagPattern.MatchString(token) {
				return nil, fmt.Errorf("help option line %q lists an option that the inventory does not read", line)
			}
			flags = append(flags, token)
		}
	}
	slices.Sort(flags)
	return slices.Compact(flags), nil
}

// ParseHelpCommands returns the command names in the first "Commands:" block of
// CLI help (clap, commander, and yargs layouts). Top-level help comes first in
// the probe output, so that block is the top-level command list. The result
// holds every alias spelling ("stop|kill", "[aliases: e]") beside its command.
func ParseHelpCommands(help, binary string) ([]string, error) {
	pattern := regexp.MustCompile(`^ {2}(?:` + regexp.QuoteMeta(binary) + ` )?([a-z][a-z0-9-]*(?:\|[a-z][a-z0-9-]*)*)(?: |$)`)
	var commands []string
	in := false
	for _, line := range strings.Split(help, "\n") {
		switch {
		case !in:
			in = strings.TrimSpace(line) == "Commands:"
		case line != "" && line[0] != ' ':
			return commands, nil
		default:
			// "gemini [query..]  ...  [default]" is the default command, not a
			// subcommand. A command that only shares the binary name is one.
			match := pattern.FindStringSubmatch(line)
			switch {
			case match == nil && len(line) > 2 && line[1] == ' ' && line[2] != ' ':
				return nil, fmt.Errorf("help command line %q uses syntax the inventory does not read", line)
			case match != nil && (match[1] != binary || !isYargsDefaultCommand(line)):
				commands = append(commands, strings.Split(match[1], "|")...)
			}
			// clap and yargs print aliases at the end of the first or a later
			// line. amp prints them on a top-level command line only; its deeper
			// lines are subcommands, whose aliases are not top-level words.
			if strings.Contains(line, "[aliases:") || match != nil && strings.Contains(line, "[alias:") {
				aliases := helpAliasesPattern.FindStringSubmatch(line)
				if aliases == nil {
					return nil, fmt.Errorf("help command line %q has an alias list the inventory does not read", line)
				}
				for _, alias := range strings.Split(aliases[1], ",") {
					commands = append(commands, strings.TrimSpace(alias))
				}
			}
		}
	}
	return commands, nil
}

// isYargsDefaultCommand reports whether a help command line ends with the
// word "[default]", as yargs marks its default command.
func isYargsDefaultCommand(line string) bool {
	words := strings.Fields(line)
	return len(words) > 0 && words[len(words)-1] == "[default]"
}

// RenderFlagFixture renders the fixture for adapter m at the pinned version.
func RenderFlagFixture(m adapters.Manifest, version string, flags []string) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "# Option inventory for the PINNED runtime %s CLI. The stamp must equal the pin.\n", m.Binary)
	fmt.Fprintf(&b, "# %s-version: %s\n", m.ID, version)
	regenerate := "scripts/check-flag-inventory.sh --write"
	if m.Tier == "uncertified" {
		// The probe image of check-flag-inventory.sh has no uncertified CLI.
		regenerate = "workcell-citools flag-inventory write with the help from the runtime-uncertified image"
	}
	fmt.Fprintf(&b, "# Regenerate: %s. Classify: adapters/%s/adapter.toml [flags].\n", regenerate, m.ID)
	for _, flag := range flags {
		b.WriteString(flag + "\n")
	}
	return []byte(b.String())
}

// FlagInventoryPlan prints one line per certified adapter:
// "<id> <binary> [<subcommand>...]".
func FlagInventoryPlan(root string) (string, error) {
	manifests, err := certifiedManifests(root)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, m := range manifests {
		b.WriteString(strings.Join(append([]string{m.ID, m.Binary}, m.Flags.Subcommands...), " ") + "\n")
	}
	return b.String(), nil
}

// RenderFlagFixtureFromHelp renders the fixture for adapter id from its help
// output files, stamped with the current pin.
func RenderFlagFixtureFromHelp(root, id string, helpPaths []string) ([]byte, error) {
	manifests, err := inventoriedManifests(root)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(manifests, func(m adapters.Manifest) bool { return m.ID == id })
	if i < 0 {
		return nil, fmt.Errorf("no certified or uncertified adapter %q", id)
	}
	var help strings.Builder
	for _, path := range helpPaths {
		data, err := rootio.ReadFileNoFollow(path, "CLI help output", flagHelpMaxBytes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		help.Write(data)
		help.WriteByte('\n')
	}
	fixture, unclassified, err := renderFlagFixtureFromHelpText(root, manifests[i], help.String())
	if err == nil && len(unclassified) > 0 {
		err = fmt.Errorf("%s help lists command %q; add it to [flags] subcommands, other_commands or deny_commands in adapters/%s/adapter.toml", id, unclassified[0], id)
	}
	return fixture, err
}

// renderFlagFixtureFromHelpText renders the fixture of adapter m from its
// help text. It also returns each command of the help, in help order and
// once, that m does not list in subcommands, other_commands or deny_commands.
func renderFlagFixtureFromHelpText(root string, m adapters.Manifest, help string) ([]byte, []string, error) {
	version, err := adapterPin(root, m)
	if err != nil {
		return nil, nil, err
	}
	commands, err := ParseHelpCommands(help, m.Binary)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", m.ID, err)
	}
	if len(commands) == 0 && len(m.Flags.Subcommands)+len(m.Flags.OtherCommands)+len(m.Flags.DenyCommands) > 0 {
		return nil, nil, fmt.Errorf("%s help lists no commands; the help layout changed", m.ID)
	}
	var unclassified []string
	for _, command := range commands {
		if !slices.Contains(m.Flags.Subcommands, command) && !slices.Contains(m.Flags.OtherCommands, command) &&
			!slices.Contains(m.Flags.DenyCommands, command) && !slices.Contains(unclassified, command) {
			unclassified = append(unclassified, command)
		}
	}
	flags, err := ParseHelpFlags(help)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", m.ID, err)
	}
	if len(flags) == 0 {
		return nil, nil, fmt.Errorf("%s help declares no flags", m.ID)
	}
	return RenderFlagFixture(m, version, flags), unclassified, nil
}

// WriteFlagFixture renders adapter id's fixture and replaces it through a
// no-follow parent, so a symlinked directory cannot redirect the write. It
// creates and syncs a missing fixture directory, as the old mkdir -p did.
func WriteFlagFixture(root, id string, helpPaths []string) error {
	fixture, err := RenderFlagFixtureFromHelp(root, id, helpPaths)
	if err != nil {
		return err
	}
	dir := filepath.Dir(FlagFixturePath(root, id))
	grandparent, _, err := rootio.OpenParentDirectoryNoFollow(dir)
	if err != nil {
		return err
	}
	defer grandparent.Close()
	if err := rootio.MkdirAllSyncedAt(grandparent, filepath.Base(dir), 0o755); err != nil {
		return err
	}
	parent, path, err := rootio.OpenParentDirectoryNoFollow(FlagFixturePath(root, id))
	if err != nil {
		return err
	}
	defer parent.Close()
	return rootio.WriteFileAtomicAtNoFollow(parent, filepath.Base(path), fixture, 0o600, ".flag-fixture-")
}

// CompareFlagFixture fails when adapter id's fixture, read without following a
// symlink, differs from the one its help renders.
func CompareFlagFixture(root, id string, helpPaths []string) error {
	want, err := RenderFlagFixtureFromHelp(root, id, helpPaths)
	if err != nil {
		return err
	}
	path := FlagFixturePath(root, id)
	got, err := rootio.ReadFileNoFollow(path, "flag fixture", 1<<20)
	if err != nil {
		return err
	}
	if string(got) != string(want) {
		return fmt.Errorf("%s differs from the rendered inventory:\n%s", path, want)
	}
	return nil
}

// CheckFlagInventory fails when a certified or uncertified adapter has no
// fixture, a fixture stamp differs from the provider pin, or a fixture flag is
// in neither the manifest's [flags] allow nor deny list.
func CheckFlagInventory(root string) error {
	manifests, err := inventoriedManifests(root)
	if err != nil {
		return err
	}
	var problems []string
	for _, m := range manifests {
		path := FlagFixturePath(root, m.ID)
		version, flags, err := readFlagFixture(path, m.ID)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		pin, err := adapterPin(root, m)
		if err != nil {
			return err
		}
		if version != pin {
			problems = append(problems, fmt.Sprintf("%s: stamp %s does not match the %s pin %s; run scripts/check-flag-inventory.sh --write", path, version, m.ID, pin))
		}
		for _, flag := range flags {
			if !slices.Contains(m.Flags.Allow, flag) && !slices.Contains(m.Flags.Deny, flag) {
				problems = append(problems, fmt.Sprintf("%s: flag %s is not classified; add it to [flags] allow or deny in adapters/%s/adapter.toml", path, flag, m.ID))
			}
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n"))
	}
	return nil
}

// RestampFlagFixtures sets each inventoried fixture's stamp to the current pin
// and leaves its flags unchanged. Container smoke then proves the flags. It
// reads, validates and replaces each fixture through one no-follow parent
// descriptor, so a swapped symlink cannot redirect the replacement.
func RestampFlagFixtures(root string) error {
	manifests, err := inventoriedManifests(root)
	if err != nil {
		return err
	}
	for _, m := range manifests {
		pin, err := adapterPin(root, m)
		if err != nil {
			return err
		}
		if err := restampFlagFixture(FlagFixturePath(root, m.ID), m.ID, pin); err != nil {
			return err
		}
	}
	return nil
}

func restampFlagFixture(path, id, pin string) error {
	parent, cleaned, err := rootio.OpenParentDirectoryNoFollow(path)
	if err != nil {
		return err
	}
	defer parent.Close()
	name := filepath.Base(cleaned)
	data, err := rootio.ReadFileAtNoFollow(parent, name, "flag fixture", 1<<20)
	if err != nil {
		return err
	}
	if _, _, err := parseFlagFixture(path, id, data); err != nil {
		return err
	}
	updated := flagFixtureStampRE.ReplaceAllString(string(data), "# ${1}-version: "+pin)
	if updated == string(data) {
		return nil
	}
	return rootio.WriteFileAtomicAtNoFollow(parent, name, []byte(updated), 0o600, ".flag-restamp-")
}

func readFlagFixture(path, id string) (string, []string, error) {
	// An untrusted checkout can swap the fixture for a symlink to a host file.
	data, err := rootio.ReadFileNoFollow(path, "flag fixture", 1<<20)
	if err != nil {
		return "", nil, err
	}
	return parseFlagFixture(path, id, data)
}

func parseFlagFixture(path, id string, data []byte) (string, []string, error) {
	stamps := flagFixtureStampRE.FindAllStringSubmatch(string(data), -1)
	if len(stamps) != 1 || stamps[0][1] != id {
		return "", nil, fmt.Errorf("%s: want exactly one \"# %s-version: X.Y.Z\" stamp", path, id)
	}
	var flags []string
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		if !adapters.FlagPattern.MatchString(line) {
			return "", nil, fmt.Errorf("%s: invalid flag line %q", path, line)
		}
		flags = append(flags, line)
	}
	if len(flags) == 0 {
		return "", nil, fmt.Errorf("%s: no flags", path)
	}
	return stamps[0][2], flags, nil
}

func certifiedManifests(root string) ([]adapters.Manifest, error) {
	return manifestsOfTier(root, "certified")
}

// inventoriedManifests returns every adapter whose CLI has a flag fixture: the
// certified and the uncertified ones.
func inventoriedManifests(root string) ([]adapters.Manifest, error) {
	return manifestsOfTier(root, "certified", "uncertified")
}

func manifestsOfTier(root string, tiers ...string) ([]adapters.Manifest, error) {
	all, err := adapters.LoadManifests(filepath.Join(root, "adapters"))
	if err != nil {
		return nil, err
	}
	var out []adapters.Manifest
	for _, m := range all {
		if slices.Contains(tiers, m.Tier) {
			out = append(out, m)
		}
	}
	return out, nil
}

// adapterPin reads the version the existing pin owners hold for adapter m. An
// uncertified npm CLI is pinned apart from the Tier 1 provider packages.
func adapterPin(root string, m adapters.Manifest) (string, error) {
	if m.Install.Method == "npm" {
		var pkg providersPackageJSON
		packages := "providers"
		if m.Tier == "uncertified" {
			packages = "providers-uncertified"
		}
		path := filepath.Join(root, "runtime", "container", packages, "package.json")
		if err := readJSONFile(path, &pkg); err != nil {
			return "", err
		}
		if version := pkg.Dependencies[m.Install.Package]; version != "" {
			return version, nil
		}
		return "", fmt.Errorf("%s does not pin %s", path, m.Install.Package)
	}
	return ExtractDockerfileArg(filepath.Join(root, "runtime", "container", "Dockerfile"), m.Install.VersionArg)
}
