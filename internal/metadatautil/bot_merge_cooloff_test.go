// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// TestBotMergeCoolOffMatchesDependabot keeps the cool-off of bot merge equal to
// each cooldown of .github/dependabot.yml.
func TestBotMergeCoolOffMatchesDependabot(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", ".github", "dependabot.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Updates []struct {
			Ecosystem string         `yaml:"package-ecosystem"`
			Cooldown  map[string]int `yaml:"cooldown"`
		}
	}
	if err := yaml.Unmarshal(data, &config); err != nil || len(config.Updates) == 0 {
		t.Fatalf("read .github/dependabot.yml: %v", err)
	}
	for _, u := range config.Updates {
		if want := map[string]int{"default-days": int(botMergeCoolOff / (24 * time.Hour))}; !maps.Equal(u.Cooldown, want) {
			t.Errorf("%s cooldown = %v, want %v", u.Ecosystem, u.Cooldown, want)
		}
	}
}

func TestBotMergeReleased(t *testing.T) {
	published := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	answers := map[string]any{
		"/npm/minimatch":    map[string]any{"name": "minimatch", "time": map[string]any{"created": "2011-01-01T00:00:00Z", "11.0.10": "2026-05-01T12:00:00.000Z"}},
		"/npm/@scope%2fpkg": map[string]any{"name": "@scope/pkg", "time": map[string]any{"1.0.0": published}},
		"/npm/other":        map[string]any{"name": "evil", "time": map[string]any{"1.0.0": published}},
		"/npm/unpublished":  map[string]any{"name": "unpublished", "time": map[string]any{"unpublished": map[string]any{"time": published}}},
		"/proxy/github.com/!burnt!sushi/toml/@v/v1.6.0.info": map[string]any{"Version": "v1.6.0", "Time": published},
		"/proxy/example.com/a/@v/v1.0.0.info":                map[string]any{"Version": "v9.0.0", "Time": published},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		answer, ok := answers[req.URL.EscapedPath()]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(server.Close)
	b := BotMerge{NPM: server.URL + "/npm", GoProxy: server.URL + "/proxy", Registry: server.Client(), Now: func() time.Time { return published.Add(botMergeCoolOff) }}
	for _, tc := range []struct {
		release botMergeRelease
		want    string // a part of the error, or none
	}{
		{botMergeRelease{"npm", "minimatch", "11.0.10"}, ""},
		{botMergeRelease{"npm", "@scope/pkg", "1.0.0"}, ""},
		{botMergeRelease{"go", "github.com/BurntSushi/toml", "v1.6.0"}, ""},
		{botMergeRelease{"npm", "minimatch", "11.0.11"}, "no release time for 11.0.11"},
		{botMergeRelease{"npm", "other", "1.0.0"}, `answered for "evil"`},
		{botMergeRelease{"npm", "unpublished", "1.0.0"}, "cannot unmarshal"},
		{botMergeRelease{"npm", "missing", "1.0.0"}, "HTTP 404"},
		{botMergeRelease{"go", "example.com/a", "v1.0.0"}, `answered for "v9.0.0"`},
		{botMergeRelease{"cargo", "x", "1.0.0"}, "no registry"},
		{botMergeRelease{"go", "example.com/../a", "v1.0.0"}, "is not a module path"},
		{botMergeRelease{"go", "example.com//a", "v1.0.0"}, "is not a module path"},
	} {
		got, err := b.released(context.Background(), tc.release)
		if tc.want == "" && (err != nil || !got.Equal(published)) || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("released(%v) = (%v, %v), want %q", tc.release, got, err, tc.want)
		}
	}
	// The cool-off ends at the exact age: one second less waits.
	if wait := b.coolOff(context.Background(), []botMergeRelease{{"npm", "minimatch", "11.0.10"}, {"npm", "minimatch", "11.0.10"}}); wait != "" {
		t.Errorf("coolOff() at the end = %q, want none", wait)
	}
	b.Now = func() time.Time { return published.Add(botMergeCoolOff - time.Second) }
	if wait := b.coolOff(context.Background(), []botMergeRelease{{"npm", "minimatch", "11.0.10"}}); wait != "the cool-off of npm minimatch 11.0.10 ends at 2026-05-08T12:00:00Z" {
		t.Errorf("coolOff() before the end = %q", wait)
	}
}
