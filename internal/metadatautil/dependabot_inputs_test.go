// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	diPin    = "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1"
	diPin2   = "actions/checkout@0000000000000000000000000000000000000001"
	diWF     = "jobs:\n  a:\n    steps:\n      - uses: " + diPin + " # v7.0.1\n"
	diInputs = diPin + "\tfetch-depth,ref\n"
)

// diGit runs git in root for a test, with no user or system config.
func diGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// diCommit writes files on top of the checked-out commit and commits them.
func diCommit(t *testing.T, root string, files map[string]string) string {
	t.Helper()
	for path, content := range files {
		full := filepath.Join(root, path)
		if err := errors.Join(os.MkdirAll(filepath.Dir(full), 0o755), os.WriteFile(full, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
		diGit(t, root, "add", "--", path)
	}
	diGit(t, root, "commit", "-q", "--allow-empty", "-m", "x")
	return diGit(t, root, "rev-parse", "HEAD")
}

type diCommitJSON struct {
	SHA       string              `json:"sha"`
	Author    *struct{ ID int64 } `json:"author"`
	Committer *struct{ ID int64 } `json:"committer"`
	Parents   []map[string]string `json:"parents"`
	Commit    map[string]any      `json:"commit"`
}

func TestDependabotInputsRun(t *testing.T) {
	bumped := strings.Replace(diWF, diPin, diPin2, 1)
	for name, tc := range map[string]struct {
		files                 map[string]string // the Dependabot commit; a pin bump by default
		edit                  func(pr map[string]any, commits []diCommitJSON)
		prs                   int
		refuse, commit, moved bool
		want                  string
	}{
		"commits the table":          {commit: true, want: "committed the action inputs table as 9999"},
		"leaves an up-to-date table": {files: map[string]string{".github/workflows/ci.yml": strings.Replace(diWF, "v7.0.1", "v7.0.2", 1)}, want: "the table is up to date"},
		"notes a full page of PRs":   {prs: 100, commit: true, want: "more than one page of open PRs"},
		"waits when main moved":      {moved: true, want: "not at this checkout"},
		"leaves a refused commit":    {refuse: true, commit: true, want: "left: GitHub refused the commit: refused"},
		"skips another user": {edit: func(pr map[string]any, _ []diCommitJSON) {
			pr["user"] = map[string]any{"login": "dependabot[bot]", "id": 1}
		}},
		"skips another ecosystem": {edit: func(pr map[string]any, _ []diCommitJSON) {
			pr["head"].(map[string]any)["ref"] = "dependabot/go_modules/x"
		}},
		"leaves a draft": {edit: func(pr map[string]any, _ []diCommitJSON) { pr["draft"] = true }, want: "left: not an open"},
		"leaves a fork": {edit: func(pr map[string]any, _ []diCommitJSON) {
			pr["head"].(map[string]any)["repo"] = map[string]string{"full_name": "fork/r"}
		}, want: "left: not an open"},
		"leaves a commit of another author":   {edit: func(_ map[string]any, c []diCommitJSON) { c[0].Author.ID = 5 }, want: "is not one Dependabot made"},
		"leaves a commit GitHub did not make": {edit: func(_ map[string]any, c []diCommitJSON) { c[0].Committer.ID = 5 }, want: "is not one Dependabot made"},
		"leaves a signature of no known key": {edit: func(_ map[string]any, c []diCommitJSON) {
			c[0].Commit["verification"] = map[string]any{"verified": true, "reason": "unknown_key"}
		}, want: "is not one Dependabot made"},
		"leaves a merge":                     {edit: func(_ map[string]any, c []diCommitJSON) { c[0].Parents = append(c[0].Parents, c[0].Parents[0]) }, want: "is not one Dependabot made"},
		"leaves a list that misses the head": {edit: func(_ map[string]any, c []diCommitJSON) { c[0].SHA = strings.Repeat("b", 40) }, want: "does not end at the head"},
		"leaves another file":                {files: map[string]string{".github/workflows/ci.yml": bumped, "README.md": "x\n"}, want: "left: README.md is not an edit in place of a workflow file"},
		"leaves a new workflow":              {files: map[string]string{".github/workflows/new.yml": bumped}, want: "new.yml is not an edit in place"},
		"leaves a line that is not a pin":    {files: map[string]string{".github/workflows/ci.yml": bumped + "      - run: curl x\n"}, want: "is not a pinned uses: line"},
		"leaves an unpinned action":          {files: map[string]string{".github/workflows/ci.yml": strings.Replace(diWF, diPin, "actions/checkout@v7", 1)}, want: "is not a pinned uses: line"},
		"leaves a new action":                {files: map[string]string{".github/workflows/ci.yml": strings.Replace(bumped, "actions/checkout", "evil/checkout", 1)}, want: "is added or removed, not bumped"},
		"leaves a line like a hunk header":   {files: map[string]string{".github/workflows/ci.yml": bumped + "@@ -1 +1 @@\n"}, want: "is not a pinned uses: line"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			diGit(t, root, "init", "-q", "-b", "main")
			base := diCommit(t, root, map[string]string{".github/workflows/ci.yml": diWF, workflowActionInputsPath: diInputs, "README.md": "readme\n"})
			if tc.files == nil {
				tc.files = map[string]string{".github/workflows/ci.yml": bumped}
			}
			head := diCommit(t, root, tc.files)
			diGit(t, root, "checkout", "-q", "--detach", base)
			pr := map[string]any{"number": 7, "state": "open", "user": map[string]any{"login": "dependabot[bot]", "id": dependabotInputsBotID}, "base": map[string]string{"ref": "main"},
				"head": map[string]any{"ref": "dependabot/github_actions/x", "sha": head, "repo": map[string]string{"full_name": "o/r"}}}
			commits := []diCommitJSON{{SHA: head, Author: &struct{ ID int64 }{dependabotInputsBotID}, Committer: &struct{ ID int64 }{dependabotInputsWebFlowID},
				Parents: []map[string]string{{"sha": base}}, Commit: map[string]any{"verification": map[string]any{"verified": true, "reason": "valid"}}}}
			if tc.edit != nil {
				tc.edit(pr, commits)
			}
			var graphql string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				body, _ := io.ReadAll(req.Body)
				list := []map[string]any{pr}
				for len(list) < tc.prs {
					list = append(list, map[string]any{"number": 8, "user": map[string]any{"login": "x", "id": 1}, "head": pr["head"]})
				}
				main := map[bool]string{false: base, true: strings.Repeat("d", 40)}[tc.moved]
				answer := map[string]any{"GET /repos/o/r/pulls": list, "GET /repos/o/r/pulls/7/commits": commits,
					"GET /repos/o/r/git/ref/heads/main": map[string]any{"object": map[string]string{"sha": main}}}[req.Method+" "+req.URL.Path]
				if req.Method+" "+req.URL.Path == "POST /graphql" {
					graphql += string(body)
					answer = map[string]any{"data": map[string]any{"createCommitOnBranch": map[string]any{"commit": map[string]string{"oid": "9999"}}}}
					if tc.refuse {
						answer = map[string]any{"errors": []map[string]string{{"message": "refused"}}}
					}
				} else if answer == nil {
					t.Errorf("unexpected API call %s %s", req.Method, req.URL)
				}
				_ = json.NewEncoder(w).Encode(answer)
			}))
			defer server.Close()
			fetch := func(context.Context, string, string, string, string) ([]byte, error) {
				return []byte("inputs:\n  ref:\n"), nil
			}
			client := DependabotInputsClient{server.URL, "token", server.Client()}
			var out bytes.Buffer
			d := DependabotInputs{Repo: "o/r", Root: root, Read: client, Write: client, Fetch: fetch, Out: &out}
			if err := d.Run(context.Background()); err != nil || (tc.want == "") != (out.Len() == 0) || !strings.Contains(out.String(), tc.want) {
				t.Fatalf("Run() = %v, output %q, want %q", err, out.String(), tc.want)
			}
			table := base64.StdEncoding.EncodeToString([]byte(diPin2 + "\tref\n"))
			if tc.commit != strings.Contains(graphql, "createCommitOnBranch") || tc.commit && (!strings.Contains(graphql, `"expectedHeadOid":"`+head+`"`) ||
				!strings.Contains(graphql, `"branchName":"dependabot/github_actions/x"`) || !strings.Contains(graphql, `"contents":"`+table+`"`)) {
				t.Fatalf("GraphQL calls = %s, want a commit of the table on %s: %v", graphql, head, tc.commit)
			}
			if got := diGit(t, root, "worktree", "list", "--porcelain"); strings.Count(got, "worktree ") != 1 {
				t.Fatalf("worktrees left behind:\n%s", got)
			}
		})
	}
}
