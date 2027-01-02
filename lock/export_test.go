package lock

import (
	"sync"
	"testing"
	"time"

	"github.com/maypok86/otter/v2"
)

// Leases returns how many leases m keeps, expired ones not yet cleared included.
func (m *Memory) Leases() int {
	return m.cache().EstimatedSize()
}

// Jittered returns d varied as the wait's backoff varies it.
func Jittered(d time.Duration) time.Duration {
	return jittered(d)
}

// Block holds name's bucket lock, so calls on name wait, until the returned function or t's clean-up gives it back.
func (m *Memory) Block(t *testing.T, name string) func() {
	t.Helper()

	started := make(chan struct{})
	release := make(chan struct{})

	go m.cache().Compute(name, func(old memoryLease, _ bool) (memoryLease, otter.ComputeOp) {
		close(started)
		<-release

		return old, otter.CancelOp
	})

	<-started

	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)

	return unblock
}
