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
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/omkhar/workcell/internal/rootio"
)

// Dependabot inputs commits the action inputs table to each Dependabot action
// bump. See docs/github-workflows.md.
const (
	dependabotInputsBotID     = 49699333 // dependabot[bot]
	dependabotInputsWebFlowID = 19864447 // web-flow, which commits what GitHub signs
)

var (
	dependabotInputsSHARE      = regexp.MustCompile(`^[0-9a-f]{40}$`)
	dependabotInputsBranchRE   = regexp.MustCompile(`^dependabot/github_actions/[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)*$`)
	dependabotInputsWorkflowRE = regexp.MustCompile(`^\.github/workflows/[^/]+\.ya?ml$`)
	// A changed line pins one action to a full commit; group 1 is the action.
	dependabotInputsUsesRE = regexp.MustCompile(`^ *(?:- )?uses: ([A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+)@[0-9a-f]{40}(?: # \S+)?$`)
)

// DependabotInputsClient calls the GitHub REST and GraphQL API with one token.
type DependabotInputsClient struct {
	BaseURL, Token string
	HTTP           *http.Client
}

func (c DependabotInputsClient) do(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in) // maps of strings always marshal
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
	if err == nil && resp.StatusCode/100 != 2 {
		err = fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	return json.Unmarshal(data, out)
}

// DependabotInputs is one run over the Dependabot PRs of Repo. Root is a
// checkout of main with every branch fetched.
type DependabotInputs struct {
	Repo, Root  string
	Read, Write DependabotInputsClient
	Fetch       ActionMetadataFetcher
	Out         io.Writer
}

// NewDependabotInputsFromEnv reads the environment. It unsets the tokens, so
// that no git child inherits them.
func NewDependabotInputsFromEnv(root string, out io.Writer) (DependabotInputs, error) {
	client := &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	d := DependabotInputs{Repo: os.Getenv("GITHUB_REPOSITORY"), Root: root, Fetch: FetchActionMetadata, Out: out,
		Read:  DependabotInputsClient{"https://api.github.com", os.Getenv("WORKCELL_DEPENDABOT_INPUTS_READ_TOKEN"), client},
		Write: DependabotInputsClient{"https://api.github.com", os.Getenv("WORKCELL_DEPENDABOT_INPUTS_WRITE_TOKEN"), client}}
	_ = os.Unsetenv("WORKCELL_DEPENDABOT_INPUTS_READ_TOKEN")
	_ = os.Unsetenv("WORKCELL_DEPENDABOT_INPUTS_WRITE_TOKEN")
	if !regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`).MatchString(d.Repo) || d.Read.Token == "" || d.Write.Token == "" {
		return d, errors.New("dependabot inputs needs GITHUB_REPOSITORY, WORKCELL_DEPENDABOT_INPUTS_READ_TOKEN, and WORKCELL_DEPENDABOT_INPUTS_WRITE_TOKEN")
	}
	return d, nil
}

// git runs git in Root with no inherited GIT_ variable, no system or global
// config, no hook, and attributes from the empty tree only.
func (d DependabotInputs) git(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", d.Root, "-c", "core.hooksPath=/dev/null", "-c", "attr.tree=" + emptyTreeID, "-c", "core.quotePath=false"}, args...)...)
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") }),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_OPTIONAL_LOCKS=0", "GIT_LITERAL_PATHSPECS=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, bytes.TrimSpace(stderr.Bytes()))
	}
	return string(bytes.TrimSpace(out)), nil
}

type dependabotInputsPR struct {
	Number int
	State  string
	Draft  bool
	User   struct {
		Login string
		ID    int64
	}
	Head struct {
		Ref, SHA string
		Repo     *struct {
			FullName string `json:"full_name"`
		}
	}
	Base struct{ Ref string }
}

// Run commits the table to each Dependabot action bump that needs it. A PR it
// leaves is a result, not an error.
func (d DependabotInputs) Run(ctx context.Context) error {
	// The scope reads the change from the merge base with this checkout.
	var ref struct{ Object struct{ SHA string } }
	if err := d.Read.do(ctx, http.MethodGet, "/repos/"+d.Repo+"/git/ref/heads/main", nil, &ref); err != nil {
		return err
	}
	if local, err := d.git("rev-parse", "--verify", "--end-of-options", "HEAD^{commit}"); err != nil || local != ref.Object.SHA {
		fmt.Fprintf(d.Out, "main is at %s, not at this checkout; the next run reads the PRs\n", ref.Object.SHA)
		return err
	}
	var prs []dependabotInputsPR
	if err := d.Read.do(ctx, http.MethodGet, "/repos/"+d.Repo+"/pulls?state=open&base=main&per_page=100", nil, &prs); err != nil {
		return err
	}
	if len(prs) == 100 {
		fmt.Fprintln(d.Out, "- more than one page of open PRs: a bump past it waits for a later run")
	}
	var errs []error
	for _, pr := range prs {
		if pr.User.Login != "dependabot[bot]" || pr.User.ID != dependabotInputsBotID || !dependabotInputsBranchRE.MatchString(pr.Head.Ref) {
			continue
		}
		outcome, err := d.review(ctx, pr)
		if err != nil {
			errs = append(errs, fmt.Errorf("PR #%d: %w", pr.Number, err))
			outcome = "error: " + err.Error()
		}
		fmt.Fprintf(d.Out, "- #%d %q: %s\n", pr.Number, pr.Head.Ref, outcome)
	}
	return errors.Join(errs...)
}

func (d DependabotInputs) review(ctx context.Context, pr dependabotInputsPR) (string, error) {
	head := pr.Head.SHA
	if pr.State != "open" || pr.Draft || pr.Base.Ref != "main" || pr.Head.Repo == nil || pr.Head.Repo.FullName != d.Repo || !dependabotInputsSHARE.MatchString(head) {
		return "left: not an open, ready PR to main from this repository", nil
	}
	if _, err := d.git("cat-file", "-e", head+"^{commit}"); err != nil {
		return "waiting: this checkout does not hold the head yet", nil
	}
	if left, err := d.commits(ctx, pr); left != "" || err != nil {
		return "left: " + left, err
	}
	if left, err := d.scope(head); left != "" || err != nil {
		return "left: " + left, err
	}
	table, err := d.table(ctx, head)
	if err != nil || table == nil {
		return "the table is up to date", err
	}
	input := map[string]any{
		"branch":          map[string]string{"repositoryNameWithOwner": d.Repo, "branchName": pr.Head.Ref},
		"message":         map[string]string{"headline": fmt.Sprintf(".f Add action input rows for the pins that Dependabot PR #%d bumps (refresh-action-inputs --verify passed against main)", pr.Number)},
		"expectedHeadOid": head,
		"fileChanges":     map[string]any{"additions": []map[string]string{{"path": workflowActionInputsPath, "contents": base64.StdEncoding.EncodeToString(table)}}},
	}
	var answer struct {
		Data struct {
			CreateCommitOnBranch struct{ Commit struct{ Oid string } }
		}
		Errors []struct{ Message string }
	}
	const mutation = `mutation($input: CreateCommitOnBranchInput!) { createCommitOnBranch(input: $input) { commit { oid } } }`
	if err := d.Write.do(ctx, http.MethodPost, "/graphql", map[string]any{"query": mutation, "variables": map[string]any{"input": input}}, &answer); err != nil {
		return "", err
	} else if len(answer.Errors) > 0 {
		return "left: GitHub refused the commit: " + answer.Errors[0].Message, nil
	}
	return "committed the action inputs table as " + answer.Data.CreateCommitOnBranch.Commit.Oid, nil
}

// commits needs each commit to be one Dependabot made through GitHub, which
// signs it as web-flow. After the table commit, the next run leaves the PR.
func (d DependabotInputs) commits(ctx context.Context, pr dependabotInputsPR) (string, error) {
	var list []struct {
		SHA               string
		Author, Committer *struct{ ID int64 }
		Parents           []struct{ SHA string }
		Commit            struct {
			Verification struct {
				Verified bool
				Reason   string
			}
		}
	}
	// A PR of more than 100 commits does not end at its head here.
	if err := d.Read.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d/commits?per_page=100", d.Repo, pr.Number), nil, &list); err != nil || len(list) == 0 || list[len(list)-1].SHA != pr.Head.SHA {
		return "the commit list does not end at the head", err
	}
	for _, c := range list {
		if !c.Commit.Verification.Verified || c.Commit.Verification.Reason != "valid" || len(c.Parents) != 1 ||
			c.Author == nil || c.Author.ID != dependabotInputsBotID || c.Committer == nil || c.Committer.ID != dependabotInputsWebFlowID {
			return "commit " + c.SHA + " is not one Dependabot made; @dependabot recreate starts again", nil
		}
	}
	return "", nil
}

// scope needs the change from the merge base to edit only the uses: pins of
// workflow files, each removed pin with an added pin of the same action.
func (d DependabotInputs) scope(head string) (string, error) {
	base, err := d.git("merge-base", "--end-of-options", "HEAD", head)
	if err != nil {
		return "", err
	}
	raw, err := d.git("diff-tree", "-r", "-z", "--no-renames", "--raw", "--end-of-options", base, head)
	fields := strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	if err != nil || raw == "" || len(fields)%2 != 0 {
		return "the change list is empty or cannot be read", err
	}
	actions := map[string]int{}
	for i := 0; i < len(fields); i += 2 {
		meta, path := strings.Fields(strings.TrimPrefix(fields[i], ":")), fields[i+1]
		if !dependabotInputsWorkflowRE.MatchString(path) || len(meta) != 5 || meta[0] != "100644" || meta[1] != "100644" || meta[4] != "M" {
			return path + " is not an edit in place of a workflow file", nil
		}
		diff, err := d.git("diff", "-U0", "--no-color", "--no-ext-diff", "--no-textconv", "--text", "--no-renames", "--end-of-options", base, head, "--", path)
		if err != nil {
			return "", err
		}
		// Every + or - line after the first hunk header is content.
		hunks := false
		for _, line := range strings.Split(diff, "\n") {
			hunks = hunks || strings.HasPrefix(line, "@@ ")
			if !hunks || line == "" || line[0] != '+' && line[0] != '-' {
				continue
			}
			match := dependabotInputsUsesRE.FindStringSubmatch(line[1:])
			if match == nil {
				return fmt.Sprintf("%s: the line %q is not a pinned uses: line", path, line), nil
			}
			actions[match[1]] += 2*strings.Index("-+", line[:1]) - 1
		}
	}
	for action, count := range actions {
		if count != 0 {
			return fmt.Sprintf("%q is added or removed, not bumped", action), nil
		}
	}
	return "", nil
}

// table makes the action inputs table of head with main's code, as
// dependabot-follow-up.yml does, in a private worktree. It returns nil when
// the table of head is up to date.
func (d DependabotInputs) table(ctx context.Context, head string) ([]byte, error) {
	scratch, err := os.MkdirTemp("", "workcell-dependabot-inputs-")
	if err != nil {
		return nil, err
	}
	parent, cleaned, err := rootio.OpenParentDirectoryNoFollow(scratch)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	defer rootio.RemoveAllAtNoFollow(parent, filepath.Base(cleaned)) //nolint:errcheck // private scratch directory
	tree := filepath.Join(cleaned, "tree")
	if _, err := d.git("worktree", "add", "--detach", "--", tree, head); err != nil {
		return nil, err
	}
	defer d.git("worktree", "remove", "--force", "--", tree) //nolint:errcheck // the scratch removal follows
	var patch []byte
	_, err = RefreshActionInputs(ctx, tree, d.Fetch, false)
	if err == nil {
		err = VerifyActionInputs(ctx, d.Root, tree, d.Fetch)
	}
	if err == nil {
		// The patch covers the table alone.
		patch, err = FixturePatch(tree)
	}
	if err != nil || len(patch) == 0 {
		return nil, err
	}
	return rootio.ReadFileNoFollow(filepath.Join(tree, workflowActionInputsPath), "action inputs table", 16<<20)
}
