// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package bashquote

import (
	"os/exec"
	"strings"
	"testing"
)

func TestQuoteShellSafe(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"":                      "''",
		"abc":                   "abc",
		"a-b_c.d":               "a-b_c.d",
		"/usr/bin/git":          "/usr/bin/git",
		"with space":            `with\ space`,
		"feature/x":             "feature/x",
		"+refs/heads/x":         "+refs/heads/x",
		"Existing branch title": `Existing\ branch\ title`,
	}
	for in, want := range cases {
		got := Quote(in)
		if got != want {
			t.Errorf("Quote(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestQuoteKeepsEachByte reads each quoted word back with bash: a dry-run plan
// or an audit record holds paths from the workspace, and a path need not be
// UTF-8.
func TestQuoteKeepsEachByte(t *testing.T) {
	t.Parallel()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	for _, in := range []string{
		":(exclude,literal)\xff\xfe",
		"a\nb\xffc",
		"caf\xc3\xa9",
		"caf\xc3\xa9\n",
		"e\xcc\x81 x",
		"\xc3",
		"x\u009b2J\u202eevil",
		"a\u2028b\u200bc",
	} {
		out, err := exec.Command(bash, "-c", "printf %s "+Quote(in)).Output()
		if err != nil {
			t.Fatalf("bash reading Quote(%q) = %q: %v", in, Quote(in), err)
		}
		if string(out) != in {
			t.Errorf("bash read Quote(%q) = %q as %q", in, Quote(in), out)
		}
	}
}

func TestQuoteEscapesTerminalControls(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"x\u009b2J", "a\u202eb", "a\u2066b", "a\u2028b", "a\u200bb", "a\ufeffb"} {
		got := Quote(in)
		for _, r := range got {
			if isTerminalControl(r) {
				t.Errorf("Quote(%q) = %q keeps the control character %U", in, got, r)
			}
		}
		if !strings.HasPrefix(got, "$'") {
			t.Errorf("Quote(%q) = %q, want an ANSI-C quoted word", in, got)
		}
	}
	if got := Quote("caf\u00e9"); strings.HasPrefix(got, "$'") {
		t.Errorf("Quote(café) = %q, want the letters kept", got)
	}
}
