// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import "testing"

func TestNpmRangeLowerBound(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		npmRange, want string
		ok             bool
	}{
		{"~11.0.9", "11.0.9", true},
		{"^0.16.0", "0.16.0", true},
		{"2.9.1", "2.9.1", true},
		{">= 1.2", "1.2.0", true},
		{"^5 || ^4.1.2", "4.1.2", true},
		{"1.0.0-rc.1", "1.0.0", true},
		{"*", "", false},
		{"<2.0.0", "", false},
		{"^3.0.0 || x", "", false},
	} {
		got, ok := npmRangeLowerBound(tc.npmRange)
		if got != tc.want || ok != tc.ok {
			t.Errorf("npmRangeLowerBound(%q) = %q, %v; want %q, %v", tc.npmRange, got, ok, tc.want, tc.ok)
		}
	}
}
