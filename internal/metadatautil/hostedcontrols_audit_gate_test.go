// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"fmt"
	"testing"
	"time"

	"github.com/omkhar/workcell/internal/tomlsubset"
)

func TestHostedBotMergePins(t *testing.T) {
	policy, err := tomlsubset.Parse("[bot_merge_rulesets.x]\nids = [0, \"3\", 4, 5]\n[bot_merge_rulesets.y]\nid = 5\n", "p")
	if got := fmt.Sprint(botMergePins(policy)); err != nil || got != "map[x:[4 5]]" {
		t.Errorf("botMergePins() = %s, %v", got, err)
	}
}

func TestHostedAuditHold(t *testing.T) {
	sha, changed := "1111111111111111111111111111111111111111", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	run := func(edit func(*hostedAuditRun)) hostedAuditRun {
		r := hostedAuditRun{Path: hostedAuditWorkflow, Event: "push", Branch: "main", SHA: sha, Status: "completed", Conclusion: "success", Number: 5, Attempt: 1, Started: changed.Add(time.Minute)}
		if edit != nil {
			edit(&r)
		}
		return r
	}
	for name, tc := range map[string]struct {
		runs []hostedAuditRun
		ok   bool
	}{
		"passes a push run":                   {runs: []hostedAuditRun{run(nil)}, ok: true},
		"passes a scheduled run":              {runs: []hostedAuditRun{run(func(r *hostedAuditRun) { r.Event = "schedule" })}, ok: true},
		"passes a dispatched run":             {runs: []hostedAuditRun{run(func(r *hostedAuditRun) { r.Event = "workflow_dispatch" })}, ok: true},
		"passes past an older failed run":     {runs: []hostedAuditRun{run(func(r *hostedAuditRun) { r.Number, r.Conclusion = 4, "failure" }), run(nil)}, ok: true},
		"passes a later attempt that passed":  {runs: []hostedAuditRun{run(func(r *hostedAuditRun) { r.Conclusion = "failure" }), run(func(r *hostedAuditRun) { r.Attempt = 2 })}, ok: true},
		"holds no run":                        {},
		"holds a failed run":                  {runs: []hostedAuditRun{run(func(r *hostedAuditRun) { r.Conclusion = "failure" })}},
		"holds a cancelled run":               {runs: []hostedAuditRun{run(func(r *hostedAuditRun) { r.Conclusion = "cancelled" })}},
		"holds a failed later run":            {runs: []hostedAuditRun{run(nil), run(func(r *hostedAuditRun) { r.Number, r.Conclusion = 6, "failure" })}},
		"holds a failed later attempt":        {runs: []hostedAuditRun{run(func(r *hostedAuditRun) { r.Attempt, r.Conclusion = 2, "failure" }), run(nil)}},
		"holds a run on another commit":       {runs: []hostedAuditRun{run(func(r *hostedAuditRun) { r.SHA = "2" + sha[1:] })}},
		"holds a later run on another commit": {runs: []hostedAuditRun{run(nil), run(func(r *hostedAuditRun) { r.Number, r.SHA = 6, "2"+sha[1:] })}},
		"holds a run from before the change":  {runs: []hostedAuditRun{run(func(r *hostedAuditRun) { r.Started = changed })}},
		"holds a run still in progress":       {runs: []hostedAuditRun{run(func(r *hostedAuditRun) { r.Status = "in_progress" })}},
		"holds a pull request run":            {runs: []hostedAuditRun{run(func(r *hostedAuditRun) { r.Event = "pull_request" })}},
		"holds a pull_request_target run":     {runs: []hostedAuditRun{run(func(r *hostedAuditRun) { r.Event = "pull_request_target" })}},
		"holds a run of another branch":       {runs: []hostedAuditRun{run(func(r *hostedAuditRun) { r.Branch = "x" })}},
		"holds a run of another workflow":     {runs: []hostedAuditRun{run(func(r *hostedAuditRun) { r.Path = ".github/workflows/ci.yml" })}},
	} {
		if hold := hostedAuditHold(tc.runs, sha, changed); (hold == "") != tc.ok {
			t.Errorf("%s: hostedAuditHold() = %q, want ok %v", name, hold, tc.ok)
		}
	}
}
