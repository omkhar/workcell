// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"bytes"
	"cmp"
	"context"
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

	"github.com/omkhar/workcell/internal/tomlsubset"
)

// Bot merge merges bot PRs that pass every check below. See
// docs/github-workflows.md.
const (
	botMergeActionsAppID  = 15368     // GitHub Actions: its checks are read as workflow jobs.
	botMergeJobApp        = -1        // a job of a workflow run from main, not a check run
	botMergeDependabotID  = 49699333  // dependabot[bot]
	botMergeRefreshBotID  = 336560412 // workcell-upstream-refresh[bot]
	botMergeWebFlowID     = 19864447  // web-flow, which commits what GitHub signs
	botMergeRefreshAppID  = 5150266   // upstream_refresh_app_id in policy/github-hosted-controls.toml
	botMergeDependabotApp = 29110     // the Dependabot app
	botMergeHoldLabel     = "needs-human-review"
)

var (
	botMergeSHARE        = regexp.MustCompile(`^[0-9a-f]{40}$`)
	botMergeRefreshRE    = regexp.MustCompile(`^codex/upstream-refresh-(provider|toolchain)-[0-9]+$`)
	botMergeDependabotRE = regexp.MustCompile(`^dependabot/[a-z_]+(/[A-Za-z0-9_.-]+)+$`)
	botMergeWorkflowRE   = regexp.MustCompile(`^\.github/workflows/[^/]+\.ya?ml$`)
	botMergeImageRE      = regexp.MustCompile(`^ARG ([A-Z0-9_]+_IMAGE=[a-z0-9./_-]+):([A-Za-z0-9_.-]+)@sha256:[0-9a-f]{64}$`)
	botMergeReleaseRE    = regexp.MustCompile(`^(?:v([0-9]+\.[0-9]+\.[0-9]+)|([0-9]+(?:\.[0-9]+)*)((?:-[a-z]+)*))$`)

	// botMergeDependabotRules shapes the changed lines of each file a Dependabot
	// PR may edit. Group 1 pairs them, and group 2 is a version that must go up.
	// Go checks go.sum when it downloads. npm trees are checked as data, by
	// npmScope, since a lockfile is no line format.
	botMergeDependabotRules = map[string]*regexp.Regexp{
		"go.mod":                       regexp.MustCompile(`^(?:require |\t)([A-Za-z0-9_.~/-]+) (v[0-9A-Za-z.+-]+)(?: // indirect)?$`),
		"go.sum":                       regexp.MustCompile(`^[A-Za-z0-9_.~/-]+ v[0-9A-Za-z.+-]+(?:/go\.mod)? h1:[A-Za-z0-9+/]+=*$`),
		"runtime/container/Dockerfile": botMergeImageRE,
		"tools/validator/Dockerfile":   botMergeImageRE,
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
		Number  int
		NodeID  string `json:"node_id"`
		State   string
		Draft   bool
		User    botMergeUser
		Labels  []botMergeLabel
		Created time.Time `json:"created_at"`
		Head    struct {
			Label, Ref, SHA string
			Repo            *struct {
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
		SHA               string
		Author, Committer *botMergeUser
		Parents           []struct{ SHA string }
		Commit            struct {
			Verification struct {
				Verified bool
				Reason   string
			}
		}
	}
	botMergeRun struct {
		ID                                    int64
		Number                                int64 `json:"run_number"`
		Attempt                               int64 `json:"run_attempt"`
		Name, Status, Conclusion, Path, Event string
		App                                   *struct{ ID int64 }
		Branch                                string              `json:"head_branch"`
		SHA                                   string              `json:"head_sha"`
		Repo                                  *struct{ ID int64 } `json:"head_repository"`
		PullRequests                          []botMergePR        `json:"pull_requests"`
	}
	botMergeList struct {
		TotalCount   int           `json:"total_count"`
		CheckRuns    []botMergeRun `json:"check_runs"`
		Statuses     []struct{ Context, State string }
		WorkflowRuns []botMergeRun `json:"workflow_runs"`
		Jobs         []botMergeRun
	}
	botMergeActor struct {
		ID   int64  `json:"actor_id"`
		Type string `json:"actor_type"`
	}
)

// BotMerge is one run over the bot PRs of Repo. Root is a checkout of main
// with every branch fetched.
type BotMerge struct {
	Repo, Root  string
	Required    []string
	Rulesets    map[string][]int64 // the pinned ruleset IDs, by bot_merge_rulesets entry
	Read, Write BotMergeClient
	Out         io.Writer
	// NPM and GoProxy are the registries that give the release time of a
	// bumped version, read with Registry. Now is the time of the run.
	NPM, GoProxy string
	Registry     *http.Client
	Now          func() time.Time
}

// NewBotMergeFromEnv reads the environment and the required checks of root. It
// unsets the tokens, so that no git child inherits them.
func NewBotMergeFromEnv(root string, out io.Writer) (BotMerge, error) {
	client := &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	b := BotMerge{Repo: os.Getenv("GITHUB_REPOSITORY"), Root: root, Out: out, NPM: "https://registry.npmjs.org", GoProxy: "https://proxy.golang.org", Registry: client, Now: time.Now,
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
	b.Rulesets = botMergePins(policy)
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

// Merge merges, updates, or holds each bot PR. It merges one PR at
// most, because a merge moves main. A hold is a result, not an error.
func (b BotMerge) Merge(ctx context.Context) error {
	var ref struct{ Object struct{ SHA string } }
	if err := b.Read.do(ctx, http.MethodGet, "/repos/"+b.Repo+"/git/ref/heads/main", nil, &ref); err != nil {
		return err
	} else if local, err := b.git("rev-parse", "--verify", "--end-of-options", "HEAD^{commit}"); err != nil || local != ref.Object.SHA {
		fmt.Fprintf(b.Out, "main is at %s, not at this checkout; the next run reviews the PRs\n", ref.Object.SHA)
		return err
	}
	main := ref.Object.SHA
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
// ownLabel says that only the App labeled the PR needs-human-review.
func (b BotMerge) identify(pr botMergePR, ownLabel bool) (kind string, authors []int64, hold string) {
	switch {
	case pr.State != "open" || pr.Draft || pr.Base.Ref != "main":
		return "", nil, "not an open, ready PR to main"
	case pr.Head.Repo == nil || pr.Head.Repo.FullName != b.Repo || pr.Head.Repo.ID != pr.Base.Repo.ID:
		return "", nil, "the head branch is not in this repository"
	case !botMergeSHARE.MatchString(pr.Head.SHA):
		return "", nil, "the head is not a full commit name"
	case slices.Contains(pr.Labels, botMergeLabel{botMergeHoldLabel}) && (!ownLabel || pr.User.ID != botMergeRefreshBotID):
		return "", nil, "labeled " + botMergeHoldLabel
	case pr.User.ID == botMergeDependabotID && botMergeDependabotRE.MatchString(pr.Head.Ref):
		return "dependabot", []int64{botMergeDependabotID}, ""
	case pr.User.ID == botMergeRefreshBotID && botMergeRefreshRE.MatchString(pr.Head.Ref):
		return botMergeRefreshRE.FindStringSubmatch(pr.Head.Ref)[1], []int64{botMergeRefreshBotID}, ""
	}
	return "", nil, "the branch name does not match the bot"
}

// ownLabel reports whether every needs-human-review label event of a refresh
// PR came from the App. publish adds that label when the scope guard of its run
// failed, and this run checks the scope again with the guard of main. A person
// who adds the label holds the PR. A long event list is not read as the App's.
func (b BotMerge) ownLabel(ctx context.Context, pr botMergePR) (bool, error) {
	if !slices.Contains(pr.Labels, botMergeLabel{botMergeHoldLabel}) || pr.User.ID != botMergeRefreshBotID {
		return false, nil
	}
	var events []struct {
		Event string
		Actor *botMergeUser
		Label *botMergeLabel
	}
	if err := b.Read.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/issues/%d/events?per_page=100", b.Repo, pr.Number), nil, &events); err != nil || len(events) == 100 {
		return false, err
	}
	labeled := false
	for _, e := range events {
		if e.Event == "labeled" && (e.Label == nil || e.Label.Name == botMergeHoldLabel) {
			if e.Actor == nil || *e.Actor != (botMergeUser{"workcell-upstream-refresh[bot]", botMergeRefreshBotID}) {
				return false, nil
			}
			labeled = true
		}
	}
	return labeled, nil
}

func (b BotMerge) review(ctx context.Context, pr botMergePR, main string) (string, error) {
	own, err := b.ownLabel(ctx, pr)
	if err != nil {
		return "", err
	}
	kind, authors, hold := b.identify(pr, own)
	head, path, base := pr.Head.SHA, fmt.Sprintf("/repos/%s/pulls/%d", b.Repo, pr.Number), ""
	if hold != "" {
		return "held: " + hold, nil
	} else if hold, err := b.protected(ctx, pr, kind, main); hold != "" || err != nil {
		return "held: " + hold, err
	} else if _, err := b.git("cat-file", "-e", head+"^{commit}"); err != nil {
		return "waiting: this checkout does not hold the head yet", nil
	} else if base, err = b.git("merge-base", "--end-of-options", main, head); err != nil {
		return "", err
	} else if hold, err := b.commits(ctx, pr, authors, main); hold != "" || err != nil {
		return "held: " + hold, err
	} else if hold, releases, err := b.scope(kind, base, head); hold != "" || err != nil {
		return "held: " + hold, err
	} else if wait := b.coolOff(ctx, releases); wait != "" {
		return "waiting: " + wait, nil
	} else if hold, err := b.reviews(ctx, pr); hold != "" || err != nil {
		return "held: " + hold, err
	}
	pending, failed, err := b.checks(ctx, pr)
	if err != nil {
		return "", err
	}
	// A run reads the workflows of the base it ran for, but GitHub lists only
	// the open PRs of a run, as they are now. So the branch must have had one
	// PR, whose base never changed. These reads follow the runs.
	var events []struct{ Event string }
	var prs []botMergePR
	for p, out := range map[string]any{fmt.Sprintf("/issues/%d/events?per_page=100", pr.Number): &events, "/pulls?state=all&per_page=100&head=" + pr.Head.Label: &prs} {
		if err := b.Read.do(ctx, http.MethodGet, "/repos/"+b.Repo+p, nil, out); err != nil {
			return "", err
		}
	}
	if len(events) == 100 || len(prs) != 1 || prs[0].Number != pr.Number || slices.ContainsFunc(events, func(e struct{ Event string }) bool { return e.Event == "base_ref_changed" }) {
		return "held: another PR used the branch, or the base changed", nil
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
	} else if own, err = b.ownLabel(ctx, now); err != nil {
		return "", err
	} else if _, _, hold := b.identify(now, own); hold != "" || now.Head.SHA != head {
		return "held: the PR changed during the review", nil
	} else if hold, err := b.reviews(ctx, now); hold != "" || err != nil {
		return "held: " + hold, err
	} else if pending, failed, err := b.checks(ctx, now); pending+failed != "" || err != nil {
		return "held: the checks changed during the review", err
	}
	// The sha binds the merge to the reviewed head.
	return botMergeOutcome(b.Write.do(ctx, http.MethodPut, path+"/merge", map[string]string{"sha": head, "merge_method": "merge"}, nil), "the merge", "merged "+head)
}

// protected holds a head branch that a writer can push to, since GitHub signs
// a commit a writer makes through the API as web-flow too. A pinned, active
// ruleset must limit creation and update there to admins and the bot apps,
// and the hosted-controls audit must have passed on main since it changed.
func (b BotMerge) protected(ctx context.Context, pr botMergePR, kind, main string) (string, error) {
	var rules []struct {
		Type       string
		RulesetID  int64 `json:"ruleset_id"`
		Parameters struct {
			Merge *bool `json:"update_allows_fetch_and_merge"`
		}
	}
	if err := b.Read.do(ctx, http.MethodGet, "/repos/"+b.Repo+"/rules/branches/"+pr.Head.Ref+"?per_page=100", nil, &rules); err != nil {
		return "", err
	}
	allowed, pinned := []botMergeActor{{5, "RepositoryRole"}, {botMergeRefreshAppID, "Integration"}}, b.Rulesets["upstream-refresh-writers"]
	if kind == "dependabot" {
		allowed, pinned = append(allowed, botMergeActor{botMergeDependabotApp, "Integration"}), b.Rulesets["dependabot-writers"]
	}
	type ruleset struct {
		Enforcement  string
		UpdatedAt    time.Time        `json:"updated_at"`
		BypassActors *[]botMergeActor `json:"bypass_actors"`
	}
	type typed struct {
		kind string
		set  ruleset
	}
	var sets []typed
	var changed []time.Time
	for _, rule := range rules {
		if rule.Type != "creation" && rule.Type != "update" || !slices.Contains(pinned, rule.RulesetID) || rule.Parameters.Merge != nil && *rule.Parameters.Merge {
			continue
		}
		// GitHub shows bypass actors only to a writer of the ruleset. Without
		// them, the audit of the pinned ruleset checks them.
		var set ruleset
		if err := b.Read.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/rulesets/%d", b.Repo, rule.RulesetID), nil, &set); err != nil {
			return "", err
		}
		changed = append(changed, set.UpdatedAt)
		sets = append(sets, typed{rule.Type, set})
	}
	guarded := func(since time.Time) bool {
		ok := map[string]bool{}
		for _, t := range sets {
			set := t.set
			ok[t.kind] = ok[t.kind] || set.Enforcement == "active" && set.UpdatedAt.Before(since) && (set.BypassActors == nil || !slices.ContainsFunc(*set.BypassActors, func(a botMergeActor) bool { return !slices.Contains(allowed, a) }))
		}
		return ok["creation"] && ok["update"]
	}
	if !guarded(pr.Created) {
		// A force push of the bot itself replaces the branch, as
		// @dependabot recreate does. If the ruleset guarded the branch
		// before that push, it guarded every later push too.
		var events []struct {
			Event   string
			Actor   *botMergeUser
			Created time.Time `json:"created_at"`
		}
		if err := b.Read.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/issues/%d/events?per_page=100", b.Repo, pr.Number), nil, &events); err != nil {
			return "", err
		}
		var pushed time.Time
		for _, e := range events {
			if e.Event == "head_ref_force_pushed" && e.Actor != nil && *e.Actor == pr.User && e.Created.After(pushed) {
				pushed = e.Created
			}
		}
		// GitHub records the event a little after the push, so the
		// ruleset must be older by a margin.
		if len(events) == 100 || !guarded(pushed.Add(-10*time.Minute)) {
			return "no pinned, active ruleset older than the PR, or than its last force push by the bot, limits pushes to the head branch to admins and the bot apps", nil
		}
	}
	var audits hostedAuditRuns
	path := "/repos/" + b.Repo + "/actions/workflows/" + filepath.Base(hostedAuditWorkflow) + "/runs?branch=main&status=completed&per_page=100&head_sha=" + main
	// The API lists the newest run first; a longer list holds.
	if err := b.Read.do(ctx, http.MethodGet, path, nil, &audits); err != nil || audits.Total > len(audits.Runs) {
		return "the hosted-controls audit runs of main are more than one page", err
	}
	return hostedAuditHold(audits.Runs, main, slices.MaxFunc(changed, time.Time.Compare)), nil
}

// commits needs a valid signature on each commit. A commit with one parent
// must come from an allowed author through GitHub, which signs it as web-flow;
// a writer's own key cannot. A merge must bring in main, as git merges it.
func (b BotMerge) commits(ctx context.Context, pr botMergePR, authors []int64, main string) (string, error) {
	// A PR of more than 100 commits does not end at its head here, so it holds.
	var list []botMergeCommit
	err := b.Read.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d/commits?per_page=100", b.Repo, pr.Number), nil, &list)
	if err != nil || len(list) == 0 || list[len(list)-1].SHA != pr.Head.SHA {
		return "the commit list does not end at the head", err
	}
	for _, c := range list {
		switch {
		case !c.Commit.Verification.Verified || c.Commit.Verification.Reason != "valid" || !botMergeSHARE.MatchString(c.SHA):
			return "commit " + c.SHA + " has no valid signature", nil
		case len(c.Parents) == 2:
			merged, err := b.git("merge-tree", "--write-tree", "--end-of-options", c.Parents[0].SHA, c.Parents[1].SHA)
			tree, _ := b.git("rev-parse", "--verify", "--end-of-options", c.SHA+"^{tree}")
			if _, onMain := b.git("merge-base", "--is-ancestor", "--end-of-options", c.Parents[1].SHA, main); err != nil || onMain != nil || merged != tree {
				return "merge " + c.SHA + " is not a clean merge of main", nil
			}
		case authors[0] == botMergeDependabotID && c.Author != nil && c.Author.ID == botMergeRefreshBotID:
			return "commit " + c.SHA + " is the inputs table of the App: an action bump, which needs a person", nil
		case len(c.Parents) != 1 || c.Author == nil || !slices.Contains(authors, c.Author.ID) || c.Committer == nil || c.Committer.ID != botMergeWebFlowID:
			return "commit " + c.SHA + " is not a bot commit that GitHub made", nil
		}
	}
	return "", nil
}

// scope checks the change from the merge base with the guard of the PR kind.
// For a Dependabot PR, it also returns each release that the change moves to.
func (b BotMerge) scope(kind, base, head string) (string, []botMergeRelease, error) {
	raw, err := b.run("diff-tree", "-r", "-z", "--no-renames", "--raw", "--end-of-options", base, head)
	if err != nil || kind == "dependabot" {
		var releases []botMergeRelease
		hold, err := b.dependabotScope(string(raw), base, head, err, &releases)
		return hold, releases, err
	}
	var problems []string
	if kind == "toolchain" {
		// The toolchain rules read only objects, never the index.
		problems, err = checkToolchainScopeTree(toolchainScopeGit{b.Root, os.DevNull}, string(raw))
	} else {
		var patch []byte
		var treeCheck bool
		if patch, err = b.run("diff", "--binary", "--full-index", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", "--end-of-options", base, head); err == nil {
			treeCheck, err = checkUpstreamRefreshScopePatch(patch)
		}
		if err == nil && treeCheck {
			// The flag reconcile and the uncertified npm pins, read as data.
			err = withScratchIndex("provider", func(index string) (err error) {
				problems, err = checkProviderRefreshTree(toolchainScopeGit{b.Root, index}, base, head)
				return err
			})
		}
	}
	if err != nil {
		problems = append(problems, err.Error())
	}
	if len(problems) > 0 {
		return "the " + kind + " scope guard did not pass: " + strings.ReplaceAll(strings.Join(problems, "\n"), "\n", "; "), nil, nil
	}
	return "", nil, nil
}

func (b BotMerge) dependabotScope(raw, base, head string, err error, releases *[]botMergeRelease) (string, error) {
	fields := strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	if err != nil || len(raw) == 0 || len(fields)%2 != 0 {
		return "the change list is empty or cannot be read", err
	}
	npmDirs := map[string]bool{}
	for i := 0; i < len(fields); i += 2 {
		meta, path := strings.Fields(strings.TrimPrefix(fields[i], ":")), fields[i+1]
		rule, ok := botMergeDependabotRules[path]
		if dir, npm := botMergeNPMFile(path); npm && len(meta) == 5 && meta[0] == "100644" && meta[1] == "100644" && meta[4] == "M" {
			npmDirs[dir] = true
			continue
		} else if botMergeWorkflowRE.MatchString(path) {
			return "it changes .github/workflows/, and the App has no Workflows permission, so a person merges it", nil
		} else if !ok || len(meta) != 5 || meta[0] != "100644" || meta[1] != "100644" || meta[4] != "M" {
			return path + " is out of the Dependabot scope (an edit in place of a listed file)", nil
		}
		diff, err := b.run("diff", "-U1000000", "--no-color", "--no-ext-diff", "--no-textconv", "--text", "--no-renames", "--end-of-options", base, head, "--", path)
		if err != nil {
			return "", err
		}
		// Every line after the first hunk header is content. Only an unchanged
		// line opens or closes a go.mod block, since a changed one never matches.
		hunks, block, keys, versions := false, "", map[string]int{}, map[string][2]string{}
		for _, line := range strings.Split(string(diff), "\n") {
			hunks = hunks || strings.HasPrefix(line, "@@ ")
			if !hunks || line == "" || !strings.ContainsAny(line[:1], "+- ") {
				continue
			} else if line[0] == ' ' {
				if line == " )" || strings.HasSuffix(line, " (") {
					block = strings.TrimSuffix(strings.TrimSuffix(line[1:], ")"), " (")
				}
				continue
			}
			match, side := rule.FindStringSubmatch(line[1:]), strings.Index("-+", line[:1])
			prefix := map[string]string{"": "require ", "require": "\t"}[block]
			if match == nil || path == "go.mod" && (prefix == "" || !strings.HasPrefix(line[1:], prefix)) {
				return fmt.Sprintf("%s: the line %q is out of the Dependabot scope", path, line), nil
			} else if len(match) > 2 {
				v := versions[match[1]]
				v[side], keys[match[1]] = match[2], keys[match[1]]+2*side-1
				versions[match[1]] = v
			}
		}
		for key, count := range keys {
			if v := versions[key]; count != 0 {
				return fmt.Sprintf("%s: %q is added or removed, not bumped", path, key), nil
			} else if rule.NumSubexp() > 1 && !botMergeUpgrade(v[0], v[1]) {
				return fmt.Sprintf("%s: %q goes from %s to %s, not to a newer release", path, key, v[0], v[1]), nil
			} else if path == "go.mod" {
				// Dependabot has no security updates for images, so an
				// image bump comes only on its schedule. Bot merge does
				// not read the age of an image.
				*releases = append(*releases, botMergeRelease{"go", key, v[1]})
			}
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(npmDirs)) {
		if hold, err := b.npmScope(dir, base, head, releases); hold != "" || err != nil {
			return hold, err
		}
	}
	return "", nil
}

// botMergeUpgrade reports whether to is a newer Go release or image tag with
// the same suffix than from; an image tag may stay when only its digest moves.
func botMergeUpgrade(from, to string) bool {
	f, t := botMergeReleaseRE.FindStringSubmatch(from), botMergeReleaseRE.FindStringSubmatch(to)
	if f == nil || t == nil || f[3] != t[3] {
		return false
	}
	order, ok := compareToolchainVersions(t[1]+t[2], f[1]+f[2])
	return ok && (order > 0 || order == 0 && f[1] == "")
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

// checks returns the first check that runs and the first that failed on the
// head of pr. Any workflow can post an Actions check run, so only jobs of the
// latest run of a workflow of main for this PR into main count.
func (b BotMerge) checks(ctx context.Context, pr botMergePR) (pending, failed string, err error) {
	var runs, combined, workflows botMergeList
	sha := pr.Head.SHA
	for path, out := range map[string]any{"/commits/" + sha + "/check-runs?filter=all&per_page=100": &runs, "/commits/" + sha + "/status?per_page=100": &combined, "/actions/runs?per_page=100&head_sha=" + sha: &workflows} {
		if err := b.Read.do(ctx, http.MethodGet, "/repos/"+b.Repo+path, nil, out); err != nil {
			return "", "", err
		}
	}
	if runs.TotalCount != len(runs.CheckRuns) || combined.TotalCount != len(combined.Statuses) || workflows.TotalCount != len(workflows.WorkflowRuns) {
		return "", "a list of checks, which is longer than one page,", nil
	}
	all := slices.DeleteFunc(runs.CheckRuns, func(run botMergeRun) bool { return run.App != nil && run.App.ID == botMergeActionsAppID })
	// A commit status counts as a run of no app, so it is never a required check.
	for _, status := range combined.Statuses {
		state := map[bool]string{true: "queued", false: "completed"}[status.State == "pending"]
		all = append(all, botMergeRun{Name: "status " + status.Context, Status: state, Conclusion: status.State})
	}
	slices.SortFunc(workflows.WorkflowRuns, func(x, y botMergeRun) int {
		return cmp.Or(cmp.Compare(y.Number, x.Number), cmp.Compare(y.Attempt, x.Attempt))
	})
	seen := map[string]bool{}
	for _, run := range workflows.WorkflowRuns {
		_, onMain := b.git("cat-file", "-e", "--end-of-options", "HEAD:"+run.Path)
		if run.SHA != sha || run.Branch != pr.Head.Ref || run.Repo == nil || run.Repo.ID != pr.Base.Repo.ID || len(run.PullRequests) != 1 ||
			run.PullRequests[0].Number != pr.Number || run.PullRequests[0].Base != pr.Base ||
			!slices.Contains([]string{"pull_request", "pull_request_target"}, run.Event) || !botMergeWorkflowRE.MatchString(run.Path) || onMain != nil {
			continue
		}
		if seen[run.Path+" "+run.Event] {
			continue
		} else if seen[run.Path+" "+run.Event] = true; run.Conclusion == "cancelled" {
			all = append(all, botMergeRun{Name: run.Path + " (cancelled)", Status: run.Conclusion})
			continue
		}
		// The jobs of the latest attempt: a rerun replaces a failed attempt.
		var jobs botMergeList
		if err := b.Read.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/actions/runs/%d/jobs?per_page=100", b.Repo, run.ID), nil, &jobs); err != nil {
			return "", "", err
		} else if jobs.TotalCount != len(jobs.Jobs) {
			return "", "a list of jobs, which is longer than one page,", nil
		}
		for _, job := range jobs.Jobs {
			job.App = &struct{ ID int64 }{botMergeJobApp}
			all = append(all, job)
		}
	}
	pending, failed = botMergeCheckState(all, b.Required)
	return pending, failed, nil
}

// botMergeCheckState reads each workflow job and the latest run of each other
// name and app. A required check needs a successful job; a failure holds.
func botMergeCheckState(runs []botMergeRun, required []string) (pending, failed string) {
	type key struct {
		name    string
		app, id int64
	}
	latest, passed := map[key]botMergeRun{}, map[string]bool{}
	for _, run := range runs {
		k := key{name: run.Name}
		if run.App != nil {
			k.app = run.App.ID
		}
		if k.app == botMergeJobApp {
			k.id, passed[run.Name] = run.ID, passed[run.Name] || run.Status == "completed" && run.Conclusion == "success"
		}
		if old, ok := latest[k]; !ok || run.ID > old.ID {
			latest[k] = run
		}
	}
	note := func(slot *string, name string) { *slot = cmp.Or(*slot, "check "+strconv.Quote(name)) }
	for _, k := range slices.SortedFunc(maps.Keys(latest), func(a, b key) int { return strings.Compare(a.name, b.name) }) {
		switch run := latest[k]; {
		case run.Status != "completed":
			note(&pending, run.Name)
		case slices.Contains([]string{"failure", "timed_out", "action_required", "startup_failure", "error"}, run.Conclusion):
			note(&failed, run.Name)
		}
	}
	for _, name := range required {
		if !passed[name] {
			note(&pending, name)
		}
	}
	return pending, failed
}
