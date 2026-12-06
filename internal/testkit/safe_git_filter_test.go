// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package testkit

import (
	"fmt"
	"path/filepath"
	"testing"
)

// TestSafeGitWrapperCancelsFilterDriversWithEqualsSigns runs the safe Git
// wrapper of scripts/workcell and scripts/check-pr-shape.sh on a workspace
// whose own Git config names filter drivers with an equals sign in the name.
// Git cuts a -c argument at its first equals sign, so a -c word built from
// such a key cancels nothing (driver "a=b"), or sets the command of a second
// driver (driver "x.clean=..." gives driver "x" a clean command). The wrapper
// must run no filter command for either. A plain git status is the control:
// it runs the "a=b" command, so the fixture does reach the filter. The
// control sets a new time, because a wrapper status may refresh the index.
func TestSafeGitWrapperCancelsFilterDriversWithEqualsSigns(t *testing.T) {
	t.Parallel()

	for _, script := range []string{"scripts/workcell", "scripts/check-pr-shape.sh"} {
		t.Run(filepath.Base(script), func(t *testing.T) {
			t.Parallel()

			scriptPath := filepath.Join(repoRoot(t), filepath.FromSlash(script))
			root := t.TempDir()
			probe := fmt.Sprintf(`set -euo pipefail
eval "$(sed -n -e '/^workspace_is_git_worktree() {$/,/^}$/p' -e '/^workspace_git_filter_override_args() {$/,/^}$/p' -e '/^run_workspace_safe_git_command_in_dir() {$/,/^}$/p' %[1]s)"
host_path="${PATH}"
run_clean_host_command() { env -i PATH="${host_path}" HOME=%[2]s "$@"; }
run_clean_host_command_in_dir() { local dir="$1"; shift; (cd "${dir}" && env -i PATH="${host_path}" HOME=%[2]s "$@"); }
HOST_GIT_BIN="$(command -v git)"
workspace=%[2]s/workspace
mkdir "${workspace}"
cd "${workspace}"
git init -q
printf 'a\n' >a.txt
printf 'x\n' >x.txt
printf 'a.txt filter=a=b\nx.txt filter=x\n' >.gitattributes
git add -A
cat >>.git/config <<'CONFIG'
[filter "a=b"]
	clean = touch %[2]s/fired-a
	required = true
[filter "x.clean=touch %[2]s/fired-x #"]
	clean = cat
CONFIG
touch -d '2001-01-01 00:00:00' a.txt x.txt
run_workspace_safe_git_command_in_dir "${workspace}" status --short --untracked-files=all >/dev/null
for marker in fired-a fired-x; do
  if test -e %[2]s/"${marker}"; then
    echo "wrapper ran a filter: ${marker}"
    exit 1
  fi
done
touch -d '2002-02-02 00:00:00' a.txt x.txt
env -i PATH="${host_path}" HOME=%[2]s GIT_CONFIG_GLOBAL=/dev/null git status --short >/dev/null
test -e %[2]s/fired-a || { echo "control: plain git ran no filter"; exit 1; }
echo ok
`, ShellQuote(scriptPath), ShellQuote(root))
			code, output := runBashProbe(t, probe, nil)
			if code != 0 || output != "ok\n" {
				t.Fatalf("%s safe Git wrapper: exit %d: %s", script, code, output)
			}
		})
	}
}
