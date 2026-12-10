package lock

import (
	"sync"
	"testing"
	"time"

	"github.com/maypok86/otter/v2"
)

// Leases returns how many leases l keeps, expired ones not yet cleared included.
func (l *Local) Leases() int {
	return l.cache().EstimatedSize()
}

// Jittered returns d varied as the wait's backoff varies it.
func Jittered(d time.Duration) time.Duration {
	return jittered(d)
}

// Block holds name's bucket lock, so calls on name wait, until the returned function or t's clean-up gives it back.
func (l *Local) Block(t *testing.T, name string) func() {
	t.Helper()

	started := make(chan struct{})
	release := make(chan struct{})

	go l.cache().Compute(name, func(old localLease, _ bool) (localLease, otter.ComputeOp) {
		close(started)
		<-release

		return old, otter.CancelOp
	})

	<-started

	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)

	return unblock
}
