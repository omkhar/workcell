// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package providerpolicy

import (
	"slices"
	"strings"
)

// claudeLifecycleCommands and copilotControlCommands are the reviewed
// top-level commands that the Claude and Copilot policies refuse.
var (
	claudeLifecycleCommands = []string{"install", "update", "upgrade", "purge"}
	copilotControlCommands  = []string{"config", "init", "login", "logout", "mcp", "plugin", "sandbox", "skill", "update"}
	// The value-taking options that the copilot policy reads.
	copilotValueOptions = []string{"-p", "--prompt", "--model"}
)

// checkCommand refuses a top-level command of the claude, copilot or gemini
// policy that a reviewed list or denyCommands, the manifest [flags]
// deny_commands list, names. The provider refresh adds each new command of the
// CLI help to deny_commands (see metadatautil.ReconcileFlagInventory), so a
// command runs only after a person moves it to subcommands or other_commands.
// It reads each argument that the CLI can dispatch as its command
// (dispatchWords). The codex policy reads the Codex command words itself.
func checkCommand(id string, args []string, denyCommands []string) error {
	afterDashDash := false
	var reviewed, valueOptions []string
	reviewedMessage := ""
	switch id {
	case "claude":
		// commander also dispatches the first operand after a bare --.
		afterDashDash, reviewed = true, claudeLifecycleCommands
		reviewedMessage = "Workcell blocked Claude lifecycle command: "
	case "copilot":
		reviewed, valueOptions = copilotControlCommands, copilotValueOptions
		reviewedMessage = "Workcell blocked Copilot lifecycle/control-plane command: "
	}
	for _, word := range dispatchWords(args, afterDashDash, valueOptions) {
		if slices.Contains(reviewed, word) {
			return refuse(reviewedMessage + word)
		}
		if slices.Contains(denyCommands, word) {
			return refuse(unreviewedCommand(id, word))
		}
	}
	return nil
}

// unreviewedCommand is the refusal text for a deny_commands entry.
func unreviewedCommand(id, word string) string {
	return "Workcell blocked a " + id + " command that no review allowed: " + word + " (adapters/" + id + "/adapter.toml [flags] deny_commands)"
}

// dispatchWords returns each argument that a commander or yargs CLI can read
// as its top-level command. The parser dispatches only the first word that
// no option owns; a later word is an argument. The policy does not know which
// option takes a value, so a word right after an option without an attached
// value can be that value or the command: the scan returns it and reads on.
// The word after one of valueOptions, the options that the policy knows take
// one value, is that value. A bare -- ends the scan; afterDashDash also
// returns the word after it, because commander dispatches it
// (`claude -- update`).
func dispatchWords(args []string, afterDashDash bool, valueOptions []string) []string {
	var words []string
	afterOption := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case slices.Contains(valueOptions, arg):
			i++
			afterOption = false
			continue
		case arg == "--":
			if afterDashDash && i+1 < len(args) {
				words = append(words, args[i+1])
			}
			return words
		case len(arg) > 1 && arg[0] == '-':
			afterOption = !strings.Contains(arg, "=")
			continue
		}
		words = append(words, arg)
		if !afterOption {
			return words
		}
		afterOption = false
	}
	return words
}
