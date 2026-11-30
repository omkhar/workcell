// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import "sync/atomic"

// shellScanned counts the bytes the shell readers scan: each line shellWords
// tokenizes, each heredoc body line endsAt reads, each line quoteCloseIndex
// searches and each text flattenSubstitutions rewrites. A test measures a
// reader's work with it, a count that reads the same on every machine, where
// a clock does not; a reader that reads the same text again and again shows
// here as a count that grows faster than its input.
var shellScanned atomic.Uint64
