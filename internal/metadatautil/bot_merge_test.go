// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"bytes"
	"context"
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
	"time"
)

var (
	bmDependabot = botMergeUser{"dependabot[bot]", botMergeDependabotID}
	bmApp        = botMergeUser{"workcell-upstream-refresh[bot]", botMergeRefreshBotID}
	bmBumped     = strings.Replace(bmGoMod, "a v1.0.0", "a v1.1.0", 1)
)

const (
	bmPin    = "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1"
	bmGoMod  = "module example.com/x\n\ngo 1.25\n\nrequire (\n\texample.com/b v1.0.0 // indirect\n)\n\nrequire example.com/a v1.0.0\n\nexclude (\n\texample.com/c v1.0.0\n)\n"
	bmWF     = "jobs:\n  a:\n    steps:\n      - uses: " + bmPin + " # v7.0.1\n"
	bmDocker = "ARG NODE_BASE_IMAGE=node:24-trixie-slim@sha256:1111111111111111111111111111111111111111111111111111111111111111\nFROM ${NODE_BASE_IMAGE}\n"
	bmJobs   = "GET /repos/o/r/actions/runs/50/jobs"
	bmSet    = "GET /repos/o/r/rulesets/3"
)

func bmRun(id int64, name, status, conclusion string, app int64) botMergeRun {
	return botMergeRun{ID: id, Name: name, Status: status, Conclusion: conclusion, App: &struct{ ID int64 }{app}}
}

func bmPR(user botMergeUser, ref string, edit func(*botMergePR)) botMergePR {
	pr := botMergePR{Number: 7, NodeID: "PR_7", State: "open", User: user}
	pr.Head.Label, pr.Head.Ref, pr.Head.SHA, pr.Base.Ref, pr.Base.Repo.ID, pr.Created = "o:"+ref, ref, strings.Repeat("a", 40), "main", 1, time.Unix(2e9, 0)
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
		files = map[string]string{"go.mod": bmGoMod, "README.md": "readme\n", ".github/workflows/ci.yml": bmWF,
			"runtime/container/Dockerfile": bmDocker, "tools/markdownlint/package-lock.json": "{}\n"}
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

// bmHub is a fake GitHub API for one bot PR, listed prs times.
type bmHub struct {
	t          *testing.T
	main       string
	pr         botMergePR
	prs        int               // the length of the PR list
	later      func(*botMergePR) // edits each read of the one PR
	commits    []botMergeCommit
	runs, late []botMergeRun // check runs, and on a second read when late is set
	statuses   []map[string]string
	workflows  []map[string]any
	jobs       map[string][]botMergeRun  // by the call that reads them
	node, next string                    // the GraphQL answer on the reviews; next answers again
	hidden     map[string]int            // the length of each list past the first page
	refuse     bool                      // merge and update-branch
	rules      []map[string]any          // the rules on the head branch
	rulesets   map[string]map[string]any // by the call that reads them
	pinned     map[string][]int64
	events     []map[string]string // of the PR
	same       []botMergePR        // every PR of the branch
	bodies     map[string]string
	reads      map[string]int
}

func (h *bmHub) serve(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	call := req.Method + " " + req.URL.Path
	h.bodies[call] += string(body)
	h.reads[call]++
	answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	pr, list := h.pr, []botMergePR{h.pr}
	if h.later != nil {
		h.later(&pr)
	}
	for len(list) < h.prs {
		list = append(list, list[0])
		list[len(list)-1].Number = 8
	}
	if set, ok := h.rulesets[call]; ok {
		answer(set)
		return
	}
	if jobs, ok := h.jobs[call]; ok {
		answer(map[string]any{"total_count": len(jobs) + h.hidden["jobs"], "jobs": jobs})
		return
	}
	switch pull := "/repos/o/r/pulls/7"; call {
	case "GET /repos/o/r/git/ref/heads/main":
		answer(map[string]any{"object": map[string]string{"sha": h.main}})
	case "GET /repos/o/r/pulls":
		answer(map[bool]any{false: list, true: h.same}[req.URL.Query().Get("head") == "o:"+h.pr.Head.Ref])
	case "GET " + pull:
		answer(pr)
	case "GET " + pull + "/commits":
		answer(h.commits)
	case "GET /repos/o/r/commits/" + h.pr.Head.SHA + "/check-runs":
		runs := map[bool][]botMergeRun{false: h.runs, true: h.late}[h.late != nil && h.reads[call] > 1]
		answer(map[string]any{"total_count": len(runs) + h.hidden["runs"], "check_runs": runs})
	case "GET /repos/o/r/commits/" + h.pr.Head.SHA + "/status":
		answer(map[string]any{"total_count": len(h.statuses) + h.hidden["statuses"], "statuses": h.statuses})
	case "GET /repos/o/r/rules/branches/" + h.pr.Head.Ref:
		answer(h.rules)
	case "GET /repos/o/r/issues/7/events":
		answer(h.events)
	case "GET /repos/o/r/actions/runs":
		answer(map[string]any{"total_count": len(h.workflows), "workflow_runs": h.workflows})
	case "POST /graphql":
		if h.next != "" && strings.Count(h.bodies[call], "latestOpinionatedReviews") > 1 {
			h.node = h.next
		}
		answer(map[string]any{"data": map[string]any{"node": json.RawMessage(h.node)}})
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

// addRun lists a CI run of the PR head, and its jobs unless they are nil.
func (h *bmHub) addRun(id int, event, conclusion string, jobs []botMergeRun) {
	h.workflows = append(h.workflows, map[string]any{"id": id, "path": ".github/workflows/ci.yml", "event": event, "conclusion": conclusion, "run_number": id,
		"head_branch": h.pr.Head.Ref, "head_sha": h.pr.Head.SHA, "head_repository": map[string]int{"id": 1}, "pull_requests": []botMergePR{bmPR(bmApp, "", nil)}})
	if jobs != nil {
		h.jobs[fmt.Sprintf("GET /repos/o/r/actions/runs/%d/jobs", id)] = jobs
	}
}

func (h *bmHub) start(root string) (BotMerge, *bytes.Buffer) {
	server := httptest.NewServer(http.HandlerFunc(h.serve))
	h.t.Cleanup(server.Close)
	h.bodies, h.reads, h.node, h.same = map[string]string{}, map[string]int{}, bmNode(7, "", ""), []botMergePR{h.pr}
	h.pinned = map[string][]int64{"dependabot-writers": {3}, "upstream-refresh-writers": {3}}
	h.rules = []map[string]any{{"type": "deletion", "ruleset_id": 5}, {"type": "creation", "ruleset_id": 3}, {"type": "update", "ruleset_id": 3}} // 5 is never read
	h.rulesets = map[string]map[string]any{bmSet: {"enforcement": "active", "updated_at": "2026-01-01T00:00:00Z", "bypass_actors": []botMergeActor{{5, "RepositoryRole"}, {botMergeRefreshAppID, "Integration"}}},
		"GET /repos/o/r/rulesets/4": {"enforcement": "active", "updated_at": "2026-01-01T00:00:00Z", "bypass_actors": []botMergeActor{{1, "Team"}}}}
	var out bytes.Buffer
	client := BotMergeClient{server.URL, "token", server.Client()}
	return BotMerge{Repo: "o/r", Root: root, Required: []string{"Validate repository"}, Rulesets: h.pinned, Read: client, Write: client, Out: &out}, &out
}

// bmNode is the GraphQL answer on the reviews and threads of PR number.
func bmNode(number int, reviews, threads string) string {
	return fmt.Sprintf(`{"number": %d, "latestOpinionatedReviews": {"totalCount": %d, "nodes": [%s]}, "reviewThreads": {"totalCount": %d, "nodes": [%s]}}`,
		number, strings.Count(reviews, "{"), reviews, strings.Count(threads, "{"), threads)
}

func bmCommit(sha string, author botMergeUser, parents ...string) botMergeCommit {
	c := botMergeCommit{SHA: sha, Author: &author, Committer: &botMergeUser{"web-flow", botMergeWebFlowID}}
	c.Commit.Verification.Verified, c.Commit.Verification.Reason = true, "valid"
	for _, parent := range parents {
		c.Parents = append(c.Parents, struct{ SHA string }{parent})
	}
	return c
}

func TestBotMergeMerge(t *testing.T) {
	const merge, update, vr = "PUT /repos/o/r/pulls/7/merge", "PUT /repos/o/r/pulls/7/update-branch", "Validate repository"
	job := func(name, status, conclusion string) []botMergeRun {
		return []botMergeRun{bmRun(1, name, status, conclusion, 0)}
	}
	for name, tc := range map[string]struct {
		ref                  string            // the PR branch
		files                map[string]string // the Dependabot commit, a go.mod bump by default
		behind, merged, evil bool              // main moved on; the head merged it in, with a change of its own
		refresh              bool              // the App opened the PR
		edit                 func(h *bmHub)
		want, call           string
	}{
		"merges a clean Dependabot PR":                       {want: "merged", call: merge},
		"waits when main moved":                              {edit: func(h *bmHub) { h.main = strings.Repeat("d", 40) }, want: "not at this checkout"},
		"holds a workflow change":                            {ref: "dependabot/github_actions/x", files: map[string]string{".github/workflows/ci.yml": strings.Replace(bmWF, "3d3c", "0000", 1)}, want: "no Workflows permission"},
		"holds an npm lockfile":                              {files: map[string]string{"tools/markdownlint/package-lock.json": "{\"a\": 1}\n"}, want: "package-lock.json is out"},
		"merges one PR a run":                                {edit: func(h *bmHub) { h.prs = 2 }, want: `#8 "dependabot/go_modules/x": waiting: this run merged a PR`, call: merge},
		"merges after a merge of main":                       {merged: true, want: "merged", call: merge},
		"holds a merge with a change of its own":             {merged: true, evil: true, want: "is not a clean merge of main"},
		"holds a merge of another branch":                    {merged: true, edit: func(h *bmHub) { h.commits[1].Parents[1].SHA = h.commits[0].SHA }, want: "is not a clean merge of main"},
		"holds a provider PR out of its scope":               {refresh: true, ref: "codex/upstream-refresh-provider-42", want: "the provider scope guard did not pass"},
		"holds a toolchain PR out of its scope":              {refresh: true, ref: "codex/upstream-refresh-toolchain-42", want: "the toolchain scope guard did not pass"},
		"holds the App on a Dependabot branch":               {refresh: true, want: "does not match"},
		"holds Dependabot on a refresh branch":               {edit: func(h *bmHub) { h.pr.Head.Ref = "codex/upstream-refresh-provider-42" }, want: "does not match"},
		"holds a refresh branch with a suffix":               {refresh: true, ref: "codex/upstream-refresh-provider-42-x", want: "does not match"},
		"holds a draft":                                      {edit: func(h *bmHub) { h.pr.Draft = true }, want: "not an open"},
		"holds another base":                                 {edit: func(h *bmHub) { h.pr.Base.Ref = "release" }, want: "not an open"},
		"holds a fork":                                       {edit: func(h *bmHub) { h.pr.Head.Repo.FullName = "fork/r" }, want: "not in this repository"},
		"holds a deleted head repository":                    {edit: func(h *bmHub) { h.pr.Head.Repo = nil }, want: "not in this repository"},
		"holds a short head":                                 {edit: func(h *bmHub) { h.pr.Head.SHA = "abc" }, want: "full commit name"},
		"holds a labeled PR":                                 {edit: func(h *bmHub) { h.pr.Labels = []botMergeLabel{{"x"}, {botMergeHoldLabel}} }, want: "held: labeled"},
		"merges an image digest and tag bump":                {files: map[string]string{"runtime/container/Dockerfile": strings.NewReplacer("1111", "2222", ":24-", ":25-").Replace(bmDocker)}, want: "merged", call: merge},
		"holds a new file":                                   {files: map[string]string{"tools/validator/Dockerfile": bmDocker}, want: "tools/validator/Dockerfile is out"},
		"holds a removed file":                               {files: map[string]string{"go.mod": ""}, want: "go.mod is out"},
		"holds a replace directive":                          {files: map[string]string{"go.mod": bmGoMod + "replace example.com/a => ../a\n"}, want: "replace example.com/a"},
		"holds a new module":                                 {files: map[string]string{"go.mod": bmGoMod + "require example.com/b v1.0.0\n"}, want: `"example.com/b" is added or removed`},
		"holds a downgrade":                                  {files: map[string]string{"go.mod": strings.Replace(bmGoMod, "a v1.0.0", "a v0.9.0", 1)}, want: "not to a newer release"},
		"holds a pseudo-version":                             {files: map[string]string{"go.mod": strings.Replace(bmGoMod, "a v1.0.0", "a v1.1.0-0.20260101000000-abcdefabcdef", 1)}, want: "not to a newer release"},
		"holds a RUN line":                                   {files: map[string]string{"runtime/container/Dockerfile": bmDocker + "RUN curl https://example.invalid\n"}, want: "RUN curl"},
		"holds another image":                                {files: map[string]string{"runtime/container/Dockerfile": strings.Replace(bmDocker, "node:", "evil:", 1)}, want: "added or removed"},
		"holds a line like a hunk header":                    {files: map[string]string{"go.mod": bmBumped + "@@ -1 +1 @@\n"}, want: "@@ -1 +1 @@"},
		"skips a PR of another user":                         {edit: func(h *bmHub) { h.pr.User.ID = 1 }},
		"holds a commit of another author":                   {edit: func(h *bmHub) { h.commits[0].Author = &botMergeUser{"x", 5} }, want: "is not a bot commit that GitHub made"},
		"holds an inputs table of the App":                   {edit: func(h *bmHub) { h.commits[0].Author = &bmApp }, want: "an action bump, which needs a person"},
		"holds a branch guarded on creation only":            {edit: func(h *bmHub) { h.rules = h.rules[:2] }, want: "no pinned, active ruleset older than the PR"},
		"holds a branch guarded on update only":              {edit: func(h *bmHub) { h.rules = h.rules[2:] }, want: "no pinned, active ruleset older than the PR"},
		"merges past a looser second ruleset":                {edit: func(h *bmHub) { h.rules = append(h.rules, map[string]any{"type": "update", "ruleset_id": 4}) }, want: "merged", call: merge},
		"holds an unpinned ruleset":                          {edit: func(h *bmHub) { h.pinned["dependabot-writers"] = nil }, want: "no pinned, active ruleset"},
		"holds a ruleset pinned for refresh branches":        {edit: func(h *bmHub) { h.pinned["dependabot-writers"] = []int64{9} }, want: "no pinned, active ruleset"},
		"holds an update rule that allows fetch and merge":   {edit: func(h *bmHub) { h.rules[2]["parameters"] = map[string]bool{"update_allows_fetch_and_merge": true} }, want: "no pinned, active ruleset"},
		"merges an update rule that refuses fetch and merge": {edit: func(h *bmHub) { h.rules[2]["parameters"] = map[string]bool{"update_allows_fetch_and_merge": false} }, want: "merged", call: merge},
		"merges past a hidden bypass list":                   {edit: func(h *bmHub) { delete(h.rulesets[bmSet], "bypass_actors") }, want: "merged", call: merge},
		"holds checks that change at the end":                {edit: func(h *bmHub) { h.late = []botMergeRun{bmRun(9, "x", "queued", "", 999)} }, want: "the checks changed during the review"},
		"holds a PR whose base changed":                      {edit: func(h *bmHub) { h.events = []map[string]string{{"event": "labeled"}, {"event": "base_ref_changed"}} }, want: "or the base changed"},
		"holds a branch of two PRs":                          {edit: func(h *bmHub) { h.same = append(h.same, h.pr) }, want: "another PR used the branch"},
		"holds a branch of another PR":                       {edit: func(h *bmHub) { h.same[0].Number = 9 }, want: "another PR used the branch"},
		"holds a long event list":                            {edit: func(h *bmHub) { h.events = make([]map[string]string, 100) }, want: "or the base changed"},
		"holds a ruleset newer than the PR":                  {edit: func(h *bmHub) { h.rulesets[bmSet]["updated_at"] = "2034-01-01T00:00:00Z" }, want: "no pinned, active ruleset"},
		"holds a ruleset not enforced":                       {edit: func(h *bmHub) { h.rulesets[bmSet]["enforcement"] = "evaluate" }, want: "no pinned, active ruleset older than the PR"},
		"holds a ruleset a writer bypasses":                  {edit: func(h *bmHub) { h.rulesets[bmSet]["bypass_actors"] = []botMergeActor{{1, "Team"}} }, want: "no pinned, active ruleset older than the PR"},
		"merges past the bypass of Dependabot":               {edit: func(h *bmHub) { h.rulesets[bmSet]["bypass_actors"] = []botMergeActor{{29110, "Integration"}} }, want: "merged", call: merge},
		"holds the bypass of Dependabot on a refresh branch": {refresh: true, ref: "codex/upstream-refresh-provider-42", edit: func(h *bmHub) { h.rulesets[bmSet]["bypass_actors"] = []botMergeActor{{29110, "Integration"}} }, want: "no pinned, active ruleset older than the PR"},
		"merges a bump in a require block":                   {files: map[string]string{"go.mod": strings.Replace(bmGoMod, "b v1.0.0", "b v1.2.0", 1)}, want: "merged", call: merge},
		"holds a require moved to an exclude":                {files: map[string]string{"go.mod": strings.Replace(strings.Replace(bmGoMod, "require example.com/a v1.0.0\n", "", 1), "exclude (\n", "exclude (\n\texample.com/a v1.1.0\n", 1)}, want: `"+\texample.com/a v1.1.0" is out`},
		"holds a single-line require in a block":             {files: map[string]string{"go.mod": strings.Replace(bmGoMod, "\texample.com/b v1.0.0", "require example.com/b v1.1.0", 1)}, want: "is out of the Dependabot scope"},
		"holds a new image tag suffix":                       {files: map[string]string{"runtime/container/Dockerfile": strings.Replace(bmDocker, ":24-trixie-slim", ":25-alpine", 1)}, want: "not to a newer release"},
		"holds a Go prerelease":                              {files: map[string]string{"go.mod": strings.Replace(bmGoMod, "a v1.0.0", "a v1.1.0-beta", 1)}, want: "not to a newer release"},
		"merges an image digest bump":                        {files: map[string]string{"runtime/container/Dockerfile": strings.Replace(bmDocker, "1111", "2222", 1)}, want: "merged", call: merge},
		"holds an indirect mark alone":                       {files: map[string]string{"go.mod": strings.Replace(bmGoMod, "b v1.0.0 // indirect", "b v1.0.0", 1)}, want: "not to a newer release"},
		"holds a commit GitHub did not make":                 {edit: func(h *bmHub) { h.commits[0].Committer = &bmDependabot }, want: "is not a bot commit that GitHub made"},
		"holds an unsigned commit":                           {edit: func(h *bmHub) { h.commits[0].Commit.Verification.Verified = false }, want: "no valid signature"},
		"holds a signature of no known key":                  {edit: func(h *bmHub) { h.commits[0].Commit.Verification.Reason = "unknown_key" }, want: "no valid signature"},
		"holds a list that misses the head":                  {edit: func(h *bmHub) { h.commits[0].SHA = strings.Repeat("b", 40) }, want: "does not end at the head"},
		"holds an out-of-scope change":                       {files: map[string]string{"go.mod": bmBumped, "README.md": "x\n"}, want: "README.md is out"},
		"needs a job, not a check run": {edit: func(h *bmHub) {
			h.jobs[bmJobs], h.runs = nil, []botMergeRun{bmRun(9, vr, "completed", "success", 15368)}
		}, want: `waiting: check "Validate repository" runs`},
		"ignores an Actions check run":        {edit: func(h *bmHub) { h.runs = []botMergeRun{bmRun(9, vr, "completed", "failure", 15368)} }, want: "merged", call: merge},
		"ignores a run on another branch":     {edit: func(h *bmHub) { h.workflows[0]["head_branch"] = "x" }, want: `waiting: check "Validate repository" runs`},
		"ignores a run of another head":       {edit: func(h *bmHub) { h.workflows[0]["head_sha"] = strings.Repeat("e", 40) }, want: `waiting: check "Validate repository" runs`},
		"ignores a run of another repository": {edit: func(h *bmHub) { h.workflows[0]["head_repository"] = map[string]int{"id": 2} }, want: `waiting: check "Validate repository" runs`},
		"ignores a workflow not on main":      {edit: func(h *bmHub) { h.workflows[0]["path"] = ".github/workflows/x.yml" }, want: `waiting: check "Validate repository" runs`},
		"ignores a push run":                  {edit: func(h *bmHub) { h.workflows[0]["event"] = "push" }, want: `waiting: check "Validate repository" runs`},
		"ignores a run of another PR":         {edit: func(h *bmHub) { h.workflows[0]["pull_requests"].([]botMergePR)[0].Number = 8 }, want: `waiting: check "Validate repository" runs`},
		"ignores a run into another base":     {edit: func(h *bmHub) { h.workflows[0]["pull_requests"].([]botMergePR)[0].Base.Ref = "codex/x" }, want: `waiting: check "Validate repository" runs`},
		"ignores a run of two PRs":            {edit: func(h *bmHub) { h.workflows[0]["pull_requests"] = []botMergePR{h.pr, h.pr} }, want: `waiting: check "Validate repository" runs`},
		"waits on a cancelled latest run":     {edit: func(h *bmHub) { h.addRun(51, "pull_request", "cancelled", job(vr, "completed", "failure")) }, want: `waiting: check ".github/workflows/ci.yml (cancelled)" runs`},
		"holds a failed job of another run": {edit: func(h *bmHub) {
			h.addRun(51, "pull_request", "success", []botMergeRun{bmRun(0, vr, "completed", "failure", 0)})
		}, want: `held: check "Validate repository" did not pass`},
		"merges past an older failed run": {edit: func(h *bmHub) { h.addRun(49, "pull_request", "failure", job(vr, "completed", "failure")) }, want: "merged", call: merge},
		"holds a failed later attempt": {edit: func(h *bmHub) {
			h.addRun(52, "pull_request", "failure", job(vr, "completed", "failure"))
			h.workflows[1]["run_number"], h.workflows[1]["run_attempt"] = 50, 2
		}, want: `held: check "Validate repository" did not pass`},
		"merges past a cancelled run":               {edit: func(h *bmHub) { h.addRun(49, "pull_request", "cancelled", job(vr, "completed", "failure")) }, want: "merged", call: merge},
		"waits on a cancelled run of another event": {edit: func(h *bmHub) { h.addRun(49, "pull_request_target", "cancelled", nil) }, want: `waiting: check ".github/workflows/ci.yml (cancelled)" runs`},
		"holds another app's failure":               {edit: func(h *bmHub) { h.runs = append(h.runs, bmRun(9, vr, "completed", "failure", 999)) }, want: `held: check "Validate repository" did not pass`},
		"waits on a skipped required job":           {edit: func(h *bmHub) { h.jobs[bmJobs][0].Conclusion = "skipped" }, want: `waiting: check "Validate repository" runs`},
		"waits for an optional job":                 {edit: func(h *bmHub) { h.jobs[bmJobs] = append(h.jobs[bmJobs], bmRun(2, "S", "in_progress", "", 0)) }, want: `waiting: check "S" runs`},
		"holds on a failed optional job":            {edit: func(h *bmHub) { h.jobs[bmJobs] = append(h.jobs[bmJobs], bmRun(2, "S", "completed", "failure", 0)) }, want: `held: check "S" did not pass`},
		"holds a long check run list":               {edit: func(h *bmHub) { h.hidden["runs"] = 1 }, want: "held: a list of checks"},
		"holds a long status list":                  {edit: func(h *bmHub) { h.hidden["statuses"] = 1 }, want: "held: a list of checks"},
		"holds a long job list":                     {edit: func(h *bmHub) { h.hidden["jobs"] = 1 }, want: "held: a list of jobs"},
		"holds on a failed status":                  {edit: func(h *bmHub) { h.statuses = []map[string]string{{"context": "ext", "state": "error"}} }, want: `held: check "status ext" did not pass`},
		"waits on a pending status":                 {edit: func(h *bmHub) { h.statuses = []map[string]string{{"context": "ext", "state": "pending"}} }, want: `waiting: check "status ext" runs`},
		"holds on a request for changes":            {edit: func(h *bmHub) { h.node = bmNode(7, `{"state": "CHANGES_REQUESTED"}`, "") }, want: "requested changes"},
		"holds a request for changes at the end":    {edit: func(h *bmHub) { h.next = bmNode(7, `{"state": "CHANGES_REQUESTED"}`, "") }, want: "requested changes"},
		"merges after an approval":                  {edit: func(h *bmHub) { h.node = bmNode(7, `{"state": "APPROVED"}`, "") }, want: "merged", call: merge},
		"holds the reviews of another PR":           {edit: func(h *bmHub) { h.node = bmNode(8, "", "") }, want: "reviews of another PR"},
		"holds on an open thread":                   {edit: func(h *bmHub) { h.node = bmNode(7, "", `{"isResolved": true}, {"isResolved": false}`) }, want: "thread is not resolved"},
		"updates a branch behind main":              {behind: true, want: "updated the branch from main", call: update},
		"waits behind main while CI runs":           {behind: true, edit: func(h *bmHub) { h.jobs[bmJobs][0].Status = "queued" }, want: "waiting: behind main"},
		"holds a refused update":                    {behind: true, edit: func(h *bmHub) { h.refuse = true }, want: "held: GitHub refused the branch update: refused", call: update},
		"holds a truncated thread list":             {edit: func(h *bmHub) { h.node = strings.Replace(h.node, `0, "nodes": []}}`, `1, "nodes": []}}`, 1) }, want: "thread is not resolved"},
		"holds when the head moves":                 {edit: func(h *bmHub) { h.later = func(p *botMergePR) { p.Head.SHA = strings.Repeat("c", 40) } }, want: "changed during the review"},
		"holds a label added in the review":         {edit: func(h *bmHub) { h.later = func(p *botMergePR) { p.Labels = []botMergeLabel{{botMergeHoldLabel}} } }, want: "changed during the review"},
		"holds a refused merge":                     {edit: func(h *bmHub) { h.refuse = true }, want: "held: GitHub refused the merge: refused", call: merge},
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
				r.git("merge", "-q", "--no-commit", main)
				head = r.commit("", map[bool]map[string]string{true: {"go.sum": "x\n"}}[tc.evil])
				commits = append(commits, bmCommit(head, botMergeUser{"web-flow", botMergeWebFlowID}, commits[0].SHA, main))
			}
			r.git("checkout", "-q", "--detach", main)
			h := &bmHub{t: t, main: main, pr: bmPR(author, tc.ref, func(p *botMergePR) { p.Head.SHA = head }), commits: commits, hidden: map[string]int{}, jobs: map[string][]botMergeRun{bmJobs: job(vr, "completed", "success")}}
			h.addRun(50, "pull_request", "success", nil)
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
			if want := map[string]string{merge: `{"merge_method":"merge","sha":"` + head + `"}`, update: `{"expected_head_sha":"` + head + `"}`}[tc.call]; tc.call != "" && h.bodies[tc.call] != want {
				t.Fatalf("%s body = %q, want %q", tc.call, h.bodies[tc.call], want)
			}
		})
	}
}

func TestBotMergePinnedRulesets(t *testing.T) {
	for table, want := range map[string]string{"": "map[]", "\n[bot_merge_rulesets.x]\nids = [3, 4]\n": "map[x:[3 4]]",
		"\n[bot_merge_rulesets.x]\nids = [0, 3]\n": "error", "\n[bot_merge_rulesets.x]\nids = [\"3\"]\n": "error", "\n[bot_merge_rulesets.x]\nid = 3\n": "error"} {
		root := t.TempDir()
		for name, value := range map[string]string{"GITHUB_REPOSITORY": "o/r", "WORKCELL_BOT_MERGE_READ_TOKEN": "r", "WORKCELL_BOT_MERGE_WRITE_TOKEN": "w"} {
			t.Setenv(name, value)
		}
		if err := errors.Join(os.Mkdir(filepath.Join(root, "policy"), 0o755), os.WriteFile(filepath.Join(root, "policy", "github-hosted-controls.toml"), []byte("[required_status_checks]\ncontexts = [\"x\"]\n"+table), 0o644)); err != nil {
			t.Fatal(err)
		}
		b, err := NewBotMergeFromEnv(root, io.Discard)
		if got := map[bool]string{false: fmt.Sprint(b.Rulesets), true: "error"}[err != nil]; got != want {
			t.Errorf("pins of %q = %s (%v), want %s", table, got, err, want)
		}
	}
}
