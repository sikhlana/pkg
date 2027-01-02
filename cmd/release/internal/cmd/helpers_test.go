package cmd_test

import (
	"os"
	"testing"
)

// TestMain hides GitHub Actions from every test here. A command run through Root reads the real environment, so in CI
// its report would otherwise go into the job's own summary, annotations and step outputs.
func TestMain(m *testing.M) {
	if err := os.Unsetenv("GITHUB_ACTIONS"); err != nil {
		panic(err)
	}

	m.Run()
}
