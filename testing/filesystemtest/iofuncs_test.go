package filesystemtest_test

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/testing/filesystemtest"
)

// full is a file that takes nothing.
type full struct{}

func (full) Write([]byte) (int, error) { return 0, errBroken }

func (full) WriteAt([]byte, int64) (int, error) { return 0, errBroken }

// TestNothingIsLeftWaitingWhenAWriteFails isn't parallel, since it looks for goroutines any run of the suite has.
func TestNothingIsLeftWaitingWhenAWriteFails(t *testing.T) {
	// More than io.Copy reads at a time, so a failure leaves some of it unread.
	contents := strings.Repeat("alpha", 20_000)

	filesystemtest.UseWritings(contents, func(name string, write func(to filesystemtest.Target) error) {
		require.ErrorIs(t, write(full{}), errBroken, name)
	})

	assert.Eventually(t, func() bool {
		stacks := make([]byte, 1<<20)

		return !strings.Contains(string(stacks[:runtime.Stack(stacks, true)]), "filesystemtest.writings")
	}, 5*time.Second, 10*time.Millisecond, "a goroutine still writes to a pipe nothing reads")
}
