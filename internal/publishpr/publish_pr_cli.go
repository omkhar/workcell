// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package publishpr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/omkhar/workcell/internal/cliexit"
	"github.com/omkhar/workcell/internal/shellproto"
)

const approvedLargeCertifiedAdapterLabel = "approved-large-certified-adapter"

// firstPublicationShapeMargin scales the PR shape limits until a PR exists.
const firstPublicationShapeMargin = "0.66"

// shapeMargin is the PR shape margin for a publication: first publication
// keeps a smaller budget so review fixes still fit, and an open PR (prURL)
// gets the full budget. A full-budget publication (fullBudget) gets it too:
// its content is fixed before publication, so no review fix can grow it.
func shapeMargin(prURL string, fullBudget bool) string {
	if prURL != "" || fullBudget {
		return "1.0"
	}
	return firstPublicationShapeMargin
}

type pullRequestListEntry struct {
	BaseRefName    string          `json:"baseRefName"`
	HeadRefName    string          `json:"headRefName"`
	HeadRepository json.RawMessage `json:"headRepository"`
	IsDraft        *bool           `json:"isDraft"`
	Labels         *[]struct {
		Name string `json:"name"`
	} `json:"labels"`
	URL string `json:"url"`
}

type pullRequestHeadRepository struct {
	NameWithOwner string `json:"nameWithOwner"`
}

type repositoryView struct {
	NameWithOwner string `json:"nameWithOwner"`
}

func parseRepositoryNameWithOwner(raw string) (string, error) {
	var repository repositoryView
	if err := json.Unmarshal([]byte(raw), &repository); err != nil {
		return "", &cliexit.ExitCodeError{Code: 1, Message: fmt.Sprintf("publish-pr could not parse the origin repository lookup: %v", err)}
	}
	nameWithOwner := strings.TrimSpace(repository.NameWithOwner)
	if nameWithOwner == "" {
		return "", &cliexit.ExitCodeError{Code: 1, Message: "publish-pr could not determine the origin repository identity."}
	}
	return nameWithOwner, nil
}

func repositorySelectorFromRemoteURL(raw string) (string, error) {
	remoteURL := strings.TrimSpace(raw)
	if remoteURL == "" || strings.ContainsAny(remoteURL, "\x00\r\n") {
		return "", &cliexit.ExitCodeError{Code: 2, Message: "publish-pr could not derive a GitHub repository selector from the origin push URL."}
	}
	if strings.HasPrefix(remoteURL, "/") {
		return remoteURL, nil
	}

	selectorFromHostPath := func(host, path string) (string, bool) {
		host = strings.TrimSpace(host)
		path = strings.Trim(strings.TrimSpace(path), "/")
		path = strings.TrimSuffix(path, ".git")
		if host == "" || strings.HasPrefix(host, "-") {
			return "", false
		}
		parts := strings.Split(path, "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" ||
			strings.HasPrefix(parts[0], "-") || strings.HasPrefix(parts[1], "-") {
			return "", false
		}
		return strings.ToLower(host) + "/" + path, true
	}

	if schemeEnd := strings.Index(remoteURL, "://"); schemeEnd > 0 {
		scheme := strings.ToLower(remoteURL[:schemeEnd])
		if scheme != "https" && scheme != "ssh" {
			return "", &cliexit.ExitCodeError{Code: 2, Message: "publish-pr could not derive a GitHub repository selector from the origin push URL."}
		}
		parsed, err := url.Parse(remoteURL)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return "", &cliexit.ExitCodeError{Code: 2, Message: "publish-pr could not derive a GitHub repository selector from the origin push URL."}
		}
		if _, ok := selectorFromHostPath(parsed.Host, parsed.Path); !ok {
			return "", &cliexit.ExitCodeError{Code: 2, Message: "publish-pr could not derive a GitHub repository selector from the origin push URL."}
		}
		parsed.User = nil
		parsed.RawQuery = ""
		parsed.ForceQuery = false
		parsed.Fragment = ""
		parsed.RawFragment = ""
		return parsed.String(), nil
	}

	if colon := strings.IndexByte(remoteURL, ':'); colon > 0 && !strings.Contains(remoteURL[:colon], "/") {
		host := remoteURL[:colon]
		if at := strings.LastIndexByte(host, '@'); at >= 0 {
			host = host[at+1:]
		}
		if selector, ok := selectorFromHostPath(host, remoteURL[colon+1:]); ok {
			return selector, nil
		}
	}

	return "", &cliexit.ExitCodeError{Code: 2, Message: "publish-pr could not derive a GitHub repository selector from the origin push URL."}
}

// originRepositorySelector binds GitHub lookups to the origin push repository.
func originRepositorySelector(ctx *BashContext, workspace string) (string, error) {
	originPushURL, err := remoteOriginPushURL(ctx, workspace)
	if err != nil {
		return "", &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("publish-pr requires exactly one origin push URL in %s.", workspace)}
	}
	return repositorySelectorFromRemoteURL(originPushURL)
}

func repoViewArgs(ghBin, repositorySelector string) []string {
	return []string{ghBin, "repo", "view", repositorySelector, "--json", "nameWithOwner"}
}

func prListArgs(ghBin, repositorySelector string, opts *Options) []string {
	return []string{
		ghBin,
		"pr", "list",
		"-R", repositorySelector,
		"--base", opts.Base,
		"--head", opts.Branch,
		"--state", "open",
		"--json", "baseRefName,headRefName,headRepository,isDraft,labels,url",
		"--limit", "100",
	}
}

// shapeMarginFromLookups applies publish-pr's validated parsing of the
// repository view and open-PR list, then its margin policy.
func shapeMarginFromLookups(repoViewJSON, prListJSON string, opts *Options) (string, error) {
	repositoryNameWithOwner, err := parseRepositoryNameWithOwner(repoViewJSON)
	if err != nil {
		return "", err
	}
	prURL, err := parseExistingPullRequest(prListJSON, repositoryNameWithOwner, opts)
	if err != nil {
		return "", err
	}
	return shapeMargin(prURL, opts.FullShapeBudget), nil
}

// ShapeMarginMain prints the PR shape margin that publish-pr would apply to
// publication branch branch against base, so pre-merge checks the same budget.
// git and gh resolve as publish-pr resolves them, because the lookups run with
// the host credentials, and every lookup runs in the canonical workspace. A
// missing trusted gh, an empty branch (a detached HEAD may still head an open
// PR), and any lookup or parse failure are errors, never PR absence;
// pre-merge --shape-margin skips the lookup.
func ShapeMarginMain(workspace, base, branch string, stdout io.Writer) error {
	ctx := &BashContext{
		WorkspaceRoot:   workspace,
		TrustedHostPath: os.Getenv("PATH"),
		RealHome:        os.Getenv("HOME"),
		HostGitBin:      os.Getenv("HOST_GIT_BIN"),
		HostGhBin:       os.Getenv("HOST_GH_BIN"),
	}
	resolvedWorkspace, err := resolveExistingDirectoryOrDie(ctx, workspace)
	if err != nil {
		return err
	}
	// The workspace is also the repository root that pre-merge validates.
	ctx.RootDir = resolvedWorkspace
	if ctx.HostGitBin, err = resolveHostGit(ctx); err != nil {
		return err
	}
	// writeShapeMargin reports a missing gh with the --shape-margin hint.
	if ctx.HostGhBin, err = resolveHostGh(ctx, false); err != nil {
		return err
	}
	return writeShapeMargin(ctx, resolvedWorkspace, base, branch, stdout)
}

// writeShapeMargin runs the publish-pr lookups with the resolved ctx tools.
// gh runs without GH_REPO (RunPublishHostCommandInDir drops it) and with -R
// set to the origin push repository, as publish-pr does.
func writeShapeMargin(ctx *BashContext, workspace, base, branch string, stdout io.Writer) error {
	if !workspaceIsGitWorkTree(ctx, workspace) {
		return &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("publish-pr shape margin requires a git worktree: %s", workspace)}
	}
	if ctx.HostGhBin == "" {
		return &cliexit.ExitCodeError{Code: 2, Message: "publish-pr shape margin requires a trusted gh to look up the open PR; install gh or pass --shape-margin"}
	}
	if branch == "" {
		return &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("publish-pr shape margin requires a publication branch to look up the open PR: %s; check out a branch, pass --publish-branch, or pass --shape-margin", workspace)}
	}
	if _, err := runCleanGit(ctx, workspace, []string{"check-ref-format", "--branch", branch}); err != nil {
		return &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("Invalid publish branch name: %s", branch)}
	}
	if err := refuseBranchScopedConfig(ctx, workspace, branch); err != nil {
		return err
	}
	repositorySelector, err := originRepositorySelector(ctx, workspace)
	if err != nil {
		return err
	}
	env := &PublishEnv{Path: ctx.TrustedHostPath, Home: ctx.RealHome}
	run := func(args []string) (string, error) {
		var out strings.Builder
		err := RunPublishHostCommandInDir(workspace, env, args, nil, &out, os.Stderr)
		return out.String(), err
	}
	repoViewJSON, err := run(repoViewArgs(ctx.HostGhBin, repositorySelector))
	if err != nil {
		return err
	}
	opts := &Options{Base: base, Branch: branch}
	prListJSON, err := run(prListArgs(ctx.HostGhBin, repositorySelector, opts))
	if err != nil {
		return err
	}
	margin, err := shapeMarginFromLookups(repoViewJSON, prListJSON, opts)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, margin)
	return err
}

// refuseBranchScopedConfig stops the lookup when the publication branch is
// not checked out and an includeIf onbranch rule may give it another origin
// push URL: publish-pr reads that URL after it checks the branch out.
func refuseBranchScopedConfig(ctx *BashContext, workspace, branch string) error {
	current, err := runCleanGit(ctx, workspace, []string{"branch", "--show-current"})
	if err != nil || current == branch {
		return err
	}
	names, err := runHostGit(ctx, workspace, "config", "--name-only", "--list") // the full configuration, which remoteOriginPushURL and publication read
	if err != nil {
		return err
	}
	if strings.Contains("\n"+strings.ToLower(names), "\nincludeif.onbranch:") {
		return &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("publish-pr shape margin cannot resolve the origin push URL of %s while %s is checked out, because an includeIf onbranch rule may change it; check out %s or pass --shape-margin", branch, current, branch)}
	}
	return nil
}

// resolveHostGit resolves git as publish-pr does: HOST_GIT_BIN when set, else
// a trusted candidate or trusted PATH entry outside the workspace.
func resolveHostGit(ctx *BashContext) (string, error) {
	if ctx.HostGitBin != "" {
		return ResolveExistingExecutableOrDie(ctx, ctx.HostGitBin, "HOST_GIT_BIN")
	}
	return ResolveHostTool(ctx, "git", true, []string{"/usr/bin/git", "/opt/homebrew/bin/git", "/usr/local/bin/git"})
}

// resolveHostGh resolves gh as publish-pr does: HOST_GH_BIN when set, else a
// trusted candidate or trusted PATH entry outside the workspace. When
// required is false, a missing gh returns "".
func resolveHostGh(ctx *BashContext, required bool) (string, error) {
	if ctx.HostGhBin != "" {
		return ResolveExistingExecutableOrDie(ctx, ctx.HostGhBin, "HOST_GH_BIN")
	}
	return ResolveHostTool(ctx, "gh", required, []string{"/opt/homebrew/bin/gh", "/usr/local/bin/gh", "/usr/bin/gh"})
}

func parseExistingPullRequest(raw, repositoryNameWithOwner string, opts *Options) (string, error) {
	if opts == nil {
		return "", &cliexit.ExitCodeError{Code: 1, Message: "publish-pr could not validate the existing pull request without publication options."}
	}
	trimmed := bytes.TrimSpace([]byte(raw))
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return "", &cliexit.ExitCodeError{Code: 1, Message: "publish-pr existing pull request lookup did not return a JSON array."}
	}
	var entries []pullRequestListEntry
	if err := json.Unmarshal(trimmed, &entries); err != nil {
		return "", &cliexit.ExitCodeError{Code: 1, Message: fmt.Sprintf("publish-pr could not parse the existing pull request lookup: %v", err)}
	}
	matches := make([]pullRequestListEntry, 0, len(entries))
	for index, entry := range entries {
		if strings.TrimSpace(entry.BaseRefName) == "" ||
			strings.TrimSpace(entry.HeadRefName) == "" {
			return "", &cliexit.ExitCodeError{
				Code:    1,
				Message: fmt.Sprintf("publish-pr existing pull request lookup returned an incomplete entry at index %d.", index),
			}
		}
		if entry.BaseRefName != opts.Base || entry.HeadRefName != opts.Branch {
			continue
		}

		headRepositoryJSON := bytes.TrimSpace(entry.HeadRepository)
		if len(headRepositoryJSON) == 0 {
			return "", &cliexit.ExitCodeError{
				Code:    1,
				Message: fmt.Sprintf("publish-pr existing pull request lookup returned an incomplete entry at index %d.", index),
			}
		}
		if bytes.Equal(headRepositoryJSON, []byte("null")) {
			continue
		}
		var headRepository pullRequestHeadRepository
		if err := json.Unmarshal(headRepositoryJSON, &headRepository); err != nil ||
			strings.TrimSpace(headRepository.NameWithOwner) == "" {
			return "", &cliexit.ExitCodeError{
				Code:    1,
				Message: fmt.Sprintf("publish-pr existing pull request lookup returned an incomplete entry at index %d.", index),
			}
		}
		if headRepository.NameWithOwner != repositoryNameWithOwner {
			continue
		}
		if entry.IsDraft == nil ||
			entry.Labels == nil ||
			strings.TrimSpace(entry.URL) == "" {
			return "", &cliexit.ExitCodeError{
				Code:    1,
				Message: fmt.Sprintf("publish-pr existing pull request lookup returned an incomplete entry at index %d.", index),
			}
		}
		matches = append(matches, entry)
	}
	switch len(matches) {
	case 0:
		return "", nil
	case 1:
		entry := matches[0]
		url := strings.TrimSpace(entry.URL)
		if opts.Base != "main" && !*entry.IsDraft {
			return "", &cliexit.ExitCodeError{Code: 2, Message: "publish-pr found a matching non-main pull request that is not a draft; convert it to draft or close it before retrying."}
		}
		if opts.ApprovedLargeCertifiedAdapter {
			hasRequiredLabel := false
			for _, label := range *entry.Labels {
				if label.Name == approvedLargeCertifiedAdapterLabel {
					hasRequiredLabel = true
					break
				}
			}
			if !hasRequiredLabel {
				return "", &cliexit.ExitCodeError{Code: 2, Message: "publish-pr found a matching pull request without the approved-large-certified-adapter label; add the label or close the pull request before retrying."}
			}
		}
		return url, nil
	default:
		return "", &cliexit.ExitCodeError{Code: 1, Message: "publish-pr found multiple open pull requests for the selected base and branch."}
	}
}

// PublishPRMain is the in-process entry point invoked by the launcher
// subcommand publish-pr-cli. It mirrors scripts/workcell publish_pr_main
// end-to-end: parse args, resolve the workspace + git/gh binaries, run
// the validators + preflight, probe the snapshot/worktree state, then
// either emit the dry-run command list or drive the actual git+gh
// sequence. The bash shim forwards the legacy globals as --bash-* flags
// so the trusted-tool resolver knows which paths are workspace-owned
// (untrusted) versus host-tool (trusted).
func PublishPRMain(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	ctx, rest := parseBashContextFlags(args)

	opts, err := ParseArgs(rest)
	if err != nil {
		// publish_pr_main prints usage to stderr only on the `*)`
		// branch (unsupported option); ParseArgs error messages start
		// with "Unsupported publish-pr option:" in that case, so we
		// gate the usage echo on the prefix to stay byte-identical.
		if ec, ok := cliexit.IsExitCodeError(err); ok && strings.HasPrefix(ec.Message, "Unsupported publish-pr option:") {
			WriteUsage(stderr)
		}
		return err
	}
	if opts.HelpRequested {
		WriteUsage(stdout)
		return nil
	}

	resolvedWorkspace, err := resolveExistingDirectoryOrDie(ctx, opts.Workspace)
	if err != nil {
		return err
	}

	if ctx.HostGitBin, err = resolveHostGit(ctx); err != nil {
		return err
	}

	// Validators run after git resolves because validate_publish_branch_name
	// shells out to `${HOST_GIT_BIN} check-ref-format`.
	preflight, err := Preflight(opts, checkRefFormatHook(ctx), nil)
	if err != nil {
		return err
	}

	// gh resolution precedence mirrors bash: --gh-bin flag → HOST_GH_BIN
	// env → resolve_host_tool (or _optional under --dry-run falling back
	// to a bare `gh`).
	if opts.GhBin != "" {
		ctx.HostGhBin, err = ResolveExistingExecutableOrDie(ctx, opts.GhBin, "gh-bin")
	} else {
		ctx.HostGhBin, err = resolveHostGh(ctx, !opts.DryRun)
		if err == nil && ctx.HostGhBin == "" {
			ctx.HostGhBin = "gh"
		}
	}
	if err != nil {
		return err
	}

	if !workspaceIsGitWorkTree(ctx, resolvedWorkspace) {
		return &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("publish-pr requires a git worktree: %s", resolvedWorkspace)}
	}
	if err := requireOwnGitDirectory(ctx, resolvedWorkspace); err != nil {
		return err
	}
	resolveRepositorySelector := func() (string, error) {
		return originRepositorySelector(ctx, resolvedWorkspace)
	}
	for _, line := range preflight.LowerAssuranceNotice {
		fmt.Fprintln(stderr, line)
	}

	current := currentBranch(ctx, resolvedWorkspace)
	dryRunRepositorySelector := ""
	if opts.DryRun {
		if current != opts.Branch {
			hasOnBranchIncludes, includeErr := hasOnBranchGitIncludes(ctx, resolvedWorkspace)
			if includeErr != nil {
				return includeErr
			}
			if hasOnBranchIncludes {
				return &cliexit.ExitCodeError{
					Code: 2,
					Message: fmt.Sprintf(
						"publish-pr dry-run cannot safely resolve branch-conditioned Git configuration before switching from %s to %s; check out the publication branch and retry.",
						current,
						opts.Branch,
					),
				}
			}
		}
		dryRunRepositorySelector, err = resolveRepositorySelector()
		if err != nil {
			return err
		}
	}
	publishExistingCommits := 0
	hasChanges := func() bool {
		if opts.Snapshot == "worktree" {
			return hasWorktreeChanges(ctx, resolvedWorkspace)
		}
		return hasStagedChanges(ctx, resolvedWorkspace, "")
	}
	if !hasChanges() {
		if current == opts.Branch {
			publishExistingCommits = 1
		} else if branchExists(ctx, resolvedWorkspace, opts.Branch) {
			return &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("publish-pr existing-branch mode requires branch %s to be checked out in %s.", opts.Branch, resolvedWorkspace)}
		} else {
			missing := "workspace"
			if opts.Snapshot != "worktree" {
				missing = "staged"
			}
			return &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("publish-pr found no %s changes to publish in %s.", missing, resolvedWorkspace)}
		}
	}

	// Resolve or stage the commit-message file. Bash armed a RETURN
	// trap; Go's defer plays the same role.
	resolvedCommitMessageFile, cleanup, err := resolveOrStageCommitMessage(ctx, opts, preflight)
	if err != nil {
		return err
	}
	defer cleanup()

	publishGitCmd := append(append([]string{ctx.HostGitBin}, publicationGitConfig...), "-c", "core.hooksPath=/dev/null", "-C", resolvedWorkspace)
	clone := func(extra ...string) []string {
		return slices.Concat(publishGitCmd, extra)
	}

	// No publication command may start a second git in a nested repository:
	// see recordedNestedRepositories.
	var branchCmd []string
	if current == opts.Branch || branchExists(ctx, resolvedWorkspace, opts.Branch) {
		branchCmd = clone("switch", "--quiet", "--no-recurse-submodules", "--no-guess", opts.Branch)
	} else {
		branchCmd = clone("switch", "--quiet", "--no-recurse-submodules", "--no-guess", "-c", opts.Branch)
	}
	env := &PublishEnv{Path: ctx.TrustedHostPath, Home: ctx.RealHome}
	// A worktree snapshot stages and commits on a copy of the Git index that
	// the session cannot write: see snapshotGitIndex. indexFile is that copy,
	// and gitIndex is the index of the workspace. Publication makes the copy
	// after git switch, and a dry run makes it here.
	indexFile, gitIndex := "", ""
	commitGitCmd := publishGitCmd
	var removeIndexCopy func()
	defer func() {
		if removeIndexCopy != nil {
			removeIndexCopy()
		}
	}()
	useIndexSnapshot := func() error {
		file, index, cleanupIndex, err := snapshotGitIndex(ctx, resolvedWorkspace)
		if err != nil {
			return err
		}
		removeIndexCopy = cleanupIndex
		indexFile, gitIndex = file, index
		// The Git config can ask git to split the copy again.
		commitGitCmd = slices.Concat([]string{"env", "GIT_INDEX_FILE=" + indexFile, publishGitCmd[0], "-c", "core.splitIndex=false"}, publishGitCmd[1:])
		return nil
	}
	stageCmds := func() ([][]string, error) {
		nested, err := recordedNestedRepositories(ctx, resolvedWorkspace, indexFile)
		if err != nil {
			return nil, &cliexit.ExitCodeError{Code: 1, Message: fmt.Sprintf("publish-pr could not list the nested repositories in the Git index of %s.", resolvedWorkspace)}
		}
		stage := stageWorktreeCommands(commitGitCmd, nested)
		if stageCommandEdit != nil {
			stage = stageCommandEdit(stage)
		}
		if err := requireNestedRepositoriesExcluded(resolvedWorkspace, env, stage); err != nil {
			return nil, err
		}
		return stage, nil
	}
	commitCmd := func() []string {
		// --allow-empty: when git commit finds nothing to commit, it reports
		// the status of the work tree, and that report enters a nested
		// repository. The session can move the branch to make the commit empty.
		return slices.Concat(commitGitCmd, []string{"commit", "--no-verify", "--allow-empty", "-S", "-F", resolvedCommitMessageFile})
	}
	shapeBaseRef := "refs/remotes/origin/" + opts.Base
	fetchBaseCmd := clone("fetch", "--no-recurse-submodules", "--no-tags", "--prune", "origin", "+refs/heads/"+opts.Base+":"+shapeBaseRef)
	signatureCmd := []string{
		"/bin/bash",
		filepath.Join(ctx.RootDir, "scripts", "check-publish-commit-signatures.sh"),
		"--repo-root", resolvedWorkspace,
		"--base-ref", shapeBaseRef,
		"--head-ref", "HEAD",
		"--git-bin", ctx.HostGitBin,
	}
	shapeCmd := []string{
		"/bin/bash",
		filepath.Join(ctx.RootDir, "scripts", "check-pr-shape.sh"),
		"--repo-root", resolvedWorkspace,
		"--base-ref", shapeBaseRef,
		"--head-ref", "HEAD",
		"--max-files", "25",
		"--max-lines", "1200",
		"--max-areas", "8",
		"--max-binaries", "0",
	}
	if opts.ApprovedLargeCertifiedAdapter {
		shapeCmd = append(shapeCmd, "--allow-certified-adapter-shape")
	}
	// Dry run cannot query GitHub and plans for first publication.
	shapeMarginArgs := []string{"--margin", shapeMargin("", opts.FullShapeBudget)}
	pushCmd := clone("push", "--no-verify", "--recurse-submodules=no", "-u", "origin", opts.Branch)

	draft := !preflight.Ready
	resolvedBodyFile := ""
	if opts.BodyFile != "" {
		var bodyErr error
		resolvedBodyFile, bodyErr = resolveExistingFileOrDie(ctx, opts.BodyFile, "body")
		if bodyErr != nil {
			return bodyErr
		}
	}
	buildGitHubCommands := func(repositorySelector string) (repoViewCmd, prListCmd, prCmd []string) {
		repoViewCmd = repoViewArgs(ctx.HostGhBin, repositorySelector)
		prListCmd = prListArgs(ctx.HostGhBin, repositorySelector, opts)
		prCmd = []string{ctx.HostGhBin, "pr", "create", "-R", repositorySelector, "--base", opts.Base, "--head", opts.Branch, "--title", preflight.TitleText}
		if opts.ApprovedLargeCertifiedAdapter {
			prCmd = append(prCmd, "--label", approvedLargeCertifiedAdapterLabel)
		}
		if draft {
			prCmd = append(prCmd, "--draft")
		}
		if resolvedBodyFile != "" {
			prCmd = append(prCmd, "--body-file", resolvedBodyFile)
		} else {
			prCmd = append(prCmd, "--body", preflight.BodyText)
		}
		return repoViewCmd, prListCmd, prCmd
	}

	if opts.DryRun {
		repoViewCmd, prListCmd, prCmd := buildGitHubCommands(dryRunRepositorySelector)
		// The plan shows the commands as publication runs them. Their
		// GIT_INDEX_FILE names the private index copy, which is removed
		// when publish-pr exits.
		var dryRunStageCmds [][]string
		if opts.Snapshot == "worktree" && publishExistingCommits == 0 {
			if err := useIndexSnapshot(); err != nil {
				return err
			}
			if dryRunStageCmds, err = stageCmds(); err != nil {
				return err
			}
		}
		if err := emitDryRunHeader(stdout, opts, preflight, resolvedWorkspace, publishExistingCommits, draft); err != nil {
			return err
		}
		EmitCommand(stdout, branchCmd)
		for _, stageCmd := range dryRunStageCmds {
			EmitCommand(stdout, stageCmd)
		}
		if publishExistingCommits == 0 {
			EmitCommand(stdout, commitCmd())
		}
		EmitCommand(stdout, fetchBaseCmd)
		EmitCommand(stdout, signatureCmd)
		EmitCommand(stdout, repoViewCmd)
		EmitCommand(stdout, prListCmd)
		EmitCommand(stdout, slices.Concat(shapeCmd, shapeMarginArgs))
		EmitCommand(stdout, pushCmd)
		EmitCommand(stdout, prCmd)
		return nil
	}

	run := func(args []string, out io.Writer) error {
		if out == nil {
			out = stdout
		}
		return RunPublishHostCommandInDir(resolvedWorkspace, env, args, stdin, out, stderr)
	}
	if err := run(branchCmd, nil); err != nil {
		return err
	}
	repositorySelector, err := resolveRepositorySelector()
	if err != nil {
		return err
	}
	repoViewCmd, prListCmd, prCmd := buildGitHubCommands(repositorySelector)
	if publishExistingCommits == 1 {
		if hasWorktreeChanges(ctx, resolvedWorkspace) {
			return &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("publish-pr existing-branch mode requires a clean worktree in %s.", resolvedWorkspace)}
		}
	} else {
		if opts.Snapshot == "worktree" {
			if err := useIndexSnapshot(); err != nil {
				return err
			}
			stage, err := stageCmds()
			if err != nil {
				return err
			}
			if publicationStep != nil {
				publicationStep("stage")
			}
			for _, stageCmd := range stage {
				if err := run(stageCmd, nil); err != nil {
					return err
				}
			}
		}
		if !hasStagedChanges(ctx, resolvedWorkspace, indexFile) {
			return &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("publish-pr found no staged changes to commit in %s.", resolvedWorkspace)}
		}
		if publicationStep != nil {
			publicationStep("commit")
		}
		if err := run(commitCmd(), nil); err != nil {
			return err
		}
		if indexFile != "" {
			// git writes the copy once more with the config of publication,
			// which holds the core.sharedRepository of the operator, so the
			// copy gets the mode that git gives the Git index.
			err := run(slices.Concat(commitGitCmd, []string{"update-index", "--force-write-index"}), nil)
			if err == nil {
				err = installGitIndex(indexFile, gitIndex)
			}
			if err != nil {
				fmt.Fprintf(stderr, "publish-pr committed, but could not update the Git index of %s: %v. Until you run 'git read-tree HEAD' there, the index holds the old tree, and a commit there would undo the published changes.\n", resolvedWorkspace, err)
			}
		}
	}
	for _, step := range [][]string{fetchBaseCmd, signatureCmd} {
		if err := run(step, nil); err != nil {
			return err
		}
	}
	var repoViewOut strings.Builder
	if err := run(repoViewCmd, &repoViewOut); err != nil {
		return err
	}
	repositoryNameWithOwner, err := parseRepositoryNameWithOwner(repoViewOut.String())
	if err != nil {
		return err
	}
	lookupExistingPR := func() (string, error) {
		var prListOut strings.Builder
		if err := run(prListCmd, &prListOut); err != nil {
			return "", err
		}
		return parseExistingPullRequest(prListOut.String(), repositoryNameWithOwner, opts)
	}
	prURL, err := lookupExistingPR()
	if err != nil {
		return err
	}
	shapeMarginArgs = []string{"--margin", shapeMargin(prURL, opts.FullShapeBudget)}
	for _, step := range [][]string{slices.Concat(shapeCmd, shapeMarginArgs), pushCmd} {
		if err := run(step, nil); err != nil {
			return err
		}
	}
	if prURL == "" {
		var prOut strings.Builder
		if createErr := run(prCmd, &prOut); createErr != nil {
			prURL, err = lookupExistingPR()
			if err != nil {
				return err
			}
			if prURL == "" {
				return createErr
			}
		} else {
			prURL = strings.TrimRight(prOut.String(), "\n")
		}
	}
	// Fail-closed: render through a buffer first so a forbidden control
	// character in any field aborts the whole plan emission rather than
	// leaving the bash shim with a half-imported plan. Applies the same
	// fail-closed contract as FormatBundleResultForShell in
	// internal/injection (which buffers into a strings.Builder and
	// returns the rendered string to its caller); the structural shape
	// is different — this emitter writes the buffer to its io.Writer
	// directly because the caller passes stdout in.
	var buf bytes.Buffer
	if err := shellproto.WriteFields(&buf, []shellproto.Field{
		{Key: "publish_branch", Value: opts.Branch},
		{Key: "publish_base", Value: opts.Base},
		{Key: "publish_pr_url", Value: prURL},
		{Key: "publish_snapshot", Value: opts.Snapshot},
	}); err != nil {
		return err
	}
	_, writeErr := stdout.Write(buf.Bytes())
	return writeErr
}

// emitDryRunHeader writes the publish-pr dry-run KEY=VALUE plan header.
// Fail-closed at the shellproto boundary: every field is rendered into
// an in-memory buffer first; if any value contains a forbidden control
// character, shellproto.WriteFields returns an error before anything
// reaches stdout, so the bash shim never sees a partially-written
// plan. Every value here originates from a tightly validated CLI flag
// or a constant, so this should be impossible in practice — but the
// buffered-then-flushed shape is the right defense for any future
// regression that smuggles a newline through.
func emitDryRunHeader(stdout io.Writer, opts *Options, preflight *PreflightInputs, resolvedWorkspace string, publishExistingCommits int, draft bool) error {
	draftFlag := "0"
	if draft {
		draftFlag = "1"
	}
	var buf bytes.Buffer
	if err := shellproto.WriteFields(&buf, []shellproto.Field{
		{Key: "publish_workspace", Value: resolvedWorkspace},
		{Key: "publish_snapshot", Value: opts.Snapshot},
		{Key: "publish_branch", Value: opts.Branch},
		{Key: "publish_base", Value: opts.Base},
		{Key: "publish_base_mode", Value: preflight.PublishBaseMode},
		{Key: "publish_existing_commits", Value: strconv.Itoa(publishExistingCommits)},
		{Key: "publish_repo_owned_pr_checks_expected", Value: preflight.RepoOwnedPRChecksExpected},
		{Key: "publish_draft", Value: draftFlag},
	}); err != nil {
		return err
	}
	_, writeErr := stdout.Write(buf.Bytes())
	return writeErr
}

func resolveOrStageCommitMessage(ctx *BashContext, opts *Options, preflight *PreflightInputs) (string, func(), error) {
	noop := func() {}
	if opts.CommitMessageFile != "" {
		resolved, err := resolveExistingFileOrDie(ctx, opts.CommitMessageFile, "commit-message")
		return resolved, noop, err
	}
	tmpDir := os.Getenv("TMPDIR")
	if tmpDir == "" {
		tmpDir = "/tmp"
	}
	tmp, mkErr := os.CreateTemp(tmpDir, "workcell-publish-commit.*")
	if mkErr != nil {
		return "", noop, &cliexit.ExitCodeError{Code: 1, Message: fmt.Sprintf("publish-pr could not allocate a commit-message temp file: %v", mkErr)}
	}
	if _, wErr := tmp.WriteString(preflight.CommitMessageText); wErr != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return "", noop, &cliexit.ExitCodeError{Code: 1, Message: fmt.Sprintf("publish-pr could not write commit message: %v", wErr)}
	}
	if cErr := tmp.Close(); cErr != nil {
		_ = os.Remove(tmp.Name())
		return "", noop, &cliexit.ExitCodeError{Code: 1, Message: fmt.Sprintf("publish-pr could not close commit message temp file: %v", cErr)}
	}
	_ = os.Chmod(tmp.Name(), 0o600)
	name := tmp.Name()
	return name, func() { _ = os.Remove(name) }, nil
}

// parseBashContextFlags strips the --bash-* flags off the head of args
// and returns the BashContext plus the remaining args. The flags are
// `--key=value` pairs (bash's `printf %q` keeps each as a single argv
// slot).
func parseBashContextFlags(args []string) (*BashContext, []string) {
	ctx := &BashContext{}
	for len(args) > 0 {
		key, value, ok := strings.Cut(args[0], "=")
		if !ok {
			break
		}
		switch key {
		case "--bash-root-dir":
			ctx.RootDir = value
		case "--bash-workspace-root":
			ctx.WorkspaceRoot = value
		case "--bash-real-home":
			ctx.RealHome = value
		case "--bash-trusted-host-path":
			ctx.TrustedHostPath = value
		case "--bash-host-git-bin":
			ctx.HostGitBin = value
		case "--bash-host-gh-bin":
			ctx.HostGhBin = value
		default:
			return ctx, args
		}
		args = args[1:]
	}
	// scripts/workcell::publish_pr_main always forwards
	// --bash-trusted-host-path=${TRUSTED_HOST_PATH}; the legacy
	// hard-coded fallback table here was never reachable from the
	// real entrypoint and has been removed (W9).  Tests that exercise
	// parseBashContextFlags directly MUST set --bash-trusted-host-path
	// explicitly.
	if ctx.RealHome == "" {
		if home, ok := os.LookupEnv("HOME"); ok {
			ctx.RealHome = home
		}
	}
	return ctx, args
}
