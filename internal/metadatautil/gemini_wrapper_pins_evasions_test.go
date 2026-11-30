// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/omkhar/workcell/internal/metadatautil"
)

// TestGeminiWrapperPinsRejectsEvasions runs the shared evasion corpus against
// one pin of sanitize_gemini_sandbox_env. A pin that became text, sits behind
// a branch, or moved out of the function no longer counts.
func TestGeminiWrapperPinsRejectsEvasions(t *testing.T) {
	script, err := os.ReadFile(filepath.Join("..", "..", "runtime", "container", "provider-wrapper.sh"))
	if err != nil {
		t.Fatal(err)
	}
	validate := func(wrapper string) error {
		pinned, err := metadatautil.GeminiWrapperPins(wrapper)
		if err != nil {
			return err
		}
		if !pinned["DEV"] {
			return errors.New("the Gemini wrapper does not pin DEV")
		}
		return nil
	}
	if err := validate(string(script)); err != nil {
		t.Fatalf("real wrapper rejected: %v", err)
	}
	RequireRejectsAllEvasions(t, string(script), `  export DEV=""`, "does not pin DEV", validate)
}
