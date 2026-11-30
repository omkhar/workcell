// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import "sync/atomic"

// shellWordsScanned counts the bytes shellWords has scanned, so a test can
// measure how much shell text a reader tokenizes, a count that reads the same
// on every machine, where a clock does not. A reader that reads the same text
// again and again shows here as a count that grows faster than its input.
var shellWordsScanned atomic.Uint64
