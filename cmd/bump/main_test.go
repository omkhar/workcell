// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/omkhar/workcell/v2/internal/bump"
	"github.com/omkhar/workcell/v2/internal/pins"
)

var (
	now   = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	head  = strings.Repeat("ab", 20)
	token = "tok-do-not-print"
)

// drip is an upstream body sent one byte at a time after the headers, for ten seconds, far past the planning time of a pin.
const drip = "\x00drip"

type reply struct {
	status     int
	body, link string   // link: a Link header; {api} stands for the stand-in's URL
	later      []string // the bodies of the second read on; the last one repeats
	slow       bool     // answer after the client gave up
}

type call struct{ method, uri, body string }

func (c call) String() string { return c.method + " " + c.uri }

// standIn is GitHub's REST API for repository o/r: routes keyed "METHOD /uri". A write that has no route answers 201 and pull request number 7.
type standIn struct {
	mu     sync.Mutex
	routes map[string]reply
	calls  []call
}

func (s *standIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	key := r.Method + " " + r.URL.RequestURI()
	s.mu.Lock()
	n := s.count(key) // the earlier reads of the route
	s.calls = append(s.calls, call{r.Method, r.URL.RequestURI(), string(b)})
	rp, ok := s.routes[key]
	s.mu.Unlock()
	switch {
	case !ok && r.Method != http.MethodGet:
		rp = reply{status: 201, body: `{"number": 7}`}
	case !ok:
		rp = reply{status: 404, body: `{"message": "Not Found"}`}
	case n > 0 && len(rp.later) > 0:
		rp.body = rp.later[min(n, len(rp.later))-1]
	}
	time.Sleep(map[bool]time.Duration{true: time.Second}[rp.slow])
	if rp.link != "" {
		w.Header().Set("Link", strings.ReplaceAll(rp.link, "{api}", "http://"+r.Host))
	}
	w.WriteHeader(max(rp.status, 200))
	io.WriteString(w, rp.body)
}

// writes lists every request that is not a GET; reads counts the requests of one route, "METHOD /uri".
func (s *standIn) writes() []call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(s.calls), func(c call) bool { return c.method == http.MethodGet })
}

func (s *standIn) reads(key string) int { s.mu.Lock(); defer s.mu.Unlock(); return s.count(key) }

func (s *standIn) count(key string) int {
	return len(slices.DeleteFunc(slices.Clone(s.calls), func(c call) bool { return c.method+" "+c.uri != key }))
}

type fixture struct {
	pins     []pins.Pin
	extra    map[string]string // more files in the pins directory
	upstream map[string]string // path to body; "/osv" answers the advisory query
	routes   map[string]reply
	args     []string      // more flags
	wait     time.Duration // Tool.Wait
	now      time.Time     // Tool.Now; zero: now
}

// release records a vendor-manifest release of name under /name; a wrong digest publishes a checksum that is not the artifact's.
func release(f *fixture, name, version string, built time.Time, wrongDigest bool) {
	art := "artifact of " + name + " " + version
	sum := sha256.Sum256([]byte(cmp.Or(map[bool]string{true: "something else"}[wrongDigest], art)))
	root := "/" + name + "/"
	f.upstream[root+"latest"] = version + "\n"
	f.upstream[root+version+"/manifest.json"] = fmt.Sprintf(`{"version":%q,"buildDate":%q,"platforms":{"linux-x64":{"checksum":%q,"binary":%q}}}`, version, built.Format(time.RFC3339), hex.EncodeToString(sum[:]), name)
	f.upstream[root+version+"/linux-x64/"+name] = art
}

func pin(name string, class pins.Class, version string) pins.Pin {
	return pins.Pin{Name: name, Class: class, Source: pins.VendorManifest, Assets: map[string]string{"amd64": "linux-x64"}, Release: pins.Release{Version: version, Artifacts: map[string]pins.Artifact{"amd64": {SHA256: strings.Repeat("0", 64)}}}}
}

func pullJSON(n int, ref, repo string, fork bool, changed int, labels ...string) string {
	ls := []map[string]string{}
	for _, l := range labels {
		ls = append(ls, map[string]string{"name": l})
	}
	b, _ := json.Marshal(map[string]any{"number": n, "changed_files": changed, "labels": ls, "base": map[string]string{"ref": "main"}, "head": map[string]any{"ref": ref, "sha": head, "repo": map[string]any{"full_name": repo, "fork": fork}}})
	return string(b)
}

// dayPRs lists the pull requests, merged or not, of the branch of the day of a class, bump/class-YYYYMMDD (B13).
func dayPRs(class string, at time.Time) string {
	return "GET /repos/o/r/pulls?state=all&base=main&head=o:bump/" + class + at.Format("-20060102") + "&per_page=100"
}

// proposed records this day's pull request of the class, number 7, merged: a run opens nothing for the class (B13).
func proposed(f *fixture, class string, at time.Time) {
	pr := pullJSON(7, "bump/"+class+at.Format("-20060102"), "o/r", false, 1)
	f.routes[dayPRs(class, at)] = reply{body: "[" + strings.Replace(pr, `"number":7`, `"merged_at":"2026-11-20T12:30:00Z","number":7,"state":"closed"`, 1) + "]"}
}

func checks(runs ...string) string {
	return fmt.Sprintf(`{"total_count": %d, "check_runs": [%s]}`, len(runs), strings.Join(runs, ","))
}

func checkRun(name, status, conclusion string) string {
	return fmt.Sprintf(`{"name":%q,"status":%q,"conclusion":%q,"head_sha":%q}`, name, status, conclusion, head)
}

const (
	listPRs  = "GET /repos/o/r/pulls?state=open&base=main&per_page=100"
	files5   = "GET /repos/o/r/pulls/5/files?per_page=100"
	files7   = "GET /repos/o/r/pulls/7/files?per_page=100"
	checks5  = "GET /repos/o/r/commits/" + "abababababababababababababababababababab" + "/check-runs?per_page=100" // the head of every pull request
	merge5   = "PUT /repos/o/r/pulls/5/merge"
	compare  = "GET /repos/o/r/compare/main...abababababababababababababababababababab?per_page=1" // the head of every pull request against main
	rowPatch = `[{"filename":"pins/tool.json","status":"modified","patch":"@@ -16 +16 @@\n-  \"Version\": \"1.2.0\",\n+  \"Version\": \"1.3.0\","}]`
)

var green = checks(checkRun("gate", "completed", "success"), checkRun("guard", "completed", "success"))
var running = checks(checkRun("gate", "in_progress", ""), checkRun("guard", "completed", "success"))
var turnsGreen = reply{body: running, later: []string{running, green}} // green from the third read on
var red = reply{body: checks(checkRun("gate", "completed", "failure"))}

// open records open bump pull request 5 of the class with the labels, one row changed and a green gate, and then the routes.
func open(class string, routes map[string]reply, labels ...string) func(*fixture) {
	return func(f *fixture) {
		pr := pullJSON(5, "bump/"+class+"-20261119", "o/r", false, 1, labels...)
		f.routes[listPRs], f.routes["GET /repos/o/r/pulls/5"], f.routes[files5], f.routes[checks5] = reply{body: "[" + pr + "]"}, reply{body: pr}, reply{body: rowPatch}, reply{body: green}
		maps.Copy(f.routes, routes)
	}
}

// opened keeps the last row only, sets the wait, and records pull request 7, the one a run opens, on this day's branch of the class: one row changed, the labels, the check runs of its head.
func opened(f *fixture, wait time.Duration, class string, runs reply, labels ...string) {
	f.pins, f.wait, f.routes["GET /repos/o/r/pulls/7"], f.routes[files7], f.routes[checks5] = f.pins[len(f.pins)-1:], wait, reply{body: pullJSON(7, "bump/"+class+"-20261120", "o/r", false, 1, labels...)}, reply{body: rowPatch}, runs
}

// advised records an OSV advisory on p's npm package, fixed in the version built then, and makes p the only row.
func advised(f *fixture, p pins.Pin, fixed string, built time.Time) {
	p.Package = pins.Package{Ecosystem: "npm", Name: p.Name}
	f.pins = []pins.Pin{p}
	release(f, p.Name, fixed, built, false)
	f.upstream["/osv"] = fmt.Sprintf(`{"vulns":[{"id":"GHSA-1","affected":[{"package":{"ecosystem":"npm","name":%q},"ranges":[{"type":"SEMVER","events":[{"introduced":"0"},{"fixed":%q}]}]}]}]}`, p.Name, fixed)
}

func w(method, uri string) call { return call{method: method, uri: uri} }

var openGuestPR = []call{w("POST", "/repos/o/r/git/refs"), w("PUT", "/repos/o/r/contents/pins/tool.json"), w("POST", "/repos/o/r/pulls")}
var openTrustedPR = []call{w("POST", "/repos/o/r/git/refs"), w("PUT", "/repos/o/r/contents/pins/kit.json"), w("POST", "/repos/o/r/pulls")}
var mergeOnce = []call{w("PUT", "/repos/o/r/pulls/5/merge")}

type runCase struct {
	name   string
	dry    bool
	edit   func(*fixture)
	code   int
	out    []string // lines the output holds
	writes []call   // every write, in order, compared by method and URI
	check  func(*testing.T, *standIn)
}

// polled asserts that the check runs of the head were read lo to hi times.
func polled(lo, hi int) func(*testing.T, *standIn) {
	return func(t *testing.T, api *standIn) {
		if n := api.reads(checks5); n < lo || n > hi {
			t.Errorf("check runs read %d times, want %d to %d", n, lo, hi)
		}
	}
}

// datedKit makes the first pin an OCI image with dated tags, as pins/debian.json is.
func datedKit(f *fixture) {
	f.pins[0].Source, f.pins[0].Assets, f.pins[0].TagPrefix, f.pins[0].TagSuffix, f.pins[0].Version = pins.OCI, nil, "trixie-", "-slim", "trixie-20261027-slim"
	m := `{"manifests":[{"annotations":{"org.opencontainers.image.created":"2026-11-01T00:00:00Z"}}]}`
	f.upstream["/kit/tags/list"] = `{"name":"library/kit","tags":["13.1","trixie-20261020-slim","trixie-20261027-slim","trixie-20261104-slim"]}`
	f.upstream["/kit/manifests/trixie-20261104-slim"], f.upstream[fmt.Sprintf("/kit/manifests/sha256:%x", sha256.Sum256([]byte(m)))] = m, m
}

func TestRun(t *testing.T) {
	cases := []runCase{
		{name: "dry run plans, posts nothing", dry: true, code: 0, out: []string{"dry-run: nothing is posted or written", "kit trusted 2.0.0 2.1.0 eligible", "tool guest 1.2.0 1.3.0 eligible", "would open pull request: guest", "would open pull request: trusted"}},
		{name: "an upstream that answers an error: the plan line, and its status alone", dry: true, code: 0, edit: func(f *fixture) { delete(f.upstream, "/tool/latest") }, out: []string{"source-error: status 404", "tool guest 1.2.0 none source-error"}},
		{name: "dated OCI tags: a missing manifest skips the tag, the plan has a verdict", dry: true, code: 0, out: []string{"kit trusted trixie-20261027-slim trixie-20261104-slim eligible"}, edit: datedKit},
		{name: "one pull request per class", code: 0, out: []string{"opened pull request: guest 7", "opened pull request: trusted 7"}, writes: slices.Concat(openGuestPR, openTrustedPR), check: checkOpened},
		{name: "guest already open and green: merged once with the checked head, no second guest pull request", code: 0, edit: open("guest", nil), out: []string{"merged: 5", "already open: guest", "opened pull request: trusted 7"}, writes: slices.Concat(mergeOnce, openTrustedPR),
			check: func(t *testing.T, api *standIn) {
				if b := api.writes()[0].body; !strings.Contains(b, `"sha":"`+head+`"`) || !strings.Contains(b, `"merge_method":"squash"`) {
					t.Errorf("merge body %s", b)
				}
			}},
		// Main takes only a head up to date with it (a strict required check): a green head behind it is closed, so a merge never fails at 405 and stops every later run.
		{name: "guest open and green, behind main: closed, a fresh guest pull request opened", code: 0, edit: open("guest", map[string]reply{compare: {body: `{"behind_by":2}`}}), out: []string{"closed: 5", "opened pull request: guest 7"}, writes: slices.Concat([]call{w("PATCH", "/repos/o/r/pulls/5")}, openGuestPR, openTrustedPR)},
		{name: "dry run: would close the green pull request behind main", dry: true, code: 0, edit: open("guest", map[string]reply{compare: {body: `{"behind_by":2}`}}), out: []string{"would close: 5", "would open pull request: guest"}},
		{name: "the compare with main fails: stopped, no merge", code: 1, edit: open("guest", map[string]reply{compare: {status: 500}})},
		{name: "dry run: would merge the green pull request", dry: true, code: 0, edit: open("guest", nil), out: []string{"would merge: 5", "already open: guest"}},
		{name: "a changed path outside pins is refused, never merged", code: 2, edit: open("guest", map[string]reply{"GET /repos/o/r/pulls/5": {body: pullJSON(5, "bump/guest-20261119", "o/r", false, 2)}, files5: {body: `[{"filename":"pins/tool.json","status":"modified","patch":"@@ -1 +1 @@\n+x"},{"filename":".github/workflows/ci.yml","status":"modified","patch":"@@ -1 +1 @@\n+x"}]`}})},
		{name: "page two of the changed files leaves pins: refused", code: 2, edit: open("guest", map[string]reply{"GET /repos/o/r/pulls/5": {body: pullJSON(5, "bump/guest-20261119", "o/r", false, 2)},
			files5: {body: rowPatch, link: `<{api}/repos/o/r/pulls/5/files?per_page=100&page=2>; rel="next"`}, strings.TrimSuffix(files5, "100") + "100&page=2": {body: `[{"filename":".github/x","status":"added","patch":"@@ -0,0 +1 @@\n+{"}]`}})},
		{name: "page two of the changed files fails: stopped", code: 1, edit: open("guest", map[string]reply{files5: {body: rowPatch, link: `<{api}/repos/o/r/pulls/5/files?per_page=100&page=2>; rel="next"`}, strings.TrimSuffix(files5, "100") + "100&page=2": {status: 500}})},
		{name: "changed_files above the listed entries: refused", code: 2, edit: open("guest", map[string]reply{"GET /repos/o/r/pulls/5": {body: pullJSON(5, "bump/guest-20261119", "o/r", false, 3)}})},
		{name: "the merge waits for a green gate", code: 0, out: []string{"waits for gate: 5", "already open: guest"}, writes: openTrustedPR, edit: open("guest", map[string]reply{checks5: {body: running}})},
		{name: "only gate-macos is green: no merge", code: 0, out: []string{"waits for gate: 5"}, writes: openTrustedPR, edit: open("guest", map[string]reply{checks5: {body: checks(checkRun("gate-macos", "completed", "success"))}})},
		{name: "the merge answers 409: stopped after one call", code: 1, writes: mergeOnce, edit: open("guest", map[string]reply{merge5: {status: 409, body: `{"message":"Head branch was modified"}`}})},
		{name: "the merge answers 405: stopped after one call", code: 1, writes: mergeOnce, edit: open("guest", map[string]reply{merge5: {status: 405}})},
		{name: "a guest security pull request merges once the gate is green", code: 0, out: []string{"merged: 5"}, writes: slices.Concat(mergeOnce, openTrustedPR), edit: open("guest", map[string]reply{"GET /repos/o/r/pulls/5": {body: pullJSON(5, "bump/guest-20261119", "o/r", false, 1, "security")}})},
		{name: "a trusted security pull request is never merged by the tool", code: 0, out: []string{"waits for the maintainer: 5", "already open: trusted"}, writes: openGuestPR, edit: open("trusted", nil, "security")},
		{name: "a trusted security note in the body without the label: never merged", code: 0, out: []string{"waits for the maintainer: 5"}, writes: openGuestPR, edit: open("trusted", map[string]reply{"GET /repos/o/r/pulls/5": {body: strings.Replace(pullJSON(5, "bump/trusted-20261119", "o/r", false, 1), `"number":5`, `"body":"- x: 1.0.0 to 1.1.0, age 1h, security: an advisory affects the pinned version and this release fixes it\n","number":5`, 1)}})},
		{name: "a fork's bump branch is neither merged nor counted", code: 0, writes: slices.Concat(openGuestPR, openTrustedPR), edit: open("guest", map[string]reply{listPRs: {body: "[" + pullJSON(5, "bump/guest-20261119", "evil/r", true, 1) + "]"}})},
		{name: "list pull requests fails: stopped, nothing opened", code: 1, edit: func(f *fixture) { f.routes[listPRs] = reply{status: 500} }},
		{name: "list pull requests answers HTML: stopped", code: 1, edit: func(f *fixture) { f.routes[listPRs] = reply{body: "<html>hi</html>"} }},
		{name: "list pull requests times out: stopped", code: 1, edit: func(f *fixture) { f.routes[listPRs] = reply{slow: true, body: "[]"} }},
		{name: "check runs fail: stopped, no merge", code: 1, edit: open("guest", map[string]reply{checks5: {status: 500}})},
		{name: "verification fails: one issue, no pull request, no older release", code: 0, out: []string{"tool guest 1.2.0 1.3.0 verify-failed", "opened issue: tool"}, writes: []call{w("POST", "/repos/o/r/issues")},
			edit: func(f *fixture) { f.pins = f.pins[1:]; release(f, "tool", "1.3.0", now.Add(-120*time.Hour), true) }},
		{name: "verification fails, its issue is open: no second issue", code: 0, writes: nil, edit: func(f *fixture) {
			f.pins = f.pins[1:]
			release(f, "tool", "1.3.0", now.Add(-120*time.Hour), true)
			f.routes["GET /repos/o/r/issues?state=open&per_page=100"] = reply{body: `[{"title":"bump: verification failed: tool"}]`}
		}},
		{name: "dry run: would open issue", dry: true, code: 0, out: []string{"would open issue: tool"}, edit: func(f *fixture) { f.pins = f.pins[1:]; release(f, "tool", "1.3.0", now.Add(-120*time.Hour), true) }},
		{name: "the newest release is the pinned one: no change", code: 0, out: []string{"tool guest 1.3.0 none backwards"}, edit: func(f *fixture) { f.pins = f.pins[1:]; f.pins[0].Version = "1.3.0" }},
		{name: "trusted with an advisory opens at once, labelled security", code: 0, out: []string{"kit trusted 2.0.0 2.1.0 eligible", "opened pull request: trusted 7"}, writes: slices.Concat(openTrustedPR, []call{w("POST", "/repos/o/r/issues/7/labels")}), check: securityNote(true),
			edit: func(f *fixture) { advised(f, f.pins[0], "2.1.0", now.Add(-time.Hour)) }},
		{name: "guest with an advisory, released 6 hours ago: no pull request", code: 0, out: []string{"tool guest 1.2.0 none cool-off"}, edit: func(f *fixture) { advised(f, f.pins[1], "1.3.0", now.Add(-6*time.Hour)) }},
		{name: "guest with an advisory, past its cool-off: no security note, no label", code: 0, out: []string{"tool guest 1.2.0 1.3.0 eligible", "opened pull request: guest 7"},
			writes: openGuestPR, check: securityNote(false), edit: func(f *fixture) { advised(f, f.pins[1], "1.3.0", now.Add(-120*time.Hour)) }},
		{name: "one upstream drips its artifact: that pin fails, the next is planned", code: 0, out: []string{"kit trusted 2.0.0 2.1.0 verify-failed", "tool guest 1.2.0 1.3.0 eligible", "opened issue: kit", "opened pull request: guest 7"},
			writes: slices.Concat([]call{w("POST", "/repos/o/r/issues")}, openGuestPR), edit: func(f *fixture) { f.upstream["/kit/2.1.0/linux-x64/kit"] = drip }},
		{name: "a case twin of a row", code: 2, edit: func(f *fixture) { f.extra["Tool.json"] = string(bump.Row(pin("Tool", pins.Guest, "1.0.0"))) }},
		{name: "a file outside the name grammar", code: 2, edit: func(f *fixture) { f.extra[".x.json"] = "{}" }},
		{name: "a file that is not a row", code: 2, edit: func(f *fixture) { f.extra["notes.txt"] = "x" }},
		{name: "a Go file beside the rows is skipped", code: 0, writes: slices.Concat(openGuestPR, openTrustedPR), edit: func(f *fixture) { f.extra["pins_test.go"] = "x" }},
		{name: "class Guest", code: 2, edit: func(f *fixture) { f.pins[1].Class = "Guest" }},
		{name: "class empty", code: 2, edit: func(f *fixture) { f.pins[1].Class = "" }},
		// B-837: the run that opens a pull request waits for its gate and merges it (P7), within a bound (Tool.Wait).
		{name: "the run that opened the guest pull request merges it once its gate turns green", code: 0, out: []string{"opened pull request: guest 7", "merged: 7"},
			writes: slices.Concat(openGuestPR, []call{w("PUT", "/repos/o/r/pulls/7/merge")}), edit: func(f *fixture) { opened(f, time.Second, "guest", turnsGreen) },
			check: func(t *testing.T, api *standIn) {
				if n, b := api.reads(checks5), api.writes()[3].body; n != 3 || !strings.Contains(b, `"sha":"`+head+`"`) {
					t.Errorf("check runs read %d times, want 3; merge body %s", n, b)
				}
			}},
		{name: "the gate stays unfinished for the whole bound: left open, exit 0", code: 0, out: []string{"opened pull request: guest 7"}, writes: openGuestPR, check: polled(10, 1000), edit: func(f *fixture) { opened(f, time.Second, "guest", reply{body: running}) }},
		{name: "the gate is red for the whole bound: left open, exit 0", code: 0, writes: openGuestPR, check: polled(10, 1000), edit: func(f *fixture) { opened(f, time.Second, "guest", red) }},
		{name: "the check runs of the pull request it opened fail: stopped", code: 1, writes: openGuestPR, edit: func(f *fixture) { opened(f, time.Second, "guest", reply{status: 500}) }},
		{name: "a trusted security pull request it opened waits for the maintainer, not for the bound (B4)", code: 0, out: []string{"waits for the maintainer: 7"}, check: polled(1, 1),
			writes: slices.Concat(openTrustedPR, []call{w("POST", "/repos/o/r/issues/7/labels")}), edit: func(f *fixture) {
				advised(f, f.pins[0], "2.1.0", now.Add(-time.Hour))
				opened(f, 8*time.Second, "trusted", reply{body: green}, "security")
			}},
		{name: "this day's trusted pull request is there (B13): nothing opened for trusted, exit 0", code: 0, writes: openGuestPR, out: []string{"already proposed today: trusted bump/trusted-20261120"}, edit: func(f *fixture) { proposed(f, "trusted", now) }},
		{name: "this day's guest pull request is there, merged or not: nothing opened, exit 0", code: 0, check: polled(0, 0), out: []string{"already proposed today: guest bump/guest-20261120"}, edit: func(f *fixture) { f.pins = f.pins[1:]; proposed(f, "guest", now) }},
		{name: "dry run with a wait: nothing to wait for", dry: true, code: 0, out: []string{"would open pull request: guest"}, check: polled(0, 0), edit: func(f *fixture) { f.wait = 8 * time.Second }},
	}
	for _, name := range []string{"../.github/workflows/x", "pins/../x", "/etc/x", `..\x`, "a/b", ".x", "", "x\x00", "x\ny", "UP", strings.Repeat("a", 65)} {
		cases = append(cases, runCase{name: "pin name " + name, code: 2, edit: func(f *fixture) { f.extra["x.json"] = string(bump.Row(pin(name, pins.Guest, "1.0.0"))) }})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := baseFixture()
			if tc.edit != nil {
				tc.edit(&f)
			}
			start := time.Now()
			out, code, api, before, after := runFixture(t, f, tc.dry)
			if lines := strings.Split(out, "\n"); code != tc.code || time.Since(start) > 6*time.Second || slices.ContainsFunc(tc.out, func(l string) bool { return !slices.Contains(lines, l) }) {
				t.Errorf("exit %d, want %d, after %v; output lacks one of %q:\n%s", code, tc.code, time.Since(start), tc.out, out)
			}
			if slices.ContainsFunc([]string{token, "http", "artifact of", "GHSA", "Not Found", "modified"}, func(bad string) bool { return strings.Contains(out, bad) }) {
				t.Errorf("output holds the token, a URL or upstream text:\n%s", out)
			}
			if tc.dry {
				again, _, _, _, _ := runFixture(t, f, true)
				if again != out || strings.Contains(out, "opened") || strings.Contains(out, "merged") || strings.Contains(out, "created") {
					t.Errorf("a second dry run printed another plan, or the plan claims a write:\n%s\n%s", out, again)
				}
			}
			if ws := api.writes(); !slices.EqualFunc(ws, tc.writes, func(a, b call) bool { return a.String() == b.String() }) || !maps.Equal(before, after) {
				t.Errorf("writes %v, want %v; the pins directory unchanged: %v", ws, tc.writes, maps.Equal(before, after))
			} else if tc.check != nil {
				tc.check(t, api)
			}
		})
	}
}

// baseFixture is trusted kit at 2.0.0 and guest tool at 1.2.0, each with a newer release upstream.
func baseFixture() fixture {
	f := fixture{pins: []pins.Pin{pin("kit", pins.Trusted, "2.0.0"), pin("tool", pins.Guest, "1.2.0")},
		extra: map[string]string{}, upstream: map[string]string{"/osv": `{"vulns":[]}`},
		routes: map[string]reply{listPRs: {body: "[]"}, dayPRs("guest", now): {body: "[]"}, dayPRs("trusted", now): {body: "[]"}, "GET /repos/o/r/git/ref/heads/main": {body: `{"object":{"sha":"` + head + `"}}`}, "GET /repos/o/r/issues?state=open&per_page=100": {body: "[]"}, compare: {body: `{"behind_by":0}`}}}
	release(&f, "kit", "2.1.0", now.Add(-19*24*time.Hour), false)
	release(&f, "tool", "1.3.0", now.Add(-120*time.Hour), false)
	return f
}

// TestNewest: the freshness report, the guest rows rewritten at the newest stable release, the P7 line and the verification exit.
func TestNewest(t *testing.T) {
	tool := func(f *fixture) { f.pins = f.pins[1:] }
	stale := "tool guest 1.2.0 1.3.0 1.3.0 72h0m0s eligible"
	missed, failed := "P7 missed: tool", "bump: stopped: verification failed: tool"
	cases := []struct {
		name string
		edit func(*fixture)
		code int
		out  []string          // lines the output holds
		rows map[string]string // every file left in the pins directory, and its version
	}{
		{"pinned is the newest", func(f *fixture) { tool(f); f.pins[0].Version = "1.3.0" }, 0, []string{"tool guest 1.3.0 none none 0s backwards"}, map[string]string{"tool.json": "1.3.0"}},
		{"past cool-off plus slack: lag and P7 line printed, exit 0, row rewritten", tool, 0, []string{stale, missed}, map[string]string{"tool.json": "1.3.0"}},
		{"two eligible releases: lag counts from the oldest, unrounded", func(f *fixture) { // P7 missed by 29 minutes
			tool(f)
			f.args = append(f.args, "-dry-run")
			f.pins[0].Source, f.pins[0].Assets = pins.GitHubReleases, map[string]string{"amd64": "tool"}
			rel := `{"tag_name":%q,"created_at":%[2]q,"published_at":%[2]q,"assets":[{"name":"tool","browser_download_url":"{up}/dl","digest":"sha256:%x"}]}`
			sum := sha256.Sum256([]byte("artifact"))
			f.upstream["/tool"] = "[" + fmt.Sprintf(rel, "1.4.0", now.Add(-49*time.Hour).Format(time.RFC3339), sum) + "," +
				fmt.Sprintf(rel, "1.3.0", now.Add(-72*time.Hour-29*time.Minute).Format(time.RFC3339), sum) + "]"
			f.upstream["/dl"] = "artifact"
		}, 0, []string{"tool guest 1.2.0 1.4.0 1.4.0 24h0m0s eligible", missed}, map[string]string{"tool.json": "1.2.0"}},
		{"dry run writes nothing", func(f *fixture) { tool(f); f.args = append(f.args, "-dry-run") }, 0, []string{stale, missed}, map[string]string{"tool.json": "1.2.0"}},
		{"still cooling off: rewritten", func(f *fixture) { tool(f); release(f, "tool", "1.3.0", now.Add(-6*time.Hour), false) }, 0, []string{"tool guest 1.2.0 none 1.3.0 0s cool-off"}, map[string]string{"tool.json": "1.3.0"}},
		{"trusted is reported, never written", func(f *fixture) { f.pins = f.pins[:1]; release(f, "kit", "2.1.0", now.Add(-8*24*time.Hour), false) }, 0, []string{"kit trusted 2.0.0 2.1.0 2.1.0 24h0m0s eligible"}, map[string]string{"kit.json": "2.0.0"}},
		{"source error is reported", func(f *fixture) { tool(f); delete(f.upstream, "/tool/latest") }, 0, []string{"tool guest 1.2.0 none none 0s source-error", "source-error: status 404"}, map[string]string{"tool.json": "1.2.0"}},
		{"dated OCI tags: the registry wants an OCI Accept, the digest is verified", func(f *fixture) { f.pins = f.pins[:1]; datedKit(f) }, 0, []string{"kit trusted trixie-20261027-slim trixie-20261104-slim trixie-20261104-slim 300h0m0s eligible"}, map[string]string{"kit.json": "trixie-20261027-slim"}},
		{"verification fails: exit 1, nothing written", func(f *fixture) { tool(f); release(f, "tool", "1.3.0", now.Add(-120*time.Hour), true) }, 1,
			[]string{"tool guest 1.2.0 1.3.0 1.3.0 0s verify-failed", failed, "verify-failed: pin \"tool\" amd64: the published digest is not the sha256 of the download"}, map[string]string{"tool.json": "1.2.0"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := baseFixture()
			f.args = []string{"-newest"}
			tc.edit(&f)
			out, code, _, before, after := runFixture(t, f, false)
			if lines := strings.Split(out, "\n"); code != tc.code || slices.ContainsFunc(tc.out, func(l string) bool { return !slices.Contains(lines, l) }) {
				t.Errorf("exit %d, want %d; output lacks %q:\n%s", code, tc.code, tc.out, out)
			}
			got := map[string]string{}
			for name, text := range after {
				var p pins.Pin
				if err := json.Unmarshal([]byte(text), &p); err != nil {
					t.Fatal(err)
				}
				got[name] = p.Version
				sum := sha256.Sum256([]byte("artifact of tool 1.3.0"))
				if text != before[name] && (!p.Released.Equal(now) || p.Previous.Version != "1.2.0" || p.Artifacts["amd64"].SHA256 != hex.EncodeToString(sum[:]) ||
					!strings.HasSuffix(p.Artifacts["amd64"].URL, "/tool/1.3.0/linux-x64/tool")) {
					t.Errorf("rewritten row %s", text)
				}
			}
			if !maps.Equal(got, tc.rows) {
				t.Errorf("rows %v, want %v", got, tc.rows)
			}
		})
	}
}

// fields decodes the JSON object of strings a write carried.
func fields(t *testing.T, c call) map[string]string {
	var m map[string]string
	if err := json.Unmarshal([]byte(c.body), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// securityNote checks whether the body of the pull request, the third write, holds the security note.
func securityNote(want bool) func(*testing.T, *standIn) {
	return func(t *testing.T, api *standIn) {
		if pr := fields(t, api.writes()[2]); strings.Contains(pr["body"], "security") != want {
			t.Errorf("security note, want %v: %q", want, pr["body"])
		}
	}
}

// checkOpened checks the branch, the row and the pull request of the guest class.
func checkOpened(t *testing.T, api *standIn) {
	ref, put, pr := fields(t, api.writes()[0]), fields(t, api.writes()[1]), fields(t, api.writes()[2])
	if ref["ref"] != "refs/heads/bump/guest-20261120" || ref["sha"] != head || put["branch"] != "bump/guest-20261120" || pr["head"] != "bump/guest-20261120" {
		t.Errorf("branch: %v %v %v", ref, put, pr)
	}
	raw, _ := base64.StdEncoding.DecodeString(put["content"])
	var row pins.Pin
	if err := json.Unmarshal(raw, &row); err != nil || !bytes.Equal(bump.Row(row), raw) {
		t.Fatalf("row does not round-trip: %v", err)
	}
	sum := sha256.Sum256([]byte("artifact of tool 1.3.0"))
	if row.Version != "1.3.0" || row.Previous == nil || row.Previous.Version != "1.2.0" || row.Artifacts["amd64"].SHA256 != hex.EncodeToString(sum[:]) ||
		!row.Released.Equal(now) {
		t.Errorf("row %+v", row)
	}
	if put["message"] != "bump: tool 1.2.0 to 1.3.0" || pr["title"] != "bump: guest pins" || pr["base"] != "main" ||
		pr["body"] != "- tool: 1.2.0 to 1.3.0, age 120h\n  - amd64 sha256 "+hex.EncodeToString(sum[:])+"\n" {
		t.Errorf("text: %q %v", put["message"], pr)
	}
}

// runFixture writes the pins directory, starts the recorded upstream and the stand-in, and runs the command; it returns the output and the directory's files before and after.
func runFixture(t *testing.T, f fixture, dry bool) (string, int, *standIn, map[string]string, map[string]string) {
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := f.upstream[r.URL.Path]
		switch {
		case !ok || strings.Contains(r.URL.Path, "/manifests/") && !strings.Contains(r.Header.Get("Accept"), "vnd.oci."): // 404, like mirror.gcr.io
			http.NotFound(w, r)
		case body == drip:
			for range 200 {
				io.WriteString(w, "x")
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
					return
				case <-time.After(50 * time.Millisecond):
				}
			}
		default:
			io.WriteString(w, strings.ReplaceAll(body, "{up}", "https://"+r.Host))
		}
	}))
	api := &standIn{routes: f.routes}
	gh := httptest.NewServer(api)
	t.Cleanup(func() { up.Close(); gh.Close() })

	dir := t.TempDir()
	for _, p := range f.pins {
		p.Locator = up.URL + "/" + p.Name
		f.extra[p.Name+".json"] = string(bump.Row(p))
	}
	for name, body := range f.extra {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	before := snapshot(t, dir)
	var out, stderr bytes.Buffer
	tool := bump.Tool{Pins: dir, Upstream: up.Client(), OSV: up.URL + "/osv", PinTime: 2 * time.Second, Now: cmp.Or(f.now, now), Wait: f.wait, Out: &out, GitHub: bump.GitHub{Client: &http.Client{Timeout: 300 * time.Millisecond}}}
	args := slices.Concat([]string{"-api", gh.URL, "-repo", "o/r"}, f.args, map[bool][]string{true: {"-dry-run"}}[dry])
	code := run(context.Background(), args, func(k string) string { return map[string]string{"GITHUB_TOKEN": token}[k] }, tool, &stderr)
	if strings.Contains(stderr.String(), token) {
		t.Error("stderr holds the token")
	}
	return out.String() + stderr.String(), code, api, before, snapshot(t, dir)
}

func snapshot(t *testing.T, dir string) map[string]string {
	m := map[string]string{}
	names, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		m[filepath.Base(n)] = string(b)
	}
	return m
}

// TestWeek: seven daily runs against an upstream that ships a guest release every day, each eligible a minute before a run (B3); a real merge moves the row on main,
// so the test applies the row of each merged pull request. A gate is green from the second read on, or at once the day after. The parent merges a run late (48 h).
// A second run on each day, with the merged row and a newer eligible release, finds the day's pull request and opens nothing (B13).
func TestWeek(t *testing.T) {
	f := baseFixture()
	f.pins[1].Version = "1.0.0"
	open, pending, built := "", pins.Pin{}, []time.Time{} // the branch of the pull request left open, the row it carries, and the build time of 1.<i+1>.0
	for day := range 7 {
		at := now.Add(time.Duration(day) * 24 * time.Hour)
		built = append(built, at.Add(-48*time.Hour-time.Minute))
		release(&f, "tool", fmt.Sprintf("1.%d.0", day+1), built[day], false)
		f.now, f.routes[listPRs], f.routes[dayPRs("guest", at)] = at, reply{body: "[]"}, reply{body: "[]"}
		opened(&f, time.Second, "guest", reply{body: running, later: []string{green}})
		if open != "" {
			f.routes[listPRs], f.routes[checks5] = reply{body: "[" + pullJSON(7, open, "o/r", false, 1) + "]"}, reply{body: green}
		}
		out, code, api, _, _ := runFixture(t, f, false)
		if code != 0 {
			t.Fatalf("day %d: exit %d:\n%s", day, code, out)
		}
		for _, c := range api.writes() {
			switch c.uri {
			case "/repos/o/r/pulls/7/merge":
				f.pins[0], open = pending, ""
			case "/repos/o/r/contents/pins/tool.json":
				raw, _ := base64.StdEncoding.DecodeString(fields(t, c)["content"])
				if pending = (pins.Pin{}); json.Unmarshal(raw, &pending) != nil {
					t.Fatal("the row does not decode")
				}
			case "/repos/o/r/pulls":
				open = fields(t, c)["head"]
			}
		}
		release(&f, "tool", fmt.Sprintf("1.%d.1", day+1), built[day], false)
		proposed(&f, "guest", at)
		if out, code, api, _, _ := runFixture(t, f, false); code != 0 || len(api.writes()) > 0 {
			t.Fatalf("day %d again: exit %d, writes %v:\n%s", day, code, api.writes(), out)
		}
		cur, _ := pins.ParseVersion(f.pins[0].Version)
		for i, b := range built { // P7 at the start of the next day: every release that was eligible 24 hours plus the wait ago is pinned
			if !b.Add(48*time.Hour).After(at.Add(-f.wait)) && pins.Compare(cur, pins.Version{1, uint64(i + 1), 0}) < 0 {
				t.Fatalf("day %d: 1.%d.0 is eligible since %v, pinned %s", day+1, i+1, b.Add(48*time.Hour).UTC(), f.pins[0].Version)
			}
		}
	}
}
