// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/omkhar/workcell/internal/tomlsubset"
)

type hostedControlInputs struct {
	repoMeta            map[string]any
	actionsPermissions  map[string]any
	selectedActions     map[string]any
	workflowPermissions map[string]any
	immutableReleases   map[string]any
	actionsVariables    map[string]any
	environmentsIndex   map[string]any
	directCollaborators []any
	rulesets            []any
	releaseEnvironment  map[string]any
	policy              map[string]any
}

type hostedRulesetControls struct {
	branchIntegrity    map[string]any
	branchReview       map[string]any
	duplicate          string
	branchStatusChecks map[string]any
	tagRelease         map[string]any
}

type releaseProtectionSummary struct {
	reviewerRules   []map[string]any
	adminBypassRule map[string]any
}

func loadHostedControlInputs(tmpDir, policyPath string) (hostedControlInputs, error) {
	var inputs hostedControlInputs
	artifacts := []struct {
		name   string
		target any
	}{
		{"repo.json", &inputs.repoMeta},
		{"actions-permissions.json", &inputs.actionsPermissions},
		{"actions-selected-actions.json", &inputs.selectedActions},
		{"actions-workflow-permissions.json", &inputs.workflowPermissions},
		{"immutable-releases.json", &inputs.immutableReleases},
		{"actions-variables.json", &inputs.actionsVariables},
		{"environments.json", &inputs.environmentsIndex},
		{"collaborators-direct.json", &inputs.directCollaborators},
		{"rulesets.json", &inputs.rulesets},
		{"environment-release.json", &inputs.releaseEnvironment},
	}
	for _, artifact := range artifacts {
		if err := readJSONFile(filepath.Join(tmpDir, artifact.name), artifact.target); err != nil {
			return hostedControlInputs{}, err
		}
	}
	content, err := os.ReadFile(policyPath)
	if err != nil {
		return hostedControlInputs{}, err
	}
	inputs.policy, err = tomlsubset.Parse(string(content), policyPath)
	return inputs, err
}

func verifyGitHubActionsControls(inputs hostedControlInputs, actionsPolicy ActionsPolicy, releasePolicy ReleaseAssetsPolicy, repo string) error {
	if err := verifyActionsAvailability(inputs.actionsPermissions, repo); err != nil {
		return err
	}
	if err := verifySelectedActions(inputs.actionsPermissions, inputs.selectedActions, actionsPolicy, repo); err != nil {
		return err
	}
	if err := verifyWorkflowPermissions(inputs.workflowPermissions, actionsPolicy, repo); err != nil {
		return err
	}
	return verifyImmutableReleases(inputs.immutableReleases, releasePolicy, repo)
}

func verifyActionsAvailability(actual map[string]any, repo string) error {
	if enabled, _ := actual["enabled"].(bool); !enabled {
		return fmt.Errorf("GitHub Actions must be enabled on %s", repo)
	}
	if required, _ := actual["sha_pinning_required"].(bool); !required {
		return fmt.Errorf("GitHub Actions SHA pinning must be required on %s", repo)
	}
	return nil
}

func verifySelectedActions(actual, selected map[string]any, policy ActionsPolicy, repo string) error {
	if !policy.AllowOnlyPinnedVerifiedOrExplicitlyTrustedActions {
		return nil
	}
	if allowed, _ := actual["allowed_actions"].(string); allowed != "selected" {
		return fmt.Errorf("GitHub Actions on %s must restrict allowed_actions to selected", repo)
	}
	if allowed, _ := selected["github_owned_allowed"].(bool); !allowed {
		return fmt.Errorf("GitHub Actions selected policy on %s must allow GitHub-owned actions", repo)
	}
	if allowed, _ := selected["verified_allowed"].(bool); !allowed {
		return fmt.Errorf("GitHub Actions selected policy on %s must allow verified creator actions", repo)
	}
	return rejectSelectedActionPatterns(selected, repo)
}

func rejectSelectedActionPatterns(selected map[string]any, repo string) error {
	patterns, _ := selected["patterns_allowed"].([]any)
	unexpected := make([]string, 0)
	for _, raw := range patterns {
		if pattern, _ := raw.(string); pattern != "" {
			unexpected = append(unexpected, pattern)
		}
	}
	slices.Sort(unexpected)
	if len(unexpected) > 0 {
		return fmt.Errorf("GitHub Actions selected policy on %s must not allow unreviewed action patterns: %s", repo, strings.Join(unexpected, ", "))
	}
	return nil
}

func verifyWorkflowPermissions(actual map[string]any, policy ActionsPolicy, repo string) error {
	if value, _ := actual["default_workflow_permissions"].(string); value != policy.DefaultWorkflowTokenPermissions {
		return fmt.Errorf("GitHub Actions default workflow token permissions on %s must be %q", repo, policy.DefaultWorkflowTokenPermissions)
	}
	if canApprove, _ := actual["can_approve_pull_request_reviews"].(bool); canApprove {
		return fmt.Errorf("GitHub Actions workflow token on %s must not be allowed to approve pull requests", repo)
	}
	return nil
}

func verifyImmutableReleases(actual map[string]any, policy ReleaseAssetsPolicy, repo string) error {
	if policy.ImmutableGitHubReleases {
		if enabled, _ := actual["enabled"].(bool); !enabled {
			return fmt.Errorf("immutable GitHub releases must be enabled on %s", repo)
		}
	}
	return nil
}

func verifyHostedRepositoryVariables(payload, expected map[string]any, repo string) error {
	actual := hostedNamedValues(payload)
	if missing := missingHostedRepositoryVariableNames(actual, expected); len(missing) > 0 {
		return fmt.Errorf("repository variables missing on %s: %s", repo, strings.Join(missing, ", "))
	}
	if wrong := mismatchedHostedRepositoryVariableValues(actual, expected); len(wrong) > 0 {
		return fmt.Errorf("repository variables on %s do not match policy: %s", repo, strings.Join(wrong, ", "))
	}
	return nil
}

func hostedNamedValues(payload map[string]any) map[string]any {
	actual := map[string]any{}
	values, _ := payload["variables"].([]any)
	for _, raw := range values {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := entry["name"].(string); name != "" {
			actual[name] = entry["value"]
		}
	}
	return actual
}

func missingHostedRepositoryVariableNames(actual, expected map[string]any) []string {
	missing := make([]string, 0)
	for name := range expected {
		if _, ok := actual[name]; !ok {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	return missing
}

func mismatchedHostedRepositoryVariableValues(actual, expected map[string]any) []string {
	wrong := make([]string, 0)
	for name, expectedValue := range expected {
		if actual[name] != expectedValue {
			wrong = append(wrong, fmt.Sprintf("%s=%#v (expected %#v)", name, actual[name], expectedValue))
		}
	}
	slices.Sort(wrong)
	return wrong
}

func missingHostedVariableNames(actual map[string]any, expected map[string]string) []string {
	missing := make([]string, 0)
	for name := range expected {
		if _, ok := actual[name]; !ok {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	return missing
}

func mismatchedHostedVariableValues(actual map[string]any, expected map[string]string) []string {
	wrong := make([]string, 0)
	for name, expectedValue := range expected {
		if actual[name] != expectedValue {
			wrong = append(wrong, fmt.Sprintf("%s=%#v (expected %#v)", name, actual[name], expectedValue))
		}
	}
	slices.Sort(wrong)
	return wrong
}

func verifyHostedWorkflowEnvironments(tmpDir string, index map[string]any, expected map[string]WorkflowEnvironmentPolicy, repo string) error {
	missing := missingHostedEnvironmentNames(hostedEnvironmentNames(index), expected)
	if len(missing) > 0 {
		return fmt.Errorf("workflow environments missing on %s: %s", repo, strings.Join(missing, ", "))
	}
	for name, policy := range expected {
		if err := verifyHostedWorkflowEnvironment(tmpDir, name, policy, repo); err != nil {
			return err
		}
	}
	return nil
}

func hostedEnvironmentNames(index map[string]any) map[string]struct{} {
	actual := map[string]struct{}{}
	environments, _ := index["environments"].([]any)
	for _, raw := range environments {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := entry["name"].(string); name != "" {
			actual[name] = struct{}{}
		}
	}
	return actual
}

func missingHostedEnvironmentNames(actual map[string]struct{}, expected map[string]WorkflowEnvironmentPolicy) []string {
	missing := make([]string, 0)
	for name := range expected {
		if _, ok := actual[name]; !ok {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	return missing
}

func verifyHostedWorkflowEnvironment(tmpDir, name string, policy WorkflowEnvironmentPolicy, repo string) error {
	meta, err := readAndVerifyHostedEnvironmentMetadata(tmpDir, name, repo)
	if err != nil {
		return err
	}
	if err := verifyHostedEnvironmentVariables(tmpDir, name, policy.Variables, repo); err != nil {
		return err
	}
	if err := verifyHostedEnvironmentSecrets(tmpDir, name, policy.RequiredSecrets, policy.OptionalSecrets, repo); err != nil {
		return err
	}
	return verifyHostedEnvironmentDeployment(tmpDir, name, policy, meta, repo)
}

func readAndVerifyHostedEnvironmentMetadata(tmpDir, name, repo string) (map[string]any, error) {
	var meta map[string]any
	artifact := EnvironmentArtifactName(name)
	if err := readJSONFile(filepath.Join(tmpDir, fmt.Sprintf("environment-%s.json", artifact)), &meta); err != nil {
		return nil, fmt.Errorf("read %s environment metadata: %w", name, err)
	}
	if actualName, ok := meta["name"].(string); ok && actualName != "" && actualName != name {
		return nil, fmt.Errorf("workflow environment metadata for %s on %s resolved to %s", name, repo, actualName)
	}
	return meta, nil
}

func verifyHostedEnvironmentVariables(tmpDir, name string, expected map[string]string, repo string) error {
	var payload map[string]any
	artifact := EnvironmentArtifactName(name)
	if err := readJSONFile(filepath.Join(tmpDir, fmt.Sprintf("environment-%s-variables.json", artifact)), &payload); err != nil {
		return fmt.Errorf("read %s environment variables: %w", name, err)
	}
	actual := hostedNamedValues(payload)
	if missing := missingHostedVariableNames(actual, expected); len(missing) > 0 {
		return fmt.Errorf("workflow environment variables missing on %s/%s: %s", repo, name, strings.Join(missing, ", "))
	}
	if wrong := mismatchedHostedVariableValues(actual, expected); len(wrong) > 0 {
		return fmt.Errorf("workflow environment variables on %s/%s do not match policy: %s", repo, name, strings.Join(wrong, ", "))
	}
	if unexpected := UnexpectedEnvironmentVariableNames(actual, expected); len(unexpected) > 0 {
		return fmt.Errorf("workflow environment variables on %s/%s include unexpected entries: %s", repo, name, strings.Join(unexpected, ", "))
	}
	return nil
}

func verifyHostedEnvironmentSecrets(tmpDir, name string, expected, optional []string, repo string) error {
	var payload map[string]any
	artifact := EnvironmentArtifactName(name)
	if err := readJSONFile(filepath.Join(tmpDir, fmt.Sprintf("environment-%s-secrets.json", artifact)), &payload); err != nil {
		return fmt.Errorf("read %s environment secrets: %w", name, err)
	}
	actual := hostedSecretNames(payload)
	if missing := missingHostedSecretNames(actual, expected); len(missing) > 0 {
		return fmt.Errorf("workflow environment secrets missing on %s/%s: %s", repo, name, strings.Join(missing, ", "))
	}
	if unexpected := UnexpectedEnvironmentSecretNames(actual, append(slices.Clone(expected), optional...)); len(unexpected) > 0 {
		return fmt.Errorf("workflow environment secrets on %s/%s include unexpected entries: %s", repo, name, strings.Join(unexpected, ", "))
	}
	return nil
}

func hostedSecretNames(payload map[string]any) map[string]struct{} {
	actual := map[string]struct{}{}
	secrets, _ := payload["secrets"].([]any)
	for _, raw := range secrets {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := entry["name"].(string); name != "" {
			actual[name] = struct{}{}
		}
	}
	return actual
}

func missingHostedSecretNames(actual map[string]struct{}, expected []string) []string {
	missing := make([]string, 0)
	for _, name := range expected {
		if _, ok := actual[name]; !ok {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	return missing
}

func verifyHostedEnvironmentDeployment(tmpDir, name string, policy WorkflowEnvironmentPolicy, meta map[string]any, repo string) error {
	var branchPolicies map[string]any
	artifact := EnvironmentArtifactName(name)
	if err := readJSONFile(filepath.Join(tmpDir, fmt.Sprintf("environment-%s-deployment-branch-policies.json", artifact)), &branchPolicies); err != nil {
		return fmt.Errorf("read %s deployment branch policies: %w", name, err)
	}
	return verifyWorkflowEnvironmentDeploymentPolicy(repo, name, policy, meta, branchPolicies)
}

func verifySingleOwnerCollaborator(collaborators []any, ownerLogin, mode, repo string) error {
	if len(collaborators) != 1 {
		return fmt.Errorf("%s on %s requires exactly one direct collaborator", mode, repo)
	}
	collaborator, _ := collaborators[0].(map[string]any)
	if login, _ := collaborator["login"].(string); login != ownerLogin {
		return fmt.Errorf("%s on %s requires the owner to be the only direct collaborator", mode, repo)
	}
	permissions, _ := collaborator["permissions"].(map[string]any)
	if admin, _ := permissions["admin"].(bool); !admin {
		return fmt.Errorf("%s on %s requires the owner to retain admin permission", mode, repo)
	}
	return nil
}

func summarizeReleaseProtection(environment map[string]any) releaseProtectionSummary {
	rawRules, _ := environment["protection_rules"].([]any)
	var summary releaseProtectionSummary
	for _, raw := range rawRules {
		entry, ok := raw.(map[string]any)
		if ok {
			addReleaseProtectionRule(&summary, entry)
		}
	}
	return summary
}

func addReleaseProtectionRule(summary *releaseProtectionSummary, rule map[string]any) {
	if typ, _ := rule["type"].(string); typ == "required_reviewers" {
		summary.reviewerRules = append(summary.reviewerRules, rule)
	}
	if typ, _ := rule["type"].(string); typ == "admin_bypass" {
		summary.adminBypassRule = rule
	}
}

func verifyReleaseEnvironmentControls(mode string, inputs hostedControlInputs, ownerLogin, ownerType, repo string) error {
	summary := summarizeReleaseProtection(inputs.releaseEnvironment)
	switch mode {
	case "review-gated":
		return verifyReviewGatedReleaseEnvironment(inputs.releaseEnvironment, summary, repo)
	case "plan-limited-private":
		return verifyPlanLimitedReleaseEnvironment(inputs.repoMeta, summary, repo)
	case "single-owner-public":
		return verifySingleOwnerPublicReleaseEnvironment(inputs, summary, ownerLogin, ownerType, repo)
	default:
		return verifySingleOwnerReleaseIdentity(inputs.repoMeta, inputs.directCollaborators, ownerLogin, ownerType, "single-owner-private", true, repo)
	}
}

func verifyReviewGatedReleaseEnvironment(environment map[string]any, summary releaseProtectionSummary, repo string) error {
	if err := requireReviewGatedReleaseReviewer(summary.reviewerRules, repo); err != nil {
		return err
	}
	return rejectReleaseAdminBypass(environment, summary.adminBypassRule, repo)
}

func requireReviewGatedReleaseReviewer(rules []map[string]any, repo string) error {
	if len(rules) == 0 {
		return fmt.Errorf("release environment on %s must require a human reviewer", repo)
	}
	for _, rule := range rules {
		if reviewers, _ := rule["reviewers"].([]any); len(reviewers) > 0 {
			return nil
		}
	}
	return fmt.Errorf("release environment on %s must define at least one reviewer", repo)
}

func verifyPlanLimitedReleaseEnvironment(repoMeta map[string]any, summary releaseProtectionSummary, repo string) error {
	if private, _ := repoMeta["private"].(bool); !private {
		return fmt.Errorf("release environment mode 'plan-limited-private' on %s is only valid for private repositories", repo)
	}
	if len(summary.reviewerRules) > 0 {
		return fmt.Errorf("release environment on %s must not define reviewer gates in plan-limited-private mode", repo)
	}
	return nil
}

func verifySingleOwnerPublicReleaseEnvironment(inputs hostedControlInputs, summary releaseProtectionSummary, ownerLogin, ownerType, repo string) error {
	if err := verifySingleOwnerReleaseIdentity(inputs.repoMeta, inputs.directCollaborators, ownerLogin, ownerType, "single-owner-public", false, repo); err != nil {
		return err
	}
	if err := verifySingleOwnerPublicReviewers(summary.reviewerRules, repo); err != nil {
		return err
	}
	return rejectReleaseAdminBypass(inputs.releaseEnvironment, summary.adminBypassRule, repo)
}

func verifySingleOwnerReleaseIdentity(repoMeta map[string]any, collaborators []any, ownerLogin, ownerType, mode string, expectedPrivate bool, repo string) error {
	private, _ := repoMeta["private"].(bool)
	if private != expectedPrivate {
		visibility := "public"
		if expectedPrivate {
			visibility = "private"
		}
		return fmt.Errorf("release environment mode '%s' on %s is only valid for %s repositories", mode, repo, visibility)
	}
	if ownerType != "User" {
		return fmt.Errorf("release environment mode '%s' on %s is only valid for user-owned repositories", mode, repo)
	}
	return verifySingleOwnerCollaborator(collaborators, ownerLogin, "release environment mode '"+mode+"'", repo)
}

func verifySingleOwnerPublicReviewers(rules []map[string]any, repo string) error {
	if len(rules) == 0 {
		return fmt.Errorf("release environment on %s must define a reviewer gate in single-owner-public mode", repo)
	}
	reviewerCount := 0
	for _, rule := range rules {
		ruleReviewerCount, err := inspectSingleOwnerPublicReviewer(rule, repo)
		if err != nil {
			return err
		}
		reviewerCount += ruleReviewerCount
	}
	if reviewerCount == 0 {
		return fmt.Errorf("release environment on %s must define at least one reviewer in single-owner-public mode", repo)
	}
	return nil
}

func inspectSingleOwnerPublicReviewer(rule map[string]any, repo string) (int, error) {
	reviewers, _ := rule["reviewers"].([]any)
	if preventSelfReview, _ := rule["prevent_self_review"].(bool); preventSelfReview {
		return 0, fmt.Errorf("release environment on %s must allow self-review in single-owner-public mode", repo)
	}
	return len(reviewers), nil
}

func verifyHostedRulesetControls(inputs hostedControlInputs, reviewMode, ownerType string, expectedContexts []string, requireOwner func(string) error, repo string) error {
	active := activeHostedRulesets(inputs.rulesets)
	if len(active) == 0 {
		return fmt.Errorf("no active rulesets found on %s", repo)
	}
	controls := classifyHostedRulesets(active)
	expectedAppID, err := UpstreamRefreshAppID(inputs.policy)
	if err != nil {
		return err
	}
	if err := verifyHostedRulesetShape(controls, expectedAppID, repo); err != nil {
		return err
	}
	if err := verifyBranchReviewRuleset(controls.branchReview, inputs.repoMeta, reviewMode, ownerType, requireOwner, repo); err != nil {
		return err
	}
	if err := verifyBotMergeRulesets(inputs.rulesets, inputs.policy, repo); err != nil {
		return err
	}
	return verifyRequiredStatusRuleset(controls.branchStatusChecks, expectedContexts, repo)
}

// verifyBotMergeRulesets checks each ruleset that bot_merge_rulesets pins. Bot
// merge trusts a pin and cannot read bypass actors, so any drift fails here.
func verifyBotMergeRulesets(rulesets []any, policy map[string]any, repo string) error {
	entries, _ := policy["bot_merge_rulesets"].(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		entry, _ := entries[name].(map[string]any)
		include, _ := entry["include"].(string)
		ids, idsOK := entry["ids"].([]any)
		rawActors, _ := entry["bypass_actors"].([]any)
		var want []string
		for _, raw := range rawActors {
			if actor, _ := raw.(string); actor != "" {
				want = append(want, actor)
			}
		}
		if include == "" || !idsOK || len(want) == 0 || len(want) != len(rawActors) {
			return fmt.Errorf("bot_merge_rulesets.%s needs an include pattern, an ids array, and bypass_actors strings", name)
		}
		for _, id := range ids {
			if err := verifyBotMergeRuleset(rulesets, id, include, want, repo); err != nil {
				return fmt.Errorf("bot_merge_rulesets.%s: %w", name, err)
			}
		}
	}
	return nil
}

func verifyBotMergeRuleset(rulesets []any, id any, include string, want []string, repo string) error {
	pin, isInt := id.(int)
	index := slices.IndexFunc(rulesets, func(raw any) bool {
		entry, _ := raw.(map[string]any)
		number, _ := entry["id"].(float64)
		return isInt && pin > 0 && number == float64(pin)
	})
	if index < 0 {
		return fmt.Errorf("pinned ruleset %v is not on %s", id, repo)
	}
	ruleset := rulesets[index].(map[string]any)
	conditions, _ := ruleset["conditions"].(map[string]any)
	refName, _ := conditions["ref_name"].(map[string]any)
	includes, _ := refName["include"].([]any)
	excludes, _ := refName["exclude"].([]any)
	update := hostedRulesetRule(ruleset, "update")
	parameters, _ := update["parameters"].(map[string]any)
	if ruleset["enforcement"] != "active" || ruleset["target"] != "branch" || len(includes) != 1 || includes[0] != include || len(excludes) != 0 ||
		!hasReleaseTagRules(ruleset) || parameters["update_allows_fetch_and_merge"] == true {
		return fmt.Errorf("pinned ruleset %d on %s must be an active branch ruleset of %s alone, with creation, update, and deletion rules and no fetch and merge on update", pin, repo, include)
	}
	actors, err := hostedBypassActors(ruleset, repo)
	if err != nil {
		return err
	}
	got := []string{}
	for _, raw := range actors {
		actor, _ := raw.(map[string]any)
		number, _ := actor["actor_id"].(float64)
		got = append(got, fmt.Sprintf("%v:%d", actor["actor_type"], int64(number)))
	}
	if slices.Sort(got); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
		return fmt.Errorf("pinned ruleset %d on %s has bypass actors %v, want exactly %v", pin, repo, got, want)
	}
	return nil
}

func activeHostedRulesets(rawRulesets []any) []map[string]any {
	active := make([]map[string]any, 0)
	for _, raw := range rawRulesets {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if enforcement, _ := entry["enforcement"].(string); enforcement == "active" {
			active = append(active, entry)
		}
	}
	return active
}

func classifyHostedRulesets(rulesets []map[string]any) hostedRulesetControls {
	var controls hostedRulesetControls
	for _, ruleset := range rulesets {
		if isDefaultBranchRuleset(ruleset) {
			classifyDefaultBranchRuleset(&controls, ruleset)
		}
		if isReleaseTagRuleset(ruleset) {
			controls.tagRelease = ruleset
		}
	}
	return controls
}

func isDefaultBranchRuleset(ruleset map[string]any) bool {
	target, _ := ruleset["target"].(string)
	return target == "branch" && hostedRulesetHasRef(ruleset, "~DEFAULT_BRANCH")
}

func isReleaseTagRuleset(ruleset map[string]any) bool {
	target, _ := ruleset["target"].(string)
	return target == "tag" && hostedRulesetHasRef(ruleset, "refs/tags/v*") && hasReleaseTagRules(ruleset)
}

func classifyDefaultBranchRuleset(controls *hostedRulesetControls, ruleset map[string]any) {
	if hasIntegrityRules(ruleset) {
		controls.noteDuplicate(controls.branchIntegrity, "integrity")
		controls.branchIntegrity = ruleset
	}
	if hostedRulesetRule(ruleset, "pull_request") != nil {
		controls.noteDuplicate(controls.branchReview, "review")
		controls.branchReview = ruleset
	}
	if hostedRulesetRule(ruleset, "required_status_checks") != nil {
		controls.noteDuplicate(controls.branchStatusChecks, "status-check")
		controls.branchStatusChecks = ruleset
	}
}

// noteDuplicate records a second active default-branch ruleset of one kind, so
// the bypass checks never look at only the last match.
func (controls *hostedRulesetControls) noteDuplicate(existing map[string]any, kind string) {
	if existing != nil && controls.duplicate == "" {
		controls.duplicate = kind
	}
}

func hasIntegrityRules(ruleset map[string]any) bool {
	return hostedRulesetRule(ruleset, "required_signatures") != nil &&
		hostedRulesetRule(ruleset, "non_fast_forward") != nil &&
		hostedRulesetRule(ruleset, "deletion") != nil
}

func hasReleaseTagRules(ruleset map[string]any) bool {
	return hostedRulesetRule(ruleset, "creation") != nil &&
		hostedRulesetRule(ruleset, "update") != nil &&
		hostedRulesetRule(ruleset, "deletion") != nil
}

func hostedRulesetHasRef(ruleset map[string]any, expected string) bool {
	conditions, _ := ruleset["conditions"].(map[string]any)
	refName, _ := conditions["ref_name"].(map[string]any)
	include, _ := refName["include"].([]any)
	for _, raw := range include {
		if value, _ := raw.(string); value == expected {
			return true
		}
	}
	return false
}

func hostedRulesetRule(ruleset map[string]any, ruleType string) map[string]any {
	rules, _ := ruleset["rules"].([]any)
	for _, raw := range rules {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if value, _ := entry["type"].(string); value == ruleType {
			return entry
		}
	}
	return nil
}

// UpstreamRefreshAppID returns branch_review.upstream_refresh_app_id, or zero
// when unset. A set value must be a positive integer.
func UpstreamRefreshAppID(policy map[string]any) (int, error) {
	branchReviewPolicy, _ := policy["branch_review"].(map[string]any)
	raw, ok := branchReviewPolicy["upstream_refresh_app_id"]
	if !ok {
		return 0, nil
	}
	id, isInt := raw.(int)
	if !isInt || id <= 0 {
		return 0, errors.New("branch_review.upstream_refresh_app_id must be a positive integer when set")
	}
	return id, nil
}

// hostedBypassActors returns the ruleset's bypass actors. A missing key means
// none; null, a non-array value or an entry without a string actor_type is malformed and fails closed.
func hostedBypassActors(ruleset map[string]any, repo string) ([]any, error) {
	raw, ok := ruleset["bypass_actors"]
	if !ok {
		return nil, nil
	}
	actors, isArray := raw.([]any)
	if !isArray {
		return nil, fmt.Errorf("ruleset %v on %s has malformed bypass_actors; expected an array", ruleset["name"], repo)
	}
	for _, actor := range actors {
		entry, _ := actor.(map[string]any)
		if actorType, _ := entry["actor_type"].(string); actorType == "" {
			return nil, fmt.Errorf("ruleset %v on %s has a malformed bypass actor entry; actor_type must be a non-empty string", ruleset["name"], repo)
		}
	}
	return actors, nil
}

func verifyHostedRulesetShape(controls hostedRulesetControls, expectedAppID int, repo string) error {
	if controls.duplicate != "" {
		return fmt.Errorf("more than one active default-branch %s ruleset on %s", controls.duplicate, repo)
	}
	if controls.branchIntegrity == nil {
		return fmt.Errorf("missing active default-branch integrity ruleset on %s with required_signatures, non_fast_forward, and deletion", repo)
	}
	if controls.branchReview == nil {
		return fmt.Errorf("missing active default-branch review ruleset on %s with a pull_request rule", repo)
	}
	if controls.branchStatusChecks == nil {
		return fmt.Errorf("missing active default-branch status-check ruleset on %s with a required_status_checks rule", repo)
	}
	return verifyHostedRulesetBypasses(controls, expectedAppID, repo)
}

// expectedAppID is the optional branch_review.upstream_refresh_app_id policy
// value; zero means no pin, and then no Integration bypass actor is allowed.
func verifyHostedRulesetBypasses(controls hostedRulesetControls, expectedAppID int, repo string) error {
	integrityActors, err := hostedBypassActors(controls.branchIntegrity, repo)
	if err != nil {
		return err
	}
	if len(integrityActors) > 0 {
		return fmt.Errorf("default-branch integrity ruleset on %s must not declare bypass actors", repo)
	}
	if err := requireReviewBypassShape(controls.branchReview, expectedAppID, repo); err != nil {
		return err
	}
	statusActors, err := hostedBypassActors(controls.branchStatusChecks, repo)
	if err != nil {
		return err
	}
	if hasIntegrationActor(statusActors) {
		return fmt.Errorf("default-branch status-check ruleset on %s must not declare Integration bypass actors", repo)
	}
	if controls.tagRelease == nil {
		return fmt.Errorf("missing active release-tag ruleset on %s for refs/tags/v* with creation/update/deletion protection", repo)
	}
	return requireHostedBypassShape(controls.tagRelease, "RepositoryRole", "always", true, repo)
}

func hasIntegrationActor(actors []any) bool {
	for _, raw := range actors {
		if entry, _ := raw.(map[string]any); entry["actor_type"] == "Integration" {
			return true
		}
	}
	return false
}

// The review ruleset allows RepositoryRole/pull_request actors plus at most one
// Integration/pull_request actor (the upstream-refresh App) with a positive id.
func requireReviewBypassShape(ruleset map[string]any, expectedAppID int, repo string) error {
	actors, err := hostedBypassActors(ruleset, repo)
	if err != nil {
		return err
	}
	apps := 0
	for _, raw := range actors {
		if hostedBypassActorMatches(raw, "RepositoryRole", "pull_request") {
			continue
		}
		if !hostedBypassActorMatches(raw, "Integration", "pull_request") {
			return fmt.Errorf("ruleset %v on %s must only use RepositoryRole/pull_request or one Integration/pull_request bypass actor", ruleset["name"], repo)
		}
		apps++
		id, _ := raw.(map[string]any)["actor_id"].(float64)
		if apps > 1 || id <= 0 || id != float64(int(id)) || expectedAppID == 0 || int(id) != expectedAppID {
			return fmt.Errorf("ruleset %v on %s allows at most one Integration bypass actor, and its actor_id must equal branch_review.upstream_refresh_app_id", ruleset["name"], repo)
		}
	}
	return nil
}

func requireHostedBypassShape(ruleset map[string]any, actorType, bypassMode string, requireNonEmpty bool, repo string) error {
	actors, err := hostedBypassActors(ruleset, repo)
	if err != nil {
		return err
	}
	if requireNonEmpty && len(actors) == 0 {
		return fmt.Errorf("ruleset %v on %s must declare an explicit bypass actor", ruleset["name"], repo)
	}
	for _, raw := range actors {
		if !hostedBypassActorMatches(raw, actorType, bypassMode) {
			return fmt.Errorf("ruleset %v on %s must only use %s/%s bypass actors", ruleset["name"], repo, actorType, bypassMode)
		}
	}
	return nil
}

func hostedBypassActorMatches(raw any, actorType, bypassMode string) bool {
	entry, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	actualType, _ := entry["actor_type"].(string)
	actualMode, _ := entry["bypass_mode"].(string)
	return actualType == actorType && actualMode == bypassMode
}

func verifyBranchReviewRuleset(ruleset, repoMeta map[string]any, mode, ownerType string, requireOwner func(string) error, repo string) error {
	rule := hostedRulesetRule(ruleset, "pull_request")
	parameters, _ := rule["parameters"].(map[string]any)
	if mode == "review-gated" {
		return verifyReviewGatedParameters(parameters, repo)
	}
	if err := verifySingleOwnerReviewMode(repoMeta, mode, ownerType, requireOwner, repo); err != nil {
		return err
	}
	return verifySingleOwnerReviewParameters(parameters, mode, repo)
}

func verifyReviewGatedParameters(parameters map[string]any, repo string) error {
	if count, _ := parameters["required_approving_review_count"].(float64); count < 1 {
		return fmt.Errorf("default-branch review ruleset on %s must require at least one approving review", repo)
	}
	if required, _ := parameters["require_code_owner_review"].(bool); !required {
		return fmt.Errorf("default-branch review ruleset on %s must require code owner review", repo)
	}
	if resolved, _ := parameters["required_review_thread_resolution"].(bool); !resolved {
		return fmt.Errorf("default-branch review ruleset on %s must require resolved review threads", repo)
	}
	return nil
}

func verifySingleOwnerReviewMode(repoMeta map[string]any, mode, ownerType string, requireOwner func(string) error, repo string) error {
	private, _ := repoMeta["private"].(bool)
	if mode == "single-owner-private-pr" {
		return verifySingleOwnerMode(private, true, ownerType, mode, requireOwner, repo)
	}
	return verifySingleOwnerMode(private, false, ownerType, mode, requireOwner, repo)
}

func verifySingleOwnerMode(private, expectedPrivate bool, ownerType, mode string, requireOwner func(string) error, repo string) error {
	modeLabel := "branch review mode '" + mode + "'"
	if private != expectedPrivate {
		visibility := "public"
		if expectedPrivate {
			visibility = "private"
		}
		return fmt.Errorf("%s on %s is only valid for %s repositories", modeLabel, repo, visibility)
	}
	if ownerType != "User" {
		return fmt.Errorf("%s on %s is only valid for user-owned repositories", modeLabel, repo)
	}
	return requireOwner(modeLabel)
}

func verifySingleOwnerReviewParameters(parameters map[string]any, mode, repo string) error {
	if count, _ := parameters["required_approving_review_count"].(float64); count != 0 {
		return fmt.Errorf("default-branch review ruleset on %s must require zero approving reviews in %s mode", repo, mode)
	}
	if required, _ := parameters["require_code_owner_review"].(bool); required {
		return fmt.Errorf("default-branch review ruleset on %s must not require code owner review in %s mode", repo, mode)
	}
	if required, _ := parameters["require_last_push_approval"].(bool); required {
		return fmt.Errorf("default-branch review ruleset on %s must not require last-push approval in %s mode", repo, mode)
	}
	return verifySingleOwnerThreadResolution(parameters, mode, repo)
}

func verifySingleOwnerThreadResolution(parameters map[string]any, mode, repo string) error {
	resolved, _ := parameters["required_review_thread_resolution"].(bool)
	if mode == "single-owner-public-pr" && !resolved {
		return fmt.Errorf("default-branch review ruleset on %s must require resolved review threads in single-owner-public-pr mode", repo)
	}
	if mode == "single-owner-private-pr" && resolved {
		return fmt.Errorf("default-branch review ruleset on %s must not require resolved review threads in single-owner-private-pr mode", repo)
	}
	return nil
}

func verifyRequiredStatusRuleset(ruleset map[string]any, expected []string, repo string) error {
	rule := hostedRulesetRule(ruleset, "required_status_checks")
	parameters, _ := rule["parameters"].(map[string]any)
	if strict, _ := parameters["strict_required_status_checks_policy"].(bool); !strict {
		return fmt.Errorf("default-branch status-check ruleset on %s must require strict status checks", repo)
	}
	missing := missingHostedStatusContexts(hostedStatusContexts(parameters), expected)
	if len(missing) > 0 {
		return fmt.Errorf("default-branch status-check ruleset on %s is missing required contexts: %s", repo, strings.Join(missing, ", "))
	}
	return nil
}

func hostedStatusContexts(parameters map[string]any) map[string]struct{} {
	rawChecks, _ := parameters["required_status_checks"].([]any)
	actual := map[string]struct{}{}
	for _, raw := range rawChecks {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if context, _ := entry["context"].(string); context != "" {
			actual[context] = struct{}{}
		}
	}
	return actual
}

func missingHostedStatusContexts(actual map[string]struct{}, expected []string) []string {
	missing := make([]string, 0)
	for _, context := range expected {
		if _, ok := actual[context]; !ok {
			missing = append(missing, context)
		}
	}
	slices.Sort(missing)
	return missing
}
