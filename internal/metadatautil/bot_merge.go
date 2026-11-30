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
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omkhar/workcell/internal/rootio"
	"github.com/omkhar/workcell/internal/tomlsubset"
)

// Bot merge merges bot PRs that pass every check below, and commits the action
// inputs table of Dependabot action bumps. See docs/github-workflows.md.
const (
	botMergeActionsAppID = 15368     // GitHub Actions: only its check runs count.
	botMergeDependabotID = 49699333  // dependabot[bot]
	botMergeRefreshBotID = 336560412 // workcell-upstream-refresh[bot]
	botMergeHoldLabel    = "needs-human-review"
)

var (
	botMergeSHARE        = regexp.MustCompile(`^[0-9a-f]{40}$`)
	botMergeRefreshRE    = regexp.MustCompile(`^codex/upstream-refresh-(provider|toolchain)-[0-9]+$`)
	botMergeDependabotRE = regexp.MustCompile(`^dependabot/[a-z_]+(/[A-Za-z0-9_.-]+)+$`)
	botMergeWorkflowRE   = regexp.MustCompile(`^\.github/workflows/[^/]+\.ya?ml$`)
	botMergeUsesRE       = regexp.MustCompile(`^ *(?:- )?uses: ([A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+)@[0-9a-f]{40}(?: # \S+)?$`)
	botMergeResolvedRE   = regexp.MustCompile(`^ *"resolved": "https://registry\.npmjs\.org/[^"\s]+",?$`)
	botMergeImageRE      = regexp.MustCompile(`^ARG ([A-Z0-9_]+_IMAGE=[a-z0-9./_-]+):[A-Za-z0-9_.-]+@sha256:[0-9a-f]{64}$`)
	botMergePackageRE    = regexp.MustCompile(`^ +"((?:@[a-z0-9._-]+/)?[a-z0-9._-]+)": "[~^]?[0-9][0-9A-Za-z.+-]*",?$`)
	botMergeAnyLineRE    = regexp.MustCompile(`^.*$`)

	// botMergeDependabotRules gives each file a Dependabot PR may edit the shape
	// of its changed lines. A group pairs them: a bump removes each name it adds.
	botMergeDependabotRules = map[string]*regexp.Regexp{
		"go.mod":                       regexp.MustCompile(`^(?:require |\t)[A-Za-z0-9_.~/-]+ v[0-9A-Za-z.+-]+(?: // indirect)?$`),
		"go.sum":                       regexp.MustCompile(`^[A-Za-z0-9_.~/-]+ v[0-9A-Za-z.+-]+(?:/go\.mod)? h1:[A-Za-z0-9+/]+=*$`),
		"runtime/container/Dockerfile": botMergeImageRE,
		"tools/validator/Dockerfile":   botMergeImageRE,
		"runtime/container/providers/package.json":      botMergePackageRE,
		"tools/markdownlint/package.json":               botMergePackageRE,
		"runtime/container/providers/package-lock.json": botMergeAnyLineRE,
		"tools/markdownlint/package-lock.json":          botMergeAnyLineRE,
		workflowActionInputsPath:                        regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+@[0-9a-f]{40}\t[A-Za-z0-9_.,-]*$`),
	}
)

// BotMergeClient calls the GitHub REST and GraphQL API with one token.
type BotMergeClient struct {
	BaseURL, Token string
	HTTP           *http.Client
}

// botMergeStatusError is a GitHub answer outside 2xx, or a GraphQL error.
type botMergeStatusError struct {
	status  int
	message string
}

func (e botMergeStatusError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.status, e.message) }

func (c BotMergeClient) do(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in) // a map of strings always marshals
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	// A cut answer is not valid JSON, so the limit fails closed.
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	switch {
	case err != nil:
		return fmt.Errorf("%s %s: %w", method, path, err)
	case resp.StatusCode/100 != 2:
		var answer struct{ Message string }
		_ = json.Unmarshal(data, &answer)
		return fmt.Errorf("%s %s: %w", method, path, botMergeStatusError{resp.StatusCode, answer.Message})
	case out == nil:
		return nil
	}
	return json.Unmarshal(data, out)
}

func (c BotMergeClient) graphql(ctx context.Context, query string, variables map[string]any, data any) error {
	var answer struct {
		Data   json.RawMessage
		Errors []struct{ Message string }
	}
	if err := c.do(ctx, http.MethodPost, "/graphql", map[string]any{"query": query, "variables": variables}, &answer); err != nil {
		return err
	} else if len(answer.Errors) > 0 {
		return fmt.Errorf("graphql: %w", botMergeStatusError{422, answer.Errors[0].Message})
	}
	return json.Unmarshal(answer.Data, data)
}

// botMergeOutcome holds the PR until the next run when GitHub refuses a write.
func botMergeOutcome(err error, what, done string) (string, error) {
	var refusal botMergeStatusError
	if errors.As(err, &refusal) && refusal.status/100 == 4 {
		return "held: GitHub refused " + what + ": " + refusal.message, nil
	} else if err != nil {
		return "", err
	}
	return done, nil
}

// The API types rely on the case-insensitive match of encoding/json.
type (
	botMergeUser struct {
		Login string
		ID    int64
	}
	botMergeLabel struct{ Name string }
	botMergePR    struct {
		Number int
		NodeID string `json:"node_id"`
		State  string
		Draft  bool
		User   botMergeUser
		Labels []botMergeLabel
		Head   struct {
			Ref, SHA string
			Repo     *struct {
				ID       int64
				FullName string `json:"full_name"`
			}
		}
		Base struct {
			Ref  string
			Repo struct{ ID int64 }
		}
	}
	botMergeCommit struct {
		SHA     string
		Author  *botMergeUser
		Parents []struct{ SHA string }
		Commit  struct{ Verification struct{ Verified bool } }
	}
	botMergeRun struct {
		ID                       int64
		Name, Status, Conclusion string
		App                      *struct{ ID int64 }
	}
)

// BotMerge is one run over the bot PRs of Repo. Root is a checkout of main
// with every branch fetched.
type BotMerge struct {
	Repo, Root  string
	Required    []string
	Read, Write BotMergeClient
	Fetch       ActionMetadataFetcher
	Out         io.Writer
}

// NewBotMergeFromEnv reads the environment and the required checks of root. It
// unsets the tokens, so that no git child inherits them.
func NewBotMergeFromEnv(root string, out io.Writer) (BotMerge, error) {
	client := &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	b := BotMerge{Repo: os.Getenv("GITHUB_REPOSITORY"), Root: root, Fetch: FetchActionMetadata, Out: out,
		Read: BotMergeClient{"https://api.github.com", os.Getenv("WORKCELL_BOT_MERGE_READ_TOKEN"), client}, Write: BotMergeClient{"https://api.github.com", os.Getenv("WORKCELL_BOT_MERGE_WRITE_TOKEN"), client}}
	_ = os.Unsetenv("WORKCELL_BOT_MERGE_READ_TOKEN")
	_ = os.Unsetenv("WORKCELL_BOT_MERGE_WRITE_TOKEN")
	if !regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`).MatchString(b.Repo) || b.Read.Token == "" || b.Write.Token == "" {
		return b, errors.New("bot merge needs GITHUB_REPOSITORY, WORKCELL_BOT_MERGE_READ_TOKEN, and WORKCELL_BOT_MERGE_WRITE_TOKEN")
	}
	path := filepath.Join(root, "policy", "github-hosted-controls.toml")
	text, err := readText(path)
	if err != nil {
		return b, err
	}
	policy, err := tomlsubset.Parse(text, path)
	if err == nil {
		b.Required, err = requireStringSliceTable(policy, "required_status_checks", "contexts", path)
	}
	return b, err
}

// run runs git in Root with no inherited GIT_ variable, no system or global
// config, no hook, and attributes from the empty tree only.
func (b BotMerge) run(args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", b.Root, "-c", "core.hooksPath=/dev/null", "-c", "attr.tree=" + emptyTreeID, "-c", "core.quotePath=false"}, args...)...)
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") }),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_OPTIONAL_LOCKS=0", "GIT_LITERAL_PATHSPECS=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, bytes.TrimSpace(stderr.Bytes()))
	}
	return out, nil
}

func (b BotMerge) git(args ...string) (string, error) {
	out, err := b.run(args...)
	return string(bytes.TrimSpace(out)), err
}

// Merge merges, updates, patches, or holds each bot PR. It merges one PR at
// most, because a merge moves main. A hold is a result, not an error.
func (b BotMerge) Merge(ctx context.Context) error {
	var ref struct{ Object struct{ SHA string } }
	if err := b.Read.do(ctx, http.MethodGet, "/repos/"+b.Repo+"/git/ref/heads/main", nil, &ref); err != nil {
		return err
	}
	main := ref.Object.SHA
	if local, err := b.git("rev-parse", "--verify", "--end-of-options", "HEAD^{commit}"); err != nil || local != main {
		fmt.Fprintf(b.Out, "main is at %s, not at this checkout; the next run reviews the PRs\n", main)
		return err
	}
	// A bot PR past the first 100 waits for a later run.
	var prs []botMergePR
	err := b.Read.do(ctx, http.MethodGet, "/repos/"+b.Repo+"/pulls?state=open&base=main&per_page=100", nil, &prs)
	errs, merged := []error{err}, false
	for _, pr := range prs {
		if pr.User != (botMergeUser{"dependabot[bot]", botMergeDependabotID}) && pr.User != (botMergeUser{"workcell-upstream-refresh[bot]", botMergeRefreshBotID}) {
			continue
		}
		outcome := "waiting: this run merged a PR, so main moved"
		if !merged {
			var err error
			if outcome, err = b.review(ctx, pr, main); err != nil {
				errs = append(errs, fmt.Errorf("PR #%d: %w", pr.Number, err))
				outcome = "error: " + err.Error()
			}
			merged = outcome == "merged "+pr.Head.SHA
		}
		fmt.Fprintf(b.Out, "- #%d %q: %s\n", pr.Number, pr.Head.Ref, outcome)
	}
	return errors.Join(errs...)
}

// identify returns the kind of a bot PR and its allowed authors, or a hold.
func (b BotMerge) identify(pr botMergePR) (kind string, authors []int64, hold string) {
	switch {
	case pr.State != "open" || pr.Draft || pr.Base.Ref != "main":
		return "", nil, "not an open, ready PR to main"
	case pr.Head.Repo == nil || pr.Head.Repo.FullName != b.Repo || pr.Head.Repo.ID != pr.Base.Repo.ID:
		return "", nil, "the head branch is not in this repository"
	case !botMergeSHARE.MatchString(pr.Head.SHA):
		return "", nil, "the head is not a full commit name"
	case slices.Contains(pr.Labels, botMergeLabel{botMergeHoldLabel}):
		return "", nil, "labeled " + botMergeHoldLabel
	case pr.User.ID == botMergeDependabotID && botMergeDependabotRE.MatchString(pr.Head.Ref):
		// The App may add a commit of the action inputs table; commits checks it.
		return "dependabot", []int64{botMergeDependabotID, botMergeRefreshBotID}, ""
	case pr.User.ID == botMergeRefreshBotID && botMergeRefreshRE.MatchString(pr.Head.Ref):
		return botMergeRefreshRE.FindStringSubmatch(pr.Head.Ref)[1], []int64{botMergeRefreshBotID}, ""
	}
	return "", nil, "the branch name does not match the bot"
}

func (b BotMerge) review(ctx context.Context, pr botMergePR, main string) (string, error) {
	kind, authors, hold := b.identify(pr)
	if hold != "" {
		return "held: " + hold, nil
	}
	head, path := pr.Head.SHA, fmt.Sprintf("/repos/%s/pulls/%d", b.Repo, pr.Number)
	if _, err := b.git("cat-file", "-e", head+"^{commit}"); err != nil {
		return "waiting: this checkout does not hold the head yet", nil
	}
	base, err := b.git("merge-base", "--end-of-options", main, head)
	if err != nil {
		return "", err
	}
	if hold, err := b.commits(ctx, pr, kind, authors, main); hold != "" || err != nil {
		return "held: " + hold, err
	}
	if kind == "dependabot" && strings.HasPrefix(pr.Head.Ref, "dependabot/github_actions/") {
		if outcome, err := b.patchInputs(ctx, pr); outcome != "" || err != nil {
			return outcome, err
		}
	}
	if hold, err := b.scope(kind, base, head); hold != "" || err != nil {
		return "held: " + hold, err
	}
	if hold, err := b.reviews(ctx, pr); hold != "" || err != nil {
		return "held: " + hold, err
	}
	pending, failed, err := b.checks(ctx, head)
	if err != nil {
		return "", err
	}
	if behind, err := b.git("rev-list", "--count", "--end-of-options", head+".."+main); err != nil || behind != "0" {
		if err != nil || pending != "" {
			return "waiting: behind main, and " + pending + " runs", err
		}
		// Strict status checks need an up-to-date branch; a later run reviews it.
		return botMergeOutcome(b.Write.do(ctx, http.MethodPut, path+"/update-branch", map[string]string{"expected_head_sha": head}, nil), "the branch update", "updated the branch from main")
	}
	switch {
	case failed != "":
		return "held: " + failed + " did not pass", nil
	case pending != "":
		return "waiting: " + pending + " runs", nil
	}
	var now botMergePR
	if err := b.Read.do(ctx, http.MethodGet, path, nil, &now); err != nil {
		return "", err
	}
	if _, _, hold := b.identify(now); hold != "" || now.Head.SHA != head {
		return "held: the PR changed during the review", nil
	}
	// The sha binds the merge to the reviewed head.
	return botMergeOutcome(b.Write.do(ctx, http.MethodPut, path+"/merge", map[string]string{"sha": head, "merge_method": "merge"}, nil), "the merge", "merged "+head)
}

// commits needs a verified signature on each commit, an allowed author on one
// with one parent, and other parents on main for a merge commit.
func (b BotMerge) commits(ctx context.Context, pr botMergePR, kind string, authors []int64, main string) (string, error) {
	// A PR of more than 100 commits does not end at its head here, so it holds.
	var list []botMergeCommit
	err := b.Read.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d/commits?per_page=100", b.Repo, pr.Number), nil, &list)
	if err != nil || len(list) == 0 || list[len(list)-1].SHA != pr.Head.SHA {
		return "the commit list does not end at the head", err
	}
	for _, c := range list {
		switch {
		case !c.Commit.Verification.Verified || !botMergeSHARE.MatchString(c.SHA):
			return "commit " + c.SHA + " has no verified signature", nil
		case len(c.Parents) > 1:
			for _, parent := range c.Parents[1:] {
				if _, err := b.git("merge-base", "--is-ancestor", "--end-of-options", parent.SHA, main); err != nil {
					return "merge " + c.SHA + " brings in a commit that is not on main", nil
				}
			}
		case c.Author == nil || !slices.Contains(authors, c.Author.ID):
			return "commit " + c.SHA + " has another author", nil
		case kind == "dependabot" && c.Author.ID == botMergeRefreshBotID:
			if names, err := b.git("diff-tree", "--no-commit-id", "--name-only", "-r", "--no-renames", "--root", "--end-of-options", c.SHA); names != workflowActionInputsPath || err != nil {
				return "App commit " + c.SHA + " changes more than " + workflowActionInputsPath, err
			}
		}
	}
	return "", nil
}

// botMergeScratch runs use on a new private directory, and then removes it.
func botMergeScratch(use func(dir *os.File, path string) error) error {
	scratch, err := os.MkdirTemp("", "workcell-bot-merge-")
	if err != nil {
		return err
	}
	parent, cleaned, err := rootio.OpenParentDirectoryNoFollow(scratch)
	if err != nil {
		return err
	}
	defer parent.Close()
	defer rootio.RemoveAllAtNoFollow(parent, filepath.Base(cleaned)) //nolint:errcheck // private scratch directory
	dir, err := rootio.OpenDirectoryAtNoFollow(parent, filepath.Base(cleaned))
	if err != nil {
		return err
	}
	defer dir.Close()
	return use(dir, cleaned)
}

// scope checks the change from the merge base with the guard of the PR kind.
func (b BotMerge) scope(kind, base, head string) (string, error) {
	raw, err := b.run("diff-tree", "-r", "-z", "--no-renames", "--raw", "--end-of-options", base, head)
	if err != nil || kind == "dependabot" {
		return b.dependabotScope(string(raw), base, head, err)
	}
	err = botMergeScratch(func(dir *os.File, path string) error {
		if kind == "toolchain" {
			// The toolchain rules read only commits, so the private index stays empty.
			problems, err := checkToolchainScopeTree(toolchainScopeGit{b.Root, filepath.Join(path, "index")}, string(raw))
			if err == nil && len(problems) > 0 {
				err = errors.New(strings.Join(problems, "\n"))
			}
			return err
		}
		patch, err := b.run("diff", "--binary", "--full-index", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", "--end-of-options", base, head)
		if err == nil {
			err = rootio.WriteFileAtomicAtNoFollow(dir, "patch", patch, 0o600, ".patch-")
		}
		if err != nil {
			return err
		}
		return CheckUpstreamRefreshScope(filepath.Join(path, "patch"))
	})
	if err != nil {
		return "the " + kind + " scope guard did not pass: " + strings.ReplaceAll(err.Error(), "\n", "; "), nil
	}
	return "", nil
}

func (b BotMerge) dependabotScope(raw, base, head string, err error) (string, error) {
	fields := strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	if err != nil || len(raw) == 0 || len(fields)%2 != 0 {
		return "the change list is empty or cannot be read", err
	}
	workflows := false
	for i := 0; i < len(fields); i += 2 {
		meta, path := strings.Fields(strings.TrimPrefix(fields[i], ":")), fields[i+1]
		rule, ok := botMergeDependabotRules[path]
		if botMergeWorkflowRE.MatchString(path) {
			rule, ok, workflows = botMergeUsesRE, true, true
		}
		if !ok || len(meta) != 5 || meta[0] != "100644" || meta[1] != "100644" || meta[4] != "M" {
			return path + " is out of the Dependabot scope (an edit in place of a listed file)", nil
		}
		diff, err := b.run("diff", "-U0", "--no-color", "--no-ext-diff", "--no-textconv", "--text", "--no-renames", "--end-of-options", base, head, "--", path)
		if err != nil {
			return "", err
		}
		// Every + or - line after the first hunk header is content.
		hunks, keys := false, map[string]int{}
		for _, line := range strings.Split(string(diff), "\n") {
			hunks = hunks || strings.HasPrefix(line, "@@ ")
			if !hunks || line == "" || line[0] != '+' && line[0] != '-' {
				continue
			}
			match := rule.FindStringSubmatch(line[1:])
			if match == nil || strings.Contains(line, `"resolved":`) && !botMergeResolvedRE.MatchString(line[1:]) {
				return fmt.Sprintf("%s: the line %q is out of the Dependabot scope", path, line), nil
			}
			keys[strings.Join(match[1:], "\x00")] += map[byte]int{'+': 1, '-': -1}[line[0]]
		}
		for key, count := range keys {
			if count != 0 && rule.NumSubexp() > 0 {
				return fmt.Sprintf("%s: %q is added or removed, not bumped", path, key), nil
			}
		}
	}
	if workflows {
		return "it changes .github/workflows/, and the App has no Workflows permission, so a person merges it", nil
	}
	return "", nil
}

// reviews holds a request for changes or an open thread, since the App
// bypasses the whole pull request rule.
func (b BotMerge) reviews(ctx context.Context, pr botMergePR) (string, error) {
	var data struct {
		Node struct {
			Number                   int
			LatestOpinionatedReviews struct {
				TotalCount int
				Nodes      []struct{ State string }
			}
			ReviewThreads struct {
				TotalCount int
				Nodes      []struct{ IsResolved bool }
			}
		}
	}
	const query = `query($id: ID!) { node(id: $id) { ... on PullRequest { number latestOpinionatedReviews(first: 100) { totalCount nodes { state } } reviewThreads(first: 100) { totalCount nodes { isResolved } } } } }`
	if err := b.Read.graphql(ctx, query, map[string]any{"id": pr.NodeID}, &data); err != nil {
		return "", err
	}
	reviews, threads := data.Node.LatestOpinionatedReviews, data.Node.ReviewThreads
	switch {
	case data.Node.Number != pr.Number:
		return "GitHub returned the reviews of another PR", nil
	case reviews.TotalCount != len(reviews.Nodes) || slices.ContainsFunc(reviews.Nodes, func(r struct{ State string }) bool { return r.State == "CHANGES_REQUESTED" }):
		return "a reviewer requested changes", nil
	case threads.TotalCount != len(threads.Nodes) || slices.ContainsFunc(threads.Nodes, func(t struct{ IsResolved bool }) bool { return !t.IsResolved }):
		return "a review thread is not resolved", nil
	}
	return "", nil
}

// checks returns the first check that runs and the first that failed on sha.
func (b BotMerge) checks(ctx context.Context, sha string) (pending, failed string, err error) {
	var runs struct {
		TotalCount int           `json:"total_count"`
		CheckRuns  []botMergeRun `json:"check_runs"`
	}
	if err := b.Read.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/commits/%s/check-runs?filter=all&per_page=100", b.Repo, sha), nil, &runs); err != nil {
		return "", "", err
	} else if runs.TotalCount != len(runs.CheckRuns) {
		return "", "the check run list, which is longer than one page,", nil
	}
	var combined struct {
		Statuses []struct{ Context, State string }
	}
	if err := b.Read.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/commits/%s/status?per_page=100", b.Repo, sha), nil, &combined); err != nil {
		return "", "", err
	}
	// A commit status counts as a run of no app, so it is never a required check.
	for _, status := range combined.Statuses {
		run := botMergeRun{Name: "status " + status.Context, Status: "completed", Conclusion: status.State}
		if status.State == "pending" {
			run.Status = "queued"
		}
		runs.CheckRuns = append(runs.CheckRuns, run)
	}
	pending, failed = botMergeCheckState(runs.CheckRuns, b.Required)
	return pending, failed, nil
}

// botMergeCheckState reads the latest run of each name and app. A required
// check needs a successful run of GitHub Actions. Any failed run holds the PR.
func botMergeCheckState(runs []botMergeRun, required []string) (pending, failed string) {
	type key struct {
		name string
		app  int64
	}
	latest := map[key]botMergeRun{}
	for _, run := range runs {
		k := key{name: run.Name}
		if run.App != nil {
			k.app = run.App.ID
		}
		if old, ok := latest[k]; !ok || run.ID > old.ID {
			latest[k] = run
		}
	}
	note := func(slot *string, name string) {
		if *slot == "" {
			*slot = "check " + strconv.Quote(name)
		}
	}
	for _, k := range slices.SortedFunc(maps.Keys(latest), func(a, b key) int { return strings.Compare(a.name, b.name) }) {
		switch run := latest[k]; {
		case run.Status != "completed":
			note(&pending, run.Name)
		case slices.Contains([]string{"failure", "timed_out", "action_required", "startup_failure", "error"}, run.Conclusion):
			note(&failed, run.Name)
		}
	}
	for _, name := range required {
		switch run, ok := latest[key{name, botMergeActionsAppID}]; {
		case !ok || run.Status != "completed":
			note(&pending, name)
		case run.Conclusion != "success":
			note(&failed, name)
		}
	}
	return pending, failed
}

// patchInputs makes the action inputs table of an action bump with main's code,
// as dependabot-follow-up.yml does, and commits it on the head. It returns ""
// when the table is up to date.
func (b BotMerge) patchInputs(ctx context.Context, pr botMergePR) (string, error) {
	head, blob := pr.Head.SHA, []byte(nil)
	err := botMergeScratch(func(_ *os.File, scratch string) error {
		tree := filepath.Join(scratch, "tree")
		if _, err := b.run("worktree", "add", "--detach", "--", tree, head); err != nil {
			return err
		}
		defer b.run("worktree", "remove", "--force", "--", tree) //nolint:errcheck // the scratch removal follows
		var patch []byte
		_, err := RefreshActionInputs(ctx, tree, b.Fetch, false)
		if err == nil {
			err = VerifyActionInputs(ctx, b.Root, tree, b.Fetch)
		}
		if err == nil {
			// The patch covers the table alone, and the App commit check holds any other file.
			patch, err = FixturePatch(tree)
		}
		if err == nil && len(patch) > 0 {
			blob, err = rootio.ReadFileNoFollow(filepath.Join(tree, workflowActionInputsPath), "action inputs table", 16<<20)
		}
		return err
	})
	if err != nil || blob == nil {
		return "", err
	}
	input := map[string]any{
		"branch":          map[string]string{"repositoryNameWithOwner": b.Repo, "branchName": pr.Head.Ref},
		"message":         map[string]string{"headline": fmt.Sprintf(".f Add action input rows for the pins that Dependabot PR #%d bumps (refresh-action-inputs --verify passed against main)", pr.Number)},
		"expectedHeadOid": head,
		"fileChanges":     map[string]any{"additions": []map[string]string{{"path": workflowActionInputsPath, "contents": base64.StdEncoding.EncodeToString(blob)}}},
	}
	var data struct {
		CreateCommitOnBranch struct{ Commit struct{ Oid string } }
	}
	const mutation = `mutation($input: CreateCommitOnBranchInput!) { createCommitOnBranch(input: $input) { commit { oid } } }`
	err = b.Write.graphql(ctx, mutation, map[string]any{"input": input}, &data)
	return botMergeOutcome(err, "the action inputs commit", "committed the action inputs table as "+data.CreateCommitOnBranch.Commit.Oid)
}
