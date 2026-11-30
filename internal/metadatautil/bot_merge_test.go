// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	bmDependabot = botMergeUser{"dependabot[bot]", botMergeDependabotID}
	bmApp        = botMergeUser{"workcell-upstream-refresh[bot]", botMergeRefreshBotID}
	bmBumped     = strings.Replace(bmGoMod, "v1.0.0", "v1.1.0", 1)
)

const (
	bmPin    = "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1"
	bmPin2   = "actions/checkout@0000000000000000000000000000000000000001"
	bmGoMod  = "module example.com/x\n\ngo 1.25\n\nrequire example.com/a v1.0.0\n"
	bmWF     = "jobs:\n  a:\n    steps:\n      - uses: " + bmPin + " # v7.0.1\n"
	bmInputs = bmPin + "\tfetch-depth,ref\n"
	bmDocker = "ARG NODE_BASE_IMAGE=node:24-trixie-slim@sha256:1111111111111111111111111111111111111111111111111111111111111111\nFROM ${NODE_BASE_IMAGE}\n"
	bmPkg    = "{\n  \"dependencies\": {\n    \"a\": \"1.0.0\"\n  }\n}\n"
	bmLock   = "{\n  \"node_modules/a\": {\n    \"version\": \"1.0.0\",\n    \"resolved\": \"https://registry.npmjs.org/a/-/a-1.0.0.tgz\"\n  }\n}\n"
)

func bmRun(id int64, name, status, conclusion string, app int64) botMergeRun {
	return botMergeRun{ID: id, Name: name, Status: status, Conclusion: conclusion, App: &struct{ ID int64 }{app}}
}

func bmPR(user botMergeUser, ref string, edit func(*botMergePR)) botMergePR {
	pr := botMergePR{Number: 7, NodeID: "PR_7", State: "open", User: user}
	pr.Head.Ref, pr.Head.SHA, pr.Base.Ref, pr.Base.Repo.ID = ref, strings.Repeat("a", 40), "main", 1
	pr.Head.Repo = &struct {
		ID       int64
		FullName string `json:"full_name"`
	}{1, "o/r"}
	if edit != nil {
		edit(&pr)
	}
	return pr
}

// bmRepo is a git repository in which each commit writes files on top of a
// parent; an empty content removes the file.
type bmRepo struct {
	t    *testing.T
	root string
}

func (r bmRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.root, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r bmRepo) commit(parent string, files map[string]string) string {
	r.t.Helper()
	if parent != "" {
		r.git("checkout", "-q", "--detach", parent)
	}
	for path, content := range files {
		if content == "" {
			r.git("rm", "-q", "--", path)
			continue
		}
		full := filepath.Join(r.root, path)
		if err := errors.Join(os.MkdirAll(filepath.Dir(full), 0o755), os.WriteFile(full, []byte(content), 0o644)); err != nil {
			r.t.Fatal(err)
		}
		r.git("add", "--", path)
	}
	r.git("commit", "-q", "--allow-empty", "-m", "x")
	return r.git("rev-parse", "HEAD")
}

// newBMRepo makes a repository whose first commit holds files, or a small
// copy of each file kind that a Dependabot PR may edit.
func newBMRepo(t *testing.T, files map[string]string) (bmRepo, string) {
	r := bmRepo{t, t.TempDir()}
	r.git("init", "-q", "-b", "main")
	if files == nil {
		files = map[string]string{"go.mod": bmGoMod, "README.md": "readme\n", ".github/workflows/ci.yml": bmWF, workflowActionInputsPath: bmInputs,
			"runtime/container/Dockerfile": bmDocker, "tools/markdownlint/package.json": bmPkg, "tools/markdownlint/package-lock.json": bmLock}
	}
	return r, r.commit("", files)
}

func TestBotMergeScope(t *testing.T) {
	r, base := newBMRepo(t, nil)
	r.git("update-index", "--chmod=+x", "go.mod")
	r.git("commit", "-q", "-m", "x")
	if hold, err := (BotMerge{Root: r.root}).scope("dependabot", base, r.git("rev-parse", "HEAD")); err != nil || !strings.Contains(hold, "go.mod is out") {
		t.Errorf("a mode change: scope() = (%q, %v)", hold, err)
	}
	files := map[string]string{}
	for _, rel := range []string{"go.mod", "runtime/container/Dockerfile", "tools/validator/Dockerfile"} {
		data, err := os.ReadFile(filepath.Join("..", "..", rel))
		if err != nil {
			t.Fatal(err)
		}
		files[rel] = string(data)
	}
	r, base = newBMRepo(t, files)
	bump := map[string]string{"go.mod": regexp.MustCompile(`(?m)^toolchain go.*$`).ReplaceAllString(files["go.mod"], "toolchain go1.99.1")}
	if hold, err := (BotMerge{Root: r.root}).scope("toolchain", base, r.commit(base, bump)); hold != "" || err != nil {
		t.Errorf("a toolchain bump: scope() = (%q, %v)", hold, err)
	}
}

// bmHub is a fake GitHub API for one bot PR, and for a second one of the
// same bot when second is set.
type bmHub struct {
	t            *testing.T
	main         string
	pr           botMergePR
	second       bool
	later        func(*botMergePR) // edits each read of the one PR
	commits      []botMergeCommit
	runs         []botMergeRun
	statuses     []map[string]string
	node         string // the GraphQL answer on the reviews
	hiddenRuns   int
	refuse       bool // merge and update-branch
	refuseCommit bool
	bodies       map[string]string
}

func (h *bmHub) serve(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	call := req.Method + " " + req.URL.Path
	h.bodies[call] += string(body)
	answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	pr, list := h.pr, []botMergePR{h.pr}
	if h.later != nil {
		h.later(&pr)
	}
	if h.second {
		list = append(list, list[0])
		list[1].Number = 8
	}
	switch pull := "/repos/o/r/pulls/7"; call {
	case "GET /repos/o/r/git/ref/heads/main":
		answer(map[string]any{"object": map[string]string{"sha": h.main}})
	case "GET /repos/o/r/pulls":
		answer(list)
	case "GET " + pull:
		answer(pr)
	case "GET " + pull + "/commits":
		answer(h.commits)
	case "GET /repos/o/r/commits/" + h.pr.Head.SHA + "/check-runs":
		answer(map[string]any{"total_count": len(h.runs) + h.hiddenRuns, "check_runs": h.runs})
	case "GET /repos/o/r/commits/" + h.pr.Head.SHA + "/status":
		answer(map[string]any{"statuses": h.statuses})
	case "POST /graphql":
		if h.refuseCommit && strings.Contains(string(body), "createCommitOnBranch") {
			answer(map[string]any{"errors": []map[string]string{{"message": "refused"}}})
			return
		}
		answer(map[string]any{"data": map[string]any{
			"node":                 json.RawMessage(h.node),
			"createCommitOnBranch": map[string]any{"commit": map[string]string{"oid": strings.Repeat("9", 40)}},
		}})
	case "PUT " + pull + "/merge", "PUT " + pull + "/update-branch":
		if h.refuse {
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
		answer(map[string]string{"message": "refused"})
	default:
		h.t.Errorf("unexpected API call %s", call)
		w.WriteHeader(http.StatusNotFound)
	}
}

func (h *bmHub) start(root string) (BotMerge, *bytes.Buffer) {
	server := httptest.NewServer(http.HandlerFunc(h.serve))
	h.t.Cleanup(server.Close)
	h.bodies, h.node = map[string]string{}, bmNode(7, "", "")
	var out bytes.Buffer
	client := BotMergeClient{server.URL, "token", server.Client()}
	fetch := func(context.Context, string, string, string, string) ([]byte, error) {
		return []byte("inputs:\n  ref:\n"), nil
	}
	return BotMerge{Repo: "o/r", Root: root, Required: []string{"Validate repository"}, Read: client, Write: client, Fetch: fetch, Out: &out}, &out
}

// bmNode is the GraphQL answer on the reviews and threads of PR number.
func bmNode(number int, reviews, threads string) string {
	return fmt.Sprintf(`{"number": %d, "latestOpinionatedReviews": {"totalCount": %d, "nodes": [%s]}, "reviewThreads": {"totalCount": %d, "nodes": [%s]}}`,
		number, strings.Count(reviews, "{"), reviews, strings.Count(threads, "{"), threads)
}

func bmCommit(sha string, author botMergeUser, parents ...string) botMergeCommit {
	c := botMergeCommit{SHA: sha, Author: &author}
	c.Commit.Verification.Verified = true
	for _, parent := range parents {
		c.Parents = append(c.Parents, struct{ SHA string }{parent})
	}
	return c
}

func TestBotMergeMerge(t *testing.T) {
	const merge, update, actions = "PUT /repos/o/r/pulls/7/merge", "PUT /repos/o/r/pulls/7/update-branch", "dependabot/github_actions/x"
	const vr, gha = "Validate repository", botMergeActionsAppID
	for name, tc := range map[string]struct {
		ref, table     string            // the PR branch; the table it commits
		files          map[string]string // the Dependabot commit, a go.mod bump by default
		app            map[string]string // an App commit on top
		behind, merged bool              // main moved on; the head merged it in
		refresh        bool              // the App opened the PR
		edit           func(h *bmHub)
		want, call     string
	}{
		"merges a clean Dependabot PR":          {want: "merged", call: merge},
		"waits when main moved":                 {edit: func(h *bmHub) { h.main = strings.Repeat("d", 40) }, want: "not at this checkout"},
		"commits the action inputs table":       {ref: actions, files: map[string]string{".github/workflows/ci.yml": strings.Replace(bmWF, bmPin, bmPin2, 1)}, want: "committed the action inputs table", table: bmPin2 + "\tref\n"},
		"holds a refused inputs commit":         {ref: actions, files: map[string]string{".github/workflows/ci.yml": strings.Replace(bmWF, bmPin, bmPin2, 1)}, edit: func(h *bmHub) { h.refuseCommit = true }, want: "held: GitHub refused the action inputs commit: refused", table: bmPin2 + "\tref\n"},
		"holds an action bump with its row":     {ref: actions, files: map[string]string{".github/workflows/ci.yml": strings.Replace(bmWF, bmPin, bmPin2, 1), workflowActionInputsPath: bmPin2 + "\tref\n"}, want: "no Workflows permission"},
		"merges one PR a run":                   {edit: func(h *bmHub) { h.second = true }, want: `#8 "dependabot/go_modules/x": waiting: this run merged a PR`, call: merge},
		"merges after a merge of main":          {merged: true, want: "merged", call: merge},
		"merges with an App inputs commit":      {app: map[string]string{workflowActionInputsPath: bmInputs + bmPin2 + "\tref\n"}, want: "merged", call: merge},
		"holds an App commit of another file":   {app: map[string]string{"README.md": "x\n"}, want: "changes more than"},
		"holds a provider PR out of its scope":  {refresh: true, ref: "codex/upstream-refresh-provider-42", want: "the provider scope guard did not pass"},
		"holds a toolchain PR out of its scope": {refresh: true, ref: "codex/upstream-refresh-toolchain-42", want: "the toolchain scope guard did not pass"},
		"holds the App on a Dependabot branch":  {refresh: true, want: "does not match"},
		"holds Dependabot on a refresh branch":  {edit: func(h *bmHub) { h.pr.Head.Ref = "codex/upstream-refresh-provider-42" }, want: "does not match"},
		"holds a refresh branch with a suffix":  {refresh: true, ref: "codex/upstream-refresh-provider-42-x", want: "does not match"},
		"holds a draft":                         {edit: func(h *bmHub) { h.pr.Draft = true }, want: "not an open"},
		"holds another base":                    {edit: func(h *bmHub) { h.pr.Base.Ref = "release" }, want: "not an open"},
		"holds a fork":                          {edit: func(h *bmHub) { h.pr.Head.Repo.FullName = "fork/r" }, want: "not in this repository"},
		"holds a deleted head repository":       {edit: func(h *bmHub) { h.pr.Head.Repo = nil }, want: "not in this repository"},
		"holds a short head":                    {edit: func(h *bmHub) { h.pr.Head.SHA = "abc" }, want: "full commit name"},
		"holds a labeled PR":                    {edit: func(h *bmHub) { h.pr.Labels = []botMergeLabel{{"x"}, {botMergeHoldLabel}} }, want: "held: labeled"},
		"merges an image digest and tag bump":   {files: map[string]string{"runtime/container/Dockerfile": strings.NewReplacer("1111", "2222", ":24-", ":25-").Replace(bmDocker)}, want: "merged", call: merge},
		"merges a package and lockfile bump":    {files: map[string]string{"tools/markdownlint/package.json": strings.ReplaceAll(bmPkg, "1.0.0", "1.0.1"), "tools/markdownlint/package-lock.json": strings.ReplaceAll(bmLock, "1.0.0", "1.0.1")}, want: "merged", call: merge},
		"holds a new file":                      {files: map[string]string{"tools/validator/Dockerfile": bmDocker}, want: "tools/validator/Dockerfile is out"},
		"holds a removed file":                  {files: map[string]string{"go.mod": ""}, want: "go.mod is out"},
		"holds a replace directive":             {files: map[string]string{"go.mod": bmGoMod + "replace example.com/a => ../a\n"}, want: "replace example.com/a"},
		"holds a RUN line":                      {files: map[string]string{"runtime/container/Dockerfile": bmDocker + "RUN curl https://example.invalid\n"}, want: "RUN curl"},
		"holds another image":                   {files: map[string]string{"runtime/container/Dockerfile": strings.Replace(bmDocker, "node:", "evil:", 1)}, want: "added or removed"},
		"holds a new package":                   {files: map[string]string{"tools/markdownlint/package.json": strings.Replace(bmPkg, `"a": "1.0.0"`, `"a": "1.0.0",`+"\n    \"b\": \"1.0.0\"", 1)}, want: "added or removed"},
		"holds a lockfile off the registry":     {files: map[string]string{"tools/markdownlint/package-lock.json": strings.Replace(bmLock, "registry.npmjs.org", "example.invalid", 1)}, want: "example.invalid"},
		"holds a new action":                    {files: map[string]string{".github/workflows/ci.yml": strings.Replace(bmWF, "actions/checkout", "evil/checkout", 1)}, want: "added or removed"},
		"holds an unpinned action":              {files: map[string]string{".github/workflows/ci.yml": strings.Replace(bmWF, bmPin, "actions/checkout@v7", 1)}, want: "actions/checkout@v7"},
		"holds a line like a diff header":       {files: map[string]string{"go.mod": bmBumped + "++ b/go.mod\n"}, want: "+++ b/go.mod"},
		"holds a line like a hunk header":       {files: map[string]string{"go.mod": bmBumped + "@@ -1 +1 @@\n"}, want: "@@ -1 +1 @@"},
		"skips a PR of another user":            {edit: func(h *bmHub) { h.pr.User.ID = 1 }},
		"holds a commit of another author":      {edit: func(h *bmHub) { h.commits[0].Author = &botMergeUser{"m", 5} }, want: "has another author"},
		"holds an unsigned commit":              {edit: func(h *bmHub) { h.commits[0].Commit.Verification.Verified = false }, want: "no verified signature"},
		"holds a list that misses the head":     {edit: func(h *bmHub) { h.commits[0].SHA = strings.Repeat("b", 40) }, want: "does not end at the head"},
		"holds an out-of-scope change":          {files: map[string]string{"go.mod": bmBumped, "README.md": "x\n"}, want: "README.md is out"},
		"waits for a run with no app":           {edit: func(h *bmHub) { h.runs[0].App = nil }, want: `waiting: check "Validate repository" runs`},
		"merges past an older failure":          {edit: func(h *bmHub) { h.runs = append(h.runs, bmRun(0, vr, "completed", "failure", gha)) }, want: "merged", call: merge},
		"holds a newer failure":                 {edit: func(h *bmHub) { h.runs = append(h.runs, bmRun(9, vr, "completed", "failure", gha)) }, want: `held: check "Validate repository" did not pass`},
		"holds another app's failure":           {edit: func(h *bmHub) { h.runs = append(h.runs, bmRun(9, vr, "completed", "failure", 999)) }, want: `held: check "Validate repository" did not pass`},
		"holds a skipped required check":        {edit: func(h *bmHub) { h.runs[0].Conclusion = "skipped" }, want: `held: check "Validate repository" did not pass`},
		"merges past a cancelled check":         {edit: func(h *bmHub) { h.runs = append(h.runs, bmRun(2, "S", "completed", "cancelled", gha)) }, want: "merged", call: merge},
		"waits for an optional check":           {edit: func(h *bmHub) { h.runs = append(h.runs, bmRun(2, "S", "in_progress", "", gha)) }, want: `waiting: check "S" runs`},
		"waits for GitHub Actions' check":       {edit: func(h *bmHub) { h.runs[0].App.ID = 999 }, want: `waiting: check "Validate repository" runs`},
		"holds on a failed optional check":      {edit: func(h *bmHub) { h.runs = append(h.runs, bmRun(2, "S", "completed", "failure", gha)) }, want: `held: check "S" did not pass`},
		"holds a long check run list":           {edit: func(h *bmHub) { h.hiddenRuns = 1 }, want: "held: the check run list"},
		"holds on a failed status":              {edit: func(h *bmHub) { h.statuses = []map[string]string{{"context": "ext", "state": "error"}} }, want: `held: check "status ext" did not pass`},
		"holds on a request for changes":        {edit: func(h *bmHub) { h.node = bmNode(7, `{"state": "CHANGES_REQUESTED"}`, "") }, want: "requested changes"},
		"merges after an approval":              {edit: func(h *bmHub) { h.node = bmNode(7, `{"state": "APPROVED"}`, "") }, want: "merged", call: merge},
		"holds the reviews of another PR":       {edit: func(h *bmHub) { h.node = bmNode(8, "", "") }, want: "reviews of another PR"},
		"holds on an open thread":               {edit: func(h *bmHub) { h.node = bmNode(7, "", `{"isResolved": true}, {"isResolved": false}`) }, want: "thread is not resolved"},
		"updates a branch behind main":          {behind: true, want: "updated the branch from main", call: update},
		"waits behind main while CI runs":       {behind: true, edit: func(h *bmHub) { h.runs[0].Status = "queued" }, want: "waiting: behind main"},
		"holds a refused update":                {behind: true, edit: func(h *bmHub) { h.refuse = true }, want: "held: GitHub refused the branch update: refused", call: update},
		"holds a truncated thread list":         {edit: func(h *bmHub) { h.node = strings.Replace(h.node, `0, "nodes": []}}`, `1, "nodes": []}}`, 1) }, want: "thread is not resolved"},
		"holds when the head moves":             {edit: func(h *bmHub) { h.later = func(p *botMergePR) { p.Head.SHA = strings.Repeat("c", 40) } }, want: "changed during the review"},
		"holds a label added in the review":     {edit: func(h *bmHub) { h.later = func(p *botMergePR) { p.Labels = []botMergeLabel{{botMergeHoldLabel}} } }, want: "changed during the review"},
		"holds a refused merge":                 {edit: func(h *bmHub) { h.refuse = true }, want: "held: GitHub refused the merge: refused", call: merge},
	} {
		t.Run(name, func(t *testing.T) {
			r, base := newBMRepo(t, nil)
			if tc.ref == "" {
				tc.ref = "dependabot/go_modules/x"
			}
			if tc.files == nil {
				tc.files = map[string]string{"go.mod": bmBumped}
			}
			head := r.commit(base, tc.files)
			author := map[bool]botMergeUser{false: bmDependabot, true: bmApp}[tc.refresh]
			commits, main := []botMergeCommit{bmCommit(head, author, base)}, base
			if tc.behind || tc.merged {
				main = r.commit(base, map[string]string{"README.md": "newer\n"})
			}
			if tc.merged {
				r.git("checkout", "-q", "--detach", head)
				r.git("merge", "-q", "--no-edit", main)
				head = r.git("rev-parse", "HEAD")
				commits = append(commits, bmCommit(head, botMergeUser{"web-flow", 19864447}, commits[0].SHA, main))
			}
			if tc.app != nil {
				head = r.commit(head, tc.app)
				commits = append(commits, bmCommit(head, bmApp, commits[0].SHA))
			}
			r.git("checkout", "-q", "--detach", main)
			h := &bmHub{t: t, main: main, pr: bmPR(author, tc.ref, func(p *botMergePR) { p.Head.SHA = head }), commits: commits,
				runs: []botMergeRun{bmRun(1, "Validate repository", "completed", "success", botMergeActionsAppID)}}
			b, out := h.start(r.root)
			if tc.edit != nil {
				tc.edit(h)
			}
			if err := b.Merge(context.Background()); err != nil || (tc.want == "") != (out.Len() == 0) || !strings.Contains(out.String(), tc.want) {
				t.Fatalf("Merge() = %v, output %q, want %q", err, out, tc.want)
			}
			for _, call := range []string{merge, update} {
				if _, ok := h.bodies[call]; ok != (call == tc.call) {
					t.Fatalf("calls = %v, want %q", h.bodies, tc.call)
				}
			}
			graphql := h.bodies["POST /graphql"]
			if strings.Contains(graphql, "createCommitOnBranch") != (tc.table != "") || tc.table != "" && !strings.Contains(graphql, `"expectedHeadOid":"`+head+`"`) ||
				tc.table != "" && !strings.Contains(graphql, `"branchName":"`+tc.ref+`"`) || !strings.Contains(graphql, base64.StdEncoding.EncodeToString([]byte(tc.table))) {
				t.Fatalf("GraphQL calls = %s, want a commit of %q", graphql, tc.table)
			}
			if want := map[string]string{merge: `{"merge_method":"merge","sha":"` + head + `"}`, update: `{"expected_head_sha":"` + head + `"}`}[tc.call]; tc.call != "" && h.bodies[tc.call] != want {
				t.Fatalf("%s body = %q, want %q", tc.call, h.bodies[tc.call], want)
			}
		})
	}
}
