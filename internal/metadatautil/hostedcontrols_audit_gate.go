// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"cmp"
	"slices"
	"time"
)

// hostedAuditWorkflow is the workflow that runs the hosted-controls audit.
const hostedAuditWorkflow = ".github/workflows/hosted-controls.yml"

// hostedAuditRun is a run of hostedAuditWorkflow, as the workflow runs API
// lists it.
type hostedAuditRun struct {
	Path       string    `json:"path"`
	Event      string    `json:"event"`
	Branch     string    `json:"head_branch"`
	SHA        string    `json:"head_sha"`
	Status     string    `json:"status"`
	Conclusion string    `json:"conclusion"`
	Number     int64     `json:"run_number"`
	Attempt    int64     `json:"run_attempt"`
	Started    time.Time `json:"run_started_at"`
}

// hostedAuditHold says why bot merge must not yet trust a pinned ruleset. The
// latest completed audit run of main must be on main's head at sha, must have
// passed, and must have started after the pinned ruleset last changed. A PR
// cannot start a run of these events on main.
func hostedAuditHold(runs []hostedAuditRun, sha string, changed time.Time) string {
	var latest *hostedAuditRun
	for i, run := range runs {
		if run.Path != hostedAuditWorkflow || run.Branch != "main" || run.Status != "completed" ||
			!slices.Contains([]string{"push", "schedule", "workflow_dispatch"}, run.Event) {
			continue
		} else if latest == nil || cmp.Or(cmp.Compare(run.Number, latest.Number), cmp.Compare(run.Attempt, latest.Attempt)) > 0 {
			latest = &runs[i]
		}
	}
	switch {
	case latest == nil:
		return "no hosted-controls audit of main has completed"
	case latest.SHA != sha:
		return "the latest hosted-controls audit did not run on the head of main"
	case latest.Conclusion != "success":
		return "the latest hosted-controls audit of main did not pass"
	case !latest.Started.After(changed):
		return "no hosted-controls audit has run since a pinned ruleset changed"
	}
	return ""
}
