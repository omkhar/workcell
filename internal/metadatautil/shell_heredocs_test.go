package metadatautil

import (
	"strings"
	"testing"
)

// TestHeredocsAsHereStringsJoinsContinuedLinesInLinearWork counts the work of
// joining continued lines at two sizes, the second four times the first, and
// fails when the larger does more than eight times the work.
func TestHeredocsAsHereStringsJoinsContinuedLinesInLinearWork(t *testing.T) {
	for name, shape := range map[string]func(int) string{
		"breaks between words": func(n int) string { return "echo " + strings.Repeat("a \\\n", n) + "b\n" },
		"breaks inside a word": func(n int) string { return "echo " + strings.Repeat("a\\\n", n) + "b\n" },
		"a continued opener":   func(n int) string { return "cat <<EOF " + strings.Repeat("a \\\n", n) + "b\nEOF\n" },
	} {
		t.Run(name, func(t *testing.T) {
			RequireLinearShellWork(t, "heredocsAsHereStrings()", 4096, func(n int) func() {
				script := shape(n)
				return func() { heredocsAsHereStrings(script) }
			}, "")
		})
	}
}
