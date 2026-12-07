// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package providerpolicy

import (
	"maps"
	"testing"
)

// withDenyCommands returns Adapters with commands added to the deny_commands
// list of each certified adapter, as a provider refresh adds a new command.
func withDenyCommands(commands ...string) map[string]Adapter {
	out := maps.Clone(Adapters)
	for _, id := range []string{"claude", "codex", "copilot", "gemini"} {
		a := out[id]
		a.DenyCommands = append(append([]string(nil), a.DenyCommands...), commands...)
		out[id] = a
	}
	return out
}

// TestUnreviewedCommandIsRefusedWhereTheCLIDispatchesIt proves that a
// deny_commands entry does not run in any argument position where the pinned
// CLI dispatches a command. Each "dispatches" form was run against the pinned
// CLIs: commander runs `claude --model opus auth` and `claude -- auth`, clap
// runs `codex hi mcp` and `copilot --log-level debug version`, and yargs runs
// `gemini --debug mcp list`.
func TestUnreviewedCommandIsRefusedWhereTheCLIDispatchesIt(t *testing.T) {
	t.Parallel()
	adapters := withDenyCommands("accept-program")
	refused := map[string][][]string{
		"claude": {
			{"accept-program"}, {"accept-program", "/usr/bin/git"}, {"--model", "opus", "accept-program"},
			{"--model=opus", "accept-program"}, {"--verbose", "accept-program"}, {"--", "accept-program"},
			{"--debug-file", "--", "accept-program"}, {"-p", "accept-program"},
		},
		"codex": {
			{"accept-program"}, {"hi", "accept-program"}, {"-m", "gpt-5", "hi", "accept-program"},
			{"--oss", "accept-program"}, {"-c", "model=x", "accept-program"},
		},
		"copilot": {
			{"accept-program"}, {"--log-level", "debug", "accept-program"}, {"--banner", "accept-program"},
			{"--model", "x", "accept-program"},
		},
		"gemini": {
			{"accept-program"}, {"--debug", "accept-program"}, {"-m", "x", "accept-program"},
		},
	}
	for id, forms := range refused {
		for _, args := range forms {
			if err := Check(id, args, Session{}, adapters); err == nil {
				t.Errorf("%s %q passed, want a refusal of the unreviewed command", id, args)
			}
			if err := Check(id, args, Session{}, Adapters); err != nil {
				t.Errorf("%s %q without the deny_commands entry: %v", id, args, err)
			}
		}
	}
	// A later word is an argument of a dispatched command or prompt text.
	passes := map[string][][]string{
		"claude":  {{"mcp", "accept-program"}, {"plugin", "install", "x"}, {"fix it", "accept-program"}, {"--", "fix it", "accept-program"}},
		"codex":   {{"exec", "accept-program"}, {"--", "accept-program"}, {"hi", "there", "accept-program"}},
		"copilot": {{"-p", "accept-program"}, {"--prompt", "accept-program"}, {"sessions", "accept-program"}, {"--", "accept-program"}},
		"gemini":  {{"mcp", "accept-program"}, {"fix", "accept-program"}, {"--", "accept-program"}},
	}
	for id, forms := range passes {
		for _, args := range forms {
			if err := Check(id, args, Session{}, adapters); err != nil {
				t.Errorf("%s %q = %v, want a pass", id, args, err)
			}
		}
	}
	// Breakglass stands down every certified policy, as for the deny list.
	if err := Check("claude", []string{"accept-program"}, Session{Mode: "breakglass", CallerIsPID1: true}, adapters); err != nil {
		t.Errorf("breakglass: %v", err)
	}
}

// TestReviewedCommandIsRefusedInEachDispatchPosition covers the forms in which
// the pinned CLIs ran a reviewed denied command after an option value or a
// prompt word, past the former first-word check.
func TestReviewedCommandIsRefusedInEachDispatchPosition(t *testing.T) {
	t.Parallel()
	cases := map[string][]policyCase{
		"claude": {
			{[]string{"--model", "opus", "update"}, "Workcell blocked Claude lifecycle command: update"},
			{[]string{"--", "install"}, "Workcell blocked Claude lifecycle command: install"},
			{[]string{"--name", "auth", "purge"}, "Workcell blocked Claude lifecycle command: purge"},
			{[]string{"auth", "status"}, ""},
		},
		"copilot": {
			{[]string{"--log-level", "debug", "login"}, "Workcell blocked Copilot lifecycle/control-plane command: login"},
			{[]string{"--banner", "mcp"}, "Workcell blocked Copilot lifecycle/control-plane command: mcp"},
			{[]string{"-p", "mcp"}, ""},
		},
		"codex": {
			{[]string{"hi", "mcp"}, codexSub + "mcp"},
			{[]string{"-m", "gpt-5", "hi", "update"}, codexSub + "update"},
			{[]string{"hi", "features", "enable", "x"}, codexSub + "features enable"},
			{[]string{"hi", "app-server"}, "Workcell blocked unsupported Codex CLI subcommand outside the managed GUI path: app-server"},
			{[]string{"exec", "update"}, ""},
			{[]string{"--", "hi", "mcp"}, ""},
		},
	}
	for id, list := range cases {
		runPolicyCases(t, id, Session{}, list)
	}
}

// TestManifestArgsRefusesDenyCommands covers the uncertified policy.
func TestManifestArgsRefusesDenyCommands(t *testing.T) {
	t.Parallel()
	adapters := maps.Clone(Adapters)
	a := adapters["opencode"]
	a.DenyCommands = []string{"accept-program"}
	adapters["opencode"] = a
	if err := ManifestArgs("opencode", []string{"run", "accept-program"}, adapters); err == nil {
		t.Fatal("opencode run accept-program passed, want a refusal")
	}
	if err := ManifestArgs("opencode", []string{"run", "fix"}, adapters); err != nil {
		t.Fatalf("opencode run fix: %v", err)
	}
}
