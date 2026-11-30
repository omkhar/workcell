package metadatautil

import "testing"

func bypassActor(actorType, mode string, id float64) any {
	entry := map[string]any{"actor_type": actorType, "bypass_mode": mode}
	if id != 0 {
		entry["actor_id"] = id
	}
	return entry
}

func bypassControls(review, status []any) hostedRulesetControls {
	return hostedRulesetControls{
		branchIntegrity:    map[string]any{"bypass_actors": []any{}},
		branchReview:       map[string]any{"name": "review", "bypass_actors": review},
		branchStatusChecks: map[string]any{"name": "status", "bypass_actors": status},
		tagRelease:         map[string]any{"name": "tags", "bypass_actors": []any{bypassActor("RepositoryRole", "always", 5)}},
	}
}

func TestVerifyHostedRulesetBypassesUpstreamRefreshApp(t *testing.T) {
	role := bypassActor("RepositoryRole", "pull_request", 5)
	app := bypassActor("Integration", "pull_request", 42)
	tests := []struct {
		name    string
		review  []any
		status  []any
		want    int
		wantErr bool
	}{
		{"no app", []any{role}, nil, 0, false},
		{"one app without pin", []any{role, app}, nil, 0, true},
		{"one app matching policy id", []any{app}, nil, 42, false},
		{"one app mismatching policy id", []any{app}, nil, 43, true},
		{"second app", []any{app, bypassActor("Integration", "pull_request", 43)}, nil, 42, true},
		{"wrong mode", []any{bypassActor("Integration", "always", 42)}, nil, 42, true},
		{"missing actor id", []any{bypassActor("Integration", "pull_request", 0)}, nil, 42, true},
		{"other actor type", []any{bypassActor("Team", "pull_request", 42)}, nil, 42, true},
		{"app on status ruleset", []any{role}, []any{app}, 42, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := verifyHostedRulesetBypasses(bypassControls(tt.review, tt.status), tt.want, "o/r")
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
	integrity := bypassControls([]any{role}, nil)
	integrity.branchIntegrity = map[string]any{"bypass_actors": []any{app}}
	if err := verifyHostedRulesetBypasses(integrity, 42, "o/r"); err == nil {
		t.Fatal("app on integrity ruleset must fail")
	}
}

func TestClassifyHostedRulesetsFlagsDuplicateDefaultBranchRulesets(t *testing.T) {
	rules := func(types ...string) map[string]any {
		var list []any
		for _, typ := range types {
			list = append(list, map[string]any{"type": typ})
		}
		return map[string]any{
			"target":     "branch",
			"conditions": map[string]any{"ref_name": map[string]any{"include": []any{"~DEFAULT_BRANCH"}}},
			"rules":      list,
		}
	}
	for _, kind := range []string{"pull_request", "required_status_checks"} {
		controls := classifyHostedRulesets([]map[string]any{rules(kind), rules(kind)})
		if controls.duplicate == "" {
			t.Fatalf("two %s rulesets must be flagged", kind)
		}
		if err := verifyHostedRulesetShape(controls, 42, "o/r"); err == nil {
			t.Fatalf("two %s rulesets must fail the shape check", kind)
		}
	}
	if controls := classifyHostedRulesets([]map[string]any{rules("pull_request", "required_status_checks")}); controls.duplicate != "" {
		t.Fatal("one ruleset holding both rule types is not a duplicate")
	}
}

func TestVerifyHostedRulesetBypassesRejectsMalformedActorLists(t *testing.T) {
	role := bypassActor("RepositoryRole", "pull_request", 5)
	for _, field := range []string{"branchIntegrity", "branchReview", "branchStatusChecks", "tagRelease"} {
		for name, bad := range map[string]any{"null": nil, "string": "x", "object": map[string]any{}, "entry": []any{"x"}, "no type": []any{map[string]any{}}, "numeric type": []any{map[string]any{"actor_type": 1}}} {
			controls := bypassControls([]any{role}, nil)
			ruleset := map[string]any{"name": field, "bypass_actors": bad}
			switch field {
			case "branchIntegrity":
				controls.branchIntegrity = ruleset
			case "branchReview":
				controls.branchReview = ruleset
			case "branchStatusChecks":
				controls.branchStatusChecks = ruleset
			case "tagRelease":
				controls.tagRelease = ruleset
			}
			if err := verifyHostedRulesetBypasses(controls, 0, "o/r"); err == nil {
				t.Fatalf("%s with malformed %s bypass_actors must fail", field, name)
			}
		}
	}
}

func TestUpstreamRefreshAppID(t *testing.T) {
	pol := func(v any) map[string]any {
		return map[string]any{"branch_review": map[string]any{"upstream_refresh_app_id": v}}
	}
	if id, err := UpstreamRefreshAppID(map[string]any{}); err != nil || id != 0 {
		t.Fatalf("unset = %d, %v", id, err)
	}
	if id, err := UpstreamRefreshAppID(pol(42)); err != nil || id != 42 {
		t.Fatalf("42 = %d, %v", id, err)
	}
	for _, bad := range []any{0, -1, "42", 1.5} {
		if _, err := UpstreamRefreshAppID(pol(bad)); err == nil {
			t.Fatalf("%v must be rejected", bad)
		}
	}
}

func TestHostedControlsBotMergeRulesets(t *testing.T) {
	const pattern = "refs/heads/codex/upstream-refresh-*"
	policy := func(include string, actors []any, ids ...any) map[string]any {
		return map[string]any{"bot_merge_rulesets": map[string]any{"w": map[string]any{"include": include, "ids": ids, "bypass_actors": actors}}}
	}
	actors := []any{"RepositoryRole:5", "Integration:5150266"}
	include := func(includes, excludes []any) func(map[string]any) {
		return func(r map[string]any) {
			r["conditions"] = map[string]any{"ref_name": map[string]any{"include": includes, "exclude": excludes}}
		}
	}
	for name, tc := range map[string]struct {
		edit   func(map[string]any)
		policy map[string]any
		ok     bool
	}{
		"passes a pinned ruleset":       {ok: true},
		"passes no pin":                 {policy: policy(pattern, actors), ok: true},
		"passes no table":               {policy: map[string]any{}, ok: true},
		"fails a ruleset not on GitHub": {policy: policy(pattern, actors, 8)},
		"fails a pin that is no number": {policy: policy(pattern, actors, "7")},
		"fails an empty include": {policy: policy("", actors, 7), edit: func(r map[string]any) {
			r["conditions"] = map[string]any{"ref_name": map[string]any{"include": []any{""}}}
		}},
		"fails an empty actor list":     {policy: policy(pattern, nil, 7), edit: func(r map[string]any) { r["bypass_actors"] = []any{} }},
		"fails an actor of no string":   {policy: policy(pattern, append([]any{5}, actors...), 7)},
		"fails a ruleset not enforced":  {edit: func(r map[string]any) { r["enforcement"] = "evaluate" }},
		"fails a tag ruleset":           {edit: func(r map[string]any) { r["target"] = "tag" }},
		"fails all branches":            {edit: include([]any{"refs/heads/**"}, nil)},
		"fails a wider include":         {edit: include([]any{"refs/heads/codex/*"}, nil)},
		"fails another casing":          {edit: include([]any{"refs/heads/Codex/upstream-refresh-*"}, nil)},
		"fails a trailing slash":        {edit: include([]any{pattern + "/"}, nil)},
		"fails a second include":        {edit: include([]any{pattern, "refs/heads/main"}, nil)},
		"fails an exclude":              {edit: include([]any{pattern}, []any{pattern + "a"})},
		"fails an empty exclude":        {edit: include([]any{pattern}, []any{""})},
		"fails an include of no string": {edit: include([]any{5}, nil)},
		"fails no conditions":           {edit: func(r map[string]any) { delete(r, "conditions") }},
		"fails a missing deletion rule": {edit: func(r map[string]any) { r["rules"] = r["rules"].([]any)[:2] }},
		"fails fetch and merge on update": {edit: func(r map[string]any) {
			r["rules"].([]any)[1].(map[string]any)["parameters"] = map[string]any{"update_allows_fetch_and_merge": true}
		}},
		"fails an extra bypass actor": {edit: func(r map[string]any) {
			r["bypass_actors"] = append(r["bypass_actors"].([]any), bypassActor("Team", "always", 9))
		}},
		"fails a missing bypass actor":  {edit: func(r map[string]any) { r["bypass_actors"] = r["bypass_actors"].([]any)[:1] }},
		"fails another actor type":      {edit: func(r map[string]any) { r["bypass_actors"].([]any)[0] = bypassActor("Team", "always", 5150266) }},
		"fails a hidden bypass list":    {edit: func(r map[string]any) { delete(r, "bypass_actors") }},
		"fails a malformed bypass list": {edit: func(r map[string]any) { r["bypass_actors"] = "x" }},
	} {
		t.Run(name, func(t *testing.T) {
			ruleset := map[string]any{"id": float64(7), "enforcement": "active", "target": "branch",
				"conditions":    map[string]any{"ref_name": map[string]any{"include": []any{pattern}, "exclude": []any{}}},
				"rules":         []any{map[string]any{"type": "creation"}, map[string]any{"type": "update", "parameters": map[string]any{"update_allows_fetch_and_merge": false}}, map[string]any{"type": "deletion"}},
				"bypass_actors": []any{bypassActor("Integration", "always", 5150266), bypassActor("RepositoryRole", "always", 5)}}
			if tc.edit != nil {
				tc.edit(ruleset)
			}
			if tc.policy == nil {
				tc.policy = policy(pattern, actors, 7)
			}
			if err := verifyBotMergeRulesets([]any{"x", map[string]any{"id": float64(6)}, ruleset}, tc.policy, "o/r"); (err == nil) != tc.ok {
				t.Fatalf("verifyBotMergeRulesets() = %v, want ok %v", err, tc.ok)
			}
		})
	}
}
