//go:build !unix

package dialertest

import "testing"

// stall skips the case: only on Unix does the suite have an address that never answers.
func stall(t *testing.T) string {
	t.Helper()
	t.Skip("needs an address that never answers, which the suite has on Unix alone")

	return ""
}
