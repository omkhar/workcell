// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
)

// botMergeCoolOff is the age a release needs before bot merge merges a
// Dependabot bump to it. It is the cooldown default-days of
// .github/dependabot.yml. Dependabot keeps that cooldown for version updates,
// but it opens a security update at once, so bot merge keeps it too. The npm
// registry sets the time of a release when it is published. The Go module
// proxy gives the commit time, which the module author sets; the cooldown of
// Dependabot reads the same time.
const botMergeCoolOff = 7 * 24 * time.Hour

// botMergeRelease is one version that a Dependabot bump moves to.
type botMergeRelease struct{ System, Name, Version string }

// coolOff returns why the PR waits: a release that is younger than the
// cool-off, or whose release time cannot be read. An empty result merges.
func (b BotMerge) coolOff(ctx context.Context, releases []botMergeRelease) string {
	var wait string
	var until time.Time
	for _, r := range slices.Compact(slices.SortedFunc(slices.Values(releases), func(x, y botMergeRelease) int {
		return strings.Compare(x.System+" "+x.Name+" "+x.Version, y.System+" "+y.Name+" "+y.Version)
	})) {
		published, err := b.released(ctx, r)
		if err != nil {
			return fmt.Sprintf("the release time of %s %s %s cannot be read: %v", r.System, r.Name, r.Version, err)
		}
		if end := published.Add(botMergeCoolOff); end.After(b.Now()) && end.After(until) {
			until = end
			wait = fmt.Sprintf("the cool-off of %s %s %s ends at %s", r.System, r.Name, r.Version, end.UTC().Format(time.RFC3339))
		}
	}
	return wait
}

// released reads the release time of r from its registry.
func (b BotMerge) released(ctx context.Context, r botMergeRelease) (time.Time, error) {
	var url string
	switch r.System {
	case "npm":
		// A scoped name keeps its @ and escapes its slash.
		url = b.NPM + "/" + strings.Replace(r.Name, "/", "%2f", 1)
	case "go":
		if slices.ContainsFunc(strings.Split(r.Name, "/"), func(part string) bool { return part == "" || part == "." || part == ".." }) {
			return time.Time{}, fmt.Errorf("%q is not a module path", r.Name)
		}
		url = b.GoProxy + "/" + botMergeGoEscape(r.Name) + "/@v/" + botMergeGoEscape(r.Version) + ".info"
	default:
		return time.Time{}, fmt.Errorf("no registry for %q", r.System)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return time.Time{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := b.Registry.Do(req)
	if err != nil {
		return time.Time{}, err
	}
	defer resp.Body.Close()
	// A cut answer is not valid JSON, so the limit fails closed.
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return time.Time{}, err
	} else if resp.StatusCode != http.StatusOK {
		return time.Time{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var doc struct {
		Name, Version string
		Time          json.RawMessage
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return time.Time{}, err
	}
	var published time.Time
	if r.System == "go" {
		if doc.Version != r.Version {
			return time.Time{}, fmt.Errorf("the proxy answered for %q", doc.Version)
		}
		err = json.Unmarshal(doc.Time, &published)
	} else {
		times := map[string]time.Time{}
		if doc.Name != r.Name {
			return time.Time{}, fmt.Errorf("the registry answered for %q", doc.Name)
		} else if err = json.Unmarshal(doc.Time, &times); err == nil && times[r.Version].IsZero() {
			err = fmt.Errorf("the registry lists no release time for %s", r.Version)
		}
		published = times[r.Version]
	}
	if err == nil && published.IsZero() {
		err = fmt.Errorf("no release time")
	}
	return published, err
}

// botMergeGoEscape escapes a module path or version as the module proxy
// protocol does: each capital letter becomes ! and its small letter.
func botMergeGoEscape(s string) string {
	var out strings.Builder
	for _, c := range s {
		if unicode.IsUpper(c) {
			out.WriteByte('!')
			c = unicode.ToLower(c)
		}
		out.WriteRune(c)
	}
	return out.String()
}
