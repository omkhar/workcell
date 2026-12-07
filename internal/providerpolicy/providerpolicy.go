// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

// Package providerpolicy holds every provider argument policy of the runtime:
// the reviewed policies of the certified adapters (codex, claude, gemini and
// copilot) and the manifest allowlist of each uncertified adapter. The
// container entrypoint and the provider wrapper run it through
// workcell-provider-policy before they start a provider.
//
// The policies compare bytes. Lowercasing folds ASCII letters only, and a
// character class means its C-locale (POSIX) set, because the runtime image
// sets no locale.
package providerpolicy

import (
	"slices"
	"strings"
)

// Session is the launch context that the policies read.
type Session struct {
	// Mode is WORKCELL_MODE. An empty mode is strict.
	Mode string
	// AgentUI is AGENT_UI. An empty value is cli.
	AgentUI string
	// WrapperContext is WORKCELL_WRAPPER_CONTEXT. The provider wrapper sets 1.
	WrapperContext string
	// CallerIsPID1 is true when the caller is the container init process.
	CallerIsPID1 bool
}

func (s Session) mode() string {
	if s.Mode == "" {
		return "strict"
	}
	return s.Mode
}

// allowsBreakglass reports whether the reviewed policies stand down. Only the
// PID 1 entrypoint may honor breakglass. The provider wrapper sets
// WORKCELL_WRAPPER_CONTEXT=1, so a nested launch cannot enable it again.
func (s Session) allowsBreakglass() bool {
	return s.WrapperContext != "1" && s.CallerIsPID1 && s.mode() == "breakglass"
}

// Adapter is the generated policy data of one supported adapter.
type Adapter struct {
	// Tier is the manifest tier: certified or uncertified.
	Tier string
	// Allow and OtherCommands are the [flags] lists of an uncertified
	// adapter. Deny is the [flags] deny list of every adapter: a certified
	// policy refuses each entry too, after its own reviewed checks.
	// DenyCommands is the [flags] deny_commands list of every adapter: each
	// policy refuses each command in it (checkCommand, ManifestArgs).
	Allow, Deny, OtherCommands, DenyCommands []string
}

// Refusal is a policy decision to stop the launch. Its message is the
// operator text.
type Refusal struct{ Message string }

func (r *Refusal) Error() string { return r.Message }

func refuse(message string) error { return &Refusal{Message: message} }

// ValidateCommand checks the full command of the entrypoint: argv[0] must be
// expected, and the policy of expected checks the remaining arguments. An
// empty argv starts the default command.
func ValidateCommand(expected string, argv []string, s Session, adapters map[string]Adapter) error {
	if len(argv) == 0 {
		return nil
	}
	if argv[0] != expected {
		return refuse("Workcell blocked non-provider command: " + argv[0] + " (use the host launcher --allow-arbitrary-command path only for lower-assurance boundary debugging).")
	}
	args := argv[1:]
	switch expected {
	case "codex", "claude", "copilot", "gemini":
		return Check(expected, args, s, adapters)
	}
	// A provider without a reviewed policy runs only as an uncertified
	// adapter, behind its manifest allowlist.
	if a, ok := adapters[expected]; !ok || a.Tier != "uncertified" {
		return refuse("Workcell has no provider policy for: " + expected)
	}
	return ManifestArgs(expected, args, adapters)
}

// Check runs the provider policy of id over the provider arguments args. The
// provider wrapper calls it after it fixes the launch target.
func Check(id string, args []string, s Session, adapters map[string]Adapter) error {
	deny := adapters[id].Deny
	switch id {
	case "claude", "gemini", "copilot":
		if s.allowsBreakglass() {
			break
		}
		if err := checkCommand(id, args, adapters[id].DenyCommands); err != nil {
			return err
		}
	}
	switch id {
	case "codex":
		return codex(args, s, deny, adapters[id].DenyCommands)
	case "claude":
		return claude(args, s, deny)
	case "gemini":
		return gemini(args, s, deny)
	case "copilot":
		return copilot(args, s, deny)
	}
	return ManifestArgs(id, args, adapters)
}

// ManifestArgs passes the provider arguments of uncertified adapter id only
// through its manifest [flags]. An option, compared before any "=value", must
// be in allow and not in deny. A word that names one of other_commands or
// deny_commands is refused. This is the only policy for a CLI that no review certified, so it
// applies in every mode, breakglass included.
func ManifestArgs(id string, args []string, adapters map[string]Adapter) error {
	a, ok := adapters[id]
	if !ok || a.Tier != "uncertified" || len(a.Allow) == 0 {
		return refuse("Workcell has no manifest [flags] allow list for adapter: " + id)
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			name := beforeEqual(arg)
			if slices.Contains(a.Deny, name) {
				return refuse("Workcell blocked a denied " + id + " option: " + name)
			}
			if !slices.Contains(a.Allow, name) {
				return refuse("Workcell blocked a " + id + " option that its manifest does not allow: " + name)
			}
		} else if slices.Contains(a.OtherCommands, arg) || slices.Contains(a.DenyCommands, arg) {
			return refuse("Workcell blocked a " + id + " command that its manifest does not allow: " + arg)
		}
	}
	return nil
}

// claude is the reviewed Claude Code argument policy. deny is the manifest
// deny list of the adapter (see manifestDenied).
func claude(args []string, s Session, deny []string) error {
	if s.allowsBreakglass() {
		return nil
	}
	afterBareOption := false
	for _, arg := range args {
		// Claude reads everything after a bare -- as prompt text, unless the
		// option before it takes a value: `--debug-file -- --permission-mode x`
		// names the file "--" and then applies the mode. Arity is unknown
		// here, so a -- right after a bare option never ends the scan.
		if arg == "--" && !afterBareOption {
			break
		}
		afterBareOption = strings.HasPrefix(arg, "-") && !strings.Contains(arg, "=")
		if !strings.HasPrefix(arg, "-") {
			continue // checkCommand owns the command words
		}
		name, _, attached := strings.Cut(arg, "=")
		switch {
		case slices.Contains(claudeUnsafeOptions, name):
			if attached {
				return refuse("Workcell blocked unsafe Claude override: " + name)
			}
			return refuse("Workcell blocked unsafe Claude override: " + arg)
		case name == "--permission-mode":
			return refuse("Workcell blocked Claude autonomy override: use the host workcell --agent-autonomy option instead.")
		case name == "--cloud", name == "--remote", name == "--environment":
			// Cloud sessions leave the sandbox.
			return refuse("Workcell blocked Claude cloud execution: " + name)
		case name == "--discard-unpushed", name == "--force-remove-worktree", name == "--trust-workspace":
			// These delete unpushed work or skip the workspace trust prompt.
			return refuse("Workcell blocked unsafe Claude override: " + name)
		default:
			// commander compares option names exactly.
			if shown, ok := manifestDenied(deny, arg, exactName, ClaudeBooleanShorts); ok {
				return refuse("Workcell blocked unsafe Claude override: " + shown)
			}
		}
	}
	return nil
}

// ClaudeBooleanShorts are the allowed short options of the pinned Claude CLI
// that take no value, so commander reads the next letter of a bundled group
// as one more option. -d, -n, -r and -w take a value or an optional value.
const ClaudeBooleanShorts = "chpv"

var claudeUnsafeOptions = []string{
	"--dangerously-skip-permissions", "--allow-dangerously-skip-permissions", "--add-dir",
	"--allowedTools", "--allowed-tools", "--mcp-config", "--plugin-dir", "--plugin-url",
	"--settings", "--setting-sources", "--system-prompt", "--system-prompt-file",
	"--append-system-prompt", "--append-system-prompt-file", "--append-subagent-system-prompt",
	"--append-subagent-system-prompt-file", "--agents", "--permission-prompt-tool",
}

// gemini is the reviewed Gemini CLI argument policy. deny is the manifest
// deny list of the adapter (see manifestDenied).
func gemini(args []string, s Session, deny []string) error {
	if s.allowsBreakglass() {
		return nil
	}
	const autonomy = "Workcell blocked Gemini autonomy override: use the host workcell --agent-autonomy option instead."
	// yargs gives a -- right after -r or -w, which take a value with no
	// nargs, to that option as its value and reads on (-r -- -y sets yolo).
	afterBareValue := false
	for _, arg := range args {
		if arg == "--" && !afterBareValue { // yargs: a bare -- ends options; --- is a positional
			break
		}
		afterBareValue = len(arg) > 1 && arg[0] == '-' && arg[1] != '-' && strings.ContainsAny(arg[len(arg)-1:], "rwRW")
		arg = geminiYargsArg(arg)
		lower := asciiLower(arg)
		// yargs also accepts the camel-case spelling of a dashed option
		// (--allowedTools for --allowed-tools). Drop the dashes after the
		// leading -- so each spelling reaches the same key.
		key := lower
		if strings.HasPrefix(lower, "--") {
			key = geminiKey(lower)
		}
		switch {
		case geminiUnsafeKey(key), geminiUnsafeKey(geminiDotName(key)):
			return refuse("Workcell blocked unsafe Gemini override: " + arg)
		case len(key) >= 2 && key[0] == '-' && key[1] != '-':
			// yargs-parser 21 reads each letter of a group as an option,
			// also after one that takes a value: -dy and -my both set
			// yolo. It stops only before a character that is not a word
			// character (-m=x, -m.x): the rest is the value. It also stops
			// at a numeric rest (-m5) and before a non-ASCII character
			// (-déy); the scan reads on at both, which only refuses more.
			for i := 1; i < len(lower); i++ {
				if lower[i] == 'y' || lower[i] == 's' {
					return refuse("Workcell blocked unsafe Gemini override: " + arg)
				}
				if i+1 < len(arg) && arg[i+1] < 0x80 && !isWordByte(arg[i+1]) {
					break
				}
			}
		case key == "--approvalmode", strings.HasPrefix(key, "--approvalmode="), strings.HasPrefix(key, "--approvalmode."):
			// Refuse the bare form too. yargs reads a bare --approval-mode
			// as an empty value, and the host sets the mode with
			// --agent-autonomy.
			return refuse(autonomy)
		case strings.HasPrefix(arg, "--"):
			// Compare the yargs key, so each spelling of a denied option
			// meets it. yargs also reads --no-NAME as NAME set to false, for
			// every option, so the negation of a denied option is refused too.
			_, denied := manifestDenied(deny, arg, geminiDenyKey, "")
			if negated, ok := strings.CutPrefix(lower, "--no-"); ok && !denied {
				_, denied = manifestDenied(deny, "--"+negated, geminiDenyKey, "")
			}
			if denied {
				return refuse("Workcell blocked unsafe Gemini override: " + arg)
			}
		}
		if yargsShortGroupDenied(deny, arg) {
			return refuse("Workcell blocked unsafe Gemini override: " + arg)
		}
	}
	return nil
}

// geminiKey folds a long option to the key that yargs sets: ASCII lowercase,
// with no - or _ after the leading -- (camel-case expansion drops both).
func geminiKey(option string) string {
	lower := asciiLower(option)
	return "--" + strings.NewReplacer("-", "", "_", "").Replace(strings.TrimPrefix(lower, "--"))
}

// geminiDotName drops the part of the name of a folded key from its first dot.
// yargs reads --NAME.SUB as the key NAME (dot notation), so --yolo.x sets
// yolo.
func geminiDotName(key string) string {
	name, value, attached := strings.Cut(key, "=")
	if base, _, ok := strings.Cut(name, "."); ok {
		name = base
	}
	if attached {
		return name + "=" + value
	}
	return name
}

// geminiDenyKey is the fold that compares a long option with a manifest deny
// entry: the yargs key without its dot-notation part.
func geminiDenyKey(option string) string { return geminiDotName(geminiKey(option)) }

func geminiUnsafeKey(key string) bool {
	if !strings.HasPrefix(key, "--") {
		return false
	}
	rest := key[2:]
	// Bash under a UTF-8 locale lowercased U+0130 to i and U+212A to k, so a
	// long option name with a control or non-ASCII byte is refused.
	if strings.Contains(rest, "dangerously") || hasUnsafeByte(beforeEqual(rest)) {
		return true
	}
	if i := strings.Index(rest, "bypass"); i >= 0 && strings.Contains(rest[i+len("bypass"):], "permission") {
		return true
	}
	name := beforeEqual(key)
	switch name {
	case "--sandbox", "--adddir", "--includedirectories", "--allowedtools", "--policy", "--adminpolicy", "--yolo",
		// --skip-trust trusts the workspace, as the denied Claude --trust-workspace.
		"--skiptrust",
		// yargs reads --no-policy as the array [false], which the CLI reads
		// as the path "false".
		"--nopolicy", "--noadminpolicy", "--noallowedtools", "--noincludedirectories",
		// Hidden test and internal options: --fake-responses scripts the model
		// replies, --record-responses writes a file, --isCommand skips the
		// sandbox and auth setup.
		"--fakeresponses", "--fakeresponsesnonstrict", "--recordresponses", "--iscommand":
		return true
	}
	return false
}

// copilot is the reviewed GitHub Copilot CLI argument policy. deny is the manifest
// deny list of the adapter (see manifestDenied).
func copilot(args []string, s Session, deny []string) error {
	if s.allowsBreakglass() {
		return nil
	}
	const unsafe = "Workcell blocked unsafe Copilot override: "
	expectValue := false
	for _, arg := range args {
		if expectValue {
			if strings.HasPrefix(arg, "-") {
				return refuse(unsafe + arg)
			}
			expectValue = false
			continue
		}
		if !strings.HasPrefix(arg, "-") {
			continue // checkCommand owns the command words
		}
		lowerName, _, attached := strings.Cut(asciiLower(arg), "=")
		// A long option name with a control or non-ASCII byte is refused, as
		// in Gemini.
		if slices.Contains(copilotUnsafeOptions, lowerName) || (strings.HasPrefix(arg, "--") && hasUnsafeByte(lowerName)) {
			if attached {
				return refuse(unsafe + beforeEqual(arg))
			}
			return refuse(unsafe + arg)
		}
		switch {
		case arg == "-p", arg == "--prompt", arg == "--model":
			expectValue = true
		case strings.HasPrefix(arg, "-p") && len(arg) > 2:
			if v := arg[2:]; strings.HasPrefix(v, "-") {
				return refuse(unsafe + v)
			}
		case strings.HasPrefix(arg, "--prompt="):
			if v := arg[len("--prompt="):]; strings.HasPrefix(v, "-") {
				return refuse(unsafe + v)
			}
		case strings.HasPrefix(arg, "--model="):
		case arg == "-C", arg == "-i", arg == "-n", arg == "-r", arg == "-w", arg == "-A", arg == "-a":
			return refuse(unsafe + arg)
		case len(arg) > 2 && arg[0] == '-' && strings.Contains("CcinrwAa", arg[1:2]):
			return refuse(unsafe + arg[:2])
		case len(arg) > 2 && arg[0] == '-' && arg[1] != '-':
			return refuse("Workcell blocked bundled Copilot short options: " + arg)
		}
		// The policy compares long option names in lowercase, as above.
		if shown, ok := manifestDenied(deny, arg, asciiLower, ""); ok {
			return refuse(unsafe + shown)
		}
	}
	return nil
}

// copilotUnsafeOptions are compared lowercase, before any "=value".
var copilotUnsafeOptions = []string{
	"--acp", "--add-dir", "--add-github-mcp-tool", "--add-github-mcp-toolset", "--additional-mcp-config",
	"--agent", "--allow-all", "--allow-all-mcp-server-instructions", "--allow-all-paths",
	"--allow-all-tools", "--allow-all-urls", "--allow-tool", "--allow-url", "--assisted-approval",
	"--attachment", "--autopilot", "--available-tools", "--bash-env", "-c", "--choice", "--config-dir",
	"--connect", "--continue", "--decision", "--deny-tool", "--deny-url", "--disable-builtin-mcps", "--disable-mcp-server",
	"--disallow-temp-dir", "--dynamic-retrieval", "--enable-all-github-mcp-tools", "--enable-memory",
	"--excluded-tools", "--experimental", "--extension-sdk-path", "--host-compute-id",
	"--host-environment", "--interactive", "--log-dir", "--max-autopilot-continues", "--mcp-github-auth",
	"--mode", "--name", "--no-ask-user", "--no-auto-update", "--no-bash-env", "--no-custom-instructions",
	"--no-remote", "--no-remote-export", "--no-sandbox", "--output-format", "--plan", "--plugin-dir",
	"--remote", "--remote-export", "--resume", "--sandbox", "--secret-env-vars", "--session-id",
	"--share", "--share-gist", "--sync-session", "--trust-folder", "--worktree", "--yolo",
}
