// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package providerpolicy

import "testing"

// testCommand is a command name that no real CLI ships, so no provider
// refresh can add it to a live manifest.
const testCommand = "zz-workcell-test-command"

// syntheticAdapters returns the certified adapters with empty manifest lists
// but for denyCommands. A test builds its policy data this way, so it does
// not depend on the live adapter.toml lists that each provider refresh edits.
func syntheticAdapters(denyCommands ...string) map[string]Adapter {
	out := map[string]Adapter{}
	for _, id := range []string{"claude", "codex", "copilot", "gemini"} {
		out[id] = Adapter{Tier: "certified", DenyCommands: denyCommands}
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
	adapters, without := syntheticAdapters(testCommand), syntheticAdapters()
	refused := map[string][][]string{
		"claude": {
			{testCommand}, {testCommand, "/usr/bin/git"}, {"--model", "opus", testCommand},
			{"--model=opus", testCommand}, {"--verbose", testCommand}, {"--", testCommand},
			{"--debug-file", "--", testCommand}, {"-p", testCommand},
		},
		"codex": {
			{testCommand}, {"hi", testCommand}, {"-m", "gpt-5", "hi", testCommand},
			{"--oss", testCommand}, {"-c", "model=x", testCommand},
		},
		"copilot": {
			{testCommand}, {"--log-level", "debug", testCommand}, {"--banner", testCommand},
			{"--model", "x", testCommand},
		},
		"gemini": {
			{testCommand}, {"--debug", testCommand}, {"-m", "x", testCommand},
		},
	}
	for id, forms := range refused {
		for _, args := range forms {
			if err := Check(id, args, Session{}, adapters); err == nil {
				t.Errorf("%s %q passed, want a refusal of the unreviewed command", id, args)
			}
			if err := Check(id, args, Session{}, without); err != nil {
				t.Errorf("%s %q without the deny_commands entry: %v", id, args, err)
			}
		}
	}
	// A later word is an argument of a dispatched command or prompt text.
	passes := map[string][][]string{
		"claude":  {{"mcp", testCommand}, {"plugin", "install", "x"}, {"fix it", testCommand}, {"--", "fix it", testCommand}},
		"codex":   {{"exec", testCommand}, {"--", testCommand}, {"hi", "there", testCommand}},
		"copilot": {{"-p", testCommand}, {"--prompt", testCommand}, {"sessions", testCommand}, {"--", testCommand}},
		"gemini":  {{"mcp", testCommand}, {"fix", testCommand}, {"--", testCommand}},
	}
	for id, forms := range passes {
		for _, args := range forms {
			if err := Check(id, args, Session{}, adapters); err != nil {
				t.Errorf("%s %q = %v, want a pass", id, args, err)
			}
		}
	}
	// Breakglass stands down every certified policy, as for the deny list.
	if err := Check("claude", []string{testCommand}, Session{Mode: "breakglass", CallerIsPID1: true}, adapters); err != nil {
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
		runPolicyCasesWith(t, id, Session{}, syntheticAdapters(), list)
	}
}

// TestManifestArgsRefusesDenyCommands covers the uncertified policy.
func TestManifestArgsRefusesDenyCommands(t *testing.T) {
	t.Parallel()
	adapters := map[string]Adapter{"opencode": {Tier: "uncertified", Allow: []string{"--zz-workcell-test-option"}, DenyCommands: []string{testCommand}}}
	if err := ManifestArgs("opencode", []string{"run", testCommand}, adapters); err == nil {
		t.Fatal("opencode run " + testCommand + " passed, want a refusal")
	}
	if err := ManifestArgs("opencode", []string{"run", "fix"}, adapters); err != nil {
		t.Fatalf("opencode run fix: %v", err)
	}
}
