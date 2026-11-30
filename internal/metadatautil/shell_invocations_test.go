// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/omkhar/workcell/internal/metadatautil"
)

func TestShellInvocations(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, script string
		want         [][]string
	}{
		{
			name:   "arguments of each invocation",
			script: "oras cp one\noras cp two\n",
			want:   [][]string{{"one"}, {"two"}},
		},
		{
			name:   "a &> redirection is an argument, not a background operator",
			script: "oras cp &>/dev/null one\n",
			want:   [][]string{{"&>/dev/null", "one"}},
		},
		{
			name:   "a here-string operator stays in its word",
			script: "oras cp <<<one two\n",
			want:   [][]string{{"<<<one", "two"}},
		},
		{
			name:   "a longer command name is not the requested command",
			script: "oras cpx one\n",
		},
		{
			name:   "a [[ ]] test with && stays one command, so its operand is no command word",
			script: "[[ \"${x}\" == a && \"${x}\" == b ]] || exit 1\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "continuations join into one invocation",
			script: "oras cp \\\n  one \\\n  two\n",
			want:   [][]string{{"one", "two"}},
		},
		{
			name:   "a continuation joins the halves with nothing between them",
			script: "oras cp --to-oci-layout\\\ndist/release-image:amd64\n",
			want:   [][]string{{"--to-oci-layoutdist/release-image:amd64"}},
		},
		{
			name:   "a space after a backslash ends the line, so the next line is another command",
			script: "oras cp one \\ \n--to-oci-layout dist/release-image:amd64\n",
			want:   [][]string{{"one", " "}},
		},
		{
			name:   "an escaped backslash ends the line, so the next line is another command",
			script: "oras cp one \\\\\n--to-oci-layout dist/release-image:amd64\n",
			want:   [][]string{{"one", "\\"}},
		},
		{
			name:   "an indented terminator leaves a plain heredoc body open",
			script: "cat <<PLAN\n  PLAN\noras cp one\nPLAN\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a tab-indented terminator leaves a plain heredoc body open",
			script: "cat <<PLAN\n\tPLAN\noras cp one\nPLAN\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a space-indented terminator leaves a tab-stripped heredoc body open",
			script: "cat <<-PLAN\n  PLAN\noras cp one\n\tPLAN\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a terminator with trailing text leaves the body open",
			script: "cat <<PLAN\nPLAN \noras cp one\nPLAN\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a full-line comment runs nothing",
			script: "# oras cp one\n",
		},
		{
			name:   "an inline comment ends the invocation",
			script: "oras cp one # oras cp two\n",
			want:   [][]string{{"one"}},
		},
		{
			name:   "a hash inside single quotes is an argument, not a comment",
			script: "oras cp 'note: # here' one\n",
			want:   [][]string{{"note: # here", "one"}},
		},
		{
			name:   "a hash inside double quotes is an argument, not a comment",
			script: "oras cp \"note: # here\" one\n",
			want:   [][]string{{"note: # here", "one"}},
		},
		{
			name:   "an ANSI-C quoted argument is not a barrier",
			script: "printf $'a\\n'\noras cp $'x' one\noras cp two\n",
			want:   [][]string{{"x", "one"}, {"two"}},
		},
		{
			name:   "a hash inside a word is an argument, not a comment",
			script: "oras cp a#b one\n",
			want:   [][]string{{"a#b", "one"}},
		},
		{
			name:   "a backslash before an ordinary character stays literal in double quotes",
			script: "\"or\\as\" cp one\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a command substitution inside double quotes opens its heredoc",
			script: "printf '%s' \"$(cat <<PLAN\noras cp one\nPLAN\n)\"\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a command substitution inside double quotes drops the line's words",
			script: "oras cp --recursive --from-oci-layout \"$(printf x)\\ # --to-oci-layout dist/release-image:amd64 ignored\" || true\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a delimiter word ends at an operator on the same line",
			script: "cat <<EOF; oras cp one\nbody\nEOF\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a list operator at the end of a line carries to the next",
			script: "false &&\noras cp --recursive --from-oci-layout one\noras cp --recursive --from-oci-layout two\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "two"}},
		},
		{
			name:   "an arithmetic shift is not a heredoc operator",
			script: ": $((1 << 2))\noras cp --recursive --from-oci-layout one\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "one"}},
		},
		{
			name:   "a closing backtick restores the quote its substitution suspended",
			script: ": \"`true`\noras cp --recursive --from-oci-layout one\n\"\noras cp --recursive --from-oci-layout two\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "two"}},
		},
		{
			name:   "nothing after an unconditional exit is an invocation",
			script: "oras cp --recursive --from-oci-layout one\nexit 0\noras cp --recursive --from-oci-layout two\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "one"}},
		},
		{
			name:   "an exit inside a branch does not end the scan",
			script: "if false; then\nexit 0\nfi\noras cp --recursive --from-oci-layout one\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "one"}},
		},
		{
			name:   "an alias over the command proves no invocation of it",
			script: "shopt -s expand_aliases\nalias oras=':'\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "an alias behind command proves no invocation of it",
			script: "shopt -s expand_aliases\ncommand alias oras=':'\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "an alias behind an assignment and command proves no invocation of it",
			script: "shopt -s expand_aliases\nX=1 command alias oras=':'\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "a hash -p behind an assignment proves no invocation of it",
			script: "X=1 hash -p /bin/true oras\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "an alias in an if condition proves no invocation of it",
			script: "shopt -s expand_aliases\nif command alias oras=':'; then :; fi\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "a hash -p in a while condition proves no invocation of it",
			script: "while hash -p /bin/true oras; do break; done\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "a DEBUG trap proves no later invocation",
			script: "trap 'exit 0' DEBUG\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "a DEBUG trap in a condition proves no later invocation",
			script: "if trap 'exit 0' debug; then :; fi\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "a recursion that repeats its words ends the scan",
			script: "loop() {\n  loop \"$@\"\n}\nloop\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "a helper that exits ends the scan",
			script: "stop() {\n  exit 0\n}\nstop\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "an assignment-prefixed call to an exiting helper ends the scan",
			script: "stop() {\n  exit 0\n}\nX=1 stop\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "a helper that calls a later-defined exiting helper ends the scan",
			script: "outer() {\n  stop\n}\nstop() {\n  exit 0\n}\nouter\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "a helper that exits only on failure ends nothing",
			script: "die() {\n  exit 1\n}\nfalse || die\noras cp --recursive --from-oci-layout one\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "one"}},
		},
		{
			name:   "a recursion that grows its words ends the scan",
			script: "loop() {\n  loop \"$@\" x\n}\nloop\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "a one-line helper that does nothing hides no later invocation",
			script: "shadow() { :; }\nshadow\noras cp --recursive --from-oci-layout one\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "one"}},
		},
		{
			name:   "a one-line helper with a spaced header that sources is a barrier",
			script: "shadow () { source ./shadow.sh; }\nshadow\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "a one-line helper that sources is a barrier",
			script: "shadow() { source <(printf 'oras() { :; }\\n'); }\nshadow\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "a hash -p behind builtin proves no invocation of it",
			script: "builtin hash -p /bin/true oras\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "a step that redefines the command proves no invocation of it",
			script: "oras() { :; }\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "a definition whose brace opens on the next line still hides its body",
			script: "never_called ()\n{\noras cp --recursive --from-oci-layout one\n}\noras cp --recursive --from-oci-layout two\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "two"}},
		},
		{
			name:   "a heredoc opened as a quoted span closes still hides its body",
			script: ": \"\nx\n\" <<PLAN\noras cp --recursive --from-oci-layout one\nPLAN\noras cp --recursive --from-oci-layout two\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "two"}},
		},
		{
			name:   "arguments end at a control operator",
			script: "oras cp --recursive --from-oci-layout missing || true; : --to-oci-layout dist/release-image:amd64\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "missing"}},
		},
		{
			name:   "a command in a branch bash never runs is not an invocation",
			script: "if false; then\noras cp --recursive --from-oci-layout one\nfi\noras cp --recursive --from-oci-layout two\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "two"}},
		},
		{
			name:   "a redirection keeps its own ampersand",
			script: "oras cp --recursive --from-oci-layout one >/dev/null 2>&1\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "one", ">/dev/null", "2>&1"}},
		},
		{
			name:   "a quoted argument stays one word, so an option inside it is text",
			script: "oras cp 'ignored --to-oci-layout dist/release-image:amd64 ignored' || true\n",
			want:   [][]string{{"ignored --to-oci-layout dist/release-image:amd64 ignored"}},
		},
		{
			name:   "an escaped quote does not open a span that hides a delimiter",
			script: ": \\' <<PLAN ''\noras cp one\nPLAN\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a body line a backslash continues joins the delimiter line after it",
			script: "cat <<PLAN\nfoo\\\nPLAN\noras cp one\nPLAN\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a tab-stripped body line a backslash continues joins the delimiter line after it",
			script: "cat <<-PLAN\n\tfoo\\\n\tPLAN\noras cp one\n\tPLAN\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a body line a backslash continues can spell the delimiter",
			script: "cat <<PLAN\nPL\\\nAN\noras cp one\nPLAN\n",
			want:   [][]string{{"one"}},
		},
		{
			name:   "an escaped backslash continues no body line",
			script: "cat <<PLAN\nfoo\\\\\nPLAN\noras cp one\n",
			want:   [][]string{{"one"}},
		},
		{
			name:   "a quoted delimiter's body joins no lines",
			script: "cat <<'PLAN'\nfoo\\\nPLAN\noras cp one\n",
			want:   [][]string{{"one"}},
		},
		{
			name:   "a carriage return keeps the body open",
			script: "cat <<PLAN\nPLAN\r\noras cp one\nPLAN\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a delimiter a backslash continues is the joined word",
			script: "cat <<PL\\\nAN\nPL\noras cp one\nPLAN\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a heredoc body with a quoted delimiter runs nothing",
			script: "cat <<'PLAN'\noras cp one\nPLAN\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "an unquoted delimiter still opens a body, expansions included",
			script: "cat <<PLAN\noras cp ${DECOY}\noras cp $(oras cp one)\nPLAN\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a tab-stripped delimiter closes the body it opened",
			script: "cat <<-PLAN\n\toras cp one\n\tPLAN\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "two heredocs on one line each consume their own body",
			script: "cat <<'NOTE' <<'PLAN'\noras cp one\nNOTE\noras cp two\nPLAN\noras cp three\n",
			want:   [][]string{{"three"}},
		},
		{
			name:   "a quoted word cannot open a delimiter",
			script: ": <<'A' \"text <<B\"\nA\ncat <<'PLAN'\nB\noras cp one\nPLAN\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a here-string does not open a heredoc",
			script: "cat <<<\"${PLAN}\"\noras cp one\n",
			want:   [][]string{{"one"}},
		},
		{
			name:   "words after a closing quote are arguments of the command that opened it",
			script: ": \"\nx\n\" oras cp --recursive --from-oci-layout one\noras cp --recursive --from-oci-layout two\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "two"}},
		},
		{
			name:   "an operator after a closing quote still starts a command",
			script: ": \"\nx\n\"; oras cp --recursive --from-oci-layout one\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "one"}},
		},
		{
			name:   "an exec that names a program ends the scan",
			script: "exec true\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "an exec of redirections alone leaves the script running",
			script: "exec 2>&1\noras cp --recursive --from-oci-layout one\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "one"}},
		},
		{
			name:   "a noclobber redirection keeps its own bar",
			script: ": >| oras cp --recursive --from-oci-layout one\noras cp --recursive --from-oci-layout two\n",
			want:   [][]string{{"--recursive", "--from-oci-layout", "two"}},
		},
		{name: "command eval ends the scan", script: "oras cp one\ncommand eval 'oras(){ :; }'\noras cp two\n", want: [][]string{{"one"}}},
		{name: "builtin eval ends the scan", script: "builtin -- eval x\noras cp two\n"},
		{name: "sh -c eval ends the scan", script: "sh -c 'eval x'\noras cp two\n"},
		{name: "bash -c eval ends the scan", script: "/bin/bash -c \"eval\"\noras cp two\n"},
		{name: "eval behind an assignment ends the scan", script: "X=1 eval 'oras(){ :; }'\noras cp two\n"},
		{name: "command eval behind assignments ends the scan", script: "FOO=bar Y= command eval x\noras cp two\n"},
		{name: "sh -c eval behind an assignment ends the scan", script: "sh -c 'X=1 eval x'\noras cp two\n"},
		{name: "source ends the scan", script: "oras cp one\nsource ./shadow.sh\noras cp two\n", want: [][]string{{"one"}}},
		{name: "dot ends the scan", script: ". ./shadow.sh\noras cp two\n"},
		{name: "builtin source behind an assignment ends the scan", script: "X=1 builtin source ./shadow.sh\noras cp two\n"},
		{name: "command dot ends the scan", script: "command . ./shadow.sh\noras cp two\n"},
		{name: "sh -c source ends the scan", script: "bash -c 'source ./shadow.sh'\noras cp two\n"},
		{name: "an assignment alone is not a barrier", script: "X=1\noras cp two\n", want: [][]string{{"two"}}},
		{
			name:   "a hashed path over the command proves no invocation of it",
			script: "hash -p /bin/true oras\noras cp --recursive --from-oci-layout one\n",
			want:   nil,
		},
		{
			name:   "a quoted separator is an argument, not the end of a command",
			script: ": \";\" oras cp one\n",
			want:   nil,
		},
		{
			name:   "an escaped separator is an argument, not the end of a command",
			script: ": \\; oras cp one\n",
			want:   nil,
		},
		{
			name:   "a quoted reserved word closes no compound command",
			script: "if false; then\n\"fi\"\noras cp one\nfi\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a quoted brace closes no definition body",
			script: "never_called() {\n\"}\"\noras cp one\n}\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "an ANSI-C delimiter ends its body at the word the quotes hold",
			script: ": <<$'PLAN'\n$PLAN\noras cp one\nPLAN\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a backslash inside single quotes does not continue the line",
			script: "'or\\\nas' cp one\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "conditional status survives a command group",
			script: "false && {\noras cp one\n}\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "an unconditional command group runs its body",
			script: "{\noras cp one\n}\n",
			want:   [][]string{{"one"}},
		},
		{
			name:   "an ANSI-C delimiter with an escape ends no body this reader can spell",
			script: ": <<$'\\x50LAN'\n\\x50LAN\noras cp one\nPLAN\noras cp two\n",
			want:   nil,
		},
		{
			name:   "a backslash inside double quotes continues the line",
			script: "\"or\\\nas\" cp one\n",
			want:   [][]string{{"one"}},
		},
		{
			name:   "a conditional command guards no group a later operator opens",
			script: "false && true; {\noras cp one\n}\n",
			want:   [][]string{{"one"}},
		},
		{
			name:   "a command after a guarded group's closing brace is read",
			script: "false && {\noras cp one\n}; oras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "an escaped apostrophe does not close an ANSI-C word",
			script: ": $'x\\'; oras cp one'\n",
			want:   nil,
		},
		{
			name:   "an argument brace closes no guarded group",
			script: "false && {\necho }\noras cp one\n}\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "an argument brace closes no definition body",
			script: "never_called() {\necho }\noras cp one\n}\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "a negation does not move a guarded group out of command position",
			script: "false && ! {\noras cp one\n}\noras cp two\n",
			want:   [][]string{{"two"}},
		},
		{
			name:   "an unguarded negated group runs its body",
			script: "! {\noras cp one\n}\n",
			want:   [][]string{{"one"}},
		},
		{
			name:   "a locale-translated delimiter ends no body this reader can spell",
			script: ": <<$\"PLAN\"\nPLAN\noras cp one\nPLAN\n",
			want:   nil,
		},
		{
			name:   "an ANSI-C span keeps its escapes across a line break",
			script: ": $'x\n\\'; oras cp one'\noras cp two\n",
			want:   [][]string{{"two"}},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			var got [][]string
			for _, invocation := range metadatautil.ShellInvocations(testCase.script, "oras cp") {
				got = append(got, invocation.Args)
			}
			if !slices.EqualFunc(got, testCase.want, slices.Equal) {
				t.Fatalf("ShellInvocations() = %q, want %q", got, testCase.want)
			}
		})
	}
}

// A heredoc body ends where bash ends it: at a line that is exactly the
// delimiter, carriage return included, after a body line that ends in an odd
// run of backslashes is joined with the next for a delimiter with no quoting,
// and with a delimiter word a backslash-newline continues read whole.
func TestEveryShellCommandEndsHeredocsWhereBashDoes(t *testing.T) {
	t.Parallel()
	for name, script := range map[string]string{
		"a continued body line":             "cat <<EOF\nfoo\\\nEOF\nhidden\nEOF\nafter\n",
		"a continued tab-stripped line":     "cat <<-EOF\n\tfoo\\\n\tEOF\nhidden\n\tEOF\nafter\n",
		"three backslashes":                 "cat <<EOF\nfoo\\\\\\\nEOF\nhidden\nEOF\nafter\n",
		"a carriage return":                 "cat <<EOF\nEOF\r\nhidden\nEOF\nafter\n",
		"a continued delimiter word":        "cat <<EO\\\nF\nEO\nhidden\nEOF\nafter\n",
		"a continued heredoc operator":      "cat <<\\\nEOF\nhidden\nEOF\nafter\n",
		"a joined line spells the end":      "cat <<EOF\nEO\\\nF\nafter\nEOF\n",
		"an escaped backslash":              "cat <<EOF\nfoo\\\\\nEOF\nafter\n",
		"a quoted delimiter joins no line":  "cat <<'EOF'\nfoo\\\nEOF\nafter\n",
		"tabs after a continued line":       "cat <<-EOF\n\tEO\\\n\tF\nhidden\n\tEOF\nafter\n",
		"a body opened on a continued line": "cat <<EOF \\\n&& after\nhidden\nEOF\n",
		"a comment sign inside a word":      "echo a\\\n#<<EOF\nhidden\nEOF\nafter\n",
		"tabs before a continued end":       "cat <<-EOF\n\t\t\t\t\\\n\tEOF\nafter\n",
		"many tab breaks between words":     "echo " + strings.Repeat("a\t\\\n", 100) + "b\nafter\n",
		"a lone backslash line":             "\\\nafter\n",
		"many continued words":              strings.Repeat("echo a\\\nb\n", 100) + "after\n",
		"many breaks between words":         "echo " + strings.Repeat("a \\\n", 100) + "b\nafter\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := metadatautil.EveryShellCommand(script)
			if slices.ContainsFunc(got, func(command []string) bool { return slices.Contains(command, "hidden") }) {
				t.Fatalf("EveryShellCommand(%q) = %q, which runs a body line", script, got)
			}
			if !slices.ContainsFunc(got, func(command []string) bool { return slices.Equal(command, []string{"after"}) }) {
				t.Fatalf("EveryShellCommand(%q) = %q, want the command after the body", script, got)
			}
		})
	}
}

func TestEveryShellCommandStopsJoiningAWordPastTheLimit(t *testing.T) {
	t.Parallel()
	// Past the limit the reader reads the rest of the script as a body it
	// cannot end, as for a delimiter it cannot resolve.
	script := "echo " + strings.Repeat("a\\\n", 64) + "<\\\n<EOF\nhidden\nEOF\n"
	got := metadatautil.EveryShellCommand(script)
	if slices.ContainsFunc(got, func(command []string) bool { return slices.Contains(command, "hidden") }) {
		t.Fatalf("EveryShellCommand() = %q, which runs a body line", got)
	}
}

func TestEveryShellCommandSkipsWordSpans(t *testing.T) {
	t.Parallel()
	const script = "a=(\n  \"x\"\n  y\n)\nb\nk+=(\"l\") m\nif ((1 > 2)); then n; fi\n(( p )) && o\ncase v in\n  \"g\" | \"h\") i ;;\nesac\n"
	want := [][]string{{"b"}, {"m"}, {"n"}, {"fi"}, {"o"}, {"case", "v", "in"}, {"i"}, {"esac"}}
	if got := metadatautil.EveryShellCommand(script); !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("EveryShellCommand() = %q, want %q", got, want)
	}
}

// TestEveryShellCommandReadsACaseAfterACarriageReturn reads a substitution
// whose text opens with a carriage return before case, which the keyword
// check once read by slicing before the start of the text and panicked on.
func TestEveryShellCommandReadsACaseAfterACarriageReturn(t *testing.T) {
	for _, script := range []string{"x=$(\r case y in a) ;; esac)\n", "x=$(\rcase y in a) ;; esac)\n"} {
		metadatautil.EveryShellCommand(script)
		metadatautil.ShellInvocations(script, "y")
	}
}
