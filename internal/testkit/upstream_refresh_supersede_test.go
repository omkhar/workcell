// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package testkit

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	supersedeBot  = 336560412 // workcell-upstream-refresh[bot], as bot_merge.go pins it
	supersedeFlow = 19864447  // web-flow
)

// writeSupersedeFakeGH writes a fake gh that answers the reads of
// upstream-refresh-supersede.sh from FAKE_DIR/<name>.json and logs each call
// to FAKE_GH_LOG. A missing events, reviews, runs, or status file reads as a
// clean answer; any other missing file fails the call as not found, and a
// FAKE_DIR/fail-<name> file fails it as a server error.
func writeSupersedeFakeGH(t *testing.T, root string) string {
	t.Helper()
	bin := filepath.Join(root, "status-bin")
	mustMkdir(t, bin)
	fake := `#!/bin/sh
echo "$*" >>"${FAKE_GH_LOG}"
[ "$1" = api ] || { echo "unexpected gh call: $*" >&2; exit 97; }
n=""
for a; do case "${a}" in number=*) n="${a#number=}" ;; esac; done
p="$2"
id="$(echo "${p}" | cut -d/ -f5)"
case "${p}" in
  graphql) f="reviews-${n}" d='{"data":{"repository":{"pullRequest":{"number":'"${n}"',"latestOpinionatedReviews":{"totalCount":0,"nodes":[]},"reviewThreads":{"totalCount":0,"nodes":[]}}}}}' ;;
  repos/o/r/pulls\?*) f=list d="" ;;
  repos/o/r/pulls/*/commits*) f="commits-${id}" d="" ;;
  repos/o/r/issues/*/events*) f="events-${id}" d='[]' ;;
  repos/o/r/pulls/*) f="pr-${p##*/}" d="" ;;
  repos/o/r/commits/*/check-runs*) f="runs-${id}" d='{"total_count":1,"check_runs":[{"status":"completed","conclusion":"success"}]}' ;;
  repos/o/r/commits/*/status*) f="status-${id}" d='{"statuses":[]}' ;;
  repos/o/r/git/ref/heads/*) f="ref-${p##*/}" d="" ;;
  *) echo "unexpected gh call: $*" >&2; exit 97 ;;
esac
if [ -f "${FAKE_DIR}/fail-${f}" ]; then echo "gh: Server Error (HTTP 502)" >&2; exit 1; fi
if [ -f "${FAKE_DIR}/${f}.json" ]; then cat "${FAKE_DIR}/${f}.json"; elif [ -n "${d}" ]; then echo "${d}"; else echo "gh: Not Found (HTTP 404)" >&2; exit 1; fi
`
	mustWrite(t, filepath.Join(bin, "gh"), []byte(fake), 0o755)
	return bin
}

// supersedePR returns the REST shape of an open App PR of kind from run.
func supersedePR(number int, kind, run, head string) map[string]any {
	return map[string]any{
		"number": number, "html_url": "https://github.com/o/r/pull/" + itoa(number), "state": "open", "merged_at": nil, "draft": false,
		"title": "Refresh pinned upstreams (" + kind + ")", "user": map[string]any{"id": supersedeBot}, "labels": []any{},
		"head": map[string]any{"ref": "codex/upstream-refresh-" + kind + "-" + run, "sha": head, "repo": map[string]any{"full_name": "o/r"}},
		"base": map[string]any{"ref": "main", "repo": map[string]any{"full_name": "o/r"}},
	}
}

// supersedeCommits returns a commit list of the App that ends at head.
func supersedeCommits(head string) []any {
	return []any{map[string]any{
		"sha": head, "parents": []any{map[string]any{"sha": strings.Repeat("0", 40)}},
		"author": map[string]any{"id": supersedeBot}, "committer": map[string]any{"id": supersedeFlow},
		"commit": map[string]any{"verification": map[string]any{"verified": true, "reason": "valid"}, "committer": map[string]any{"date": "2026-12-05T13:24:17Z"}},
	}}
}

func itoa(n int) string { raw, _ := json.Marshal(n); return string(raw) }

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, path, raw, 0o644)
}

func runSupersede(t *testing.T, dir, bin, fakeDir string, args ...string) (string, error) {
	t.Helper()
	script := filepath.Join(repoRoot(t), "scripts", "ci", "upstream-refresh-supersede.sh")
	out, err := execRetryETXTBSY(func() *exec.Cmd {
		cmd := exec.Command(script, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "GITHUB_REPOSITORY=o/r", "GH_TOKEN=unused",
			"FAKE_DIR="+fakeDir, "FAKE_GH_LOG="+filepath.Join(fakeDir, "gh.log"), "GITHUB_OUTPUT="+filepath.Join(fakeDir, "output"),
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		return cmd
	})
	return string(out), err
}

// TestUpstreamRefreshSupersedeStatus proves that each stop a person sets on a
// refresh PR, and any PR that the App did not open, keeps the PR, while the
// App's own label and a branch update that a person made do not.
func TestUpstreamRefreshSupersedeStatus(t *testing.T) {
	t.Parallel()
	head := strings.Repeat("b", 40)
	person := map[string]any{"id": 5}
	cases := []struct {
		name     string
		pr       func(map[string]any)
		files    map[string]any
		wantStop string
		state    string
	}{
		{name: "an App PR with no stop", wantStop: ""},
		{name: "a PR of a person", pr: func(p map[string]any) { p["user"] = person }, wantStop: "the refresh App did not open it"},
		{name: "a fork branch", pr: func(p map[string]any) { p["head"].(map[string]any)["repo"] = map[string]any{"full_name": "evil/r"} }, wantStop: "it is not a branch of this repository into main"},
		{name: "a branch of the other kind", pr: func(p map[string]any) { p["head"].(map[string]any)["ref"] = "codex/upstream-refresh-toolchain-7" }, wantStop: "it is not a provider refresh branch"},
		{name: "a legacy mixed branch", pr: func(p map[string]any) { p["head"].(map[string]any)["ref"] = "codex/upstream-refresh-7" }, wantStop: "it is not a provider refresh branch"},
		{name: "a draft", pr: func(p map[string]any) { p["draft"] = true }, wantStop: "a person marked it draft"},
		{name: "a hold label of a person", pr: func(p map[string]any) { p["labels"] = []any{map[string]any{"name": "needs-human-review"}} },
			files:    map[string]any{"events-9": []any{map[string]any{"event": "labeled", "actor": person, "label": map[string]any{"name": "needs-human-review"}}}},
			wantStop: "a person labeled it needs-human-review"},
		{name: "the hold label of the App", pr: func(p map[string]any) { p["labels"] = []any{map[string]any{"name": "needs-human-review"}} },
			files: map[string]any{"events-9": []any{map[string]any{"event": "labeled", "actor": map[string]any{"id": supersedeBot}, "label": map[string]any{"name": "needs-human-review"}}}}},
		{name: "a reopen by a person", files: map[string]any{"events-9": []any{map[string]any{"event": "reopened", "actor": person}}}, wantStop: "a person reopened it"},
		{name: "a request for changes", files: map[string]any{"reviews-9": map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequest": map[string]any{
			"number": 9, "latestOpinionatedReviews": map[string]any{"totalCount": 1, "nodes": []any{map[string]any{"state": "CHANGES_REQUESTED"}}}, "reviewThreads": map[string]any{"totalCount": 0, "nodes": []any{}}}}}}},
			wantStop: "a reviewer requested changes"},
		{name: "an open review thread", files: map[string]any{"reviews-9": map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequest": map[string]any{
			"number": 9, "latestOpinionatedReviews": map[string]any{"totalCount": 0, "nodes": []any{}}, "reviewThreads": map[string]any{"totalCount": 1, "nodes": []any{map[string]any{"isResolved": false}}}}}}}},
			wantStop: "a review thread is open"},
		{name: "a commit a person pushed", files: map[string]any{"commits-9": func() []any {
			c := supersedeCommits(head)
			c[0].(map[string]any)["author"] = person
			return c
		}()}, wantStop: "a person pushed a commit"},
		{name: "a branch update a person made", files: map[string]any{"commits-9": func() []any {
			c := supersedeCommits(head)
			c[0].(map[string]any)["author"] = person
			c[0].(map[string]any)["parents"] = []any{map[string]any{"sha": "1"}, map[string]any{"sha": "2"}}
			return c
		}()}},
		{name: "an unsigned commit", files: map[string]any{"commits-9": func() []any {
			c := supersedeCommits(head)
			c[0].(map[string]any)["commit"].(map[string]any)["verification"] = map[string]any{"verified": false, "reason": "unsigned"}
			return c
		}()}, wantStop: "a commit has no valid signature"},
		{name: "a closed PR", pr: func(p map[string]any) { p["state"] = "closed" }, state: "closed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			bin := writeSupersedeFakeGH(t, root)
			pr := supersedePR(9, "provider", "7", head)
			if tc.pr != nil {
				tc.pr(pr)
			}
			writeJSON(t, filepath.Join(root, "pr-9.json"), pr)
			writeJSON(t, filepath.Join(root, "commits-9.json"), supersedeCommits(head))
			for name, v := range tc.files {
				writeJSON(t, filepath.Join(root, name+".json"), v)
			}
			out, err := runSupersede(t, root, bin, root, "status", "provider", "9")
			if err != nil {
				t.Fatalf("status failed: %v\n%s", err, out)
			}
			var status struct{ Stop, State, Head, URL string }
			if err := json.Unmarshal([]byte(out), &status); err != nil {
				t.Fatalf("status output %q: %v", out, err)
			}
			if status.Stop != tc.wantStop {
				t.Fatalf("stop = %q, want %q", status.Stop, tc.wantStop)
			}
			if want := map[bool]string{true: "open", false: tc.state}[tc.state == ""]; status.State != want || status.Head != head || status.URL != "https://github.com/o/r/pull/9" {
				t.Fatalf("status = %+v, want state %s", status, want)
			}
		})
	}
}

// supersedeRef returns the REST shape of the ref of branch at sha.
func supersedeRef(branch, sha string) map[string]any {
	return map[string]any{"ref": "refs/heads/" + branch, "object": map[string]any{"type": "commit", "sha": sha}}
}

// TestUpstreamRefreshSupersedeBranch proves that only the branch of a closed
// App PR of the kind, with commits of the App alone, that still points at the
// PR head may go, and that a failed read keeps the branch.
func TestUpstreamRefreshSupersedeBranch(t *testing.T) {
	t.Parallel()
	head, moved := strings.Repeat("b", 40), strings.Repeat("e", 40)
	const branch, ref = "codex/upstream-refresh-provider-7", "ref-upstream-refresh-provider-7"
	person := map[string]any{"id": 5}
	twoParents := []any{map[string]any{"sha": "1"}, map[string]any{"sha": "2"}}
	cases := []struct {
		name     string
		pr       func(map[string]any)
		commits  func([]any)
		files    map[string]any
		fail     string
		wantKeep string
		wantErr  bool
	}{
		{name: "a closed App PR whose branch is at its head"},
		{name: "a branch update of the App", commits: func(c []any) { c[0].(map[string]any)["parents"] = twoParents }},
		{name: "a merged PR", pr: func(p map[string]any) { p["merged_at"] = "2026-12-05T13:24:17Z" }, wantKeep: "it was merged"},
		{name: "an open PR", pr: func(p map[string]any) { p["state"] = "open" }, wantKeep: "it is not closed"},
		{name: "a PR of a person", pr: func(p map[string]any) { p["user"] = person }, wantKeep: "the refresh App did not open it"},
		{name: "a fork branch", pr: func(p map[string]any) { p["head"].(map[string]any)["repo"] = map[string]any{"full_name": "evil/r"} }, wantKeep: "it is not a branch of this repository"},
		{name: "a deleted fork", pr: func(p map[string]any) { p["head"].(map[string]any)["repo"] = nil }, wantKeep: "it is not a branch of this repository"},
		{name: "a branch of the other kind", pr: func(p map[string]any) { p["head"].(map[string]any)["ref"] = "codex/upstream-refresh-toolchain-7" }, wantKeep: "it is not a provider refresh branch"},
		{name: "a branch off the refresh pattern", pr: func(p map[string]any) { p["head"].(map[string]any)["ref"] = "main" }, wantKeep: "it is not a provider refresh branch"},
		{name: "a commit of a person", commits: func(c []any) { c[0].(map[string]any)["author"] = person }, wantKeep: "a commit is not one of the refresh App"},
		{name: "a branch update of a person", commits: func(c []any) {
			c[0].(map[string]any)["author"] = person
			c[0].(map[string]any)["parents"] = twoParents
		}, wantKeep: "a commit is not one of the refresh App"},
		{name: "a commit made outside GitHub", commits: func(c []any) { c[0].(map[string]any)["committer"] = map[string]any{"id": supersedeBot} }, wantKeep: "a commit is not one of the refresh App"},
		{name: "a commit list that does not end at the head", commits: func(c []any) { c[0].(map[string]any)["sha"] = moved }, wantKeep: "its commit list does not end at its head"},
		{name: "a branch that moved after the close", files: map[string]any{ref: supersedeRef(branch, moved)}, wantKeep: "the branch moved after the close"},
		{name: "a branch that is already gone", files: map[string]any{ref: nil}, wantKeep: "the branch is already gone"},
		{name: "another ref in the answer", files: map[string]any{ref: supersedeRef("codex/upstream-refresh-provider-8", head)}, wantErr: true},
		{name: "a failed PR read", fail: "pr-9", wantErr: true},
		{name: "a failed commit read", fail: "commits-9", wantErr: true},
		{name: "a failed ref read", fail: ref, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			bin := writeSupersedeFakeGH(t, root)
			pr := supersedePR(9, "provider", "7", head)
			pr["state"] = "closed"
			if tc.pr != nil {
				tc.pr(pr)
			}
			writeJSON(t, filepath.Join(root, "pr-9.json"), pr)
			commits := supersedeCommits(head)
			if tc.commits != nil {
				tc.commits(commits)
			}
			writeJSON(t, filepath.Join(root, "commits-9.json"), commits)
			writeJSON(t, filepath.Join(root, ref+".json"), supersedeRef(branch, head))
			for name, v := range tc.files {
				if v == nil {
					if err := os.Remove(filepath.Join(root, name+".json")); err != nil {
						t.Fatal(err)
					}
					continue
				}
				writeJSON(t, filepath.Join(root, name+".json"), v)
			}
			if tc.fail != "" {
				mustWrite(t, filepath.Join(root, "fail-"+tc.fail), nil, 0o644)
			}
			out, err := runSupersede(t, root, bin, root, "branch", "provider", "9")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("branch = %s, want an error", out)
				}
				return
			}
			if err != nil {
				t.Fatalf("branch failed: %v\n%s", err, out)
			}
			var got struct {
				Number       int
				Branch, Head string
				Keep         string
			}
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("branch output %q: %v", out, err)
			}
			if got.Keep != tc.wantKeep {
				t.Fatalf("keep = %q, want %q", got.Keep, tc.wantKeep)
			}
			if got.Number != 9 || got.Head != head || (tc.wantKeep == "" && got.Branch != branch) {
				t.Fatalf("branch = %+v", got)
			}
		})
	}
}

// TestUpstreamRefreshSupersedeClassify proves that a stopped PR blocks a new
// candidate of its kind, as an open PR did before, while an open App PR is
// listed for the supersede check with its check state.
func TestUpstreamRefreshSupersedeClassify(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	bin := writeSupersedeFakeGH(t, root)
	provider, toolchain := strings.Repeat("b", 40), strings.Repeat("c", 40)
	drafted := supersedePR(11, "toolchain", "8", toolchain)
	drafted["draft"] = true
	fork := supersedePR(12, "provider", "9", provider)
	fork["head"].(map[string]any)["repo"] = map[string]any{"full_name": "evil/r"}
	writeJSON(t, filepath.Join(root, "list.json"), []any{supersedePR(9, "provider", "7", provider), drafted, fork})
	writeJSON(t, filepath.Join(root, "pr-9.json"), supersedePR(9, "provider", "7", provider))
	writeJSON(t, filepath.Join(root, "pr-11.json"), drafted)
	// No pr-12.json: a read of the fork PR fails, and a failed read blocks
	// provider, so the empty provider output below shows the fork was skipped.
	writeJSON(t, filepath.Join(root, "commits-9.json"), supersedeCommits(provider))
	writeJSON(t, filepath.Join(root, "runs-"+provider+".json"), map[string]any{"total_count": 2, "check_runs": []any{
		map[string]any{"status": "completed", "conclusion": "success"}, map[string]any{"status": "completed", "conclusion": "failure"}}})
	out, err := runSupersede(t, root, bin, root, "classify", filepath.Join(root, "out"))
	if err != nil {
		t.Fatalf("classify failed: %v\n%s", err, out)
	}
	output, _ := os.ReadFile(filepath.Join(root, "output"))
	if string(output) != "provider=\ntoolchain=https://github.com/o/r/pull/11\n" {
		t.Fatalf("step output = %q", output)
	}
	var open []struct {
		Number       int
		Head         string
		ChecksFailed bool `json:"checks_failed"`
	}
	raw, _ := os.ReadFile(filepath.Join(root, "out", "open-provider.json"))
	if err := json.Unmarshal(raw, &open); err != nil || len(open) != 1 || open[0].Number != 9 || open[0].Head != provider || !open[0].ChecksFailed {
		t.Fatalf("open-provider.json = %s (%v)", raw, err)
	}
	if raw, _ := os.ReadFile(filepath.Join(root, "out", "open-toolchain.json")); strings.TrimSpace(string(raw)) != "[]" {
		t.Fatalf("open-toolchain.json = %s, want []", raw)
	}
}

// TestUpstreamRefreshSupersedeClassifyFailedRead proves that a read of the
// state of an open App PR that fails blocks a new candidate of its kind, as a
// stop does, in the step where errexit does not reach the reads.
func TestUpstreamRefreshSupersedeClassifyFailedRead(t *testing.T) {
	t.Parallel()
	head := strings.Repeat("b", 40)
	// An empty read succeeds with no answer, which is no clean answer either.
	cases := []struct {
		read  string
		empty bool
	}{{"pr-9", false}, {"events-9", false}, {"reviews-9", false}, {"commits-9", false}, {"events-9", true}, {"reviews-9", true}, {"commits-9", true}}
	for _, tc := range cases {
		t.Run(tc.read+map[bool]string{true: " empty", false: " failed"}[tc.empty], func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			bin := writeSupersedeFakeGH(t, root)
			writeJSON(t, filepath.Join(root, "list.json"), []any{supersedePR(9, "provider", "7", head)})
			writeJSON(t, filepath.Join(root, "pr-9.json"), supersedePR(9, "provider", "7", head))
			writeJSON(t, filepath.Join(root, "commits-9.json"), supersedeCommits(head))
			if tc.empty {
				mustWrite(t, filepath.Join(root, tc.read+".json"), nil, 0o644)
			} else {
				mustWrite(t, filepath.Join(root, "fail-"+tc.read), nil, 0o644)
			}
			out, err := runSupersede(t, root, bin, root, "classify", filepath.Join(root, "out"))
			if err != nil {
				t.Fatalf("classify failed: %v\n%s", err, out)
			}
			output, _ := os.ReadFile(filepath.Join(root, "output"))
			if string(output) != "provider=https://github.com/o/r/pull/9\ntoolchain=\n" {
				t.Fatalf("step output = %q\n%s", output, out)
			}
			if raw, _ := os.ReadFile(filepath.Join(root, "out", "open-provider.json")); string(raw) != "[]\n" {
				t.Fatalf("open-provider.json = %s, want []", raw)
			}
		})
	}
}

// TestUpstreamRefreshSupersedeDecide proves the decision for each open App
// PR, with git merge-tree on a real repository: a PR that gives the candidate
// tree and passed its checks stays and drops the candidate; any other PR is
// listed for publish to close; doubt keeps every PR.
func TestUpstreamRefreshSupersedeDecide(t *testing.T) {
	t.Parallel()
	type pr struct {
		content string // a.txt of a PR on HEAD, or "conflict" for a PR on HEAD^ that edits b.txt
		failed  bool
	}
	const pull20 = "https://github.com/o/r/pull/20"
	supersedeNote := func(url, why string) string {
		return "This candidate supersedes " + url + " (" + why + "). The publish job closes it after it opens the new PR.\n"
	}
	cases := []struct {
		name        string
		prs         []pr
		log         string
		noCandidate bool
		badHead     bool
		want        []string // the reasons of supersedes.json, or nil when the candidate is removed
		note        string
	}{
		{name: "a matching PR whose checks passed stays", prs: []pr{{content: "2\n"}},
			note: "Kept the open provider refresh PR " + pull20 + ": merged into main, it gives this run's candidate tree, and its checks did not fail.\n"},
		{name: "a matching PR whose checks failed is superseded", prs: []pr{{content: "2\n", failed: true}}, want: []string{"checks"},
			note: supersedeNote(pull20, "its checks failed")},
		{name: "a stale PR is superseded", prs: []pr{{content: "3\n"}}, want: []string{"differs"},
			note: supersedeNote(pull20, "it gives another tree when merged into main")},
		{name: "a PR that conflicts with main is superseded", prs: []pr{{content: "conflict"}}, want: []string{"conflict"},
			note: supersedeNote(pull20, "it no longer merges cleanly into main")},
		{name: "several PRs are all superseded", prs: []pr{{content: "2\n"}, {content: "3\n"}}, want: []string{"duplicate", "differs"},
			note: supersedeNote(pull20, "another open PR of this kind") + supersedeNote("https://github.com/o/r/pull/21", "it gives another tree when merged into main")},
		{name: "an unavailable upstream keeps the PRs", prs: []pr{{content: "3\n"}}, log: "  debian-snapshot-candidate: upstream-unavailable x (held)\n",
			note: "Kept the open provider refresh PRs, " + pull20 + ": an upstream was unavailable, so this run's candidate may be partial.\n"},
		{name: "no candidate keeps the PRs", prs: []pr{{content: "3\n"}}, noCandidate: true,
			note: "No new provider candidate, so the open provider refresh PRs stay: " + pull20 + "\n"},
		{name: "a head that cannot be read keeps the PRs", prs: []pr{{content: "3\n"}}, badHead: true,
			note: "Kept the open provider refresh PRs: the supersede check failed. See the run log.\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			repo := filepath.Join(root, "repo")
			mustMkdir(t, repo)
			ident := []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com"}
			git := func(args ...string) string {
				return publishGit(t, repo, ident, append([]string{"-c", "commit.gpgsign=false"}, args...)...)
			}
			commit := func(files map[string]string) string {
				for name, content := range files {
					mustWrite(t, filepath.Join(repo, name), []byte(content), 0o644)
				}
				git("add", "-A")
				git("commit", "-q", "-m", "x")
				return git("rev-parse", "HEAD")
			}
			git("init", "-q")
			older := commit(map[string]string{"a.txt": "1\n", "b.txt": "x\n"})
			base := commit(map[string]string{"b.txt": "y\n"})
			var open []map[string]any
			for i, p := range tc.prs {
				if p.content == "conflict" {
					git("checkout", "-q", older)
					commit(map[string]string{"b.txt": "z\n"})
				} else {
					commit(map[string]string{"a.txt": p.content})
				}
				head := git("rev-parse", "HEAD")
				if tc.badHead {
					head = strings.Repeat("e", 40)
				}
				open = append(open, map[string]any{"number": 20 + i, "url": "https://github.com/o/r/pull/" + itoa(20+i), "head": head, "checks_failed": p.failed})
				git("checkout", "-q", base)
			}
			out := filepath.Join(root, "out")
			mustMkdir(t, out)
			writeJSON(t, filepath.Join(out, "open-provider.json"), open)
			candidates := filepath.Join(root, "candidate")
			if !tc.noCandidate {
				commit(map[string]string{"a.txt": "2\n"})
				tree := git("rev-parse", "HEAD^{tree}")
				git("reset", "-q", "--hard", base)
				mustMkdir(t, filepath.Join(candidates, "provider"))
				writeJSON(t, filepath.Join(candidates, "provider", "metadata.json"), map[string]any{"base_sha": base, "tree_oid": tree})
			}
			mustWrite(t, filepath.Join(root, "provider.log"), []byte(tc.log), 0o644)
			stdout, err := runSupersede(t, repo, writeSupersedeFakeGH(t, root), root, "decide", candidates, out, filepath.Join(root, "provider.log"), filepath.Join(root, "toolchain.log"))
			if err != nil {
				t.Fatalf("decide failed: %v\n%s", err, stdout)
			}
			raw, readErr := os.ReadFile(filepath.Join(candidates, "provider", "supersedes.json"))
			var got []struct {
				Number       int
				Head, Reason string
			}
			_ = json.Unmarshal(raw, &got)
			var reasons []string
			for i, entry := range got {
				reasons = append(reasons, entry.Reason)
				if entry.Number != 20+i || entry.Head != open[i]["head"] {
					t.Fatalf("supersedes.json = %s", raw)
				}
			}
			if strings.Join(reasons, ",") != strings.Join(tc.want, ",") || (tc.want == nil) != (readErr != nil) {
				t.Fatalf("supersedes = %v (%v), want %v\n%s", reasons, readErr, tc.want, stdout)
			}
			if _, err := os.Stat(filepath.Join(candidates, "provider", "metadata.json")); tc.want == nil && !tc.noCandidate && err == nil {
				t.Fatal("decide kept the candidate of a kind whose PRs stay open")
			}
			if note, _ := os.ReadFile(filepath.Join(out, "note-provider.md")); string(note) != tc.note {
				t.Fatalf("note = %q, want %q", note, tc.note)
			}
		})
	}
}

// TestUpstreamRefreshPublishSupersedes proves that publish checks each PR of
// the supersede list again, opens the new PR first, and only then comments on
// and closes the old one; that a stop a person set since the refresh, a moved
// head of a PR superseded for its checks, or an open PR off the list publishes
// nothing; that a resumed run closes what the first attempt left open; and
// that the branch of a closed PR goes only when the branch check allows it,
// while a kept branch or a failed delete shows in the job log and leaves the
// run green.
func TestUpstreamRefreshPublishSupersedes(t *testing.T) {
	t.Parallel()
	old, moved, resumed := strings.Repeat("b", 40), strings.Repeat("f", 40), strings.Repeat("d", 40)
	listed := func(number int, run, head string) map[string]any {
		return map[string]any{"number": number, "title": "Refresh pinned upstreams (provider)", "url": "https://github.com/o/r/pull/" + itoa(number),
			"headRefName": "codex/upstream-refresh-provider-" + run, "headRefOid": head, "isCrossRepository": false}
	}
	// Each call is the argument list that the fake gh logged, split into
	// fields; a call matches a wanted one when its first fields are equal.
	create := []string{"pr", "create"}
	comment := []string{"api", "repos/o/r/issues/9/comments"}
	closeOld := []string{"api", "-X", "PATCH", "repos/o/r/pulls/9", "-f", "state=closed"}
	patch := []string{"api", "-X", "PATCH"}
	const oldBranch, oldRef = "codex/upstream-refresh-provider-7", "ref-upstream-refresh-provider-7"
	readRef := []string{"api", "repos/o/r/git/ref/heads/" + oldBranch}
	deleteOld := []string{"api", "-X", "DELETE", "repos/o/r/git/refs/heads/" + oldBranch}
	anyDelete := []string{"api", "-X", "DELETE"}
	const closed = "- closed https://github.com/o/r/pull/9: merged into main, it no longer gives the tree that this run built"
	cases := []struct {
		name    string
		reason  string
		open    []any
		pr      func(map[string]any)
		commits func([]any)
		ref     string // the head of the old branch; empty means no branch
		fail    string // a read of the status fake that fails
		moved   bool
		env     []string
		wantErr bool
		want    [][]string
		forbid  [][]string
		audit   string
		log     string // a line the job log must hold
	}{
		{name: "the new PR opens, then the old one closes", reason: "differs", open: []any{listed(9, "7", old)},
			want: [][]string{create, comment, closeOld}, forbid: [][]string{anyDelete}, audit: closed},
		{name: "the branch of the closed PR goes", reason: "differs", open: []any{listed(9, "7", old)}, ref: old,
			want: [][]string{create, comment, closeOld, readRef, deleteOld}, audit: "- deleted branch `" + oldBranch + "` of #9",
			log: "Deleted branch " + oldBranch + " of superseded PR #9."},
		{name: "a failed delete shows in the log and keeps the run green", reason: "differs", open: []any{listed(9, "7", old)}, ref: old, env: []string{"FAKE_DELETE_FAIL=1"},
			want: [][]string{closeOld, deleteOld}, audit: "- could not delete branch `" + oldBranch + "` of #9; delete it by hand",
			log: "::warning::Could not delete branch " + oldBranch + " of superseded PR #9: gh: Reference update failed (HTTP 422)"},
		{name: "a branch that moved after the close stays", reason: "differs", open: []any{listed(9, "7", old)}, ref: moved,
			want: [][]string{closeOld, readRef}, forbid: [][]string{anyDelete}, audit: "- kept the branch of #9: the branch moved after the close"},
		{name: "a branch update of a person keeps the branch", reason: "differs", open: []any{listed(9, "7", old)}, ref: old,
			commits: func(c []any) {
				c[0].(map[string]any)["author"] = map[string]any{"id": 5}
				c[0].(map[string]any)["parents"] = []any{map[string]any{"sha": "1"}, map[string]any{"sha": "2"}}
			},
			want: [][]string{closeOld}, forbid: [][]string{readRef, anyDelete}, audit: "- kept the branch of #9: a commit is not one of the refresh App"},
		{name: "a failed branch read shows in the log and keeps the run green", reason: "differs", open: []any{listed(9, "7", old)}, ref: old, fail: oldRef,
			want: [][]string{closeOld, readRef}, forbid: [][]string{anyDelete}, audit: "- kept the branch of #9: its state cannot be read",
			log: "::warning::Kept the branch of superseded PR #9: its state cannot be read. gh: Server Error (HTTP 502)"},
		{name: "a stop set since the refresh publishes nothing", reason: "differs", open: []any{listed(9, "7", old)}, pr: func(p map[string]any) { p["draft"] = true },
			forbid: [][]string{create, {"api", "repos/o/r/git/refs"}, patch, comment}, audit: "- provider: skipped, refresh PR #9 is no longer one to supersede: a person marked it draft"},
		{name: "a moved head of a PR superseded for its checks publishes nothing", reason: "checks", open: []any{listed(9, "7", moved)},
			pr: func(p map[string]any) { p["head"].(map[string]any)["sha"] = moved }, forbid: [][]string{create, patch},
			audit: "- provider: skipped, refresh PR #9 is no longer one to supersede: its head changed since the refresh, so its checks run again"},
		{name: "an open PR off the list publishes nothing", reason: "differs", open: []any{listed(9, "7", old), listed(10, "8", old)},
			forbid: [][]string{create, patch, {"api", "repos/o/r/pulls/9"}}, audit: "- provider: skipped, refresh PR already open: https://github.com/o/r/pull/10"},
		{name: "a resumed run closes what the first attempt left open", reason: "differs", moved: true, open: []any{listed(30, "42", resumed), listed(9, "7", old)},
			want: [][]string{closeOld}, forbid: [][]string{create, {"api", "-X", "PATCH", "repos/o/r/pulls/30"}}, audit: closed},
		{name: "a failed close fails the run and keeps the new PR", reason: "differs", open: []any{listed(9, "7", old)}, env: []string{"FAKE_CLOSE_FAIL=1"}, wantErr: true,
			want: [][]string{create}, forbid: [][]string{patch, {"api", "-X", "DELETE"}}, audit: "- could not close https://github.com/o/r/pull/9; the next run supersedes it"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newPublishFixture(t, func(c string) { mustWrite(t, filepath.Join(c, "plain.txt"), []byte("two\n"), 0o644) }, nil)
			root := filepath.Dir(f.candidate)
			status := writeSupersedeFakeGH(t, root)
			pr := supersedePR(9, "provider", "7", old)
			if tc.pr != nil {
				tc.pr(pr)
			}
			writeJSON(t, filepath.Join(root, "pr-9.json"), pr)
			commits := supersedeCommits(pr["head"].(map[string]any)["sha"].(string))
			if tc.commits != nil {
				tc.commits(commits)
			}
			writeJSON(t, filepath.Join(root, "commits-9.json"), commits)
			if tc.ref != "" {
				writeJSON(t, filepath.Join(root, oldRef+".json"), supersedeRef(oldBranch, tc.ref))
			}
			if tc.fail != "" {
				mustWrite(t, filepath.Join(root, "fail-"+tc.fail), nil, 0o644)
			}
			writeJSON(t, filepath.Join(f.candidateDir(), "supersedes.json"), []any{map[string]any{"number": 9, "head": old, "reason": tc.reason}})
			open, _ := json.Marshal(tc.open)
			main := f.base
			if tc.moved {
				main = strings.Repeat("a", 40)
			}
			out, err := f.run(t, main, append([]string{"FAKE_TREE=" + f.tree, "FAKE_ALLOW_WRITES=1", "FAKE_COMMIT=" + strings.Repeat("c", 40),
				"FAKE_EXISTING_PR=" + string(open), "FAKE_STATUS_GH=" + filepath.Join(status, "gh"), "FAKE_DIR=" + root}, tc.env...)...)
			if (err != nil) != tc.wantErr {
				t.Fatalf("publish error = %v, want error %v\n%s", err, tc.wantErr, out)
			}
			log, _ := os.ReadFile(filepath.Join(filepath.Dir(f.path), "gh.log"))
			var calls [][]string
			for _, line := range strings.Split(string(log), "\n") {
				calls = append(calls, strings.Fields(line))
			}
			first := func(prefix []string) int {
				return slices.IndexFunc(calls, func(call []string) bool { return len(call) >= len(prefix) && slices.Equal(call[:len(prefix)], prefix) })
			}
			last := -1
			for _, w := range tc.want {
				at := first(w)
				if at <= last {
					t.Fatalf("gh calls = %q, want %q after the calls before it", log, w)
				}
				last = at
			}
			for _, w := range tc.forbid {
				if first(w) >= 0 {
					t.Fatalf("gh calls = %q, must not include %q", log, w)
				}
			}
			if audit, _ := os.ReadFile(f.audit); !slices.Contains(strings.Split(string(audit), "\n"), tc.audit) {
				t.Fatalf("audit = %q, want the line %q", audit, tc.audit)
			}
			if tc.log != "" && !slices.Contains(strings.Split(out, "\n"), tc.log) {
				t.Fatalf("job log = %q, want the line %q", out, tc.log)
			}
		})
	}
}
